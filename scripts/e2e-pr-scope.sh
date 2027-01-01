#!/usr/bin/env bash
#
# e2e-pr-scope.sh — scope a pull request's changed paths against the
# merge-base with its base branch and hand them to scripts/e2e-affected.sh
# (the single source of truth for the changed-path -> e2e-suite mapping in
# e2e/manifest.json).
#
# Why: pushes to main run the FULL hermetic tier; a PR should run only the
# suites its diff can affect. The diff base must be merge-base(HEAD, base),
# NOT the base branch tip: a base branch that moved ahead after the PR
# forked must not pull its own changes into the PR's suite selection.
#
# Usage:
#   scripts/e2e-pr-scope.sh [--base-ref <ref>] [--list] [--paths]
#
# Options:
#   --base-ref <ref>  ref to resolve merge-base(HEAD, ref) against
#                     (default: origin/main)
#   --list            print the affected suite names only (runs nothing;
#                     forwards --list to scripts/e2e-affected.sh)
#   --paths           print the changed paths (merge-base diff), one per
#                     line, and run nothing. The CI sharded selector consumes
#                     this: changed paths -> scripts/e2e-affected-packages.py
#                     -> E2E_PACKAGES_FILE for make e2e-fast-shard.
#   -h, --help        this usage
#
# Modes:
#   (default)  pipe `git diff --name-only <merge-base> HEAD` into
#              scripts/e2e-affected.sh, which runs the affected suites.
#              MEEPT_E2E_GO_TEST_CMD / MEEPT_E2E_SCOPE and the other
#              e2e-affected.sh env seams are honored through it.
#   --list     same pipe with `--list` (suite names on stdout).
#   --paths    changed paths on stdout; scripts/e2e-affected.sh is not called.
#
# Git runs in the repository that contains the current directory (CI runs it
# at the checkout root; the offline selftest runs it inside a scratch repo).
# When the current directory is not inside a git work tree, the repository
# containing this script is used.
#
# Exit codes:
#   0   success (when scripts/e2e-affected.sh runs, its exit status)
#   2   merge-base(HEAD, base-ref) cannot be resolved (unknown ref, shallow
#       clone without the base history, unfetched fork PR base) — or a usage
#       error. The caller MUST fall back to the FULL suite: an unresolvable
#       base is never "no suite affected", so it must never silently select
#       zero suites.
#   1   git diff failed for another reason
#
# bash 3.2 compatible (macOS /bin/bash); needs git + bash only.

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
AFFECTED="$REPO_ROOT/scripts/e2e-affected.sh"

BASE_REF="origin/main"
LIST=0
PATHS_ONLY=0

usage() {
    echo "usage: scripts/e2e-pr-scope.sh [--base-ref <ref>] [--list] [--paths]" >&2
    echo "  --base-ref <ref>  base ref for merge-base(HEAD, ref) (default: origin/main)" >&2
    echo "  --list            print affected suite names only (e2e-affected.sh --list)" >&2
    echo "  --paths           print the changed paths (merge-base diff), run nothing" >&2
    exit 2
}

while [ $# -gt 0 ]; do
    case "$1" in
        --base-ref)
            [ $# -ge 2 ] || usage
            BASE_REF="$2"
            shift
            ;;
        --base-ref=*)
            BASE_REF="${1#--base-ref=}"
            ;;
        --list)    LIST=1 ;;
        --paths)   PATHS_ONLY=1 ;;
        -h|--help) usage ;;
        *)
            echo "e2e-pr-scope: unknown argument: $1" >&2
            usage
            ;;
    esac
    shift
done

if [ -z "$BASE_REF" ]; then
    echo "e2e-pr-scope: --base-ref must not be empty" >&2
    usage
fi

if [ ! -f "$AFFECTED" ]; then
    echo "e2e-pr-scope: cannot find $AFFECTED" >&2
    exit 1
fi

# Run git in the repository that contains the current directory (selftest
# scratch repos rely on this); fall back to this script's repo when cwd is
# outside any git work tree.
if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    GIT_ROOT="$(git rev-parse --show-toplevel 2>/dev/null)"
else
    GIT_ROOT="$REPO_ROOT"
fi
cd "$GIT_ROOT" || exit 1

# Resolve the merge-base. An unknown base ref or a shallow/blobless clone
# that lacks the common ancestor both land here -> exit 2 (the caller runs
# the full suite instead of guessing).
base="$(git merge-base HEAD "$BASE_REF" 2>/dev/null)"
if [ -z "$base" ]; then
    echo "e2e-pr-scope: cannot resolve merge-base(HEAD, $BASE_REF); caller must fall back to the full e2e suite (exit 2)" >&2
    exit 2
fi

paths="$(git diff --name-only "$base" HEAD 2>/dev/null)"
rc=$?
if [ "$rc" -ne 0 ]; then
    echo "e2e-pr-scope: git diff --name-only $base HEAD failed (rc=$rc)" >&2
    exit 1
fi

npaths=0
if [ -n "$paths" ]; then
    npaths="$(printf '%s\n' "$paths" | grep -c .)"
fi
echo "e2e-pr-scope: merge-base(HEAD, $BASE_REF) = $base; $npaths changed path(s)" >&2

if [ "$PATHS_ONLY" = "1" ]; then
    if [ "$npaths" -gt 0 ]; then
        printf '%s\n' "$paths"
    fi
    exit 0
fi

if [ "$npaths" -gt 0 ]; then
    if [ "$LIST" = "1" ]; then
        printf '%s\n' "$paths" | bash "$AFFECTED" --list
    else
        printf '%s\n' "$paths" | bash "$AFFECTED"
    fi
else
    if [ "$LIST" = "1" ]; then
        : | bash "$AFFECTED" --list
    else
        : | bash "$AFFECTED"
    fi
fi
exit $?
