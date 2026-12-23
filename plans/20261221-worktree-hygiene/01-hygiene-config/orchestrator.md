# Hygiene Config (C1+C7) - Branch Orchestrator

> **For the executing agent:** You dispatch, review in-session, and commit
> this branch's leaves per the root orchestrator (../master.md). Children
> never commit.

## Meta

- **Parent:** ../master.md
- **Contracts owned:** [C1] HygieneConfig block, [C7] absorbed workflow knobs
- **Worktree:** the tree's isolation worktree (see root master.md)

## Goal

The `hygiene` config block exists, loads, validates, ships the ruled
defaults, and every absorbed workflow knob is wired or deprecated with a
warning. Config-facing docs updated in the same commits.

## Interface Contracts (From Parent)

- [C1] `HygieneConfig` struct + defaults + validation (verbatim in
  ../master.md; quote it, never paraphrase).
- [C7] knob disposition: max_worktrees_per_project wired into
  CreateWorktree (limit refused, 0=unlimited); cleanup_orphaned_worktrees
  OR'd into the prune posture; worktree_per_plan and
  worktree_isolation_threshold deprecated via load-time Warn naming the
  hygiene successor; keys stay parseable.

## Child Index

| Child | Scope | Depends on |
|---|---|---|
| 00T-config-gates.md | RED tests for C1/C7 | - |
| 01-config-schema.md | C1 hygiene block + docs | 00T TESTS_VALIDATED |
| 02-knob-disposition.md | C7 wiring/deprecation | 01 |

## Dispatch Protocol

1. Dispatch 00T-config-gates. Validate returned tests against the root's
   Test Gate matrix in-session. Commit gates. Mark TESTS_VALIDATED.
2. Dispatch 01-config-schema. Review in-session (contracts exact, docs
   updated, defaults match). Commit. Then 02-knob-disposition. Review,
   commit.
3. File Discovered-Issues as GitHub issues at discovery.
4. Report branch status to root after each transition.

## Coding Conventions

Per root master.md Coding Conventions section. Config errors fail load
with named errors (the existing json5 loader posture); tilde expansion
matches the fs_roots tilde posture in internal/agent/fence_stage.go.

## Completion Tracking Table

| Child | Status | Commit |
|---|---|---|
| 00T-config-gates | PENDING | - |
| 01-config-schema | PENDING | - |
| 02-knob-disposition | PENDING | - |

## Integration Test Plan

`go build ./...` + `go test ./internal/config/... ./internal/project/...
-count=1` green on the branch tip before reporting COMPLETE upward.

## Review Checklist

- [ ] 00T tests fail RED for missing-symbol reasons only
- [ ] HygieneConfig matches [C1] byte-for-byte (json tags included)
- [ ] Defaults exactly as ruled (warn, unset big root, 14 days)
- [ ] Validation rejects bad closeout_gate with a named error
- [ ] Deprecation Warn fires once at load, names hygiene.* successor
- [ ] docs/agents/configuration.md updated in the config leaf
- [ ] No scope creep beyond C1+C7

## Test Gate

Covered by the root master.md Test Gate matrix rows for C1/C7. This
branch contributes rows 1-2; validate against them.

## Execution Budgets

Per root master.md Execution Budgets table (rows 00T-config-gates,
01-config-schema, 02-knob-disposition).
