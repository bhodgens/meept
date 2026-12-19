# Gate T-G3: Reopen + Verifier Tests - Test Leaf

> **For the implementing agent:** You write TESTS ONLY. No implementation.
> Tests fail RED for missing-implementation reasons. Do NOT commit. Do NOT
> use read_file on existing source files — explore with search_files or
> terminal cat. Write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for C4: the completed -> executing reopen edge,
  Task.Reopen helper, goal.reopen RPC behavior, and the verifier
  EffectiveModel self-verify default.
- **Dependencies:** none
- **Estimated Context:** 30K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Concurrency Group:** W1

## Goal

Pin reopen semantics chosen by the owner direction (master Open Question 2):
reset-in-place to executing + a revision step carrying the reviewer reason;
plus the verifier-model default change.

## Context

- internal/task/transitions.go — taskTransitions map (StateCompleted has NO
  entry today; every non-terminal state's edges listed ~:46-57); SetStateChecked
  enforces it; tests in transitions_test.go (TestTask_SetStateChecked pattern)
- internal/task/step.go:348-378 — CreateRevisionWithContext (rejected step ->
  revision step with DependsOn original) — pattern to reuse in 07
- internal/agent/verification_config.go — EffectiveModel returns agentModel
  when v.Model empty (:31-36 region)
- internal/plan/transitions.go — plan StateCompleted -> {StateConfirmed} only

## Verified Anchors

- internal/task/transitions.go — taskTransitions (no completed out-edge)
- internal/task/step.go:348-378 — CreateRevisionWithContext
- internal/agent/verification_config.go — EffectiveModel

## Interface Contracts (From Parent)

### What This Leaf Exposes

Gate tests: `TestTaskReopen_CompletedToExecutingAllowed`,
`TestTaskReopen_NonCompletedRejected`, `TestEffectiveModel_PrefersConfiguredTier`,
`TestGoalReopen_SpawnsWithRevision`.

### What This Leaf Consumes

- [C4] `func (t *Task) Reopen(reason string) error` (owner 06);
  taskTransitions gains `StateCompleted: {StateExecuting}`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Reopen on completed task -> StateExecuting, audit transition row written; Reopen on executing/failed/cancelled -> error | Create: internal/task/reopen_gate_test.go | `go test ./internal/task -run TestTaskReopen -count=1` | undefined: Reopen | edges + error | Given completed task; When Reopen("evidence missing"); Then state==executing and task_state_transitions has a row |
| T2 | completed remains the ONLY state Reopen accepts; taskTransitions otherwise unchanged (existing transitions_test.go still passes conceptually — assert full map shape for completed) | same file | same | undefined | single out-edge | Given taskTransitions; When reading StateCompleted edges; Then exactly [executing] |
| T3 | EffectiveModel: v.Model set -> it; empty + supervisor/judge configured -> supervisor; empty + none -> agentModel | Create: internal/agent/effective_model_gate_test.go | `go test ./internal/agent -run TestEffectiveModel_PrefersConfiguredTier -count=1` | behavior wrong today (empty -> agentModel always) | tier preference | Given empty Model + supervisor alias "sup"; When EffectiveModel("worker-m"); Then "sup" |
| T4 | goal.reopen RPC on completed task under a goal: creates revision step (DependsOn original, reason carried) and flips task executing | Create: internal/rpc/goal_reopen_gate_test.go | `go test ./internal/rpc -run TestGoalReopen_SpawnsWithRevision -count=1` | undefined handler | revision + state | Given completed task w/ steps; When goal.reopen w/ reason; Then step count +1, revision_of set, task executing |

## Self-Verification Checklist

- [ ] Four pinned test names present
- [ ] Only *_test.go created
- [ ] T2 asserts the edge set exactly (guards against widening beyond C4)
- [ ] No implementation stubs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** FAIL lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Tests match C4 shape, not a paraphrase
- [ ] No test demands edges master did not choose
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
