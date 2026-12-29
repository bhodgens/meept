# Session Collections - UI Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (1 test-gate leaf + 3 implementation leaves)
- **Scope:** The V1 collections lane in the TUI and Flutter GUI sessions views, the new-collection dialog with a searchable session picker, collection chips on session rows, and the Flutter session-aging settings card.

## Goal

Give collections a real user surface on both clients with TUI/GUI parity: a `sessions | collections`
lane switch in the sessions column, a collections list with derived hot-state text and a read-only
aging policy row, a `+` new-collection dialog (name, description, searchable multi-select session
picker, N selected footer) that creates over the C4 RPC/HTTP surface, a filtered session feed when a
collection is picked, and a Flutter settings card that edits the `[session.aging]` knobs from C2.
All visible text is lowercase. No automations tab (R9 deferred).

## Architecture

- TUI: `internal/tui/models/sessions.go:56` (`SessionsModel`) gains lane state, a collections fetch
  via `session.collection.list`/`get`, the lane switch key and the create dialog; new collection
  model/helpers in a new file `internal/tui/models/collections.go` (same package). Keybindings stay
  overridable in client.json5 beside `keybindings.sessions.origin_filter` / `group_mode`
  (`sessions.go:281`).
- Flutter sessions lane: `ui/flutter_ui/lib/features/home/widgets/session_column.dart:307`
  (`SessionColumnMode`) gains the lane switch (sessions | collections) at the column header; new
  `ui/flutter_ui/lib/features/home/widgets/collections_lane.dart` and
  `new_collection_dialog.dart`; HTTP client methods in
  `ui/flutter_ui/lib/services/sdk_client.dart` (beside `listSessions` :755); provider state in
  `ui/flutter_ui/lib/services/session_notifier.dart` (`SessionState` :67, `SessionNotifier` :107).
- Flutter settings: `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:26`
  (`daemonSettingsSections()`) gains a `session aging` section; a new
  `ui/flutter_ui/lib/features/settings/session_aging_card.dart` holds the controls; config read/write
  goes through `getMainConfig`/`saveMainConfig` (`sdk_client.dart:2394,2422`, GET/POST
  `/api/v1/config/main`) editing the `session.aging` JSON5 block.
- File ownership keeps the three leaves parallel-safe (see table below).

## Interface Contracts

Consumed from master (full definitions live there - this branch does not restate them):

- **C2 Aging config** - keys `keep_hot_days`, `never_archive_hot`, `roll_together`, `prune_instead_of_archive`, plus existing `grace_days`, `cold_grace_days`, `interval_hours`; effective defaults nil = true, keep_hot_days 90.
- **C4 RPC + HTTP contract** - `session.collection.*` topics and `/api/v1/session-collections` routes/JSON.
- **C5 UI contract** - lane switch, collections lane content, derived state, policy row, create dialog, filter, chips, settings card controls.
- **C6 Tests** - UI gate leaf.

Branch-local file ownership (enforced at review):

| File / path | Owner leaf |
|---|---|
| internal/tui/models/sessions.go, internal/tui/models/collections.go, docs/workflows/tui.md | 01-tui-collections.md |
| ui/flutter_ui/lib/features/home/widgets/session_column.dart, collections_lane.dart, new_collection_dialog.dart, ui/flutter_ui/lib/services/sdk_client.dart, ui/flutter_ui/lib/services/session_notifier.dart, ui/flutter_ui/lib/models/* | 02-flutter-sessions-collections.md |
| ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart, session_aging_card.dart, docs/workflows/flutter_gui.md (BOTH Flutter surface doc edits) | 03-flutter-aging-settings.md |
| ui/flutter_ui/test/e2e/gui_collections_lane_test.dart, gui_session_aging_settings_test.dart, e2e/suites/tui-flows/collections_lane_test.go, e2e/manifest.json | 00T-ui-tests.md (gate) |

No leaf edits another leaf's files. `docs/workflows/flutter_gui.md` has ONE writer (03) by design.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | [00T-ui-tests.md](00T-ui-tests.md) | gate leaf | backend gate committed (manifest serialization) | 70K | G0b |
| 01 | [01-tui-collections.md](01-tui-collections.md) | leaf | UI gate validated | 90K | C |
| 02 | [02-flutter-sessions-collections.md](02-flutter-sessions-collections.md) | leaf | UI gate validated | 90K | C |
| 03 | [03-flutter-aging-settings.md](03-flutter-aging-settings.md) | leaf | UI gate validated | 70K | C |

Group C is 3 file-disjoint leaves dispatched in ONE `delegate_task` call.

## Dispatch Protocol

### Phase 0 (G0b): UI test gate

After the backend gate leaf has committed its `e2e/manifest.json` edits, dispatch
`00T-ui-tests.md`: tests ONLY, fail RED for missing-implementation reasons. Validate in-session
(main model) against the Test Gate matrix; apply the delta protocol; commit the gate files; set the
three UI implementation children to TESTS_VALIDATED.

### Phase 1: Group C (3 parallel leaves)

One `delegate_task` call with three tasks: `01-tui-collections.md`,
`02-flutter-sessions-collections.md`, `03-flutter-aging-settings.md`. Briefs carry the leaf path,
C2/C4/C5/C6, the file-ownership table, the worktree absolute path, and "Do NOT commit. Do NOT run git
add. Do NOT edit any file owned by a sibling leaf." Each brief also states the backend surfaces
already exist in the worktree (C4 landed in group B) so tests can be driven GREEN end to end.

### Phase 2: Review and commit each child

Review in-session: read changed files, check C5 text/keys/behavior, run the leaf's verify commands,
run `make fmt-gui` for Dart changes. Pass: commit with `git add <exact files>`, status REVIEWED. Gaps:
re-dispatch with findings (max 3 cycles), status back to IN_PROGRESS.

### Phase 3: Integration review

Verify TUI/Flutter parity against C5 (same lane labels, same derived state strings, same policy row
chips), confirm gate files unchanged, run the Integration Test Plan, commit integration changes, mark
children COMPLETE and report to master.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] C5 UI contract satisfied item by item: lane switch labels, collections list fields, derived
      `hot · never archived` / `hot until ...`, policy row chips + settings link, `+` dialog (name,
      description, searchable multi-select picker, N selected footer), chips on session rows, filter
      on pick, NO per-collection retention chips, NO automations tab
- [ ] All UI text lowercase
- [ ] Gate tests untouched (`git diff <ui-gate-commit> -- <gate files>` empty)
- [ ] Only leaf-owned files modified (docs/workflows/flutter_gui.md only by 03)
- [ ] gofmt / `make fmt-gui` clean; no debug artifacts; no line-number corruption
- [ ] No scope creep (no automations membership)

Output: APPROVED or a list of specific gaps with file:line.

## Coding Conventions

- **Languages:** Go 1.x + bubbletea v2 (TUI), Dart/Flutter + Riverpod (GUI).
- **UI text:** all lowercase (repo hard rule); TUI uses bubblezone clickable elements; TUI tables sized via `internal/tui/tableutil.Size`/`SetRows` when a table is used.
- **Naming:** Dart files snake_case; widget keys lowercase kebab (e.g. `session-collections-lane`, `new-collection-dialog`).
- **Dart:** shared code avoids top-level `dart:io`; guard with `kIsWeb`.
- **Testing:** Dart widget/provider tests under `ui/flutter_ui/test/e2e` (`flutter test test/e2e`, run from `ui/flutter_ui`); TUI e2e under `e2e/suites/tui-flows` with `//go:build e2e` driven by the headless `tuiDriver` (`driver_test.go`).
- **Formatting:** `gofmt -w` Go files; `make fmt-gui` after Dart changes.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R2 | chosen UI is the V1 'collections lane': sessions column gets a lane switch sessions \| collections; picking a collection filters the session feed; collections lane shows a read-only aging policy row (keep hot 90d, never archive, rolls together, settings link); collection rows show 'hot · never archived' derived state; NO per-collection retention chips. | C5; 01-tui-collections.md T1-T2; 02-flutter-sessions-collections.md T1-T2 | tui-flows/collections_lane_test.go; gui_collections_lane_test.dart |
| R3 | chosen creation flow is V1a: '+' opens a 'new collection' dialog with name, description and a searchable multi-select picker over sessions (tabs sessions\|automations in mockup; automations membership is DEFERRED to a follow-up GitHub issue — model stores session ids only). On create: collection appears in collections lane; selected session rows get a collection chip. | C5 create dialog; 01-tui-collections.md T3; 02-flutter-sessions-collections.md T3 | gui_collections_lane_test.dart create arm; tui collections create test |
| R8 (UI part) | TUI collections lane + create dialog; Flutter GUI sessions lane switch + create dialog with searchable picker; Flutter settings session-aging card wired to existing config get/set (keys session.aging.*); docs updates (docs/workflows/tui.md, flutter_gui.md and owning pkg docs); lowercase UI text, TUI/GUI parity, no new package | C5; 01-tui-collections.md T4; 03-flutter-aging-settings.md T1-T3; C5 NOTE config surface | gui_session_aging_settings_test.dart; docs grep |
| R9 | DEFERRED: automations as collection members (mockup showed an automations tab). Model v1 = session ids only. Traceability row must say DEFERRED with follow-up GitHub issue note. | DEFERRED - follow-up GitHub issue filed by master orchestrator; no UI leaf renders an automations tab | grep: no automations tab/member code in tui or flutter collections files |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-ui-tests | TESTS_VALIDATED | 1 | gate committed 8a46f49e8; TUI keys: c lane toggle, + dialog, enter pick; Flutter keys: session-lane-collections, collections-lane, collection-row-<id>, session-collection-chip-<id>, session-aging-save; '+' or Icons.add inside collections-lane; 8 aging label strings |
| 01-tui-collections | COMPLETE | 1 | committed f71314590; TUI gate GREEN; adds key internal/tui/config.go Lane 'c' + app.go header filter display |
| 02-flutter-sessions-collections | COMPLETE | 1 | committed 17999cf75; gui_collections_lane_test +7 GREEN; collections lane shown alongside filtered feed |
| 03-flutter-aging-settings | COMPLETE | 1 | committed 97df29dec; gate +3 GREEN after fixture repair (pumpSettings wrapped in tester.runAsync; assertions unchanged) |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T-ui-tests reaches TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-ui-tests | 15m | 60 | full | none |
| 01-tui-collections | 25m | 120 | full | none |
| 02-flutter-sessions-collections | 30m | 140 | full | `flutter test test/e2e/gui_collections_lane_test.dart` (~2-5m first build) |
| 03-flutter-aging-settings | 20m | 90 | full | none |

Dispatch policy: one `delegate_task` call for the group C wave (3 file-disjoint tasks); children run under a no-progress stall watchdog, not a wall-clock cap, so the declared bounded Dart build/test sweep is progress. Stall-steer at ~1.5x declared wall; audit tool calls at 2x.

## Integration Test Plan

1. `go build ./...` - clean.
2. `gofmt -l internal/tui` - no output.
3. `cd ui/flutter_ui && flutter test test/e2e/gui_collections_lane_test.dart test/e2e/gui_session_aging_settings_test.dart` - PASS.
4. `cd ui/flutter_ui && flutter test test/e2e/gui_session_column_test.dart test/e2e/gui_flows_test.dart` - existing GUI pins stay green.
5. `go test -tags e2e -count=1 -p 2 ./e2e/suites/tui-flows/...` - PASS.
6. `go test -p 2 -short ./internal/tui/... -count=1` - existing TUI tests green.
7. `git diff <ui-gate-commit> -- ui/flutter_ui/test/e2e/gui_collections_lane_test.dart ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart e2e/suites/tui-flows/collections_lane_test.go e2e/manifest.json` - empty.
8. Doc presence: `grep -n "collections" docs/workflows/tui.md docs/workflows/flutter_gui.md`; `grep -n "session aging\|keep_hot_days" docs/workflows/flutter_gui.md`.
9. `make agents-check` - passes.

Parity proof: the same strings (`sessions`, `collections`, `keep hot`, `never archive`, `rolls
together`, `hot · never archived`, `new collection`, `N selected`) appear in both the TUI and Flutter
sources; both deselect to the unfiltered feed.

## Test Gate

Test leaf: `00T-ui-tests.md` (G0b) - dispatched in Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F9 | TUI collections lane, derived state, policy row, filter, create dialog, chips (C5) | 01-tui-collections.md T1-T4 | n/a | e2e/suites/tui-flows/collections_lane_test.go | PENDING |
| F10 | Flutter sessions lane switch, collections list, filter, create dialog + picker, chips (C5) | 02-flutter-sessions-collections.md T1-T4 | n/a | ui/flutter_ui/test/e2e/gui_collections_lane_test.dart | PENDING |
| F11 | Flutter session-aging settings card controls + config read/write (C5/C2) | 03-flutter-aging-settings.md T1-T3 | n/a | ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- **Q1:** R8 says "existing config get/set RPC"; verified anchors show no such RPC in the daemon, so the
  settings card uses HTTP GET/POST /api/v1/config/main (master C5 NOTE, Open Questions Q1). If the
  owner later adds a config RPC pair, the card's config adapter is one file to swap.
- **Q2:** automations tab is DEFERRED (R9) - no UI leaf renders it.

## Notes

- Stale doc path found at authoring time: docs/workflows/flutter_gui.md:187 and
  docs/workflows/session.md:150 cite `ui/flutter_ui/lib/features/sessions/sessions_list.dart`, which
  does not exist - the real session column is
  `ui/flutter_ui/lib/features/home/widgets/session_column.dart`. Leaf 03 corrects the line it touches
  in flutter_gui.md; the session.md line is reported, not silently rewritten.
- TUI and Flutter fetch collections through the existing RPC/HTTP client paths (`rpc.Call` in
  internal/tui, `sdk_client` in Flutter); no new transport.
