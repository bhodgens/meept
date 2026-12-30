# Session Thread Subsystem Removal - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Delete the internal/session thread subsystem (types, store, resolve, summary, migration call) and drop the session_threads table.
- **Dependencies:** 02-chat-identity-thread-removal.md
- **Estimated Context:** 75K
- **Budget:** wall 25m | tool calls 130 | thinking full
- **Budget exceptions:** `go test ./internal/session/...` (~6m) - bounded sweep.
- **Concurrency Group:** D
- **Audit references:** ruling 1a

## Goal

Remove every thread symbol from the session package and delete the SQLite
`session_threads` table via an idempotent migration step, satisfying the gate
tests `TestMigrateDropsSessionThreads` and `TestSessionJSONNoThreadFields`.

## Context

- Thread files: internal/session/thread.go, thread_store.go, thread_summary.go, thread_migration.go, thread_resolve.go (+ tests thread_test.go, thread_store_test.go, thread_store_recency_test.go, thread_summary_test.go, thread_resolve_test.go, thread_slug_test.go).
- Session fields/methods: session.go Threads map + ActiveThreadID (340-341), GetActiveThread (459-464), GetOrCreateThread (467-495), DeleteSession reset (1138); MemoryStore thread methods 2069-2199; Handler thread topics map 2336-2340, dispatch cases 2578-2586, handleThread* 2484-2502, handleThread*Msg 3454-3600+.
- Store interface: store.go:413-420 (7 thread methods).
- SQLite: store_sqlite.go migrate() calls migrateThreadsTable at 463-467; thread pass-throughs at 4246-4294; DeleteSession thread cleanup at 2125 (`DELETE FROM session_threads ...`).
- Archive facade: archive/facade.go:634-678 forwards thread methods.
- Archive rollover test references thread store (internal/session/archive/rollover_gate_test.go).

## Verified Anchors

- [internal/session/session.go:340-341] - Threads / ActiveThreadID JSON fields
- [internal/session/session.go:459-495] - GetActiveThread / GetOrCreateThread
- [internal/session/session.go:2069-2199] - MemoryStore thread methods
- [internal/session/session.go:2336-2340,2484-2502,2578-2586,3454-3600] - Handler thread topics/handlers
- [internal/session/store.go:413-420] - Store interface thread methods
- [internal/session/store_sqlite.go:463-467] - migrateThreadsTable call
- [internal/session/store_sqlite.go:4246-4294] - SQLiteStore thread pass-throughs
- [internal/session/store_sqlite.go:2125] - DELETE session_threads in DeleteSession
- [internal/session/thread_migration.go:12-48] - migrateThreadsTable (replace with drop)
- [internal/session/archive/facade.go:634-678] - thread forwards
- [internal/session/thread_resolve.go:1-124] - ThreadIDSeparator, ThreadSlug, ResolveThreadConversationID (delete)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Session JSON has no `threads` / `active_thread_id` keys.
- No `session_threads` table after migrate() (old table dropped if present).
- Store interface and both stores expose no thread methods.

### What This Leaf Consumes

- C6 Threads removal end state (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Drop table in migrate | Modify store_sqlite.go migrate(): replace migrateThreadsTable call with `DROP TABLE IF EXISTS session_threads`; delete thread_migration.go | `go test ./internal/session/ -run TestMigrateDropsSessionThreads -count=1` | table present | gate passes | Given legacy table; When migrate; Then absent |
| T2 | Remove Session thread fields/methods | Modify session.go (340-341, 459-495, 1138) | `go test ./internal/session/ -run TestSessionJSONNoThreadFields -count=1` | JSON keys present | gate passes | Given Session marshal; Then no thread keys |
| T3 | Delete thread files + memory store methods | Delete thread.go, thread_store.go, thread_summary.go, thread_resolve.go, thread_*_test.go; modify session.go MemoryStore thread methods + Handler thread topics/handlers + DeleteSession cleanup | `go build ./internal/session/` | refs remain | builds | Given package build; Then no thread symbols |
| T4 | Clean Store interface + SQLite + archive facade | Modify store.go (413-420), store_sqlite.go (2125, 4246-4294), archive/facade.go (634-678); edit archive/rollover_gate_test.go | `go test ./internal/session/... -count=1` | interface mismatch | tests pass | Given session package tests; Then pass |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests passing
- [ ] `rg -n "Thread|thread" internal/session --glob '!*_test.go'` shows only migration DROP line + unrelated words (verify no symbols)
- [ ] `go test ./internal/session/... -count=1`
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path (deleted + modified)
2. **Verify command + output:** last 20 lines of `go test ./internal/session/... -count=1`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] Migration drops table idempotently; no data loss to sessions/messages
- [ ] Session JSON contract matches gate
- [ ] No thread symbols left in package (incl. tests)
- [ ] Gate tests untouched and GREEN
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- `store_sqlite.go:4246-4294` are simple delegations to `SQLiteThreadStore`; delete them with the type.
- The `DROP TABLE IF EXISTS session_threads` line is the ONE allowed textual mention of session_threads in non-test code after this leaf.
- Check `internal/session/verify.go` and `store_export.go`/`store_import.go` for thread references (none expected; verify by grep).
