# Shell paint - surfaces, divider rule, surface-coloured header, goldens

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** internal/tui/styles.go, app.go (header + region composition + panel rule), panel.go, goldens at 132x43/96x30/80x24
- **Dependencies:** 04-retire-sessions-view
- **Estimated Context:** 35K
- **Budget:** wall 30m | tool calls 110 | thinking tier full
- **Budget exceptions:** golden regen `go test ./internal/tui/ -run TestGolden -update-golden` (~30s)
- **Concurrency Group:** G5

## Goal

Paint the shell per C4 and the 05 sketch: rail and panel filled with `surface`; column and main on `background`; a 1-cell `border` rule at the panel's left edge; a full-width `border` bottom rule on the column and main header rows; header line on `surface` with brand in `primary`, crumb `muted`, chips coloured — no orange banner.

## Context

TUI colours come from `Current()` roles only. `styles.go` derives styles from those roles (`deriveStyles`). The old `HeaderBar` style is `Background(ColorPrimary)` and must stop being used by `renderHeader`. Goldens strip ANSI, so colour is pinned by `shell_paint_test.go` while goldens pin the geometry/text.

## Verified Anchors

- internal/tui/styles.go:121-300 deriveStyles; :226-250 rail/panel styles
- internal/tui/app.go:3643-3716 renderHeader + HeaderBar use; :3540-3570 region compose; :3729 fitRegion
- internal/tui/panel.go:71-102 panelView + panelHeader
- internal/tui/rail.go:54-74 railView
- internal/tui/golden_test.go:60 ansi.Strip
- internal/tui/layout_shell_test.go:36 132x43 widths

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Styles fields: RailActive, RailInactive, RailRule, ColumnHeader, PanelRule, HeaderLine; renderHeader returns a surface-filled line
```

### What This Leaf Consumes

master.md C3, C4; 04 output

## Tasks

| T1 | Add the paint styles from roles | Modify: internal/tui/styles.go | `go test ./internal/tui/ -run TestShellPaint` | PASS | Given deriveStyles; When inspected; Then RailInactive bg = Surface, HeaderLine bg = Surface fg = TextPrimary, PanelRule fg = Border |
| T2 | Paint regions and rules | Modify: internal/tui/rail.go, internal/tui/panel.go, internal/tui/app.go | `go test ./internal/tui/ -run 'TestShellPaint|TestTUILayoutColumns'` | PASS | Given 132x43; When View; Then rail lines carry surface bg, panel first cell is border `│`, column header bottom is `─` |
| T3 | Replace the orange header bar | Modify: internal/tui/app.go renderHeader | `go test ./internal/tui/ -run TestShellPaint` | PASS | Given header on; When rendered; Then brand `meept` primary on surface, no primary background |
| T4 | Regenerate and review goldens at three sizes | Modify: internal/tui/testdata/golden/*; Create: internal/tui/testdata/golden/shell_132x43.txt etc. | `go test ./internal/tui/ -run 'TestGolden' -count=1` | PASS | Given fixtures; When compared; Then match; each new golden read and checked for the C4 picture |

## Self-Verification Checklist

- [ ] `go test ./internal/tui/ -count=1` passes
- [ ] Shell paint gate test green
- [ ] Three full-shell goldens exist and were read by the implementer
- [ ] No literal hex in internal/tui
- [ ] No primary background anywhere except selection markers

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Colours come from Current() roles
- [ ] Layout widths unchanged
- [ ] Goldens show 6-row rail + session column + header + panel + status

Output: APPROVED or specific gaps with file + line references.

