#!/usr/bin/env bash
#
# closeout-hook-selftest.sh — offline regression battery for
# .githooks/pre-commit-worktree-closeout [C4 hook clause]. Bash
# 3.2-compatible; git + coreutils only; NO network, NO daemon, NO go build.
#
# What it pins:
#   - warn posture: hook exit 0, violations printed (the observe-only
#     default; via PATH resolution AND via ./bin/meept fallback)
#   - push posture: hook exit 1 with the audit output (commit blocked)
#   - off posture: hook exit 0, silent
#   - binary-absent degradation: PATH stripped + no ./bin/meept -> exit 0,
#     silent (never brick a machine without meept)
#
# The `meept` binary is a STUB installed at the top of the hook's PATH (and
# as ./bin/meept for the fallback case). It replicates runWorktreeAudit's
# contract (cmd/meept/worktree.go): classify linked worktrees as
# merged-present, then apply the posture — warn prints + exit 0, push exits
# 1 on violations, off is silent + exit 0. The stub's default posture comes
# from MEEPT_SELFTEST_GATE (off|warn|push), standing in for the CLI's
# config-driven default (hygiene.closeout_gate) so the hook stays a dumb
# one-command shell-out in every case.
#
# Every case runs in a throwaway repo under a mktemp dir; the whole tree is
# removed on exit. The shared worktree's index is never touched.

set -u

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
HOOK_SRC="$SCRIPT_DIR/../.githooks/pre-commit-worktree-closeout"

TMP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/closeout-hook-selftest.XXXXXX")"
trap 'rm -rf "$TMP_ROOT"' EXIT

PASS=0
FAIL=0

say()  { printf '%s\n' "$*"; }
ok()   { PASS=$((PASS + 1)); say "PASS: $1"; }
bad()  { FAIL=$((FAIL + 1)); say "FAIL: $1"; }

# -----------------------------------------------------------------------------
# Stub audit CLI. Emulates `meept worktree audit` posture semantics.
# -----------------------------------------------------------------------------
write_stub_meept() {
    local dest="$1" # directory to place the stub in
    mkdir -p "$dest"
    cat > "$dest/meept" <<'STUB'
#!/usr/bin/env bash
# stub `meept` — worktree audit posture semantics only.
# Default posture: $MEEPT_SELFTEST_GATE (off|warn|push, default warn),
# standing in for the CLI's config-driven hygiene.closeout_gate default.
set -u
[ "${1:-}" = "worktree" ] && [ "${2:-}" = "audit" ] || exit 2
mode="${MEEPT_SELFTEST_GATE:-warn}"
case "$mode" in off|warn|push) ;; *) exit 2 ;; esac
# Classify: skip the primary worktree (block 1); flag linked worktrees
# whose HEAD is an ancestor of main.
violations=0
path="" head="" n=0 check_current=0
flush() {
    [ "$check_current" = 1 ] || return 0
    [ -n "$path" ] && [ -n "$head" ] || return 0
    [ "$mode" = "off" ] && return 0
    git merge-base --is-ancestor "$head" main 2>/dev/null || return 0
    printf 'merged-present: %s\n' "$path"
    violations=1
}
while IFS= read -r line; do
    case "$line" in
        "worktree "*)
            flush
            n=$((n + 1))
            path="${line#worktree }"
            head=""
            if [ "$n" -eq 1 ]; then check_current=0; else check_current=1; fi
            ;;
        "HEAD "*) head="${line#HEAD }" ;;
    esac
done < <(git worktree list --porcelain 2>/dev/null)
flush
case "$mode" in
    off|warn) exit 0 ;;
    push) [ "$violations" -eq 1 ] && exit 1 || exit 0 ;;
esac
STUB
    chmod +x "$dest/meept"
}

# -----------------------------------------------------------------------------
# Fixture: throwaway repo (main, one empty commit) + a linked worktree whose
# HEAD is merged into main but whose directory still exists.
# -----------------------------------------------------------------------------
make_fixture_repo() {
    local root="$1"
    local repo="$root/repo"
    git -C "$root" init -b main repo >/dev/null || return 1
    git -C "$repo" config user.email "selftest@closeout.invalid"
    git -C "$repo" config user.name "closeout selftest"
    git -C "$repo" commit --allow-empty -m init >/dev/null || return 1
    git -C "$repo" worktree add -b feature/closeout "$root/wt-closeout" >/dev/null 2>&1 || return 1
    git -C "$root/wt-closeout" commit --allow-empty -m "closeout work" >/dev/null || return 1
    git -C "$repo" merge --no-edit feature/closeout >/dev/null || return 1
    printf '%s\n' "$repo"
}

# run_hook REPO PATH [VAR=VAL ...]: invokes the INSTALLED hook from the repo
# cwd under `env -i` (only PATH, HOME, and the given VAR=VAL pairs survive),
# captures combined output + exit code into globals HOOK_OUT/HOOK_RC.
run_hook() {
    local repo="$1" fake_path="$2"
    shift 2
    HOOK_OUT="$(cd "$repo" && env -i PATH="$fake_path" HOME="$repo" "$@" \
        "$repo/.git/hooks/pre-commit-worktree-closeout" 2>&1)"
    HOOK_RC=$?
}

# -----------------------------------------------------------------------------
# Case 1: warn posture via PATH resolution -> exit 0, violation printed.
# -----------------------------------------------------------------------------
case_warn_path() {
    local root="$TMP_ROOT/warn-path"
    mkdir -p "$root"
    write_stub_meept "$root/stubbin"
    local repo
    repo="$(make_fixture_repo "$root")" || { bad "case1 fixture"; return; }
    mkdir -p "$repo/.git/hooks"
    cp "$HOOK_SRC" "$repo/.git/hooks/pre-commit-worktree-closeout"
    chmod +x "$repo/.git/hooks/pre-commit-worktree-closeout"

    # NB: build the path BEFORE the call — a `PATH=... run_hook` prefix does
    # not affect $PATH expansion in the same command line.
    local stubpath="$root/stubbin:$PATH"
    run_hook "$repo" "$stubpath"
    if [ "$HOOK_RC" -eq 0 ] && printf '%s' "$HOOK_OUT" | grep -q '^merged-present: '; then
        ok "warn via PATH: exit 0 + merged-present line"
    else
        bad "warn via PATH: rc=$HOOK_RC out=[$HOOK_OUT]"
    fi
}

# -----------------------------------------------------------------------------
# Case 2: warn posture via ./bin/meept fallback (stub NOT in PATH).
# -----------------------------------------------------------------------------
case_warn_bin() {
    local root="$TMP_ROOT/warn-bin"
    mkdir -p "$root"
    local repo
    repo="$(make_fixture_repo "$root")" || { bad "case2 fixture"; return; }
    write_stub_meept "$root/prefix"
    mkdir -p "$repo/bin" "$repo/.git/hooks"
    cp "$root/prefix/meept" "$repo/bin/meept"
    cp "$HOOK_SRC" "$repo/.git/hooks/pre-commit-worktree-closeout"
    chmod +x "$repo/.git/hooks/pre-commit-worktree-closeout"

    run_hook "$repo" "$root/prefix-nonexistent:/usr/bin:/bin"
    if [ "$HOOK_RC" -eq 0 ] && printf '%s' "$HOOK_OUT" | grep -q '^merged-present: '; then
        ok "warn via ./bin/meept: exit 0 + merged-present line"
    else
        bad "warn via ./bin/meept: rc=$HOOK_RC out=[$HOOK_OUT]"
    fi
}

# -----------------------------------------------------------------------------
# Case 3: push posture (stub default posture = push, standing in for a
# config-driven default) -> exit 1 with the audit output.
# -----------------------------------------------------------------------------
case_push_blocks() {
    local root="$TMP_ROOT/push"
    mkdir -p "$root"
    write_stub_meept "$root/stubbin"
    local repo
    repo="$(make_fixture_repo "$root")" || { bad "case3 fixture"; return; }
    mkdir -p "$repo/.git/hooks"
    cp "$HOOK_SRC" "$repo/.git/hooks/pre-commit-worktree-closeout"
    chmod +x "$repo/.git/hooks/pre-commit-worktree-closeout"

    run_hook "$repo" "$root/stubbin:$PATH" MEEPT_SELFTEST_GATE=push
    if [ "$HOOK_RC" -eq 1 ] && printf '%s' "$HOOK_OUT" | grep -q '^merged-present: '; then
        ok "push: exit 1 with audit output"
    else
        bad "push: rc=$HOOK_RC out=[$HOOK_OUT]"
    fi
}

# -----------------------------------------------------------------------------
# Case 4: off posture -> exit 0, silent.
# -----------------------------------------------------------------------------
case_off_silent() {
    local root="$TMP_ROOT/off"
    mkdir -p "$root"
    write_stub_meept "$root/stubbin"
    local repo
    repo="$(make_fixture_repo "$root")" || { bad "case4 fixture"; return; }
    mkdir -p "$repo/.git/hooks"
    cp "$HOOK_SRC" "$repo/.git/hooks/pre-commit-worktree-closeout"
    chmod +x "$repo/.git/hooks/pre-commit-worktree-closeout"

    run_hook "$repo" "$root/stubbin:$PATH" MEEPT_SELFTEST_GATE=off
    if [ "$HOOK_RC" -eq 0 ] && [ -z "$HOOK_OUT" ]; then
        ok "off: exit 0 silent"
    else
        bad "off: rc=$HOOK_RC out=[$HOOK_OUT]"
    fi
}

# -----------------------------------------------------------------------------
# Case 5: binary absent (no meept in PATH, no ./bin/meept) -> exit 0,
# silent. /usr/bin:/bin is a real PATH with bash for the shebang but no
# meept on it — the exact shape of a collaborator machine without meept.
# -----------------------------------------------------------------------------
case_binary_absent() {
    local root="$TMP_ROOT/absent"
    mkdir -p "$root"
    local repo
    repo="$(make_fixture_repo "$root")" || { bad "case5 fixture"; return; }
    mkdir -p "$repo/.git/hooks"
    cp "$HOOK_SRC" "$repo/.git/hooks/pre-commit-worktree-closeout"
    chmod +x "$repo/.git/hooks/pre-commit-worktree-closeout"

    run_hook "$repo" "/usr/bin:/bin"
    if [ "$HOOK_RC" -eq 0 ] && [ -z "$HOOK_OUT" ]; then
        ok "binary absent: exit 0 silent"
    else
        bad "binary absent: rc=$HOOK_RC out=[$HOOK_OUT]"
    fi
}

# -----------------------------------------------------------------------------
# Case 6 (static): the hook contains no config parsing — no meept.json5
# reference, no --mode flag passed to the audit CLI [C4].
# -----------------------------------------------------------------------------
case_no_config_parsing() {
    if grep -Eq 'meept\.json5|worktree audit +--' "$HOOK_SRC"; then
        bad "no-config-parsing: hook references meept.json5 or passes audit flags"
    else
        ok "no-config-parsing: single dumb shell-out confirmed"
    fi
}

case_warn_path
case_warn_bin
case_push_blocks
case_off_silent
case_binary_absent
case_no_config_parsing

say ""
say "closeout-hook-selftest: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]
