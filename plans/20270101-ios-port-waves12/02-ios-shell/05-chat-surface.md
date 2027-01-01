# iOS Chat Surface - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 02)
- **Scope:** Add ios_chat_surface.dart: header (title + branch chip), message list, and IosComposer wiring on iOS; modify chat_view.dart to use it when isIosPlatform.
- **Dependencies:** 00T gate, 01, 02 (IosComposer)
- **Estimated Context:** 30K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

On iOS the chat surface uses IosComposer, shows a single-line header with the session title and a branch chip (existing data), and keeps the current bubbles and plan notification bubble. Desktop ChatView keeps current layout.

## Context

Current ChatView: `lib/features/chat/chat_view.dart:12` builds a 48px header (title from session.name/description, branch chip when `_sessionBranch(ref)` is non-null), `ChatMessageList`, and `ChatInput`. On iOS, replace `ChatInput` with `IosComposer(sessionId)` and use the iOS header layout (back chevron in portrait push; branch chip right). Bubbles live in `chat_message_bubble.dart` and `plan_notification_bubble.dart`; do not restyle them. Add `lib/features/ios/ios_chat_surface.dart` (or put the iOS branch inside chat_view.dart + a helper widget file) with a test in `test/features/ios/ios_chat_surface_test.dart`.

## Verified Anchors

- `ui/flutter_ui/lib/features/chat/chat_view.dart:12-190` header + ChatMessageList + ChatInput - `ui/flutter_ui/lib/features/chat/chat_message_bubble.dart:289-341` - `ui/flutter_ui/lib/features/chat/plan_notification_bubble.dart` - `ui/flutter_ui/lib/features/ios/ios_composer.dart` (02)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/ios/ios_chat_surface.dart
class IosChatSurface extends ConsumerWidget { const IosChatSurface({super.key, required this.sessionId, this.showBack = false}); }
```

### What This Leaf Consumes

- C4 IosShell layout slot, C6 IosComposer
- C1 isIosPlatform

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | iOS chat surface widget | Create: `lib/features/ios/ios_chat_surface.dart`; Test: `test/features/ios/ios_chat_surface_test.dart` | `cd ui/flutter_ui && flutter test test/features/ios/ios_chat_surface_test.dart` | file absent | header title + branch chip; ChatMessageList; IosComposer mounted | Given session with branch main; When built; Then title + branch chip visible and IosComposer present |
| T2 | Wire into ChatView on iOS | Modify: `lib/features/chat/chat_view.dart` | `cd ui/flutter_ui && flutter analyze && flutter test test/features/ios/ios_chat_surface_test.dart` | iOS still uses ChatInput | when isIosPlatform, ChatView returns IosChatSurface | Given platform override iOS; When ChatView built; Then IosComposer present |
| T3 | Desktop unchanged | Verify: `cd ui/flutter_ui && flutter test test/features/chat/` | - | desktop path altered | existing chat tests pass unchanged | Given desktop; When ChatView built; Then ChatInput present |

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

Keep the back-navigation callback injected by IosShell (portrait push) rather than navigating from ChatView itself.
