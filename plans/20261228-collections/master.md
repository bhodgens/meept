# Session Collections (named retention groups) - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 2 branch orchestrators (8 leaves: 2 test-gate leaves + 6 implementation leaves)
- **Scope:** Named user-defined session collections plus the global aging knobs that make a collection's members stay hot and roll together: store model, aging policy, RPC/HTTP surfaces, TUI lane, Flutter GUI lane switch + create dialog, Flutter session-aging settings card, docs.

## Goal

Users want "arbitrary session groups for a discreet but arbitrary set of sessions that have some relational significance to a user (for later retention)" - named **collection**. A collection is a retention promise: its members are kept hot (never archived, or hot longer via `keep_hot_days`) and can roll to one archive file together, while non-members keep the existing archived-grace / cold-grace rules.

This tree delivers the v1 feature end to end with no new package: collections data + store methods in `internal/session`, aging knobs in `internal/config` + `internal/session/archive`, RPC + HTTP surfaces, a TUI collections lane and Flutter GUI collections lane, and a Flutter session-aging settings card. Automations as members are DEFERRED (R9) - the model stores session ids only.

## Architecture

- **Storage**: two additive tables in `sessions.db` created by the existing idempotent `SQLiteStore.migrate()` (`internal/session/store_sqlite.go:127`); types + store methods in `internal/session/collections.go` and `internal/session/collections_memory.go` (same package, no new package). `Store` gains 8 methods (`internal/session/store.go:252`); `MemoryStore` (`internal/session/session.go:557`) implements identical semantics.
- **Policy**: `[session.aging]` gains 4 knobs (`internal/config/schema_workflow.go:589`). `archive.Manager` options (`internal/session/archive/manager.go:37`) gain the matching effective values, wired at daemon boot (`internal/daemon/components_boot_session.go:110-122`). Eligibility (`internal/session/archive/eligibility.go:26,95`) consults `session_collection_members`; rollover (`internal/session/archive/rollover.go:59`) gains roll-together unit rolling and a prune path.
- **Surfaces**: RPC topics `session.collection.*` registered in the session handler map (`internal/session/session.go:2299`) and dispatch switch (`internal/session/session.go:2486`); HTTP routes under `/api/v1/session-collections` registered beside the session routes (`internal/comm/http/server.go:1844-1888`). TUI lane in `internal/tui/models/sessions.go:56`; Flutter lane switch in `ui/flutter_ui/lib/features/home/widgets/session_column.dart:307`; Flutter settings card in `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:26`.
- **Concurrency**: backend and UI branches are file-disjoint. Inside backend, store lands first (the aging and surfaces leaves read the `Store` additions); `02-aging-policy` and `03-collections-surfaces` then run in parallel on disjoint files. The three UI leaves are mutually file-disjoint.

## Interface Contracts

### C1: Collections data model (owner: 01-backend/01-collections-store.md)

```
-- internal/session/store_sqlite.go migrate() additive DDL
CREATE TABLE session_collections (
  id          TEXT PRIMARY KEY,
  owner_id    TEXT NOT NULL DEFAULT '',
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  UNIQUE(owner_id, name)
);
CREATE TABLE session_collection_members (
  collection_id TEXT NOT NULL REFERENCES session_collections(id) ON DELETE CASCADE,
  session_id    TEXT NOT NULL,
  position      INTEGER NOT NULL DEFAULT 0,
  note          TEXT NOT NULL DEFAULT '',
  added_at      TEXT NOT NULL,
  added_by      TEXT NOT NULL DEFAULT '',
  UNIQUE(collection_id, session_id)
);
CREATE INDEX idx_session_collection_members_session ON session_collection_members(session_id);

-- internal/session/collections.go
type Collection struct {
  ID          string `json:"id"`
  OwnerID     string `json:"owner_id"`
  Name        string `json:"name"`
  Description string `json:"description"`
  CreatedAt   string `json:"created_at"`
  UpdatedAt   string `json:"updated_at"`
  MemberIDs   []string `json:"member_ids"`
}
type CollectionMember struct {
  CollectionID string `json:"collection_id"`
  SessionID string `json:"session_id"`
  Position  int    `json:"position"`
  Note      string `json:"note"`
  AddedAt   string `json:"added_at"`
  AddedBy   string `json:"added_by"`
}
// Addendum 2026-12-29 (gate validation, discovered issue): CollectionMember JSON key set
// pinned by the backend gate includes collection_id; every member row carries the owning
// collection id. Store implementations populate it in ListCollectionMembers.
type CollectionCreateParams struct {
  ID          string   // optional; empty = mint id.Generate("coll-") = "coll-" + 16 hex (pkg/id/id.go:18)
  OwnerID     string
  Name        string
  Description string
  MemberIDs   []string
  AddedBy     string
}
type CollectionUpdateParams struct {
  Name        *string
  Description *string
}
var ErrCollectionNameTaken = errors.New("collection name already exists")
var ErrCollectionNotFound  = errors.New("collection not found")

-- internal/session/store.go Store interface additions (both stores, same semantics)
CreateCollection(ctx context.Context, p CollectionCreateParams) (*Collection, error)
UpdateCollection(ctx context.Context, id string, p CollectionUpdateParams) (*Collection, error)
DeleteCollection(ctx context.Context, id string) error
GetCollection(ctx context.Context, id string) (*Collection, error)
ListCollections(ctx context.Context, ownerID string) ([]*Collection, error) // ownerID "" = all
AddCollectionMember(ctx context.Context, collectionID, sessionID, note, addedBy string) (*Collection, error)
RemoveCollectionMember(ctx context.Context, collectionID, sessionID string) (*Collection, error)
CollectionIDsForSession(ctx context.Context, sessionID string) ([]string, error)
ListCollectionMembers(ctx context.Context, collectionID string) ([]CollectionMember, error)

// Rules:
// - timestamps via migrate.IsoTime (UTC fixed-width); created_at/updated_at/added_at all IsoTime.
// - name trimmed, must be non-empty (empty/whitespace -> error); duplicate (owner_id,name) -> ErrCollectionNameTaken.
// - unknown collection id on get/update/delete/member-add/remove/list-members -> ErrCollectionNotFound.
// - add member is IDEMPOTENT (existing pair: no error, position unchanged); position = max(position)+1.
// - remove member is IDEMPOTENT (missing pair: no error, returns current collection).
// - member ordering: position ASC, added_at ASC, session_id ASC. Collection.MemberIDs follows it.
// - DeleteSession (SQLiteStore.Delete store_sqlite.go:1307; MemoryStore.Delete session.go:941) also
//   deletes that session's membership rows; deleting a session NEVER deletes collections.
// - DeleteCollection removes its membership rows (FK cascade) and never touches sessions.
// - MemoryStore implementations live in internal/session/collections_memory.go (one-line hook call
//   added in MemoryStore.Delete in session.go).
```

### C2: Aging config (owner: 01-backend/02-aging-policy.md)

```
-- internal/config/schema_workflow.go AgingConfig (:589) additions
KeepHotDays           int   `json:"keep_hot_days" toml:"keep_hot_days"`                       // default 90
NeverArchiveHot       *bool `json:"never_archive_hot,omitempty" toml:"never_archive_hot,omitempty"` // nil = true
RollTogether          *bool `json:"roll_together,omitempty" toml:"roll_together,omitempty"`   // nil = true
PruneInsteadOfArchive bool  `json:"prune_instead_of_archive" toml:"prune_instead_of_archive"` // default false

func (a AgingConfig) EffectiveNeverArchiveHot() bool // nil -> true
func (a AgingConfig) EffectiveRollTogether() bool    // nil -> true

NormalizeSessionAgingDefaults (:617): KeepHotDays == 0 -> 90
  (existing grace_days 45, cold_grace_days 365, interval_hours 24 unchanged)
ValidateSessionAging (:634): KeepHotDays >= 0 (existing checks unchanged)
```

### C3: Archive policy + daemon wiring (owner: 01-backend/02-aging-policy.md)

```
-- internal/session/archive/manager.go Options (:37) additions
KeepHotDays           int  // 0 -> 90 (default applied in NewManagerWithOptions beside :129-134)
NeverArchiveHot       bool // effective value (daemon passes cfg.Session.Aging.EffectiveNeverArchiveHot())
RollTogether          bool // effective value (daemon passes cfg.Session.Aging.EffectiveRollTogether())
PruneInsteadOfArchive bool

-- internal/session/archive/manager.go RolloverReport (:68) addition
Pruned []string `json:"pruned"` // session ids deleted by the prune path

-- Semantics (R5/R6/R7):
-- R5 never_archive_hot (Manager.NeverArchiveHot): a member of ANY collection is ineligible
--    ("never archive hot sessions"). keep_hot_days override (never_archive_hot off): a member is
--    eligible at last_activity + KeepHotDays days; archived grace and cold grace do NOT apply to
--    members. Non-members are unchanged. Existing exclusions stay in force for members too
--    (current UTC month bucket, attached clients, foreground, live lease, parked turns,
--    child descriptors). Members of no collection follow default rules.
-- R6 RollTogether on: all members of one collection move into ONE archive file bucketed by the
--    UTC month of the most recently active member; the collection rolls as a unit only when
--    EVERY member is eligible this run - otherwise the whole collection is skipped (RolloverReport.Skipped).
--    RollTogether off: each member rolls by its own last_activity month.
-- R7 PruneInsteadOfArchive on: an eligible session is DELETED from hot (deleteAggregateTx) and NO
--    archive file is written; the id is appended to RolloverReport.Pruned (not Rolled).
--    never_archive_hot still blocks prune for collection members.
--    Prune is a deletion: it also removes that session's session_collection_members rows (same
--    cleanup as DeleteSession). Archive rollover (R6) KEEPS membership rows - a collection stays
--    intact across the archive boundary.

-- Daemon wiring: internal/daemon/components_boot_session.go:110-133 populates archive.Options from
-- cfg.Session.Aging: KeepHotDays, NeverArchiveHot: agingCfg.EffectiveNeverArchiveHot(),
-- RollTogether: agingCfg.EffectiveRollTogether(), PruneInsteadOfArchive.
```

### C4: RPC + HTTP contract (owner: 01-backend/03-collections-surfaces.md)

```
-- RPC topics: registered in internal/session/session.go handler map (~:2299) + dispatch switch (~:2486)
session.collection.list          {owner_id?}                                  -> {collections: [Collection]}
session.collection.get           {collection_id}                              -> {collection: Collection, members: [CollectionMember]}
session.collection.create        {name, description?, owner_id?, session_ids?} -> {collection: Collection}
session.collection.update        {collection_id, name?, description?}          -> {collection: Collection}
session.collection.delete        {collection_id}                               -> {}
session.collection.add_member    {collection_id, session_id, note?}            -> {collection: Collection}
session.collection.remove_member {collection_id, session_id}                   -> {collection: Collection}
-- owner_id defaults to caller identity when present (same convention as sessions API), else "".
-- (Authoring-time clarification: the RPC BusMessage carries no identity, so the RPC owner_id is
-- EXPLICIT only and "" means all owners for list; HTTP stamps owner from IdentityFromContext when
-- present - identical to handleSessionCreate api_handlers.go:883.)

-- HTTP routes: registered in internal/comm/http/server.go beside :1844-1888
GET    /api/v1/session-collections                     -> {collections: [Collection]}
POST   /api/v1/session-collections                     -> 201 Collection
GET    /api/v1/session-collections/{id}                -> {collection: Collection, members: [CollectionMember]}
PATCH  /api/v1/session-collections/{id}                -> Collection
DELETE /api/v1/session-collections/{id}                -> 200 {}
POST   /api/v1/session-collections/{id}/members        -> Collection {session_id, note?}
DELETE /api/v1/session-collections/{id}/members/{session_id} -> Collection

-- JSON mirrors Collection (collection_id is the id key on member-route bodies/paths; Collection.id stays "id"
-- consistent with the sessions API row shape). Errors: 404 unknown collection, 409 duplicate name
-- (errors.Is against session.ErrCollectionNotFound / session.ErrCollectionNameTaken); 400 on empty name.
```

### C5: UI contract (owner: 02-ui/01-tui-collections.md + 02-flutter-sessions-collections.md + 03-flutter-aging-settings.md)

```
-- Sessions view gains a lane switch: "sessions" | "collections" (TUI + Flutter parity).
-- Collections lane lists collections: name, member count, derived state row
--   "hot · never archived" when EffectiveNeverArchiveHot() is true,
--   else "hot until <last_activity + keep_hot_days>" (derived from config + member timestamps).
-- Lane header shows a read-only aging policy row: "keep hot 90d", "never archive", "rolls together"
--   reflecting effective config, plus a settings link (Flutter: routes to /settings; TUI: hint line).
-- "collections" lane has a "+" control: opens a "new collection" dialog with name, description and a
--   searchable multi-select picker over sessions (N selected footer). On create the collection appears
--   in the lane and selected session rows get a collection chip. NO automations tab (DEFERRED, R9).
-- Picking a collection filters the session feed to its members (filter cleared by picking the active
--   collection again or switching lane). NO per-collection retention chips.
-- Collection rows and feed rows are read-through live config; all UI text lowercase.
-- Flutter settings: new "session aging" card (daemon settings sections) with controls:
--   keep collection members hot toggle (never_archive_hot),
--   keep hot period in days after last activity (keep_hot_days; disabled while never-archive on),
--   roll collection sessions together toggle (roll_together),
--   archived grace / cold grace (days after last activity) (grace_days, cold_grace_days),
--   check interval hours (interval_hours),
--   prune instead of archive toggle (prune_instead_of_archive).
--   Wired through the existing daemon-config surface with keys session.aging.* (see C5 NOTE below).
--
-- Pinned widget keys (GUIDE for gate tests + leaves; exact strings):
--   TUI: lane toggle key `c` (overridable via keybindings.sessions.lane in client.json5, default `c`);
--        `+` opens the new-collection dialog while in the collections lane; dialog submit key `enter`
--        with the picker focused on the searchable session list; header readout lowercase
--        `sessions | collections` with the active lane marked.
--   Flutter: `session-lane-sessions`, `session-lane-collections`, `collections-lane`,
--        `collection-row-<id>`, `collection-policy-row`, `new-collection-dialog`,
--        `collection-name-field`, `collection-description-field`, `collection-picker-search`,
--        `collection-picker-session-<id>`, `collection-picker-count` (`<N> selected`),
--        `collection-create-submit`, `session-collection-chip-<id>`.
--   Flutter settings: `session-aging-card`, `session-aging-never-archive-hot`,
--        `session-aging-keep-hot-days`, `session-aging-roll-together`,
--        `session-aging-grace-days`, `session-aging-cold-grace-days`,
--        `session-aging-interval-hours`, `session-aging-prune-instead-of-archive`,
--        `session-aging-save`.
--
-- C5 NOTE (authoring-time anchor verification, 2026-12-28): no config.get / config.set RPC is
-- registered in the daemon (only internal/rpc/proxy.go:198 config.reload; internal/tui/command_handler.go:1582
-- calls a method with no handler). The existing daemon config get/set surface used by the GUI settings
-- hub is HTTP: GET/POST /api/v1/config/main (internal/comm/http/main_config_handlers.go:68,95;
-- ui/flutter_ui/lib/services/sdk_client.dart:2394,2422) with the JSON5 edit helpers already in
-- the settings feature (ui/flutter_ui/lib/features/settings/json5_ish.dart re-exports
-- lib/core/json5_ish.dart decodeJson5Object; the config-file card writes raw content). Leaf 03
-- therefore wires the card through
-- GET/POST /api/v1/config/main for the [session.aging] block, keys keep_hot_days,
-- never_archive_hot, roll_together, prune_instead_of_archive, grace_days, cold_grace_days,
-- interval_hours, preserving all other JSON5 content. Recorded in Open Questions Q1.
```

### C6: Tests (gates, hermetic e2e tier)

```
-- Repo policy: docs/workflows/e2e-testing.md "NO-NEW-UNIT-TESTS policy" (:268) - all new feature
-- tests go in the e2e tier; no new unit test files for new features.
-- Backend gate (01-backend/00T-backend-tests.md) creates e2e/suites/session-collections/
--   (//go:build e2e, package session_collections_test) covering C1/C2/C3/C4 and registers it in
--   e2e/manifest.json (suite + path_map "e2e/suites/session-collections" + scenarios).
-- UI gate (02-ui/00T-ui-tests.md) creates ui/flutter_ui/test/e2e/gui_collections_lane_test.dart,
--   ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart and
--   e2e/suites/tui-flows/collections_lane_test.go, and registers scenarios in e2e/manifest.json.
-- Gate leaves write tests ONLY and fail RED for missing implementation; implementation leaves must
--   NOT create, delete, skip or weaken gate tests (git diff of gate files must be empty).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | [01-backend/00T-backend-tests.md](01-backend/00T-backend-tests.md) | gate leaf | none | 90K | G0a |
| 00T | [02-ui/00T-ui-tests.md](02-ui/00T-ui-tests.md) | gate leaf | backend gate (manifest serialization) | 70K | G0b |
| 01 | [01-backend/01-collections-store.md](01-backend/01-collections-store.md) | leaf | backend gate validated | 85K | A |
| 02 | [01-backend/02-aging-policy.md](01-backend/02-aging-policy.md) | leaf | backend gate validated; 01 store | 85K | B |
| 03 | [01-backend/03-collections-surfaces.md](01-backend/03-collections-surfaces.md) | leaf | backend gate validated; 01 store | 80K | B |
| 01 | [02-ui/01-tui-collections.md](02-ui/01-tui-collections.md) | leaf | UI gate validated; C4 available in worktree (B) | 90K | C |
| 02 | [02-ui/02-flutter-sessions-collections.md](02-ui/02-flutter-sessions-collections.md) | leaf | UI gate validated; C4 available in worktree (B) | 90K | C |
| 03 | [02-ui/03-flutter-aging-settings.md](02-ui/03-flutter-aging-settings.md) | leaf | UI gate validated; C2 available in worktree (B) | 70K | C |

Branch orchestrators: [01-backend/orchestrator.md](01-backend/orchestrator.md),
[02-ui/orchestrator.md](02-ui/orchestrator.md).

Same-letter children are file-disjoint and dispatch together; the two gate leaves run in sequence
because both edit `e2e/manifest.json`. `02-ui/03-flutter-aging-settings.md` owns the
`docs/workflows/flutter_gui.md` edit for BOTH Flutter surfaces (file-serialization override; see
Dispatch Protocol).

## Dispatch Protocol

For each concurrency group, in dependency order. Full recipe: skill
`hierarchical-plan-execution`. Worktree: `/Users/caimlas/git/meept/.hermes/worktrees/collections`
(branch `plan/20261228-collections`). Every dispatch context names that absolute path as the working
directory and carries the leaf path, C1-C6, no-commit / no-git-add, explore-with-search_files-not-read_file,
write-once-and-stop, and the line-number-corruption rule.

### Phase 0a: Backend test gate

Dispatch `01-backend/00T-backend-tests.md` (tests only; must fail RED for missing implementation). It
owns the `e2e/manifest.json` edits first. Validate returned tests in-session (main model, never a
delegated reviewer) against the Test Gate matrix below; on any delta update the LESSER artifact (tests
or matrix) upward. Commit the gate tests in the worktree; set `01-backend` children to TESTS_VALIDATED.

### Phase 0b: UI test gate

After 0a is committed (so `e2e/manifest.json` has no concurrent writer), dispatch
`02-ui/00T-ui-tests.md`. Validate in-session against the matrix, commit, set `02-ui` children to
TESTS_VALIDATED.

### Phase 1: Concurrency Group A (backend store)

Dispatch `01-backend/01-collections-store.md`. Review in-session; commit; record REVIEWED. Group B
stays PENDING until this lands because 02 and 03 consume the C1 Store additions.

### Phase 2: Concurrency Group B (parallel)

One `delegate_task` call with two tasks: `01-backend/02-aging-policy.md` and
`01-backend/03-collections-surfaces.md`. Write targets are disjoint (02: internal/config,
internal/session/archive, internal/daemon; 03: internal/session/session.go,
internal/session/collections_handler.go, internal/comm/http). Review each in-session; commit each;
record REVIEWED.

### Phase 3: Concurrency Group C (parallel, 3 leaves)

One `delegate_task` call with three tasks: `02-ui/01-tui-collections.md`,
`02-ui/02-flutter-sessions-collections.md`, `02-ui/03-flutter-aging-settings.md`. File-serialization
override: `docs/workflows/flutter_gui.md` is written ONLY by 03 (it documents both the sessions-lane
and the session-aging card from C5); 02 must not edit it. `docs/workflows/tui.md` is written only by
01. Review each in-session; run `make fmt-gui` after the two Flutter leaves; commit each; record
REVIEWED.

### Phase 4: Integration review and top-level completion

After every child is REVIEWED: verify cross-leaf contracts (C1->C3->C4->C5), run the Integration Test
Plan commands, confirm gate-test files are unchanged from the gate commits, run
`make agents-check`, then commit integration changes, mark all children COMPLETE and report to the
parent (or commit the tree and hand off to `hierarchical-plan-execution` at the root).

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (C1-C6 signatures, types, paths)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff <gate-commit> -- <gate files>` is empty (any diff = NEEDS_FIXES)
- [ ] Tests written and passing (TDD followed; no new unit test files)
- [ ] Code follows project conventions (lowercase UI text, gofmt, dart format)
- [ ] No scope creep; no new package; no automations membership
- [ ] No debug artifacts (print debugging, TODOs, placeholders, commented-out code)
- [ ] No line-number corruption (`     N|` prefixes) in any source file

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Go (repo go.mod toolchain; do not pin GOTOOLCHAIN), Dart/Flutter (Riverpod), Markdown docs.
- **Naming:** Go exported identifiers as pinned in C1-C4; Dart lowercase file names, `snake_case` libraries.
- **Imports:** goimports grouping; no unused imports; Dart `make fmt-gui`.
- **Errors:** sentinel `errors.New` vars in `internal/session/collections.go`; wrap with `fmt.Errorf("...: %w", err)`; handlers map via `errors.Is`.
- **SQL:** explicit column lists; additive DDL in `migrate()`; timestamps via `migrate.IsoTime`; no `SELECT *`.
- **Testing:** hermetic e2e tier only (`e2e/suites/<name>/` with `//go:build e2e`; Dart `ui/flutter_ui/test/e2e`); `go test -tags e2e -count=1 -p 2`; `go test -p 2 -short ./internal/session/...` for regression sweeps.
- **UI text:** every visible string lowercase (TUI + Flutter); TUI/GUI parity.
- **Formatting:** `gofmt -w` on changed Go files; `make fmt-gui` after Dart changes; `make agents-check` before the tree commit.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | 'arbitrary session groups for a discreet but arbitrary set of sessions that have some relational significance to a user (for later retention)' — named 'collection'. | C1 data model; 01-collections-store.md T1-T3 | e2e/suites/session-collections store tests |
| R2 | chosen UI is the V1 'collections lane': sessions column gets a lane switch sessions \| collections; picking a collection filters the session feed; collections lane shows a read-only aging policy row (keep hot 90d, never archive, rolls together, settings link); collection rows show 'hot · never archived' derived state; NO per-collection retention chips. | C5; 02-ui/01-tui-collections.md; 02-ui/02-flutter-sessions-collections.md | tui-flows collections_lane_test.go; gui_collections_lane_test.dart |
| R3 | chosen creation flow is V1a: '+' opens a 'new collection' dialog with name, description and a searchable multi-select picker over sessions (tabs sessions\|automations in mockup; automations membership is DEFERRED to a follow-up GitHub issue — model stores session ids only). On create: collection appears in collections lane; selected session rows get a collection chip. | C5 create dialog; 01-tui-collections.md T4; 02-flutter-sessions-collections.md T3 | gui_collections_lane_test.dart create flow; tui collections create test |
| R4 | 'keep hot and rolls together: these should be global daemon settings, not a per-session artifact' — [session.aging] gains keep_hot_days (default 90), never_archive_hot (default true), roll_together (default true), prune_instead_of_archive (default false, in rollover defaults). | C2; 02-aging-policy.md T1 | session-collections aging config test |
| R5 | keep hot semantic (owner pick 1b): never_archive_hot on => collection members are never archived or pruned; when unchecked keep_hot_days is an OVERRIDE for collection members: member eligible at last_activity + keep_hot_days; archived grace and cold grace do NOT apply to members. Non-members unchanged. Existing exclusions (attached clients, foreground, live lease, parked turns, child descriptors, current UTC month bucket) stay. keep hot toggle off => members follow default rules. | C3; 02-aging-policy.md T2 | session-collections eligibility tests |
| R6 | roll_together on (default): all members of a collection move into ONE archive file bucketed by the month of the most recently active member; a collection rolls as a unit only when every member is eligible this run (otherwise the whole collection is skipped). roll_together off: each member rolls by its own last_activity month. | C3; 02-aging-policy.md T3 | session-collections roll-together tests |
| R7 | prune_instead_of_archive on: eligible sessions are deleted instead of moved to archive files (no archive file written); RolloverReport gains Pruned []string; keep hot still blocks prune for collection members. | C3 RolloverReport.Pruned; 02-aging-policy.md T4 | session-collections prune tests |
| R8 | surfaces + wiring: RPC session.collection.{list,get,create,update,delete,add_member,remove_member}; HTTP /api/v1/session-collections CRUD + members; TUI collections lane + create dialog; Flutter GUI sessions lane switch + create dialog with searchable picker; Flutter settings session-aging card wired to existing config get/set RPC (keys session.aging.*); docs updates (docs/workflows/archive.md, tui.md, flutter_gui.md and owning pkg docs). Follow repo AGENTS.md: lowercase UI text, TUI/GUI parity, every feature needs a user surface, no new package (collections code lives in internal/session; no AGENTS routing row needed unless you add a package — do not add one). | C4; C5; 03-collections-surfaces.md; 01-tui-collections.md; 02-flutter-sessions-collections.md; 03-flutter-aging-settings.md (config surface via GET/POST /api/v1/config/main, C5 NOTE) | session-collections RPC/HTTP tests; gui_session_aging_settings_test.dart; doc grep checks |
| R9 | DEFERRED: automations as collection members (mockup showed an automations tab). Model v1 = session ids only. Traceability row must say DEFERRED with follow-up GitHub issue note. | DEFERRED - follow-up GitHub issue to be filed by the orchestrator at tree completion (owner standing rule: discovered/deferred work gets an issue); no leaf implements automations membership | grep: no automations member code; collection tables carry session ids only |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-backend/00T-backend-tests | TESTS_VALIDATED | 1 | gate tests + manifest committed 4c39b2d39; RED confirmed; gate files carry build tag e2e && collections_pending (stub gate_pending_test.go keeps package loadable) - lift tag at backend integration |
| 02-ui/00T-ui-tests | TESTS_VALIDATED | 1 | UI gate committed 8a46f49e8; RED verified (missing keys/text, RPC method not found); no pending build tags |
| 01-backend/01-collections-store | COMPLETE | 1 | committed 8b33a5ea7; gate store arm GREEN |
| 01-backend/02-aging-policy | COMPLETE | 1 | committed 916ee78e7; gate aging arm GREEN |
| 01-backend/03-collections-surfaces | COMPLETE | 1 | committed 5b998a4ae; gate RPC/HTTP arm GREEN; backend gate tag lifted 1d6396a3a |
| 02-ui/01-tui-collections | COMPLETE | 1 | committed f71314590; TUI gate TestCollectionsLane GREEN (22.6s) |
| 02-ui/02-flutter-sessions-collections | COMPLETE | 1 | committed 17999cf75; gui_collections_lane_test + session_column_test GREEN (+14) |
| 02-ui/03-flutter-aging-settings | COMPLETE | 1 | committed 97df29dec; gate +3 GREEN after orchestrator pumpSettings runAsync fixture repair |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their branch's test-gate leaf reaches TESTS_VALIDATED; group B children additionally stay PENDING until 01-collections-store is REVIEWED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-backend/00T-backend-tests | 15m | 60 | full | none |
| 02-ui/00T-ui-tests | 15m | 60 | full | none |
| 01-backend/01-collections-store | 25m | 120 | full | none |
| 01-backend/02-aging-policy | 30m | 140 | full | `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/...` (~2-4m) |
| 01-backend/03-collections-surfaces | 25m | 120 | full | none |
| 02-ui/01-tui-collections | 25m | 120 | full | none |
| 02-ui/02-flutter-sessions-collections | 30m | 140 | full | `flutter test test/e2e/gui_collections_lane_test.dart` (~2-5m first build) |
| 02-ui/03-flutter-aging-settings | 20m | 90 | full | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the concurrency cap over file-disjoint leaves (group B = 2 tasks, group C = 3 tasks); children run under a no-progress stall watchdog, not a wall-clock cap, so the declared bounded sweeps above are progress. Orchestrator stall-steers at ~1.5x declared wall and audits tool calls at 2x; a declared gate exception names its expected duration. No leaf is thinking `low`: all six implementation leaves carry contract or test-design judgment.

## Integration Test Plan

Run in the worktree after all children are REVIEWED:

1. `go build ./...` - clean.
2. `gofmt -l internal/session internal/config internal/daemon internal/comm/http internal/tui e2e/suites/session-collections` - no output.
3. `go test -tags e2e -count=1 -p 2 ./e2e/suites/session-collections/...` - PASS (store, aging, RPC, HTTP).
4. `go test -tags e2e -count=1 -p 2 ./e2e/suites/tui-flows/...` - PASS (existing flows + collections lane).
5. `cd ui/flutter_ui && flutter test test/e2e/gui_collections_lane_test.dart test/e2e/gui_session_aging_settings_test.dart` - PASS.
6. `go test -p 2 -short ./internal/session/ ./internal/session/archive/ ./internal/config/ ./internal/comm/http/ ./internal/tui/... -count=1` - existing suites stay green.
7. `make agents-check` - passes with no new routing row.
8. `git diff <backend-gate-commit> -- e2e/suites/session-collections` and the UI gate files - empty.
9. Doc presence: `grep -n "collections\|keep_hot_days\|never_archive_hot\|roll_together\|prune_instead_of_archive" docs/workflows/archive.md docs/workflows/tui.md docs/workflows/flutter_gui.md` - each doc carries its surface.

Cross-boundary proofs: create a collection over RPC with 2 aged sessions + set `never_archive_hot` true -> rollover finds neither eligible; flip it off with `keep_hot_days=90` -> members eligible at last_activity+90d and roll into ONE archive file when `roll_together` is on; with `prune_instead_of_archive` on, report.Pruned lists the id and no archive file exists.

## Test Gate

Test leaves: `01-backend/00T-backend-tests.md` (G0a) and `02-ui/00T-ui-tests.md` (G0b) - dispatched in Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | Collection CRUD + store semantics (C1) | 01-collections-store.md T1-T3 | n/a (no new unit files - repo policy) | e2e/suites/session-collections collections_store_test.go | PENDING |
| F2 | MemoryStore parity + DeleteSession membership cleanup (C1) | 01-collections-store.md T2 | n/a | session-collections collections_store_test.go (memory arm) | PENDING |
| F3 | Aging config knobs + defaults + validation (C2) | 02-aging-policy.md T1 | n/a | session-collections aging_policy_test.go (config arm) | PENDING |
| F4 | never_archive_hot + keep_hot_days override eligibility (C3/R5) | 02-aging-policy.md T2 | n/a | session-collections aging_policy_test.go | PENDING |
| F5 | roll_together unit rolling + bucket override (C3/R6) | 02-aging-policy.md T3 | n/a | session-collections aging_policy_test.go | PENDING |
| F6 | prune_instead_of_archive + RolloverReport.Pruned (C3/R7) | 02-aging-policy.md T4 | n/a | session-collections aging_policy_test.go | PENDING |
| F7 | RPC session.collection.* topics + error mapping (C4) | 03-collections-surfaces.md T1 | n/a | session-collections rpc_http_test.go | PENDING |
| F8 | HTTP /api/v1/session-collections CRUD + members (C4) | 03-collections-surfaces.md T2 | n/a | session-collections rpc_http_test.go | PENDING |
| F9 | TUI collections lane, filter, create dialog (C5) | 02-ui/01-tui-collections.md | n/a | e2e/suites/tui-flows/collections_lane_test.go | PENDING |
| F10 | Flutter lane switch, collections list, create dialog, chips (C5) | 02-ui/02-flutter-sessions-collections.md | n/a | ui/flutter_ui/test/e2e/gui_collections_lane_test.dart | PENDING |
| F11 | Flutter session-aging settings card (C5) | 02-ui/03-flutter-aging-settings.md | n/a | ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- **Q1 (resolved for this tree, recorded):** R8/C5 say "existing config get/set RPC". Authoring-time
  anchor verification found NO `config.get` / `config.set` RPC registered in the daemon (only
  `config.reload` at internal/rpc/proxy.go:198 and a handlerless TUI call at
  internal/tui/command_handler.go:1582). The GUI settings hub's daemon-config surface is HTTP:
  GET/POST /api/v1/config/main (internal/comm/http/main_config_handlers.go:68,95;
  sdk_client.dart:2394,2422). Resolution: leaf 03 wires the card through that existing
  GET/POST /api/v1/config/main surface for the `[session.aging]` block using the existing json5_ish
  edit helper, keys `session.aging.*`. If the owner wants a true RPC pair, that is a follow-up issue.
- **Q2 (deferred):** automations as collection members (R9) - follow-up GitHub issue at tree completion.
- **Q3 (resolved for this tree):** `deleteAggregateTx` in internal/session/archive/rollover.go:482 is
  unexported; the prune path reuses it inside package archive, so no new export is needed.

## Notes

- ORCHESTRATOR DELTA (2026-12-29, pitfall 50h fixture repair): gate fixture
  ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart pumped /settings outside
  tester.runAsync; SettingsPage.initState microtask -> ClientConfigNotifier.load -> dio fake Timer
  never elapsed -> teardown invariant failure while all 3 test bodies passed. Fixed by wrapping
  tester.pumpWidget in tester.runAsync (same pattern as gui_collections_lane_test.pumpChatShell);
  assertions unchanged, +3 pass.
- DISCOVERED (TUI, not fixed): internal/tui/app.go:1337 global esc handler intercepts esc before
  SessionsModel.Update in non-chat views; the new-collection dialog's esc cancel is therefore
  model-level only. Mitigated by resetting the dialog on SessionsModel.Init. Left as found to keep
  shell key routing untouched.
- DISCOVERED (gate breadth): e2e/suites/tui-flows/collections_lane_test.go:111 asserts the filter
  on whole-app view content (couples to shell header text showing "collection: <name>"); passes.
- Transient: ui/flutter_ui/lib/features/home/widgets/session_column.dart RenderFlex overflow 103px
  observed once while sibling leaf was mid-edit; absent in post-integration runs.
- DISCOVERED ISSUE (orchestrator, 2026-12-29, to file as GitHub issue): pre-existing `session.*`
  RPC proxies return handler failures as a successful result envelope `{"error": "..."}` instead of a
  JSON-RPC error (surface: `internal/rpc/proxy.go` makeProxy + session handler sendResponse). The 7
  `session.collection.*` topics use `sessionErrorProxy` to promote the envelope; the general session.*
  behavior is unchanged and inconsistent. Evidence: rpc_http_test.go pre-wrapper run showed
  `result:map[error:collection name already exists]`.
- Backend integration (commit 1d6396a3a): backend gate suite ran GREEN with tag `e2e` only after the
  `collections_pending` tag was lifted and two unused RED-era test helpers (collectionsStrPtr,
  collectionsContains) were dropped from collections_store_test.go (no assertions changed).
- Verified anchor corrections vs the dispatch brief: `Session.OwnerID` is at
  internal/session/session.go:282 (not 190); `ListFiltered` is at internal/session/store_sqlite.go:1171;
  `Handler` dispatch switch starts at internal/session/session.go:2486; docs/workflows/tui.md sessions
  view is line 19; docs/workflows/flutter_gui.md settings hub is line 116 and origin filter line 185.
  docs/workflows/flutter_gui.md:187 still cites `features/sessions/sessions_list.dart`, which does not
  exist - the GUI session column is `ui/flutter_ui/lib/features/home/widgets/session_column.dart`
  (leaf 03 updates the doc text it touches; the stale path is otherwise left as found and reported).
- No new package: AGENTS.md routing table and `make agents-check` stay untouched.
- Gate leaves own all `e2e/manifest.json` edits; implementation leaves never touch gate files.
