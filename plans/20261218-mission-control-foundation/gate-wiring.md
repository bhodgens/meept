# Gate T-G4: Wiring Tests - Test Leaf

> **For the implementing agent:** You write TESTS ONLY. No implementation.
> Tests fail RED for missing-implementation reasons; for the two behavioral
> wirings (09, 11) a RED may be "assertion fails against current code" —
> say so in the report. Do NOT commit. Do NOT use read_file on existing
> source files — explore with search_files or terminal cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for C5: MCP health respawn (09), compress.saved
  publish (11), RecordError production write (10), and a caller-existence
  pin for ExecuteWithRetry (08).
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Concurrency Group:** W1

## Goal

Prove the audit's pitfall-49 findings close: today ExecuteWithRetry has
zero production callers, the MCP health monitor never respawns,
RecordError has test-only callers, and the metrics collector listens to a
bus topic no one publishes.

## Context

- internal/tools/mcp/manager.go — StartHealthMonitor(:248), recordError
  (:314), ServerStatus/StateError(:60); package tests exist under
  internal/tools/mcp (manager tests) — match their fake-client style
- internal/metrics/collector.go:262 — `case "compress.saved":` listener,
  :320 emits `compression.tokens_saved` metric
- internal/metrics/store.go:1141 — RecordError(ctx unused `_`, record)
- internal/tools/registry.go:738 — ExecuteWithRetry

## Verified Anchors

- internal/tools/mcp/manager.go:248-287 — health monitor marks StateError only
- internal/metrics/collector.go:262,320 — dead listener
- internal/metrics/store.go:1141 — RecordError with no production caller

## Interface Contracts (From Parent)

### What This Leaf Exposes

Gate tests: `TestMCPHealthRespawns`, `TestCompressSavedPublished`,
`TestRecordError_Wired`, `TestExecuteWithRetry_HasProductionCaller`.

### What This Leaf Consumes

- [C5] restart policy: max 3 restarts/server/hour then give-up + warn;
  bus payload `{"tokens_saved":N,"session_id":S}` on topic
  `compress.saved`; RecordError gains a ctx param.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | fake MCP client reports dead; after health tick the manager calls restart (bounded counter); after 3 ticks within window it stops and records give-up | Create: internal/tools/mcp/health_respawn_gate_test.go | `go test ./internal/tools/mcp -run TestMCPHealthRespawns -count=1` | current code never respawns (assertion fails) | respawn called, cap honored | Given dead fake; When healthCheck runs x4; Then RestartServer calls==3, then give-up state |
| T2 | agent-loop compression stats path publishes compress.saved with pinned payload; collector consumes -> metric row | Create: internal/agent/compress_saved_gate_test.go | `go test ./internal/agent -run TestCompressSavedPublished -count=1` | topic never published | bus event observed | Given loop with tokens_saved stats + test bus; When flush/stats-read point; Then subscriber receives payload keys |
| T3 | llm retry/failover path calls Store.RecordError (white-box: run the retrying client against a failing fake server, assert error_records rows) | Create: internal/llm/error_record_gate_test.go | `go test ./internal/llm -run TestRecordError_Wired -count=1` | no caller writes the table | row per classified error | Given fake 429-then-success server; When Chat runs retries; Then error_records has provider/retry_attempts populated |
| T4 | static pin: grep-style test asserting at least one non-test caller of Registry.ExecuteWithRetry inside internal/ (use runtime.Caller? no — read dir with os Walk from the package dir, scan for the identifier excluding _test.go and registry.go itself) | Create: internal/tools/retry_caller_gate_test.go | `go test ./internal/tools -run TestExecuteWithRetry_HasProductionCaller -count=1` | zero callers today | >=1 caller found | Given repo layout assumption via env var MEEPT_ROOT (skip with clear message if unset); When scanning internal/; Then a caller exists outside tests/registry |

T4 note: keep the scanner < 40 lines; if path discovery is fragile, pin it
to `os.Getenv("MEEPT_ROOT")` with t.Skip fallback and record that in the
report — the orchestrator prefers a behavioral pin from leaf 08's own test
if the static one is brittle.

## Self-Verification Checklist

- [ ] Four pinned test names present; only *_test.go created
- [ ] Each RED reason matches the audit finding it pins
- [ ] T1 uses fake transport, no real subprocess spawn

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** FAIL lines per test
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Tests pin C5 semantics, not incidental behavior
- [ ] T1 bounded-restart cap matches C5 (3/hour)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
