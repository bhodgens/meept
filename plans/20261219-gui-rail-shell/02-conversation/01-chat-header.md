# Leaf 02-01 — Chat header without the accent band

## DISPATCH INSTRUCTION

Implementer: restyle the chat header so it stops out-weighing the conversation.
Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 02)
- Scope: `ui/flutter_ui/lib/features/chat/chat_view.dart`.
- Dependencies: root test gate validated.
- Estimated context: 40K.

## Goal

Remove the saturated accent band from the chat header and rebuild it as a surface-coloured bar.

**Budget:** 20 min wall | 60 tool calls | thinking tier: low

## Tasks

### 1. Replace the orange band

`chat_view.dart:104-127` paints a full-width `Container(color: primary)` with
bold black text. Replace with a 48px header using `surface` background, a 1px
bottom `border`, and `textPrimary` text (R3: no saturated band).

### 2. Header contents

- Session name, lowercase, 14px semibold, ellipsis at the available width.
- `ThreadSelector` chip on the right (`widgets/thread_selector.dart`), styled as
  an outlined chip rather than a filled button.
- Branch chip showing `session.branch` when non-null, outlined, non-interactive
  text plus a tooltip.
- Keep the existing fallbacks: name, then description truncated at 80 chars,
  then `meept`.

### 3. Keep behaviour

The header must still rebuild when `activeSessionProvider` changes. Do not move
the message list or the composer; this leaf touches the header only.

## Interface Contract

`ChatView` keeps `ChatView({required String sessionId})`. No new public widget.

## Self-Verification Checklist

- [ ] `flutter test test/e2e/gui_conversation_test.dart` — `TestChatHeaderIsNotFilledAccent` passes.
- [ ] Thread chip still opens the thread menu.
- [ ] Long session names ellipsise instead of wrapping.
- [ ] No `info` role, no hex literal.

## Review Checklist

- [ ] Header height 48, surface background, no accent fill.
- [ ] All three header elements present and legible at 1100px width.
- [ ] Fallback chain preserved.

## Do NOT commit
