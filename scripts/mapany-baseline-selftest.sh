#!/usr/bin/env bash
#
# mapany-baseline-selftest.sh — offline regression battery for
# scripts/mapany-baseline-growth-check.sh (the mapany shrink-or-equal ratchet).
#
# Why this exists: the growth check is the gate that stops a regenerated,
# LARGER tools/analyzers/mapany/baseline.txt from silently disarming the
# mapany ratchet. Every verdict (exit code + named key) is pinned here in a
# scratch mktemp git repo so the shared worktree's index is never touched.
#
#   Bash 3.2-compatible (macOS /bin/bash), git + awk only, NO network,
#   NO Go toolchain, NO writes outside the scratch dir.
#
#   bash scripts/mapany-baseline-selftest.sh
#
# Non-vacuity floors: the battery fails loudly if fewer than MIN_CASES cases
# executed (a battery that silently skips everything is the false green the
# ratchet hunts), and any FAIL exits non-zero.

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
CHECK="$REPO_ROOT/scripts/mapany-baseline-growth-check.sh"
MIN_CASES=10
BASELINE_REL="tools/analyzers/mapany/baseline.txt"

if [ ! -f "$CHECK" ]; then
    echo "mapany-baseline-selftest: cannot find $CHECK — aborting." >&2
    exit 1
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/mapany-baseline-selftest.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

CASES_RAN=0
CASES_OK=0
CASES_FAIL=0

# run_case NAME EXPECTED_RC EXPECTED_SUBSTRING COMMAND...
# Executes COMMAND, captures merged output, asserts exit code and that
# EXPECTED_SUBSTRING (fixed-string grep, "" = any) appears in the output.
run_case() {
    name="$1"; want_rc="$2"; want_pat="$3"; shift 3
    out="$("$@" 2>&1)"
    rc=$?
    CASES_RAN=$((CASES_RAN + 1))
    ok=0
    if [ "$rc" = "$want_rc" ]; then
        if [ -z "$want_pat" ] || printf '%s\n' "$out" | grep -qF -- "$want_pat"; then
            ok=1
        fi
    fi
    if [ "$ok" = "1" ]; then
        CASES_OK=$((CASES_OK + 1))
        echo "CASE $name: rc=$rc expected=$want_rc OK"
    else
        CASES_FAIL=$((CASES_FAIL + 1))
        echo "CASE $name: rc=$rc expected=$want_rc FAIL"
        if [ -n "$want_pat" ] && ! printf '%s\n' "$out" | grep -qF -- "$want_pat"; then
            echo "    missing expected output substring: $want_pat"
        fi
        echo "    ---- check output ----"
        printf '%s\n' "$out" | sed 's/^/    | /'
        echo "    ----------------------"
    fi
}

# ── scratch git repo ────────────────────────────────────────────────────────
# Commit A: no baseline file at all (drives the "new file at base" case).
# Commit B: the base fixture baseline. Cases vary only the working-tree file.
SCRATCH="$WORK/repo"
mkdir -p "$SCRATCH/tools/analyzers/mapany"
git -C "$SCRATCH" init -q >/dev/null 2>&1 || { echo "mapany-baseline-selftest: git init failed" >&2; exit 1; }

git_commit() {
    git -C "$SCRATCH" -c user.name=selftest -c user.email=selftest@example.invalid \
        -c commit.gpgsign=false add -A >/dev/null 2>&1 &&
        git -C "$SCRATCH" -c user.name=selftest -c user.email=selftest@example.invalid \
            -c commit.gpgsign=false commit -q -m "$1" >/dev/null 2>&1
}

BASE_TEXT='# mapany baseline fixture
github.com/bhodgens/meept/internal/rpc alphaFn 2
github.com/bhodgens/meept/internal/rpc betaFn 1
github.com/bhodgens/meept/internal/config Gamma.Method 3
'

printf 'fixture README\n' > "$SCRATCH/README.md"
git_commit "no baseline" || { echo "mapany-baseline-selftest: commit A failed" >&2; exit 1; }
BASE_A="$(git -C "$SCRATCH" rev-parse HEAD)"

printf '%s' "$BASE_TEXT" > "$SCRATCH/$BASELINE_REL"
git_commit "base baseline" || { echo "mapany-baseline-selftest: commit B failed" >&2; exit 1; }
BASE_B="$(git -C "$SCRATCH" rev-parse HEAD)"

# write_working TEXT — replace the scratch working-tree baseline with TEXT.
write_working() {
    printf '%s' "$1" > "$SCRATCH/$BASELINE_REL"
}

# run_check ARGS... — run the real growth check from inside the scratch repo.
run_check() {
    ( cd "$SCRATCH" || exit 2; bash "$CHECK" "$@" )
}

# ── 1. identical baselines -> exit 0 ────────────────────────────────────────
write_working "$BASE_TEXT"
run_case identical_baselines 0 "growth=0" \
    run_check --base-ref "$BASE_B"

# ── 2. one added line -> exit 1 naming the key ──────────────────────────────
write_working "${BASE_TEXT}github.com/bhodgens/meept/internal/rpc gammaFn 1
"
run_case added_key 1 "github.com/bhodgens/meept/internal/rpc gammaFn: baseline 0, now 1" \
    run_check --base-ref "$BASE_B"

# ── 3. one count increased -> exit 1 naming the key ─────────────────────────
write_working '# mapany baseline fixture
github.com/bhodgens/meept/internal/rpc alphaFn 3
github.com/bhodgens/meept/internal/rpc betaFn 1
github.com/bhodgens/meept/internal/config Gamma.Method 3
'
run_case grown_count 1 "github.com/bhodgens/meept/internal/rpc alphaFn: baseline 2, now 3" \
    run_check --base-ref "$BASE_B"

# ── 4. one count decreased -> exit 0, prints shrink count ───────────────────
write_working '# mapany baseline fixture
github.com/bhodgens/meept/internal/rpc alphaFn 1
github.com/bhodgens/meept/internal/rpc betaFn 1
github.com/bhodgens/meept/internal/config Gamma.Method 3
'
run_case shrunk_count 0 "shrink=1" \
    run_check --base-ref "$BASE_B"

# ── 5. one line removed -> exit 0 (shrink allowed) ──────────────────────────
write_working '# mapany baseline fixture
github.com/bhodgens/meept/internal/rpc alphaFn 2
github.com/bhodgens/meept/internal/config Gamma.Method 3
'
run_case removed_key 0 "shrink=1" \
    run_check --base-ref "$BASE_B"

# ── 6. baseline absent at base (new file) -> every working line is growth ───
write_working "$BASE_TEXT"
run_case base_file_missing 1 "github.com/bhodgens/meept/internal/rpc alphaFn: baseline 0, now 2" \
    run_check --base-ref "$BASE_A"

# ── 7. bad base ref -> exit 2 ───────────────────────────────────────────────
write_working "$BASE_TEXT"
run_case bad_base_ref 2 "base ref is not a commit" \
    run_check --base-ref no-such-ref-xyz

# ── 8. comment/blank-line differences alone are not growth -> exit 0 ────────
write_working '
# totally different comment

github.com/bhodgens/meept/internal/rpc alphaFn 2
github.com/bhodgens/meept/internal/rpc betaFn 1
github.com/bhodgens/meept/internal/config Gamma.Method 3
# trailing comment
'
run_case comments_ignored 0 "growth=0" \
    run_check --base-ref "$BASE_B"

# ── 9. duplicate working key -> exit 2 (fail closed, not last-one-wins) ─────
write_working "${BASE_TEXT}github.com/bhodgens/meept/internal/rpc alphaFn 2
"
run_case duplicate_working_key 2 "duplicate working baseline key" \
    run_check --base-ref "$BASE_B"

# ── 10. missing working-tree baseline -> exit 2 (never an empty substitute) ─
rm -f "$SCRATCH/$BASELINE_REL"
run_case missing_working_baseline 2 "working-tree baseline missing" \
    run_check --base-ref "$BASE_B"

# ── verdict ─────────────────────────────────────────────────────────────────
echo "cases: $CASES_RAN (ok=$CASES_OK fail=$CASES_FAIL, required >= $MIN_CASES)"
if [ "$CASES_RAN" -lt "$MIN_CASES" ]; then
    echo "mapany-baseline-selftest: VACUOUS: only $CASES_RAN cases ran, need at least $MIN_CASES" >&2
    exit 1
fi
if [ "$CASES_FAIL" -ne 0 ]; then
    echo "mapany-baseline-selftest: FAIL: $CASES_FAIL of $CASES_RAN cases failed" >&2
    exit 1
fi
echo "mapany-baseline-selftest: OK ($CASES_RAN cases)"
exit 0
