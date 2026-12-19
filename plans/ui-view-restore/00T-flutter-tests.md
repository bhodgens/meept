# Flutter Route-Restore Tests - Implementation Leaf (TEST GATE)

> **For the implementing agent:** You are the implementer for this leaf.
> Write tests ONLY. No implementation. Tests must fail RED for
> missing-implementation reasons (undefined symbols, missing behavior) -
> never for syntax errors. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT
> read it back - write once and stop. Report what you built, files touched,
> and any deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** Full failing test suite for Flutter route persistence + restore (features F3, F4).
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** none

## Goal

Pin the Flutter half of the view-restore contract (master.md contracts C1,
C3) with Dart tests under ui/flutter_ui/test/. These tests exist BEFORE the
implementation; the 02-flutter-route-restore implementer makes them pass
and must not modify them.

## Context

Flutter app navigates via go_router (`lib/core/router.dart`, top-level
`final GoRouter router` with `initialLocation: '/'`). Config API access
exists via the meept_client SDK (dio-based); GET /api/v1/config/client
returns `{content: "<json5 string>"}`, PATCH /api/v1/config/client takes an
arbitrary JSON object merge-patch. StorageService is NOT used for this
feature (C2 ruling: daemon-side store), but its resilient style is the
pattern to copy: never throw; degrade to default.

New symbols the tests exercise (defined in the implementation leaf,
lib/services/route_restore.dart):
- `Future<String?> loadRestoredRoute()` - fetch config, parse
  `ui.last_view.flutter`; return null when ui.restore.flutter is false,
  key absent, value not a "/"-prefixed path, or any fetch/parse failure
- `void attachRoutePersistence()` - registers a go_router listener that
  PATCHes `{"ui":{"last_view":{"flutter":"<uri>"}}}` (debounced ~500ms)
- helper exposing the PATCH payload builder for tests, e.g.
  `Map<String, dynamic> buildLastViewPatch(String route)` (leaf may name it
  as it likes; tests pin whatever the leaf exposes - write tests against
  loadRestoredRoute and observable router behavior, keep patch-shape
  assertions via a captured dio adapter)

For testability: tests use dio's HttpClientAdapter mock (or the SDK's
existing test doubles - check test/ for a config-API mocking precedent and
reuse it).

## Verified Anchors

- ui/flutter_ui/lib/core/router.dart:51-54 - GoRouter initialLocation '/' - restore point
- ui/flutter_ui/lib/main.dart:61 - StorageService.instance.init() before runApp - sequencing precedent
- ui/flutter_ui/lib/services/window_geometry_service.dart - resilient service pattern to copy
- ui/flutter_ui/pubspec.yaml:29 - go_router ^14.0.0
- ui/flutter_ui/test/core/deep_link_param_test.dart - existing router test harness to reuse

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test functions only (test files, no production code):

```
group('loadRestoredRoute')
  - returns saved route when enabled          // ui.restore.flutter absent = enabled
  - returns null when disabled                // ui.restore.flutter == false
  - returns null when key absent
  - returns null when value not "/"-prefixed
  - returns null on API failure               // resilience, no throw
group('attachRoutePersistence / router')
  - router starts at restored route           // initialLocation honored
  - navigation persists route (tabs)          // e.g. go('/agents') -> PATCH carries "/agents"
  - navigation persists route (tool panels)   // e.g. go('/tools/metrics') -> PATCH carries "/tools/metrics"
  - PATCH payload shape is merge-patch        // {"ui":{"last_view":{"flutter": ...}}}
  - deep link wins over restored route        // existing deep-link behavior still passes
```

### What This Leaf Consumes

- C1 wire schema (master): `ui.restore.flutter`, `ui.last_view.flutter`, absent = enabled
- C3 API (master): `loadRestoredRoute()`, `attachRoutePersistence()`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write loadRestoredRoute unit tests | Create: ui/flutter_ui/test/services/route_restore_test.dart | `cd ui/flutter_ui && flutter test test/services/route_restore_test.dart` | lib/services/route_restore.dart does not exist | pass after impl | Given a mocked config API returning content with `ui.last_view.flutter="/agents"`; When loadRestoredRoute(); Then returns "/agents". Given `ui.restore.flutter=false` (or absent key, or non-path value, or adapter error); Then returns null |
| T2 | Write router integration tests | Modify: ui/flutter_ui/test/services/route_restore_test.dart (append) | `cd ui/flutter_ui && flutter test test/services/route_restore_test.dart` | gRestoredRoute/initRouter seam + attachRoutePersistence undefined; initialLocation still hardcoded '/' | pass after impl | Given gRestoredRoute="/agents" set before router init; Then router initial location is "/agents". Given router running with listener attached; When go("/tools/metrics"); Then a PATCH body `{"ui":{"last_view":{"flutter":"/tools/metrics"}}}` hits the mocked adapter within the debounce window. Deep-link route handling test still passes |

Widget/router test harness: use `go_router`'s testability (router.provider
/ GoRouter in a MaterialApp.router inside tester.pumpWidget) following the
existing patterns in test/core/. If the global-final `router` cannot be
re-constructed in tests, write the tests against a parameterized
constructor seam (`buildRouter({String? initialLocation})`) that the
implementation leaf must expose - document the seam in the report.

## Self-Verification Checklist

- [ ] All tests written; `flutter analyze` passes on test files (compile-clean)
- [ ] Every test fails RED for a missing-symbol reason (run once, capture output)
- [ ] No production code added or modified (git diff shows only test/**)
- [ ] No gate-test weakening (these ARE the gate tests)
- [ ] Contract shapes exact (ui.restore.flutter, ui.last_view.flutter)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [the RED run output, last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Tests-only diff (no production code)
- [ ] Coverage matches master Test Gate rows F3, F4
- [ ] RED failure reasons are missing-implementation, not syntax
- [ ] Contract shapes exact (JSON keys, "/"-prefix rule, deep-link precedence)

Output: APPROVED or specific gaps with file + line references.

## Notes

- flutter test may need the flutter SDK on PATH; the e2e harness and
  existing suites already run in this repo, so reuse whatever runner
  scripts/Makefile target exists (check Makefile for a flutter/test target).
- Debounce timing in tests: use fakeAsync or pump with generous durations;
  do not pin the exact debounce ms, only that the PATCH lands.
