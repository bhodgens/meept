# Leaf 12: Blocked Task State - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-RTS
> F10. Do NOT weaken transitions_test or dep-cascade pins. Do NOT commit.
> No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-4 — 'blocked' becomes a first-class TaskState.
- **Dependencies:** G-RTS, 02 (REVIEWED — internal/task serialized after it)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 110 | thinking full — vocabulary sweep
- **Concurrency Group:** E2

## Goal

Add StateBlocked to internal/task enum (task.go:18-36 + knownTaskStates +
IsTerminal=FALSE) and transitions (transitions.go: pending->blocked,
planning->blocked, blocked->{executing,cancelled,failed}; executing->
blocked allowed ONLY for dep-cascade-rollback? NO — keep minimal: pin the
gate table exactly; anything wider needs owner approval). Sweep the
blocked-vocabulary split the audit found: (a) FailBlockedDependents
(internal/agent/tactical.go dep cascade :835-870 + validation cascade)
sets StateBlocked instead of leaving dependents pending; (b) metrics
Blocked bool reads the state; (c) goal_tools.go:39 goalPhase 'blocked'
stays (different layer — do NOT merge vocabularies, note in report);
(d) mirror edge in taskTransitions prose + validateTaskStateString set +
tool schema enum (builtin/task.go:214,313); (e) TUI task state rendering
(models/tasks.go:59) gains the label; clients pass strings through —
foundation C3/overwatch unaffected (string passthrough verified).
Unblock path: PromoteReadySteps-adjacent scheduler hook flips
blocked->pending... NO — flip blocked->executing on dep satisfaction in
the same place it promotes (tactical scheduler), document the path.

## Verified Anchors

- task.go:18-36, transitions.go map+prose, builtin/task.go:214/313,
  tui/models/tasks.go:59, tactical.go dep cascade (validation test names:
  TestFailBlockedDependents_PendingDependentTerminalized — KEEP GREEN,
  update expectations to StateBlocked via gate F10 tests)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-4] StateBlocked + edges (frozen)

### What This Leaf Consumes

- existing cascade + promote machinery

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | enum/edges/validation | internal/task/{task,transitions}.go | `go test ./internal/task -run 'TestBlockedState|TestTask_State|TestTask_SetStateChecked' -count=1` | was RED | GREEN | |
| T2 | cascade + promote paths | internal/agent/tactical.go (+scheduler site) | `-run 'TestFailBlockedDependents|TestPromoteReady'` | — | GREEN | updated expectations ONLY where HI-4 demands |
| T3 | schemas + TUI label | builtin/task.go, tui/models/tasks.go | package tests | — | GREEN | |

## Self-Verification Checklist

- [ ] Every state-set mirror updated (grep 'awaiting_approval' for the
      full list of enum-mirror sites; hit each)
- [ ] No terminality change (blocked is non-terminal everywhere)
- [ ] fmt/lint; task/agent/tui packages green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Enum-mirror sweep list:** [every site checked]
3. **Verify output:** tail

## Review Checklist (For Review Agent)

- [ ] Gate table edges EXACT; no silent widening
- [ ] APPROVED or gaps
