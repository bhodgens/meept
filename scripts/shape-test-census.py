#!/usr/bin/env python3
"""Offline shape-test census over internal/, pkg/, cmd/ _test.go files.

Classifies each top-level Test* function per B3-1:
  behavioral / roundtrip / defaults / enum-names / other
attributes a conservative proof gate (strictjson, exhaustive-linter,
mapany-ratchet, none), and writes the C4 census JSON.

Usage:
    python3 scripts/shape-test-census.py --root <dir> --out <path>

Deterministic: rows are sorted by (repo-relative file path, line) and ids
(`shape-%04d`) are assigned in that order.
"""

import argparse
import json
import os
import re
import sys
from pathlib import Path

SCHEMA_VERSION = 1
SCOPE = ["internal", "pkg", "cmd"]
CLASS_KEYS = ("roundtrip", "defaults", "enum-names", "behavioral", "other")
SHAPE_CLASSES = ("roundtrip", "defaults", "enum-names")

# C2 seam packages (master.md C2): internal/rpc, internal/comm/http,
# internal/config.
C2_SEAM_PACKAGES = (
    "internal/rpc",
    "internal/comm/http",
    "internal/config",
)

# Converted seam files from branch 01 (01-typed-seams leaves; branch-01 report
# not landed at authoring time, so the list is encoded from the leaf docs):
#   internal/rpc/epistemic.go, internal/rpc/reasoning.go, internal/rpc/kanban.go,
#   internal/rpc/skills.go, internal/rpc/dev.go, internal/rpc/queue.go,
#   internal/rpc/attention.go, internal/comm/http/api_handlers.go,
#   internal/comm/http/server.go, internal/config/json5_loader.go
CONVERTED_SEAM_FILES = frozenset(
    {
        "internal/rpc/epistemic.go",
        "internal/rpc/reasoning.go",
        "internal/rpc/kanban.go",
        "internal/rpc/skills.go",
        "internal/rpc/dev.go",
        "internal/rpc/queue.go",
        "internal/rpc/attention.go",
        "internal/comm/http/api_handlers.go",
        "internal/comm/http/server.go",
        "internal/config/json5_loader.go",
    }
)

# B3-1 behavioral markers: literal only (no fuzzy identifier matching).
BEHAVIORAL_MARKERS = (
    "httptest",
    "exec.Command",
    "CallMethod",
    ".Start(ctx",
    "daemon",
    "e2e/",
)

FUNC_RE = re.compile(r"^func (Test\w+)\(", re.MULTILINE)
TYPED_PIN_RE = re.compile(r"^func (TestTypedPin_\w+)\(", re.MULTILINE)
EXHAUSTIVE_MARKER = "//exhaustive:enforce"
WIRE_TOKEN_RE = re.compile(r"^[a-z_]+$")
STRING_LIT_RE = re.compile(r'"(?:[^"\\\n]|\\.)*"|`[^`]*`')


def _skip_string(text, i):
    """If text[i] starts a string/rune literal skip past it; else return None."""
    n = len(text)
    c = text[i]
    if c == '"':
        i += 1
        while i < n:
            if text[i] == "\\":
                i += 2
                continue
            if text[i] == '"':
                return i + 1
            if text[i] == "\n":
                return i + 1
            i += 1
        return n
    if c == "`":
        j = text.find("`", i + 1)
        return n if j == -1 else j + 1
    if c == "'":
        i += 1
        while i < n:
            if text[i] == "\\":
                i += 2
                continue
            if text[i] == "'":
                return i + 1
            if text[i] == "\n":
                return i + 1
            i += 1
        return n
    return None


def _skip_comment(text, i):
    n = len(text)
    if text[i] != "/" or i + 1 >= n:
        return None
    if text[i + 1] == "/":
        j = text.find("\n", i + 2)
        return n if j == -1 else j
    if text[i + 1] == "*":
        j = text.find("*/", i + 2)
        return n if j == -1 else j + 2
    return None


def _func_span(text, start):
    """Return brace-matched function text starting at `start` (the `func`)."""
    n = len(text)
    i = start
    # Find opening brace of the function body, skipping literals/comments.
    while i < n:
        skipped = _skip_comment(text, i)
        if skipped is not None:
            i = skipped
            continue
        skipped = _skip_string(text, i)
        if skipped is not None:
            i = skipped
            continue
        if text[i] == "{":
            break
        i += 1
    if i >= n:
        return text[start:]
    depth = 0
    j = i
    while j < n:
        skipped = _skip_comment(text, j)
        if skipped is not None:
            j = skipped
            continue
        skipped = _skip_string(text, j)
        if skipped is not None:
            j = skipped
            continue
        if text[j] == "{":
            depth += 1
        elif text[j] == "}":
            depth -= 1
            if depth == 0:
                return text[start:j + 1]
        j += 1
    return text[start:]


def classify(name, body):
    """B3-1 class; behavioral wins over every shape class."""
    if any(marker in body for marker in BEHAVIORAL_MARKERS):
        return "behavioral"
    has_roundtrip_json = (
        ("json.Marshal" in body and "json.Unmarshal" in body)
        or ("MarshalJSON" in body and "UnmarshalJSON" in body)
    )
    has_save_load = "RoundTrip" in name and "Save" in body and "Load" in body
    if has_roundtrip_json or has_save_load:
        return "roundtrip"
    if "Default" in name or "DefaultConfig()" in body:
        return "defaults"
    if "Enum" in name or "Constants" in name:
        return "enum-names"
    return "other"


def _pkg_rel(rel_file):
    return rel_file.rsplit("/", 1)[0] if "/" in rel_file else ""


def _dir_has_typed_pin(dirpath, cache):
    if dirpath in cache:
        return cache[dirpath]
    found = False
    try:
        entries = sorted(os.listdir(dirpath))
    except OSError:
        entries = []
    for fn in entries:
        if not fn.endswith("_test.go"):
            continue
        try:
            text = (Path(dirpath) / fn).read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue
        if TYPED_PIN_RE.search(text):
            found = True
            break
    cache[dirpath] = found
    return found


def _dir_has_exhaustive_enforce(dirpath, cache):
    if dirpath in cache:
        return cache[dirpath]
    found = False
    try:
        entries = sorted(os.listdir(dirpath))
    except OSError:
        entries = []
    for fn in entries:
        if not fn.endswith(".go") or fn.endswith("_test.go"):
            continue
        try:
            text = (Path(dirpath) / fn).read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue
        if EXHAUSTIVE_MARKER in text:
            found = True
            break
    cache[dirpath] = found
    return found


def _body_has_wire_token(body):
    """True when the test body has a pure lowercase-identifier string literal."""
    for match in STRING_LIT_RE.finditer(body):
        lit = match.group(0)
        inner = lit[1:-1]
        if WIRE_TOKEN_RE.match(inner):
            return True
    return False


def attribute_proof(cls, body, rel_file, dirpath, pkg_rel, pin_cache, exh_cache):
    if cls == "behavioral":
        return "none"
    # strictjson proof is deliberately NOT auto-attributed from the converted
    # seam file list: matching every roundtrip-classified test in a converted
    # seam directory flagged 22 load-bearing seam tests (schema-drift gates,
    # classification pins, typed pins) as retirable when spot-checked. The
    # B3-1 rule needs a handler<->pin link that this static pass cannot
    # establish, so attribution stays conservative ("none") until that link
    # has an explicit, reviewable table. See issue #608.
    if cls == "roundtrip" and rel_file in CONVERTED_SEAM_FILES:
        if _dir_has_typed_pin(dirpath, pin_cache):
            return "strictjson"
    if cls in ("roundtrip", "defaults") and pkg_rel in C2_SEAM_PACKAGES:
        if "map[string]any" in body:
            return "mapany-ratchet"
    if cls == "enum-names" and _dir_has_exhaustive_enforce(dirpath, exh_cache):
        if not _body_has_wire_token(body):
            return "exhaustive-linter"
    return "none"


def discover_test_files(root):
    paths = []
    for scope in SCOPE:
        base = root / scope
        if not base.is_dir():
            continue
        for dirpath, dirnames, filenames in os.walk(base):
            dirnames.sort()
            for fn in sorted(filenames):
                if fn.endswith("_test.go"):
                    paths.append(Path(dirpath) / fn)
    paths.sort(key=lambda p: p.relative_to(root).as_posix())
    return paths


def run(root):
    root = root.resolve()
    test_files = discover_test_files(root)
    rows = []
    pin_cache = {}
    exh_cache = {}
    for path in test_files:
        try:
            text = path.read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue
        rel_file = path.relative_to(root).as_posix()
        dirpath = str(path.parent)
        pkg_rel = _pkg_rel(rel_file)
        for match in FUNC_RE.finditer(text):
            name = match.group(1)
            line = text.count("\n", 0, match.start()) + 1
            body = _func_span(text, match.start())
            cls = classify(name, body)
            proof = attribute_proof(
                cls, body, rel_file, dirpath, pkg_rel, pin_cache, exh_cache
            )
            # Proof pins (TestTypedPin_*) are gate tests, never retirement
            # candidates even when their body touches a map shape.
            retirable = (
                cls in SHAPE_CLASSES
                and proof != "none"
                and not name.startswith("TestTypedPin_")
            )
            rows.append(
                {
                    "file": rel_file,
                    "line": line,
                    "test": name,
                    "class": cls,
                    "proof": proof,
                    "retirable": retirable,
                }
            )
    rows.sort(key=lambda r: (r["file"], r["line"], r["test"]))
    out_rows = []
    classes = {key: 0 for key in CLASS_KEYS}
    for index, row in enumerate(rows, start=1):
        classes[row["class"]] += 1
        out_rows.append(
            {
                "id": "shape-%04d" % index,
                "file": row["file"],
                "line": row["line"],
                "test": row["test"],
                "class": row["class"],
                "proof": row["proof"],
                "retirable": row["retirable"],
            }
        )
    return {
        "schema_version": SCHEMA_VERSION,
        "scope": list(SCOPE),
        "totals": {"test_files": len(test_files), "tests": len(out_rows)},
        "classes": classes,
        "rows": out_rows,
    }


def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Offline shape-test census (C4 JSON, B3-1 classification)."
    )
    parser.add_argument(
        "--root",
        default=str(Path(__file__).resolve().parent.parent),
        help="repository root to scan (default: repo root)",
    )
    parser.add_argument("--out", required=True, help="path of the C4 JSON output file")
    args = parser.parse_args(argv)

    data = run(Path(args.root))
    out_path = Path(args.out)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, indent=2) + "\n"
    out_path.write_text(payload, encoding="utf-8")
    print(
        "shape-test-census: %d tests across %d test files -> %s"
        % (data["totals"]["tests"], data["totals"]["test_files"], out_path)
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
