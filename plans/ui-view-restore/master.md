# UI View Restore - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 4 leaf documents under this node
- **Scope:** Both clients (TUI, Flutter GUI) re-open on the view they closed on, stored daemon-side in client.json5, configurable per client type.

## Goal

When a meept client closes, its top-level view (e.g. "Agents") must survive.
The next launch of that client type opens on the same view. The TUI and the
Flutter GUI each keep an independent saved view (per-client-type keys). The
feature is togglable per client type via `ui.restore`.

Owner rulings locked at design time:
- A1: persist on every view switch (crash-safe), not on quit.
- B1: restore scope covers home tabs AND full-screen tool panels.
- C2: daemon-side store - client.json5 via the existing config API. No daemon code changes.
- D1: modals and focus state do NOT persist. Only the top-level view/route.
- Per-client-type configurability: `ui.restore.<client>` enables/disables;
  `ui.last_view.<client>` holds the saved view.

## Architecture

The store is `~/.meept/client.json5` (or project-local `.meept/client.json5`
for the TUI), section:

```json5
"ui": {
  "restore":   { "tui": true, "flutter": true },   // default: true when absent
  "last_view": { "tui": "agents", "flutter": "/agents" }
}
```

The daemon needs ZERO code changes: `PATCH /api/v1/config/client`
(`internal/comm/http/server.go:2401`) is a forward-compatible RFC-7396
merge-patch that accepts arbitrary keys, and `GET /api/v1/config/client`
returns the raw content.

- TUI (Go): reads/writes client.json5 directly on disk using the existing
  `persistVerbosity` pattern (read, hujson-standardize, unmarshal to map,
  mutate, atomic write). On startup `NewApp` reads `ui.last_view.tui`,
  validates it against `ViewType`, applies it when `ui.restore.tui != false`.
  A new `setView` helper replaces every raw `a.currentView = X` assignment
  and persists async on each switch.
- Flutter (Dart): a `RouteRestoreService` loads the saved route from the
  config API before the router is constructed (used as `initialLocation`),
  and attaches a debounced router listener that PATCHes
  `ui.last_view.flutter` on every navigation. Deep links
  (`meept://session/<id>`) override the restored route.

## Interface Contracts

### C1: client.json5 `ui` section (wire schema)

```
{
  "ui": {
    "restore":   { "tui": bool, "flutter": bool },        // absent = true
    "last_view": { "tui": string, "flutter": string }      // absent = default view
  }
}
// Owner: daemon config (no code change; documented here)
// Consumers: 01-tui-view-restore.md, 02-flutter-route-restore.md
// Client-type keys are EXACTLY "tui" and "flutter".
// TUI view names (C2 vocabulary): chat|sessions|tasks|queue|memory|plans|search|agents|activity|kanban
// Flutter values are router paths starting with "/" (e.g. "/agents").
// Unknown names/paths: fall back to default (ViewChat / "/"). Never error.
```

### C2: TUI view-name mapping + persistence API

```
// New file: internal/tui/view_restore.go
func ViewName(v ViewType) string                    // enum -> wire name
func ViewFromName(name string) (ViewType, bool)     // wire name -> enum, ok=false if unknown
func persistUILastView(path, viewName string) error // read-mutate-atomic-write of ui.last_view.tui
func (a *App) setView(v ViewType) tea.Cmd           // sets currentView, kicks async persist, returns initCurrentView()
// Owner: 01-tui-view-restore.md
// Consumers: master integration review (all a.currentView = X sites must route through setView)
```

### C3: Flutter route restore service

```
// New file: ui/flutter_ui/lib/services/route_restore.dart
Future<String?> loadRestoredRoute()   // GET config API; parse ui.last_view.flutter; null when disabled/unknown
void attachRoutePersistence()         // router listener + debounced PATCH of ui.last_view.flutter
// Owner: 02-flutter-route-restore.md
// Consumers: main.dart (call both), core/router.dart (initialLocation)
// Persistence key must go through the daemon config API (GET/PATCH /api/v1/config/client),
// NOT SharedPreferences - C2 ruling.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | [00T-tui-tests.md](00T-tui-tests.md) | leaf (test gate) | none | 45K | A |
| 02 | [00T-flutter-tests.md](00T-flutter-tests.md) | leaf (test gate) | none | 45K | A |
| 03 | [01-tui-view-restore.md](01-tui-view-restore.md) | leaf | 00T-tui-tests | 65K | B |
| 04 | [02-flutter-route-restore.md](02-flutter-route-restore.md) | leaf | 00T-flutter-tests | 65K | B |

Concurrency A: both test-gate leaves are file-disjoint (Go tests vs Dart
tests) - dispatch together. Concurrency B: both implementation leaves are
file-disjoint (Go: internal/tui; Dart: ui/flutter_ui) - dispatch together
after both gates are TESTS_VALIDATED.

## Dispatch Protocol

For each concurrency group, in dependency order. Full recipe: skill
`hierarchical-plan-execution`.

### Phase 0: Test Gate (before ANY implementation dispatch)

Dispatch 00T-tui-tests and 00T-flutter-tests together via one
`delegate_task` call with two tasks. Brief: "Write tests ONLY, no
implementation. Tests must fail RED for missing-implementation reasons. Do
NOT commit." Validate returned tests in-session (never delegate review)
against the Test Gate matrix below; apply the delta protocol (update the
LESSER artifact); commit gate tests; mark both children TESTS_VALIDATED.
Recipe: references/tests-first-gate.md.

### Phase 1: Dispatch Concurrency Group B

Dispatch 01-tui-view-restore and 02-flutter-route-restore together via one
`delegate_task` call with two tasks; context = full leaf text + contracts
C1-C3 + conventions + no-commit/no-git-add/no-read_file/write-once rules +
worktree path. Gate tests are already committed - implementers make them
pass and must not weaken them.

### Phase 2: Review and Commit Each Child

Review in-session (main model, never a delegated reviewer). Check leaf
spec, contracts, Review Checklist; run the leaf's verify commands; gate-test
diff must be empty. Pass: commit that leaf's exact files + status REVIEWED.
Gaps: re-dispatch with findings, max 3 cycles, then escalate to owner.

### Phase 3: Integration Review

After BOTH leaves REVIEWED: run the integration gate set below; confirm no
`a.currentView = X` assignment outside setView (`grep -n 'currentView =' internal/tui/*.go | grep -v _test | grep -v view_restore` returns only the setView body and NewApp init); confirm the Flutter router still builds
and deep-link tests pass. Pass: normalize formatting (gofmt / dart format),
run the line-number corruption check (`grep -rn '^\s*[0-9]\+|' internal/tui ui/flutter_ui/lib` = zero), commit integration fixes, set children
COMPLETE.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (signatures, types, paths, exact JSON keys)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows project conventions
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print debugging, TODOs, placeholders, commented-out code)
- [ ] No line-number corruption (`N|` prefixes) in source files

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Go:** gofmt-clean; wrap errors with `%w`; slog.Warn for non-fatal persist failures (follow the verbosity pattern, app.go:1141-1152); unexported helpers except contract-C2 functions; table-driven tests in the same package.
- **Dart/Flutter:** `dart format` clean; follow flutter_lints; riverpod not required for this feature - plain services like `window_geometry_service.dart`; tests under `ui/flutter_ui/test/` mirroring the lib path; use `StorageService`-style resilient init (never throw on storage/API failure - degrade to default view).
- **JSON keys are exact:** `ui.restore`, `ui.last_view`, `tui`, `flutter`. No camelCase, no synonyms.
- **Non-fatal everywhere:** a failed persist or load must never block, crash, or revert UI state. Log and continue.
- **No daemon changes:** internal/comm, internal/agent, meept-daemon untouched.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "UI re-open to the same view they closed on, for that client" | C1; 01 T2 (startup restore); 02 T2 (initialLocation) | TestTUI-RestoreAgentsView / route_restore_test |
| R2 | A1: persist on switch | C2 setView persists; 01 T1; 02 T3 (listener) | TestTUI-PersistOnSwitch / route_restore_test |
| R3 | B1: tabs AND tool panels | 01 T1 (all ViewType sites); 02 T3 (all route changes via router listener, incl. /tools/*) | TestTUI-AllViewsPersist / route_restore_test tool-panel case |
| R4 | C2: daemon-side store (client.json5) | C1; 01 T1 (persistUILastView); 02 T1/T3 (config API) | TestTUI-PersistFileShape / config API test |
| R5 | D1: modals not persisted | master Architecture; review checklist rejects any modal persistence | review grep (no activeModal in persist path) |
| R6 | "configurable per-client type" | C1 `ui.restore` map; 01 T2 (restore.tui gate); 02 T1 (restore.flutter gate) | TestTUI-RestoreDisabled / route_restore_test disabled case |
| R7 | Precedence: explicit targets override restored view | 01 T2 note (target session); 02 T2 (deep link wins) | existing deep_link tests stay green |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-tui-tests | COMPLETE | 1 | naming deviation (hyphens->camelCase) logged in delta |
| 00T-flutter-tests | COMPLETE | 1 | seam injection logged in delta |
| 01-tui-view-restore | COMPLETE | 1 | REVIEWED in-session: gate diff empty, full suite green, grep proof verified; commit after review |
| 02-flutter-route-restore | COMPLETE | 1 | REVIEWED in-session: 16/16 gate + 60/60 core green, analyzer clean; commit after review |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their test-gate leaf
reaches TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-tui-tests | 20m | 60 | full | none |
| 00T-flutter-tests | 20m | 60 | full | none |
| 01-tui-view-restore | 30m | 120 | full | none |
| 02-flutter-route-restore | 30m | 120 | full | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves.

## Integration Test Plan

```
# Go: full TUI package tests (includes gate tests + leaf tests)
cd /Users/caimlas/git/meept && go test ./internal/tui/... -count=1
# Expected: PASS, includes TestTUI-* gate tests and leaf tests

# Go: config package (client.json5 schema)
go test ./internal/config/... -count=1   # if schema touched

# Dart: route restore + router + deep link suites
cd /Users/caimlas/git/meept/ui/flutter_ui && flutter test test/services/route_restore_test.dart test/core/
# Expected: PASS

# Manual smoke (orchestrator, optional): run `go run ./cmd/meept chat`, press
# the agents-tab key, quit, relaunch; TUI opens on Agents. Repeat for Flutter.
```

Cross-boundary: the file the Go leaf writes (`ui.last_view.tui`) and the
JSON the Dart leaf PATCHes (`ui.last_view.flutter`) coexist in one
client.json5 without clobbering - covered by TestTUI-PersistFileShape
(writes tui key, asserts flutter key survives) and route_restore_test
(PATCH shape asserts merge semantics).

## Test Gate

Test leaves: 00T-tui-tests.md, 00T-flutter-tests.md - dispatched in
Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | TUI persists view on every switch | 01 T1 | TestTUIPersistOnSwitch, TestViewNameRoundTrip, TestPersistUILastView(+NewFile) | n/a (headless unit covers) | VALIDATED |
| F2 | TUI restores saved view at startup, gated by ui.restore.tui | 01 T2 | TestTUIRestoreAgentsView, TestTUIRestoreDisabled, TestTUIRestoreUnknownFallsBack | n/a | VALIDATED |
| F3 | Flutter restores saved route at startup, gated by ui.restore.flutter | 02 T1, T2 | route_restore_test: loadRestoredRoute group, buildRouter/gRestoredRoute group | n/a | VALIDATED |
| F4 | Flutter persists route on navigation (tabs + tool panels) | 02 T3 | route_restore_test: attachRoutePersistence group, PATCH shape, deep-link precedence | n/a | VALIDATED |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log:
- 2026-12-19, F1/F2, direction: plan->tests, Go identifiers cannot carry
  hyphens: matrix names are TestTUIPersistOnSwitch, TestTUIRestoreAgentsView,
  TestTUIRestoreDisabled, TestTUIRestoreUnknownFallsBack; `-run 'TestTUI'`.
- 2026-12-19, F3/F4, direction: plan->tests, C3 grew sanctioned optional
  injection (loadRestoredRoute({SdkApiClient?}), attachRoutePersistence({GoRouter?, SdkApiClient?}))
  and router seam buildRouter({String? initialLocation}) + module-level
  gRestoredRoute (call-compatible with pinned no-arg forms).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- No sibling session holds the repo; per the single-campaign exemption this
  tree executes on a feature branch in the primary checkout
  (`plan/ui-view-restore`), not a worktree. Re-check `git worktree list`
  before wave 1; if a sibling appears, create `.hermes/worktrees/ui-view-restore` and re-anchor dispatch paths.
- `clientConfigPath` (app.go:145, resolved at app.go:311) is the TUI's
  write target - project-local `.meept/client.json5` when present, else
  `~/.meept/client.json5`. Both are valid stores; keep using the resolved
  path, do not hardcode home.
- The Flutter `router` is a top-level `final` in core/router.dart (lazy
  init). Restoring `initialLocation` requires the route be known before the
  router is FIRST TOUCHED. Allowed mechanisms: (a) module-level
  `String? gRestoredRoute` set in main() before runApp (Dart lazily
  initializes top-level finals on first use, which happens after main body
  runs), or (b) convert to `late final` initialized by an explicit
  `initRouter(route)` call in main. The leaf picks one and tests it; both
  satisfy C3.
- Pitfall 49 (unwired = not COMPLETE): the TUI work is DONE only when EVERY
  view-switch site routes through setView - the integration grep in Phase 3
  is the proof.
