# Fork Authorization Check - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Add the viewer/ownership check to session fork on HTTP and RPC.
- **Dependencies:** 01-fork-store-fidelity.md
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C
- **Audit references:** 2026-12-29 fork audit gap G3 (auth)

## Goal

A caller who cannot read session X must not fork X. Add the same viewer rule used by session read: HTTP returns 404 (no existence oracle); RPC resolves the caller identity when present; nil viewer (single-user) stays allowed.

## Context

- HTTP read paths use `s.sessionReadableByViewer(ctx, id)` (internal/comm/http/session_viewer_scope.go:37) and refuse with the route's own missing-session shape (see handleSessionLineage 404 refusal at api_handlers.go:984-988).
- `Services.Session.GetSessionViewable` wraps GetSession + `viewerMatches` and returns `ErrNotFound` (internal/services/session_service.go:709-720).
- `viewerFromContext(ctx)` (internal/comm/http/identity.go:113) builds *session.Viewer.
- RPC: `rpc.Callern(ctx)` returns *auth.Identity when a call identity is attached (internal/rpc/groups.go).

## Verified Anchors

- [internal/comm/http/api_handlers.go:2366-2399] - `handleSessionFork` (no viewer check)
- [internal/comm/http/api_handlers.go:984-988] - 404 refusal pattern (handleSessionLineage)
- [internal/comm/http/session_viewer_scope.go:37] - `sessionReadableByViewer`
- [internal/comm/http/identity.go:113] - `viewerFromContext`
- [internal/services/session_service.go:709-720] - `GetSessionViewable` + `viewerMatches`
- [internal/services/session_service.go:783-814] - `ForkSession`
- [internal/session/session.go:3405-3431] - `handleForkMsg`
- [internal/session/owner_store.go:40,54] - `Viewer`, `VisibleTo`

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// internal/services/session_service.go
func (s *SessionService) ForkSessionViewable(ctx context.Context, req ForkSessionRequest, viewer *session.Viewer) (*session.Session, error)

// internal/comm/http/api_handlers.go handleSessionFork:
//   if !s.sessionReadableByViewer(r.Context(), id) { s.writeError(w, http.StatusNotFound, "session not found: "+id); return }
// RPC handleForkMsg: viewer resolved from ctx when available (rpc.Callern -> &session.Viewer{UserID}), else nil.
```

### What This Leaf Consumes

- C2 Fork authorization (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add `ForkSessionViewable` | Modify internal/services/session_service.go | `go test ./internal/services/ -run TestForkSession_ViewerRefusal -count=1` | method missing (compile RED) | test passes | Given session owned by A; viewer B -> ErrNotFound; viewer A -> fork succeeds |
| T2 | HTTP viewer check on fork | Modify internal/comm/http/api_handlers.go handleSessionFork | `go test ./internal/comm/http/ -run TestHandleSessionFork_ViewerRefusal -count=1` | returns 201 for foreign session | test passes | Given owner A session, viewer B; When POST fork; Then 404 "session not found: <id>" |
| T3 | RPC viewer check on fork | Modify internal/session/session.go handleForkMsg (+ Handler viewer resolution) | `go test ./internal/session/ -run TestHandleForkMsg_ViewerRefusal -count=1` | foreign fork succeeds | test passes | Given bus fork request with caller identity B; Then ErrNotFound; nil identity allowed |
| T4 | Single-user no-op preserved | (same files) | `go test ./internal/session/ ./internal/services/ ./internal/comm/http/ -run 'Fork' -count=1` | legacy tests break | existing fork tests green | nil viewer / no identity -> fork allowed |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests passing
- [ ] C2 satisfied exactly
- [ ] Existing fork + viewer-scope tests stay green
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every modified path
2. **Verify command + output:** last 20 lines for the three package runs
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] HTTP refusal uses 404 shape (no existence oracle)
- [ ] RPC resolves viewer when context carries identity; nil viewer allowed
- [ ] Service refusal uses ErrNotFound wrap
- [ ] Gate tests untouched and GREEN
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- Check whether `SessionService` has a `viewerMatches` helper in the same package; reuse it instead of adding a second comparison.
- Do not change `handleSessionFork` success response shape (201 + session JSON) - the GUI and CLI depend on it.

## Addendum (2026-12-30, gate-validation corrections)

The committed gate tests (00T-fork-core-tests.md) pin three details that supersede the text above:

1. RPC viewer travels in the `session.fork` PAYLOAD as `viewer_user_id` (string), NOT from ctx. `rpc.Callern` does not exist; the real helper is `rpc.CallerIdentityFromContext` (internal/rpc/groups.go:70), and internal/session cannot import internal/rpc; `models.BusMessage` has no identity field. Precedent: collections `owner_id` in payloads (internal/session/collections_handler.go:53,104). Empty/absent `viewer_user_id` = legacy single-user caller = fork allowed.
2. `handleForkMsg` refusal error must contain the substring `session not found` (no ErrNotFound sentinel exists in package session). `TestHandleForkMsg_ViewerRefusal` asserts `strings.Contains(err.Error(), "session not found")`.
3. `handleSessionFork` must emit its own `writeError(w, http.StatusNotFound, "session not found: "+id)` for BOTH unknown-id and cross-viewer (no existence oracle); `handleServiceError`'s generic text does NOT satisfy `TestHandleSessionFork_ViewerRefusal`.
4. `SessionService.ForkSessionViewable(ctx, req, viewer)` returns a wrapped `ErrNotFound` (asserted via `isServiceError`) for cross-viewer and missing sessions; `session.NewViewer(userID)` exists (internal/session/owner_store.go:46).
