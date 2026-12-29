# 04 Cost/Usage Attribution + Display - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 5 leaf documents (00T gate + 4 implementation)
- **Scope:** Make token usage and cost accurate and visible: full call attribution, task/step token_usage pipeline, cost provenance + rollup correctness, and per-session/per-task/per-plan display surfaces.

## Goal

`llm_calls` collects tokens and cost per call, but live data shows task_id/goal_id empty on 100% of 16,806 rows, task_steps.token_usage always zero (step-job envelope never carries it - F75), plan rollups structurally zero (plan source_session gloop_* vs session conv-*; plans.task_id empty), no session spend view, and no cost column on the metrics panel. This branch fixes producer attribution for every LLM call (including auxiliary callers), feeds task/step token_usage from the step-job envelope, adds cost_status/cost_source provenance, makes the plan/goal rollups return real numbers, and adds session/task/plan cost displays in HTTP, TUI, and Flutter.

## Architecture

- Attribution travels with context: a single `llm.CallScope{SessionID, TaskID, GoalID, AgentID}` set by agent/task/dispatcher scopes; every caller that invokes Chat passes a scoped ctx. Canonical `SessionID` is ALWAYS the session id (`session-*`), resolved at the boundary; never a conversation id.
- `llm_calls` gains `cost_status` + `cost_source` set at record time from the pricing lookup; list-price estimate => estimated/models_json5; provider-reported (ACP) => provider_reported/provider; no price row => unpriced/none.
- Task pipeline: step-job completion envelope carries `token_usage`; scheduler/completion path adds it to the step and the task (single writer Transaction).
- Rollups: `/api/v1/usage/rollup` attributes plan spend via llm_calls.task_id -> plans.task_id and via plans.source_session -> session_tasks -> llm_calls.session_id; CostByGoal works once goal_id is populated.
- Surfaces: HTTP `/api/v1/usage/session/{id}`; TUI `/usage` session block; Flutter metrics panel cost column + session detail cost/tokens; plans overview uses rollup.

File ownership: leaf 01 owns internal/llm/client.go scope helpers + agent loop scope stamping + auxiliary caller fixes; leaf 02 owns internal/task/* + internal/agent/tactical.go step envelope; leaf 03 owns internal/metrics/* (store schema, record fields, rollup SQL); leaf 04 owns internal/comm/http usage handlers, internal/tui usage, ui/flutter_ui metrics/session detail. Leaf 01 executes before 02/03 because record-field and call-site changes meet at metrics/store.go (03) - leaf 01 may only add the CALLER side; internal/metrics/store.go edits belong to 03.

## Interface Contracts

### C-D1: Call attribution (master GC6; owner 01-call-attribution.md)

```
// internal/llm/scope.go (new)
type CallScope struct { SessionID, TaskID, GoalID, AgentID string }
func WithCallScope(ctx context.Context, s CallScope) context.Context
func CallScopeFromContext(ctx context.Context) CallScope
// Existing WithTaskScope/WithAgentScope remain and populate the same scope fields.
// Rule: recordUsageStore prefers ctx scope; session id is canonical session-* id (never conv-*);
// auxiliary callers (memory consolidation/distill/bridges, title gen, compression, vision) pass ctx scope or
// derive from the originating session context; every Chat call in production therefore logs a session_id.
```

### C-D2: Task token usage (GC6; owner 02-task-tokens.md)

```
// internal/task: TokenUsage JSON {input_tokens,output_tokens,cached_tokens,reasoning_tokens int64, cost_usd float64}
// Step-job completion envelope gains token_usage; completion handler adds it to task_steps.token_usage and tasks.token_usage
//   via existing AddTokenUsage (task/store.go:441, step.go:371) in one tx; double-add prevented by step completion idempotency.
```

### C-D3: Cost provenance + rollup (GC6; owner 03-cost-provenance-rollup.md)

```
// metrics.db llm_calls additive columns:
//   cost_status TEXT NOT NULL DEFAULT 'unknown'   // estimated|provider_reported|unpriced|unknown
//   cost_source TEXT NOT NULL DEFAULT ''          // models_json5|provider|none
// Population: priced model list-price => estimated/models_json5; provider-reported cost (ACP) => provider_reported/provider;
//   model present but no price entry => unpriced/none; unknown model/error => unknown/none.
// Rollup: /api/v1/usage/rollup joins llm_calls by task_id to plans.task_id, and by session_id to plans.source_session
//   (with session_tasks join when plan->task->session); CostByTask/CostByGoal return real sums once populated.
```

### C-D4: Usage surfaces (GC6; owner 04-usage-surfaces.md)

```
// HTTP GET /api/v1/usage/session/{id}?days=N -> {
//   session_id, totals:{calls,input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd,estimated,provider_reported,unpriced},
//   by_model:[{model_id,provider,calls,input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd,cost_status}] }
// TUI /usage: daemon totals + current-session block (tokens in/out/cached/reasoning + cost estimate).
// Flutter: metrics panel cost column (cost_usd + cost_status label); session detail cost/tokens section; tasks drawer shows real step/task tokenUsage.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-cost-usage-tests.md | leaf (test gate) | none | 40K | Gate |
| 01 | 01-call-attribution.md | leaf | 00T validated | 70K | A |
| 02 | 02-task-tokens.md | leaf | 01 REVIEWED | 60K | B |
| 03 | 03-cost-provenance-rollup.md | leaf | 01 REVIEWED | 70K | B |
| 04 | 04-usage-surfaces.md | leaf | 02, 03 REVIEWED | 70K | C |

Group B leaves are file-disjoint (02: internal/task + internal/agent/tactical.go; 03: internal/metrics/*).

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-cost-usage-tests.md; validate; commit; TESTS_VALIDATED.

### Phase 1: 01-call-attribution
One task. Contract C-D1; do not edit internal/metrics/store.go (leaf 03 owns it; if a record-struct field is needed, 03 adds it in wave B and 01 uses existing RecordLLMCall fields only - session_id/task_id/goal_id/agent_id already exist).

### Phase 2: Group B (02 ∥ 03)
One wave, two tasks. 02 owns task+step pipeline; 03 owns metrics schema/provenance/rollup.

### Phase 3: 04-usage-surfaces
After 02 and 03 REVIEWED. Contract C-D4.

### Phase 4: Review, Commit, Integrate
In-session review; stage exact files; commit; branch Integration Test Plan; docs regen; report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-D1..C-D4 exact; cost_status enum and cost_source values exact
- [ ] Auxiliary callers carry scope (grep every Chat(ctx, call site or wrapper)
- [ ] task_steps/tasks token_usage non-zero after a fixture step completes; no double-add on retry
- [ ] Rollup SQL returns fixture plan spend; no structural-zero path left
- [ ] Surfaces: HTTP/TUI/GUI all read real data; cost labeled estimated vs provider-reported
- [ ] No unwired columns; docs regenerated; no debug artifacts

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- Metrics migrations additive via migrationAddColumn pattern.
- Money in USD float64 as existing; no new currency types.
- Flutter palette roles only; widget tests for changed panels.
- Docs: regenerate docs for changed RPC/HTTP/exported surfaces; `make docs-check`.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R4 | "cost/usage: how are we displaying these... should be collected" | leaves 01-04 | 00T gate |
| R12 | defaults accepted (cost provenance columns on llm_calls) | C-D3 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-cost-usage-tests.md | COMPLETE | 1 | landed 0d373c35a |
| 01-call-attribution.md | COMPLETE | 1 | landed 26ca880f7 |
| 02-task-tokens.md | COMPLETE | 1 | landed 0d373c35a |
| 03-cost-provenance-rollup.md | COMPLETE | 1 | landed 0d373c35a |
| 04-usage-surfaces.md | COMPLETE | 1 | landed 0d373c35a |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-cost-usage-tests | 20m | 70 | full | none |
| 01-call-attribution | 30m | 120 | full | agent loop tests (~5m) |
| 02-task-tokens | 25m | 100 | full | task suite (~3m) |
| 03-cost-provenance-rollup | 30m | 110 | full | metrics suite (~3m) |
| 04-usage-surfaces | 30m | 110 | full | flutter targeted tests (~5m) |

Dispatch policy: one wave per group; stall-watchdog default; declared suites are gate exceptions.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/llm/... ./internal/agent/... ./internal/task/... ./internal/metrics/... -count=1` green.
3. Fake LLM + one task step fixture: every llm_calls row has session_id (session-*), task_id, goal_id, agent_id; cost_status estimated for priced model, unpriced for unpriced; task_steps.token_usage and tasks.token_usage non-zero.
4. HTTP: GET /api/v1/usage/session/{id} returns totals matching the fixture; GET /api/v1/usage/rollup attributes the plan's spend (non-zero).
5. Flutter widget tests: metrics panel shows cost column values; session detail cost section renders.
6. Auxiliary caller smoke: memory consolidation path emits llm_calls with the originating session scope.

## Test Gate

Test leaf: 00T-cost-usage-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F5a | Every call scoped (session/task/goal/agent), canonical session id | C-D1 | TestCallScopeContext, TestAuxCallerScoped, TestCanonicalSessionID | n/a | VALIDATED |
| F5b | Step token_usage pipeline feeds task+step once | C-D2 | TestStepTokenUsageEnvelope, TestAddTokenUsageIdempotent | n/a | VALIDATED |
| F5c | cost_status/cost_source population + rollup matches | C-D3 | TestCostProvenance, TestPlanRollupAttribution | n/a | VALIDATED |
| F5d | HTTP/TUI/GUI usage surfaces | C-D4 | TestUsageSessionHTTP, TUI usage test, Flutter widget tests | n/a | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- None blocking. Old rows with empty task_id/goal_id are not backfilled (data was never recorded); new calls populate.

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
