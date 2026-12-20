# Branch 01 — Shell and navigation

## DISPATCH INSTRUCTION

Branch orchestrator for the shell replacement. Read
`../master.md` first, then execute the Dispatch Protocol below. Review children
in-session as the main model. Commit only after review passes.

Parent: `../master.md` (root)
Scope: the shell widget, the section model, dialog extraction, legacy removal.
Estimated context: 60K.

**Budget:** orchestrator waits; no implementation in this session except repairs
under 20 lines.

## Goal

Replace the two shipped shells (`home_screen.dart` top-tabs shell,
`sidebar_home_screen.dart`) with one `GuiShell` that matches the owner-picked
mockup, while every existing route, dialog and shortcut keeps working. Delete the
legacy layout widgets last, after the new shell is proven.

## Interface Contracts

Only the master contracts apply (GUI-C1, C2, C3). Additional local contracts:

- `GuiShell` takes exactly one parameter: `final GuiSection section;`.
- `GuiShell` owns the four-region grid: rail (68) | context column (288) | main
  | drawer (340). Drawer collapses to 0 and the centre pane grows.
- `GuiShell` reads `activeSessionProvider` once and passes it down; children do
  not re-read it.
- `GuiRail` exposes `onSection(GuiSection)` and `onSettings()`. Each entry shows its
  configured key letter (`c s l t e o q`, answer 2a), matching the TUI. digits
  remain available as `ctrl+1..7` but are never the label.
- `GuiTopBar` exposes `onSearch()`, `onToggleDrawer(bool)`, and renders the
  breadcrumb from `(section, activeSession)`.
- `GuiFooter` renders three zones: state, hint, chips. It never truncates the
  chips zone; the hint zone is the one that shrinks.

## Child Index

| # | document | kind | depends on |
|---|---|---|---|
| 01 | `01-gui-shell-scaffold.md` | leaf | 00T gate |
| 02 | `02-navigation-model.md` | leaf | 01 |
| 03 | `03-dialog-extraction.md` | leaf | 01 |
| 04 | `04-legacy-removal.md` | leaf | 02, 03, 02-conversation/*, 03-01 |

## Dispatch Protocol

1. Confirm the root gate is `TESTS_VALIDATED`.
2. Wave 1: dispatch `01-gui-shell-scaffold.md` alone (it creates the files that
   02 and 03 import).
3. Wave 2: dispatch `02-navigation-model.md` and `03-dialog-extraction.md`
   together. They touch disjoint files: 02 edits `core/router.dart`,
   `features/home/tab_content.dart` and adds `core/gui_section.dart`; 03 edits
   `features/home/home_screen.dart` and adds three `widgets/*_dialog.dart` files.
4. Review each child in-session. Re-dispatch with specifics on gaps, max 3
   iterations, reset status each time.
5. Commit each leaf only after review. Update the tracking table here and in the
   master.
6. `04-legacy-removal.md` dispatches ONLY after the other two branches report
   REVIEWED, because it deletes files they import.

**Do NOT commit for implementers.** Orchestrator stages exact paths.

## Review Checklist

- [ ] No route path changed; `/overwatch` intact and reachable.
- [ ] `GuiSection` has 7 values in the frozen order.
- [ ] Rail shows icon and visible lowercase label on all 7 entries plus tools and
      settings.
- [ ] Settings entry sits directly beneath tools and routes to `/settings`.
- [ ] Brand renders `meept`, not `mp`.
- [ ] Command palette, help dialog, connection dialog all still reachable after
      extraction.
- [ ] Drawer collapse changes only the drawer width; rail and column keep their
      widths.
- [ ] No `info` role, no hex literal, no theme edit.
- [ ] No `default:` branch swallowing an unhandled section in any `switch`.

## Coding Conventions

Inherited from `../master.md`. Additional: new shell files live under
`features/home/` and `features/home/widgets/`; no new package dependencies.

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 01 shell scaffold | PENDING | — | — |
| 02 navigation model | PENDING | — | — |
| 03 dialog extraction | PENDING | — | — |
| 04 legacy removal | PENDING | — | — |

## Execution Budgets

| leaf | wall | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 01 | 25 min | 90 | full | — |
| 02 | 25 min | 80 | full | — |
| 03 | 20 min | 60 | low | — |
| 04 | 25 min | 90 | full | `flutter analyze` full sweep ~2 min |

Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

Branch-scoped, run in the worktree after leaf 02 and again after leaf 04:

1. `cd ui/flutter_ui && flutter analyze`
2. `flutter test test/e2e/gui_shell_test.dart test/e2e/gui_rail_test.dart`
3. `flutter test test/e2e/gui_legacy_removal_test.dart` (expected RED until 04,
   green after)
4. Manual: click all 7 rail entries, confirm each route renders, confirm
   overwatch still shows the board.

## Test Gate

Gate owned by the root: `../00T-gui-test-gate.md`.
Files this branch must make green: `gui_shell_test.dart`, `gui_rail_test.dart`,
`gui_legacy_removal_test.dart`.

| feature | gate test | status |
|---|---|---|
| section model | `TestGuiSectionOrder`, `TestGuiSectionRoutes` | PENDING |
| rail entries and labels | `TestRailHasSevenSections`, `TestRailEveryEntryHasVisibleLabel` | PENDING |
| settings entry | `TestRailToolsThenSettings` | PENDING |
| brand text | `TestRailBrandText` | PENDING |
| legacy removal | `TestNoLayoutPreviewImports`, `TestNoGuiLayoutPref`, `TestNoSidebarShell` | PENDING |

## Open Questions

None at branch level. Root Open Questions Q1, Q3 and Q5 land in leaf 04 and are
already assumed.
