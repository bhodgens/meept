# RPC/HTTP/CLI/Service/Config Thread Removal - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Delete thread service, RPC handlers, HTTP routes, CLI command, and config knob.
- **Dependencies:** 03-session-thread-subsystem-removal.md
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** E
- **Audit references:** ruling 1a

## Goal

Remove the thread surfaces outside the session package: `ThreadService` + registry field, `daemon/thread_rpc.go` registration, HTTP thread handlers + routes, `meept thread` CLI + root wiring, and `session.threads_enabled` config field + default. Satisfy gates `TestThreadRPCTopicsAbsent`, `TestThreadRoutes404`, `TestThreadCommandAbsent`, `TestSessionConfigNoThreadsEnabled`.

## Context

- Services: internal/services/thread_service.go (delete), internal/services/service.go Thread field (57) + registration (170).
- Daemon: internal/daemon/thread_rpc.go (delete), internal/daemon/daemon.go:1482-1485 registration block; also any cfg.ThreadsEnabled references in daemon/agent (search).
- HTTP: internal/comm/http/thread_handlers.go (delete), internal/comm/http/server.go:1892-1898 routes.
- CLI: cmd/meept/thread.go (delete), cmd/meept/main.go:176 (remove AddCommand).
- Config: internal/config/schema_workflow.go:548-550 ThreadsEnabled field; internal/config/schema_defaults.go:1103 default assignment; generated config docs will be regenerated in leaf 05; tests referencing ThreadsEnabled must be updated/deleted.
- Tests: internal/services/thread_service_test.go (delete), any http thread handler tests, config tests referencing ThreadsEnabled.

## Verified Anchors

- [internal/services/service.go:57,170] - Thread field + NewThreadService registration
- [internal/services/thread_service.go:1-176] - ThreadService (delete)
- [internal/daemon/thread_rpc.go:1-181] - thread RPC handlers (delete)
- [internal/daemon/daemon.go:1482-1485] - registerThreadRPCHandlers block
- [internal/comm/http/server.go:1892-1898] - thread routes
- [internal/comm/http/thread_handlers.go:1-140] - handlers (delete)
- [cmd/meept/thread.go:1-380] - CLI thread family (delete)
- [cmd/meept/main.go:176] - newThreadCmd wiring
- [internal/config/schema_workflow.go:548-550] - ThreadsEnabled
- [internal/config/schema_defaults.go:1103] - ThreadsEnabled: true
- [internal/services/thread_service_test.go] - delete with service

## Interface Contracts (From Parent)

### What This Leaf Exposes

- No `session.thread.*` RPC handlers; unknown topic -> error.
- No HTTP `/api/v1/sessions/{id}/threads*` routes -> 404.
- No `meept thread` command.
- No `session.threads_enabled` config key/field.

### What This Leaf Consumes

- C6 Threads removal end state (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Delete service + daemon RPC | Delete services/thread_service.go, daemon/thread_rpc.go; modify services/service.go, daemon/daemon.go | `go test ./internal/session/ -run TestThreadRPCTopicsAbsent -count=1` | topics registered | gate passes | Given session.thread.list; Then error |
| T2 | Delete HTTP routes + handlers | Delete comm/http/thread_handlers.go; modify comm/http/server.go (remove 6 routes) | `go test ./internal/comm/http/ -run TestThreadRoutes404 -count=1` | routes answer | gate passes | Given GET/POST/PUT/DELETE threads paths; Then 404 |
| T3 | Delete CLI thread command | Delete cmd/meept/thread.go; modify main.go:176 | `go test ./cmd/meept/ -run TestThreadCommandAbsent -count=1` | thread cmd present | gate passes | Given root cmd; Then no thread subcommand |
| T4 | Delete config knob | Modify config/schema_workflow.go, config/schema_defaults.go; update config tests referencing it | `go test ./internal/config/ -run TestSessionConfigNoThreadsEnabled -count=1` | field present | gate passes | Given SessionConfig reflect; Then no ThreadsEnabled field |
| T5 | Clean package tests | Delete services/thread_service_test.go and HTTP thread tests | `go test ./internal/services/... ./internal/comm/http/... ./cmd/meept/... -count=1` | tests reference deleted symbols | tests pass | Given packages; Then tests pass |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests passing
- [ ] `rg -n "session\\.thread|ThreadService|ThreadsEnabled|thread_handlers|newThreadCmd" internal cmd --glob '!*_test.go'` -> zero
- [ ] `go build ./...`
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path (deleted + modified)
2. **Verify command + output:** last 20 lines for the gate commands + package tests
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] All four gate tests GREEN, gate tests untouched
- [ ] No thread route/service/CLI/config residue (grep zero)
- [ ] `meept branch list|navigate|tree` untouched (branches retained)
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- Run `go test ./internal/config/...` after deleting the field; search `ThreadsEnabled` in config tests to fix compile errors (e.g., schema default tests).
- Do not regenerate docs here (leaf 05 does `make docs-generate` + `llmdoc`).

## Addendum (2026-12-30, execution-order + gate corrections)

Execution order swapped: this leaf runs BEFORE 03-session-thread-subsystem-removal so the repo build returns to GREEN as soon as cmd/meept/thread.go is deleted (leaf 03 then deletes the session-package symbols).

1. Also fix internal/services/queue_service_interactive_test.go:231-233: it asserts the old ambiguity wording "thread conversation id"; leaf 01 reworded ErrAmbiguousQueue to "full conversation id". Update the assertion (or drop the substring check) so internal/services tests pass.
2. Gate status after this leaf: TestThreadRoutes404, TestSessionConfigNoThreadsEnabled, TestThreadCommandAbsent turn GREEN here. TestMigrateDropsSessionThreads, TestSessionJSONNoThreadFields, TestThreadRPCTopicsAbsent stay RED until leaf 03.
3. Delete any daemon/http/services test files that only covered the deleted thread handlers/services; search `session.thread` and `NewThreadService` across *_test.go.
