# Flutter GUI Setup Screens (macOS) - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch implementation agents, review in-session (main model), re-dispatch
> if incomplete, track completion. Full detail: skill
> `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 1 test-gate leaf + 2 implementation leaves
- **Scope:** Flutter setup client methods and the setup screen plus
  first-run gate for the macOS desktop build.
- **Dependencies:** 02-api COMPLETE (C4, C5 endpoints live).

## Goal

Give the Flutter GUI a structured setup surface driven by the setup API,
replacing raw `models.json5` editing for the common flows, with a first-run
gate that routes an unconfigured instance into setup.

## Architecture

`sdk_client.dart` gains typed methods for `/api/v1/setup/*`. A new settings
section `setup` renders status, catalog choices, plan preview, credential
entry (write-only), verify, and device pairing. The existing pairing gate
stays; after pairing, `main` checks `setup/status` and shows the setup
screen when `complete` is false.

## Interface Contracts

Consumes C4 and C5. Flutter calls only `/api/v1/setup/*`; no raw config
endpoints. Field names come from `internal/setup/response.go` (branch 02) in
snake_case JSON.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gui-tests.md | test leaf | 02-api COMPLETE | 40K | A |
| 01 | 01-sdk-setup-client.md | leaf | 00T validated | 70K | B |
| 02 | 02-setup-screen-first-run.md | leaf | 01 | 90K | C |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-gui-tests.md: Dart tests only, fail RED. Validate; commit.

### Phase 1-2: Dispatch leaves 01, 02 in order

Review in-session; run `make e2e-affected-area AREA=gui-flows` and
`flutter analyze` on touched files; commit.

### Phase 3: Integration Review

`flutter analyze`, `make e2e-affected-area AREA=gui-flows`, macOS build
check via the existing `make build-gui` (or report why not run). Set
children COMPLETE and report.

## Review Checklist

- [ ] All tasks from the leaf document are implemented
- [ ] Gate tests GREEN; no gate-test modification
- [ ] No credential value stored in Flutter state after submit
- [ ] No top-level `dart:io` without `kIsWeb`
- [ ] UI text lowercase

Output: APPROVED or specific gaps.

## Coding Conventions

- Dart/Flutter; `@freezed` models with `dart run build_runner build
  --delete-conflicting-outputs` after model changes.
- SDK calls in `ui/flutter_ui/lib/services/sdk_client.dart`; no HTTP in
  widgets.
- Tests under `ui/flutter_ui/test/e2e/`.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gui-tests | TESTS_VALIDATED | 0 | ui/flutter_ui/test/e2e/setup_screen_test.dart (647 lines, 6 widget tests); RED on missing setup_section.dart; pins sdkClientProvider fake + section id `setup` key `settings-section-setup` |
| 01-sdk-setup-client | REVIEWED | 0 | 12 setup* methods on SdkApiClient; orchestrator added HermeticSdkClient overrides so test/services/sdk_fake_surface_test.dart stays green |
| 02-setup-screen-first-run | REVIEWED | 0 | SetupSection (1079 lines) + settings section + first-run routing; setup_screen_test 6/6, analyze clean |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 15m | 60 | full | none |
| 01-sdk-setup-client | 20m | 80 | low - mechanical SDK wiring | none |
| 02-setup-screen-first-run | 25m | 120 | full | none |

Dispatch policy: sequential; leaf 01 low thinking (pinned JSON shapes).

## Integration Test Plan

```
flutter analyze ui/flutter_ui/lib/features/settings
flutter test test/e2e
```

Expected: pass. Cross-check: widget test drives a fake setup server or
injected SDK returning status incomplete -> screen renders -> select model ->
plan preview shows one change -> apply -> verify shows ok.

## Test Gate

Test leaves: 00T-gui-tests.md.

| # | Feature | Source | Tests | Status |
|---|---------|--------|-------|--------|
| F7 | setup screen renders status and plan; credential never read back | C4 | setup_screen_test.dart | PENDING |

Statuses: PENDING | DELTA | VALIDATED

## Notes

- Decision 4: the setup screen exposes the hosted.meept.dev cloud connect
  option in the role/exposure step.
- Windows and mobile clients are out of scope; keep the SDK methods
  platform-neutral.
