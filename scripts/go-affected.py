#!/usr/bin/env python3
"""go-affected.py - select the Go test packages a diff can affect.

Maps changed file paths to Go packages and walks the static import graph
(`go list -deps -json ./...`) to find every tested package that directly or
transitively imports a changed package. Replaces the "run all 225 packages"
PR behaviour with "run only the affected slice". Fail-open: any changed path
that maps to no package and is not explicitly ignored selects EVERY tested
package.

Usage:
  python3 scripts/go-affected.py [options] [path ...]

Changed paths are the positional args when given, else stdin (one per line).
Options:
  --from-diff [BASE]   take changed paths from git instead of args/stdin.
                       With BASE: `git diff --name-only BASE...HEAD`.
                       Without BASE: `git diff --name-only HEAD`.
  --canary-rate R      add a deterministic sample of rate R (0..1) of the
                       skipped tested packages (default 0.0 = off).
  --seed S             seed for the canary sample (default ""). CI passes
                       the workflow run id so the sample is stable across
                       shards of one run.
  --ignore PREFIX ...  extra ignored path prefixes (repeatable or
                       comma-separated). Defaults: docs/, .hermes/, site/,
                       ui/flutter_ui/, e2e/, sdk/ and any *.md file.
  --stats              print the selection summary to stderr (default on).
  --quiet              suppress the stderr summary.
  --list-tested        print every tested package instead (debug aid).

Output (stdout): selected package import paths, byte-sorted, one per line.
An empty stdout means "no package is affected" (e.g. a docs-only diff).
The script fails OPEN: an internal error prints all tested packages and
exits 0. Exit 2 is reserved for usage errors.

Graph reload: pass --graph-json FILE to reuse a previously dumped
`go list -deps -json ./...` stream (selftests and offline reruns).
"""

import argparse
import hashlib
import json
import os
import subprocess
import sys

DEFAULT_IGNORE_PREFIXES = (
    "docs",
    ".hermes",
    "site",
    "ui/flutter_ui",
    "e2e",
    "sdk",
)


def die_usage(msg):
    sys.stderr.write("go-affected.py: %s\n" % msg)
    sys.exit(2)


def parse_go_list_stream(text):
    """Decode a concatenated stream of go list -json objects."""
    dec = json.JSONDecoder()
    i = 0
    n = len(text)
    objs = []
    while i < n:
        while i < n and text[i] in " \n\t\r":
            i += 1
        if i >= n:
            break
        obj, j = dec.raw_decode(text, i)
        i = j
        objs.append(obj)
    return objs


def build_graph_from_objects(objs, repo_root):
    """Build the main-module package graph from go list -deps -json objects.

    Returns {import_path: {"dir": rel_dir, "deps": set, "test_imports": set,
    "has_tests": bool}} for non-standard packages of the main module.
    """
    root = os.path.normpath(repo_root)
    graph = {}
    for obj in objs:
        path = obj.get("ImportPath") or ""
        if not path:
            continue
        mod = obj.get("Module") or {}
        if not mod.get("Main") or obj.get("Standard"):
            continue
        d = obj.get("Dir") or ""
        rel = os.path.relpath(d, root) if d else ""
        if rel.startswith("..") or os.path.isabs(rel):
            continue
        rel = os.path.normpath(rel)
        test_imports = set(obj.get("TestImports") or [])
        test_imports |= set(obj.get("XTestImports") or [])
        graph[path] = {
            "dir": rel,
            "deps": set(obj.get("Deps") or []),
            "test_imports": test_imports,
            "has_tests": bool(obj.get("TestGoFiles") or obj.get("XTestGoFiles")),
        }
    return graph


def load_graph(repo_root, graph_json=None):
    if graph_json:
        with open(graph_json, "r", encoding="utf-8") as fh:
            text = fh.read()
    else:
        proc = subprocess.run(
            ["go", "list", "-deps", "-json", "./..."],
            cwd=repo_root,
            capture_output=True,
            text=True,
        )
        if proc.returncode != 0:
            raise RuntimeError(
                "go list failed (rc=%d): %s"
                % (proc.returncode, (proc.stderr or "").strip()[:400])
            )
        text = proc.stdout
    return build_graph_from_objects(parse_go_list_stream(text), repo_root)


def normalize_changed_paths(paths):
    out = []
    for p in paths:
        p = (p or "").strip()
        if not p:
            continue
        if p.startswith("./"):
            p = p[2:]
        p = p.replace("\\", "/")
        out.append(p)
    return out


def is_ignored(path, ignore_prefixes):
    base = path.rsplit("/", 1)[-1]
    if base.endswith(".md"):
        return True
    for pref in ignore_prefixes:
        pref = pref.strip("/")
        if not pref:
            continue
        if path == pref or path.startswith(pref + "/"):
            return True
    return False


def map_path_to_package(path, dir_map):
    """Deepest package dir that contains path (file may sit in testdata/)."""
    cur = path.rsplit("/", 1)[0] if "/" in path else ""
    while True:
        if cur in dir_map:
            return dir_map[cur]
        if not cur or cur == ".":
            return None
        cur = cur.rsplit("/", 1)[0] if "/" in cur else ""


def compute_selection(
    graph, changed_paths, canary_rate=0.0, seed="", ignore_prefixes=DEFAULT_IGNORE_PREFIXES
):
    """Pure selection over a graph dict.

    Returns dict with keys:
      mode: "selected" | "full" | "none"
      selected: sorted list of import paths
      skipped: sorted list of tested packages not selected (post-canary)
      unknown: changed paths that forced the full fallback
      changed_pkgs: import paths mapped directly from changed files
    """
    changed = normalize_changed_paths(changed_paths)
    dir_map = {}
    for path, meta in graph.items():
        d = meta.get("dir") or ""
        if d and d != ".":
            dir_map[d] = path

    changed_pkgs = set()
    unknown = []
    for p in changed:
        pkg = map_path_to_package(p, dir_map)
        if pkg is not None:
            changed_pkgs.add(pkg)
            continue
        if is_ignored(p, ignore_prefixes):
            continue
        unknown.append(p)

    tested = sorted(path for path, meta in graph.items() if meta.get("has_tests"))

    if unknown:
        return {
            "mode": "full",
            "selected": tested,
            "skipped": [],
            "unknown": sorted(unknown),
            "changed_pkgs": sorted(changed_pkgs),
        }

    if not changed_pkgs:
        return {
            "mode": "none",
            "selected": [],
            "skipped": tested,
            "unknown": [],
            "changed_pkgs": [],
        }

    # reach(pkg) = pkg + transitive deps + test-import closures.
    selected = []
    for pkg in tested:
        meta = graph[pkg]
        reach = {pkg} | meta["deps"]
        for q in meta["test_imports"]:
            reach.add(q)
            qmeta = graph.get(q)
            if qmeta:
                reach |= qmeta["deps"]
        if reach & changed_pkgs:
            selected.append(pkg)

    selected_set = set(selected)
    skipped = [p for p in tested if p not in selected_set]

    if canary_rate and canary_rate > 0.0 and skipped:
        for pkg in skipped:
            score = hashlib.sha256((seed + "|" + pkg).encode("utf-8")).digest()
            frac = int.from_bytes(score[:4], "big") / float(1 << 32)
            if frac < canary_rate:
                selected_set.add(pkg)
        selected = sorted(selected_set)
        skipped = [p for p in tested if p not in selected_set]

    return {
        "mode": "selected",
        "selected": selected,
        "skipped": skipped,
        "unknown": [],
        "changed_pkgs": sorted(changed_pkgs),
    }


def git_changed_paths(repo_root, base=""):
    if base:
        args = ["git", "diff", "--name-only", "%s...HEAD" % base]
    else:
        args = ["git", "diff", "--name-only", "HEAD"]
    proc = subprocess.run(args, cwd=repo_root, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(
            "git diff failed (rc=%d): %s"
            % (proc.returncode, (proc.stderr or "").strip()[:400])
        )
    return [ln.strip() for ln in proc.stdout.splitlines() if ln.strip()]


def main(argv=None):
    ap = argparse.ArgumentParser(add_help=True)
    ap.add_argument("--from-diff", nargs="?", const="", default=None)
    ap.add_argument("--canary-rate", type=float, default=0.0)
    ap.add_argument("--seed", default="")
    ap.add_argument("--ignore", action="append", default=[])
    ap.add_argument("--stats", action="store_true")
    ap.add_argument("--quiet", action="store_true")
    ap.add_argument("--list-tested", action="store_true")
    ap.add_argument("--graph-json", default="")
    ap.add_argument("paths", nargs="*")
    args = ap.parse_args(argv)

    if args.canary_rate < 0.0 or args.canary_rate > 1.0:
        die_usage("--canary-rate must be in [0, 1]")

    repo_root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    ignore = list(DEFAULT_IGNORE_PREFIXES)
    for item in args.ignore:
        ignore.extend(p for p in item.split(",") if p)

    try:
        graph = load_graph(repo_root, args.graph_json or None)
    except Exception as exc:  # fail open: no graph -> let the caller run all
        sys.stderr.write("go-affected.py: graph load failed: %s\n" % exc)
        sys.stderr.write("go-affected.py: FAIL-OPEN (caller must run the full suite)\n")
        return 3

    tested = sorted(p for p, m in graph.items() if m.get("has_tests"))
    if args.list_tested:
        for p in tested:
            sys.stdout.write(p + "\n")
        return 0

    try:
        if args.from_diff is not None:
            changed = git_changed_paths(repo_root, args.from_diff)
        elif args.paths:
            changed = args.paths
        else:
            changed = [ln.strip() for ln in sys.stdin.read().splitlines() if ln.strip()]
    except Exception as exc:
        sys.stderr.write("go-affected.py: changed-path input failed: %s\n" % exc)
        sys.stderr.write("go-affected.py: FAIL-OPEN (selecting all tested packages)\n")
        changed = ["__fail_open__"]

    result = compute_selection(
        graph, changed, canary_rate=args.canary_rate, seed=args.seed, ignore_prefixes=ignore
    )

    for p in result["selected"]:
        sys.stdout.write(p + "\n")

    if not args.quiet:
        total = len(tested)
        sel = len(result["selected"])
        pct = (100.0 * sel / total) if total else 0.0
        extra = ""
        if result["unknown"]:
            extra = " unknown=%s" % ",".join(result["unknown"][:5])
        sys.stderr.write(
            "go-affected: mode=%s total_tested=%d selected=%d skipped=%d selected_pct=%.1f%s\n"
            % (result["mode"], total, sel, total - sel, pct, extra)
        )
    return 0


if __name__ == "__main__":
    sys.exit(main())
