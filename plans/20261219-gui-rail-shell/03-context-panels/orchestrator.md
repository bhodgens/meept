# Branch 03 — Context panels

## DISPATCH INSTRUCTION

Branch orchestrator for the context column and the drawer. Read `../master.md`
first, then execute the Dispatch Protocol. Review children in-session as the main
model. Commit only after review passes.

Parent: `../master.md` (root)
Scope: session column, change cards, context drawer.
Dependencies: root test gate `../00T-gui-test-gate.md`.
Estimated context: 55K.

**Budget:** 25 min wall (orchestrator waits) | 45 tool calls | thinking tier: full

## Goal

Give the shell its two side surfaces: a project-grouped session column that
replaces the old sidebar list, and a collapsible drawer whose changes tab renders
the decision-card anatomy the owner asked for (R4), so a user can see what a
change is and what happens if they approve it.

## Interface Contracts

Master contracts apply (GUI-C1 to GUI-C5). Local contracts:

- `SessionColumn` reads `sessionProvider` and `activeSessionProvider`. On tap it
  sets `activeSessionProvider`; it never routes.
- `SessionColumn` groups by `session.project` (the same grouping the old
  `_Sidebar` used at `sidebar_home_screen.dart:688-1045`), with group headers in
  lowercase.
- Filter pills are `all | active | needs review`. `needs review` keeps sessions
  whose pending-change count or pending-claim count is greater than zero.
- `ContextDrawer` has three tabs in this order: `plan`, `tools`, `changes`.
  Collapsed state renders zero width, not hidden-but-allocated.
- `ChangeCard` is the only widget that renders a change. The drawer's changes tab
  maps `ChangeCardModel` to `ChangeCard`; no other surface formats a change.
- `sessionPendingChangesProvider` moves to `providers/session_changes.dart` and
  `widgets/status_bar.dart` re-exports it, so existing imports keep compiling
  until branch 01 removes the old shell.

## Child Index

| # | document | kind | depends on |
|---|---|---|---|
| 01 | `01-session-column.md` | leaf | 00T gate |
| 02 | `02-attention-cards.md` | leaf | 03 (drawer shell) |
| 03 | `03-context-drawer.md` | leaf | 01-shell/01 (GuiShell) |

## Dispatch Protocol

1. Confirm the root gate reports `TESTS_VALIDATED`.
2. Wave 1: dispatch `01-session-column.md` and `03-context-drawer.md` together.
   Write targets are disjoint: `features/home/widgets/session_column.dart` plus
   provider wiring, versus `features/home/widgets/context_drawer.dart`.
3. Wave 2: dispatch `02-attention-cards.md` after the drawer shell exists. It
   adds `widgets/change_card.dart`, moves the provider, and fills the drawer's
   changes tab.
4. Review each in-session. Re-dispatch on gaps, max 3 iterations, reset status
   each time.
5. Commit only after review passes, staging the leaf's exact files. Update the
   tracking table here and in the master.

**Do NOT commit for implementers.**

## Review Checklist

- [ ] Session column groups by project and shows a lowercase group header per
      project.
- [ ] Selecting a session updates the top bar breadcrumb and the chat pane.
- [ ] The three filters behave as specified; `needs review` uses the real counts.
- [ ] Drawer collapse yields a zero-width drawer, not a hidden 340px gap.
- [ ] Changes tab renders one card per pending change set, with kind tag,
      question, why line, recommendation when present, and A/B option rows.
- [ ] Empty state renders when the count is zero.
- [ ] Option A approves through the existing path; option B opens the changes
      tool panel.
- [ ] No `info` role, no new hex literal.
- [ ] `status_bar.dart` still compiles after the provider move.

## Coding Conventions

Inherited from `../master.md`. Additional: provider moves keep a re-export shim
for one tree generation, then branch 01 deletes the shim with the old shell.

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 01 session column | PENDING | — | — |
| 02 attention cards | PENDING | — | — |
| 03 context drawer | PENDING | — | — |

## Execution Budgets

| leaf | wall (p50) | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 01 | 30 min | 110 | full | `flutter test test/e2e` ~4 min |
| 02 | 25 min | 90 | full | — |
| 03 | 25 min | 80 | full | — |

Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

Run in the worktree after all three leaves report REVIEWED:

1. `cd ui/flutter_ui && flutter analyze`
2. `flutter test test/e2e/gui_session_column_test.dart`
3. `flutter test test/e2e/gui_change_card_test.dart`
4. `flutter test test/e2e` — full tier green.
5. Manual: select a session from the column and confirm the chat pane and
   breadcrumb follow; open the drawer, approve one change, confirm the card
   disappears and the footer count drops; approve the last one and confirm the
   empty state.

## Test Gate

Gate owned by the root: `../00T-gui-test-gate.md`. Files this branch must turn
green: `gui_session_column_test.dart`, `gui_change_card_test.dart`.

| feature | gate test | status |
|---|---|---|
| project grouping | `TestSessionColumnProjectGroups` | PENDING |
| review filter | `TestSessionColumnFilters` | PENDING |
| selection updates header | `TestSessionColumnSelectionUpdatesHeader` | PENDING |
| card anatomy (R4) | `TestChangeCardAnatomy` | PENDING |
| empty state (R4) | `TestChangeCardEmptyState` | PENDING |
| resolve option | `TestChangeCardResolve` | PENDING |
| projection (R4) | `TestChangeCardFromProvider` | PENDING |

## Open Questions

Q2 at root is assumed frontend-only. If the owner later wants a Go `changes`
source in `attention.list`, that is a separate tree: this branch's
`ChangeCardModel` is deliberately shaped so it can be fed by that source without
a widget change.
