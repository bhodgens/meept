# Fork Core (store fidelity + auth) - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (1 test-gate + 2 implementation)
- **Scope:** Fix SQLite fork `parts` loss and binding inheritance (SQLite + Memory), and add the viewer check to HTTP + RPC fork.

## Goal

Make `ForkSession` copy everything a fork needs (message parts + all 8 session bindings) and refuse forks of sessions the caller cannot read. This branch owns the Go store/service/HTTP/RPC fix surface and runs in stage S1.

## Architecture

`SQLiteStore.ForkSession` (internal/session/store_sqlite.go:3059-3348) copies an ancestor path via a recursive CTE; the CTE SELECT and INSERT omit `parts` and the INSERT zeroes bindings. The fix extends the CTE SELECT/scan/INSERT column lists and copies the 8 binding columns from the source row. `MemoryStore.ForkSession` (internal/session/session.go:1695-1818) copies `Parts` already but must copy the same 8 bindings. Auth: `handleSessionFork` (internal/comm/http/api_handlers.go:2366-2399) gets the `sessionReadableByViewer` refusal (404, no oracle); `handleForkMsg` (internal/session/session.go:3405-3431) resolves a viewer from the RPC context when present via a new `SessionService.ForkSessionViewable`.

## Interface Contracts

### C1: ForkSession store semantics

```
// SQLiteStore.ForkSession: copied columns from source row:
//   project_id, project_path, worktree_id, worktree_path, owner_id, employee_id, goal_id, no_fence
// Message copy: add `parts` to the recursive-CTE SELECT list, the row scan struct, and the INSERT column list.
// MemoryStore.ForkSession: copy the same 8 bindings onto the new Session.
// Owner: 01-fork-store-fidelity.md
```

### C2: Fork authorization

```
// internal/services/session_service.go
func (s *SessionService) ForkSessionViewable(ctx context.Context, req ForkSessionRequest, viewer *session.Viewer) (*session.Session, error)
//   validation identical to ForkSession; refusal = wrapError("session","ForkSession", ErrNotFound) when !viewerMatches(store.Get(req.SessionID), viewer)
// HTTP: sessionReadableByViewer(ctx, id) -> 404 "session not found: "+id
// RPC: viewer from request context (rpc.Callern) when present; nil viewer = allowed
// Owner: 02-fork-auth.md
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-fork-core-tests.md | leaf (gate) | none | 45K | A |
| 01 | 01-fork-store-fidelity.md | leaf | 00T | 60K | B |
| 02 | 02-fork-auth.md | leaf | 01 | 55K | C |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch `00T-fork-core-tests.md` first. Tests only; fail RED for missing implementation. Validate in-session against the Test Gate matrix; commit; mark TESTS_VALIDATED.

### Phase 1: Dispatch 01-fork-store-fidelity

Single leaf. Context = leaf text + C1 + conventions + source anchors (store_sqlite.go:3059-3348, session.go:1695-1818).

### Phase 2: Review 01, then dispatch 02-fork-auth

01 and 02 share internal/session/session.go (MemoryStore fork vs handleForkMsg) - serialize. Review 01 in-session; then dispatch 02 with C2.

### Phase 3: Review 02 + Integration Review

Review in-session; run the branch gates; commit; report COMPLETE to parent.

## Review Checklist

- [ ] All tasks from each leaf implemented
- [ ] Contracts C1 and C2 satisfied
- [ ] Gate tests pass GREEN; gate-test diff empty
- [ ] gofmt clean
- [ ] No scope creep; no debug artifacts; no line-number corruption

## Coding Conventions

- Go: gofmt; `%w` error wrapping; table-driven tests; no new deps.
- Store tests live in internal/session/*_test.go; HTTP tests in internal/comm/http/*_test.go.
- Do not rename or restructure unrelated ForkSession code.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | "fix all the gaps" | 01/01, 01/02 | unit + e2e |
| R5 | ruling 2a | 01/01 | TestSQLiteStore_ForkSession_InheritsBindings |
| R10 | ruling 7a | 01/02 | fork viewer tests |
| R11 | ruling 8a | 00T | gate leaf |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-fork-core-tests | REVIEWED | 1 | All 6 gate tests RED for expected reasons. Gate validated 2026-12-30. |
| 01-fork-store-fidelity | REVIEWED | 1 | Diff reviewed: parts copied (CTE/scan/INSERT/args), 8 bindings copied in SQLite INSERT + literal and MemoryStore literal; gate + all ForkSession pins GREEN (0.53s). |
| 02-fork-auth | REVIEWED | 1 | Diff reviewed: ForkSessionViewable (wrapped ErrNotFound, nil viewer allowed); HTTP handleSessionFork pre-check 404 'session not found: <id>'; handleForkMsg optional viewer_user_id refusal. Gate + full session/services/http pins GREEN 2026-12-30. |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-fork-core-tests | 15m | 50 | full | none |
| 01-fork-store-fidelity | 25m | 110 | full | none |
| 02-fork-auth | 20m | 80 | full | none |

Dispatch policy: one leaf per wave in this branch (shared session.go); review before dispatching the next.

## Integration Test Plan

1. `go test ./internal/session/... ./internal/services/... ./internal/comm/http/...`
2. `go build ./...`
3. Grep check: `rg -n "parts" internal/session/store_sqlite.go | sed -n '1,5p'` shows parts in the fork CTE/INSERT region.

## Test Gate

Test leaves: 00T-fork-core-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | Fork copies parts | 01 T1 | TestSQLiteStore_ForkSession_CopiesParts | session-fork TestForkParts | PENDING |
| F2 | Fork inherits bindings | 01 T2 | TestSQLiteStore_ForkSession_InheritsBindings, TestMemoryStore_ForkSession_InheritsBindings | session-fork TestForkBindings | PENDING |
| F3 | Fork auth HTTP+RPC | 02 T1,T2 | TestHandleSessionFork_ViewerRefusal, TestHandleForkMsg_ViewerRefusal | session-fork TestForkAuth | PENDING |

## Notes

- `archive/facade.go:322-326` forwards ForkSession; no change needed.
- `handleForkMsg` currently calls `h.store.ForkSession` directly (session.go:3422); auth leaf routes it through the viewable path.
