# Leaf 01-02 — Navigation model and routing

## DISPATCH INSTRUCTION

Implementer: replace `HomeTab` with `GuiSection` across the routing layer and
point the router at `GuiShell`. Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 01)
- Scope: `core/router.dart`, `features/home/tab_content.dart` (renamed), and the
seven route entries.
- Dependencies: leaf 01-01 (`GuiShell`, `GuiSection` must exist).
- Estimated context: 50K.

## Goal

Replace HomeTab with GuiSection across routing so one shell serves all seven sections.

**Budget:** 25 min wall | 80 tool calls | thinking tier: full

## Tasks

### 1. Rename the tab router

- `git mv ui/flutter_ui/lib/features/home/tab_content.dart ui/flutter_ui/lib/features/home/section_content.dart`
- Rename `TabContent` to `SectionContent`, parameter
  `final GuiSection selectedTab` becomes `final GuiSection section`.
- The `switch` gains `case GuiSection.overwatch:` mapping to the existing
  `OverwatchTab` (already imported at `tab_content.dart:13`). Order in the switch
  must match `GuiSection.values`.
- Delete the `HomeTab` import and the `_NoSessionPlaceholder` re-export of it.

### 2. Route table

In `core/router.dart`:

- Replace `_LayoutShell(tab: HomeTab.x)` with `_LayoutShell(section: GuiSection.x)`
  on all seven routes. Paths and names must NOT change
  (`/`, `/sessions`, `/plans`, `/tasks`, `/agents`, `/overwatch`, `/queue`).
- `_LayoutShell` becomes:

```dart
class _LayoutShellState extends ConsumerState<_LayoutShell> {
  @override
  Widget build(BuildContext context) => GuiShell(section: widget.section);
}
```

- Delete the `guiLayoutProvider` branch inside `_LayoutShell` (the
  `'toptabs'` / `'sidebar'` fork). Keep the provider itself alive until leaf 04.
- Keep `goOverwatch()` and every other extension method intact.

### 3. Shell body wiring

In `GuiShell`, replace the placeholder body with
`SectionContent(section: widget.section, activeSession: session)`.

### 4. Leader keys and palette

`home_screen.dart` owns `LeaderKeyController` wiring to `HomeTab`. Move the
controller construction into `GuiShell` (or a new
`features/home/gui_shortcuts.dart`) and retarget every callback to `GuiSection`:

- `ctrl+1..N` maps to `GuiSection.values` order (7 entries, so 1..7).
- palette item labels `chat|sessions|plans|tasks|agents|overwatch|queue` map
  through `sectionFromPath`.
- Leave `home_screen.dart` compiling in this leaf: if it still references
  `HomeTab`, keep `HomeTab` as a deprecated typedef-free alias file
  `core/home_tab_compat.dart` and delete it in leaf 04.

### Integration obligations added 2026-12-19 (measured from the landed leaves)

The six GUI leaves that ran before this one all pass their widget behaviour but
cannot pass their gate suites, because nothing mounts `GuiShell`. This leaf is the
mount point and therefore owns these five wirings. Each is one edit; skipping any
leaves a dead surface:

1. `core/router.dart` `_LayoutShell` returns `GuiShell(section: ...)` for all seven
   routes. Paths and names unchanged.
2. `GuiShell` body slot gets `SectionContent(section: section, activeSession: session)`
   (the renamed `tab_content.dart`). Without this the body is the stand-in.
3. The column slot gets `const SessionColumn()` (leaf 03-01). Without this the
   session list never renders and `gui_session_column_test` stays 1/4.
4. `GuiTopBar.onConnectionTap` → `showConnectionStatus(context)` from
   `widgets/connection_status.dart`. It currently has NO caller; the deadcode gate
   will flag it.
5. `onSearch` → `showCommandPalette(context, onPick: ...)` and the `?` key →
   `showShortcutHelp(context)`, both from leaf 01-03.

Also: `ChatView` must be reachable as the chat section body (via `SectionContent`),
or `gui_conversation_test` stays 0/5 and three leaves look broken when they are not.

## Interface Contract

Exposes `SectionContent({required GuiSection section, Session? activeSession})`.
Consumes `GuiShell` from leaf 01-01. The seven route paths are frozen (GUI-C1).

## Self-Verification Checklist

- [ ] `flutter analyze` clean.
- [ ] `flutter test test/e2e/gui_shell_test.dart` green.
- [ ] `flutter test test/e2e/overwatch_tab_order_test.dart` still green.
- [ ] `flutter test test/e2e/gui_flows_test.dart` still green.
- [ ] Visiting each of the seven routes renders the matching section.
- [ ] `/overwatch` renders the board, not a placeholder.

## Review Checklist

- [ ] No route path or route name changed.
- [ ] `GuiSection` switch is exhaustive with no `default:` catch-all.
- [ ] `guiLayoutProvider` no longer consulted by the router.
- [ ] Leader keys cover all 7 sections.
- [ ] Overwatch still sits between agents and queue.
- [ ] All five integration obligations above are done, each verified by its gate
      suite going green: gui_rail (8), gui_conversation (5), gui_session_column (4).

## Do NOT commit

Report the route diff, test output, and any compat shim you had to add.
