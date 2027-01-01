package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// Shell focus cycle (audit 2026-12-31-tui-ux-A A-02/A-09/A-15).
//
// The shell renders four focusable stops, walked with Tab and Shift+Tab:
//
//	input -> viewport -> session column -> context panel -> input
//
// "input" is the chat message composer and only exists in the chat view, so
// non-chat views cycle viewport -> column -> panel -> viewport. A stop the
// shell does not render is skipped:
//
//	column  skipped when cols.Column == 0  (<90 cols, 80x24: input <-> viewport)
//	panel   skipped when panelViewWidth() == 0 (hidden, <120 cols, or a
//	        section with no panel such as ViewSearch)
//	input   skipped outside ViewChat
//
// One focus owner: setShellFocus syncs all three stores together — appFocus
// (FocusChat / FocusColumn / FocusPanel), the session column's focused flag,
// the panel's focused flag and chat.SetFocus — so exactly one pane owns the
// keys and printable keys can never leak into the composer while a chrome
// pane is focused (returning to the input is the one place chat.SetFocus is
// FocusInput).

// shellStop is one stop of the Tab cycle, in cycle order.
type shellStop int

const (
	stopInput shellStop = iota
	stopViewport
	stopColumn
	stopPanel
)

// shellStops returns the visible stops in cycle order for the current view
// and shell geometry.
func (a *App) shellStops() []shellStop {
	stops := make([]shellStop, 0, 4)
	if a.currentView == ViewChat {
		stops = append(stops, stopInput)
	}
	stops = append(stops, stopViewport)
	if a.cols.Column > 0 {
		stops = append(stops, stopColumn)
	}
	if a.panelViewWidth() > 0 {
		stops = append(stops, stopPanel)
	}
	return stops
}

// currentShellStop reports which stop currently owns the keys, derived from
// the three focus stores rather than trusting appFocus alone (mouse clicks in
// shell_mouse.go and ctrl+d in panel.go set the stores directly).
func (a *App) currentShellStop() shellStop {
	if a.panelHoldsFocus() {
		return stopPanel
	}
	if a.columnHoldsFocus() {
		return stopColumn
	}
	if a.currentView == ViewChat && a.chat != nil && a.chat.Focused() == models.FocusInput {
		return stopInput
	}
	return stopViewport
}

// panelHoldsFocus reports whether the context panel is the key owner: it is
// focused and actually rendered. A panel that is hidden or squeezed out never
// owns keys.
func (a *App) panelHoldsFocus() bool {
	return a.panel.Focused && a.panelViewWidth() > 0
}

// columnHoldsFocus reports whether the session column is the key owner.
func (a *App) columnHoldsFocus() bool {
	return a.appFocus == FocusColumn
}

// shellPaneFocused reports whether a chrome pane (column or panel) owns the
// keys instead of the active view.
func (a *App) shellPaneFocused() bool {
	return a.panelHoldsFocus() || a.columnHoldsFocus()
}

// isShellModifierChord reports whether the key is a ctrl+ / alt+ chord. A
// focused pane swallows plain keys; modifier chords are app-level commands
// (ctrl+x palette, ctrl+c quit, ctrl+d changes, ctrl+\ panel) and fall
// through.
func isShellModifierChord(msg tea.KeyPressMsg) bool {
	return msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0
}

// normalizeShellFocus keeps appFocus agreeing with the pane stores before a
// key is dispatched. Shell mouse clicks and ctrl+d flip panel.Focused without
// touching appFocus, and a panel/column that lost focus must never leave
// appFocus pointing at a pane that no longer owns keys.
func (a *App) normalizeShellFocus() {
	if a.panelHoldsFocus() {
		if a.appFocus != FocusPanel {
			a.appFocus = FocusPanel
			a.columnModel().SetFocused(false)
			if a.chat != nil {
				a.chat.SetFocus(models.FocusViewport)
			}
		}
		return
	}
	if a.appFocus == FocusPanel {
		// Panel released itself (ctrl+\ hide, panel Esc cascade, section
		// change): drop back to the viewport, never the composer.
		a.appFocus = FocusChat
		if a.chat != nil {
			a.chat.SetFocus(models.FocusViewport)
		}
	}
	if a.appFocus == FocusColumn && a.cols.Column == 0 {
		// Column is not rendered at this width: never leave focus on an
		// invisible pane.
		a.appFocus = FocusChat
		a.columnModel().SetFocused(false)
		if a.chat != nil {
			a.chat.SetFocus(models.FocusViewport)
		}
	}
}

// setShellFocus makes stop the one focus owner, clearing every other pane.
func (a *App) setShellFocus(stop shellStop) {
	// Clear both chrome panes first so exactly one stop holds the keys.
	a.columnModel().SetFocused(false)
	if a.panel.Focused {
		a.panel.Focused = false
		a.resetChangesInteraction()
	}
	a.appFocus = FocusChat
	switch stop {
	case stopInput:
		if a.chat != nil {
			a.chat.SetFocus(models.FocusInput)
		}
	case stopViewport:
		if a.chat != nil {
			a.chat.SetFocus(models.FocusViewport)
		}
	case stopColumn:
		a.appFocus = FocusColumn
		a.columnModel().SetFocused(true)
		if a.chat != nil {
			a.chat.SetFocus(models.FocusViewport)
		}
	case stopPanel:
		a.appFocus = FocusPanel
		a.panel.Focused = true
		if a.chat != nil {
			a.chat.SetFocus(models.FocusViewport)
		}
	}
}

// enterColumnFocus gives keyboard focus to the session column. A column the
// shell does not render cannot take focus (A-09).
func (a *App) enterColumnFocus() {
	if a.cols.Column == 0 {
		return
	}
	a.setShellFocus(stopColumn)
}

// releaseColumnFocus returns focus to the column's parent context: the
// viewport. The cycle order is input -> viewport -> column -> panel, so the
// column's parent is the viewport in every view. Esc must only close the
// current context (the focused column) and must never jump into the composer
// unless the composer is explicitly the parent (A-02).
func (a *App) releaseColumnFocus() {
	a.setShellFocus(stopViewport)
}

// cycleShellFocus moves focus one visible stop around the shell. back
// reverses the direction (Shift+Tab).
func (a *App) cycleShellFocus(back bool) tea.Cmd {
	stops := a.shellStops()
	if len(stops) == 0 {
		return nil
	}
	cur := a.currentShellStop()
	idx := 0
	for i, s := range stops {
		if s == cur {
			idx = i
			break
		}
	}
	step := 1
	if back {
		step = -1
	}
	next := stops[((idx+step)%len(stops)+len(stops))%len(stops)]
	a.setShellFocus(next)
	// The slash popup belongs to the composer input; leaving the input
	// stop closes it (A-05) so Shift+Tab cannot leave the popup open over
	// another pane.
	if next != stopInput && a.slashAutocomplete != nil {
		a.slashAutocomplete.Hide()
	}
	return nil
}

// handleColumnFocusKey answers every key while the session column holds
// focus.
//
// Left/Right (and h/l) cycle the column's lane tabs (sessions <-> collections,
// with wrap) and the configured lane key (`c` by default) toggles them too;
// entering the collections lane arms its one lazy fetch. In the sessions lane
// up/down (and j/k) move the selection and load that session, Enter returns
// to the parent context and loads it. In the collections lane up/down move the
// collection cursor and Enter makes the selected collection the active filter
// (returning to the sessions lane filtered to its member ids) — Enter on the
// active collection again clears the filter.
//
// Every other plain key is swallowed there so typing never leaks into the
// chat while browsing; ctrl+/alt+ chords report handled=false so the global
// handlers keep working. Tab/Shift+Tab and Esc are dispatched before this
// router.
func (a *App) handleColumnFocusKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	col := a.columnModel()
	key := msg.String()
	// The configured lane key is matched first (A-06): a lane key that
	// collides with a direction key still toggles the lane instead of being
	// shadowed by the direction cases below. Reserved app keys (tab,
	// shift+tab, esc) are rejected when the column is constructed.
	if key == col.LaneKey() {
		return col.ToggleLane(), true
	}
	switch key {
	case KeyLeft, "h":
		return col.CycleLane(-1), true
	case KeyRight, "l":
		return col.CycleLane(1), true
	}
	if col.lane == columnLaneCollections {
		switch key {
		case KeyUp, "k":
			col.MoveCollectionSelection(-1)
			return nil, true
		case KeyDown, "j":
			col.MoveCollectionSelection(1)
			return nil, true
		case KeyEnter:
			if c, ok := col.SelectedCollection(); ok {
				id := c.ID
				if col.ActiveCollectionID() == id {
					id = ""
				}
				col.PickCollection(id)
				if a.sessions != nil {
					a.sessions.SetActiveCollection(id)
				}
				a.syncColumnCollections()
			}
			return nil, true
		}
	} else {
		switch key {
		case KeyUp, "k":
			if sess, ok := col.MoveSelection(-1); ok {
				return a.switchToColumnSession(sess), true
			}
		case KeyDown, "j":
			if sess, ok := col.MoveSelection(1); ok {
				return a.switchToColumnSession(sess), true
			}
		case KeyEnter:
			if sess, ok := col.SelectedSession(); ok {
				a.releaseColumnFocus()
				return a.switchToColumnSession(sess), true
			}
		}
	}
	if isShellModifierChord(msg) {
		return nil, false
	}
	return nil, true
}

// switchToColumnSession returns the command that loads a session the column
// already holds (no RPC) and switches to the chat view.
func (a *App) switchToColumnSession(sess types.Session) tea.Cmd {
	return sessionSwitchCmd(sess)
}
