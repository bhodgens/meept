# Chat column full width - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The failing gate tests ALREADY EXIST and are
> committed - your job is to make them pass; do NOT delete, skip, weaken, or
> rewrite any gate test (report suspected-wrong gate tests to the orchestrator).
> Do NOT commit. Do NOT use read_file on existing source files - use
> search_files or grep. After writing a file, do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Remove the 0.84 fractional reading column so the chat column fills the centre pane like the composer.
- **Dependencies:** 00T-gate-chat-tests.md
- **Estimated Context:** 30K
- **Budget:** wall 12m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** R1

## Goal

The chat transcript column is centred at 84% of the pane width, leaving a blank
strip on both sides, wider on the right beside the drawer. Make the column fill
the pane with the same 16px inset the composer uses.

## Context

- `ui/flutter_ui/lib/features/chat/chat_message_list.dart` owns the column.
- `kChatColumnFraction = 0.84` at line 24 and `chatColumnWidth()` at 35-40.
- The `Center -> SizedBox(width: chatColumnWidth(maxWidth))` wrapper is at 544-552; the ListView right padding is 580-585.
- The composer uses `_kComposerPadH = 16` (chat_input.dart:65) and spans 100% of the pane.

## Verified Anchors

- lib/features/chat/chat_message_list.dart:24 - kChatColumnFraction
- lib/features/chat/chat_message_list.dart:35-40 - chatColumnWidth
- lib/features/chat/chat_message_list.dart:544-552 - Center + SizedBox wrapper
- lib/features/chat/chat_message_list.dart:553-585 - Scrollbar and list padding
- lib/features/chat/chat_input.dart:65 - _kComposerPadH

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/chat/chat_message_list.dart
// Column fills the centre pane width; ValueKey('conversation-column') preserved.
// Horizontal inset matching the composer (16px each side) applied as list padding.
```

### What This Leaf Consumes

- C1 conversation column geometry (definition in master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Make the conversation column full pane width | Modify: lib/features/chat/chat_message_list.dart:24-40, 540-590 | `flutter test --no-pub test/e2e/gui_conversation_test.dart` | gate test: column width != pane width | column rect width == pane width, left == pane left, at 1440/1280/1024 | Given the shell; When the chat route renders; Then the conversation column fills the centre pane and its text still clears the drawer by 16px |
| T2 | Delete the now-unused fractional column helper | Modify: lib/features/chat/chat_message_list.dart | `flutter analyze --no-pub lib/features/chat/chat_message_list.dart` | n/a | no analyzer issue for unused code | Given analyzer run; When complete; Then zero issues |
| T3 | Update any unit test in test/features/chat/chat_message_list_test.dart that asserts the fractional width | Modify: test/features/chat/chat_message_list_test.dart (if it references 0.84 or chatColumnWidth) | `flutter test --no-pub test/features/chat/chat_message_list_test.dart` | n/a | all tests pass | Given the file; When run; Then tests pass with the full-width column |

## Self-Verification Checklist

- [ ] All tasks implemented and tests pass (gate + leaf tests)
- [ ] C1 satisfied; ValueKey('conversation-column') present
- [ ] `dart format` on changed files; `flutter analyze --no-pub` clean on touched files
- [ ] No scope creep

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none or list with rationale

## Review Checklist (For Review Agent)

- [ ] Gate test passes; gate file untouched
- [ ] No blank strip remains between the transcript text and the drawer edge
- [ ] No unused constants left; analyzer clean

Output: APPROVED or specific gaps with file + line references.

## Notes

- Keep the 16px horizontal inset so message text does not touch the drawer border.
- If `chatColumnWidth` is referenced elsewhere, grep first: `grep -rn "chatColumnWidth\|kChatColumnFraction" lib test`.
