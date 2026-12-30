# Fork Core Test Gate - Test Leaf

> **For the implementing agent:** You are the test-gate implementer for this leaf.
> Write tests ONLY - no implementation code. Tests must fail RED for
> missing-implementation reasons. Do NOT commit - the orchestrator handles
> git operations after validation. Do NOT use read_file on existing source
> files to copy line-numbered content; explore with search_files/terminal.
> After writing a file, do NOT read it back.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Gate tests for fork parts copy, binding inheritance, and fork viewer checks.
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** 2026-12-29 fork audit gaps G1 (parts), G2 (bindings), G3 (auth)

## Goal

Author failing tests that pin the contract the implementation leaves must satisfy:
1. Forking a message with `parts` preserves them (SQLite store).
2. Forking a session copies the 8 bindings in both stores.
3. HTTP and RPC fork refuse a session the viewer cannot read.

## Context

- Tests live beside existing fork tests: internal/session/store_sqlite_test.go (see TestSQLiteStore_ForkSession_Basic at ~line 682), internal/session/session_metadata_test.go (TestMemoryStore_ForkSession_InheritsOrigin ~111).
- HTTP handler tests: internal/comm/http/ (search existing handleSession* tests for the pattern, e.g. session_viewer_scope tests).
- RPC handleForkMsg: internal/session/ (search handleForkMsg tests or bus message handler tests).

## Verified Anchors

- [internal/session/store_sqlite.go:3059-3348] - `SQLiteStore.ForkSession` - copy CTE (3122-3135), scan (3156-3168), INSERT (3182-3188)
- [internal/session/store_sqlite.go:3105-3114] - fork session INSERT - binding columns zeroed
- [internal/session/session.go:1695-1818] - `MemoryStore.ForkSession` - copies Parts, builds newSession without bindings
- [internal/session/session.go:3405-3431] - `handleForkMsg`
- [internal/comm/http/api_handlers.go:2366-2399] - `handleSessionFork`
- [internal/comm/http/session_viewer_scope.go:37] - `sessionReadableByViewer`
- [internal/session/owner_store.go:40,54] - `Viewer`, `VisibleTo`
- [internal/services/session_service.go:709] - `GetSessionViewable` pattern; [services/session_service.go:783] - `ForkSession`

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
TestSQLiteStore_ForkSession_CopiesParts(t *testing.T)          // internal/session/store_sqlite_test.go
TestSQLiteStore_ForkSession_InheritsBindings(t *testing.T)     // internal/session/store_sqlite_test.go
TestMemoryStore_ForkSession_InheritsBindings(t *testing.T)     // internal/session/session_metadata_test.go
TestForkSession_ViewerRefusal(t *testing.T)                    // internal/session (or services) for ForkSessionViewable
TestHandleSessionFork_ViewerRefusal(t *testing.T)              // internal/comm/http
TestHandleForkMsg_ViewerRefusal(t *testing.T)                  // internal/session
```

### What This Leaf Consumes

- C1 ForkSession store semantics (parent orchestrator)
- C2 Fork authorization (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pin parts copy on fork | Modify internal/session/store_sqlite_test.go (new test func) | `go test ./internal/session/ -run TestSQLiteStore_ForkSession_CopiesParts -count=1` | copied message has no parts | test passes after 01-fork-store-fidelity | Given a session with a user message carrying Parts; When ForkSession runs at that message; Then the fork's copied message has the same Parts |
| T2 | Pin binding inheritance (SQLite) | Modify internal/session/store_sqlite_test.go | `go test ./internal/session/ -run TestSQLiteStore_ForkSession_InheritsBindings -count=1` | fork row zeroes bindings | passes after 01 | Given a source session with project_id, project_path, worktree_id, worktree_path, owner_id, employee_id, goal_id, no_fence set; When forked; Then all 8 match on the fork |
| T3 | Pin binding inheritance (Memory) | Modify internal/session/session_metadata_test.go | `go test ./internal/session/ -run TestMemoryStore_ForkSession_InheritsBindings -count=1` | memory fork omits bindings | passes after 01 | same as T2 for MemoryStore |
| T4 | Pin viewer refusal on service | Create or modify internal/services/session_service_test.go | `go test ./internal/services/ -run TestForkSession_ViewerRefusal -count=1` | ForkSessionViewable does not exist (compile RED) | passes after 02 | Given a session owned by user A; When ForkSessionViewable runs with viewer B; Then ErrNotFound; with viewer A it succeeds |
| T5 | Pin HTTP 404 refusal | Modify internal/comm/http/*_test.go for sessions | `go test ./internal/comm/http/ -run TestHandleSessionFork_ViewerRefusal -count=1` | forks another owner's session with 201 | passes after 02 | Given session owned by A and request identity B; When POST /api/v1/sessions/{id}/fork; Then 404 |
| T6 | Pin RPC refusal | Modify internal/session handler test file | `go test ./internal/session/ -run TestHandleForkMsg_ViewerRefusal -count=1` | forks without viewer check | passes after 02 | Given bus fork message with caller identity B for session owned by A; Then error/ErrNotFound |

## Self-Verification Checklist

- [ ] All RED tests compile-fail or assertion-fail for the expected missing behavior
- [ ] No implementation code added
- [ ] Exact test names above exist
- [ ] No deviations (or documented in report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every test file path
2. **Verify command + output:** RED output for each task
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Each test asserts the contract state, not current buggy behavior
- [ ] Test names match the leaf
- [ ] No gate test weakens an existing pin

Output: APPROVED or specific gaps.

## Notes

- `parts` column stores `[]ContentPart` JSON (see GetMessages SELECT at store_sqlite.go:1996-2005 which includes `parts`).
- Check whether NewSession/Insert test helper can set binding columns; if no helper exists, insert via `store.db.Exec` UPDATE sessions in the test setup.
