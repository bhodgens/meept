# Leaf 02: CompleteJob Evidence Gate - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (G-INT F1 TestStrictCompletion_CountOnly) exist — make them pass. Do NOT
> weaken tests. Do NOT commit. No read_file — search_files/cat. Write once,
> stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-1 D3 — count-only auto-complete in task registry.
- **Dependencies:** G-INT, 01 (REVIEWED — shares HI-1 flag + evidence
  helper vocabulary)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Concurrency Group:** A2 (internal/task after 01)

## Goal

`Registry.CompleteJob` (internal/task/registry.go:672+): keep the
legal-transition guard shipped 2026-11-14, add the evidence condition —
under agent.completion_strict, the auto-complete from a legal source
state additionally requires `task.AllStepsHaveTerminalEvidence()` (new
helper in internal/task: every terminal step either carries Evidence rows
or was explicitly review-skipped via Unreviewed=false-completed… — resolve
the exact predicate against leaf 01's semantics at the seam; D3 gate test
pins the outcome). No steps at all (legacy jobs-only tasks): fall back to
today's count rule + slog.Info marker (audit trail), so non-step workloads
do not deadlock.

## Context

- internal/task/registry.go:666-697 + its 2026-11-14 comment
- internal/task/step.go evidence persistence (step.Evidence JSON :487+)
- tests: registry_completejob_pin_test.go (existing pins — keep green)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `func (t *Task) AllStepsHaveTerminalEvidence() bool` (name frozen —
  12 and overwatch attention kinds read it)

### What This Leaf Consumes

- [HI-1] completion_strict flag + Unreviewed field (01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | helper + registry condition | internal/task/task.go, registry.go | `go test ./internal/task -run 'TestStrictCompletion_CountOnly|TestRegistry|TestCompleteJob' -count=1` | was RED | GREEN | legacy fallback case included |
| T2 | strict=false pins old behavior | same | same | — | GREEN | |

## Self-Verification Checklist

- [ ] Existing CompleteJob pins green; gate green; no step-store schema
      change here (01 owns the column)
- [ ] fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Predicate decision:** [exact D3 predicate chosen + why]

## Review Checklist (For Review Agent)

- [ ] Jobs-only legacy path cannot silently complete under strict without
      the Info marker
- [ ] APPROVED or gaps
