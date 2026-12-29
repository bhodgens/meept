# Flutter GUI Sessions Collections Lane - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The UI test gate ALREADY EXISTS
> and is committed (`ui/flutter_ui/test/e2e/gui_collections_lane_test.dart`): make it pass GREEN.
> Implement ALL tasks below. Do NOT delete, skip, weaken or rewrite any gate test - report a
> suspected-wrong gate test to the orchestrator instead. Do NOT commit. Do NOT run git add. Do NOT
> use read_file on existing source files - explore with search_files or terminal cat. After writing
> a file, do NOT read it back; write once and stop. Report what you built, files touched,
> deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement contract C5 for the Flutter sessions column: `sessions | collections` lane switch, collections lane (rows, derived hot state, read-only policy row + settings link), filter the session feed on pick, collection chips on session rows, and the new-collection dialog with a searchable multi-select session picker; plus the SDK/model/provider plumbing those need.
- **Dependencies:** UI gate `00T-ui-tests.md` validated; C4 surfaces in worktree (backend group B landed)
- **Estimated Context:** 90K
- **Budget:** wall 30m | tool calls 140 | thinking full
- **Budget exceptions:** `flutter test test/e2e/gui_collections_lane_test.dart` (~2-5m first build)
- **Concurrency Group:** C

## Goal

Give the Flutter GUI a collections lane at parity with the TUI: the session column header gains a
`sessions | collections` lane switch; the collections lane lists collections with the derived
`hot · never archived` state and a read-only aging policy row (with a settings link to `/settings`);
picking a collection filters the session feed to its members; `+` opens the new-collection dialog
(name, description, searchable multi-select picker over sessions, `<N> selected` footer) which
creates over `POST /api/v1/session-collections`; created collections show in the lane and member
session rows carry chips.

## Context

- Session column: `ui/flutter_ui/lib/features/home/widgets/session_column.dart` - `SessionProjectGroup`
  `:278`, `enum SessionColumnMode` `:307` (`identityFeed | lanes | projectOnly`), pref key `:310`,
  `sessionColumnModeProvider` `:341`, filter pills `:107-130`, origin filter import `:65`.
  Add the lane switch in the column header; keep the existing column modes and filter pills working.
- Providers/services: `ui/flutter_ui/lib/services/session_notifier.dart` - `originFilterModes` `:10`,
  `SessionState` `:67`, `SessionNotifier` `:107`, `loadSessions` `:167`, `_fetchFiltered` `:209`;
  `sessionProvider` at `ui/flutter_ui/lib/providers/providers.dart:109`.
- HTTP client: `ui/flutter_ui/lib/services/sdk_client.dart` - `listSessions` `:755` (`_get`/`_post`/
  `_patch`/`_delete` helpers at `:369-450`), `getMainConfig` `:2394` (`GET /api/v1/config/main`
  returns `{content: "<json5 text>", ...}` - check the exact key in `:2394-2420`), `saveMainConfig`
  `:2422`.
- Models: `ui/flutter_ui/lib/models/session.dart` re-exports `Session` from `api_models.dart`
  (freezed). Put the new collection types in a NEW plain-Dart file
  `ui/flutter_ui/lib/models/collection.dart` (`Collection`, `CollectionMember`; `fromJson`/`toJson`;
  keys per C4) - do NOT edit the freezed `api_models.dart` (avoids build_runner churn).
- Config for the policy row: the GUI already reads the daemon main config via
  `GET /api/v1/config/main`; parse the `session.aging` block with the existing JSON5 decoder
  (`ui/flutter_ui/lib/core/json5_ish.dart` / `features/settings/json5_ish.dart` `decodeJson5Object`)
  and default (keep_hot_days 90, never_archive_hot true, roll_together true) on error.
- Docs: `ui/flutter_ui/lib/features/settings/*` is owned by leaf 03; do NOT edit settings files or
  `docs/workflows/flutter_gui.md` (leaf 03 owns that doc).
- File ownership: you own `ui/flutter_ui/lib/features/home/widgets/session_column.dart`, new
  `collections_lane.dart`, new `new_collection_dialog.dart`, `ui/flutter_ui/lib/models/collection.dart`,
  `ui/flutter_ui/lib/services/sdk_client.dart`, `ui/flutter_ui/lib/services/session_notifier.dart`,
  `ui/flutter_ui/lib/providers/providers.dart`. Do NOT touch `ui/flutter_ui/test/**`,
  `e2e/**`, `internal/**`, settings files.

## Verified Anchors

- ui/flutter_ui/lib/features/home/widgets/session_column.dart:65,107,129,278,307,310,341.
- ui/flutter_ui/lib/services/session_notifier.dart:10,67,107,167,209.
- ui/flutter_ui/lib/services/sdk_client.dart:369-450 helpers, :755 `listSessions`, :2394 `getMainConfig`, :2422 `saveMainConfig`.
- ui/flutter_ui/lib/models/session.dart:1 (re-export); ui/flutter_ui/lib/models/collection.dart - new file (this leaf).
- ui/flutter_ui/lib/providers/providers.dart:109 `sessionProvider`.
- ui/flutter_ui/test/e2e/gui_collections_lane_test.dart (gate test - read with terminal cat to match keys/labels).
- master C5 pinned widget keys (`session-lane-sessions`, `session-lane-collections`, `collections-lane`,
  `collection-row-<id>`, `collection-policy-row`, `new-collection-dialog`, `collection-name-field`,
  `collection-description-field`, `collection-picker-search`, `collection-picker-session-<id>`,
  `collection-picker-count`, `collection-create-submit`, `session-collection-chip-<id>`).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `Collection` / `CollectionMember` Dart models (C1/C4 JSON keys), SDK methods
  `listCollections()`, `createCollection({name, description, sessionIds})`,
  `updateCollection`, `deleteCollection`, `addCollectionMember`, `removeCollectionMember`,
  notifier state for collections + active collection filter.
- Flutter widgets `CollectionsLane`, `NewCollectionDialog` and the lane switch on the session column.

### What This Leaf Consumes

- C5 UI contract (master) - lane switch, derived state string, policy row chips + settings link,
  dialog fields, `N selected` footer, chips, pinned widget keys.
- C4 RPC + HTTP contract - `/api/v1/session-collections*` routes and JSON.
- C1 data model - Collection/CollectionMember field names.
- C2 Aging config keys (`keep_hot_days`, `never_archive_hot`, `roll_together`).
- C6 Tests - `ui/flutter_ui/test/e2e/gui_collections_lane_test.dart`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Collection models + SDK methods + notifier collection state | Create: `ui/flutter_ui/lib/models/collection.dart`; Modify: `ui/flutter_ui/lib/services/sdk_client.dart`, `ui/flutter_ui/lib/services/session_notifier.dart`, `ui/flutter_ui/lib/providers/providers.dart` | `cd ui/flutter_ui && flutter test test/e2e/gui_collections_lane_test.dart` | gate compile-RED: missing models/methods | models + methods compile; notifier exposes collections list + activeCollectionId + refresh/create | Given the stub daemon; When `loadCollections()`; Then `Collection.fromJson` parses `id/name/description/owner_id/created_at/updated_at/member_ids`; `createCollection` POSTs `{name, description, session_ids}` to `/api/v1/session-collections` |
| T2 | Lane switch + collections lane (rows, derived state, policy row, settings link) + feed filter on pick | Create: `ui/flutter_ui/lib/features/home/widgets/collections_lane.dart`; Modify: `ui/flutter_ui/lib/features/home/widgets/session_column.dart` | `cd ui/flutter_ui && flutter test test/e2e/gui_collections_lane_test.dart` | gate fails: no lane switch / lane rows | lane switch renders `sessions`/`collections`; collections lane lists `collection-row-<id>` with name, member count, derived `hot · never archived` (or `hot until <date>`) and `collection-policy-row` (`keep hot 90d`, `never archive`, `rolls together`, settings link -> `/settings`); picking a collection filters the session feed to `member_ids`; re-pick or lane switch clears the filter | Given two collections and sessions; When `session-lane-collections` tapped then a row tapped; Then the feed shows only its members and no retention chips render |
| T3 | `+` new-collection dialog (name, description, searchable multi-select picker, `N selected` footer) + chips on session rows | Create: `ui/flutter_ui/lib/features/home/widgets/new_collection_dialog.dart`; Modify: `ui/flutter_ui/lib/features/home/widgets/collections_lane.dart`, `session_column.dart` | `cd ui/flutter_ui && flutter test test/e2e/gui_collections_lane_test.dart` | gate fails: dialog missing / create not posted | `+` opens `new-collection-dialog` with `collection-name-field`, `collection-description-field`, `collection-picker-search` filtering `collection-picker-session-<id>` rows, `collection-picker-count` reading `0 selected` -> `1 selected`, `collection-create-submit` POSTing then closing; new row appears in the lane; member rows get `session-collection-chip-<id>` | Given the collections lane; When `+`, type name + description, search, tap a session, submit; Then the POST body carries the name/description/session_ids, the lane shows the new collection and the member row shows a chip |

**Behaviour rules:**
- Lane labels/strings lowercase; `hot · never archived` uses the middle dot U+00B7 exactly.
- Derived state uses the config read from `GET /api/v1/config/main` -> `session.aging` block with the
  same defaults as C2 (never_archive_hot nil/absent = true, keep_hot_days 0/absent = 90).
- Policy row is READ-ONLY (no toggles); settings link routes to `/settings` (existing router).
- No automations tab, no per-collection retention chips.
- The lane state is UI state (a StateProvider/Notifier field); do not persist a new pref unless the
  existing column-mode pref pattern demands it (optional pref `gui_session_column_lane`, default
  `sessions`).
- Dialog uses `showDialog` with the pinned keys; picker is a searchable `TextField` over the loaded
  sessions (`sessionProvider` state or the existing session list source used by the column).

## Self-Verification Checklist

- [ ] Gate test `gui_collections_lane_test.dart` GREEN; gate file untouched
- [ ] `cd ui/flutter_ui && flutter analyze lib/features/home lib/models lib/services` clean (or no new issues)
- [ ] `make fmt-gui` run; existing `gui_session_column_test.dart` and `gui_flows_test.dart` stay green
- [ ] `flutter test test/e2e/gui_collections_lane_test.dart` green
- [ ] All pinned keys rendered exactly; all visible text lowercase
- [ ] Only owned files modified; no settings file or `docs/workflows/flutter_gui.md` edits
- [ ] No debug artifacts; no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] C5 Flutter lane items all present with pinned widget keys
- [ ] SDK methods hit the C4 routes with the exact JSON keys; errors surfaced (snackbar/inline)
- [ ] Policy row read-only, settings link routed; derived state text exact; lowercase
- [ ] Feed filter actually narrows the column rows; clearing restores it; chips from `member_ids`
- [ ] Existing session column tests still green; `make fmt-gui` clean
- [ ] Gate test untouched; no settings/doc files touched; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- `SessionColumnMode` has three existing modes (identityFeed/lanes/projectOnly); the new lane switch
  is a SEPARATE axis (sessions | collections) on the column header - do not overload the enum.
- The stub daemon mutates its in-memory collections list on POST/PATCH/DELETE so the created row can
  be asserted after the dialog closes.
- If `getMainConfig` returns content under a different key, read the method at `sdk_client.dart:2394`
  and use that key (the gate stub matches it).
