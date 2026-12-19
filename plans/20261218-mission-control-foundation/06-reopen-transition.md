# Leaf 06: Reopen Transition Edge - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> from gate-reopen exist — make F6 green. Do NOT weaken gate tests.
> Do NOT commit. Explore with search_files/terminal cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C4 task half — completed -> executing edge + `Task.Reopen` in
  internal/task (plus the plan mirror edge decision, below).
- **Dependencies:** T-G3 (TESTS_VALIDATED)
- **Estimated Context:** 35K
- **Budget:** wall 15m | tool calls 50 | thinking low — one edge + helper
- **Concurrency Group:** A

## Goal

Add exactly one out-edge from StateCompleted in taskTransitions
(internal/task/transitions.go — the SINGLE enforcement source; the map's
doc comment lists edges in prose — update that string too). Implement
`func (t *Task) Reopen(reason string) error` that goes through the existing
SetStateChecked write path so the task_state_transitions audit row is
written automatically (registry.go:666-692 pattern). Reason is carried on
the task (use an existing notes/last-error-style field if present; else
return it for the caller to persist and note the deviation).

Plan mirror: plan StateCompleted -> {StateConfirmed} only
(internal/plan/transitions.go:64-67). Do NOT add a plan reopen edge in this
leaf — plans reaching completed while a task reopens is coherent (task
re-executes under an approved plan). Record this ruling in the leaf report
so the orchestrator does not "fix" it later.

## Context

- internal/task/transitions.go — taskTransitions map + taskAllows + prose
  edge list at top (~:30-34) + validateTaskStateString
- internal/task/transitions_test.go — TestTask_SetStateChecked pattern
- internal/task/registry.go:666-692 — SetStateChecked write path w/ audit

## Verified Anchors

- internal/task/transitions.go — taskTransitions (StateCompleted absent as
  a key today)
- internal/task/registry.go:666-692 — transition-audited state writes

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C4] `StateCompleted: {StateExecuting}` edge +
  `func (t *Task) Reopen(reason string) error`

### What This Leaf Consumes

- existing SetStateChecked machinery

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add the edge + update prose list | Modify: internal/task/transitions.go | `go test ./internal/task -run 'TestTaskReopen|TestTask_SetStateChecked|TestTask_StateTransitions' -count=1` | edge missing | gate F6 GREEN | Given completed; When taskAllows(completed,executing); Then true; all other new out-edges false |
| T2 | Reopen helper via audited write path | internal/task/task.go (or transitions.go co-located) | gate T1 | undefined | gate GREEN | Given completed task; When Reopen; Then executing + audit row |
| T3 | regression: full task package suite green (no widened edges) | — | `go test ./internal/task -count=1` | — | green | Given auto-complete guard (registry.go:666+); When completed re-set; Then unchanged behavior |

## Self-Verification Checklist

- [ ] Exactly one new out-edge (grep the diff)
- [ ] Gate tests untouched; existing transition tests green
- [ ] fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Edge set == C4 verbatim
- [ ] Audit row written on reopen (query task_state_transitions in test or
      inspect write path)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
