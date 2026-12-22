#!/usr/bin/env bash
# deadcode-baseline-growth-check.sh — fail if a deadcode allow-list grew.
#
# The pre-commit deadcode gate diffs unreachable functions against the
# committed baselines. It does not notice an agent who runs --rebaseline
# and commits a larger allow-list. This script closes that hole.
#
# Usage (from any directory inside the git work tree):
#   scripts/deadcode-baseline-growth-check.sh <base-sha>
#
# Growth is a line present in the working-tree file with NO match in
# `git show <base>:<file>`. Matching is a set-membership test, not a
# literal line diff (issue #297): an entry `<path> unreachable func: <Name>`
# matches either verbatim or when the SAME symbol lives in the SAME package
# directory (`dirname <path>`) at a different file. A pure same-package file
# move re-keys the path without adding dead code, so it is not growth; a new
# symbol name, or the same name under a different directory, still is.
# Entries are not rewritten — the on-disk format stays path-keyed.
# A path missing at <base> is a new file: every current line is growth. A
# working-tree baseline path that is missing is an error (exit 2). Do not
# substitute an empty file — that would report zero growth for a deleted
# allow-list. Shrink (entries only in the base) is allowed and prints a
# one-line count. Zero growth exits 0. Any growth exits 1. A base ref that
# is not a commit exits 2 (including 40 zeros).
#
# Internal mode (used by .githooks/pre-commit-deadcode; read-only, never a
# gate verdict):
#   scripts/deadcode-baseline-growth-check.sh --unmatched <ref> <candidate>
# prints the entries of <candidate> that have no match in <ref> under the
# identity rule above. A missing <ref> file is an empty reference set. This
# is the single implementation of the rule; the hook calls it for both its
# gate comparison and its --rebaseline growth check.
#
# There is no skip switch and no MEEPT_* override. The only human exception
# is the pull-request label deadcode-baseline-growth, applied by CI before
# this script is invoked. This script does not know about that label.
set -euo pipefail
export LC_ALL=C

# Identity rule shared by every baseline comparison in this repo. Prints
# candidate entries with no match in the reference set:
#   exact  — the entry line verbatim;
#   package — "<dir>\t<symbol>" where dir is the entry's path without its
#             file component (leading "./" stripped). A symbol can only
#             exist once per package, so dir+symbol is a stable identity
#             across same-package file moves.
AWK_UNMATCHED='
function pkgkey(path, sym,   d) {
    d = path
    sub(/^\.\//, "", d)
    if (d ~ /\//) {
        sub(/\/[^\/]*$/, "", d)
    } else {
        d = ""
    }
    return "pkg:" d SUBSEP sym
}
BEGIN {
    sep = " unreachable func: "
    slen = length(sep)
    while ((getline l < REF) > 0) {
        if (l == "") continue
        exact[l] = 1
        p = index(l, sep)
        if (p > 0) {
            seen[pkgkey(substr(l, 1, p - 1), substr(l, p + slen))] = 1
        }
    }
    close(REF)
    while ((getline c < CAND) > 0) {
        if (c == "") continue
        if (c in exact) continue
        p = index(c, sep)
        if (p > 0 && (pkgkey(substr(c, 1, p - 1), substr(c, p + slen)) in seen)) continue
        print c
    }
    close(CAND)
}
'

if [ "${1:-}" = "--unmatched" ]; then
  if [ "$#" -ne 3 ] || [ -z "${2:-}" ] || [ -z "${3:-}" ]; then
    # A caller that reaches this branch with the wrong arity is almost
    # never a human typo: the [SNAPSHOT] dispatcher runs the NEW hook
    # against the staged tree, so a hook committed without its helper
    # invokes the OLD helper's interface here and the gate dies with a
    # bare usage line (issue #303). Name the skew; "stage both" is the
    # fix. Only an empty first arg is a genuine caller bug.
    if [ -n "${1:-}" ] && [ "${1:-}" = "--unmatched" ] && [ "$#" -ne 3 ]; then
      echo "helper interface mismatch: the caller expects --unmatched <ref> <candidate> but this helper only knows the <base-sha> interface. Restage both .githooks/pre-commit-deadcode and scripts/deadcode-baseline-growth-check.sh together (hook/helper version skew, issue #303)." >&2
      exit 2
    fi
    echo "usage: scripts/deadcode-baseline-growth-check.sh --unmatched <ref> <candidate>" >&2
    exit 2
  fi
  u_ref=$2
  u_cand=$3
  if [ ! -f "$u_cand" ]; then
    echo "deadcode-baseline-growth-check: candidate set missing: ${u_cand}" >&2
    exit 2
  fi
  # getline from /dev/null is an empty reference set (missing baseline).
  [ -f "$u_ref" ] || u_ref=/dev/null
  awk -v REF="$u_ref" -v CAND="$u_cand" "$AWK_UNMATCHED"
  exit 0
fi

if [ "$#" -ne 1 ] || [ -z "${1:-}" ]; then
  # More than one arg reaching the <base-sha> interface is the mirror
  # skew: a caller (hook) invoking a mode this helper predates. Issue
  # #303; same restage-together fix. A single empty/missing arg stays a
  # plain usage error.
  if [ "$#" -gt 1 ]; then
    echo "helper interface mismatch: the caller passed $# arguments but this helper only knows the <base-sha> interface. Restage both the calling hook and scripts/deadcode-baseline-growth-check.sh together (hook/helper version skew, issue #303)." >&2
    exit 2
  fi
  echo "usage: scripts/deadcode-baseline-growth-check.sh <base-sha>" >&2
  exit 2
fi
base=$1

repo=$(git rev-parse --show-toplevel 2>/dev/null || true)
if [ -z "$repo" ]; then
  echo "deadcode-baseline-growth-check: not inside a git work tree" >&2
  exit 2
fi
cd "$repo"

if ! git rev-parse --verify --quiet "${base}^{commit}" >/dev/null; then
  echo "deadcode-baseline-growth-check: base ref is not a commit: ${base}" >&2
  exit 2
fi

files=(
  .githooks/deadcode-baseline.txt
  .githooks/deadcode-baseline-notest.txt
)

work=$(mktemp -d "${TMPDIR:-/tmp}/deadcode-baseline-growth.XXXXXX")
trap 'rm -rf "$work"' EXIT

# Print up to 40 added lines. Extra lines are counted, not dumped.
print_capped() {
  cap_file=$1
  cap_total=$2
  n=0
  while IFS= read -r line; do
    n=$((n + 1))
    if [ "$n" -le 40 ]; then
      printf '%s\n' "$line"
    fi
  done < "$cap_file"
  if [ "$cap_total" -gt 40 ]; then
    echo "... and $((cap_total - 40)) more"
  fi
}

grew=0
i=0
for rel in "${files[@]}"; do
  i=$((i + 1))
  base_raw="$work/$i.base"
  cur_raw="$work/$i.cur"
  growth_out="$work/$i.growth"
  shrink_out="$work/$i.shrink"

  # Missing at the base ref: the file is new. Every current line is growth.
  if git cat-file -e "${base}:${rel}" 2>/dev/null; then
    git show "${base}:${rel}" > "$base_raw"
  else
    : > "$base_raw"
  fi

  if [ ! -f "$rel" ]; then
    echo "deadcode-baseline-growth-check: working-tree baseline missing: ${rel}" >&2
    exit 2
  fi
  cp "$rel" "$cur_raw"

  # Growth: entries in the working tree with no match (verbatim OR
  # same-package symbol) in the base ref. Shrink: the mirror image, so a
  # re-keyed same-package move counts as neither.
  awk -v REF="$base_raw" -v CAND="$cur_raw" "$AWK_UNMATCHED" > "$growth_out"
  awk -v REF="$cur_raw" -v CAND="$base_raw" "$AWK_UNMATCHED" > "$shrink_out"

  shrink_count=$(wc -l < "$shrink_out" | tr -d '[:space:]')
  echo "${rel}: shrink ${shrink_count}"

  growth_count=$(wc -l < "$growth_out" | tr -d '[:space:]')
  if [ "$growth_count" -gt 0 ]; then
    grew=1
    echo "${rel}: growth ${growth_count}"
    print_capped "$growth_out" "$growth_count"
  fi
done

if [ "$grew" -ne 0 ]; then
  echo "growth is refused. Wire the function or delete it. A human exception is the pull-request label deadcode-baseline-growth only."
  exit 1
fi
exit 0
