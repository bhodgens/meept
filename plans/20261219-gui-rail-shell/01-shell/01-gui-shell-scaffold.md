# Leaf 01-01 — GuiShell scaffold, rail, top bar, footer

## DISPATCH INSTRUCTION

Implementer: build the new shell widget and its three chrome children, exactly to
GUI-C1/C2/C3. Do NOT commit. Do NOT run `git add`. Write code, run tests, report
results.

## Meta

- Parent: `orchestrator.md` (branch 01)
- Scope: new files only. No existing file is edited by this leaf.
- Dependencies: root test gate validated.
- Estimated context: 55K.

## Goal

Deliver the GuiShell grid, rail, top bar and footer to the frozen geometry and accent contracts.

**Budget:** 25 min wall | 90 tool calls | thinking tier: full

## Tasks

### 1. Section model (do this first; branch leaf 02 consumes it)

New file `ui/flutter_ui/lib/core/gui_section.dart`:

```dart
enum GuiSection { chat, sessions, plans, tasks, agents, overwatch, queue }

const Map<GuiSection, String> kSectionRoutes = { /* GUI-C1 verbatim */ };
const Map<GuiSection, String> kSectionLabels = { /* lowercase labels */ };
```

Add a `sectionFromPath(String path)` helper that resolves a route path back to a
`GuiSection` and returns `GuiSection.chat` for an unknown path. Do not import
`home_screen.dart`.

`gui_shell.dart` MUST re-export all four symbols (`export '../../core/gui_section.dart';`)
so both `core/gui_section.dart` and `features/home/gui_shell.dart` are valid import
paths. The gate imports from `gui_shell.dart`.

### 2. Shell

New file `ui/flutter_ui/lib/features/home/gui_shell.dart`:

- `class GuiShell extends ConsumerStatefulWidget { const GuiShell({super.key, required this.section}); final GuiSection section; }`
- Grid: `Row` of `GuiRail(68)`, `context column (288 or 0)`, `Expanded(main)`,
  `context drawer (340 or 0)`.
- Owns `bool _drawerOpen` (default true) and `bool _columnOpen` (default true).
- Centrepane order: `GuiTopBar`, `Expanded(child)`, `GuiFooter`.
- The `child` slot receives the section body. For this leaf the body is a
  placeholder `Switch` that renders the section label; branch leaf 02 replaces it
  with the real router mapping.
- Reads `activeSessionProvider` once and passes `Session?` down.

### 3. Rail

New file `ui/flutter_ui/lib/features/home/widgets/gui_rail.dart`:

- 7 section buttons from `GuiSection.values`, then a `Spacer()`, then tools, then
  settings directly beneath tools (R5).
- Two densities, both required (R10, owner answered Q3b):
  - **expanded** (default): row width 68, item 60x52, icon 15px, label 9.5px,
    2px gap, 4px radius.
  - **compact**: row width 44, item 44x44, icon 15px only, label moved into a
    tooltip that also appears on keyboard focus.
  - The shell picks compact automatically when the window height is under 720
    logical pixels, and `GuiRail` exposes `compact` so a user preference can
    override it later. Compact never removes the tooltip, because an icon with
    no discoverable name is the defect this tree exists to fix.
- Each button: `Column` of icon and lowercase label, 4px radius. Expands to show
  its label on hover when compact.
- Active entry: `primary` icon and label, 12% `primary` background, plus a 3px
  left rule. Inactive: `textMuted`.
- `Semantics(button: true, selected: isActive, label: '<label>')` on each entry.
- Settings entry calls `onSettings`, which the shell maps to `context.go('/settings')`.
- Tools entry calls `onSection(GuiSection.chat)` plus `onTools()`, opening the
  existing tool menu path.
- Tooltip on hover using the label text, no new strings.

### 4. Top bar

New file `ui/flutter_ui/lib/features/home/widgets/gui_topbar.dart`:

- Height 48, `surface` background, 1px bottom `border`, no accent fill (R3).
- Left: brand `meept` in 13px semibold lowercase (R6), then a breadcrumb
  `section / session-name` where the session part ellipsises at 38 characters.
- Centre-right: a search field styled as a button that calls `onSearch` and shows
  the hint `search sessions, plans, tasks…` plus a `cmd k` kbd chip.
- Right: find button, drawer toggle (`selected:` state), connection chip with an
  8px LED and the words `connected` / `disconnected`.
- The connection chip opens the connection menu; until leaf 03 extracts
  `_ConnectionDetailsDialog`, call a callback `onConnectionTap` that the shell
  wires to the existing dialog provider path.

### 5. Footer

New file `ui/flutter_ui/lib/features/home/widgets/gui_footer.dart`:

- Height 32, three zones: state (`idle · turn N`), hint (per-section keybind
  hint), chips (`verbosity`, `acp N`, `branch`, `N changes`).
- The chips zone must never shrink below its content: give the hint zone
  `Flexible(fit: FlexFit.tight)` and let chips keep intrinsic width.
- Warning chips (`N changes`, claims) use `secondary` when zero and `warning`
  when non-zero. Never `info`.

## Interface Contract

Exposes `GuiShell`, `GuiRail`, `GuiTopBar`, `GuiFooter`, `GuiSection`,
`kSectionRoutes`, `kSectionLabels`, `sectionFromPath`. Branch leaf 02 depends on
every one of those names; do not rename them.

## Self-Verification Checklist

- [ ] `cd ui/flutter_ui && flutter analyze` clean.
- [ ] `flutter test test/e2e/gui_rail_test.dart` — all rail tests pass except any
      that need leaf 02's routing.
- [ ] `dart format` clean.
- [ ] Rail renders 7 labelled entries; settings sits directly under tools.
- [ ] Test keys present: `rail-<section>` per entry, `gui-centre-pane`,
      `topbar-brand`, `topbar-breadcrumb` (the gate's handles).
- [ ] `gui_shell.dart` re-exports `GuiSection`, `kSectionRoutes`,
      `kSectionLabels`, `sectionFromPath`.
- [ ] Brand text is `meept`.
- [ ] No `CyberpunkColors.info`, no `0x` literal.

## Review Checklist

- [ ] Grid widths match GUI-C2 exactly (68 / 288 / 340 / 32 / 48).
- [ ] Every rail entry has a visible lowercase label.
- [ ] Rail and top bar read theme roles only.
- [ ] No `default:` case hiding an unhandled section.
- [ ] No placeholder text left in the UI.

## Do NOT commit

Report the file list, the test output, and anything you had to deviate from.
