# iOS Composer (Fill, Compact, Tray, Peek) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02)
- **Scope:** Create IosComposer with C6 modes and geometry; adjust chat_input.dart (shared) so the entry fills the rail height in both orientations.
- **Dependencies:** 00T gate, C6
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Deliver the picked composer: portrait icon rail 44 wide with 44x44 buttons (visual 30, gap 4), landscape buttons 34 high (visual 26, gap 0); entry box height equals rail height (fills the row, no dead whitespace); send/mic 44 portrait, 38 landscape, bottom aligned; modes docked / tray (32 high bar, 28 landscape) / peek (floating 38 high pill); collapse chevron hides to tray or peek.

## Context

Current composer: `lib/features/chat/chat_input.dart:111` ChatInput; icon rail block around lines 2569-2740; constants `_kSendSize 44` (:87), `_kRailGap 4` (:81), `_kRailIconSize 15` (:84). Existing widget must keep desktop geometry; change only under `isIosPlatform` or via new IosComposer widget. Mockup reference CSS: `sketches/ios-app/shared/ios.css` (`.c-row`, `.c-entrywrap`, `.traybar`, `.peekpill`, landscape overrides).

## Verified Anchors

- `ui/flutter_ui/lib/features/chat/chat_input.dart:81-87,111,2569-2740` - `ui/flutter_ui/lib/features/ios/ios_shell_state.dart` (01) - `sketches/ios-app/shared/ios.css` geometry reference

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/ios/ios_composer.dart
enum IosComposerMode { docked, tray, peek }
final iosComposerProvider = StateProvider<IosComposerMode>((ref) => IosComposerMode.docked);
class IosComposer extends ConsumerStatefulWidget { const IosComposer({super.key, required this.sessionId}); final String sessionId; }
```

### What This Leaf Consumes

- C6 composer state and geometry (see `../../master.md`)
- C1 isIosPlatform

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | IosComposer widget with mode provider | Create: `lib/features/ios/ios_composer.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_composer_test.dart` | file absent | widget builds; mode switches via provider; collapse control; tray bar; peek pill | Given docked; When provider set tray; Then tray bar shown, rail hidden |
| T2 | Entry fills rail height (both orientations) | Modify: `lib/features/ios/ios_composer.dart` and/or `lib/features/chat/chat_input.dart` (iOS branch only) | `cd ui/flutter_ui && flutter test test/features/ios/ios_composer_test.dart` | entry shorter than rail | entry height equals rail height (+/-2) portrait and landscape; send/mic bottom aligned | Given portrait; When built; Then entry height == rail height |
| T3 | Landscape compaction | Modify: same | same test + `flutter analyze` | landscape uses portrait sizes | landscape: rail gap 0, button 34, visual 26, send/mic 38, tray bar 28 | Given 844x390; When built; Then sizes match |
| T4 | Peek pill and tray restore | Modify: same | same test | peek shows nothing | peek hides composer and shows 38-high pill; tapping pill restores docked; chevron collapses to tray/peek | Given peek mode; When pill tapped; Then composer visible |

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

Prefer keeping the shared ChatInput untouched: implement IosComposer as its own widget reusing controller/notifier hooks from ChatInput (extract a small reusable stateful piece if needed without changing desktop layout). If chat_input.dart is edited, gate every geometry change behind isIosPlatform.
