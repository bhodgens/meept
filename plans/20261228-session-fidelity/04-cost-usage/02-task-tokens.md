# Task Step Token Usage Pipeline - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-D2: step-job envelope carries token_usage; completion path writes Task.TokenUsage + TaskStep.TokenUsage once.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** B
- **Audit references:** R4

## Goal

Feed the existing token_usage columns. Today TaskStep.AddTokenUsage/Task.AddTokenUsage have zero callers and the step-job completion envelope never carries token_usage (F75 comment tactical.go:1847-1850), so all token_usage sums are zero. Emit token_usage from the step executor, carry it on the envelope, and add it to step+task once on completion.

## Context

- Types/enums: internal/task/step.go TokenUsage fields; task/store.go:441 AddTokenUsage; step.go:371 AddTokenUsage; columns step.go:589-593 / store.go:110-148.
- Envelope consumption: internal/agent/tactical.go:1847-1850 comment, :1984-1990 reads execResult.TokenUsage.
- Step execution happens in an isolated LLM conversation; collect usage from the step's llm_calls by its conversation/session id or from the executor's returned usage.

## Verified Anchors

- internal/task/store.go:441 AddTokenUsage; step.go:371 AddTokenUsage; step.go:569-593 columns; step.go:1205 SetSessionID.
- internal/agent/tactical.go:1847-1850,1984-1990; orchestrator_phases.go:145.
- internal/metrics/store.go:956-1017 RecordLLMCall.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- Step job completion envelope field `token_usage` JSON: {input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd}.
- Completion path writes task+step token_usage in one tx; idempotent by step completion state.

### What This Leaf Consumes
- C-D1 CallScope (step execution carries task/session scope so llm_calls rows exist).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Emit token_usage on the step-job result envelope: executor accumulates usage from the step's LLM calls (by step conversation/session id or returned usage) into StepResult.TokenUsage with the contract JSON shape | Modify: internal/agent/tactical.go (envelope construction), step executor result struct | `go test ./internal/agent/ -run 'TestGateTokenUsage|TestEnvelopeTokenUsage' -count=1` | field missing/zero | pass | Given a step that made LLM calls; Then envelope token_usage sums them |
| T2 | Completion path: on step completion add envelope token_usage to task_steps.token_usage and tasks.token_usage via AddTokenUsage in one transaction; idempotent (re-completing same step adds nothing) | Modify: internal/agent/tactical.go, internal/task/store.go (add tx helper if needed) | `go test ./internal/task/ ./internal/agent/ -run 'TestGateTokenUsage|TestAddTokenUsageIdempotent' -count=1` | usage never written / double-added | pass | Given completed step; Then both sums equal envelope once; repeated completion is a no-op |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/task/... ./internal/agent/... -count=1` green (excluding sibling-owned metric tests)
- [ ] No direct SQL duplication of tx logic; reuse AddTokenUsage helpers

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-D2 exact JSON keys; idempotency proven
- [ ] Task and step updated together (atomic)
- [ ] No changes to internal/metrics/*

Output: APPROVED or gaps.

## Notes

If usage must come from metrics.db, prefer passing it back through the executor result rather than querying metrics from the scheduler.
