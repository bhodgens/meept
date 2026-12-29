# Collections RPC + HTTP Surfaces - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The branch test gate ALREADY
> EXISTS and is committed (`e2e/suites/session-collections/rpc_http_test.go`): make it pass GREEN.
> Implement ALL tasks below. Do NOT delete, skip, weaken or rewrite any gate test - report a
> suspected-wrong gate test to the orchestrator instead. Do NOT commit. Do NOT run git add. Do NOT
> use read_file on existing source files - explore with search_files or terminal cat. After writing a
> file, do NOT read it back; write once and stop. Report what you built, files touched, deviations,
> and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement contract C4: 7 `session.collection.*` RPC topics (handler map + dispatch switch + handler file) and the 7 `/api/v1/session-collections` HTTP routes + handlers, with 404/409 error mapping and owner scoping; update `docs/workflows/session.md` + `internal/session/AGENTS.md`.
- **Dependencies:** `01-collections-store.md` REVIEWED (C1 Store methods exist); gate `00T-backend-tests.md` validated
- **Estimated Context:** 80K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Expose collections over the two daemon surfaces clients use, exactly as pinned in C4, using the
existing `Store` methods (`h.store` in package session; `s.services.Session` / the store behind the
HTTP server) with no new package and no new service layer if a direct store reach is available.

## Context

- RPC registration: `internal/session/session.go:2283` `func NewHandler(...) *Handler`; handler map
  at `:2299` (add 7 entries beside `"session.list"` etc.); dispatch switch in `func (h *Handler) handleMessage`
  starting at `:2486` (add 7 `case "session.collection....": response, err = h.handleCollection...(msg)`).
- Handler style to copy: `internal/session/session.go:2574` `handleCreate(msg *models.BusMessage) (any, error)`
  (json.Unmarshal `msg.Payload` into an inline params struct, call the store, return a map/struct).
- HTTP: routes registered in `internal/comm/http/server.go:1844-1888` (session block); handler style
  `internal/comm/http/api_handlers.go:869` (`handleSessionCreate`), `:901` (`handleSessionList`),
  `:989` (`handleSessionDelete`), path params via `r.PathValue("id")`, JSON via `s.writeJSON`,
  errors via `s.writeError(w, status, msg)`; `s.readJSON(w, r, &req)`.
- Identity: HTTP handlers use `IdentityFromContext(r.Context())` (`internal/comm/http/identity.go`)
  and `viewerFromContext`; the RPC `BusMessage` (`pkg/models/types.go:23`) carries NO identity, so
  RPC uses the explicit `owner_id` param only.
- Store access from HTTP: `s.services.Session` (`internal/services/session_service.go:17`) exposes
  its store via the service; inspect `internal/services/session_service.go` for the store field and
  add the smallest accessor needed (e.g. a `Store()` method) OR route through RPC via `s.rpcCall` if
  that is the existing pattern for session-adjacent endpoints - pick ONE and document why in the
  report (do not add a new service type).
- File ownership: you own `internal/session/session.go` (ONLY the handler-map + dispatch-switch
  edits), new `internal/session/collections_handler.go`, new `internal/comm/http/collections_handlers.go`,
  `internal/comm/http/server.go`, `internal/services/session_service.go`, `docs/workflows/session.md`,
  `internal/session/AGENTS.md`. Do NOT edit `internal/session/store*.go`, `collections*.go`,
  `internal/session/archive/*`, `internal/config/*`, `internal/daemon/*` (sibling leaf 01/02 own them).

## Verified Anchors

- internal/session/session.go:2283 `NewHandler`; :2299 handler map start; :2486 `handleMessage` switch; :2574 `handleCreate`.
- internal/session/store.go:252 - `Store` (C1 methods live there after leaf 01).
- internal/comm/http/server.go:1844-1888 - session route block; `s.writeJSON` / `s.writeError` / `s.readJSON` helpers.
- internal/comm/http/api_handlers.go:869,901,989,1010 - handler reference shapes.
- internal/comm/http/identity.go:113 - `viewerFromContext`; `IdentityFromContext` in the same file.
- internal/services/session_service.go:17 `type SessionService struct`.
- pkg/models/types.go:23 - `BusMessage` (no identity field).
- docs/workflows/session.md:112 "## Archive" (add a "## Collections" section after it); internal/session/AGENTS.md routing notes.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- C4 exactly: RPC topics `session.collection.list`, `.get`, `.create`, `.update`, `.delete`,
  `.add_member`, `.remove_member`; HTTP `GET/POST /api/v1/session-collections`,
  `GET/PATCH/DELETE /api/v1/session-collections/{id}`,
  `POST /api/v1/session-collections/{id}/members`,
  `DELETE /api/v1/session-collections/{id}/members/{session_id}`; payload/response shapes and
  404/409 mapping.
- New files `internal/session/collections_handler.go`, `internal/comm/http/collections_handlers.go`.

### What This Leaf Consumes

- C1 Collections data model (owner 01-collections-store.md) - Store methods + errors
  (`ErrCollectionNameTaken`, `ErrCollectionNotFound`).
- C6 Tests - `e2e/suites/session-collections/rpc_http_test.go`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | RPC handlers + registration | Create: `internal/session/collections_handler.go`; Modify: `internal/session/session.go` (:2299 map, :2486 switch) | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionSurfaces` | RPC call returns method-not-found | RPC arm GREEN | Given daemon RPC; When `session.collection.create {name:"work", session_ids:[a,b]}`; Then `{collection:{id:"coll-...", member_ids:[a,b]}}`; get returns `{collection, members}`; update/delete/add_member/remove_member return the C4 shapes; unknown id -> error mentioning not found |
| T2 | HTTP routes + handlers | Create: `internal/comm/http/collections_handlers.go`; Modify: `internal/comm/http/server.go` (:1844-1888 block), `internal/services/session_service.go` (small store accessor if needed) | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/ -run TestCollectionSurfaces` | all routes 404 | HTTP arm GREEN | Given daemon HTTP; When POST create, GET list, GET by id, PATCH rename, POST member, DELETE member, DELETE collection; Then status 201/200, JSON mirrors C4, duplicate name -> 409, unknown collection -> 404, empty name -> 400 |
| T3 | Document the surfaces | Modify: `docs/workflows/session.md` (add `## Collections` after `:112` Archive), `internal/session/AGENTS.md` (short routing note) | `grep -n "session.collection\|session-collections" docs/workflows/session.md internal/session/AGENTS.md` | doc has no collections section | both files mention routes/topics | Given the docs; When read; Then RPC topics, HTTP routes, JSON keys, 404/409 mapping and the owner scoping rule are documented |

**RPC handler rules (T1):**
- `session.collection.list` params `{owner_id?}` -> `{"collections": []*Collection}` (owner_id "" =
  all; never nil slice - `[]` when empty). `session.collection.get` `{collection_id}` ->
  `{"collection": Collection, "members": []CollectionMember}`. `create` `{name, description?,
  owner_id?, session_ids?}` -> `{"collection": Collection}` (members added in order, `added_by` =
  owner_id or "" and `note` ""). `update` `{collection_id, name?, description?}` ->
  `{"collection": Collection}` (nil field left unchanged). `delete` `{collection_id}` -> `{}`.
  `add_member` `{collection_id, session_id, note?}` -> `{"collection": Collection}`;
  `remove_member` `{collection_id, session_id}` -> `{"collection": Collection}`.
- Errors: return the store error (wrapped with `fmt.Errorf("session.collection.get: %w", err)`) so
  callers can `errors.Is`; unknown ids surface `ErrCollectionNotFound`; duplicate names
  `ErrCollectionNameTaken`; empty name a plain error.

**HTTP handler rules (T2):**
- List: `GET /api/v1/session-collections` -> `{"collections": [...]}`; scope `owner_id` from
  `IdentityFromContext` when present (else `""` = all, matching `handleSessionList` legacy behavior).
- Create: `POST /api/v1/session-collections` body `{name, description?, session_ids?, owner_id?}`;
  `owner_id` from identity when present (body owner_id ignored in multi-user, same posture as
  `handleSessionCreate` `api_handlers.go:883`); respond `201` with the Collection JSON.
- `GET /api/v1/session-collections/{id}` -> `{"collection": ..., "members": [...]}`;
  `PATCH` body `{name?, description?}` -> Collection; `DELETE` -> `{"deleted": true}` or `{}`;
  `POST /{id}/members` body `{session_id, note?}` -> Collection;
  `DELETE /{id}/members/{session_id}` -> Collection.
- Error mapping with `errors.Is`: `session.ErrCollectionNotFound` -> 404, `session.ErrCollectionNameTaken`
  -> 409, empty/whitespace name -> 400; other errors via `s.handleServiceError` or 500.

## Self-Verification Checklist

- [ ] Gate test `TestCollectionSurfaces` GREEN; gate file untouched
- [ ] `go build ./...` clean; `gofmt -l internal/session internal/comm/http internal/services` empty
- [ ] `go test -p 2 -short ./internal/session/ ./internal/comm/http/ ./internal/services/ -count=1` green
- [ ] C4 topics/routes/JSON keys exact; 404/409 via `errors.Is`; no new package; no new service type
- [ ] Docs updated; only files you own were modified
- [ ] No debug artifacts; no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale (name your HTTP->store access decision)
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] All 7 RPC topics in `session.go` map + switch, handlers in `collections_handler.go`
- [ ] All 7 HTTP routes registered in `server.go`; handlers in `collections_handlers.go`
- [ ] JSON keys match C4 exactly (`collection`, `members`, `collections`, Collection fields, member fields)
- [ ] 404/409/400 mapping uses `errors.Is`; owner scoping matches sessions conventions
- [ ] `internal/session/session.go` diff limited to the handler map + dispatch switch lines
- [ ] Gate test untouched; docs updated; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Owner scoping clarification: RPC `BusMessage` has no identity, so RPC `owner_id` is explicit only;
  HTTP stamps owner from identity when present. Recorded as an authoring-time clarification (master
  Open Questions); the gate tests assert both.
- `session.collection.list` with `owner_id: ""` returns every owner's collections - same posture as
  the legacy unfiltered `session.list`.
