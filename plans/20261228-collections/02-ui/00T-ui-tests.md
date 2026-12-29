# UI Test Gate (TUI + Flutter collections lane + session-aging card) - Test-Gate Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this test-gate leaf. Write TESTS ONLY - no
> production code, no implementation. Every test must fail RED because the implementation is missing
> (compile-RED on undefined widgets/keys is acceptable). Do NOT delete, skip, or weaken tests. Do NOT
> commit. Do NOT run git add. Do NOT use read_file on existing source files - explore with
> search_files or terminal cat. After writing a file, do NOT read it back; write once and stop.
> Report files touched, verify output, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Create the UI gate tests: Dart widget tests `gui_collections_lane_test.dart` + `gui_session_aging_settings_test.dart`, the TUI e2e `e2e/suites/tui-flows/collections_lane_test.go`, stub-daemon support routes, and `e2e/manifest.json` scenario entries.
- **Dependencies:** backend gate committed (manifest writer ordering); C4/C5/C2 pinned in master
- **Estimated Context:** 70K
- **Budget:** wall 15m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** G0b

## Goal

Pin the C5 UI contract (both clients) and the C5 settings card before any UI implementation leaf
runs: lane switch, collections list with derived state text, read-only policy row, filter on pick,
create dialog with searchable multi-select picker and N-selected footer, collection chips on session
rows, no retention chips, no automations tab, and the settings card controls + config write.

## Context

- Dart e2e tier: `ui/flutter_ui/test/e2e/*.dart` run from `ui/flutter_ui` with
  `flutter test test/e2e` (`docs/workflows/e2e-testing.md:19-53`, manifest runner `dart`).
  Bootstrap: `ui/flutter_ui/test/e2e/pump_app.dart` (`stubOverrides(daemon)`), in-process scripted
  server `ui/flutter_ui/test/e2e/stub_daemon.dart` (`StubDaemon`; routing switch around `:523-730`,
  `POST /api/v1/bus/call` recording at `:618`, `GET /api/v1/config/client` at `:671`).
  Reference test shape: `ui/flutter_ui/test/e2e/gui_session_column_test.dart` (keys, pump_app).
- TUI e2e tier: `e2e/suites/tui-flows/` (`//go:build e2e`, package `tuiflows`), headless driver in
  `driver_test.go` (`tuiDriver`, `startTUIAgainst(t, stack)`, `sendKey`, `settle`, `finish`);
  palette-to-sessions pattern at `e2e/suites/tui-flows/tui_flows_test.go:60-84`.
- Harness: `harness.Start(t)`, `harness.DialRPC(t, stack.SocketPath).CallResult(...)`,
  `stack.CreateSession(t, name, cwd)`.
- Manifest: `e2e/suites/manifest/manifest_completeness_test.go` pins suite/path_map/scenario
  consistency; `diff` must be S|M|L; `generated` bumped to 2026-12-29.
- Stub daemon does NOT yet serve `/api/v1/session-collections*` or `/api/v1/config/main` - add the
  scripted routes to `stub_daemon.dart` (test infrastructure; allowed) with a recording list of
  received bodies so tests assert the create/patch payloads.

## Verified Anchors

- ui/flutter_ui/test/e2e/stub_daemon.dart:523-730 - request routing switch; :618 `POST /api/v1/bus/call`; :671 `GET /api/v1/config/client`; :355 `scriptSessions`.
- ui/flutter_ui/test/e2e/pump_app.dart:31-58 - `stubOverrides`.
- ui/flutter_ui/test/e2e/gui_session_column_test.dart:1-60 - session-column widget test shape and keys.
- e2e/suites/tui-flows/driver_test.go:100-128 - `sendKey`/`settle`/`finish`; `tui_flows_test.go:60-84` palette `ctrl+x` then `s`.
- e2e/suites/manifest/manifest_completeness_test.go:97,156,180,210,292,314,420 - manifest pins.
- docs/workflows/e2e-testing.md:19,55,268 - suite conventions, manifest format, no-new-unit-tests.
- master C5 pinned widget keys + TUI keys (`c` lane toggle, `+` new-collection dialog).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `ui/flutter_ui/test/e2e/gui_collections_lane_test.dart`
- `ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart`
- `e2e/suites/tui-flows/collections_lane_test.go`
- Modified test infrastructure: `ui/flutter_ui/test/e2e/stub_daemon.dart` (collections + config/main
  routes + request recording), `e2e/manifest.json` (scenarios `tui-collections-01`,
  `gui-collections-01`, `gui-aging-01` + `generated`).

### What This Leaf Consumes

- C5 UI contract (master) - lanes, derived state text, policy row chips, dialog fields, N-selected
  footer, chips, settings card controls, pinned widget keys.
- C2 Aging config keys (`keep_hot_days`, `never_archive_hot`, `roll_together`, `grace_days`,
  `cold_grace_days`, `interval_hours`, `prune_instead_of_archive`).
- C4 RPC/HTTP shapes (`/api/v1/session-collections*` JSON).
- C6 Tests.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Pin the Flutter collections lane | Create: `ui/flutter_ui/test/e2e/gui_collections_lane_test.dart`; Modify: `ui/flutter_ui/test/e2e/stub_daemon.dart` (collections routes + recording) | `cd ui/flutter_ui && flutter test test/e2e/gui_collections_lane_test.dart` | missing widgets/keys (compile-RED) or absent lane controls | PASS | Given stub sessions + two collections; When tap `session-lane-collections`; Then `collections-lane` lists rows `collection-row-<id>`, derived `hot · never archived` text, `collection-policy-row` carries `keep hot`, `never archive`, `rolls together` + settings link; tapping a collection filters the feed to its members; `+` opens `new-collection-dialog` (name, description, `collection-picker-search`, `collection-picker-session-<id>`, `collection-picker-count` `N selected`) |
| T2 | Pin the Flutter session-aging settings card | Create: `ui/flutter_ui/test/e2e/gui_session_aging_settings_test.dart`; Modify: `ui/flutter_ui/test/e2e/stub_daemon.dart` (GET/POST `/api/v1/config/main` + recording) | `cd ui/flutter_ui && flutter test test/e2e/gui_session_aging_settings_test.dart` | missing settings section/card | PASS | Given `/settings` with config content carrying `session.aging`; When open the `session aging` section; Then the 8 pinned controls render with the C5 labels, keep hot days is disabled while never-archive-hot is on, saving POSTs content whose `session.aging` block carries the edited values and keeps unrelated keys |
| T3 | Pin the TUI collections lane | Create: `e2e/suites/tui-flows/collections_lane_test.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/tui-flows/ -run TestCollectionsLane` | TUI has no collections lane / `c` key / dialog | PASS | Given a harness daemon with two sessions and one collection seeded via RPC `session.collection.create`; When the TUI opens sessions view and presses `c`; Then the view shows `collections`, the collection name, derived `hot · never archived` (never_archive_hot default), a policy line, and picking it filters the feed; `+` opens the new-collection dialog |
| T4 | Register scenarios in the manifest | Modify: `e2e/manifest.json` | `go test -tags e2e -count=1 ./e2e/suites/manifest/` | manifest pins fail (scenario path/key mismatch) | PASS | Given new scenarios `tui-collections-01` (tui-flows, paths incl. `internal/tui/`), `gui-collections-01` and `gui-aging-01` (gui-flows, paths `ui/flutter_ui/lib/`, `ui/flutter_ui/test/`); When manifest suite runs; Then all pins pass |

**T1 test cases (minimum):** lane switch renders both tabs; collections lane empty state is
lowercase; collection row derived state string `hot · never archived` when config
`never_archive_hot` absent/true; policy row shows `keep hot`, `never archive`, `rolls together` and a
settings link; NO per-collection retention chip text (assert absence of a retention control key);
picking a collection filters session rows to member ids; `+` opens dialog with name + description +
searchable picker (type a query -> picker rows narrow) + `collection-picker-count` reads `0 selected`
then `1 selected`; submit POSTs `/api/v1/session-collections` with `{name, description, session_ids}`
and the new row appears in the lane; a member session row carries `session-collection-chip-<id>`;
no `automations` tab is rendered in the dialog.

**T2 test cases (minimum):** settings hub lists a `session aging` section; card key
`session-aging-card`; labels lowercase and match C5 ('keep collection members hot', 'never archive hot
sessions', 'keep hot period', 'roll collection sessions together', 'archived grace', 'cold grace',
'check interval', 'prune instead of archive'); `session-aging-keep-hot-days` disabled while
`session-aging-never-archive-hot` is on; editing + save posts content where
`session.aging.keep_hot_days == 90`, `never_archive_hot`, `roll_together`, `prune_instead_of_archive`,
`grace_days`, `cold_grace_days`, `interval_hours` round-trip and an unrelated top-level key (e.g.
`llm`) is preserved.

**T3 test cases (minimum):** seed via `harness.DialRPC` `session.collection.create` with two session
ids; start TUI (`startTUIAgainst(t, stack)`), open sessions view (palette `ctrl+x` then `s` per
`tui_flows_test.go:66-70`), press `c`; assert `app.View().Content` contains `collections`, the
collection name, `hot · never archived`, and a policy line (`keep hot`); press `enter`/selection key
to pick the collection and assert the feed shows only member ids; assert `+` opens a dialog (rendered
title `new collection`). The gate pins the key `c`; if the impl leaf makes it configurable, the
default must remain `c`.

## Self-Verification Checklist

- [ ] Tests only - zero production files touched
- [ ] Each Dart test fails RED at compile or assertion for missing-lane/settings reasons
- [ ] TUI test compiles (`go vet -tags e2e ./e2e/suites/tui-flows/`) and fails RED at assertion
- [ ] Manifest: `go test -tags e2e -count=1 ./e2e/suites/manifest/` passes after T4
- [ ] Existing Dart e2e tests unaffected (no shared helper signature broken)
- [ ] No new unit test files outside the e2e tiers

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** per-task commands; last 20 lines of RED output
3. **Deviations:** none / list with rationale
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] Master Test Gate rows F9/F10/F11 each map to named tests here
- [ ] Assertions pin exact C5 strings/keys (no weaker substitutes); no automations tab asserted present
- [ ] Stub daemon routes mirror the C4 wire shapes (keys match)
- [ ] TUI test uses the headless driver, no wall-clock assertions beyond `settleAsync`
- [ ] No line-number corruption; no debug artifacts

Output: APPROVED or specific gaps with file + line references.

## Notes

- `useRealHttp()` must be called at the top of each Dart e2e `main()` (stub_daemon.dart:68) so the real
  loopback socket works under the flutter_test binding.
- Keep the stub collections state mutable (create/patch/delete mutate an in-memory list) so the create
  flow test can assert the row appears after submit.
