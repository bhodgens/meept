# 00T Lifecycle Mechanisms Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 07 features F8a-F8f.
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R9

## Goal

Author RED tests for end_reason, turn leases, trigram search, compaction telemetry, session export, and session import.

## Context

- Targets: internal/session (store_sqlite.go, store.go new store_leases.go/store_export.go, child), internal/agent handler, internal/compress, cmd/meept/session.go, internal/rpc, internal/comm/http.

## Verified Anchors

- internal/session/store_sqlite.go:128-165 sessions columns; :332-355 FTS table+triggers; :3132 backfill; :2834-2980 compaction insert/GetCompactionEntries; internal/session/store.go:144-257 Session.
- internal/agent/handler.go turn dispatch; internal/agent/reply_hygiene.go:61; internal/daemon lifecycle.go OnSessionEvent/IdleReaper; cmd/meept/session.go:50.
- internal/compress (compaction telemetry writer); internal/session/format_migration.go.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests for C-G1..C-G6 in ../orchestrator.md.

### What This Leaf Consumes
C-G1..C-G6.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | end_reason tests | Create: internal/session/end_reason_gate_test.go | `go test ./internal/session/ -run 'TestGateEndReason' -count=1` | column/enum missing | pass | Given close paths; Then end_reason set per enum; migration adds column |
| T2 | Lease tests | Create: internal/session/leases_gate_test.go | `go test ./internal/session/ -run 'TestGateLease' -count=1` | API/table missing | pass | Given acquired lease; Then second acquire ErrLeaseHeld; expiry reclaim works; release idempotent |
| T3 | Trigram tests | Create: internal/session/trigram_gate_test.go | `go test ./internal/session/ -run 'TestGateTrigram' -count=1` | table/search missing | pass | Given messages with identifiers; Then substring search hits mid-word; triggers sync insert/update/delete; backfill fills pre-existing rows |
| T4 | Compaction telemetry tests | Create: internal/session/compaction_telemetry_gate_test.go | `go test ./internal/session/ -run 'TestGateCompactionTelemetry' -count=1` | telemetry fields absent | pass | Given compaction content with fields; Then persisted JSON + GetCompactionEntries returns them |
| T5 | Export tests | Create: internal/session/export_gate_test.go | `go test ./internal/session/ -run 'TestGateExport' -count=1` | export missing | pass | Given session with reasoning/iterations/tool calls; Then export JSON matches meept-session-v1 including lineage |
| T6 | Import tests | Create: internal/session/import_gate_test.go | `go test ./internal/session/ -run 'TestGateImport' -count=1` | import missing | pass | Given valid export; Then import new policy round-trips, re-import skips; preserve conflicts error; invalid tree rejected |

## Self-Verification Checklist

- [ ] Gate tests written; RED output captured
- [ ] No source modified; fixtures in temp dirs/DBs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] F8a-F8f covered 1:1 with exact enum/field names
- [ ] Round-trip test asserts reasoning + parent tree + tool call args/result/seq

Output: APPROVED or gaps.

## Notes

Export/import tests can live in internal/session with an in-package helper; CLI-level e2e tests come from leaf 05/06 implementation tests.
