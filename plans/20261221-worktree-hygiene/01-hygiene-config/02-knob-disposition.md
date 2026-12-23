# Knob Disposition (C7) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks below using TDD.
> The gate tests ALREADY EXIST (committed) - make them pass. Do NOT
> delete, skip, weaken, or rewrite any gate test. Do NOT commit. Do NOT
> use read_file on existing source files. Write files once, never read back.

## Meta

- **Parent:** orchestrator.md (01-hygiene-config)
- **Scope:** wire or deprecate the four dormant workflow knobs
- **Dependencies:** 01-config-schema
- **Estimated Context:** 40K
- **Budget:** wall 15m | tool calls 40 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

max_worktrees_per_project refuses over-limit creation (0 = unlimited);
cleanup_orphaned_worktrees joins the prune posture; the two deprecated
keys emit a load-time Warn naming hygiene.*. Keys stay parseable.

## Context

- internal/config/schema_workflow.go:326-330 - the knobs
- internal/project/worktree.go - CreateWorktree (the wiring point for max)
- Config load path - the Warn site

## Verified Anchors

- internal/config/schema_workflow.go:326-330 (grep-confirmed)
- internal/project/worktree.go:13-75 - CreateWorktree + ReleaseWorktree (grep-confirmed)

## Interface Contracts (From Parent)

- [C7] disposition table (master.md). CreateWorktree refuses past limit
  with a named error; 0 = unlimited. Deprecation Warn fires once at
  load. No key removal, no migration breakage.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Max-worktrees wired into CreateWorktree | Modify: internal/project/worktree.go; Modify: whatever wires config into ProjectManager (locate via grep -n "CreateWorktree" internal/) | `go test ./internal/project/ -run TestMaxWorktreesPerProjectWired` (or the config-side test if the gate landed it there - read the committed gate test to confirm its exact name/location) | limit ignored | limit refused, 0 unlimited | Given max=1, 1 existing; Then named error. Given max=0; Then success |
| T2 | Deprecation warns | Modify: internal/config/ loader (locate the Warn pattern via grep -n "slog.Warn" internal/config/) | `go test ./internal/config/ -run TestWorkflowKnobDeprecationWarns` | no warn | one Warn naming hygiene | Given deprecated keys set; When load; Then Warn names hygiene |

## Self-Verification Checklist

- [ ] Gate tests pass unmodified
- [ ] Keys remain parseable (legacy configs load)
- [ ] go build ./... clean
- [ ] No unrelated workflow schema changes

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify commands + outputs
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched
- [ ] 0=unlimited semantics exact
- [ ] Warn fires once (not per-subconfig)
- [ ] No scope creep

## Notes

Thinking tier low: mechanical wiring to a pinned contract. If
CreateWorktree's callers pass no config today, add the narrowest seam
(a limit parameter or a config field on ProjectManager) - do not
restructure the manager.
