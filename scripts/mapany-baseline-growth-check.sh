#!/usr/bin/env bash
# mapany-baseline-growth-check.sh — fail if the mapany baseline grew.
#
# The mapany analyzer (tools/analyzers/mapany) ratchets new map[string]any
# occurrences in the seam packages against tools/analyzers/mapany/baseline.txt.
# It does not notice someone regenerating a LARGER baseline. This script closes
# that hole: the baseline may only shrink or stay equal versus the base ref.
#
# Usage (from any directory inside the git work tree):
#   scripts/mapany-baseline-growth-check.sh [--base-ref <ref>]
#
# Default base ref is HEAD~1. Baseline line format (master C3) is
# "<import-path> <owner> <count>"; blank lines and lines starting with '#' are
# ignored. Growth means:
#   - a working-tree key (<import-path> <owner>) absent from the base baseline
#     (base count treated as 0), or
#   - a working-tree count greater than the base count for the same key.
# Shrink (a lower count, or a key only present at the base) is allowed and the
# shrink count is printed. Zero growth exits 0. Any growth exits 1 naming the
# key. A base ref that is not a commit, a missing working-tree baseline, or a
# malformed/duplicate baseline line is bad input and exits 2 (fail closed: do
# not substitute an empty file for a deleted baseline). A baseline path
# missing at <base> is a new file: every working line counts as growth.
#
# There is no skip switch and no environment override. The single human
# exception is the pull-request label mapany-baseline-growth, applied by CI
# before this script is invoked; this script does not know about that label.
set -euo pipefail
export LC_ALL=C

BASELINE_REL="tools/analyzers/mapany/baseline.txt"

usage() {
  echo "usage: scripts/mapany-baseline-growth-check.sh [--base-ref <ref>]" >&2
}

base_ref="HEAD~1"
while [ "$#" -gt 0 ]; do
  case "$1" in
    --base-ref)
      if [ "$#" -lt 2 ] || [ -z "${2:-}" ]; then
        usage
        exit 2
      fi
      base_ref=$2
      shift 2
      ;;
    --base-ref=*)
      base_ref=${1#--base-ref=}
      if [ -z "$base_ref" ]; then
        usage
        exit 2
      fi
      shift
      ;;
    -h|--help)
      echo "usage: scripts/mapany-baseline-growth-check.sh [--base-ref <ref>]"
      exit 0
      ;;
    *)
      echo "mapany-baseline-growth-check: unknown argument: $1" >&2
      usage
      exit 2
      ;;
  esac
done

repo=$(git rev-parse --show-toplevel 2>/dev/null || true)
if [ -z "$repo" ]; then
  echo "mapany-baseline-growth-check: not inside a git work tree" >&2
  exit 2
fi
cd "$repo"

if ! git rev-parse --verify --quiet "${base_ref}^{commit}" >/dev/null; then
  echo "mapany-baseline-growth-check: base ref is not a commit: ${base_ref}" >&2
  exit 2
fi

if [ ! -f "$BASELINE_REL" ]; then
  echo "mapany-baseline-growth-check: working-tree baseline missing: ${BASELINE_REL}" >&2
  exit 2
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/mapany-baseline-growth.XXXXXX")
trap 'rm -rf "$work"' EXIT
base_raw="$work/base"

# Missing at the base ref: the file is new. Every current line is growth.
if git cat-file -e "${base_ref}:${BASELINE_REL}" 2>/dev/null; then
  git show "${base_ref}:${BASELINE_REL}" > "$base_raw"
else
  : > "$base_raw"
fi

# Parse both baselines (REF first, CAND second), compute growth/shrink by
# count, print a summary line and up to 40 growth entries. Exit codes:
# 0 clean, 1 growth, 2 malformed or duplicate lines.
AWK_CHECK='
function trim(s) {
    sub(/^[ \t\r]+/, "", s)
    sub(/[ \t\r]+$/, "", s)
    return s
}
{
    line = trim($0)
    if (line == "" || substr(line, 1, 1) == "#") next
    n = split(line, f, /[ \t]+/)
    if (n != 3) {
        printf("mapany-baseline-growth-check: malformed baseline line %d: %s\n", FNR, line) > "/dev/stderr"
        bad = 1
        next
    }
    if (f[3] !~ /^[0-9]+$/) {
        printf("mapany-baseline-growth-check: invalid count on line %d: %s\n", FNR, f[3]) > "/dev/stderr"
        bad = 1
        next
    }
    k = f[1] SUBSEP f[2]
    if (FILENAME == ARGV[1]) {
        if (k in ref) {
            printf("mapany-baseline-growth-check: duplicate base baseline key: %s %s\n", f[1], f[2]) > "/dev/stderr"
            bad = 1
            next
        }
        ref[k] = f[3] + 0
        refpkg[k] = f[1]
        refown[k] = f[2]
        nref++
    } else {
        if (k in cand) {
            printf("mapany-baseline-growth-check: duplicate working baseline key: %s %s\n", f[1], f[2]) > "/dev/stderr"
            bad = 1
            next
        }
        cand[k] = f[3] + 0
        candpkg[k] = f[1]
        candown[k] = f[2]
        ncand++
    }
}
END {
    if (bad) exit 2
    growth = 0
    shrink = 0
    for (k in cand) {
        r = (k in ref) ? ref[k] : 0
        c = cand[k]
        if (c > r) {
            growth++
            gl[growth] = candpkg[k] " " candown[k] ": baseline " r ", now " c
        } else if (c < r) {
            shrink++
        }
    }
    for (k in ref) {
        if (!(k in cand)) shrink++
    }
    # Insertion sort the growth lines (LC_ALL=C byte order).
    for (i = 2; i <= growth; i++) {
        x = gl[i]
        j = i - 1
        while (j > 0 && gl[j] > x) {
            gl[j + 1] = gl[j]
            j--
        }
        gl[j + 1] = x
    }
    printf("mapany-baseline-growth-check: base=%d current=%d growth=%d shrink=%d\n", nref, ncand, growth, shrink)
    for (i = 1; i <= growth && i <= 40; i++) print "  " gl[i]
    if (growth > 40) print "  ... and " (growth - 40) " more"
    exit (growth > 0) ? 1 : 0
}
'

set +e
awk "$AWK_CHECK" "$base_raw" "$BASELINE_REL" > "$work/out"
awk_rc=$?
set -e

cat "$work/out"

case "$awk_rc" in
  0)
    exit 0
    ;;
  1)
    echo "mapany-baseline-growth-check: growth is refused; the mapany baseline may only shrink or stay equal. Remove the new map[string]any, or use a typed struct."
    exit 1
    ;;
  *)
    echo "mapany-baseline-growth-check: baseline input rejected (malformed or duplicate lines)" >&2
    exit 2
    ;;
esac
