# Sidebar Slide-In Tray, Edge Swipe, Strip - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02)
- **Scope:** Create IosSidebarTray and mount it in IosShell: docked column, strip (26px pushing content), trayClosed with edge handle + cue, trayOpen overlay + scrim; edge-swipe open/close gesture.
- **Dependencies:** 00T gate, 01 (ios_shell_state, ios_shell.dart)
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Deliver C5 behaviour: the session column docks at 280 (landscape), collapses to a 26px strip that PUSHES content right (never overlays), or hides behind a 22x56 edge handle and opens as a 280 overlay tray (capped 80% width) with scrim. Open via tap or swipe right from a 28px left edge zone (>=34px drag); close via swipe left (>=40px), scrim tap, session pick, or <<.

## Context

Mockup behaviour reference: sketches/ios-app/shared/core.js (pointer drag thresholds) and ios.css (`#sidebar-tray-handle`, `.panes` translateX, strip static). In Flutter, use `GestureDetector(onHorizontalDragStart/Update/End)` on the shell body and `AnimatedPositioned`/`SlideTransition` for the tray. Session pick closes the tray: listen to activeSessionProvider changes or wrap SessionColumn onTap. `<<` is in the SessionColumn header (`session_column.dart` collapse control, `guiColumnOpenProvider` today). Keep the desktop provider untouched; iOS owns `iosSidebarProvider`.

## Verified Anchors

- `sketches/ios-app/shared/core.js` pointer gesture block; `sketches/ios-app/shared/ios.css` strip/tray rules - `ui/flutter_ui/lib/features/home/widgets/session_column.dart:817` SessionColumn - `ui/flutter_ui/lib/features/home/gui_shell.dart` guiColumnOpenProvider usage - `ui/flutter_ui/lib/features/ios/ios_shell.dart` (01) - `ui/flutter_ui/lib/features/ios/ios_shell_state.dart` (01)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/ios/ios_sidebar_tray.dart
class IosSidebarTray extends ConsumerWidget { const IosSidebarTray({super.key}); }
// modifies IosShell (sole owner in wave B) to mount the tray, strip, handle, scrim, gesture
```

### What This Leaf Consumes

- C5 sidebar state incl. strip (see `../../master.md`)
- C7 constants (kIosSessionColumnWidth, kIosTrayWidth, kIosTouchTarget)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Tray overlay + scrim + handle | Create: `lib/features/ios/ios_sidebar_tray.dart`; Modify: `lib/features/ios/ios_shell.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_sidebar_tray_test.dart` | file absent | trayClosed shows handle; tap opens trayOpen overlay 280 wide (<=80%) with scrim; scrim tap closes | Given trayClosed; When handle tapped; Then trayOpen |
| T2 | Edge-swipe gesture | Modify: ios_shell.dart / ios_sidebar_tray.dart | same test | no gesture | drag start within 28px of left edge + dx>=34 opens; drag left >=40 on open tray closes | Given trayClosed; When drag start x=10 by +40; Then trayOpen |
| T3 | Strip pushes content | Modify: same | same test | strip overlays or missing | strip 26 wide as a Row child before chat (chat x == strip right); no text label in landscape; tap returns docked | Given landscape strip; When built; Then chat left == strip right and label hidden |
| T4 | << integration + session pick closes tray | Modify: same | same test | << does nothing or acts on desktop provider | <<: trayOpen -> trayClosed; docked <-> strip; picking a session closes trayOpen | Given trayOpen; When session row tapped; Then trayClosed |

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

Gesture must not fight the session list vertical scroll: use horizontal drag recognizer only starting in the 28px zone, and let vertical drags pass through. Animated transitions are fine; tests assert end state.
