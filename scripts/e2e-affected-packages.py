#!/usr/bin/env python3
"""e2e-affected-packages.py - map changed files to hermetic e2e package paths.

Reuses scripts/e2e-affected.sh (the single source of truth for the
path-prefix -> suite mapping in e2e/manifest.json) and translates the suite
names it lists into Go package import paths for the CI shard partitioner.

Usage:
  python3 scripts/e2e-affected-packages.py [options] [path ...]

Changed paths are the positional args when given, else stdin (one per line).
Options:
  --from-diff [BASE]   take changed paths from git instead of args/stdin.
                       With BASE: `git diff --name-only BASE...HEAD`.
                       Without BASE: `git diff --name-only HEAD`.
  --canary-rate R      add a deterministic sample of rate R (0..1) of the
                       skipped e2e suites (default 0.0 = off).
  --seed S             seed for the canary sample (CI passes the run id).
  --quiet              suppress the stderr summary.

Output (stdout): Go import paths of the affected e2e suite packages,
byte-sorted, one per line. Empty output means no suite is affected.
Fail-open: a selector error prints every implemented e2e suite package.
Exit 2 is reserved for usage errors.
"""

import argparse
import hashlib
import json
import os
import subprocess
import sys

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.dirname(SCRIPT_DIR)


def die_usage(msg):
    sys.stderr.write("e2e-affected-packages.py: %s\n" % msg)
    sys.exit(2)


def module_path():
    proc = subprocess.run(
        ["go", "list", "-m"], cwd=REPO_ROOT, capture_output=True, text=True
    )
    if proc.returncode != 0:
        raise RuntimeError("go list -m failed: %s" % (proc.stderr or "").strip()[:300])
    line = (proc.stdout or "").strip().splitlines()[0].strip()
    return line.split()[0]


def load_manifest():
    with open(os.path.join(REPO_ROOT, "e2e", "manifest.json"), "r", encoding="utf-8") as fh:
        return json.load(fh)


def e2e_suites(manifest, mod):
    """Return [(suite_name, import_path)] for implemented Go e2e suites."""
    out = []
    for entry in manifest.get("suites", []):
        name = entry.get("name") or ""
        d = entry.get("dir") or ""
        if not name or not d:
            continue
        d = d.strip("/")
        if not d.startswith("e2e/"):
            continue  # dart-runner / ui suites are not Go test packages
        if entry.get("status") == "todo":
            continue
        if not os.path.isdir(os.path.join(REPO_ROOT, d)):
            continue
        out.append((name, mod + "/" + d))
    return out


def e2e_affected_names(changed):
    """Ask scripts/e2e-affected.sh --list for the affected suite names."""
    script = os.path.join(REPO_ROOT, "scripts", "e2e-affected.sh")
    payload = "\n".join(changed) + ("\n" if changed else "")
    proc = subprocess.run(
        ["bash", script, "--list"],
        cwd=REPO_ROOT,
        input=payload,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        raise RuntimeError(
            "e2e-affected.sh --list rc=%d: %s"
            % (proc.returncode, (proc.stderr or "").strip()[:300])
        )
    names = []
    for ln in (proc.stdout or "").splitlines():
        ln = ln.strip()
        if ln:
            names.append(ln)
    return names


def git_changed_paths(base=""):
    if base:
        args = ["git", "diff", "--name-only", "%s...HEAD" % base]
    else:
        args = ["git", "diff", "--name-only", "HEAD"]
    proc = subprocess.run(args, cwd=REPO_ROOT, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(
            "git diff failed (rc=%d): %s"
            % (proc.returncode, (proc.stderr or "").strip()[:300])
        )
    return [ln.strip() for ln in proc.stdout.splitlines() if ln.strip()]


def canary_add(selected, universe, rate, seed):
    if not rate or rate <= 0.0:
        return selected
    sel = set(selected)
    for pkg in universe:
        if pkg in sel:
            continue
        score = hashlib.sha256((seed + "|" + pkg).encode("utf-8")).digest()
        frac = int.from_bytes(score[:4], "big") / float(1 << 32)
        if frac < rate:
            sel.add(pkg)
    return sorted(sel)


def main(argv=None):
    ap = argparse.ArgumentParser(add_help=True)
    ap.add_argument("--from-diff", nargs="?", const="", default=None)
    ap.add_argument("--canary-rate", type=float, default=0.0)
    ap.add_argument("--seed", default="")
    ap.add_argument("--quiet", action="store_true")
    ap.add_argument("paths", nargs="*")
    args = ap.parse_args(argv)

    if args.canary_rate < 0.0 or args.canary_rate > 1.0:
        die_usage("--canary-rate must be in [0, 1]")

    try:
        mod = module_path()
        manifest = load_manifest()
    except Exception as exc:
        sys.stderr.write("e2e-affected-packages.py: init failed: %s\n" % exc)
        sys.stderr.write("e2e-affected-packages.py: FAIL-OPEN (emit all suites)\n")
        return 3

    suites = e2e_suites(manifest, mod)
    by_name = {name: pkg for name, pkg in suites}
    universe = sorted(by_name.values())

    try:
        if args.from_diff is not None:
            changed = git_changed_paths(args.from_diff)
        elif args.paths:
            changed = args.paths
        else:
            changed = [ln.strip() for ln in sys.stdin.read().splitlines() if ln.strip()]
    except Exception as exc:
        sys.stderr.write("e2e-affected-packages.py: changed-path input failed: %s\n" % exc)
        for pkg in universe:
            sys.stdout.write(pkg + "\n")
        return 0

    try:
        names = e2e_affected_names(changed)
        mode = "selected"
    except Exception as exc:
        sys.stderr.write("e2e-affected-packages.py: selector failed: %s\n" % exc)
        sys.stderr.write("e2e-affected-packages.py: FAIL-OPEN (emit all suites)\n")
        names = [n for n, _ in suites]
        mode = "full"

    selected = sorted({by_name[n] for n in names if n in by_name})
    dropped = sorted(n for n in names if n not in by_name)
    selected = canary_add(selected, universe, args.canary_rate, args.seed)

    for pkg in selected:
        sys.stdout.write(pkg + "\n")

    if not args.quiet:
        extra = ""
        if dropped:
            extra = " dropped_non_go=%s" % ",".join(dropped[:5])
        sys.stderr.write(
            "e2e-affected-packages: mode=%s universe=%d selected=%d skipped=%d%s\n"
            % (mode, len(universe), len(selected), len(universe) - len(selected), extra)
        )
    return 0


if __name__ == "__main__":
    sys.exit(main())
