# Threads Removal Gate Tests - Test Gate Leaf

> **For the implementing agent:** You are the test-gate implementer for this leaf.
> Write tests ONLY - no implementation code. Tests must fail RED for
> missing-removal reasons (they assert the removed state). Do NOT commit -
> the orchestrator handles git operations after validation. Do NOT use
> read_file on existing source files to copy line-numbered content.
> After writing a file, do NOT read it back.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Absence-gate tests for the thread subsystem removal (C6).
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** ruling 1a

## Goal

Write failing tests that pin the removed end-state so implementation leaves
cannot leave residue: no `session_threads` table, no thread JSON fields, no
`session.thread.*` topics, HTTP thread routes 404, no `meept thread` CLI, no
`threads_enabled` config key.

## Context

- SQLite store migrate: internal/session/store_sqlite.go migrate() (~140-470) and migrateThreadsTable() (internal/session/thread_migration.go:12-48).
- Session JSON: Session struct tags at internal/session/session.go:340-341.
- HTTP routes: internal/comm/http/server.go:1892-1898; handlers internal/comm/http/thread_handlers.go.
- RPC session handler map: internal/session/session.go:2336-2340; daemon thread RPC registration daemon.go:1482-1485.
- CLI: cmd/meept/thread.go (root wiring cmd/meept/main.go:176).
- Config: internal/config/schema_workflow.go:548-550 + schema_defaults.go:1103.
- Test placement patterns: internal/session/store_sqlite_test.go (fresh temp store via newTestStore helpers), internal/comm/http/*_test.go (httptest against Server), internal/config/*_test.go.

## Verified Anchors

- [internal/session/store_sqlite.go:140-470] - migrate()
- [internal/session/store_sqlite.go:463-467] - migrateThreadsTable call
- [internal/session/session.go:340-341] - Threads / ActiveThreadID JSON tags
- [internal/comm/http/server.go:1892-1898] - thread routes
- [internal/session/session.go:2336-2340] - session.thread handler map
- [cmd/meept/main.go:176] - newThreadCmd wiring
- [internal/config/schema_defaults.go:1100-1104] - ThreadsEnabled default

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// internal/session/threads_absent_gate_test.go
TestMigrateDropsSessionThreads(t *testing.T)
TestSessionJSONNoThreadFields(t *testing.T)
// internal/comm/http/threads_absent_gate_test.go
TestThreadRoutes404(t *testing.T)
// internal/session/thread_rpc_absent_gate_test.go
TestThreadRPCTopicsAbsent(t *testing.T)
// internal/config/threads_knob_absent_gate_test.go
TestSessionConfigNoThreadsEnabled(t *testing.T)
// cmd/meept/thread_cmd_absent_gate_test.go
TestThreadCommandAbsent(t *testing.T)
```

### What This Leaf Consumes

- C6 Threads removal end state (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Table drop gate | Create internal/session/threads_absent_gate_test.go | `go test ./internal/session/ -run TestMigrateDropsSessionThreads -count=1` | table exists | passes after 03-session leaf | Given a pre-existing session_threads table; When store migrates; Then table absent |
| T2 | JSON field gate | Same file | `go test ./internal/session/ -run TestSessionJSONNoThreadFields -count=1` | keys present | passes after 03 | Given a Session marshaled; Then JSON lacks "threads" and "active_thread_id" |
| T3 | RPC absent gate | Create internal/session/thread_rpc_absent_gate_test.go | `go test ./internal/session/ -run TestThreadRPCTopicsAbsent -count=1` | topics handled | passes after 04 | Given session.thread.list message; Then unknown/error |
| T4 | HTTP 404 gate | Create internal/comm/http/threads_absent_gate_test.go | `go test ./internal/comm/http/ -run TestThreadRoutes404 -count=1` | route answers 200 | passes after 04 | Given GET /api/v1/sessions/x/threads; Then 404 |
| T5 | CLI absent gate | Create cmd/meept/thread_cmd_absent_gate_test.go | `go test ./cmd/meept/ -run TestThreadCommandAbsent -count=1` | command exists | passes after 04 | Given root command; Then no "thread" subcommand |
| T6 | Config knob absent gate | Create internal/config/threads_knob_absent_gate_test.go | `go test ./internal/config/ -run TestSessionConfigNoThreadsEnabled -count=1` | field exists | passes after 04 | Given SessionConfig; Then no ThreadsEnabled field (compile/reflection gate) |

## Self-Verification Checklist

- [ ] All RED tests compile and fail for the expected reason
- [ ] No implementation code added
- [ ] Test names match the leaf
- [ ] No deviations (or documented)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** the six test files
2. **Verify command + output:** RED output per test
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Each gate asserts the removed end-state, not a temporary state
- [ ] Config gate uses reflection or compile assertion (no ThreadsEnabled reference that would itself fail compile after removal) - use `reflect` over struct fields or grep-style file check in test
- [ ] HTTP gate hits the real mux (server test harness) so route removal is what produces 404

Output: APPROVED or specific gaps.

## Notes

- For T6, prefer reflecting over `config.SessionConfig` fields to assert absence of `String: "ThreadsEnabled"` so the test compiles both before and after removal.
- For T3, a removed topic should surface the session Handler's unknown-topic error shape - assert any error, not a specific string.
