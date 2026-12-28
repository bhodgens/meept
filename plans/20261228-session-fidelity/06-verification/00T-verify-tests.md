# 00T Verification Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 06 features F7a-F7c.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R6

## Goal

Author RED tests for VerifyStore finding codes, CLI/RPC verify surfaces with --fix, and task evidence display.

## Context

- Targets: internal/session/verify.go (new), cmd/meept/session.go verify, internal/rpc session.verify, cmd/meept/task.go task get, task wire.
- Faults seeded directly into temp sqlite DBs (session store schema from store_sqlite migrate).

## Verified Anchors

- internal/session/store_sqlite.go:128-165 sessions, :141-150 session_messages, :202 leaf_message_id, :300-313 session_tool_calls, :332-355 fts, :376-380 vectors, projection_cache_sqlite.go:32-39, child_descriptor.go:30-38.
- internal/session/schema_version_sqlite.go:48 MigrateSchema; format_migration.go:31 SessionFormatVersion.
- internal/task/step.go:228-235 evidence/claims/verdict; :552,635 JSON columns; internal/validators; cmd/meept/task.go.
- internal/session/store_sqlite.go:3217-3245 search; verify CLI anchor cmd/meept/session.go:50.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests for C-F1..C-F3 shapes in ../orchestrator.md.

### What This Leaf Consumes
C-F1..C-F3.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | VerifyStore per-code detection tests | Create: internal/session/verify_gate_test.go | `go test ./internal/session/ -run 'TestGateVerify' -count=1` | VerifyStore undefined | pass | Given a seeded fault for each of the 17 codes; When VerifyStore; Then report contains exact code with session/message ids; clean store -> zero findings |
| T2 | CLI + RPC verify tests | Create: internal/comm/http or internal/rpc verify gate test; cmd test file | `go test ./cmd/meept/ ./internal/rpc/ -run 'TestGateVerify' -count=1` | command/rpc missing | pass | Given faulted store; Then CLI exit 1 with findings; --fix repairs safe set and exit 0; RPC returns report shape |
| T3 | Task evidence display tests | Create: cmd/meept/task_gate_test.go | `go test ./cmd/meept/ -run 'TestGateTaskEvidence' -count=1` | display missing | pass | Given task with evidence+verdict; When task get; Then all fields printed including block reason |

## Self-Verification Checklist

- [ ] Gate tests written; RED output captured
- [ ] No source modified; fixtures temp DBs only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] 17 codes each have a positive detection test + clean store negative test
- [ ] --fix tests assert report-only codes are NOT repaired automatically

Output: APPROVED or gaps.

## Notes

Provide a small helper in the test file to build a minimal valid store (migrate + one session + messages) then mutate for faults.
