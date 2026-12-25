# Proposal Type: promote_workflow - Implementation Leaf

> **For the implementing agent:** Implement per C8. Small blast radius,
> shared package — you are the ONLY leaf editing lifecycle files in this
> wave. Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/skills/lifecycle/types.go` + `evolver.go`
  (proposal enum + reflection mapping + candidate handling for the new
  action), plus the reflection-proposer prompt addition so the model can
  actually emit `n8n_promote`.
- **Dependencies:** 00T
- **Estimated Context:** 30K
- **Budget:** wall 20m | tool calls 60 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Make `promote_workflow` a first-class evolver action end-to-end EXCEPT
the actuator (leaf 09 wires ApplyApprovedPlan's dispatch branch to
promotion.PublishApproved; this leaf makes the pipeline CARRY such
proposals to pending_approval plans with the right provenance).

## Context

- C8 mapping table. Existing enum: types.go:164-172. Dispatch switches:
  evolver.go:834-866 (verifyAction) and the processProposal path.
- Find the reflection proposer prompt (grep "skill_create" string
  outside tests — the prompt template enumerates allowed types) and add
  `n8n_promote` with guidance text: propose when the procedure is
  deterministic, schedule/webhook-triggerable, needs retry semantics or
  cursors, and does NOT need per-run judgment; Change field = Workflow
  SDK code fence.
- Candidate extraction: evolverPlanCandidateContent already slices
  "Candidate content:" — works unchanged for code fences. Verify with a
  test, don't assume.
- Verifier gate (verifier.go / verifier_gate_test.go): action
  "promote_workflow" must be recognized (or exempted with comment —
  the skill verifier has no meaning for workflows).

## Verified Anchors

- internal/skills/lifecycle/evolver.go:337,376 (mapReflectionType area)
- internal/skills/lifecycle/types.go:164-172

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `ProposalPromote` const + mapping + prompt + verifier passthrough.
- Proposal id shape unchanged: `evo-promote_workflow-<skill>-<seq>`
  (name-recovery logic in lifecycle must tolerate the longer action
  word — CHECK the sanitize/split code, it is the trap here).

### What This Leaf Consumes

- [C8]

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | enum + mapping | Modify: types.go, evolver.go | `go test ./internal/skills/lifecycle/ -run Promote` | gate fail | evolver_promote_test green + existing mappings byte-unchanged | |
| T2 | proposer prompt | Modify: (prompt file found by grep) | `... -run Reflection` | type unknown | n8n_promote documented in prompt with the when/not-when rule | |
| T3 | id-recovery check | Modify: (proposal id code if needed) | `... -test.v -run IdRoundTrip` | - | evo-promote_workflow-<name>-<n> recovers <name> correctly | the split-trap |
| T4 | plan provenance passthrough | Modify: evolver_plan.go if action allowlist exists | full lifecycle tests | - | promote plan submits -> pending_approval with origin=evolver, action=promote_workflow | bridge (09) depends |

## Self-Verification Checklist

- [ ] full `go test ./internal/skills/lifecycle/ -count=1` green (no regressions)
- [ ] processProposal/apply-path for promote SKIPS skill-writing with a clear "handled by promotion actuator" error if reached (defense: 09 replaces the dispatch before this is ever hit in prod)
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] prompt edit stays in the proposer's format (match surrounding style, quote in report)
- [ ] no change to existing four actions' behavior
- [ ] id-recovery edge tested (action word with underscores vs the split logic)

## Notes

- Keep candidate = SDK code; description/rationale carry the trigger
  intent sentence ("daily digest, schedule") that becomes the plan
  summary line 1.
