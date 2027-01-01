package tui

import (
	tea "charm.land/bubbletea/v2"
)

// Esc context rule (audit 2026-12-31-tui-ux-A A-01/A-12/A-14).
//
// Esc only ever closes the CURRENT context. It never reverts to the chat
// input/sessions area unless that is explicitly the parent context:
//
//	(a) the context panel holds focus -> the changes-tab cascade inside
//	    handlePanelKey runs first (clear an armed option, leave the per-file
//	    list), then panel focus is released to the viewport;
//	(b) the session column holds focus -> released to its parent (the chat
//	    input in the chat view, the viewport in every other view);
//	(c) otherwise the active view's own Esc cascade runs exactly once and its
//	    consumed result is honoured. Only a view with an explicit parent is
//	    left: ViewSearch -> ViewChat. Every other view with nothing to close
//	    stays where it is.
//
// Chat delegates to chat.HandleEscape, whose cascade closes the find bar and
// the slash popup before the recording/transcribing/selection/history/
// viewport->input/input-clear chain.

// escParent returns the view Esc backs out to when the active view's own Esc
// handler reports nothing consumed. ViewSearch is the ONLY entry: it is the
// one view opened from chat. Every other view stays put.
func (a *App) escParent() (ViewType, bool) {
	if a.currentView == ViewSearch {
		return ViewChat, true
	}
	return a.currentView, false
}

// handleEsc answers the Esc key per the context-only rule above.
func (a *App) handleEsc() tea.Cmd {
	// (a) Context panel: the changes-tab cascade is the innermost context.
	if a.panelHoldsFocus() {
		cmd, _ := a.handlePanelKey(KeyEsc)
		if a.panelHoldsFocus() {
			// The cascade consumed this Esc (e.g. it cleared an armed
			// option or stepped back out of the per-file list).
			return cmd
		}
		// Panel released: land on the viewport, never the composer.
		a.setShellFocus(stopViewport)
		return cmd
	}

	// (b) Session column: release to its parent context.
	if a.columnHoldsFocus() {
		a.releaseColumnFocus()
		return nil
	}

	// (c) Active view's own Esc cascade, run exactly once.
	switch a.currentView {
	case ViewChat:
		// The slash popup is app-owned and is the innermost chat context:
		// Esc hides it and nothing else (A-12).
		if a.slashAutocomplete != nil && a.slashAutocomplete.IsVisible() {
			a.slashAutocomplete.Hide()
			return nil
		}
		if a.chat != nil {
			return a.chat.HandleEscape()
		}
		return nil
	case ViewTasks:
		if a.tasks != nil {
			if cmd, consumed := a.tasks.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewPlans:
		if a.plans != nil {
			if cmd, consumed := a.plans.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewMemory:
		if a.memory != nil {
			if cmd, consumed := a.memory.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewQueue:
		if a.queue != nil {
			if cmd, consumed := a.queue.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewSearch:
		if a.search != nil {
			if cmd, consumed := a.search.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewActivity:
		if a.activity != nil {
			if cmd, consumed := a.activity.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewAgents:
		if a.agents != nil {
			if cmd, consumed := a.agents.HandleEscape(); consumed {
				return cmd
			}
		}
	case ViewKanban:
		if a.kanban != nil {
			if cmd, consumed := a.kanban.HandleEscape(); consumed {
				return cmd
			}
		}
	}

	// Nothing closed: only an explicit parent is entered (ViewSearch ->
	// ViewChat). Every other view stays on the current section.
	if parent, ok := a.escParent(); ok {
		return a.setView(parent)
	}
	return nil
}
