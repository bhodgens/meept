#!/usr/bin/env bash
#
# post-merge-verify.sh — run the SAME affected-suite selection the pre-push
# gate runs, against a merged range, so a campaign's post-merge "green" is
# earned by the gate's selector instead of a hand-picked suite subset.
#
# Issue #294 root cause: the 20261218 campaign's post-merge verification ran
# only the suites the campaign itself touched (hand-picked), while the
# pre-push gate on the same head ran the FULL affected-suite set and found
# 8 red suites. Verification is only as strong as the suite SELECTION, so
# post-merge verify must invoke the gate's own selection code path — this
# script is that path. It does NOT reimplement selection: it computes the
# merged range's changed paths exactly like .githooks/pre-push-e2e does
# (`git diff --name-only base..head`) and pipes them into the same
# `MEEPT_E2E_SCOPE=full scripts/e2e-affected.sh` call the gate makes (scope
# forced, never thinnable by ambient MEEPT_E2E_SCOPE).
#
# Usage:
#   scripts/post-merge-verify.sh [--dry-run] [BASE [HEAD]]
#
# Arguments:
#   BASE   start of the merged range. Defaults, in order: HEAD^1 when HEAD
#          is a merge commit (the merge's first parent — the tree on main
#          before the merge), else @{upstream} when the branch has one.
#   HEAD   end of the range (default: HEAD).
#
# Options:
#   --dry-run  print the suites the gate selector picks for the range and
#              exit WITHOUT running anything (uses the selector's own
#              --list mode, so the printed set is the set the gate would
#              run).
#
# Env:
#   MEEPT_E2E_SCOPE is FORCED to full here (mirroring pre-push-e2e: an
#   ambient `direct` must never thin a verification sweep). All other
#   scripts/e2e-affected.sh env seams (MEEPT_E2E_GO_TEST_CMD, retries,
#   telemetry) pass through unchanged — this script only supplies the
#   changed-paths input and the forced scope.
#
# bash-3.2 compatible (macOS /bin/bash).

set -u -o pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$REPO_ROOT"

# Toolchain pin identical to .githooks/pre-push-e2e (standalone runs outside
# the make targets have no exported GOTOOLCHAIN).
if [ -z "${GOTOOLCHAIN:-}" ] || [ "${GOTOOLCHAIN:-}" = "auto" ]; then
    export GOTOOLCHAIN="$(sed -n 's/^toolchain[[:space:]]//p' "$PWD/go.mod" 2>/dev/null | head -1)"
fi
if [ -z "${GOTOOLCHAIN:-}" ]; then
    export GOTOOLCHAIN="$(sed -n 's/^go[[:space:]]//p' "$PWD/go.mod" 2>/dev/null | head -1)"
fi

DRY_RUN=0
while [ $# -gt 0 ]; do
    case "$1" in
        --dry-run) DRY_RUN=1 ;;
        -h|--help)
            echo "usage: scripts/post-merge-verify.sh [--dry-run] [BASE [HEAD]]" >&2
            echo "  --dry-run  print the gate-selected suites for the range; run nothing" >&2
            echo "  BASE       default: HEAD^1 on a merge commit, else @{upstream}" >&2
            echo "  HEAD       default: HEAD" >&2
            exit 2
            ;;
        --*)
            echo "post-merge-verify: unknown option: $1" >&2
            exit 2
            ;;
        *) break ;;
    esac
    shift
done

HEAD_REF="${2:-HEAD}"
BASE_REF="${1:-}"

if [ -z "$BASE_REF" ]; then
    # A merge commit's first parent IS the pre-merge state of the target
    # branch — the range a campaign's post-merge verify should sweep.
    nparents="$(git rev-list --parents -n 1 "$HEAD_REF" 2>/dev/null | awk '{print NF-1}')"
    if [ "${nparents:-1}" -gt 1 ]; then
        BASE_REF="$HEAD_REF^1"
    elif BASE_REF="$(git rev-parse --symbolic-full-name '@{u}' 2>/dev/null)" && [ -n "$BASE_REF" ]; then
        :
    else
        echo "post-merge-verify: HEAD is not a merge commit and has no upstream — pass an explicit BASE (the pre-merge main sha)." >&2
        exit 2
    fi
fi

RANGE="$BASE_REF..$HEAD_REF"
if ! git rev-parse --verify -q "$BASE_REF" >/dev/null || ! git rev-parse --verify -q "$HEAD_REF" >/dev/null; then
    echo "post-merge-verify: cannot resolve range $RANGE" >&2
    exit 2
fi

# Changed paths exactly as .githooks/pre-push-e2e computes them per ref.
TMP="$(mktemp "${TMPDIR:-/tmp}/post-merge-verify.XXXXXX")"
trap 'rm -f "$TMP"' EXIT
git diff --name-only "$RANGE" > "$TMP" || exit 1

if [ ! -s "$TMP" ]; then
    echo "post-merge-verify: range $RANGE has no changed files — nothing to do."
    exit 0
fi

echo "post-merge-verify: range $RANGE — $(wc -l < "$TMP" | tr -d ' ') changed file(s); running the pre-push gate's affected-suite selector (MEEPT_E2E_SCOPE=full FORCED)." >&2

if [ "$DRY_RUN" = "1" ]; then
    # The selector's own --list mode: the printed set IS the set the gate
    # would sweep. Nothing is executed.
    selected="$(MEEPT_E2E_SCOPE=full scripts/e2e-affected.sh --list < "$TMP")"
    printf '%s\n' "$selected"
    # The gate's non-decorative fallback (full scope): Go changed but the
    # selector maps no suite -> the real gate run executes the smoke suite.
    # --list does not show the fallback, so name it here; otherwise a
    # dry-run of a fallback range would misleadingly print nothing.
    if [ -z "$selected" ] && git diff --name-only "$RANGE" | grep -q '\.go$'; then
        echo "post-merge-verify: (dry-run) no suite mapped to the range, but Go files changed — the gate run would sweep the SMOKE fallback." >&2
    fi
    exit 0
fi

if ! MEEPT_E2E_SCOPE=full scripts/e2e-affected.sh < "$TMP"; then
    echo "post-merge-verify: FAIL — the gate's affected-suite set is red for $RANGE (issue #294: this is the set a hand-picked subset cannot substitute for)."
    exit 1
fi
echo "post-merge-verify: OK — all gate-selected affected hermetic e2e suites passed for $RANGE."
exit 0
