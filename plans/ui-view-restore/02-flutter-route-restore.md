# Flutter Route Restore - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests from 00T-flutter-tests ALREADY EXIST and are committed -
> your job is to make them pass. Do NOT delete, skip, weaken, or rewrite
> any gate test (report suspected-wrong gate tests to the orchestrator
> instead). Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat. After writing a file, do NOT read it
> back - write once and stop. Report what you built, files touched, and any
> deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** Flutter GUI restores its last route at startup and persists every navigation to the daemon config API, gated by ui.restore.flutter.
- **Dependencies:** 00T-flutter-tests (gate tests committed)
- **Estimated Context:** 65K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** none

## Goal

On launch the app opens on the saved route (e.g. /agents) instead of
always "/". Every navigation (home tabs AND /tools/* panels) PATCHes
`ui.last_view.flutter` to the daemon config API. Disabled via
`ui.restore.flutter=false`. Deep links (`meept://session/<id>`) keep
priority over the restored route. Storage failures and API failures never
crash or block - degrade to "/" and skip the persist.

## Context

Routing is go_router with a top-level `final GoRouter router` in
lib/core/router.dart (initialLocation: '/'). The route is picked by
HomeScreen from the current route; tool panels are full routes like
/tools/metrics. main() awaits StorageService.init() before runApp, so a
restore fetch (or a module-level var set in main) can precede router
first-touch because Dart lazily initializes top-level finals on first use.

Config API: GET /api/v1/config/client returns `{content: "<json5 text>"}`;
PATCH /api/v1/config/client accepts a merge-patch object and returns the
merged config. Find how the app already talks to the API (SdkApiClient /
dio instance in lib/services or lib/core) and reuse that client - do not
build a second HTTP stack. JSON5 parsing: if a dart JSON5 parser is not
already a dependency, parse defensively (try jsonDecode after stripping,
or fall back to null on any parse error - resilience rule; do NOT add a
new dependency without orchestrator approval).

Implementation shape (master.md Notes pins the two allowed mechanisms):
(a) module-level `String? gRestoredRoute` set in main() before runApp, or
(b) convert `router` to `late final` initialized by `initRouter(String?
restored)` called from main(). Pick one; expose whatever the gate tests
use (they document the seam).

## Verified Anchors

- ui/flutter_ui/lib/core/router.dart:51-54 - `final GoRouter router = GoRouter(navigatorKey..., initialLocation: '/', ...)` - the restore point
- ui/flutter_ui/lib/core/router.dart:29-42 - route map (/, /sessions, /tasks, /plans, /agents, /activity, /intake, /kanban, /queue, /tools/*, /settings)
- ui/flutter_ui/lib/main.dart:36-61 - main() sequencing (StorageService.init before runApp)
- ui/flutter_ui/lib/main.dart:334-339 - DeepLinkListenerHost above the Navigator - deep links keep priority; restored route is only the initialLocation, deep links navigate after
- ui/flutter_ui/lib/services/window_geometry_service.dart - resilient service pattern (try/catch, debugPrint, degrade)
- ui/flutter_ui/lib/services/storage_service.dart:14-45 - StorageService resilient init pattern
- ui/flutter_ui/lib/features/home/home_screen.dart:370 - _syncTabRoute -> context.go - all tab switches flow through the router, so a single router listener covers them
- ui/flutter_ui/pubspec.yaml:29 - go_router ^14.0.0 (router.routerDelegate.currentConfiguration / listener APIs)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// New file: ui/flutter_ui/lib/services/route_restore.dart
Future<String?> loadRestoredRoute()   // GET config API; parse ui; null when ui.restore.flutter==false, key absent, value not "/"-prefixed, or ANY failure
void attachRoutePersistence()         // router.listener: on route change, debounced (~500ms) PATCH {"ui":{"last_view":{"flutter": <uri>}}}
// Router seam (one of, per master Notes):
String? gRestoredRoute                // module-level, read by router's initialLocation
// OR
late final GoRouter router; + void initRouter(String? restored)  // set before first use in main()
// Whatever the committed gate tests reference is binding.
```

### What This Leaf Consumes

- C1 wire schema (master): exact JSON keys ui.restore / ui.last_view / flutter
- C3 (master): this leaf IS the owner of C3
- Gate tests (00T-flutter-tests, committed): make them pass without modification

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | RouteRestoreService.loadRestoredRoute | Create: ui/flutter_ui/lib/services/route_restore.dart | `cd ui/flutter_ui && flutter test test/services/route_restore_test.dart` | gate tests red (file missing) | loadRestoredRoute group green | Given config API content containing ui.last_view.flutter="/agents" and restore not false; When loadRestoredRoute(); Then returns "/agents". Given restore.flutter==false / key absent / non-"/" value / adapter exception; Then returns null (no throw) |
| T2 | Restore into router initialLocation | Modify: ui/flutter_ui/lib/core/router.dart (initialLocation seam); Modify: ui/flutter_ui/lib/main.dart (fetch before runApp, set seam, attach listener) | `cd ui/flutter_ui && flutter test test/services/route_restore_test.dart` | router tests red (initialLocation hardcoded) | router-starts-at-restored-route test green; deep-link tests still green | Given gRestoredRoute="/agents" (or initRouter("/agents")); When the router is first built; Then initial location is "/agents". Given a deep link arrives post-launch; Then it still navigates (priority preserved) |
| T3 | attachRoutePersistence (listener + debounced PATCH) | Modify: ui/flutter_ui/lib/services/route_restore.dart; wire in main.dart | `cd ui/flutter_ui && flutter test test/services/route_restore_test.dart` | navigation-persist tests red | navigation group green incl. /tools/metrics case and PATCH shape | Given router navigating to any route; Then within debounce a PATCH {"ui":{"last_view":{"flutter":<uri>}}} is sent via the existing API client. Failures logged + swallowed |
| T4 | Analyze + full new-test suite + no regressions in touched-area tests | none (verification) | `cd ui/flutter_ui && flutter analyze && flutter test test/services/route_restore_test.dart test/core/` | - | zero analyzer issues in changed files; all listed suites green | Given all prior tasks; When verification runs; Then green |

## Self-Verification Checklist

- [ ] All gate tests pass; no gate test modified (git diff on the gate test file is empty)
- [ ] Interface contracts satisfied (C3 shapes; exact JSON keys)
- [ ] All files at exact specified paths
- [ ] No new pubspec dependency added (unless orchestrator pre-approved)
- [ ] flutter analyze clean on changed files; dart format applied
- [ ] No scope creep - no daemon files, no Go files touched

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines of T4 verification]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched and passing
- [ ] Persist goes through the EXISTING API client (no second HTTP stack)
- [ ] Restore fetch happens before router first-touch and never blocks startup on failure
- [ ] Deep-link priority preserved (existing tests green)
- [ ] All failures degrade silently (debugPrint-level), never crash
- [ ] No debug artifacts, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- The PATCH merge-patch semantics mean partial payloads
  {"ui":{"last_view":{"flutter":...}}} merge without touching tui keys -
  verified daemon-side by handleClientConfigPatch (RFC 7396 recursion).
- Do not persist transient query-param churn (e.g. session deep links that
  land on "/" with params) - persist the route path; if query params are
  part of meaningful state for a panel, keep it to the path only for this
  feature (scope control).
- kIsWeb: SharedPreferences-based services no-op on web; here the config
  API works on web too - no special case needed, but wrap the restore
  fetch in the same resilient try/catch style.
