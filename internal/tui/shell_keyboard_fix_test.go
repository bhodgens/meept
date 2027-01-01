package tui

// shell_keyboard_fix_test.go — regression tests for the 2026-12-31 keyboard
// review findings: overlay guards for viewport Left/Right (A-01), column Esc
// -> viewport (A-02, covered in esc_context_test.go), focus-store sync (A-04),
// slash popup on Shift+Tab (A-05), lane-key precedence/fallback (A-06),
// palette s/c idempotence + focus (C-01/C-02), empty configured key not
// hijacking Esc (C-03), wired find row (C-04), contextual panel tabs (D-01),
// panel-presence resize (D-02), clickable lane tabs (D-03), focus indicator
// (D-04), off-chat main header (D-07).

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/types"
)

func keyPressFor(s string) tea.KeyPressMsg {
	if s == "" {
		return tea.KeyPressMsg{}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

// flattenCmds expands a Batch command one level so a test can inspect the
// messages it would deliver. Non-batch commands are returned as-is.
func flattenCmds(cmd tea.Cmd) []tea.Cmd {
	if cmd == nil {
		return nil
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		return []tea.Cmd(batch)
	}
	return []tea.Cmd{cmd}
}

// TestViewportRightGuardedByOverlays pins A-01: Left/Right in the viewport
// must not switch rail sections while a view-level overlay or the chat find
// bar owns the keys.
func TestViewportRightGuardedByOverlays(t *testing.T) {
	right := tea.KeyPressMsg{Code: tea.KeyRight}

	t.Run("tasks help overlay", func(t *testing.T) {
		app := newEscApp(t)
		app.setView(ViewTasks)
		app.setShellFocus(stopViewport)
		app.Update(keyPressFor("?"))
		if !app.tasks.OverlayActive() {
			t.Fatal("premise: tasks help overlay did not open")
		}
		app.Update(right)
		if app.currentView != ViewTasks {
			t.Fatalf("right with tasks help open switched view to %v", app.currentView)
		}
	})

	t.Run("plans help overlay", func(t *testing.T) {
		app := newEscApp(t)
		app.setView(ViewPlans)
		app.setShellFocus(stopViewport)
		app.Update(keyPressFor("?"))
		if !app.plans.OverlayActive() {
			t.Fatal("premise: plans help overlay did not open")
		}
		app.Update(right)
		if app.currentView != ViewPlans {
			t.Fatalf("right with plans help open switched view to %v", app.currentView)
		}
	})

	t.Run("queue help overlay", func(t *testing.T) {
		app := newEscApp(t)
		app.setView(ViewQueue)
		app.setShellFocus(stopViewport)
		app.Update(keyPressFor("?"))
		if !app.queue.OverlayActive() {
			t.Fatal("premise: queue help overlay did not open")
		}
		app.Update(right)
		if app.currentView != ViewQueue {
			t.Fatalf("right with queue help open switched view to %v", app.currentView)
		}
	})

	t.Run("chat find bar", func(t *testing.T) {
		app := newEscApp(t)
		app.Update(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
		if !app.chat.FindBarVisible() {
			t.Fatal("premise: chat find bar did not open")
		}
		app.setShellFocus(stopViewport)
		app.Update(right)
		if app.currentView != ViewChat {
			t.Fatalf("right with find bar open switched view to %v", app.currentView)
		}
	})

	t.Run("agents sub-view", func(t *testing.T) {
		app := newEscApp(t)
		app.setView(ViewAgents)
		app.agents.setAgentsSubView(agentsViewDetail)
		if !app.agents.OverlayActive() {
			t.Fatal("premise: agents detail sub-view did not activate")
		}
		app.setShellFocus(stopViewport)
		app.Update(right)
		if app.currentView != ViewAgents {
			t.Fatalf("right in agents detail switched view to %v", app.currentView)
		}
	})

	t.Run("kanban detail", func(t *testing.T) {
		app := newEscApp(t)
		app.setView(ViewKanban)
		app.kanban.subView = kanbanViewDetail
		if !app.kanban.OverlayActive() {
			t.Fatal("premise: kanban detail did not activate")
		}
		app.setShellFocus(stopViewport)
		app.Update(right)
		if app.currentView != ViewKanban {
			t.Fatalf("right in kanban detail switched view to %v", app.currentView)
		}
	})
}

// TestPaletteCtrlXSIdempotentSessionsLane pins C-01: ctrl+x s must restore
// the sessions lane even when the column was left on collections.
func TestPaletteCtrlXSIdempotentSessionsLane(t *testing.T) {
	app := newEscApp(t)
	app.columnModel().ShowCollections()
	app.setView(ViewPlans)

	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()
	newModel, _ := app.Update(keyPressFor("s"))
	app = newModel.(*App)

	if app.currentView != ViewChat {
		t.Fatalf("ctrl+x s: view = %v, want ViewChat", app.currentView)
	}
	if lane := app.columnModel().Lane(); lane != "sessions" {
		t.Fatalf("ctrl+x s from collections lane: lane = %q, want sessions", lane)
	}
}

// TestPaletteCtrlXCFocusesColumn pins C-02: ctrl+x c lands on the collections
// lane AND hands the column the keys at a width where the column renders.
func TestPaletteCtrlXCFocusesColumn(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewPlans)

	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()
	newModel, _ := app.Update(keyPressFor("c"))
	app = newModel.(*App)

	if app.currentView != ViewChat {
		t.Fatalf("ctrl+x c: view = %v, want ViewChat", app.currentView)
	}
	if lane := app.columnModel().Lane(); lane != "collections" {
		t.Fatalf("ctrl+x c: lane = %q, want collections", lane)
	}
	if app.appFocus != FocusColumn || !app.columnModel().focused {
		t.Fatalf("ctrl+x c: appFocus=%v columnFocused=%v, want FocusColumn/true", app.appFocus, app.columnModel().focused)
	}
}

// TestPaletteEmptyKeyDoesNotHijackEsc pins C-03: an explicitly disabled
// palette key ("") must not match the empty action Modal.HandleKey returns on
// Esc and navigate on the close key.
func TestPaletteEmptyKeyDoesNotHijackEsc(t *testing.T) {
	app := newEscApp(t)
	app.clientConfig.Keybindings.CommandPalette.ViewTasks = ""
	app.clientConfig.Keybindings.CommandPalette.ViewQueue = ""
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()

	newModel, _ := app.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	app = newModel.(*App)

	if app.activeModal != ModalNone {
		t.Fatal("Esc did not close the palette")
	}
	if app.currentView != ViewChat {
		t.Fatalf("Esc with an empty palette key navigated to %v, want ViewChat", app.currentView)
	}
}

// TestPaletteFindRowWired pins C-04: the find... row (f) must not be a dead
// entry; with no finder it reports instead of closing silently.
func TestPaletteFindRowWired(t *testing.T) {
	app := newEscApp(t)
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()

	newModel, _ := app.Update(keyPressFor("f"))
	app = newModel.(*App)

	if app.activeModal != ModalNone {
		t.Fatal("f did not close the palette")
	}
	if app.fuzzyFinder != nil && app.activeModal != ModalFuzzyFinder {
		t.Fatal("f with a finder present did not open the fuzzy finder")
	}
	if app.fuzzyFinder == nil && !strings.Contains(app.statusMessage, "fuzzy finder") {
		t.Fatalf("f with no finder set statusMessage=%q, want fuzzy finder notice", app.statusMessage)
	}
}

// TestColumnLaneKeyReservedFallback pins A-06: a lane key reserved by shell
// or column navigation falls back to the default `c`.
func TestColumnLaneKeyReservedFallback(t *testing.T) {
	for _, reserved := range []string{"tab", "shift+tab", "esc", "enter", "up", "down", "left", "right", "h", "j", "k", "l"} {
		cfg := DefaultClientConfig()
		cfg.Keybindings.Sessions.Lane = reserved
		col := NewSessionColumnModel(DefaultStyles(), cfg)
		if got := col.LaneKey(); got != "c" {
			t.Errorf("lane key %q: LaneKey() = %q, want fallback c", reserved, got)
		}
	}
	cfg := DefaultClientConfig()
	cfg.Keybindings.Sessions.Lane = "z"
	col := NewSessionColumnModel(DefaultStyles(), cfg)
	if got := col.LaneKey(); got != "z" {
		t.Errorf("lane key z: LaneKey() = %q, want z", got)
	}
}

// TestColumnLaneKeyToggles pins A-06: the configured lane key toggles the
// lane through the column focus router.
func TestColumnLaneKeyToggles(t *testing.T) {
	app := newEscApp(t)
	cfg := DefaultClientConfig()
	cfg.Keybindings.Sessions.Lane = "z"
	app.sessionColumn = NewSessionColumnModel(DefaultStyles(), cfg)
	app.setShellFocus(stopColumn)

	app.Update(keyPressFor("z"))
	if lane := app.columnModel().Lane(); lane != "collections" {
		t.Fatalf("configured lane key z: lane = %q, want collections", lane)
	}
	app.Update(keyPressFor("z"))
	if lane := app.columnModel().Lane(); lane != "sessions" {
		t.Fatalf("configured lane key z again: lane = %q, want sessions", lane)
	}
}

// TestShiftTabHidesSlashPopup pins A-05: leaving the input stop closes the
// composer's slash popup instead of leaving it visible over another pane.
func TestShiftTabHidesSlashPopup(t *testing.T) {
	app := newEscApp(t)
	app.slashAutocomplete = NewSlashAutocomplete(app.styles)
	app.chat.SetInputValue("/hel")
	app.slashAutocomplete.Show("hel")
	app.setShellFocus(stopInput)

	app.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if app.slashAutocomplete.IsVisible() {
		t.Fatal("Shift+Tab left the slash popup visible after leaving the input")
	}
}

// TestOpenChangesPanelSyncsFocus pins A-04: ctrl+d from a focused column
// leaves exactly the panel focused, and a section switch from panel focus
// clears appFocus immediately.
func TestOpenChangesPanelSyncsFocus(t *testing.T) {
	app := newEscApp(t)
	app.currentSession = &types.Session{ID: "s1", Name: "demo"}
	app.setShellFocus(stopColumn)

	app.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if !app.panel.Focused || app.appFocus != FocusPanel {
		t.Fatalf("ctrl+d from column: panelFocused=%v appFocus=%v, want true/FocusPanel", app.panel.Focused, app.appFocus)
	}
	if app.columnModel().focused {
		t.Fatal("ctrl+d left the column focused alongside the panel")
	}

	app.setView(ViewTasks)
	if app.appFocus == FocusPanel {
		t.Fatal("setView from panel focus left appFocus on FocusPanel")
	}
	if app.panel.Focused {
		t.Fatal("setView left panel.Focused true")
	}
}

// TestSetViewResizesWhenPanelPresenceChanges pins D-02: switching to a
// section without a panel (ViewSearch) re-runs the size pass.
func TestSetViewResizesWhenPanelPresenceChanges(t *testing.T) {
	app := newEscApp(t)
	cmd := app.setView(ViewSearch)
	found := false
	for _, c := range flattenCmds(cmd) {
		if c == nil {
			continue
		}
		if msg, ok := c().(tea.WindowSizeMsg); ok && msg.Width == app.width && msg.Height == app.height {
			found = true
		}
	}
	if !found {
		t.Fatal("setView(ViewSearch) did not emit a WindowSizeMsg resize for the panel-less section")
	}
}

// TestMainHeaderTitleOffChat pins D-07: non-chat sections title their own
// main pane instead of the chat session name.
func TestMainHeaderTitleOffChat(t *testing.T) {
	app := newEscApp(t)
	app.currentSession = &types.Session{ID: "s1", Name: "my chat session"}
	app.setView(ViewPlans)
	got := ansi.Strip(app.renderMainHeader(60))
	if strings.Contains(got, "my chat session") {
		t.Fatalf("plans main header shows the chat session name: %q", got)
	}
	if !strings.Contains(got, "plans") {
		t.Fatalf("plans main header missing its section title: %q", got)
	}

	app.setView(ViewChat)
	got = ansi.Strip(app.renderMainHeader(60))
	if !strings.Contains(got, "my chat session") {
		t.Fatalf("chat main header lost the session name: %q", got)
	}
}

// TestPanelFocusedIndicator pins D-04: the panel and the column render a
// visible focus cue (ANSI differs, plain text identical).
func TestPanelFocusedIndicator(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewChat)

	app.panel.Focused = false
	plain := ansi.Strip(app.panelView(34, 10))
	unfocused := app.panelView(34, 10)
	app.panel.Focused = true
	focused := app.panelView(34, 10)
	if ansi.Strip(focused) != plain {
		t.Fatal("panel focus indicator changed the panel text layout")
	}
	if focused == unfocused {
		t.Fatal("panel view renders identically focused and unfocused")
	}

	col := app.columnModel()
	col.Update(SessionListMsg{Sessions: sessionColumnFixture()})
	col.SetFocused(false)
	colPlain := ansi.Strip(col.View(30, 12))
	colUnfocused := col.View(30, 12)
	col.SetFocused(true)
	colFocused := col.View(30, 12)
	if ansi.Strip(colFocused) != colPlain {
		t.Fatal("column focus indicator changed the column text layout")
	}
	if colFocused == colUnfocused {
		t.Fatal("column renders identically focused and unfocused")
	}
}

// TestColumnHeaderClickSwitchesLane pins D-03: the header lane tabs are
// clickable like the GUI's lane tabs.
func TestColumnHeaderClickSwitchesLane(t *testing.T) {
	col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
	col.Update(SessionListMsg{Sessions: sessionColumnFixture()})

	_ = col.HandleClick(len("sessions")+2, 0) // collections tab
	if lane := col.Lane(); lane != "collections" {
		t.Fatalf("click on collections tab: lane = %q, want collections", lane)
	}
	_ = col.HandleClick(2, 0) // sessions tab
	if lane := col.Lane(); lane != "sessions" {
		t.Fatalf("click on sessions tab: lane = %q, want sessions", lane)
	}
}
