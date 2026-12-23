# Closeout Gates (C4+C5) - Test Gate Leaf

> **For the implementing agent:** TESTS ONLY. Tests must fail RED for
> missing-implementation reasons. Do NOT commit. Do NOT use read_file on
> existing sources. Write once, never read back.

## Meta

- **Parent:** orchestrator.md (03-closeout-enforcement)
- **Scope:** RED tests for the audit CLI classes/exit codes and the prune predicate refusals
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Commit failing tests that pin audit classification, exit-code postures,
and the prune refusals (dirty-merged / live-merged NEVER pruned).

## Context

- cmd/meept/ - where the `worktree` command tree lands (a `worktree.go`
  or similar; grep `cmd.AddCommand` or the command registration pattern
  in cmd/meept/)
- .githooks/pre-commit-worktree-closeout - the hook being upgraded later
- Fixtures: throwaway temp git repos under t.TempDir() with scripted
  worktree states

## Verified Anchors

- .githooks/pre-commit-worktree-closeout:16-35 - the current warn-only logic being superseded (grep-confirmed)
- internal/project/worktree.go:13-75 - CreateWorktree (fixture repos use plain git, not this manager)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Test files (RED):
- cmd/meept/worktree_audit_test.go
    TestWorktreeAuditClassifiesViolations  - merged-present, stale,
                                             dirty-merged, live-merged
    TestWorktreeAuditExitCodes             - off->0 always; warn->0+print;
                                             push->1 on merged-present/stale
    TestWorktreeAuditJSON                  - --json emits one object/line
- cmd/meept/worktree_prune_test.go
    TestWorktreePrunePredicate             - merged+clean+notlive prunable
    TestWorktreePruneRefusesDirtyAndLive   - dirty-merged/live-merged NOT
                                             pruned even with --apply
```

### What This Leaf Consumes

- [C4] and [C5] verbatim (exit codes, class definitions, prune predicate)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Audit classification | Test: cmd/meept/worktree_audit_test.go | `go test ./cmd/meept/ -run TestWorktreeAuditClassifiesViolations` | audit command undefined | classes correct | Given temp repo with one worktree per class; When audit; Then each classified exactly |
| T2 | Exit-code postures | Modify: cmd/meept/worktree_audit_test.go | `go test ./cmd/meept/ -run TestWorktreeAuditExitCodes` | command undefined | postures exact | Given mode=off; Then exit 0 always. mode=warn; Then 0. mode=push + merged-present; Then 1 |
| T3 | JSON output | Modify: cmd/meept/worktree_audit_test.go | `go test ./cmd/meept/ -run TestWorktreeAuditJSON` | command undefined | one JSON object per line | Given violations; When --json; Then parseable lines |
| T4 | Prune predicate + refusals | Test: cmd/meept/worktree_prune_test.go | `go test ./cmd/meept/ -run TestWorktreePrune` | prune command undefined | predicate + refusals green | Given dirty-merged + --apply; Then NOT pruned. Given live-merged + --apply; Then NOT pruned. Given merged+clean+notlive + --apply; Then removed, pruned, branch -d |

## Self-Verification Checklist

- [ ] RED via undefined commands
- [ ] Refusal tests pin BOTH report-only classes under --apply
- [ ] gofmt clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] RED class correct
- [ ] Refusal coverage: dirty-merged AND live-merged under --apply
- [ ] Fixtures use t.TempDir(), no repo-tree writes

## Notes

Liveness detection (live-merged) should be testable with a stub seam -
do not require a real process holding cwd in the fixture. Design the
test to inject the liveness predicate if the real one is hard to stage.
