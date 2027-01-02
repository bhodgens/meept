#!/usr/bin/env bash
# Delete the merged branches left over from the 2026-12-30/31 GUI + audit work.
# Every branch here is already an ancestor of main (git branch -d refuses anything
# that is not fully merged, so this cannot lose commits).
#
# Run from anywhere:  bash .scratch/cleanup-merged-branches.sh
# Dry run first:      bash .scratch/cleanup-merged-branches.sh --dry-run

set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

DRY=0
[ "${1:-}" = "--dry-run" ] && DRY=1

BRANCHES=(
  # surface-kit wave
  feat/i-kit feat/i-autos feat/i-tools feat/theme-legible
  # contextual moves wave
  feat/x-branches feat/x-changes feat/x-dedupe feat/x-journal feat/x-kanban feat/x-memrev
  # issue fixes
  fix/f-dartdc fix/f-planwt fix/f-caps
  # audit fix wave
  fix/v-wt fix/v-caps fix/v-attn fix/v-kanban fix/v-drawer
  # supporting workstreams
  work/w-audit work/w-orphan work/w-e2e work/w-docs
  # named-branch worktree fix
  fix/z-wtbranch
)

kept=(); gone=()
for b in "${BRANCHES[@]}"; do
  git show-ref --verify --quiet "refs/heads/$b" || continue
  if [ "$DRY" = "1" ]; then
    if git merge-base --is-ancestor "$b" main; then echo "would delete (merged): $b"; else echo "WOULD KEEP (unmerged): $b"; kept+=("$b"); fi
    continue
  fi
  if git branch -d "$b" >/dev/null 2>&1; then gone+=("$b"); else kept+=("$b"); fi
done

if [ "$DRY" = "0" ]; then
  echo "deleted ${#gone[@]} branch(es)"
  [ ${#kept[@]} -gt 0 ] && { echo "kept (not merged, review by hand):"; printf '  %s\n' "${kept[@]}"; }
fi

echo "--- remaining local branches ---"
git branch --format='%(refname:short)' | sed 's/^/  /'
