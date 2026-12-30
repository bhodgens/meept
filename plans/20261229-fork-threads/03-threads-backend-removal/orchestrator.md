# Threads Backend Removal (full delete) - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 5 leaves (1 test-gate + 4 implementation, serial)
- **Scope:** Full delete of the thread subsystem per ruling 1a: agent router/topic detector, chat identity handling, session subsystem + table migration, RPC/HTTP/CLI/service/config.

## Goal

Remove every trace of topic threads from the Go backend so a turn always uses
the session's own conversation id, `session_threads` is dropped by migration,
and no RPC topic / HTTP route / CLI command / config key remains. Runs in
stage S3, after 02-fork-surfaces and 04-gui-fork (clients must stop calling
thread endpoints first).

## Architecture

Serial leaves in this order:
1. 01-dispatcher-router-removal - delete ThreadRouter + TopicDetector, remove dispatcher/queue resolution and call sites of ResolveThreadConversationID in agent package.
2. 02-chat-identity-thread-removal - remove ThreadSessionID/thread collapse in handler.go, rpc/chat_submit.go, daemon/components_surfaces.go, rpc/queue.go, rpc/dispatch_trace.go.
3. 03-session-thread-subsystem-removal - delete thread*.go files, Session.Threads/ActiveThreadID, MemoryStore thread methods, Handler thread topics, store interface methods, SQLiteThreadStore pass-throughs, archive facade forwards, migration drops session_threads.
4. 04-rpc-http-cli-config-removal - delete daemon/thread_rpc.go + wiring, services/thread_service.go + registry field, HTTP thread_handlers.go + routes, cmd/meept/thread.go + root wiring, config ThreadsEnabled + defaults.

All four must land before 05-docs-gates in the root.

## Interface Contracts

### C6: Threads removal end state

```
// No symbol matches for: ThreadRouter, ThreadRoutable, TopicDetector, session.thread.,
// ThreadStore, GetOrCreateThread, ThreadSlug, ResolveThreadConversationID,
// ThreadsEnabled, CreateThreadInSession, UnwrapThreadConversationID,
// ThreadIDSeparator, ThreadSessionID, thread_indicator, ThreadIndicator,
// ThreadService in internal/ and cmd/ (excluding tests deleted with them).
// Fresh DB: no session_threads table (migration drops it if present).
// Session JSON: no "threads" / "active_thread_id" keys.
// GET/POST/PUT/DELETE /api/v1/sessions/{id}/threads* -> 404.
// session.thread.* RPC -> unknown-method error. meept thread -> unknown command.
// Turn conversation key = session's own conversation id.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-threads-removal-gates.md | leaf (gate) | none | 45K | A |
| 01 | 01-dispatcher-router-removal.md | leaf | 00T | 70K | B |
| 02 | 02-chat-identity-thread-removal.md | leaf | 01 | 65K | C |
| 03 | 03-session-thread-subsystem-removal.md | leaf | 02 | 75K | D |
| 04 | 04-rpc-http-cli-config-removal.md | leaf | 03 | 60K | E |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T first (absence gate tests: RED before removal, GREEN after). Validate in-session; commit; TESTS_VALIDATED.

### Phase 1-4: Serial leaves

Dispatch 01, review, commit; dispatch 02, review, commit; dispatch 03, review, commit; dispatch 04, review, commit. No parallelism inside this branch (shared session/handler files).

### Phase 5: Integration Review

Run `go build ./...`, targeted package tests, absence grep, and the gate tests; report COMPLETE.

## Review Checklist

- [ ] All tasks from each leaf implemented
- [ ] Contract C6 fully satisfied (grep zero)
- [ ] Gate tests GREEN; gate-test diff empty
- [ ] gofmt clean; no debug artifacts; no line-number corruption

## Coding Conventions

- Go: gofmt; delete dead code rather than commenting; remove tests that only covered deleted behavior; keep unrelated tests passing.
- Migration: additive/idempotent style; `DROP TABLE IF EXISTS session_threads` inside migrate().
- Do not change fork or unrelated session behavior.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R3 | "fully depricate 'threads'" | 03 all leaves | 00T gates + grep |
| R12 | ruling 1a (full delete incl. table, JSON, RPC/HTTP/CLI/config) | 03/01-04 | 00T gates + docs-check |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-threads-removal-gates | REVIEWED | 1 | Gate validated 2026-12-30: 6 absence gates RED for expected reasons. |
| 01-dispatcher-router-removal | REVIEWED | 1 | Reviewed 2026-12-30; batched with 02+04. |
| 02-chat-identity-thread-removal | REVIEWED | 1 | Reviewed 2026-12-30; batched with 01+04. |
| 03-session-thread-subsystem-removal | REVIEWED | 1 | Reviewed 2026-12-30: thread*.go + tests deleted; Session thread fields/methods, Handler thread topics, Store interface methods, SQLite thread pass-throughs + DeleteSession SQL, archive facade/rollover/thaw removed; migrate drops session_threads; all 6 absence gates GREEN; go build GREEN; C6 grep zero; deadcode gate PASS. Orchestrator delta: gate TestSessionJSONNoThreadFields made type-agnostic (stub type Thread removed); branch.go disabled-message updated. |
| 04-rpc-http-cli-config-removal | REVIEWED | 1 | Reviewed 2026-12-30: ThreadService + test, daemon thread_rpc, HTTP thread_handlers + 6 routes, cmd thread.go + main wiring, ThreadsEnabled config + default + config/meept.json5 key, queue test wording; gates Routes404/Knob/CLI GREEN; go build GREEN. Batched with 01+02. |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-threads-removal-gates | 20m | 80 | full | none |
| 01-dispatcher-router-removal | 25m | 130 | full | `go test ./internal/agent/...` (~8m) |
| 02-chat-identity-thread-removal | 20m | 100 | full | none |
| 03-session-thread-subsystem-removal | 25m | 130 | full | `go test ./internal/session/...` (~6m) |
| 04-rpc-http-cli-config-removal | 25m | 110 | full | none |

Dispatch policy: strictly serial (shared files across leaves); review before next dispatch.

## Integration Test Plan

1. `go build ./...`
2. `go test ./internal/agent/... ./internal/session/... ./internal/services/... ./internal/comm/http/... ./internal/rpc/... ./cmd/meept/...`
3. `go test -tags e2e ./e2e/suites/session-import/ ./e2e/suites/session-fork/`
4. `rg -n "ThreadRouter|session\\.thread|ThreadsEnabled|session_threads|thread_indicator" internal cmd --glob '!*.md'` -> zero (or only migration DROP line).

## Test Gate

Test leaves: 00T-threads-removal-gates.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F6 | No session_threads table after migrate | 03 T1 | TestMigrateDropsSessionThreads | n/a | PENDING |
| F6 | Session JSON has no thread fields | 03 T2 | TestSessionJSONNoThreadFields | n/a | PENDING |
| F6 | session.thread.* RPC absent | 04 T1 | TestThreadRPCTopicsAbsent | n/a | PENDING |
| F6 | HTTP thread routes 404 | 04 T2 | TestThreadRoutes404 | e2e optional | PENDING |
| F6 | CLI thread command absent | 04 T3 | TestThreadCommandAbsent | n/a | PENDING |
| F6 | Config knob removed | 04 T4 | TestSessionConfigNoThreadsEnabled | n/a | PENDING |

## Notes

- Do NOT touch the branches code (`internal/session/branch.go`, `meept branch list|navigate|tree`) - retained for the review issue.
- Generated docs (`docs/reference/generated/*`, `docs/generated/llms-readme-full.txt`) are regenerated in root leaf 05, not here.
