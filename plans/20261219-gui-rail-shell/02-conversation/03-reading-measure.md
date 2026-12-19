# Leaf 02-03 — Conversation reading measure

## DISPATCH INSTRUCTION

Implementer: remove the fixed width cap so the transcript fills 84% of the centre
pane (R2). Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 02)
- Scope: `ui/flutter_ui/lib/features/chat/chat_message_bubble.dart`,
`ui/flutter_ui/lib/features/chat/chat_message_list.dart`.
- Dependencies: root test gate validated.
- Estimated context: 35K.

## Goal

Remove the fixed width cap so the transcript fills 84 percent of the centre pane.

**Budget:** 20 min wall | 60 tool calls | thinking tier: low

## Tasks

### 1. Pulse the column

In `chat_message_list.dart`, wrap the list in a centred `SizedBox` whose width is
`0.84 * constraints.maxWidth` from a `LayoutBuilder`, clamped to a 24px minimum
gutter each side, and tagged
`key: const ValueKey('gui-conversation-column')`. No fixed maximum — the old
760px cap is exactly what created the dead space (master GUI-C2).

### 2. Bubble widths

`chat_message_bubble.dart:209` caps a bubble at
`MediaQuery.of(context).size.width * 0.7`, which is 70% of the WINDOW, not of the
column. Change it to fill the column: user bubbles align right with
`maxWidth: columnWidth * 0.92`, assistant bubbles take `columnWidth` in full.

### 3. Long content

A 300-character unbroken URL must wrap (soft-wrap or horizontal scroll inside a
code block), never overflow the column.

### 4. Alignment

Keep user messages right-aligned with the acquisitioned accent rule on the right
edge (matching the mockup), assistant messages left-aligned with no bubble
background beyond the existing surface card.

## Interface Contract

No public signature changes. The column widget carries the frozen key
`gui-conversation-column` that the gate test measures; do not rename it.

## Self-Verification Checklist

- [ ] `TestConversationColumnIsEightyFourPercent` passes at 1440, 1280, 1024.
- [ ] `TestNoFixedWidthCap` passes (column width varies with pane width).
- [ ] Long-URL widget test shows no overflow exception.
- [ ] `flutter test test/e2e/gui_flows_test.dart` still green.

## Review Checklist

- [ ] Column is 84% at every tested width, gutters stay even.
- [ ] Bubble cap now derives from the column, not the window.
- [ ] No hex literal, no `info` role.

## Do NOT commit
