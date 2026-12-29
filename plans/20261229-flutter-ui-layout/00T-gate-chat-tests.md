# Chat surface gate tests - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this TEST-GATE
> leaf. Write tests ONLY; do not change product code. Every new or changed
> assertion must fail RED against the current code for a missing-implementation
> reason (record the failure line). Do NOT run git add or git commit. Do NOT
> use read_file on source files beyond the anchors needed - explore with
> search_files or grep. After writing a file, do not read it back. Report the
> files touched and the RED output lines.

## Meta

- **Parent:** ../master.md
- **Scope:** Rewrite and add the chat-surface widget/e2e tests that pin contracts C1 and C2.
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** R1, R2, R3, R5

## Goal

Pin the new chat-surface contracts as failing tests before any implementation:
the message column fills the centre pane, the composer entry defaults to 16
lines, and the three mode controls become 30x30 top-aligned icon buttons with
tooltips and stable keys.

## Context

- Repo: /Users/caimlas/git/meept/ui/flutter_ui (Flutter, package meept_ui).
- Tests run with `flutter test --no-pub <file>` from ui/flutter_ui.
- Gate tests are FROZEN once the orchestrator validates them. Later leaves make
  them pass and never edit them.

## Verified Anchors

- test/e2e/gui_conversation_test.dart:141-215 - TestComposerSpansCentrePane, 84% column test, TestNoFixedWidthCap, TestSendButtonSize.
- test/features/chat/chat_input_test.dart:453-454 - maxLines 8 pin.
- test/features/chat/chat_input_test.dart:591-639 - chip gap pins (sendBoxLeft-fieldRight, fieldLeft-verboseRight).
- test/features/chat/chat_input_test.dart:645-777 - caret / overflow / 16-line fixture group.
- test/features/chat/chat_input_test.dart:1490-1521 - 44px tap-target pin on the chips.
- lib/features/chat/chat_message_list.dart:24,35-40,544-552 - kChatColumnFraction, chatColumnWidth, Center/SizedBox.
- lib/features/chat/chat_input.dart:175-176,2559-2647,2805-2883 - minLines/maxLines, composer Row, _ComposerChip.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// Tests pin these exact expectations (contracts C1 and C2):
// C1: message column rect width == centre pane rect width; column left == pane left;
//     ValueKey('conversation-column') preserved.
// C2: keys 'composer-steer', 'composer-verbose', 'composer-tts' exist as widgets;
//     each hit box is 30x30; the 3-control column top == entry top (within 1px);
//     each has a Tooltip whose message is non-empty;
//     entry TextField maxLines == 16 at rest.
```

### What This Leaf Consumes

- C1 conversation column geometry - `ValueKey('conversation-column')`, composer uses `_kComposerPadH = 16`.
- C2 composer mode controls - keys, 30x30, tooltip.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Replace the 0.84 ratio pin with full-pane column pins | Modify: test/e2e/gui_conversation_test.dart:141-215 | `flutter test --no-pub test/e2e/gui_conversation_test.dart` | column is 0.84 x pane today, so width != pane fails | column width == pane width at 1440, 1280, 1024 | Given a 1440x900 shell; When the chat route renders; Then conversation-column width equals the centre pane width and left edges match |
| T2 | Rewrite maxLines pins to 16 and keep the caret group working | Modify: test/features/chat/chat_input_test.dart:440-460, 645-777 | `flutter test --no-pub test/features/chat/chat_input_test.dart` | current maxLines is 8 | TextField maxLines == 16 at rest | Given a fresh ChatInput; When it builds; Then the TextField maxLines is 16 |
| T3 | Replace chip text/gap pins with icon-rail pins | Modify: test/features/chat/chat_input_test.dart:560-640, 1490-1521 | same file command | no widget with key composer-steer exists | three keys exist, each size 30x30, column top == entry top, Tooltip message non-empty | Given a fresh ChatInput; When it builds; Then the three keys exist as 30x30, top-aligned with the entry, each inside a Tooltip |
| T4 | Delete now-invalid pins that assert visible chip text 'steer'/'tts'/'verbose:' | Modify: test/features/chat/chat_input_test.dart (same regions) | same file command | n/a (edit) | no assertion looks up visible chip label text | Given the gate suite; When run; Then nothing asserts chip label text |

## Self-Verification Checklist

- [ ] All tasks implemented and tests run
- [ ] Every new/changed assertion is RED against current code (failure lines reported)
- [ ] No product code changed
- [ ] `dart format` run on the touched test files
- [ ] `flutter analyze --no-pub` clean on touched files

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** RED failure lines (last 25 lines)
3. **Deviations:** none or list with rationale

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; assertions fail RED for the right reason
- [ ] Pins match contracts C1 and C2 exactly
- [ ] No product code changed; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Measure with `tester.getRect`/`getSize`; widget tests in this repo already pump the shell via `pumpShell` in gui_conversation_test.dart - reuse that helper.
- If a test asserts chip geometry, compare rects rather than hard-coded screen coordinates.
