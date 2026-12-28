# Usage Surfaces - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-D4: HTTP session usage endpoint, TUI per-session usage block, Flutter cost column + session detail cost section, plans overview.
- **Dependencies:** 02, 03 REVIEWED
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** C
- **Audit references:** R4

## Goal

Show usage and cost where the operator looks: per-session totals (HTTP + TUI + GUI), cost column on the metrics panel with provenance label, and real plan/task spend (tasks drawer shows real tokenUsage; plans overview shows rollup numbers).

## Context

- HTTP handlers: internal/comm/http/usage_rollup_handler.go:44-75, live_metrics_usage.go:47-70, server.go:2008 route registration.
- TUI: internal/tui/command_handler.go:660-688 (/usage only daemon totals; help claims per-session).
- Flutter: features/metrics/metrics_panel.dart:368-440 (totals+per-model, no cost); sdk_client.dart:1228-1229; session detail dialog; drawer_tasks_tab.dart:1405,1902 renders task/step tokenUsage; plans_tab.dart:468-509 rollup.

## Verified Anchors

- internal/comm/http/server.go:2008; usage_rollup_handler.go:44-75; live_metrics_usage.go:47-70.
- internal/metrics/store.go:1132 SessionCacheStats; llm_calls indexes.
- internal/tui/command_handler.go:660-688, :351-354 help text.
- ui/flutter_ui/lib/features/metrics/metrics_panel.dart:368-440; lib/services/sdk_client.dart:1228-1229; features/home session detail dialog; lib/features/tasks/drawer_tasks_tab.dart:1405,1902.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- GET /api/v1/usage/session/{id}?days=N -> {session_id, totals{calls,input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd,estimated,provider_reported,unpriced}, by_model[...]}.
- TUI /usage prints daemon totals + current-session block.
- Flutter metrics panel cost column (cost_usd + cost_status); session detail cost/tokens section.

### What This Leaf Consumes
- C-D3 llm_calls columns; C-D2 task/step token usage; C-D1 canonical ids.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | HTTP endpoint + metrics store query (UsageBySession) with days filter and provenance breakdown; register route; docs | Modify: internal/comm/http/usage_session_handler.go (new), server.go, internal/metrics/store.go (query only; columns owned by 03), docs | `go test ./internal/comm/http/ ./internal/metrics/ -run 'TestGateUsageSession' -count=1` | route/query missing | pass | Given fixture rows; Then totals+by_model match; session id unknown -> zeros not 500 |
| T2 | TUI /usage adds current-session block (tokens in/out/cached/reasoning + estimated cost) and fixes help text | Modify: internal/tui/command_handler.go (+ tests) | `go test ./internal/tui/ -run 'TestGateUsage' -count=1` | block absent | pass | Given session context; When /usage; Then daemon totals + session block printed |
| T3 | Flutter metrics panel cost column + provenance label; session detail cost/tokens section via GET usage/session; tasks drawer already reads task/step tokenUsage (verify renders non-zero); plans overview uses rollup | Modify: ui/flutter_ui/lib/features/metrics/metrics_panel.dart, session detail dialog, lib/services/sdk_client.dart, tests | `flutter test test/features/metrics/ test/features/home/` | cost column missing | pass | Given fixture; Then cost column renders with status label; session detail shows totals |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go build ./... && go vet ./...` clean; flutter analyze clean on touched files
- [ ] Docs regenerated for new HTTP route (`make docs-generate`, `make docs-check`)
- [ ] No raw hex in Flutter (palette roles only)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-D4 exact JSON shape and query params
- [ ] Every surface reads real columns (no hardcoded zeros)
- [ ] Unknown session returns zeros with 200; bad params 400

Output: APPROVED or gaps.

## Notes

Keep endpoint read-only; no auth model changes (follow existing HTTP handler auth/middleware pattern).
