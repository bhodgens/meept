# Prune Helper (C5) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks using TDD. Gate
> tests exist (committed). Do NOT commit. Do NOT use read_file on
> existing sources. Write once, never read back.

## Meta

- **Parent:** orchestrator.md (03-closeout-enforcement)
- **Scope:** `meept worktree prune` command + Makefile target
- **Dependencies:** 00T-closeout-gates + 05-audit-cli
- **Estimated Context:** 50K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C (file-disjoint from 07: cmd vs .githooks/Makefile)

## Goal

`meept worktree prune [--dry-run] [--apply]` removes only worktrees
passing the full predicate; dirty-merged and live-merged are refused
under every flag; cleanup order is remove -> prune -> branch -d.

## Context

- cmd/meept/ - beside the audit command from leaf 05
- Reuse 05's classification output as the candidate list - do not
  re-derive merged/clean/live status with different logic

## Verified Anchors

- .githooks/pre-commit-worktree-closeout:33-35 - merge-base ancestor check precedent (grep-confirmed)
- internal/workspace/manager.go:336-393 - Close() removal order precedent (git worktree remove, then rm -rf fallback) (grep-confirmed)

## Interface Contracts (From Parent)

- [C5] verbatim: predicate (merged + clean + not-live + PruneMergedWorktrees
  OR --apply), no --apply = report + exit 0, dirty/live never pruned,
  cleanup order remove -> prune -> branch -d (never -D), `make
  worktree-prune` runs report posture.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Prune command | Create: cmd/meept/ prune command (beside audit) | `go test ./cmd/meept/ -run TestWorktreePrune` | command undefined | predicate + refusals green | [C5] predicate |
| T2 | Config read | Modify: same; reads hygiene.PruneMergedWorktrees + workflow.CleanupOrphanedWorktrees (OR'd) as auto-posture | `go test ./cmd/meept/ -run TestWorktreePrunePredicate` | - | posture honored | Given PruneMergedWorktrees=false, no --apply; Then report-only |
| T3 | Makefile target | Modify: Makefile | `grep -A2 '^worktree-prune:' Makefile` | target missing | target exists | `make worktree-prune` runs the report posture |

## Self-Verification Checklist

- [ ] Gate tests pass unmodified
- [ ] Refusals hold under --apply
- [ ] branch -d only, never -D
- [ ] go build ./... clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify commands + outputs
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched
- [ ] Refusal tests still prove dirty/live NOT pruned under --apply
- [ ] Makefile target is report posture
- [ ] No scope creep

## Notes

Prune consumes 05's classification (import or shell-out per local style
- same binary, so direct call is fine). Do not duplicate the liveness
or ancestor checks.
