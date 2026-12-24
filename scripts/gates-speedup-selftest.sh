#!/usr/bin/env bash
#
# gates-speedup-selftest.sh — offline regression battery for the pre-commit
# gate-speedup change (items 1-6). Bash 3.2-compatible; git + python3 +
# coreutils only; NO network, NO daemon, NO `go test` of real suites (the
# affected-runner seam MEEPT_E2E_GO_TEST_CMD and the deadcode stub seam
# MEEPT_DEADCODE_BIN make every case deterministic). Never touches the
# shared worktree's index: index-mode census cases run in scratch repos.
#
# What it pins:
#   [1] census half of pre-commit-e2e still BLOCKS an unmapped new package
#       dir (fixture seam AND real-index mode); the suite sweep is NOT run
#       by default at commit time, and MEEPT_E2E_PRECOMMIT_SWEEP=1 opts
#       back in (stubbed affected script proves the call).
#   [2] MEEPT_E2E_SCOPE=direct: nested package path selects nothing where
#       full scope fans out; exact-package paths still select their own
#       suites; direct never fires the smoke fallback.
#   [3] flake-retry: a BUILD failure is not retried (SKIPRETRY, blocks);
#       a real flake is retried in parallel and recovers, with the
#       issue-#235 isolation (settle delay + fresh isolated TMPDIR);
#       a double failure still blocks. Issue #235 telemetry: OFF prints
#       nothing and mints no file; ON appends per-suite JSONL rows, emits
#       the E2EVICTIM rotation line, and on a double failure the
#       E2EATTRIBUTION verdict naming mechanism commits.
#   [5] deadcode cache: MISS -> PASS -> HIT with identical verdict output;
#       a .go content change invalidates; a FAILING run exits non-zero
#       twice (never stored, never replayed as success).
#   [4] parallel dispatcher (MEEPT_HOOKS_SELFTEST seam): aggregate exit
#       non-zero on a blocking failure, verdicts replay in numbered order
#       regardless of completion order, wall time proves concurrency,
#       non-blocking failures never flip the aggregate, serial mode
#       fail-stops at the first blocking failure, and the aggregate exit
#       survives an output pipe (PIPESTATUS[0]) — plus a static scan: no
#       side-effecting command piped into tail/head without pipefail in
#       the dispatch chain files (pipeline-mask guard).
#   [6] snapshot primitive: checkout-index of an index COPY yields the
#       STAGED bytes and excludes the sibling's unstaged edit (the
#       langcode failure class this gates against).
#   [7] issue #297: the deadcode gate's baseline comparison is
#       package-aware, not path-keyed — a same-package file move of a
#       baselined symbol passes, a genuinely new symbol still blocks;
#       --rebaseline accepts the re-key (atomic: refused growth writes
#       nothing); the committed-baseline growth check treats a re-keyed
#       same-package move as neither growth nor shrink, and still blocks a
#       new symbol.
#   [8] issue #300: pre-commit-errors skips ADDED lines whose text is
#       deleted elsewhere in the same staged diff (moved code, incl. a
#       multi-line seam call re-indented by the move), and still blocks a
#       freshly typed ignored error.
#   [9] issue #294: scripts/post-merge-verify.sh --dry-run selects EXACTLY
#       the suites the pre-push gate's selector picks for the same range
#       (fixture repo + fixture manifest; same diff|--list pipeline as
#       .githooks/pre-push-e2e), ambient MEEPT_E2E_SCOPE=direct can never
#       thin it, an unmapped Go change prints the SMOKE-fallback notice
#       instead of an empty set, and an empty range is a rc-0 no-op.
#   Empty-index no-ops for gates 19 (real mode) and 20.
#   bash -n on every file the speedup touched.
#
# Non-vacuity floors: >= 37 executed cases required; any FAIL exits 1.

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
HOOK_E2E="$REPO_ROOT/.githooks/pre-commit-e2e"
HOOK_DEADCODE="$REPO_ROOT/.githooks/pre-commit-deadcode"
HOOK_ERRORS="$REPO_ROOT/.githooks/pre-commit-errors"
HOOK_DISPATCH_LIB="$REPO_ROOT/.githooks/pre-commit-dispatch-lib"
PRE_COMMIT="$REPO_ROOT/.githooks/pre-commit"
AFFECTED="$REPO_ROOT/scripts/e2e-affected.sh"
POSTMERGE="$REPO_ROOT/scripts/post-merge-verify.sh"
GROWTH_CHECK="$REPO_ROOT/scripts/deadcode-baseline-growth-check.sh"
MIN_CASES=41

for f in "$HOOK_E2E" "$HOOK_DEADCODE" "$HOOK_ERRORS" "$HOOK_DISPATCH_LIB" "$PRE_COMMIT" "$AFFECTED" "$POSTMERGE" "$GROWTH_CHECK"; do
    if [ ! -f "$f" ]; then
        echo "gates-speedup-selftest: cannot find $f — aborting." >&2
        exit 1
    fi
done

WORK="$(mktemp -d "${TMPDIR:-/tmp}/gates-speedup-selftest.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

CASES_RAN=0
CASES_OK=0
CASES_FAIL=0

check() { # check NAME OK_FLAG(1=pass) [detail...]
    name="$1"; okrc="$2"; shift 2
    CASES_RAN=$((CASES_RAN + 1))
    if [ "$okrc" = "1" ]; then
        CASES_OK=$((CASES_OK + 1))
        echo "CASE $name: OK"
    else
        CASES_FAIL=$((CASES_FAIL + 1))
        echo "CASE $name: FAIL — $*"
    fi
}

scratch_repo() { # scratch_repo DIR
    d="$1"
    mkdir -p "$d"
    (
        cd "$d" || exit 1
        export GIT_AUTHOR_NAME=selftest GIT_AUTHOR_EMAIL=selftest@example.invalid
        export GIT_COMMITTER_NAME=selftest GIT_COMMITTER_EMAIL=selftest@example.invalid
        git init -q . >/dev/null 2>&1
        git config user.name selftest >/dev/null 2>&1
        git config user.email selftest@example.invalid >/dev/null 2>&1
    )
}

# Plant the growth script plus both baselines so a scratch repo can run
# pre-commit-deadcode. The hook calls the script before the no-staged-.go
# return; without these files that call exits non-zero and masks the case.
plant_growth_gate() { # plant_growth_gate DIR
    d="$1"
    mkdir -p "$d/.githooks" "$d/scripts"
    cp "$REPO_ROOT/scripts/deadcode-baseline-growth-check.sh" "$d/scripts/deadcode-baseline-growth-check.sh"
    chmod +x "$d/scripts/deadcode-baseline-growth-check.sh"
    printf 'kept\n' > "$d/.githooks/deadcode-baseline.txt"
    printf 'kept\n' > "$d/.githooks/deadcode-baseline-notest.txt"
}

# ==========================================================================
# [1] Census half of pre-commit-e2e (speedup item 1).
# ==========================================================================

# (1a) fixture seam: unmapped new pkg dir still BLOCKS.
printf 'internal/newpkg/foo.go\n' > "$WORK/1a-staged.txt"
printf '{"path_map": {"internal/agent/": ["smoke"]}, "exempt": {}}\n' > "$WORK/1a-manifest.json"
out="$(env MEEPT_E2E_CENSUS_STAGED_FILE="$WORK/1a-staged.txt" \
         MEEPT_E2E_MANIFEST_FILE="$WORK/1a-manifest.json" \
         bash "$HOOK_E2E" 2>&1)"; rc=$?
ok=1
[ "$rc" = "1" ] && printf '%s\n' "$out" | grep -qF "internal/newpkg" || ok=0
check census_seam_unmapped_blocks "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 200)"

# (1b) real-index mode in a scratch repo: staged ADD of an unmapped dir
#      blocks via the exact code path a live commit takes.
SR="$WORK/repo-1"
scratch_repo "$SR"
mkdir -p "$SR/.githooks" "$SR/scripts" "$SR/e2e" "$SR/internal/agent" "$SR/internal/newpkg"
cp "$HOOK_E2E" "$SR/.githooks/pre-commit-e2e"
printf '#!/usr/bin/env bash\necho "SWEEP-RAN- stub affected"\nexit 0\n' > "$SR/scripts/e2e-affected.sh"
chmod +x "$SR/scripts/e2e-affected.sh"
printf '{"path_map": {"internal/agent/": ["smoke"]}, "suites": [{"name":"smoke","dir":"e2e/suites/smoke"}], "exempt": {}}\n' > "$SR/e2e/manifest.json"
printf 'package agent\n' > "$SR/internal/agent/agent.go"
( cd "$SR" && git add -A && git commit -q -m base ) >/dev/null 2>&1
printf 'package newpkg\n\nvar X = 1\n' > "$SR/internal/newpkg/x.go"
( cd "$SR" && git add internal/newpkg/x.go ) >/dev/null 2>&1
out="$(cd "$SR" && .githooks/pre-commit-e2e 2>&1)"; rc=$?
ok=1
[ "$rc" = "1" ] && printf '%s\n' "$out" | grep -qF "NEW package directory" || ok=0
check census_real_index_blocks_unmapped_add "$ok" "rc=$rc"

# (1c) same repo, only a MAPPED dir staged (mod): census passes AND the
#      sweep is NOT run (no SWEEP-RAN in output) — item 1's core claim.
( cd "$SR" && git reset -q HEAD internal/newpkg/x.go
  printf 'package agent\n\nvar Y = 2\n' > internal/agent/agent.go
  git add internal/agent/agent.go ) >/dev/null 2>&1
out="$(cd "$SR" && .githooks/pre-commit-e2e 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] \
    && printf '%s\n' "$out" | grep -qF "Suite sweep not run" \
    && ! printf '%s\n' "$out" | grep -qF "SWEEP-RAN" || ok=0
check sweep_skipped_by_default_at_commit "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# (1d) opt-in MEEPT_E2E_PRECOMMIT_SWEEP=1 DOES run the affected script.
out="$(cd "$SR" && MEEPT_E2E_PRECOMMIT_SWEEP=1 .githooks/pre-commit-e2e 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] && printf '%s\n' "$out" | grep -qF "SWEEP-RAN" || ok=0
check sweep_optin_runs_affected "$ok" "rc=$rc"

# ==========================================================================
# [2] MEEPT_E2E_SCOPE=direct (speedup item 2) — real manifest, --list + run.
# ==========================================================================

DEEPPATH="internal/agent/not-a-real-subpkg/deep.go"
full_list="$(printf '%s\n' "$DEEPPATH" | MEEPT_E2E_SCOPE=full bash "$AFFECTED" --list 2>/dev/null)"
direct_list="$(printf '%s\n' "$DEEPPATH" | MEEPT_E2E_SCOPE=direct bash "$AFFECTED" --list 2>/dev/null)"
ok=1
[ -n "$full_list" ] && [ -z "$direct_list" ] || ok=0
check direct_scope_no_fanout "$ok" "full='$(printf '%s' "$full_list" | tr '\n' ',')' direct='$(printf '%s' "$direct_list" | tr '\n' ',')'"

q_full="$(printf 'internal/queue/queue.go\n' | MEEPT_E2E_SCOPE=full bash "$AFFECTED" --list 2>/dev/null | sort | tr '\n' ' ')"
q_direct="$(printf 'internal/queue/queue.go\n' | MEEPT_E2E_SCOPE=direct bash "$AFFECTED" --list 2>/dev/null | sort | tr '\n' ' ')"
ok=1
[ -n "$q_direct" ] && [ "$q_full" = "$q_direct" ] || ok=0
check direct_scope_exact_pkg_selects_own_suites "$ok" "full='$q_full' direct='$q_direct'"

# direct + no match -> smoke fallback DISABLED, exit 0, nothing executed
# (GO_CMD=/usr/bin/false would fail the run if anything launched).
out="$(printf '%s\n' "$DEEPPATH" | MEEPT_E2E_SCOPE=direct MEEPT_E2E_GO_TEST_CMD=/usr/bin/false bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] && printf '%s\n' "$out" | grep -qF "NOTHING selected" || ok=0
check direct_scope_no_smoke_fallback "$ok" "rc=$rc"

# ==========================================================================
# [3] Flake-retry: parallel + build-failure skip (speedup item 3).
# ==========================================================================

cat > "$WORK/stub-buildfail" <<'STUB'
#!/usr/bin/env bash
echo "# pkg"
echo "FAIL	pkg	[build failed]"
exit 2
STUB
chmod +x "$WORK/stub-buildfail"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | MEEPT_E2E_GO_TEST_CMD="$WORK/stub-buildfail" bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" != "0" ] \
    && printf '%s\n' "$out" | grep -qF "SKIPRETRY(build)" \
    && ! printf '%s\n' "$out" | grep -qF "RETRY(flake-check)" || ok=0
check build_failure_retry_skipped "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

cat > "$WORK/stub-flake" <<STUB
#!/usr/bin/env bash
# Fails the FIRST invocation per package arg, passes later ones — an
# offline stand-in for a load-dependent boot flake.
state="$WORK/stub-flake-state"
mk="\$(printf '%s' "\$*" | tr -dc 'a-zA-Z0-9/._' | cksum | tr -d ' ')"
n=0
[ -f "\$state.\$mk" ] && n="\$(cat "\$state.\$mk")"
n=\$((n+1))
printf '%s\n' "\$n" > "\$state.\$mk"
if [ "\$n" -le 1 ]; then
    echo "flaky: boot timeout waiting for daemon"
    exit 1
fi
exit 0
STUB
chmod +x "$WORK/stub-flake"
rm -f "$WORK"/stub-flake-state.*   # the stub keys on the cksum of its pkg arg: clear state between cases
cat > "$WORK/stub-flake-tmp" <<STUB
#!/usr/bin/env bash
# Same fail-once-per-package behavior as stub-flake, PLUS it prints the
# TMPDIR it inherited so the selftest can prove the retry wave runs under
# the fresh isolated dir (issue #235) — or the ambient one when the
# isolation is opted out.
state="$WORK/stub-flake-tmp-state"
mk="\$(printf '%s' "\$*" | tr -dc 'a-zA-Z0-9/._' | cksum | tr -d ' ')"
n=0
[ -f "\$state.\$mk" ] && n="\$(cat "\$state.\$mk")"
n=\$((n+1))
printf '%s\n' "\$n" > "\$state.\$mk"
if [ "\$n" -le 1 ]; then
    echo "flaky: boot timeout waiting for daemon"
    exit 1
fi
# The retry wave's stdout lands in the runner's per-suite log file (only
# cat'd on double failure), NOT on the script's stderr — so report the
# inherited TMPDIR through a file path passed in via the environment.
printf 'runner TMPDIR=%s\n' "\${TMPDIR:-/tmp}" >> "\${STUB_TMPFILE:-/dev/null}"
exit 0
STUB
chmod +x "$WORK/stub-flake-tmp"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | MEEPT_E2E_GO_TEST_CMD="$WORK/stub-flake" MEEPT_E2E_RETRY_SETTLE_SECS=1 bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] \
    && printf '%s\n' "$out" | grep -qF "RETRY(flake-check)" \
    && printf '%s\n' "$out" | grep -qF "passed on re-run" \
    && printf '%s\n' "$out" | grep -qF "RETRY(isolation): settling" \
    && printf '%s\n' "$out" | grep -qE "RETRY\(isolation\): retry wave TMPDIR=.+ \(fresh, isolated\)" || ok=0
check flake_retry_recovers "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# [3b] Issue-#235 retry isolation: the settle delay honors the env override
# (wall time >= settle) and the retry wave's TMPDIR is a FRESH dir that the
# runner process actually inherits (stub prints its own TMPDIR; it must be
# the isolated /tmp/meept-e2e-retry.* dir, not the ambient one, and must
# be gone after the run — the EXIT trap reaps it).
ambient_tmp="$(printf '%s' "${TMPDIR:-/tmp}" | sed 's:/*$::')"
t0="$(date +%s)"
rm -f "$WORK"/stub-flake-tmp-state.* "$WORK/stub-flake-tmp.observed"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | STUB_TMPFILE="$WORK/stub-flake-tmp.observed" MEEPT_E2E_GO_TEST_CMD="$WORK/stub-flake-tmp" MEEPT_E2E_RETRY_SETTLE_SECS=1 MEEPT_E2E_RETRY_PARALLEL=1 bash "$AFFECTED" 2>&1)"; rc=$?
t1="$(date +%s)"
retry_tmp="$(printf '%s\n' "$out" | sed -n 's/^RETRY(isolation): retry wave TMPDIR=\(.*\) (fresh, isolated)$/\1/p' | head -1)"
run_tmp="$(sed -n 's/^runner TMPDIR=//p' "$WORK/stub-flake-tmp.observed" | head -1)"
ok=1
[ "$rc" = "0" ] || ok=0
[ -n "$retry_tmp" ] || ok=0
case "$retry_tmp" in "$ambient_tmp") ok=0 ;; esac   # NOT the ambient TMPDIR
[ "${t1:-0}" -ge $(( ${t0:-0} + 1 )) ] || ok=0      # settle wall >= 1s
# The stub (retry runner) saw exactly the isolated dir, and it is reaped.
[ -n "$run_tmp" ] && [ "$run_tmp" = "$retry_tmp" ] || ok=0
[ ! -d "$retry_tmp" ] || ok=0
check retry_isolation_fresh_tmpdir "$ok" "rc=$rc retry_tmp='$retry_tmp' run_tmp='$run_tmp' wall=$(( ${t1:-0} - ${t0:-0} ))s"

# [3c] Red-proof partner of [3b]: with the isolation OFF
# (MEEPT_E2E_RETRY_ISOLATED_TMPDIR=0) the retry runner inherits the AMBIENT
# TMPDIR — proves the isolated dir in [3b] comes from the new script logic,
# not from the stub or the environment.
rm -f "$WORK"/stub-flake-tmp-state.* "$WORK/stub-flake-tmp.observed"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | STUB_TMPFILE="$WORK/stub-flake-tmp.observed" MEEPT_E2E_GO_TEST_CMD="$WORK/stub-flake-tmp" MEEPT_E2E_RETRY_SETTLE_SECS=1 MEEPT_E2E_RETRY_ISOLATED_TMPDIR=0 bash "$AFFECTED" 2>&1)"; rc=$?
observed_tmp="$(sed -n 's/^runner TMPDIR=//p' "$WORK/stub-flake-tmp.observed" | head -1 | sed 's:/*$::')"
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "RETRY(isolation): settling" || ok=0   # settle still applies
! printf '%s\n' "$out" | grep -qF "retry wave TMPDIR=" || ok=0         # no isolated dir minted
[ "$observed_tmp" = "$ambient_tmp" ] || ok=0                           # runner sees ambient
check retry_isolation_optout_ambient_tmpdir "$ok" "rc=$rc observed='$observed_tmp' ambient='$ambient_tmp' out=$(printf '%s' "$out" | head -c 400)"

cat > "$WORK/stub-alwaysfail" <<'STUB'
#!/usr/bin/env bash
echo "FAIL	pkg	--- regression"
exit 1
STUB
chmod +x "$WORK/stub-alwaysfail"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | MEEPT_E2E_GO_TEST_CMD="$WORK/stub-alwaysfail" bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" != "0" ] && printf '%s\n' "$out" | grep -qF "failed TWICE" || ok=0
check double_failure_still_blocks "$ok" "rc=$rc"

# [3d] Issue-#235 phase 2, PASS-1 TMPDIR isolation: EVERY PASS-1 suite
# invocation mints its OWN fresh /tmp/meept-e2e-pass1.* dir (two suites ->
# two distinct dirs, neither the ambient one), the runner inherits exactly
# the dir announced for its pass, and every dir is reaped by the EXIT trap.
# (Short /tmp path: macOS rejects unix socket binds past ~104 bytes —
# <sandbox>/state/meept.sock must still fit.)
# The stub prints each invocation's inherited TMPDIR to STUB_TMPFILE and
# always exits 0 (no retry wave: this pins PASS 1 only).
cat > "$WORK/stub-printtmp" <<'STUB'
#!/usr/bin/env bash
printf 'invoked pkg=%s TMPDIR=%s\n' "$*" "${TMPDIR:-/tmp}" >> "${STUB_TMPFILE:-/dev/null}"
exit 0
STUB
chmod +x "$WORK/stub-printtmp"
ambient_tmp="$(printf '%s' "${TMPDIR:-/tmp}" | sed 's:/*$::')"
rm -f "$WORK/stub-pass1.observed"
printf 'e2e/suites/smoke/suite_test.go\ne2e/suites/manifest/manifest_test.go\n' | \
  STUB_TMPFILE="$WORK/stub-pass1.observed" MEEPT_E2E_GO_TEST_CMD="$WORK/stub-printtmp" \
  MEEPT_E2E_SCOPE=full bash "$AFFECTED" > "$WORK/pass1.out" 2>&1; rc=$?
announced="$(printf '%s\n' "$(cat "$WORK/pass1.out")" | grep -oE 'PASS1\(isolation\): suite TMPDIR=[^ ]+' | sed 's/^.*TMPDIR=//' | sed 's:/*$::')"
n_minted="$(printf '%s\n' "$announced" | grep -c .)"
ok=1
[ "$rc" = "0" ] || ok=0
[ "$n_minted" = "2" ] || ok=0                                  # one dir PER suite
[ "$(printf '%s\n' "$announced" | sort -u | grep -c .)" = "2" ] || ok=0  # dirs DISTINCT
for d in $announced; do
    case "$d" in "$ambient_tmp") ok=0 ;; esac                   # never the ambient dir
    printf '%s\n' "$d/e2e-affected" | grep -q '/tmp/meept2-' || ok=0
done
# Each invoked runner inherited EXACTLY its announced dir.
invoked_n="$(sed -n 's/^invoked pkg=.* TMPDIR=//p' "$WORK/stub-pass1.observed" | sed 's:/*$::' | sort | tr '\n' ' ')"
want_n="$(printf '%s\n' "$announced" | sort | tr '\n' ' ')"
[ "$invoked_n" = "$want_n" ] || ok=0
# All minted dirs reaped by the EXIT trap.
for d in $announced; do
    [ ! -d "$d" ] || ok=0
done
check pass1_per_suite_fresh_tmpdir "$ok" "rc=$rc minted=$n_minted announced=$(printf '%s' "$announced" | tr '\n' ',') invoked=$invoked_n out=$(head -c 300 "$WORK/pass1.out" | tr '\n' ',')"

# [3e] Red-proof partner: MEEPT_E2E_PASS1_ISOLATED_TMPDIR=0 keeps the
# AMBIENT TMPDIR for every PASS-1 suite and mints nothing — proves the
# fresh dirs in [3d] come from the new script logic.
rm -f "$WORK/stub-pass1.observed"
printf 'e2e/suites/smoke/suite_test.go\ne2e/suites/manifest/manifest_test.go\n' | \
  STUB_TMPFILE="$WORK/stub-pass1.observed" MEEPT_E2E_GO_TEST_CMD="$WORK/stub-printtmp" \
  MEEPT_E2E_SCOPE=full MEEPT_E2E_PASS1_ISOLATED_TMPDIR=0 bash "$AFFECTED" > "$WORK/pass1-off.out" 2>&1; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
! grep -qF "PASS1(isolation)" "$WORK/pass1-off.out" || ok=0     # nothing minted
invoked_all="$(sed -n 's/^invoked pkg=.* TMPDIR=//p' "$WORK/stub-pass1.observed" | sed 's:/*$::' | sort -u)"
[ "$invoked_all" = "$ambient_tmp" ] || ok=0                     # every suite saw ambient
[ "$(grep -c 'invoked pkg=' "$WORK/stub-pass1.observed")" = "2" ] || ok=0  # BOTH suites ran
check pass1_tmpdir_optout_ambient "$ok" "rc=$rc invoked='$invoked_all' ambient='$ambient_tmp'"

# ==========================================================================
# [3f] Issue #235 telemetry (phase 3): per-suite JSONL, victim-rotation
#      summary, and the double-failure attribution verdict. Offline: same
#      stub seams as [3a]-[3e]; the telemetry file is redirected via
#      MEEPT_E2E_TELEMETRY_FILE into $WORK.
# ==========================================================================

# [3f-1] OFF by default: the common path prints NO telemetry line, mints NO
# telemetry file (MEEPT_E2E_TELEMETRY_FILE is ignored unless telemetry is on).
rm -f "$WORK/tel-off.jsonl"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | MEEPT_E2E_GO_TEST_CMD="$WORK/stub-printtmp" \
  MEEPT_E2E_TELEMETRY_FILE="$WORK/tel-off.jsonl" bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
! printf '%s\n' "$out" | grep -q "E2ETELEMETRY\|E2EVICTIM\|E2EATTRIBUTION" || ok=0
[ ! -e "$WORK/tel-off.jsonl" ] || ok=0        # file NOT created when off
check telemetry_off_no_output_no_file "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 200)"

# [3f-2] ON: every PASS-1 suite appends one JSON row (epoch, suite name,
# tier=pass1, verdict, wall), the file starts with the run_start row, and
# stderr carries the greppable E2ETELEMETRY path + per-suite lines.
TEL="$WORK/tel-on.jsonl"
out="$(printf 'e2e/suites/smoke/suite_test.go\ne2e/suites/manifest/manifest_test.go\n' | \
  MEEPT_E2E_TELEMETRY=1 MEEPT_E2E_TELEMETRY_FILE="$TEL" \
  MEEPT_E2E_GO_TEST_CMD="$WORK/stub-printtmp" bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "E2ETELEMETRY(path): $TEL" || ok=0
[ "$(printf '%s\n' "$out" | grep -c 'E2ETELEMETRY(pass1)')" = "2" ] || ok=0
[ "$(grep -c '"event":"run_start"' "$TEL")" = "1" ] || ok=0
[ "$(grep -c '"tier":"pass1"' "$TEL")" = "2" ] || ok=0
grep -q '"suite":"manifest"' "$TEL" || ok=0   # name derived from the dir tail
grep -q '"verdict":"green"' "$TEL" || ok=0
grep -qE '"wall_secs":[0-9]+' "$TEL" || ok=0
# rows are valid JSON lines (python3 is already a hard dep of this script)
python3 -c "
import json,sys
rows=[json.loads(l) for l in open(sys.argv[1]) if l.strip()]
assert any(r.get('suite')=='smoke' and r.get('tier')=='pass1' and r.get('verdict')=='green' for r in rows)
assert all('ts_epoch' in r for r in rows)
" "$TEL" || ok=0
check telemetry_on_jsonl_pass1_rows "$ok" "rc=$rc rows=$(grep -c . "$TEL" 2>/dev/null)"

# [3f-3] Victim-rotation + attribution: a flake (red then green on the
# isolated retry) emits E2EVICTIM with the retried+recovered sets; a
# double failure emits E2EVICTIM with dead= AND the one-line E2EATTRIBUTION
# verdict naming recent commits of the suite + mechanism file.
rm -f "$WORK"/stub-flake-state.*   # fresh flake state: this case needs a fail-once
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | MEEPT_E2E_GO_TEST_CMD="$WORK/stub-flake" \
  MEEPT_E2E_RETRY_SETTLE_SECS=1 MEEPT_E2E_TELEMETRY=1 MEEPT_E2E_TELEMETRY_FILE="$WORK/tel-recover.jsonl" bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qE '^E2EVICTIM: retried=\[e2e/suites/smoke\] recovered=\[ ?e2e/suites/smoke ?\] dead=\[\]' || ok=0
printf '%s\n' "$out" | grep -qF "E2ETELEMETRY(retry): suite=e2e/suites/smoke verdict=recovered" || ok=0
! printf '%s\n' "$out" | grep -q "E2EATTRIBUTION" || ok=0    # no dead -> no attribution
grep -q '"tier":"retry"' "$WORK/tel-recover.jsonl" || ok=0
grep -q '"verdict":"recovered"' "$WORK/tel-recover.jsonl" || ok=0
check telemetry_victim_rotation_recovered "$ok" "rc=$rc ev=$(printf '%s' "$out" | grep -o 'E2EVICTIM.*' | head -c 200)"
cat > "$WORK/stub-alwaysfail-attr" <<'STUB'
#!/usr/bin/env bash
echo "FAIL	pkg	--- regression"
exit 1
STUB
chmod +x "$WORK/stub-alwaysfail-attr"
out="$(printf 'e2e/suites/smoke/suite_test.go\n' | MEEPT_E2E_GO_TEST_CMD="$WORK/stub-alwaysfail-attr" \
  MEEPT_E2E_RETRY_SETTLE_SECS=1 MEEPT_E2E_TELEMETRY=1 MEEPT_E2E_TELEMETRY_FILE="$WORK/tel-dead.jsonl" bash "$AFFECTED" 2>&1)"; rc=$?
ok=1
[ "$rc" != "0" ] || ok=0
printf '%s\n' "$out" | grep -qE '^E2EVICTIM: retried=\[e2e/suites/smoke\] recovered=\[\] dead=\[ ?e2e/suites/smoke ?\]' || ok=0
printf '%s\n' "$out" | grep -qE '^E2EATTRIBUTION: suite=e2e/suites/smoke failed twice' || ok=0
printf '%s\n' "$out" | grep -qE 'recent commits on suite\+mechanism: .*[0-9a-f]{7,}' || ok=0   # verdict NAMES mechanism commits
grep -q '"verdict":"dead"' "$WORK/tel-dead.jsonl" || ok=0
check telemetry_attribution_on_double_failure "$ok" "rc=$rc attr=$(printf '%s' "$out" | grep -o 'E2EATTRIBUTION.*' | head -c 250)"


# ==========================================================================
# [5] Deadcode cache (speedup item 5) — scratch repo + stub deadcode.
# ==========================================================================
DC="$WORK/repo-dc"
scratch_repo "$DC"
mkdir -p "$DC/cmd/a"
plant_growth_gate "$DC"
printf 'module example.com/dc\n\ngo 1.24\n\ntoolchain go1.24.0\n' > "$DC/go.mod"
printf 'package a\n\nfunc Bar() {}\n\nfunc Baz() {}\n' > "$DC/cmd/a/a.go"
( cd "$DC" && git add -A && git commit -q -m base ) >/dev/null 2>&1
cat > "$WORK/dcstub" <<'STUB'
#!/usr/bin/env bash
# Stub deadcode: deterministic output regardless of tree content (the
# cache DIGEST, not this output, is what the test exercises).
if [ "$1" = "-test" ]; then
    printf './cmd/a/a.go:3:2: unreachable func: Bar\n./cmd/a/a.go:5:1: unreachable func: Baz\n'
else
    printf './cmd/a/a.go:3:2: unreachable func: Bar\n'
fi
exit 0
STUB
chmod +x "$WORK/dcstub"
printf './cmd/a/a.go unreachable func: Bar\n./cmd/a/a.go unreachable func: Baz\n' > "$WORK/dc-baseline-test.txt"
printf './cmd/a/a.go unreachable func: Bar\n' > "$WORK/dc-baseline-notest.txt"
printf '' > "$WORK/dc-baseline-empty.txt"
DCCACHE="$WORK/dc-cache"
dc_env_test="$WORK/dc-baseline-test.txt"
dc_env_notest="$WORK/dc-baseline-notest.txt"
dc_run() { # dc_run BASELINE_TEST  (first arg overrides the -test baseline)
    bt="${1:-$dc_env_test}"
    ( cd "$DC" && env \
        GOTOOLCHAIN=local \
        MEEPT_DEADCODE_BIN="$WORK/dcstub" \
        MEEPT_DEADCODE_MAINS="./cmd/a" \
        MEEPT_DEADCODE_BASELINE="$bt" \
        MEEPT_DEADCODE_BASELINE_NOTEST="$dc_env_notest" \
        MEEPT_DEADCODE_FULL_TREE=1 \
        MEEPT_DEADCODE_CACHE_DIR="$DCCACHE" \
        bash "$HOOK_DEADCODE" 2>&1 )
}
r1="$(dc_run)"; rc1=$?
ok=1
[ "$rc1" = "0" ] && printf '%s\n' "$r1" | grep -qF "deadcode cache: MISS" || ok=0
check deadcode_first_run_miss_pass "$ok" "rc=$rc1 out=$(printf '%s' "$r1" | head -c 300)"

r2="$(dc_run)"; rc2=$?
r1_body="$(printf '%s\n' "$r1" | grep -v '^deadcode cache')"
r2_body="$(printf '%s\n' "$r2" | grep -v '^deadcode cache')"
ok=1
[ "$rc2" = "0" ] \
    && printf '%s\n' "$r2" | grep -qF "deadcode cache: HIT" \
    && [ "$r1_body" = "$r2_body" ] || ok=0
check deadcode_second_run_hit_identical "$ok" "rc=$rc2"

# Any .go content change -> MISS.
printf '\n// touched by selftest\n' >> "$DC/cmd/a/a.go"
r3="$(dc_run)"; rc3=$?
ok=1
[ "$rc3" = "0" ] && printf '%s\n' "$r3" | grep -qF "deadcode cache: MISS" || ok=0
check deadcode_go_change_invalidates "$ok" "rc=$rc3 out=$(printf '%s' "$r3" | head -c 200)"

# Fail-closed: a failing verdict (empty -test baseline) must never be
# stored — run it TWICE; both runs exit non-zero (a cached-success replay
# would flip the second to 0).
r4="$(dc_run "$WORK/dc-baseline-empty.txt")"; rc4=$?
r5="$(dc_run "$WORK/dc-baseline-empty.txt")"; rc5=$?
ok=1
[ "$rc4" != "0" ] && [ "$rc5" != "0" ] \
    && printf '%s\n' "$r4" | grep -qF "newly unwired" || ok=0
check deadcode_failure_never_cached_as_success "$ok" "rc4=$rc4 rc5=$rc5"

# ==========================================================================
# [4] Parallel dispatcher (speedup item 4) via MEEPT_HOOKS_SELFTEST seam.
# ==========================================================================
mkhook() { # mkhook NAME SLEEP RC MARKER -> echoes path
    f="$WORK/hook-$1"
    {
        echo '#!/usr/bin/env bash'
        [ "$2" != "0" ] && echo "sleep $2"
        echo "echo $4"
        echo "exit $3"
    } > "$f"
    chmod +x "$f"
    printf '%s' "$f"
}
H1="$(mkhook pass1 2 0 MARK_ONE)"
H2="$(mkhook fail1 0 1 MARK_TWO)"
H3="$(mkhook pass2 2 0 MARK_THREE)"
HNO="$(mkhook nb 0 3 MARK_NB)"

t0=$SECONDS
env MEEPT_HOOKS_SELFTEST=1 \
    MEEPT_HOOKS_SELFTEST_HOOKS="$H1 $H2 $H3" \
    bash "$PRE_COMMIT" > "$WORK/dispatch-a.out" 2>&1
rc_a=$?
wall=$((SECONDS - t0))
n1="$(grep -n 'selftest 1' "$WORK/dispatch-a.out" | head -1 | cut -d: -f1)"
n2="$(grep -n 'selftest 2' "$WORK/dispatch-a.out" | head -1 | cut -d: -f1)"
n3="$(grep -n 'selftest 3' "$WORK/dispatch-a.out" | head -1 | cut -d: -f1)"
ok=1
[ "$rc_a" = "1" ] || ok=0
[ -n "$n1" ] && [ -n "$n2" ] && [ -n "$n3" ] || ok=0
[ "$n1" -lt "$n2" ] 2>/dev/null || ok=0
[ "$n2" -lt "$n3" ] 2>/dev/null || ok=0
grep -qF "FAIL (rc=1)" "$WORK/dispatch-a.out" || ok=0
grep -qF "MARK_THREE" "$WORK/dispatch-a.out" || ok=0
[ "$wall" -lt 4 ] || ok=0
check dispatch_parallel_order_exit_concurrency "$ok" "rc=$rc_a wall=${wall}s n1=$n1 n2=$n2 n3=$n3 (see $WORK/dispatch-a.out)"

env MEEPT_HOOKS_SELFTEST=1 \
    MEEPT_HOOKS_SELFTEST_HOOKS="$H1" \
    MEEPT_HOOKS_SELFTEST_NONBLOCKING="$HNO" \
    bash "$PRE_COMMIT" > "$WORK/dispatch-b.out" 2>&1
rc_b=$?
ok=1
[ "$rc_b" = "0" ] || ok=0
grep -qF "non-blocking" "$WORK/dispatch-b.out" || ok=0
check dispatch_nonblocking_failure_does_not_block "$ok" "rc=$rc_b"

env MEEPT_HOOKS_SELFTEST=1 \
    MEEPT_HOOKS_SELFTEST_HOOKS="$H2 $H1" \
    MEEPT_HOOKS_SELFTEST_SERIAL=1 \
    bash "$PRE_COMMIT" > "$WORK/dispatch-c.out" 2>&1
rc_c=$?
ok=1
[ "$rc_c" = "1" ] || ok=0
grep -qF "blocked at [1/23]" "$WORK/dispatch-c.out" || ok=0
# fail-stop: the second hook must NOT have run.
if grep -qF "MARK_ONE" "$WORK/dispatch-c.out"; then ok=0; fi
check dispatch_serial_failstop "$ok" "rc=$rc_c"

# (4d) PIPELINE-MASK GUARD (2026-11-16 incident: `git commit ... | tail`
# returns TAIL's status — a failed commit nearly read as success).
# Two halves:
#  - behavioral: a blocking-failure dispatch, with its stdout drained
#    through a pipe, must still expose rc=1 via PIPESTATUS[0] (the
#    aggregate exit rides `return`/`exit`, never a pipe stage).
#  - static: no side-effecting command (git/go/make) may be piped into a
#    status-swallowing filter (tail/head) in the dispatch chain files
#    unless the file sets pipefail. Text-book grep loop, no eval.
env MEEPT_HOOKS_SELFTEST=1 \
    MEEPT_HOOKS_SELFTEST_HOOKS="$H2 $H1" \
    bash "$PRE_COMMIT" 2>/dev/null | tail -3 >/dev/null
piped_rc="${PIPESTATUS[0]}"
ok=1
[ "$piped_rc" = "1" ] || ok=0
check dispatch_blocking_rc_survives_output_pipe "$ok" "PIPESTATUS[0]=$piped_rc want=1"

mask_scan_fail=0
mask_probe() { # $1 = file; echoes nothing, returns 0 if a masking line found
    grep -q "pipefail" "$1" && return 1
    grep -vE '^[[:space:]]*#' "$1" \
        | grep -qE '(^|[;&|(]|[[:space:]])(git|go|make)[[:space:]][^|]*\|[[:space:]]*(tail|head)([[:space:]]|$|\))'
}
# Non-vacuity: the probe must catch a planted violation and must not fire
# on the hardened safe forms (PIPESTATUS capture, pipefail-set file).
printf '#!/bin/bash\nset -e\ngit commit -m x | tail -1\n' > "$WORK/mask-probe-bad.sh"
printf '#!/bin/bash\nsome_command | tail -1; rc=${PIPESTATUS[0]}\nset -o pipefail\ngit push | tail -1\n' > "$WORK/mask-probe-ok.sh"
mask_probe "$WORK/mask-probe-bad.sh" || mask_scan_fail=1
! mask_probe "$WORK/mask-probe-ok.sh" || mask_scan_fail=1
for f in "$PRE_COMMIT" "$HOOK_DISPATCH_LIB" "$REPO_ROOT/.githooks/pre-commit-build" \
         "$REPO_ROOT/.githooks/pre-commit-feature-docs" "$REPO_ROOT/.githooks/pre-push" \
         "$REPO_ROOT/.githooks/pre-push-vet" "$REPO_ROOT/.githooks/pre-push-bench"; do
    if mask_probe "$f"; then
        echo "  pipe-masking pattern found in $(basename "$f"):"
        grep -nE '(^|[;&|(]|[[:space:]])(git|go|make)[[:space:]][^|]*\|[[:space:]]*(tail|head)([[:space:]]|$|\))' "$f" | grep -vE ':[[:space:]]*#' | sed 's/^/    /'
        mask_scan_fail=1
    fi
done
[ "$mask_scan_fail" = "0" ] && ok=1 || ok=0
check dispatch_chain_no_sideeffect_pipe_to_filter "$ok" "see lines above"

# ==========================================================================
# [6] Snapshot primitive (speedup item 6): staged bytes, not worktree.
# ==========================================================================
SNAPR="$WORK/repo-snap"
scratch_repo "$SNAPR"
mkdir -p "$SNAPR/pkg"
printf 'module example.com/snap\n\ngo 1.24\n' > "$SNAPR/go.mod"
printf 'package pkg\n\nconst V = "staged"\n' > "$SNAPR/pkg/v.go"
( cd "$SNAPR" && git add -A && git commit -q -m base ) >/dev/null 2>&1
( cd "$SNAPR" && printf 'package pkg\n\nconst V = "STAGED-FOR-COMMIT"\n' > pkg/v.go \
    && git add pkg/v.go ) >/dev/null 2>&1
# sibling session edits the same file UNstaged after the add:
printf 'package pkg\n\nconst V = "sibling-wip-must-not-leak"\n' > "$SNAPR/pkg/v.go"
SNAPD="$WORK/snap-tree"; SNAPIDXF="$WORK/snap-index"
mkdir -p "$SNAPD"
cp "$SNAPR/.git/index" "$SNAPIDXF"
( cd "$SNAPR" && GIT_INDEX_FILE="$SNAPIDXF" git checkout-index -a --prefix="$SNAPD/" ) >/dev/null 2>&1
ok=1
grep -qF "STAGED-FOR-COMMIT" "$SNAPD/pkg/v.go" 2>/dev/null || ok=0
grep -qF "sibling-wip-must-not-leak" "$SNAPD/pkg/v.go" 2>/dev/null && ok=0
check snapshot_yields_staged_not_worktree "$ok" "checkout-index of staged index copy"

# ==========================================================================
# Empty-index no-ops.
# ==========================================================================
ER="$WORK/repo-empty"
scratch_repo "$ER"
mkdir -p "$ER/.githooks" "$ER/e2e" "$ER/docs"
plant_growth_gate "$ER"
printf '{"path_map": {"internal/agent/": ["smoke"]}, "exempt": {}}\n' > "$ER/e2e/manifest.json"
cp "$HOOK_E2E" "$ER/.githooks/pre-commit-e2e"
printf 'x\n' > "$ER/docs/readme.md"
( cd "$ER" && git add -A && git commit -q -m base ) >/dev/null 2>&1
out="$(cd "$ER" && .githooks/pre-commit-e2e 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] && printf '%s\n' "$out" | grep -qF "no staged changes" || ok=0
check gate19_empty_index_noop "$ok" "rc=$rc"

out="$(cd "$ER" && env MEEPT_DEADCODE_BIN="$WORK/dcstub" MEEPT_DEADCODE_MAINS="./cmd/a" \
      MEEPT_DEADCODE_BASELINE="$WORK/dc-baseline-test.txt" \
      MEEPT_DEADCODE_BASELINE_NOTEST="$WORK/dc-baseline-notest.txt" \
      GOTOOLCHAIN=local bash "$HOOK_DEADCODE" 2>&1)"; rc=$?
# empty staged diff + not FULL_TREE -> growth check (no growth) then early
# exit 0 BEFORE reachability analysis
[ "$rc" = "0" ] && ok=1 || ok=0
check gate20_empty_index_noop "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 150)"

# Missing working-tree baseline must not pass. The old script copied nothing
# to an empty file and exited 0. The hook calls the script before the
# no-staged-.go return, so a baseline-only tree with a deleted allow-list
# exits non-zero even when no .go file is staged.
MB="$WORK/repo-missing-base"
scratch_repo "$MB"
plant_growth_gate "$MB"
( cd "$MB" && git add -A && git commit -q -m base ) >/dev/null 2>&1
rm -f "$MB/.githooks/deadcode-baseline.txt"
out="$(cd "$MB" && env MEEPT_DEADCODE_BIN="$WORK/dcstub" MEEPT_DEADCODE_MAINS="./cmd/a" \
      MEEPT_DEADCODE_ALLOW_SKIP=1 GOTOOLCHAIN=local bash "$HOOK_DEADCODE" 2>&1)"; rc=$?
ok=1
[ "$rc" != "0" ] && printf '%s\n' "$out" | grep -qF "working-tree baseline missing" || ok=0
check deadcode_missing_baseline_exits_nonzero "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 200)"

# Baseline-only growth (no staged .go) must not exit 0. The old hook returned
# before any growth check when git diff --cached had no .go path.
GR="$WORK/repo-baseline-growth"
scratch_repo "$GR"
plant_growth_gate "$GR"
( cd "$GR" && git add -A && git commit -q -m base ) >/dev/null 2>&1
printf 'new-unwired\n' >> "$GR/.githooks/deadcode-baseline.txt"
( cd "$GR" && git add .githooks/deadcode-baseline.txt ) >/dev/null 2>&1
out="$(cd "$GR" && env MEEPT_DEADCODE_ALLOW_SKIP=1 GOTOOLCHAIN=local bash "$HOOK_DEADCODE" 2>&1)"; rc=$?
ok=1
[ "$rc" != "0" ] && printf '%s\n' "$out" | grep -qF "growth" || ok=0
check deadcode_baseline_only_growth_exits_nonzero "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 200)"

# ==========================================================================
# [7] Deadcode gate is PACKAGE-AWARE, not path-keyed (issue #297).
# ==========================================================================
# The analyzer emits '<path> unreachable func: <Name>' and the baseline
# stores that line verbatim. A pure same-package file move re-keys <path>
# without adding dead code, which used to read as growth. The comparison
# now matches on (package dir, symbol) as well as verbatim. Baselines are
# never rewritten: the fixtures write theirs under $WORK, not into the repo.
DCM="$WORK/repo-dc-move"
scratch_repo "$DCM"
mkdir -p "$DCM/cmd/a"
plant_growth_gate "$DCM"
printf 'module example.com/dcmove\n\ngo 1.24\n\ntoolchain go1.24.0\n' > "$DCM/go.mod"
printf 'package a\n\nfunc Bar() {}\n' > "$DCM/cmd/a/a.go"
( cd "$DCM" && git add -A && git commit -q -m base ) >/dev/null 2>&1

cat > "$WORK/deadcode-move-stub" <<'STUB'
#!/usr/bin/env bash
# Analyzer stand-in: replay the prepared intersection for this mode so the
# fixture controls exactly which path/symbol pairs the gate compares.
if [ "$1" = "-test" ]; then cat "$DEADCODE_STUB_SET"; else cat "$DEADCODE_SET_NOTEST"; fi
exit 0
STUB
chmod +x "$WORK/deadcode-move-stub"

# Baseline: ParseLogLevel lives in internal/config/schema.go.
# Analysis: the identical symbol now lives in internal/config/schema_validate.go
# — the issue's exact case (same package dir, different file).
dm_base="$WORK/move-baseline.txt"
dm_base_notest="$WORK/move-baseline-notest.txt"
printf 'internal/config/schema.go unreachable func: ParseLogLevel\n' > "$dm_base"
printf 'internal/config/schema.go unreachable func: ParseLogLevel\n' > "$dm_base_notest"
dm_moved="$WORK/move-set-moved.txt"
printf 'internal/config/schema_validate.go:12:2: unreachable func: ParseLogLevel\n' > "$dm_moved"
dm_new="$WORK/move-set-new.txt"
printf 'internal/config/schema_validate.go:12:1: unreachable func: ParseLogLevel\ninternal/config/newfile.go:5:1: unreachable func: BrandNewFunc\n' > "$dm_new"

dm_run() { # dm_run TEST_SET NOTEST_SET [hook args...]
    dm_ts="$1"; dm_ns="$2"; shift 2
    ( cd "$DCM" && env \
        GOTOOLCHAIN=local \
        MEEPT_DEADCODE_BIN="$WORK/deadcode-move-stub" \
        MEEPT_DEADCODE_MAINS="./cmd/a" \
        MEEPT_DEADCODE_BASELINE="$dm_base" \
        MEEPT_DEADCODE_BASELINE_NOTEST="$dm_base_notest" \
        MEEPT_DEADCODE_FULL_TREE=1 \
        MEEPT_DEADCODE_CACHE=0 \
        DEADCODE_STUB_SET="$dm_ts" \
        DEADCODE_SET_NOTEST="$dm_ns" \
        bash "$HOOK_DEADCODE" "$@" ) 2>&1
}

# [7a] Same-package file move -> PASS (no rebaseline, baseline untouched).
out="$(dm_run "$dm_moved" "$dm_moved")"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "no newly unwired code" || ok=0
printf '%s\n' "$out" | grep -qF "ParseLogLevel" && ok=0
check deadcode_same_pkg_move_passes "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# [7b] A genuinely new symbol in the SAME package still blocks (the
# package-aware rule must not absorb new dead code).
out="$(dm_run "$dm_new" "$dm_moved")"; rc=$?
ok=1
[ "$rc" = "1" ] || ok=0
printf '%s\n' "$out" | grep -qF "newly unwired" || ok=0
printf '%s\n' "$out" | grep -qF "BrandNewFunc" || ok=0
printf '%s\n' "$out" | grep -qF "ParseLogLevel" && ok=0
check deadcode_new_symbol_still_blocks "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 400)"

# [7c] --rebaseline on a move-only tree: the re-key is accepted (not
# 'net growth'), the file is written, and it holds the NEW path.
out="$(dm_run "$dm_moved" "$dm_moved" --rebaseline)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "refused" && ok=0
grep -qF "internal/config/schema_validate.go unreachable func: ParseLogLevel" "$dm_base" 2>/dev/null || ok=0
check deadcode_rebaseline_move_accepted "$ok" "rc=$rc baseline=$(cat "$dm_base" 2>/dev/null | tr '\n' ',') out=$(printf '%s' "$out" | head -c 300)"

# [7d] Committed-baseline growth check: re-keying an entry to another file
# in the SAME package is neither growth (1 -> 0) nor shrink...
DGR="$WORK/repo-growth-rekey"
scratch_repo "$DGR"
mkdir -p "$DGR/.githooks" "$DGR/scripts"
cp "$GROWTH_CHECK" "$DGR/scripts/deadcode-baseline-growth-check.sh"
chmod +x "$DGR/scripts/deadcode-baseline-growth-check.sh"
printf 'internal/config/schema.go unreachable func: ParseLogLevel\n' > "$DGR/.githooks/deadcode-baseline.txt"
printf 'internal/config/schema.go unreachable func: ParseLogLevel\n' > "$DGR/.githooks/deadcode-baseline-notest.txt"
( cd "$DGR" && git add -A && git commit -q -m base ) >/dev/null 2>&1
printf 'internal/config/schema_validate.go unreachable func: ParseLogLevel\n' > "$DGR/.githooks/deadcode-baseline.txt"
( cd "$DGR" && git add .githooks/deadcode-baseline.txt ) >/dev/null 2>&1
out="$(cd "$DGR" && bash scripts/deadcode-baseline-growth-check.sh HEAD 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "shrink 0" || ok=0
printf '%s\n' "$out" | grep -qF "growth" && ok=0
check growth_check_same_pkg_rekey_not_growth "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# [7e] ...while a genuinely new symbol in the re-keyed baseline IS growth.
printf 'internal/config/schema_validate.go unreachable func: ParseLogLevel\ninternal/config/schema_validate.go unreachable func: SneakyNewFunc\n' > "$DGR/.githooks/deadcode-baseline.txt"
( cd "$DGR" && git add .githooks/deadcode-baseline.txt ) >/dev/null 2>&1
out="$(cd "$DGR" && bash scripts/deadcode-baseline-growth-check.sh HEAD 2>&1)"; rc=$?
ok=1
[ "$rc" = "1" ] || ok=0
printf '%s\n' "$out" | grep -qF "SneakyNewFunc" || ok=0
printf '%s\n' "$out" | grep -qF "growth is refused" || ok=0
check growth_check_new_symbol_still_growth "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# ==========================================================================
# [8] Error-pattern gate is MOVE-AWARE (issue #300).
# ==========================================================================
# A move-only refactor deletes a line in one file and re-adds it in another
# (usually a new file), so every moved line read as "newly added". The hook
# now skips ADDED lines whose whitespace-normalized text is deleted
# elsewhere in the same staged diff.
EMV="$WORK/repo-err-move"
scratch_repo "$EMV"
mkdir -p "$EMV/.githooks" "$EMV/internal/a" "$EMV/internal/b"
cp "$HOOK_ERRORS" "$EMV/.githooks/pre-commit-errors"
chmod +x "$EMV/.githooks/pre-commit-errors"
printf 'package a\n\nfunc Run() {\n\tconn := openConn()\n\t_ = closeConn(conn)\n}\n' > "$EMV/internal/a/a.go"
printf 'package b\n\nvar Keep = 1\n' > "$EMV/internal/b/b.go"
( cd "$EMV" && git add -A && git commit -q -m base ) >/dev/null 2>&1
# Move the pre-existing ignored-error line out of a.go into b.go, WITH a
# different indentation (normalization must key on code, not columns).
printf 'package a\n\nfunc Run() {\n\tconn := openConn()\n\tif conn != nil {\n\t\treturn\n\t}\n}\n' > "$EMV/internal/a/a.go"
printf 'package b\n\nvar Keep = 1\n\nfunc Close(conn io.Closer) {\n\t\t_ = closeConn(conn)\n}\n' > "$EMV/internal/b/b.go"
( cd "$EMV" && git add internal/a/a.go internal/b/b.go ) >/dev/null 2>&1
out="$(cd "$EMV" && .githooks/pre-commit-errors 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "Ignored error" && ok=0
printf '%s\n' "$out" | grep -qF "patterns look good" || ok=0
check errors_moved_line_passes "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 400)"

# [8a] A brand-new '_ = f()' line (nothing removed) still blocks.
ENW="$WORK/repo-err-new"
scratch_repo "$ENW"
mkdir -p "$ENW/.githooks" "$ENW/internal/a"
cp "$HOOK_ERRORS" "$ENW/.githooks/pre-commit-errors"
chmod +x "$ENW/.githooks/pre-commit-errors"
printf 'package a\n\nfunc Run() {}\n' > "$ENW/internal/a/a.go"
( cd "$ENW" && git add -A && git commit -q -m base ) >/dev/null 2>&1
printf 'package a\n\nfunc Run() {}\n\nfunc Audit() {\n\t_ = writeAudit()\n}\n' > "$ENW/internal/a/a.go"
( cd "$ENW" && git add internal/a/a.go ) >/dev/null 2>&1
out="$(cd "$ENW" && .githooks/pre-commit-errors 2>&1)"; rc=$?
ok=1
[ "$rc" = "1" ] || ok=0
printf '%s\n' "$out" | grep -qF "Ignored error" || ok=0
printf '%s\n' "$out" | grep -qF "writeAudit" || ok=0
check errors_new_ignored_error_still_blocks "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 400)"

# [8b] A moved MULTI-LINE seam call (SetHandler(\n nil,\n)) also passes: the
# removed side goes through the same logical-line join. Moved across a
# package boundary, which is where this shape really appears.
EMS="$WORK/repo-err-seam"
scratch_repo "$EMS"
mkdir -p "$EMS/.githooks" "$EMS/internal/a"
cp "$HOOK_ERRORS" "$EMS/.githooks/pre-commit-errors"
chmod +x "$EMS/.githooks/pre-commit-errors"
printf 'package a\n\nfunc Wire(mgr *Mgr) {\n\tmgr.SetHandler(\n\t\tnil,\n\t)\n}\n\nfunc Keep() {}\n' > "$EMS/internal/a/a.go"
( cd "$EMS" && git add -A && git commit -q -m base ) >/dev/null 2>&1
printf 'package a\n\nfunc Keep() {}\n' > "$EMS/internal/a/a.go"
printf 'package a\n\nfunc Wire(mgr *Mgr) {\n\tmgr.SetHandler(\n\t\tnil,\n\t)\n}\n' > "$EMS/internal/a/wire.go"
( cd "$EMS" && git add internal/a/a.go internal/a/wire.go ) >/dev/null 2>&1
out="$(cd "$EMS" && .githooks/pre-commit-errors 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "placeholder seam" && ok=0
check errors_moved_multiline_seam_passes "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 400)"

# [8c] Scope guard: a line moved OUT of a _test.go file into production code
# is NEW production code, not a move the gate may skip (removals coming from
# test files are not part of the removed set).
ETS="$WORK/repo-err-fromtest"
scratch_repo "$ETS"
mkdir -p "$ETS/.githooks" "$ETS/internal/a"
cp "$HOOK_ERRORS" "$ETS/.githooks/pre-commit-errors"
chmod +x "$ETS/.githooks/pre-commit-errors"
printf 'package a\n\nfunc Run() {}\n' > "$ETS/internal/a/a.go"
printf 'package a\n\nfunc TestRun(t *testing.T) {\n\t_ = pingDB()\n}\n' > "$ETS/internal/a/a_test.go"
( cd "$ETS" && git add -A && git commit -q -m base ) >/dev/null 2>&1
printf 'package a\n\nfunc Run() {\n\t_ = pingDB()\n}\n' > "$ETS/internal/a/a.go"
printf 'package a\n\nfunc TestRun(t *testing.T) {}\n' > "$ETS/internal/a/a_test.go"
( cd "$ETS" && git add internal/a/a.go internal/a/a_test.go ) >/dev/null 2>&1
out="$(cd "$ETS" && .githooks/pre-commit-errors 2>&1)"; rc=$?
ok=1
[ "$rc" = "1" ] || ok=0
printf '%s\n' "$out" | grep -qF "Ignored error" || ok=0
printf '%s\n' "$out" | grep -qF "pingDB" || ok=0
check errors_test_to_prod_move_still_blocks "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 400)"

# ==========================================================================
# issue #235 follow-up: telemetry consumer (scripts/e2e-telemetry-report.sh).
# Fixtures mirror the producer's byte-exact row shape (telemetry_record).
# ==========================================================================

REPORT="$REPO_ROOT/scripts/e2e-telemetry-report.sh"
RFIX="$WORK/report-fixtures"
mkdir -p "$RFIX"
report_row() { # report_row FILE SUITE TIER VERDICT RC [RUN_START]
    f="$1"; s="$2"; t="$3"; v="$4"; rc="$5"; start="${6:-1}"
    if [ "$start" = "1" ]; then
        printf '{"ts_epoch":1,"event":"run_start"}\n' >> "$f"
    fi
    printf '{"ts_epoch":1700000000,"ts":"2026-12-23T00:00:00-0700","suite":"%s","tier":"%s","verdict":"%s","wall_secs":60,"rc":%s}\n' \
        "$s" "$t" "$v" "$rc" >> "$f"
}

: > "$RFIX/rot.1.jsonl"; : > "$RFIX/rot.2.jsonl"; : > "$RFIX/rot.3.jsonl"
report_row "$RFIX/rot.1.jsonl" voice pass1 red 1
report_row "$RFIX/rot.1.jsonl" voice retry recovered 0 0
report_row "$RFIX/rot.1.jsonl" kanban pass1 green 0 0
report_row "$RFIX/rot.2.jsonl" kanban pass1 red 1
report_row "$RFIX/rot.2.jsonl" kanban retry recovered 0 0
report_row "$RFIX/rot.2.jsonl" voice pass1 green 0 0
report_row "$RFIX/rot.3.jsonl" comm pass1 red 1
report_row "$RFIX/rot.3.jsonl" comm retry recovered 0 0
report_row "$RFIX/rot.3.jsonl" voice pass1 green 0 0

: > "$RFIX/stable.1.jsonl"; : > "$RFIX/stable.2.jsonl"
report_row "$RFIX/stable.1.jsonl" voice pass1 red 1
report_row "$RFIX/stable.1.jsonl" voice retry red 1 0
report_row "$RFIX/stable.2.jsonl" voice pass1 red 1
report_row "$RFIX/stable.2.jsonl" voice retry dead 2 0

: > "$RFIX/clean.1.jsonl"
report_row "$RFIX/clean.1.jsonl" voice pass1 green 0
report_row "$RFIX/clean.1.jsonl" kanban pass1 green 0 0

out="$(bash "$REPORT" "$RFIX/rot.1.jsonl" "$RFIX/rot.2.jsonl" "$RFIX/rot.3.jsonl")"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "VERDICT: ROTATING" || ok=0
printf '%s\n' "$out" | grep -qF "voice: 1 run(s)" || ok=0
printf '%s\n' "$out" | grep -qF "kanban: 1 run(s)" || ok=0
printf '%s\n' "$out" | grep -qF "comm: 1 run(s)" || ok=0
check report_rotating_verdict "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

out="$(bash "$REPORT" "$RFIX/stable.1.jsonl" "$RFIX/stable.2.jsonl")"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "VERDICT: STABLE" || ok=0
printf '%s\n' "$out" | grep -qF "voice: victim in 2 run(s)" || ok=0
printf '%s\n' "$out" | grep -qF "real red, NOT load-victim" || ok=0
check report_stable_verdict "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

out="$(bash "$REPORT" "$RFIX/clean.1.jsonl")"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "VERDICT: CLEAN" || ok=0
printf '%s\n' "$out" | grep -qF "victims: none" || ok=0
check report_clean_verdict "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# ==========================================================================
# [9] Issue #294 — post-merge verify = the gate's affected-suite selector.
# Issue #294: scripts/post-merge-verify.sh must select EXACTLY the suites
# the pre-push gate's selector picks for the same diff — no hand-picked
# subset. Cases run in a scratch repo with a fixture manifest so the
# expected selection is known, and drive the REAL .githooks/pre-push-e2e
# ground truth via the same diff|--list pipeline the hook feeds the runner.
# ==========================================================================
PM="$WORK/repo-postmerge"
scratch_repo "$PM"
mkdir -p "$PM/.githooks" "$PM/scripts" "$PM/e2e/suites/smoke" "$PM/internal/agent" "$PM/internal/queue"
cp "$AFFECTED" "$PM/scripts/e2e-affected.sh"
cp "$POSTMERGE" "$PM/scripts/post-merge-verify.sh"
cp "$REPO_ROOT/.githooks/pre-push-e2e" "$PM/.githooks/pre-push-e2e"
chmod +x "$PM/scripts/e2e-affected.sh" "$PM/scripts/post-merge-verify.sh" "$PM/.githooks/pre-push-e2e"
printf 'module example.invalid/pm\n\ngo 1.24\n' > "$PM/go.mod"
# Fixture manifest: fan-out key internal/ (agent+queue suites) + direct keys.
cat > "$PM/e2e/manifest.json" <<'JSON'
{"suites": [
   {"name":"smoke","dir":"e2e/suites/smoke"},
   {"name":"agent-suite","dir":"e2e/suites/agent-suite"},
   {"name":"queue-suite","dir":"e2e/suites/queue-suite"}
 ],
 "path_map": {
   "internal/": ["smoke"],
   "internal/agent/": ["agent-suite"],
   "internal/queue/": ["queue-suite"]
 }}
JSON
printf 'package smoke\n' > "$PM/e2e/suites/smoke/x.go"
( cd "$PM" && git add -A && git commit -q -m base ) >/dev/null 2>&1
# Merge-shaped fixture: two feature commits on top of base (the range a
# campaign post-merge verify sweeps).
printf 'package agent\n' > "$PM/internal/agent/a.go"
( cd "$PM" && git add -A && git commit -q -m feat-agent ) >/dev/null 2>&1
printf 'package queue\n' > "$PM/internal/queue/q.go"
( cd "$PM" && git add -A && git commit -q -m feat-queue ) >/dev/null 2>&1

# (9a) Gate ground truth vs post-merge dry-run on the SAME range. The gate
# (pre-push-e2e) computes `git diff --name-only base..head` and runs it
# through scripts/e2e-affected.sh with scope FORCED full; we reproduce that
# exact selection line for line, and require the dry-run to match.
gate_sel="$(cd "$PM" && git diff --name-only HEAD~2..HEAD | MEEPT_E2E_SCOPE=full bash scripts/e2e-affected.sh --list | sort)"
pm_sel="$(cd "$PM" && bash scripts/post-merge-verify.sh --dry-run HEAD~2 HEAD 2>/dev/null | sort)"
ok=1
[ "$gate_sel" = "agent-suite
queue-suite
smoke" ] || ok=0    # fixture sanity: fan-out selects both keys + ancestor internal/
[ "$pm_sel" = "$gate_sel" ] || ok=0
check postmerge_dryrun_equals_gate_selection "$ok" "gate='$(printf '%s' "$gate_sel" | tr '\n' ',')' pm='$(printf '%s' "$pm_sel" | tr '\n' ',')'"

# (9b) An ambient MEEPT_E2E_SCOPE=direct can NEVER thin the post-merge path
# (same rule as the push gate): with direct ambient, the fan-out suite
# ancestor selection must still appear in the dry-run.
pm_direct="$(cd "$PM" && MEEPT_E2E_SCOPE=direct bash scripts/post-merge-verify.sh --dry-run HEAD~2 HEAD 2>/dev/null | sort)"
ok=1
[ "$pm_direct" = "$gate_sel" ] || ok=0
check postmerge_scope_direct_cannot_thin "$ok" "ambient-direct='$(printf '%s' "$pm_direct" | tr '\n' ',')' gate='$(printf '%s' "$gate_sel" | tr '\n' ',')'"

# (9c) Unmapped Go change (no path_map key covers it): the gate runs the
# SMOKE fallback (non-decorative); the dry-run must say so rather than
# printing an empty selection.
mkdir -p "$PM/pkg/deadweight"
printf 'package deadweight\n' > "$PM/pkg/deadweight/x.go"
( cd "$PM" && git add -A && git commit -q -m orphan ) >/dev/null 2>&1
out="$(cd "$PM" && bash scripts/post-merge-verify.sh --dry-run HEAD~1 HEAD 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] || ok=0
printf '%s\n' "$out" | grep -qF "SMOKE fallback" || ok=0
check postmerge_unmapped_go_smoke_notice "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 300)"

# (9d) No-file range is a no-op with rc 0 (matches the gate's skip path).
out="$(cd "$PM" && bash scripts/post-merge-verify.sh --dry-run HEAD HEAD 2>&1)"; rc=$?
ok=1
[ "$rc" = "0" ] && printf '%s\n' "$out" | grep -qF "no changed files" || ok=0
check postmerge_empty_range_noop "$ok" "rc=$rc out=$(printf '%s' "$out" | head -c 200)"

# ==========================================================================
# bash -n on every touched shell file.
# ==========================================================================
syntax_fail=0
for f in "$PRE_COMMIT" "$HOOK_DISPATCH_LIB" "$HOOK_E2E" "$HOOK_DEADCODE" "$HOOK_ERRORS" \
         "$REPO_ROOT/.githooks/pre-push-e2e" "$AFFECTED" "$POSTMERGE" \
         "$GROWTH_CHECK" "$REPORT" \
         "$SCRIPT_DIR/gates-speedup-selftest.sh"; do
    if ! bash -n "$f" 2>/dev/null; then
        echo "  bash -n FAILED: $f"
        syntax_fail=1
    fi
done
[ "$syntax_fail" = "0" ] && ok=1 || ok=0
check bash_n_all_touched_files "$ok" "see lines above"

# ==========================================================================
echo ""
echo "gates-speedup-selftest: $CASES_RAN case(s) ran — $CASES_OK OK, $CASES_FAIL FAIL."
if [ "$CASES_RAN" -lt "$MIN_CASES" ]; then
    echo "gates-speedup-selftest: NON-VACUITY FLOOR BREACHED — only $CASES_RAN case(s) ran (floor: $MIN_CASES). A battery that skips its cases is a false green. Failing." >&2
    exit 1
fi
if [ "$CASES_FAIL" -ne 0 ]; then
    echo "gates-speedup-selftest: FAIL — $CASES_FAIL case(s) did not match the gate contract." >&2
    exit 1
fi
echo "gates-speedup-selftest: ALL $CASES_RAN CASES PASS."
exit 0
