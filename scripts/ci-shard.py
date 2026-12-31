#!/usr/bin/env python3
"""ci-shard.py - deterministic LPT shard partitioner for Go package lists.

Splits a newline-separated list of Go import paths into N time-balanced,
deterministic shards using Longest-Processing-Time-first assignment with a
checked-in per-package weights table (scripts/ci-shard-weights.json).

Usage:
  python3 scripts/ci-shard.py select    --total N --index I --packages FILE [--weights FILE]
  python3 scripts/ci-shard.py partition --total N            --packages FILE [--weights FILE]

Options:
  --total N        number of shards, integer >= 1 (required)
  --packages FILE  newline-separated import paths; '-' reads stdin (required)
  --index I        (select only) 1-based shard index, 1 <= I <= N
  --weights FILE   weights table (JSON); default scripts/ci-shard-weights.json

Output:
  select     the packages of shard I, one per line, sorted (byte order);
             nothing else on stdout, nothing on stderr at exit 0.
  partition  one JSON object: {"total": N, "default_weight": 1.0,
             "shards": [{"index": 1, "weight": ..., "packages": [...]}, ...]}
             with shards ordered 1..N and packages sorted (byte order).

Exit codes:
  0  ok
  2  usage error (bad/missing flag, total < 1, index out of 1..N,
     unreadable or malformed packages/weights file)
  4  select: shard I is empty (stdout stays empty)

Stdlib-only Python 3.
"""

import argparse
import json
import sys
from pathlib import Path

DEFAULT_WEIGHTS_PATH = "scripts/ci-shard-weights.json"


def die_usage(message):
    """Print a usage error to stderr and exit 2 (the contract's usage code)."""
    sys.stderr.write("ci-shard.py: %s\n" % message)
    sys.exit(2)


def read_packages(path):
    """Read, normalise (strip blanks/CR, dedupe, byte-sort) a package list."""
    if path == "-":
        text = sys.stdin.read()
    else:
        try:
            text = Path(path).read_text(encoding="utf-8")
        except OSError as exc:
            die_usage("cannot read packages file %r: %s" % (path, exc))
            return []
    packages = []
    for line in text.splitlines():
        stripped = line.strip()
        if stripped:
            packages.append(stripped)
    return sorted(set(packages))


def load_weights(path):
    """Load the weights table; return (weights_by_package, default_weight)."""
    try:
        text = Path(path).read_text(encoding="utf-8")
    except OSError as exc:
        die_usage("cannot read weights file %r: %s" % (path, exc))
        return {}, 1.0
    try:
        raw = json.loads(text)
    except ValueError as exc:
        die_usage("weights file %r is not valid JSON: %s" % (path, exc))
        return {}, 1.0
    if not isinstance(raw, dict):
        die_usage("weights file %r: top-level JSON value must be an object" % path)
    try:
        default = float(raw.get("default", 1.0))
    except (TypeError, ValueError):
        die_usage("weights file %r: non-numeric default %r" % (path, raw.get("default")))
        return {}, 1.0
    table = raw.get("weights", {})
    if not isinstance(table, dict):
        die_usage("weights file %r: 'weights' must be a JSON object" % path)
        return {}, default
    weights = {}
    for key, value in table.items():
        try:
            weights[str(key)] = float(value)
        except (TypeError, ValueError):
            die_usage("weights file %r: non-numeric weight for %r: %r" % (path, key, value))
    return weights, default


def assign_shards(packages, weights, default, total):
    """LPT assignment: (-weight, path) order, least-loaded shard, ties -> low idx."""
    def weight(pkg):
        return weights.get(pkg, default)

    order = sorted(packages, key=lambda pkg: (-weight(pkg), pkg))
    loads = [0.0] * total
    shards = [[] for _ in range(total)]
    for pkg in order:
        k = min(range(total), key=lambda i: (loads[i], i))
        shards[k].append(pkg)
        loads[k] += weight(pkg)
    return shards, loads


def cmd_select(args):
    if args.total < 1:
        die_usage("--total must be >= 1 (got %d)" % args.total)
    if args.index is None:
        die_usage("--index is required for select")
    if args.index < 1 or args.index > args.total:
        die_usage("--index must be in 1..%d (got %d)" % (args.total, args.index))
    packages = read_packages(args.packages)
    weights, default = load_weights(args.weights)
    shards, _ = assign_shards(packages, weights, default, args.total)
    selected = sorted(shards[args.index - 1])
    if not selected:
        sys.exit(4)
    sys.stdout.write("\n".join(selected) + "\n")
    sys.exit(0)


def cmd_partition(args):
    if args.total < 1:
        die_usage("--total must be >= 1 (got %d)" % args.total)
    packages = read_packages(args.packages)
    weights, default = load_weights(args.weights)
    shards, loads = assign_shards(packages, weights, default, args.total)
    doc = {
        "total": args.total,
        "default_weight": default,
        "shards": [
            {
                "index": i + 1,
                "weight": round(loads[i], 3),
                "packages": sorted(shards[i]),
            }
            for i in range(args.total)
        ],
    }
    sys.stdout.write(json.dumps(doc, indent=2) + "\n")
    sys.exit(0)


def build_parser():
    parser = argparse.ArgumentParser(
        prog="ci-shard.py",
        description="Deterministic LPT shard partitioner for Go package lists.",
    )
    sub = parser.add_subparsers(dest="cmd", required=True)

    sel = sub.add_parser("select", help="print the packages of one shard")
    sel.add_argument("--total", type=int, required=True, help="number of shards (>= 1)")
    sel.add_argument("--index", type=int, default=None, help="1-based shard index")
    sel.add_argument("--packages", required=True, help="package list file, or '-' for stdin")
    sel.add_argument("--weights", default=DEFAULT_WEIGHTS_PATH, help="weights JSON file")
    sel.set_defaults(func=cmd_select)

    par = sub.add_parser("partition", help="print the full assignment as JSON")
    par.add_argument("--total", type=int, required=True, help="number of shards (>= 1)")
    par.add_argument("--packages", required=True, help="package list file, or '-' for stdin")
    par.add_argument("--weights", default=DEFAULT_WEIGHTS_PATH, help="weights JSON file")
    par.set_defaults(func=cmd_partition)
    return parser


def main(argv=None):
    args = build_parser().parse_args(argv)
    args.func(args)

if __name__ == "__main__":
    main()
