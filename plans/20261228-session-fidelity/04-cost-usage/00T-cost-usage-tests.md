# 00T Cost/Usage Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 04 features F5a-F5d.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R4

## Goal

Author RED tests for call scope attribution, step token_usage pipeline, cost provenance + rollup, and usage HTTP/TUI/GUI surfaces.

## Context

- Targets: internal/llm (scope helpers/client options), internal/agent (loop scope, tactical, handler), internal/task (step/task token usage), internal/metrics (store, usage_rollup), internal/comm/http (usage handlers), internal/tui usage, ui/flutter_ui metrics panel + session detail.

## Verified Anchors

- internal/llm/client.go:1801-1814 attribution; :2014-2025 WithTaskScope/WithAgentScope; :3041,3058-3066 recordUsageStore.
- internal/agent/loop_failover.go:71-89, loop_scope.go:17-30; internal/agent/tactical.go:1847-1850 (F75 comment), :1984-1990.
- internal/task/store.go:441 AddTokenUsage; step.go:371 AddTokenUsage; step.go:539-593 columns.
- internal/metrics/store.go:270-295 llm_calls; :903-950 LLMCallRecord; :956-1017 RecordLLMCall; internal/metrics/usage_rollup.go:120+.
- internal/comm/http/usage_rollup_handler.go:44-75; live_metrics_usage.go:47-70.
- internal/tui/command_handler.go:660-688; ui/flutter_ui/lib/features/metrics/metrics_panel.dart:368-440.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests for C-D1..C-D4 shapes in ../orchestrator.md.

### What This Leaf Consumes
C-D1..C-D4.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Call scope helper tests + canonical session id | Create: internal/llm/scope_gate_test.go | `go test ./internal/llm/ -run 'TestGateScope' -count=1` | helpers undefined | pass | Given ctx with CallScope; Then CallScopeFromContext returns it; conversation-id normalization yields session id contract |
| T2 | Auxiliary caller scope tests | Create: internal/agent/aux_scope_gate_test.go | `go test ./internal/agent/ -run 'TestGateAuxScope' -count=1` | auxiliary calls unscoped | pass | Given memory/consolidation call with ctx scope; Then recorded llm_calls has session/agent |
| T3 | Step token usage tests | Create: internal/task/token_usage_gate_test.go | `go test ./internal/task/ -run 'TestGateTokenUsage' -count=1` | usage never added | pass | Given completed step envelope with token_usage; Then task+step token_usage updated once; retry does not double-add |
| T4 | Cost provenance + rollup tests | Create: internal/metrics/cost_gate_test.go | `go test ./internal/metrics/ -run 'TestGateCost' -count=1` | columns/rollup zero | pass | Given priced/unpriced/provider-reported calls; Then cost_status/source per rule; plan rollup sums match |
| T5 | Usage surface tests | Create: internal/comm/http/usage_session_gate_test.go; internal/tui usage gate test; ui/flutter_ui/test/metrics_gate_test.dart | `go test ./internal/comm/http/ -run 'TestGateUsageSession' -count=1` && flutter test targeted | endpoint/panel missing | pass | Given fixture llm_calls; Then GET usage/session returns totals+by_model; TUI prints session block; Flutter metrics panel shows cost column |

## Self-Verification Checklist

- [ ] Gate tests written; RED output captured
- [ ] No source modified

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] F5a-F5d covered 1:1 with exact field/enum names
- [ ] Tests use fixtures (sqlite temp DBs, fake provider) not a live daemon

Output: APPROVED or gaps.

## Notes

For T5 TUI test, follow existing command_handler test patterns with a fake store returning fixture rows.
