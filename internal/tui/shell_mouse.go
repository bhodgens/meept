package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/bhodgens/meept/internal/tui/models"
)

// Shell mouse routing (TUI-C1): the rail and the context panel are app-level
// chrome, not part of any view, so the app answers clicks that land on them
// before the active view's own mouse handling runs. Everything else keeps
// flowing to the view (chat selection, drag-to-copy, modal overlays).
//
// Coordinates are terminal cells with (0,0) at the top-left of the screen, so
// the rail occupies x in [0, ShellColumns.Rail) and the panel the last
// ShellColumns.Panel cells of the row.

// handleShellMouse handles a mouse event that belongs to the shell chrome and
// reports whether it did. Unhandled events must reach the view.
func (a *App) handleShellMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	click, isClick := msg.(tea.MouseClickMsg)
	if !isClick {
		return nil, false
	}

	// Any click outside the context panel releases panel focus (D-02/A-04),
	// so j/k and the changes keys never stay bound to a pane the operator
	// is no longer looking at.
	panelWidth := a.panelWidth()
	inPanel := panelWidth > 0 && click.X >= a.width-panelWidth
	if !inPanel {
		a.panel.Focused = false
	}

	if click.Button != tea.MouseLeft {
		return nil, false
	}

	// The header (when shown) occupies the first row; shell rows start
	// immediately below it, matching View()'s composition order.
	row := click.Y
	if a.clientConfig != nil && a.clientConfig.Rendering.ShowHeader {
		row--
	}

	// A click outside the column while it holds focus hands focus back to
	// the chat view (the column itself re-takes focus just below).
	inColumn := a.cols.Rail > 0 && a.columnWidth > 0 && click.X >= a.cols.Rail && click.X < a.cols.Rail+a.columnWidth
	if a.appFocus == FocusColumn && !inColumn {
		a.appFocus = FocusChat
		a.columnModel().SetFocused(false)
	}

	// Rail: one row per section, in railSections order.
	if a.cols.Rail > 0 && click.X < a.cols.Rail {
		if section, ok := railHitSection(railSections(a.clientConfig), row); ok {
			return a.setView(section.View), true
		}
		return nil, false
	}

	// Session column: a click selects the session row under the cursor.
	// The column starts immediately after the rail and is columnWidth
	// cells wide, matching View()'s composition.
	if inColumn {
		a.enterColumnFocus()
		a.chat.SetFocus(models.FocusViewport)
		return a.columnModel().HandleClick(click.X-a.cols.Rail, row), true
	}

	// Panel: the header row selects a tab (and takes panel focus so j/k and
	// the changes keys follow the click — A-05); anywhere else in the column
	// takes scroll focus so j/k scroll the panel body instead of the main
	// view.
	if !inPanel {
		return nil, false
	}
	panelX := click.X - (a.width - panelWidth)
	if row == 0 {
		if tab, ok := a.panelTabAt(panelX); ok {
			a.selectPanelTab(tab)
			a.panel.Focused = true
			return nil, true
		}
		return nil, true
	}
	if row > 0 {
		a.panel.Focused = true
	}
	return nil, true
}
