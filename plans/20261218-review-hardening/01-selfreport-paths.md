# Leaf 01: Self-Report Completion Paths - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (G-INT F1 rows) exist — make them pass. Do NOT weaken gate tests or
> existing h5/stale-completion pins. Do NOT commit. No read_file —
> search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-1 D1/D2 — review-disabled and needs_info paths under
  agent.completion_strict.
- **Dependencies:** G-INT (TESTS_VALIDATED)
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 130 | thinking full
- **Concurrency Group:** A

## Goal

1. Config: `agent.completion_strict` bool default true (internal/config/
   schema.go agent section + Validate + docs/reference row; schema.go is
   HOT — read fresh, smallest possible diff, serialized first in schema
   order).
2. Step model: `Unreviewed bool` persisted column on task_steps (append a
   step to internal/task/migrations.go registry — sequential version,
   ALTER ADD COLUMN) + wire the review-disabled branch
   (internal/agent/tactical.go:2290-2296) to stamp it via the
   terminalizeStepCompleted path.
3. Step lifecycle: add StepNeedsInfo state (step.go:145-154 region); the
   needs_info force-complete (tactical.go:2618-2626) sets it and pushes
   the TASK to StateAwaitingApproval (legal edge exists — transitions.go)
   instead of completing silently.
4. Completion check (tactical.go:2412-2501): under strict, unreviewed
   steps without Evidence rows block completion (evidence read = the
   step.Evidence persisted JSON — mirror ralph_loop hasIndependentCapEvidence
   :376 logic, do not import loop internals).
5. Escalation guard: awaiting_approval tasks get the existing approval
   notification path (task_approval RPC cards) — no new surface.

## Context

- Verified anchors as in G-INT; style: tactical_completion_test.go
- The 2026-11-14 comment in registry.go shows this repo's precedent:
  illegal-edge fixes keep bookkeeping, block transitions — mirror it.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-1] flag name, Unreviewed field, StepNeedsInfo state constant
  (consumed by 02, 12, overwatch attention kinds — names frozen)

### What This Leaf Consumes

- existing step store, transitions, gate machinery

## Amendment A1 (2026-12-18, owner ruling before dispatch)

Open Question 2 ruled: `agent.completion_strict` default TRUE confirmed
(owner answered "true"). T1 scope gains a release-note row: docs/features.md
agent section states the behavior change (tasks with unreviewed,
evidence-less steps no longer auto-complete; rollback via the false flag).
Gate false-side regression pins stay as written.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | config flag + docs + release-note row | internal/config/schema.go; docs/reference row; docs/features.md row | `go test ./internal/config -run TestValidate -count=1` | n/a | green | default true validated |
| T2 | Unreviewed column + migration + stamping | internal/task/step.go (+migrations), internal/agent/tactical.go | `-run TestStrictCompletion_Unreviewed` | was RED | GREEN | strict blocks; non-strict pins old behavior |
| T3 | StepNeedsInfo + task awaiting_approval | step.go, tactical.go | `-run TestStrictCompletion_NeedsInfo` | was RED | GREEN | table |
| T4 | evidence-gated completion check | tactical.go | `-run 'TestStrictCompletion|TestTacticalCompletion'` | was RED | GREEN | existing completion pins stay green |

## Self-Verification Checklist

- [ ] All G-INT F1 tests green; zero edits to *_gate_test.go / existing pins
- [ ] strict=false == byte-identical old behavior (T1 pins)
- [ ] fmt/lint; `go test ./internal/agent ./internal/task -count=1` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tails
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] No assertion weakened anywhere; migration appended not renumbered
- [ ] APPROVED or gaps
