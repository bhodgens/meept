# Session

## Overview

Session persistence and conversation tree management (`internal/session/`). Sessions are the top-level container for chat history, branching, tool calls, and embeddings.

## Problem

Multi-client sessions need a unified store supporting conversation trees (branches), compaction, tool-call associations, and content search across both keyword and semantic modes.

## Behavior

- **Store interface** (`store.go`): SQLite and in-memory implementations. Methods cover CRUD, tree operations (leaf message, branches, navigation, fork), tool call persistence, project association, and search.
- **Search**:
  - `SearchMessages(ctx, query, limit)`: FTS5 keyword search with bm25 ranking and snippet generation.
  - `SearchMessagesSubstring(ctx, query, limit, sessionID)`: FTS5 trigram substring search (mid-word identifiers, file paths, UUIDs, CJK); `sessionID` narrows to one session when non-empty. Queries shorter than three runes return no hits without error.
  - `SearchMessagesSemantic(ctx, embedding, limit)`: vec0 KNN query. Returns `ErrSemanticUnavailable` when no embedding index is configured.
  - `StoreEmbedding(ctx, messageID, embedding)`: persists an embedding for a message.
  - `UnembeddedMessages(ctx, limit)`: returns messages without embeddings, for the background worker to process.
- **Embedding worker** (`embedding_worker.go`): batch-embeds unembedded messages using the configured `EmbeddingProvider` (sourced from the memory manager). Default: 20 messages per 60s tick.
- **MessageSearchResult**: unified result type with `MessageID`, `SessionID`, `Role`, `Content`, `Snippet`, `Relevance`, `Timestamp`.

## Configuration

- SQLite store path: `~/.meept/meept.db` (default).
- FTS5 virtual table `session_messages_fts` with `porter unicode61` tokenizer, synced via AFTER INSERT/DELETE/UPDATE triggers.
- FTS5 virtual table `session_messages_fts_trigram` with `trigram` tokenizer for substring search, keyed by `rowid = session_messages.id`, synced via AFTER INSERT/DELETE/UPDATE triggers and backfilled on open (batched, idempotent).
- vec0 virtual table `session_message_vectors` (768-dim default), populated by the background worker.

## Edge Cases

- vec0 extension missing: migration is non-fatal; semantic search returns `ErrSemanticUnavailable`. Keyword FTS search still works.
- FTS backfill: existing rows are batched into the FTS table (500 rows per batch) on migration.
- Trigram search: queries shorter than three characters (or whitespace-only) return no hits and no error; the trigram phrase match is exact case-insensitive substring, with a loose trigram-OR fallback when the phrase yields nothing. The 1-2 char case cannot be indexed by the trigram tokenizer.
- MemoryStore (test/ephemeral): semantic methods return `ErrSemanticUnavailable`; keyword search uses substring matching.

## Per-session scratch directory (#137 follow-on)

What it is: a throwaway directory per session where a jailed session's file
tools may write, read, and delete test artifacts and other temporary output
that must never enter the session's repo worktree or any commit. The session
fence jail (`agent.NewSessionFenceStage`, docs/workflows/agent-groups.md)
admits it as a SECOND WRITABLE root alongside the worktree.

Where it lives: `<MEEPT_HOME data root>/scratch/<sanitized session id>` —
the same `$MEEPT_HOME` (else `~/.meept`) resolution the spill tree uses
(`internal/llm/spill.go`), keyed on the session's PRIMARY id (not the
conversation id).

Per-session isolation: the jail arms exactly the ONE lane named by this
session's own id. A path inside another session's scratch dir stays denied
with the ordinary jail error (`ErrOutsideSessionRoot`), so the scratch
allowance never widens the fence across sessions. Sanitization mirrors the
spill allow-set `[a-zA-Z0-9-_]` and REFUSES (no scratch root armed) any id
carrying a slash, dot-dot, or a rune outside that set — including the empty
id. A refusal leaves the jail worktree-only, byte-identical to the
pre-follow-on posture; `--nofence` and unbound (empty-rootPath) sessions
mint no fence stage at all.

Lifetime: the directory is created LAZILY — the mint is pure path
arithmetic and touches no filesystem; the file tools create parent
directories (0755) when a write actually lands in the lane, the same way
they do inside the worktree. Nothing writes the scratch dir until the
session's tools do.

Follow-up (explicitly OUT OF SCOPE here): cleanup on session delete.
Deleting a session does NOT currently remove its `<home>/scratch/<id>`
directory; a future sweep should reap it the way tool spills are swept
(`SweepToolSpills`).

## Terminal outcome relay (issue #172)

When a chat turn's work finishes on the task path instead of the originating
chat turn (async dispatch, deferred quick-plan execution, approved-plan
resume), the daemon re-broadcasts the outcome as a `turn.terminal` event
under the ORIGINAL `chat.submit` turn id - never a fresh one - so the
awaiting client's turn-scoped filter matches (`publishTaskTerminalRelay`,
`internal/agent/handler.go`). Turn-id recovery precedence: live task→turn
registry edge > persisted `Task.TurnID` > fresh id (untracked legacy).
The task-end relay is idempotent per turn id (`claimTurnTerminalRelay`,
first-claim-wins): a duplicate `task.completed` delivery or a
completed/failed race can never send a second terminal under an already-
answered turn id, while the async-ack `parked` terminal never claims the
slot, so the real result still flows. Full TUI-side semantics (badge join,
what the client sees): `tui.md`, "Terminal outcome relay".

## Session origins

Every session row carries an `origin` column (`sessions.origin`, `TEXT NOT NULL
DEFAULT ''`) stamped at creation (session-origin-views C1). Canonical values:
`tui`, `cli`, `gui`, `voice`, `employee`, `agent`, `mcp`, `telegram`, `daemon`;
`''` = legacy/unknown. `migrate()` runs a one-shot, idempotent name-prefix
backfill for legacy rows (`default`→tui, `cli-chat`/`oneshot_responses`→cli,
`new session`→gui, `voice:`/`voice `→voice, `emp-sess-*`/`employee `→employee,
`mcp-session`→mcp, `telegram-*`→telegram).

- **RPC:** `session.list` accepts `{"origin_any": ["tui","cli","gui"]}` —
  absent means list-everything (legacy callers unaffected). `session.create`
  accepts an optional `"origin"` validated against the C1 set (unknown value
  degrades to unstamped with a WARN, never fails the create). Rows gain
  additive `origin` and `agents` (distinct non-empty `session_messages.agent_id`)
  keys.
- **HTTP:** `GET /api/v1/sessions?origin=a,b` (absent = all);
  `POST /api/v1/sessions` stamps `gui`.
- **CLI:** `meept session list --origin tui,cli` (repeatable or comma list;
  absent = all).
- **Surfaces:** the TUI sessions tab (`o`/`g` keys) and the GUI sessions view
  (origin + group-mode dropdowns) filter by origin (default: human = tui/cli/gui)
  and group by project/employee/agent with a 20-per-bucket cap — see
  `docs/workflows/tui.md` and `docs/workflows/flutter_gui.md`.

## Archive

Sessions can be soft-archived without deleting the underlying messages, branches, or embeddings. Archived sessions stay queryable (FTS5 keyword and vec0 semantic search continue to return hits from archived sessions), but are visually de-emphasized in client UIs.

### Semantics

- The `sessions.archived` SQLite column is a boolean (default `0`).
- `SessionStore.Archive(sessionID string, archived bool) error` flips the flag; no row data is removed. (Note: the store interface takes no `context.Context` — see `internal/session/store.go:91`.)
- Archived sessions still appear in `GET /api/v1/sessions` and the `sessions.list` RPC. Consumers can read the `archived` field and sort/style accordingly.
- Hard delete (`DELETE /api/v1/sessions/{id}`) works on archived and un-archived sessions alike and removes all associated data.

### API

**HTTP:** `PATCH /api/v1/sessions/{id}`

```bash
curl -X PATCH http://localhost:8081/api/v1/sessions/sess-123 \
  -H "Content-Type: application/json" \
  -d '{"archived": true}'
```

The handler is strict: `archived` is a required `*bool` field, the decoder uses `DisallowUnknownFields()`, and omitting `archived` returns `400 Bad Request` with body `{"error":"\"archived\" field is required"}`. On success the response is `204 No Content` with an empty body (no session JSON returned — re-fetch via `GET /api/v1/sessions/{id}` if you need the updated record).

**RPC:** `sessions.archive` with params `{"id": "<id>", "archived": <bool>}`. Returns `{"status": "archived"|"unarchived", "id": "<id>"}`.

### TUI keys

In the sessions view (`internal/tui/models/sessions.go`):

| key | action |
|-----|--------|
| `d` | toggle soft-archive on the selected session (async RPC; status updates after the round-trip) |
| `D` (shift+d) | permanent delete (async RPC; confirms first) |

Archived rows render with a dim-gray per-cell style and an `(archived)` prefix on the title. `sortSessions` uses `sort.SliceStable` so archived sessions sink to the bottom within each designation group — they are not hidden.

Status bar hint: `sessions tab (create: n, archive: d, delete: shift+d)`.

### Flutter UI

The Flutter sessions list (`ui/flutter_ui/lib/features/sessions/sessions_list.dart`) mirrors the TUI semantics with pointer-driven affordances:

- Default tap target uses `Icons.archive_outlined` — a single tap toggles archive.
- Archived tiles wrap in `Opacity(opacity: archived ? 0.5 : 1.0)` to grey them out.
- Long-press opens a context menu (`_showContextMenu`) offering "delete permanently" (hard delete via `DELETE /api/v1/sessions/{id}`).
- `onDoubleTap` on a session tile activates chat (sets `tabActivationProvider = HomeTab.chat` and navigates to `/`), matching the TUI `enter` behavior.

The `Session.archived` field on `ui/flutter_ui/lib/models/api_models.dart` is parsed from the API response's `archived` boolean.

### Session export (`meept-session-v1`)

`meept session export <session-id> [--out FILE|-]` writes one self-describing JSON
document for a session. `--out FILE` writes atomically via temp file + rename;
stdout is the default (`--out -` is equivalent). Surfaces:

- RPC: `session.export {session_id} -> {json: "<document>"}` (unknown id errors).
- HTTP: `GET /api/v1/sessions/{id}/export` returns the same document as
  `application/json` with `Content-Disposition: attachment; filename="session-<id>.json"`
  (404 for an unknown session, and 404 for a session owned by another viewer —
  see "Session-scoped route ownership" below).

Document shape (`schema_version: 1`, `format: "meept-session-v1"`, `exported_at`
in `migrate.IsoTime` format):

```
{ "schema_version": 1, "format": "meept-session-v1", "exported_at": "...",
  "session": {<all Session JSON fields>},
  "messages": [ {<all Message JSON fields>, "reasoning": "...",
                 "tool_calls": [{"tool_call_id","name","arguments","result","seq"}]} ],
  "lineage": {"parent_session_id","parent_kind","parent_message_id","children_ids":[]} }
```

Messages are ordered by id ascending (all entry types, including
`tool_iteration`), `tool_calls` by `seq` ascending, and `children_ids` sorted;
empty arrays marshal as `[]`. The export omits no message rows and never leaves
the store (no daemon config or secret material is included).

### Session-scoped route ownership (viewer filter)

Every session-ID-addressed READ route resolves the session through the SAME
viewer filter as `GET /api/v1/sessions/{id}` (`GetSessionViewable` +
`viewerFromContext`): a session owned by another user answers exactly like a
missing one, in each route's own missing-session shape (delta-C C-03,
2026-12-29). No route is an existence oracle for another tenant's sessions.

| Route | Owner | Other viewer / unknown id |
|-------|-------|---------------------------|
| `GET /api/v1/sessions/{id}` | 200 session body | 404 |
| `GET /api/v1/sessions/{id}/lineage` | 200 `{ancestors,children}` | 404 `session not found: <id>` |
| `GET /api/v1/sessions/{id}/export` | 200 document | 404, refused BEFORE `session.export` fires |
| `GET /api/v1/usage/session/{id}` | 200 totals + `by_model` | 200 zero totals with an empty (non-null) `by_model` — the documented unknown-session body |

The filter lives in `sessionReadableByViewer`
(`internal/comm/http/session_viewer_scope.go`) and is inert in legacy
single-key mode (no identity in the request context = no viewer = unfiltered)
and on a server with no session service (degraded boot). Pinned by
`TestPinSessionScopeViewer_{Lineage,Export,Usage}` in
`internal/comm/http/session_scope_viewer_pin_test.go`.

### Session import (`meept-session-v1`)

`meept session import <file> [--id-policy new|preserve] [--json]` validates a
meept-session-v1 document and imports it atomically (one transaction per
session). `-` reads the document from stdin. Surfaces:

- RPC: `session.import {json, id_policy} -> {session_id, imported, skipped, reason}`
  (`id_policy` defaults to `new`; malformed documents and conflicts error).

Validation rejects, with the offending JSON path in the error, bad
format/`schema_version`, invalid roles, unknown `entry_type` values, negative or
duplicate message ids, out-of-range/negative/cyclic `parent_id` chains (the
graph must be a single rooted tree), non-dense `tool_calls[].seq` (must be
`0..N-1` per message), and missing/empty `content` on message rows.

An import document is UNTRUSTED, so its binding fields are validated instead of
persisted verbatim (finding A-1):

- `project_id`, when non-empty, must name a project that exists in the project
  store. An importer with no project-store access refuses every non-empty
  `project_id` (default deny) rather than binding a session to an id nothing
  can resolve.
- `project_path` and `worktree_path`, when non-empty, must be absolute, must not
  be a filesystem root (`/`), and must lie inside the referenced project's roots
  (its local path, git root and worktree dir) - or, when the document carries no
  `project_id`, inside some registered project's roots. `../` traversal is
  resolved before the comparison, so it cannot escape a root. Both values are
  allowed to name a directory that does not exist yet (a cleaned worktree).
- `no_fence`, when true, is refused outright: the format carries no
  operator-consent marker, so an imported file can never disable path fencing.
  Enable it deliberately after import (`meept chat --nofence`, or the
  `session.set_nofence` RPC).

Id policies:

- `new` (default): mints a fresh session id and records the source session id
  in `sessions.imported_session_id`; re-importing the same source session is a
  reported skip (`{skipped: true, reason}`) with no writes.
- `preserve`: keeps the source session id when it is free and errors when the
  id is already taken.

Message ids are remapped inside the transaction (parent links, tool calls
`message_id`, `leaf_message_id`); lineage `parent_session_id`, `parent_kind` and
`parent_message_id` are preserved verbatim while `children_ids` is derived and
ignored.

## Collections

Named retention groups over sessions ("collection"). A collection is owner-scoped
and carries an ordered membership list; the data model and store live in
`internal/session/collections*.go` (C1). Collections are the retention surface:
collection members are kept hot / roll together by the aging knobs documented in
`docs/workflows/archive.md`.

### Data model

- Collection JSON keys: `id` (`coll-` prefix), `owner_id`, `name`, `description`,
  `created_at`, `updated_at`, `member_ids`, `automation_ids` (both ordered by
  position; always non-nil).
- CollectionMember JSON keys: `collection_id`, `session_id`, `position`, `note`,
  `added_at`, `added_by`.
- CollectionAutomation JSON keys: `collection_id`, `automation_id`, `position`,
  `added_at`, `added_by` (issue #541; `session_collection_automations` table,
  ordering `position ASC, added_at ASC, automation_id ASC`).
- Names are trimmed; empty/whitespace names are rejected. Duplicate
  `(owner_id, name)` is an error. Deleting a session removes its membership rows
  but never deletes collections; deleting a collection never touches sessions
  and cascades its session and automation membership rows. Automation member
  adds/removes are idempotent; a new automation gets `position = max+1`; an
  empty automation id is an error.

### RPC (`session.collection.*`)

Registered in the session handler map (`internal/session/session.go` handler
map + dispatch switch; handlers in `internal/session/collections_handler.go`)
and proxied over `session.result` in `internal/rpc/proxy.go`:

| topic | params | result |
|-------|--------|--------|
| `session.collection.list` | `{owner_id?}` | `{collections: [Collection]}` (`owner_id` `""` = all owners) |
| `session.collection.get` | `{collection_id}` | `{collection: Collection, members: [CollectionMember], automations: [CollectionAutomation]}` |
| `session.collection.create` | `{name, description?, owner_id?, session_ids?, automation_ids?}` | `{collection: Collection}` (session members and automation members added in order, `added_by` = `owner_id` or `""`, `note` `""`) |
| `session.collection.update` | `{collection_id, name?, description?}` | `{collection: Collection}` (absent field left unchanged) |
| `session.collection.delete` | `{collection_id}` | `{}` |
| `session.collection.add_member` | `{collection_id, session_id, note?}` OR `{collection_id, automation_id}` | `{collection: Collection}` (exactly one of `session_id`/`automation_id`; both or neither is an error) |
| `session.collection.remove_member` | `{collection_id, session_id}` OR `{collection_id, automation_id}` | `{collection: Collection}` (exactly one of `session_id`/`automation_id`; both or neither is an error) |

Owner scoping rule: the bus `BusMessage` carries no identity, so RPC `owner_id`
is EXPLICIT only — `list` with `owner_id: ""` returns every owner's collections
(same posture as the legacy unfiltered `session.list`). Errors wrap the store
sentinels (`session.ErrCollectionNotFound`, `session.ErrCollectionNameTaken`)
with `%w`, so unknown ids error with "collection not found" and duplicates with
"collection name already exists"; an empty name is a plain error.

### HTTP (`/api/v1/session-collections`)

Routes registered in `internal/comm/http/server.go`; handlers in
`internal/comm/http/collections_handlers.go` reach the session store directly
through `ServiceRegistry.SessionStore`:

| route | body | response |
|-------|------|----------|
| `GET /api/v1/session-collections` | — | `200 {collections: [Collection]}` |
| `POST /api/v1/session-collections` | `{name, description?, session_ids?, automation_ids?, owner_id?}` | `201 Collection` |
| `GET /api/v1/session-collections/{id}` | — | `200 {collection: Collection, members: [CollectionMember], automations: [CollectionAutomation]}` |
| `PATCH /api/v1/session-collections/{id}` | `{name?, description?}` | `200 Collection` |
| `DELETE /api/v1/session-collections/{id}` | — | `200 {}` |
| `POST /api/v1/session-collections/{id}/members` | `{session_id, note?}` OR `{automation_id}` | `200 Collection` (both or neither id → `400`) |
| `DELETE /api/v1/session-collections/{id}/members/{member_id}` | `—` (`?kind=automation` removes an automation member; default `session`) | `200 Collection` |

Owner scoping: `IdentityFromContext` stamps/strips ownership when a principal is
present (list is scoped to the caller's user id; create ignores the body
`owner_id` in multi-user mode — same posture as `handleSessionCreate`); legacy
mode (no identity) uses `owner_id` `""` = all owners.

Error mapping (via `errors.Is`): `session.ErrCollectionNotFound` → `404`,
`session.ErrCollectionNameTaken` → `409`, empty/whitespace name → `400`.

---

*Updated with Global Semantic Search spec and soft-archive feature.*
