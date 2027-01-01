package tui

// Left/Right pane-tab navigation (audit 2026-12-31-tui-ux-A A-07/A-10, D-12
// session chrome): viewport Left/Right cycles the rail sections with wrap,
// panel Left/Right steps the section's panel tabs, tasks/kanban move off the
// arrows to h/l, the three session-switch paths re-key pending changes, and
// session identity stays out of non-chat section chrome.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// TestViewportLeftRightCyclesRailSections pins Left/Right in the viewport
// walking the six rail sections in order with wrap, through setView (panel
// tab reset).
func TestViewportLeftRightCyclesRailSections(t *testing.T) {
	app := shellFocusApp(t)
	app.setShellFocus(stopViewport)

	right := tea.KeyPressMsg{Code: tea.KeyRight}
	left := tea.KeyPressMsg{Code: tea.KeyLeft}

	for _, want := range []ViewType{ViewPlans, ViewTasks, ViewAgents, ViewOverwatch, ViewQueue, ViewChat} {
		_, _ = app.Update(right)
		if app.currentView != want {
			t.Fatalf("right from previous section: view = %v, want %v", app.currentView, want)
		}
		if app.appFocus != FocusChat {
			t.Fatalf("section cycle left focus off the main pane: appFocus = %v", app.appFocus)
		}
	}
	// Left wraps chat -> queue.
	_, _ = app.Update(left)
	if app.currentView != ViewQueue {
		t.Fatalf("left from chat: view = %v, want queue (wrap)", app.currentView)
	}
	// And walks back in reverse order.
	for _, want := range []ViewType{ViewOverwatch, ViewAgents, ViewTasks, ViewPlans, ViewChat} {
		_, _ = app.Update(left)
		if app.currentView != want {
			t.Fatalf("left: view = %v, want %v", app.currentView, want)
		}
	}
}

// TestViewportLeftRightGuards pins the keys are NOT section tabs in the chat
// composer or in a view whose sub-input owns text entry.
func TestViewportLeftRightGuards(t *testing.T) {
	right := tea.KeyPressMsg{Code: tea.KeyRight}

	t.Run("chat composer keeps caret keys", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setShellFocus(stopInput)
		_, _ = app.Update(right)
		if app.currentView != ViewChat {
			t.Fatalf("right in the chat input switched view to %v, want ViewChat", app.currentView)
		}
	})

	t.Run("search query keeps keys", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setView(ViewSearch)
		app.setShellFocus(stopViewport)
		_, _ = app.Update(right)
		if app.currentView != ViewSearch {
			t.Fatalf("right in search view switched view to %v, want ViewSearch", app.currentView)
		}
	})

	t.Run("memory search input keeps keys until list focus", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setView(ViewMemory)
		app.setShellFocus(stopViewport)
		_, _ = app.Update(right)
		if app.currentView != ViewMemory {
			t.Fatalf("right with memory search focused switched view to %v, want ViewMemory", app.currentView)
		}
		// "]" toggles memory focus to the list; now Left/Right cycle sections.
		app.memory.Update(tea.KeyPressMsg{Code: ']', Text: "]"})
		_, _ = app.Update(right)
		if app.currentView == ViewMemory {
			t.Fatalf("right with memory list focused did not cycle sections")
		}
	})
}

// TestPanelLeftRightStepsTabs pins Left/Right (and h/l) cycling the current
// section's panel tabs with wrap and resetting changes interaction.
func TestPanelLeftRightStepsTabs(t *testing.T) {
	app := shellFocusApp(t)
	app.setShellFocus(stopPanel)
	right := tea.KeyPressMsg{Code: tea.KeyRight}
	left := tea.KeyPressMsg{Code: tea.KeyLeft}

	tabName := func() string {
		tab, ok := app.activePanelTab()
		if !ok {
			t.Fatalf("no active panel tab on %v", app.currentView)
		}
		return panelTabLabel(tab)
	}
	if got := tabName(); got != "session" {
		t.Fatalf("initial chat panel tab = %q, want session", got)
	}
	_, _ = app.Update(right)
	if got := tabName(); got != "tools" {
		t.Fatalf("right: panel tab = %q, want tools", got)
	}
	_, _ = app.Update(right)
	if got := tabName(); got != "changes" {
		t.Fatalf("right: panel tab = %q, want changes", got)
	}
	_, _ = app.Update(right)
	if got := tabName(); got != "session" {
		t.Fatalf("right wrap: panel tab = %q, want session", got)
	}
	_, _ = app.Update(left)
	if got := tabName(); got != "changes" {
		t.Fatalf("left wrap: panel tab = %q, want changes", got)
	}
	// h/l aliases.
	_, _ = app.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	if got := tabName(); got != "tools" {
		t.Fatalf("h: panel tab = %q, want tools", got)
	}
	_, _ = app.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if got := tabName(); got != "changes" {
		t.Fatalf("l: panel tab = %q, want changes", got)
	}
}

// TestKanbanMovesOnHLNotArrows pins the freed keys: the kanban board moves
// cards on h/l only, never on Left/Right.
func TestKanbanMovesOnHLNotArrows(t *testing.T) {
	f := newFakeKanbanRPC()
	seedBoard(f)
	p := buildPanel(t, f)

	before := len(f.recordedCalls())
	_ = p.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	_ = p.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if got := len(f.recordedCalls()); got != before {
		t.Fatalf("Left/Right on the kanban board issued %d RPC calls, want 0 (h/l only)", got-before)
	}

	drain(t, p, p.Update(kp('l')))
	if _, ok := f.lastCall("kanban.card.move"); !ok {
		t.Fatal("l did not issue kanban.card.move")
	}
}

// TestViewportHintsAdvertiseArrows pins the discoverability hints:
// "←/→ section" on the viewport, "←/→ tab" on the panel and column.
func TestViewportHintsAdvertiseArrows(t *testing.T) {
	hasHint := func(app *App, want string) bool {
		for _, a := range app.getQuickActions() {
			if strings.Contains(ansi.Strip(a), want) {
				return true
			}
		}
		return false
	}

	app := shellFocusApp(t)
	app.setShellFocus(stopViewport)
	if !hasHint(app, "←/→ section") {
		t.Errorf("chat viewport hints missing '←/→ section': %v", app.getQuickActions())
	}
	app.setShellFocus(stopPanel)
	if !hasHint(app, "←/→ tab") {
		t.Errorf("panel hints missing '←/→ tab': %v", app.getQuickActions())
	}
	app.setShellFocus(stopColumn)
	if !hasHint(app, "←/→ tab") {
		t.Errorf("column hints missing '←/→ tab': %v", app.getQuickActions())
	}
}

// TestSessionSwitchPathsSyncPendingChanges pins that the three session-switch
// paths that bypass SessionLoadedMsg re-key/clear the pending changes list.
func TestSessionSwitchPathsSyncPendingChanges(t *testing.T) {
	seed := func() *App {
		app := createTestApp()
		app.sessionMgr = sharedclient.NewSessionManager(nil, "default")
		app.currentSession = &types.Session{ID: "sess-old", Name: "old"}
		app.panel.ChangesSessionID = "sess-old"
		app.pendingChanges = []PendingChange{{ID: "chg-1", FilePath: "a.txt"}}
		app.pendingChangesCount = 1
		return app
	}
	check := func(t *testing.T, app *App, wantID string) {
		t.Helper()
		if app.panel.ChangesSessionID != wantID {
			t.Errorf("ChangesSessionID = %q, want %q", app.panel.ChangesSessionID, wantID)
		}
		if len(app.pendingChanges) != 0 || app.pendingChangesCount != 0 {
			t.Errorf("stale pending changes survived the switch: %d (%d)", len(app.pendingChanges), app.pendingChangesCount)
		}
	}

	t.Run("SessionSwitchMsg", func(t *testing.T) {
		app := seed()
		app.Update(SessionSwitchMsg{Session: &types.Session{ID: "sess-new", Name: "new"}})
		check(t, app, "sess-new")
	})

	t.Run("SessionSwitchToChatMsg", func(t *testing.T) {
		app := seed()
		app.Update(models.SessionSwitchToChatMsg{Session: &types.Session{ID: "sess-new", Name: "new"}})
		check(t, app, "sess-new")
	})

	t.Run("fuzzy finder select", func(t *testing.T) {
		app := seed()
		app.fuzzyFinder = NewFuzzyFinderModal(app.styles, app.rpc)
		app.fuzzyFinder.SetSessions([]types.Session{{ID: "sess-new", Name: "new"}})
		app.fuzzyFinder.Show()
		app.activeModal = ModalFuzzyFinder
		app.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		check(t, app, "sess-new")
	})
}

// TestSessionChromeHiddenOffChat pins D-12: the header session crumb and the
// branch status chip render only on the chat/sessions section.
func TestSessionChromeHiddenOffChat(t *testing.T) {
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 43})
	leaf := int64(7)
	app.branchesEnabled = true
	app.currentSession = &types.Session{ID: "sess-1", Name: "alpha session", LeafMessageID: &leaf}

	header := ansi.Strip(app.renderHeader())
	if !strings.Contains(header, "alpha session") {
		t.Fatalf("chat header missing session crumb: %q", header)
	}
	chips := ansi.Strip(strings.Join(app.statusChips(), " │ "))
	if !strings.Contains(chips, "branch: alpha session") {
		t.Fatalf("chat chips missing branch chip: %q", chips)
	}

	app.currentView = ViewTasks
	header = ansi.Strip(app.renderHeader())
	if strings.Contains(header, "alpha session") {
		t.Errorf("session crumb leaked into the tasks header: %q", header)
	}
	chips = ansi.Strip(strings.Join(app.statusChips(), " │ "))
	if strings.Contains(chips, "branch:") || strings.Contains(chips, "alpha session") {
		t.Errorf("session identity leaked into the tasks chips: %q", chips)
	}
}
