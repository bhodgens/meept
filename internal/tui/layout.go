package tui

// Shell geometry in terminal cells (plans/20261219-gui-rail-shell,
// 05-tui/orchestrator.md, contract TUI-C1).
//
// The shell is four horizontal regions that tile the terminal width exactly:
//
//	rail | session column | main | context panel
//
//	sizes:       132x43        96x30          80x24
//	rail            4            4              0
//	column         35           25              0
//	panel          34            0              0
//	main           59           67             80
//
// The rail and the session column appear at 90 columns and up; the context
// panel appears at 120 and up. Main takes the remainder and never drops below
// shellMainMinWidth.

const (
	// shellRailWidth is the numbered-section rail's width in cells: one
	// marker cell plus "<key> <glyph>".
	shellRailWidth = 4
	// shellPanelWidth is the context panel's width in cells.
	shellPanelWidth = 34
	// shellColumnMin is the session column's standard-mode width.
	shellColumnMin = 25
	// shellColumnCap caps the wide-mode column: min(30% of width, 35).
	shellColumnCap = 35
	// shellRailMinWidth is the narrowest terminal that still shows the rail
	// and the session column.
	shellRailMinWidth = 90
	// shellPanelMinWidth is the narrowest terminal that still shows the
	// context panel.
	shellPanelMinWidth = 120
	// shellMainMinWidth is the floor for the main pane.
	shellMainMinWidth = 40
)

// ShellColumns holds the three fixed shell regions for a terminal width. The
// main pane is what is left over after the regions that are actually rendered,
// which is why app.go subtracts the EFFECTIVE sidebar width and the EFFECTIVE
// panel width rather than Column and Panel: a hidden region does not consume
// cells. A convenience main(width) method lived here and was removed because it
// ignored that distinction and would have under-sized main whenever the sidebar
// was hidden (staticcheck U1000 flagged it as unused; the invariant it encoded
// was wrong, not merely redundant).
type ShellColumns struct {
	Rail   int
	Column int
	Panel  int
}

// shellColumns returns the shell region widths for a terminal width (TUI-C1).
//
// The width guard is deliberate rather than defensive noise: the regions must
// tile the width exactly, so a terminal too narrow to give main its floor has
// to give a region up instead of overflowing the line.
func shellColumns(width int) ShellColumns {
	var cols ShellColumns
	if width < shellRailMinWidth {
		return cols // compact: rail and column hidden, main takes everything
	}

	cols.Rail = shellRailWidth
	if width < shellPanelMinWidth {
		cols.Column = shellColumnMin
		return cols
	}

	cols.Column = max(min(width*30/100, shellColumnCap), shellColumnMin)
	cols.Panel = shellPanelWidth

	// main keeps its floor; a region gives way only if it would starve it.
	for width-cols.Rail-cols.Column-cols.Panel < shellMainMinWidth {
		switch {
		case cols.Panel > 0:
			cols.Panel = 0
		case cols.Column > 0:
			cols.Column = 0
		case cols.Rail > 0:
			cols.Rail = 0
		default:
			return cols
		}
	}
	return cols
}

