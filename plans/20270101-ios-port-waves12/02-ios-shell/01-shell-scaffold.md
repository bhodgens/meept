# iOS Shell Scaffold - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02)
- **Scope:** Create IosShell, ios_shell_state.dart (C5/C7), a stub ios_context_sheet.dart, and route iOS builds to IosShell in router.dart.
- **Dependencies:** 00T gate; wave 1 C1
- **Estimated Context:** 45K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Deliver C4: on iOS the app shows the compact-rail shell instead of GuiShell, in portrait (sessions list -> chat push) and landscape (280pt session column beside chat). Provide C5 sidebar state and C7 geometry constants. Create a no-op showIosContextSheet stub that leaf 04 replaces.

## Context

Existing desktop shell: `lib/features/home/gui_shell.dart:108` GuiShell; router entry `lib/core/router.dart:558 _LayoutShell`; `gui_section.dart:24` GuiSection; `session_column.dart:817` SessionColumn; `chat_view.dart:12` ChatView. `isIosPlatform` from C1 (`lib/core/platform/platform_target.dart`). The mockup reference: sketches/ios-app/variant-b-rail and variant-b-panels (landscape has rail 50 + column 280 + chat; portrait has rail + column, chat as a pushed page). Use `LayoutBuilder` or `MediaQuery.of(context).orientation`. Keep the desktop path byte-identical: only swap the widget chosen inside `_LayoutShell` when `isIosPlatform`.

## Verified Anchors

- `ui/flutter_ui/lib/core/router.dart:558-620` _LayoutShell state and build - `ui/flutter_ui/lib/features/home/gui_shell.dart:108,55` GuiShell, kContextColumnWidth - `ui/flutter_ui/lib/features/home/widgets/session_column.dart:817` SessionColumn - `ui/flutter_ui/lib/features/chat/chat_view.dart:12` ChatView - `ui/flutter_ui/lib/core/platform/platform_target.dart` (wave 1) - `ui/flutter_ui/lib/core/gui_section.dart:24`

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/ios/ios_shell.dart
class IosShell extends ConsumerStatefulWidget { const IosShell({super.key, required this.section}); final GuiSection section; }
// lib/features/ios/ios_shell_state.dart
enum IosSidebarMode { docked, strip, trayClosed, trayOpen }
final iosSidebarProvider = StateProvider<IosSidebarMode>((ref) => IosSidebarMode.docked);
const double kIosRailWidth = 50, kIosSessionColumnWidth = 280, kIosTrayWidth = 280, kIosTouchTarget = 44;
// lib/features/ios/ios_context_sheet.dart (stub)
Future<void> showIosContextSheet(BuildContext context) async {}
```

### What This Leaf Consumes

- C1 isIosPlatform
- C4, C5, C7 contracts (see `../../master.md`)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Geometry constants + sidebar provider | Create: `lib/features/ios/ios_shell_state.dart` | `cd ui/flutter_ui && flutter analyze` | file missing | file compiles; constants equal C7 | Given import; When kIosRailWidth read; Then 50 |
| T2 | IosShell scaffold with portrait push and landscape split | Create: `lib/features/ios/ios_shell.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_shell_test.dart` | shell missing | portrait: session column plus pushed ChatView; landscape: Row[SizedBox(280) SessionColumn, Expanded ChatView]; context button calls showIosContextSheet | Given landscape 844x390; When builds; Then column width 280 and chat visible |
| T3 | Context sheet stub | Create: `lib/features/ios/ios_context_sheet.dart` | `cd ui/flutter_ui && flutter analyze` | missing import | function exists as no-op with doc comment "real implementation: 04-context-sheet.md" | Given tap context button; When stub runs; Then no crash |
| T4 | Route iOS to IosShell | Modify: `lib/core/router.dart` | `cd ui/flutter_ui && flutter analyze && flutter test test/core/` | router still builds GuiShell on iOS | when isIosPlatform, _LayoutShell returns IosShell(section: ...) | Given override iOS; When route builds; Then IosShell present |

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

Do not restyle GuiShell, GuiRail, or GuiTopBar. The iOS shell renders its own rail (compact 50) and top bar; reuse providers and widgets. Session column must not be duplicated logic: instantiate SessionColumn.
