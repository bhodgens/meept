# Cost Provenance + Rollup - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-D3: llm_calls cost_status/cost_source columns + populating logic + plan/goal rollup attribution fixes.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** B
- **Audit references:** R4

## Goal

Label every llm_calls cost row with provenance (estimated list-price, provider-reported, unpriced, unknown) and make `/api/v1/usage/rollup` and CostByTask/CostByGoal return real attributed sums once task_id/goal_id/session_id are populated.

## Context

- metrics.db schema/migrations internal/metrics/store.go:270-295, :523-533, :546-558, :611-626; record struct :903-950; RecordLLMCall :956-1017.
- Cost is stamped at call time from models.json5 input_cost/output_cost (providers.go:841-842, resolver.go:2478); ACP can report res.Usage.CostUSD (internal/acp/session.go:389).
- Rollup: internal/metrics/usage_rollup.go:120+; current plan arm joins llm_calls.task_id -> plans.task_id (plans.task_id was always empty) and session fallback joins plans.source_session (gloop_*) to llm_calls.session_id (conv-*). With canonical session ids in 01 and task_id filled on task-scoped calls, attribute plan spend via tasks: llm_calls.task_id -> plans.task_id, and plans.source_session -> session_tasks -> llm_calls.session_id.

## Verified Anchors

- internal/metrics/store.go:270-295, :523-533, :903-950, :956-1017.
- internal/metrics/usage_rollup.go:120+, usage_cost.go:17-32.
- internal/llm/client.go:1399-1400 (CostUSD compute), :3058-3066 (record copy); internal/llm/models.go model price fields; providers.go:841-842; resolver.go:2478.
- internal/acp/session.go:389.
- internal/plan/store_sqlite.go:75-102; internal/plan/manager.go:2023-2024 (plan->task link); internal/task/store.go:139-148 session_tasks.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- llm_calls columns: cost_status TEXT NOT NULL DEFAULT 'unknown' (estimated|provider_reported|unpriced|unknown); cost_source TEXT NOT NULL DEFAULT '' (models_json5|provider|none).
- LLMCallRecord fields CostStatus, CostSource; populated per C-D3 rules.
- Rollup SQL: plan attribution via llm_calls.task_id -> plans.task_id and via plans.source_session -> session_tasks -> llm_calls.session_id; goal attribution via goal_id.

### What This Leaf Consumes
- C-D1 CallScope fields; C-D3; master GC6.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add cost_status/cost_source columns + record fields + migration; populate in recordUsageStore path per rule (priced -> estimated/models_json5; ACP provider cost -> provider_reported/provider; model without price -> unpriced/none; unknown/error -> unknown/none) | Modify: internal/metrics/store.go, internal/llm/client.go, internal/llm/anthropic.go, internal/llm/codex.go, internal/acp/session.go | `go test ./internal/metrics/ ./internal/llm/ -run 'TestGateCost' -count=1` | columns/fields missing | pass | Given each price class; Then stored row has exact enum/source |
| T2 | Fix usage rollup plan/goal attribution SQL: task arm + session_tasks arm + goal arm; remove reliance on plans.task_id being populated by ensuring plan->task link writes task_id (plan manager) | Modify: internal/metrics/usage_rollup.go, usage_cost.go, internal/plan/manager.go | `go test ./internal/metrics/ -run 'TestGateCost|TestPlanRollupAttribution' -count=1` | rollup zero | pass | Given plan linked to task and session with llm_calls rows; Then rollup returns non-zero totals per plan/goal |
| T3 | Populate plans.task_id on the plan->task spawn path (and existing rows backfill where plan has a task relationship caller; idempotent) | Modify: internal/plan/manager.go, internal/plan/store_sqlite.go | `go test ./internal/plan/ -run 'TestGatePlanTaskLink' -count=1` | task_id empty | pass | Given plan spawns task; Then plans.task_id set; rollup matches |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/metrics/... ./internal/plan/... -count=1` green
- [ ] No enum string typos; grep cost_status values match contract exactly
- [ ] Docs for usage rollup updated if documented; `make docs-check` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-D3 exact; provenance labels honest (estimated vs provider_reported vs unpriced)
- [ ] Rollup returns non-zero on fixture for plan AND goal
- [ ] No scope creep into task step pipeline / surfaces

Output: APPROVED or gaps.

## Notes

Keep existing cost_usd semantics; provenance describes how cost_usd was produced.
