# iOS Shell Widget Gate Tests - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02, gate)
- **Scope:** Write failing Dart widget tests for contracts C4-C7: responsive shell, composer fill and modes, sidebar tray gesture, context sheet, session column touch.
- **Dependencies:** none (imports lib/features/ios/* which do not exist yet)
- **Estimated Context:** 25K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** GATE

## Goal

Freeze the wave 2 UI contract in tests so every implementation leaf makes committed failing tests pass: portrait push vs landscape split, composer geometry and modes, tray edge-swipe and strip, context sheet tabs.

## Context

Tests live under `ui/flutter_ui/test/features/ios/`. Use `testWidgets` with `ProviderScope` and `MaterialApp(home: ...)`. Drive orientation with `tester.view.physicalSize` and `tester.view.devicePixelRatio` (390x844 portrait, 844x390 landscape), and reset with `addTearDown(tester.view.resetPhysicalSize)`. For providers that need a session, use the existing fake/mock providers under `test/mocks/` (for example mock_websocket_service.dart) or override the active session provider with a test value. Gate tests assert contract names from master C4-C7: `IosShell(section:)`, `iosSidebarProvider`, `IosSidebarMode`, `IosComposer`, `iosComposerProvider`, `IosComposerMode`, `showIosContextSheet`, `kIosRailWidth` (50), `kIosSessionColumnWidth` (280), `kIosTrayWidth` (280), `kIosTouchTarget` (44).

## Verified Anchors

- `ui/flutter_ui/lib/core/gui_section.dart:24` GuiSection enum - `ui/flutter_ui/lib/features/home/widgets/session_column.dart:817` SessionColumn - `ui/flutter_ui/lib/features/chat/chat_view.dart:12` ChatView - `ui/flutter_ui/lib/features/home/widgets/context_drawer.dart:42` ContextTab, :57 ContextDrawer - `ui/flutter_ui/test/mocks/` existing fakes

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// test/features/ios/ios_shell_test.dart      -> C4/C7 responsive contract
// test/features/ios/ios_composer_test.dart   -> C6 fill and modes
// test/features/ios/ios_sidebar_tray_test.dart -> C5 swipe + strip
// test/features/ios/ios_context_sheet_test.dart -> 5 tabs
```

### What This Leaf Consumes

- C4 iOS shell entry, C5 sidebar state, C6 composer state/geometry, C7 constants (see `../../master.md`)
- C1 isIosPlatform (landed in wave 1)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Shell responsive tests | Create: `test/features/ios/ios_shell_test.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_shell_test.dart` | lib/features/ios/ios_shell.dart does not exist | portrait: chat pushed, session column full width; landscape: session column 280 wide beside chat; IosShell renders | Given 844x390; When IosShell(section: chat) builds; Then column width is 280 and chat is visible beside it |
| T2 | Composer geometry + mode tests | Create: `test/features/ios/ios_composer_test.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_composer_test.dart` | ios_composer.dart absent | entry height equals rail height in both orientations; tray mode collapses; peek mode hides composer and shows pill | Given portrait; When IosComposer(sessionId) builds; Then entry height equals rail height (+/- 2) |
| T3 | Sidebar tray + gesture + strip tests | Create: `test/features/ios/ios_sidebar_tray_test.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_sidebar_tray_test.dart` | ios_sidebar_tray.dart absent | edge drag right >=34 opens tray; drag left >=40 closes; strip 26 wide pushes content; strip has no text label in landscape | Given trayClosed; When drag from x<=28 by +40; Then mode trayOpen |
| T4 | Context sheet tab tests | Create: `test/features/ios/ios_context_sheet_test.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_context_sheet_test.dart` | showIosContextSheet stub no-op | sheet opens; 5 tabs render; tapping changes body | Given chat screen; When showIosContextSheet(context); Then tabs session/plans/branches/trace/changes visible |

## Self-Verification Checklist

- [ ] All tasks implemented and the verify commands pass
- [ ] Interface contracts satisfied exactly
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - only what the tasks specify
- [ ] Existing desktop tests still pass

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines of each verify command
3. **Deviations:** none or list with rationale
4. **Discovered issues:** any new problem found, with evidence

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; tests passing; gate tests untouched
- [ ] Interface contracts match exactly (signatures, types, paths)
- [ ] Conventions followed; no bugs, no security issues, no secret logging
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

Gate tests freeze at commit; implementation leaves must not edit them. If a contract name is impossible, report it to the orchestrator for the delta rule (contract wins over convenience).
