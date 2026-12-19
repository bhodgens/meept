# Branch 02 — Conversation surface

## DISPATCH INSTRUCTION

Branch orchestrator for the chat pane restyle. Read `../master.md` first, then
execute the Dispatch Protocol below. Review children in-session as the main
model. Commit only after review passes.

Parent: `../master.md` (root)
Scope: chat header, composer, reading measure.
Dependencies: root test gate `../00T-gui-test-gate.md`.
Estimated context: 45K.

**Budget:** 25 min wall (orchestrator waits) | 40 tool calls | thinking tier: full

## Goal

Make the conversation use the horizontal space it already has, and remove the
full-bleed orange band that out-weighs the content it labels. Three leaves, three
disjoint file sets, all dispatchable in parallel.

## Interface Contracts

Master contracts apply (GUI-C1, GUI-C2, GUI-C3). Local contracts:

- `ChatView` keeps its constructor `ChatView({required String sessionId})` so the
  shell and deep links keep working.
- The header renders: session name (lowercase, ellipsis), thread chip, branch
  chip. It does NOT paint a `primary` background across its width.
- `ChatInput` keeps `ChatInput({required String sessionId})` and its existing send
  and slash-command paths. Only layout and the mode-chip row change.
- The conversation column carries `key: const ValueKey('gui-conversation-column')`
  so the gate test can measure it.
- Width rule (R2): column = 0.84 x centre-pane width, no fixed cap, 24px minimum
  gutter each side. The composer is not inside the column and spans 100% of the
  pane (R1).

## Child Index

| # | document | kind | depends on |
|---|---|---|---|
| 01 | `01-chat-header.md` | leaf | 00T gate |
| 02 | `02-composer.md` | leaf | 00T gate |
| 03 | `03-reading-measure.md` | leaf | 00T gate |

## Dispatch Protocol

1. Confirm the root gate reports `TESTS_VALIDATED`.
2. One `delegate_task` call with three tasks: `01`, `02`, `03`. Write targets are
   `chat_view.dart`; `chat_input.dart`; and `chat_message_bubble.dart` plus
   `chat_message_list.dart`. No file overlap, so all three run concurrently.
3. Review each returned leaf in-session (main model). Read the diff, run the
   branch suite, and confirm the widths from the widget test, not by eye.
4. Re-dispatch on gaps with specific feedback. Max 3 iterations. Reset status to
   IN_PROGRESS on every re-dispatch.
5. Commit only after review passes, staging the leaf's exact files. Update the
   tracking table here and in the master.

**Do NOT commit for implementers. Do NOT run `git add` for them.**

## Review Checklist

- [ ] Header no longer paints `primary` behind the whole bar.
- [ ] Thread chip and branch chip both render and stay interactive.
- [ ] Composer spans the centre pane exactly (within 1 logical pixel).
- [ ] Composer send button is 44x44.
- [ ] Mode chips (steer, verbose, tts, share) render as toggles with
      `aria`-equivalent semantics via `Semantics(toggled:)`.
- [ ] Conversation column resolves to 84% at 1440, 1280 and 1024.
- [ ] No `info` role, no new hex literal.
- [ ] Long unbroken text (a 300-character URL) wraps without horizontal scroll.

## Coding Conventions

Inherited from `../master.md`. Additional: layout constants come from
`core/constants.dart` or a new `features/chat/chat_metrics.dart`; no magic
numbers inline in widgets.

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 01 chat header | PENDING | — | — |
| 02 composer | PENDING | — | — |
| 03 reading measure | PENDING | — | — |

## Execution Budgets

| leaf | wall (p50) | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 01 | 20 min | 60 | low | — |
| 02 | 25 min | 80 | full | — |
| 03 | 20 min | 60 | low | — |

Children run under the no-progress stall watchdog, not a wall-clock cap. Steer at
1.5x p50; re-dispatch a subset past 2x.

## Integration Test Plan

Run in the worktree after all three leaves report REVIEWED:

1. `cd ui/flutter_ui && flutter analyze`
2. `flutter test test/e2e/gui_conversation_test.dart` — green.
3. `flutter test test/e2e` — full tier green, no regressions in existing suites.
4. Manual matrix at 1440x900 and 1100x800: composer spans the pane, the column
   holds its 84% with the drawer open and closed, and a 300-character URL wraps.

## Test Gate

Gate owned by the root: `../00T-gui-test-gate.md`. Files this branch must turn
green: `gui_conversation_test.dart`.

| feature | gate test | status |
|---|---|---|
| R1 composer spans the pane | `TestComposerSpansCentrePane` | PENDING |
| R2 column is 84% | `TestConversationColumnIsEightyFourPercent` | PENDING |
| R2 no fixed cap | `TestNoFixedWidthCap` | PENDING |
| send button 44x44 | `TestSendButtonSize` | PENDING |
| R3 header not accent-filled | `TestChatHeaderIsNotFilledAccent` | PENDING |

## Open Questions

None at branch level. R2's exact percentage is frozen at 84% inside the owner's
3/4 to 5/6 band; changing it is a master amendment, not a leaf decision.
