# Leaf 05-01 — TUI shell layout

## DISPATCH INSTRUCTION

Implementer: add the section rail, move the session column to the left, add the
context panel on the right, and rebuild the status line as three zones.
Do NOT commit. Do NOT run `git add`.

Parent: `orchestrator.md` (branch 05)
Scope: `internal/tui/app.go` (layout math and View composition),
`internal/tui/styles.go` (zone styles).
Dependencies: `00T-tui-gate.md` validated.
Estimated context: 60K.

## Goal

Make the TUI render the same four-region shell as the GUI, using terminal cells.

## Meta

- Parent: `orchestrator.md` (branch 05)
- Scope: `app.go`, `styles.go`, and the golden fixtures they affect.
- Dependencies: TUI gate validated.
- Estimated context: 60K.

**Budget:** 30 min wall | 120 tool calls | thinking tier: full | gate exception:
golden regeneration ~20 s.

## Tasks

### 1. Column math (TUI-C1)

Replace the two-value width calc at `internal/tui/app.go:986-995` with a helper
that returns all four widths for a given width/height:

```go
type shellCols struct{ rail, column, panel int }
func shellColumns(width int, mode LayoutMode) ShellColumns
```

Rules: rail 4 (0 when width < 90), column per the existing 25 / `min(30%,35)`
formula (0 when width < 90), panel 34 (0 when width < 120), main gets the rest
and must never go below 40 cells.

### 2. View composition

At `internal/tui/app.go:3476` the code joins `mainView` then `sidebarView`.
Change to a four-way join in this order: rail, sidebar, main, panel. Add a
`railView` and a `panelView`.

### 3. Rail

New `internal/tui/rail.go`:

- Seven rows, one per section, each `"<key> <glyph>"` in 4 cells, where `<key>`
  is read from `clientConfig.Keybindings.CommandPalette` (never a literal).
- Active section: `primary` foreground plus a left marker cell; inactive:
  `textMuted`.
- Clickable with the mouse (the app already sets `MouseModeAllMotion`).
- Hidden entirely under 90 columns.

### 4. Context panel

New `internal/tui/panel.go` with three tabs (plan, tools, changes) sharing one
header row. Body scrolls. Toggled by `ctrl+\`. Under 120 columns it is hidden
and the toggle is a no-op with a status-line message saying so.

### 5. Status zones

Rewrite `renderStatusBar` (`internal/tui/app.go:3698`) into three explicit zones:

- left: state dot and `idle|working · turn N`
- middle: contextual key hint (this is the zone that truncates first)
- right: chips `verbosity`, `acp`, `branch`, `N changes`

Keep every field the current bar shows. Order the truncation so chips are never
cut. Do not use the `info` role.

### 6. Goldens

Regenerate `internal/tui/testdata/*status_bar*` and any view golden whose shape
changed. Review each regenerated file by reading it; do not blind-accept.

## Interface Contract

```go
type ShellColumns struct{ Rail, Column, Panel int }
func shellColumns(width int) ShellColumns
```

Section identity comes from `GuiSection` order in the shared contract (TUI-C2);
this leaf renders the rail but does not change key handling (leaf 02 does).

## Self-Verification Checklist

- [ ] `go build ./...` clean.
- [ ] `go test ./internal/tui/... -count=1` green, including `TestTUILayoutColumns`
      and `TestTUIStatusZones`.
- [ ] Rendering at 132x43, 96x30, 80x24 produces the widths in TUI-C1.
- [ ] Main pane never narrower than 40 cells at any tested size.
- [ ] No `info` role; no literal hex.
- [ ] Goldens reviewed individually.

## Review Checklist

- [ ] Column is left of main; panel is right of main.
- [ ] Rail keys come from config, not hard-coded strings; a custom binding test passes.
- [ ] Panel toggle leaves rail and column widths untouched.
- [ ] Status chips never truncate before the hint.
- [ ] Golden diffs are explained one by one in the report.

## Do NOT commit
