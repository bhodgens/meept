package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// Shell focus cycle (chat view): three stops, walked with Tab and Shift+Tab:
//
//	message input -> chat viewport -> session column -> message input
//
// While the session column holds focus (AppFocus == FocusColumn) the
// up/down arrows (and j/k) move the selection and load that session, Enter
// returns to the input, and Esc returns to the input. Every other key is
// swallowed there so typing never leaks into the chat while browsing.

// enterColumnFocus gives keyboard focus to the session column.
func (a *App) enterColumnFocus() {
	a.appFocus = FocusColumn
	a.columnModel().SetFocused(true)
	a.chat.SetFocus(models.FocusViewport)
}

// focusChatInput returns focus to the chat message input.
func (a *App) focusChatInput() {
	a.appFocus = FocusChat
	a.columnModel().SetFocused(false)
	a.chat.SetFocus(models.FocusInput)
}

// cycleShellFocus moves focus one stop around the three chat-view elements.
// back reverses the direction (Shift+Tab).
func (a *App) cycleShellFocus(back bool) tea.Cmd {
	if a.appFocus == FocusColumn {
		if back {
			a.appFocus = FocusChat
			a.columnModel().SetFocused(false)
			a.chat.SetFocus(models.FocusViewport)
			return nil
		}
		a.focusChatInput()
		return nil
	}
	atInput := a.chat.Focused() == models.FocusInput
	switch {
	case !back && atInput:
		a.chat.SetFocus(models.FocusViewport)
	case !back && !atInput:
		a.enterColumnFocus()
	case back && atInput:
		a.enterColumnFocus()
	default: // back && viewport
		a.chat.SetFocus(models.FocusInput)
	}
	return nil
}

// handleColumnFocusKey answers every key while the session column holds
// focus. It always reports handled so nothing falls through to the chat.
func (a *App) handleColumnFocusKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	col := a.columnModel()
	switch msg.String() {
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
			a.focusChatInput()
			return a.switchToColumnSession(sess), true
		}
	case KeyTab:
		return a.cycleShellFocus(false), true
	case "shift+tab":
		return a.cycleShellFocus(true), true
	case KeyEsc:
		a.focusChatInput()
	}
	return nil, true
}

// switchToColumnSession returns the command that loads a session the column
// already holds (no RPC) and switches to the chat view.
func (a *App) switchToColumnSession(sess types.Session) tea.Cmd {
	return sessionSwitchCmd(sess)
}
