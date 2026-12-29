# internal/session/AGENTS.md

Guidance for AI agents working in `internal/session/`. Referenced from the
root AGENTS.md; update both in the same commit per the root maintenance rule.

## Session lifecycle hooks and teardown

The store exposes a `SessionLifecycleHook`
(`lifecycle.go`: `OnSessionEvent(ctx, sessionID, SessionEvent)`) fired on
archive, delete, and idle events. `SetLifecycleHook` wires ONE hook (the
daemon's teardown coordinator adapter, `internal/daemon/components.go`
`teardownStoreHook`); replace — never stack — hooks (the field is an
atomic pointer: the daemon wires it externally after store
construction), and keep firing best-effort outside the store lock
(`collectLocked` under the lock, `fireLifecycle` after unlock): a hook
failure must never fail the archive or delete caller.

On the DELETE path the row is gone before the hook fires, so identity
resolution via a post-delete store Get structurally cannot work. Both
stores therefore capture the session's ALTERNATE identity (its
conversation id) UNDER THE STORE LOCK before deletion
(`collectLockedWithAlternate`) and hand it to hooks implementing the
richer `SessionLifecycleHookWithAlternate`
(`OnSessionEventWithAlternate(ctx, sessionID, alternateID, event)`);
plain hooks keep the primary-id-only call. The daemon's
`teardownStoreHook` dispatches under both identities so the
accounting-id-keyed teardown snapshot is reachable on delete.

The `ActivityTracker` is evicted on delete (same hook path) and the
idle reaper prunes `idleFired` entries for sessions the tracker no
longer knows — both maps stay bounded instead of growing one entry per
session ever served.

The `IdleReaper` (also `lifecycle.go`) reuses the shared `ActivityTracker`
— the same data the LLM call path's activity callback feeds; a tracker fed
by nothing makes idle reaping dormant. It fires `SessionEventIdle` exactly
once per idle episode and re-arms on fresh activity. Its ticker is fixed at
1 minute (`defaultIdleCheckInterval`) — `idle_release` (the
`llm.session_affinity.idle_release` knob) is the quiet period, not the tick
period, so a short `idle_release` still lands within about a minute. Idle
coverage lives in this package's unit tests; the daemon-level erase proofs
live in `e2e/suites/session-teardown/` (green — the leaf-07 key-shape and
wiring gaps they documented are fixed; see `internal/llm/AGENTS.md`).

The accounting session id (`session_id` vs `conversation_id` duality, root
AGENTS.md) is the key every downstream consumer — sticky endpoint map,
teardown snapshot, budget scopes — shares with the LLM layer; never mint a
second identity for lifecycle events.

## GetMostRecent is the aligned restore policy

`last_activity`/`created_at` are stored FIXED-WIDTH sub-second
(`sessionRecencyLayout`, `recency.go`; issue #173): the `ORDER BY
last_activity DESC` behind `GetMostRecent`/`List` is lexical, so any new
write of these columns must use `recencyTime`/`nowRecency`, never
`time.RFC3339` (ties inside one second) or plain `time.RFC3339Nano`
(trimmed zeros invert string order). Legacy 20-char rows are padded once
by `migrate()`; pin changes with
`TestSQLiteStore_RecencyCrossFormatOrdering`.

`Store.GetMostRecent` (both `SQLiteStore` and `MemoryStore`) returns the
AUTO-RESUME restore target under the policy the GUI ships (commit b7a20820,
`findMostRecentSessionWithHistory` → `findReusableEmptySession`): the most
recent NON-ARCHIVED session WITH history (`leaf_message_id` set), falling
back to the most recent non-archived session when none has history, nil
when only archived sessions exist (callers then create a session). It is
NOT a raw `ORDER BY last_activity DESC LIMIT 1` — a soft-archived or empty
leftover session must never win (bughunt wave2 finding 4; the TUI
auto-resume in `internal/tui/app.go` consumes `session.get_most_recent`
and previously bound exactly those). Pinned by
`TestGetMostRecentRestorePolicy` / `TestMemoryStoreGetMostRecentRestorePolicy`.

## Origin column and ListFiltered contract (session-origin-views)

Every session row carries a durable `origin` column naming the creation
surface: the enum is `tui`, `cli`, `gui`, `voice`, `employee`, `agent`,
`mcp`, `telegram`, `daemon` (the `Origin*` constants plus
`validOrigins` in `session.go`), with the EMPTY STRING as the
legacy/unknown bucket (pre-column rows, unstamped creation sites, and
forks — see below). `migrate()` backfills legacy rows best-effort from
name patterns; the column is additive and validation rejects anything
outside the set plus `""`.

- `Store.ListFiltered(originAny)` (both stores) is the origin-aware
  listing: nil/empty `originAny` = ALL sessions (the exact legacy
  listing), a set allow-list ANDs with the other filters and preserves
  the `ORDER BY s.archived ASC, s.last_activity DESC` invariant. The
  empty string is a first-class value: an allow-list containing `""`
  surfaces the legacy bucket; one without it hides those rows. RPC
  (`session.list` `origin_any` param) and HTTP (`?origin=` +
  `OriginAny` in `parseSessionListQuery`) feed it; the service's
  `filterByOrigin` applies the identical allow-set semantics when
  viewer scoping already narrowed the rows in-process. Unknown origin
  values are REJECTED at every accepting surface (CLI `--origin`
  usage error, HTTP 400, RPC error result — `session.ValidateOrigins`
  in `origin.go`), never silently narrowed to zero rows; the empty
  string remains the legacy bucket.
- FORKS INHERIT THE SOURCE ORIGIN (both stores, wave 2026-12-08): SQLite
  `ForkSession` inserts the fork with `Origin: source.Origin`
  (`store_sqlite.go`, "fork inherits origin") and MemoryStore's fork
  copies the source origin too — a fork of an origin='cli' session is a
  'cli' session (pinned by `TestSQLiteStore_ForkSession_InheritsOrigin`
  / `TestMemoryStore_ForkSession_InheritsOrigin`). Unstamped ('')
  sources still mint '' forks, so the legacy bucket persists only where
  the source never carried an origin.
- Creation sites stamp at the surface (TUI rpc, CLI chat/session, GUI
  api_handlers, voice binding, employee chat, MCP server, Telegram
  handler). `OriginDaemon` stamps the EnsureSessionRow MINT branch only
  (`store_upsert.go` — the conversation-only backstop that fires when no
  client-created session exists; existing rows are never overwritten,
  pinned by `TestEnsureSessionRow_MintsDaemonOrigin`). `OriginAgent`
  stamps the delegate child seam: `DelegateManager.Spawn` mints the
  dedicated `delegate-*` child conversation's backing row via
  `ensureChildSessionRow` (internal/agent/delegate.go — mint-branch only,
  best-effort, never for acp children; pinned by
  `TestDelegateSpawn_MintsAgentOriginRow` and the ListFiltered/red-proof
  neighbors in `delegate_origin_stamp_test.go`). The employee stamp is
  pinned by `TestEnsureEmployeeChatSession_StampsEmployeeOrigin`
  (internal/daemon/employee_origin_stamp_pin_test.go). Agent VIEWING
  remains grouped per-message via `session_messages.agent_id`; the
  origin stamp only feeds the TUI/GUI agent origin filter
  (origin_any=["agent"]).

## User renames are durable (description_user_set)

`Session.DescriptionUserSet` (column `description_user_set`, additive
migration, legacy rows default 0) marks a USER-authored description.
`Store.UpdateDescription` is the USER rename lane (RPC
`session.update_description`, services/HTTP PATCH description): it stamps
the marker. `Store.UpdateDescriptionAuto` is the AUTO-NAMER lane
(`session.generate_description`, `session.refresh_title`): the SQLite
guard is ONE statement (`WHERE description_user_set = 0`), so a rename
landing between an auto-namer's read and write can never be clobbered;
it returns `(false, nil)` when the rename is preserved and still errors
on a missing session. Auto namers write `Description` ONLY: they NEVER write `Name` (contract C-A2
supersedes the prior "auto namers keep updating Name on renamed sessions"
behavior; dated contract-delta note added 2026-12-28). `Name` is a stable
label/slug set at create or by internal labels (voice:/delegate:/fork of).
When the description write is skipped they report/publish the USER's
description (never the generated text) so live title events and RPC
responses cannot visually revert a rename. The agent loop's
periodic `triggerTitleRefresh` publishes only (no store write) and
applies the same user-description substitution to its event payload.
Clients additionally re-check for an intervening rename before painting
an async auto-name result (TUI generation counter + placeholder guard,
GUI description-baseline guard).

## Imported session bindings are validated, never trusted (finding A-1)

A `meept-session-v1` document is untrusted input, so `session.import` runs the
document's binding fields through validation instead of writing them straight
into the sessions row (`store_import.go`):

- `validateImportSession` (pure, no store) refuses `no_fence: true` outright -
  the format carries no operator-consent marker, so an imported file can never
  disable the write fence - and rejects a `project_path`/`worktree_path` that is
  relative or a filesystem root.
- `validateImportBindings` (store-backed, runs BEFORE the import transaction and
  outside the store mutex) requires `project_id` to name a registered project
  and requires each path to lie inside the referenced project's roots, or -
  with no `project_id` - inside some registered project's roots. Traversal is
  cleaned first, symlinks of the deepest existing ancestor are resolved, and a
  not-yet-existing path under a valid root is still accepted.
- The same pass validates the identity bindings: `worktree_id` must name a
  worktree the project store records FOR the row's project (no project_id means
  ownership cannot be established, so it is refused); `owner_id` must name a
  known user in the multi-user identity store (`auth.Store.UserExists`);
  `employee_id` must name a registered employee (`employee.Manager`); `goal_id`
  must name a goal (`employee.GoalStore`). Empty values are always accepted.
- The stores reach the package through the narrow `ImportBindings` seam
  (`ProjectExists` / `BindRoots` / `WorktreeExists` / `OwnerExists` /
  `EmployeeExists` / `GoalExists`), wired ONCE at the END of
  `NewComponents` by `wireSessionImportBindings` onto `SetImportBindings` (the
  archive facade forwards it to the hot store; the arming is last because the
  employee/goal stores only exist after stage S24). Package session must not
  import package project/auth/employee, so the adapter lives in
  `internal/daemon/components_surfaces.go`.

UNWIRED IS DEFAULT-DENY: a store with no `ImportBindings` (a memory store), a
daemon booted with a store disabled (projects off, multiuser off, employee
framework off), or a seam method that reports
`session.ErrImportBindingsUnavailable` rejects every non-empty binding field it
covers rather than persisting it unvalidated - each refusal names
`session.<field>` and tells the operator to clear the field or enable the
store. Never "fix" that by loosening the check. Pins live in
`import_binding_test.go` (session) and `import_bindings_wiring_test.go`
(daemon adapter).

## Session collections routing (`session.collection.*`)

Collections live in `collections*.go` (model + sentinels in `collections.go`,
SQLite in `collections_sqlite.go`, memory in `collections_memory.go`); the RPC
surface is `collections_handler.go` (handler map entries + dispatch-switch cases
in `session.go`, proxied in `internal/rpc/proxy.go`). The seven topics
`session.collection.{list,get,create,update,delete,add_member,remove_member}`
answer `{collection}` / `{collection, members}` / `{collections}` envelopes and
wrap store errors with `%w` so `ErrCollectionNotFound` / `ErrCollectionNameTaken`
stay `errors.Is`-visible. The bus `BusMessage` carries no identity, so RPC
`owner_id` is EXPLICIT only (`""` = all owners for list). HTTP routes live under
`/api/v1/session-collections` (`internal/comm/http/collections_handlers.go`) and
reach the store through `ServiceRegistry.SessionStore`; `IdentityFromContext`
stamps ownership when present. Never store membership rows in the sessions table
— `session_collection_members` is cleaned on `DeleteSession`/`Delete` and never
deletes collections. Automation members (issue #541) live in
`session_collection_automations` (same shape plus `automation_id`, ordered
`position ASC, added_at ASC, automation_id ASC`; cascade on `DeleteCollection`);
`Collection.automation_ids` is always populated on every read/create/update/member
return, and `add_member`/`remove_member` accept exactly one of `session_id` or
`automation_id` (both/neither errors; HTTP uses `?kind=automation` on DELETE and
an `automation_id` body on POST). `get` answers `{collection, members,
automations}`. Docs: `docs/workflows/session.md` "## Collections".
