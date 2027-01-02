#!/usr/bin/env bash
#
# e2e-pr-scope-selftest.sh — offline regression battery for
# scripts/e2e-pr-scope.sh (the merge-base -> affected e2e suite scope helper
# wired into the ci.yml `e2e-fast` PR selection step).
#
# Bash 3.2-compatible (macOS /bin/bash); git + bash + coreutils only; NO
# network, NO daemon, NO real `go test` (the run-mode case drives the
# MEEPT_E2E_GO_TEST_CMD stub seam of scripts/e2e-affected.sh).
#
# Fixture: a scratch git repo under mktemp -d with a `main` branch, an
# `origin/main` remote-tracking ref (so the helper's default --base-ref
# resolves offline), and one branch per changed-path shape. `main` advances
# AFTER the branches fork, so a helper that diffed against the base TIP
# instead of the merge-base would pull the base's own change into the suite
# list (pinned by case merge_base_not_tip).
#
# Cases:
#   mapped_go_change         internal/agent/x.go -> the suites
#                            scripts/e2e-affected.sh --list selects, using the
#                            DEFAULT base ref (origin/main)
#   doc_only_lists_nothing   docs/x.md -> --list prints no suites, exit 0
#                            (documented: "no relevant changed paths")
#   unmapped_pkg_smoke_fallback
#                            internal/zzz-unmapped-new-pkg/x.go -> run mode
#                            falls back to the smoke suite (stub go command)
#   unmapped_pkg_list_empty  the same path under --list prints nothing (the
#                            smoke fallback is a run-mode behavior; --list
#                            reports mapped suites only)
#   unresolvable_base_exit_2 --base-ref origin/does-not-exist -> exit 2, no
#                            suite names on stdout (caller runs the full tier)
#   merge_base_not_tip       main's post-fork internal/queue/ change must NOT
#                            select queue suites for a branch that only
#                            touched internal/agent/
#   paths_mode               --paths prints the changed paths (the seam the
#                            ci.yml sharded selector consumes)
#
# Non-vacuity floor: the battery fails loudly if fewer than MIN_CASES cases
# executed (a battery that silently skips everything is a false green).

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
HELPER="$REPO_ROOT/scripts/e2e-pr-scope.sh"
AFFECTED="$REPO_ROOT/scripts/e2e-affected.sh"
MIN_CASES=7

if [ ! -f "$HELPER" ]; then
    echo "e2e-pr-scope-selftest: cannot find $HELPER — aborting." >&2
    exit 1
fi
if [ ! -f "$AFFECTED" ]; then
    echo "e2e-pr-scope-selftest: cannot find $AFFECTED — aborting." >&2
    exit 1
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/e2e-pr-scope-selftest.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

# ---------------------------------------------------------------------------
# Scratch git fixture (never touches the shared worktree or its index).
# ---------------------------------------------------------------------------
FIX="$WORK/repo"
mkdir -p "$FIX"
git init -q "$FIX"
git -C "$FIX" symbolic-ref HEAD refs/heads/main
git -C "$FIX" config user.email "selftest@example.invalid"
git -C "$FIX" config user.name "e2e-pr-scope selftest"
git -C "$FIX" config commit.gpgsign false

printf 'base\n' > "$FIX/README.md"
git -C "$FIX" add README.md
git -C "$FIX" commit -q -m "base"

# branch_with NAME PATH — fork from main and commit one fixture file.
branch_with() {
    _b="$1"
    _p="$2"
    git -C "$FIX" checkout -q -b "$_b" main
    mkdir -p "$FIX/$(dirname "$_p")"
    printf '// selftest fixture\n' > "$FIX/$_p"
    git -C "$FIX" add "$_p"
    git -C "$FIX" commit -q -m "fixture: $_p"
}

branch_with feat-agent internal/agent/x.go
branch_with feat-docs docs/x.md
branch_with feat-unmapped internal/zzz-unmapped-new-pkg/x.go

# Advance main AFTER the branches forked: its queue change belongs to main,
# never to a feature branch's merge-base diff.
git -C "$FIX" checkout -q main
mkdir -p "$FIX/internal/queue"
printf '// selftest fixture\n' > "$FIX/internal/queue/q.go"
git -C "$FIX" add internal/queue/q.go
git -C "$FIX" commit -q -m "main: post-fork queue change"

# Remote-tracking base ref so the default --base-ref (origin/main) resolves
# offline.
git -C "$FIX" update-ref refs/remotes/origin/main main

# Stub `go test` replacement for the run-mode case (MEEPT_E2E_GO_TEST_CMD).
STUB_GO="$WORK/stub-go"
cat > "$STUB_GO" <<'STUB'
#!/usr/bin/env bash
echo "stub-go: $*"
exit 0
STUB
chmod +x "$STUB_GO"

# ---------------------------------------------------------------------------
# Case bookkeeping (bash 3.2: plain vars, no arrays/maps).
# ---------------------------------------------------------------------------
CASES_RAN=0
CASES_OK=0
CASES_FAIL=0

# record NAME OK(1|0) DETAIL
record() {
    _name="$1"
    _ok="$2"
    _detail="$3"
    CASES_RAN=$((CASES_RAN + 1))
    if [ "$_ok" = "1" ]; then
        CASES_OK=$((CASES_OK + 1))
        echo "CASE $_name: OK"
    else
        CASES_FAIL=$((CASES_FAIL + 1))
        echo "CASE $_name: FAIL — $_detail"
    fi
}

# helper_on BRANCH OUT [args...] — checkout BRANCH in the fixture and run the
# helper there; stdout -> OUT, stderr -> OUT.err; echoes the exit code.
helper_on() {
    _br="$1"
    _out="$2"
    shift 2
    (
        cd "$FIX" || exit 1
        git checkout -q "$_br" || exit 1
        bash "$HELPER" "$@"
    ) > "$_out" 2> "$_out.err"
    echo $?
}

# expected_suites PATH — the suite names scripts/e2e-affected.sh --list
# selects for one changed path (the oracle for the --list cases).
expected_suites() {
    printf '%s\n' "$1" | bash "$AFFECTED" --list 2>/dev/null | sort
}

# ===========================================================================
# 1. mapped go change -> the suites e2e-affected.sh --list selects.
#    Default base ref (origin/main remote-tracking ref, no --base-ref).
# ===========================================================================
exp_agent="$(expected_suites internal/agent/x.go)"
rc="$(helper_on feat-agent "$WORK/agent.out" --list)"
got_agent="$(sort < "$WORK/agent.out")"
ok=1
[ "$rc" = "0" ] || ok=0
[ -n "$exp_agent" ] || ok=0
[ "$got_agent" = "$exp_agent" ] || ok=0
record mapped_go_change "$ok" "rc=$rc exp=$(printf '%s' "$exp_agent" | tr '\n' ',') got=$(printf '%s' "$got_agent" | tr '\n' ',') stderr=$(head -c 200 "$WORK/agent.out.err")"

# ===========================================================================
# 2. doc-only change -> no suites listed, exit 0 (documented default: no
#    relevant changed paths — nothing to do).
# ===========================================================================
rc="$(helper_on feat-docs "$WORK/docs.out" --base-ref main --list)"
ok=1
[ "$rc" = "0" ] || ok=0
[ ! -s "$WORK/docs.out" ] || ok=0
record doc_only_lists_nothing "$ok" "rc=$rc out=$(head -c 200 "$WORK/docs.out")"

# ===========================================================================
# 3. unmapped new package -> run mode falls back to the smoke suite
#    (stub go command: nothing real runs).
# ===========================================================================
rc="$(cd "$FIX" && git checkout -q feat-unmapped && MEEPT_E2E_GO_TEST_CMD="$STUB_GO" MEEPT_E2E_RETRY_SETTLE_SECS=0 MEEPT_E2E_PASS1_ISOLATED_TMPDIR=0 bash "$HELPER" --base-ref main > "$WORK/smoke.out" 2>&1; echo $?)"
ok=1
[ "$rc" = "0" ] || ok=0
grep -qF "running the smoke suite" "$WORK/smoke.out" || ok=0
grep -qF "e2e/suites/smoke" "$WORK/smoke.out" || ok=0
record unmapped_pkg_smoke_fallback "$ok" "rc=$rc out=$(head -c 300 "$WORK/smoke.out" | tr '\n' '|')"

# ===========================================================================
# 4. the same unmapped package under --list prints nothing: the smoke
#    fallback is a run-mode behavior, --list reports mapped suites only.
# ===========================================================================
rc="$(helper_on feat-unmapped "$WORK/unmapped-list.out" --base-ref main --list)"
ok=1
[ "$rc" = "0" ] || ok=0
[ ! -s "$WORK/unmapped-list.out" ] || ok=0
record unmapped_pkg_list_empty "$ok" "rc=$rc out=$(head -c 200 "$WORK/unmapped-list.out")"

# ===========================================================================
# 5. unresolvable base ref -> exit 2 (caller falls back to the full suite),
#    no suite names on stdout.
# ===========================================================================
rc="$(helper_on feat-agent "$WORK/badbase.out" --base-ref origin/does-not-exist --list)"
ok=1
[ "$rc" = "2" ] || ok=0
[ ! -s "$WORK/badbase.out" ] || ok=0
grep -qF "merge-base" "$WORK/badbase.out.err" || ok=0
record unresolvable_base_exit_2 "$ok" "rc=$rc out=$(head -c 200 "$WORK/badbase.out") stderr=$(head -c 200 "$WORK/badbase.out.err")"

# ===========================================================================
# 6. merge-base, not base tip: main's post-fork internal/queue/ change must
#    not select queue suites for a branch that only touched internal/agent/.
# ===========================================================================
exp_queue="$(expected_suites internal/queue/q.go)"
rc="$(helper_on feat-agent "$WORK/mb.out" --base-ref main --list)"
got_mb="$(sort < "$WORK/mb.out")"
ok=1
[ "$rc" = "0" ] || ok=0
[ -n "$exp_queue" ] || ok=0
[ "$got_mb" = "$exp_agent" ] || ok=0
queue_leak=0
for s in $exp_queue; do
    if printf '%s\n' "$got_mb" | grep -qxF -- "$s"; then
        queue_leak=1
    fi
done
[ "$queue_leak" = "0" ] || ok=0
record merge_base_not_tip "$ok" "rc=$rc leaked_queue_suites=$queue_leak got=$(printf '%s' "$got_mb" | tr '\n' ',')"

# ===========================================================================
# 7. --paths prints the changed paths (the seam the ci.yml sharded selector
#    consumes: changed paths -> scripts/e2e-affected-packages.py).
# ===========================================================================
rc="$(helper_on feat-agent "$WORK/paths.out" --base-ref main --paths)"
got_paths="$(sort < "$WORK/paths.out")"
ok=1
[ "$rc" = "0" ] || ok=0
[ "$got_paths" = "internal/agent/x.go" ] || ok=0
record paths_mode "$ok" "rc=$rc out=$(head -c 200 "$WORK/paths.out" | tr '\n' ',')"

# ---------------------------------------------------------------------------
# Tally + non-vacuity floor.
# ---------------------------------------------------------------------------
echo "e2e-pr-scope-selftest: cases=$CASES_RAN ok=$CASES_OK fail=$CASES_FAIL min=$MIN_CASES"
if [ "$CASES_RAN" -lt "$MIN_CASES" ]; then
    echo "e2e-pr-scope-selftest: FAIL — only $CASES_RAN of $MIN_CASES required cases ran (non-vacuity floor)" >&2
    exit 1
fi
if [ "$CASES_FAIL" -ne 0 ]; then
    echo "e2e-pr-scope-selftest: FAIL — $CASES_FAIL case(s) failed" >&2
    exit 1
fi
echo "e2e-pr-scope-selftest: PASS ($CASES_RAN cases)"
exit 0
