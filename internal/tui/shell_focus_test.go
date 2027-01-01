package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// shellFocusApp builds a chat-view app with two sessions in the column.
func shellFocusApp(t *testing.T) *App {
	t.Helper()
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 43})
	app.columnModel().Update(SessionListMsg{Sessions: sessionColumnFixture()})
	return app
}

// applySwitch runs a switch command and feeds its SessionSwitchMsg back into
// the app. Other commands (toasts, timers) are ignored.
func applySwitch(app *App, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if msg, ok := cmd().(SessionSwitchMsg); ok {
		app.Update(msg)
	}
}

// TestShellFocusTabCycle pins the four-stop focus cycle at 132x43 (all
// panes rendered): input -> viewport -> column -> panel -> input, and the
// reverse with Shift+Tab.
func TestShellFocusTabCycle(t *testing.T) {
	app := shellFocusApp(t)
	app.setShellFocus(stopInput)

	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}

	app.Update(tab)
	if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
		t.Fatalf("tab from input: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
	}
	app.Update(tab)
	if app.appFocus != FocusColumn || !app.columnModel().focused {
		t.Fatalf("tab from viewport: appFocus=%v columnFocused=%v, want FocusColumn/true", app.appFocus, app.columnModel().focused)
	}
	app.Update(tab)
	if app.appFocus != FocusPanel || !app.panel.Focused {
		t.Fatalf("tab from column: appFocus=%v panelFocused=%v, want FocusPanel/true", app.appFocus, app.panel.Focused)
	}
	if app.chat.Focused() != models.FocusViewport {
		t.Fatalf("tab from column: chatFocus=%v, want FocusViewport (never the composer)", app.chat.Focused())
	}
	app.Update(tab)
	if app.appFocus != FocusChat || app.chat.Focused() != models.FocusInput || app.panel.Focused || app.columnModel().focused {
		t.Fatalf("tab from panel: appFocus=%v chatFocus=%v panelFocused=%v columnFocused=%v, want FocusChat/FocusInput/false/false",
			app.appFocus, app.chat.Focused(), app.panel.Focused, app.columnModel().focused)
	}
	app.Update(shiftTab)
	if app.appFocus != FocusPanel || !app.panel.Focused {
		t.Fatalf("shift+tab from input: appFocus=%v panelFocused=%v, want FocusPanel/true", app.appFocus, app.panel.Focused)
	}
	app.Update(shiftTab)
	if app.appFocus != FocusColumn || app.panel.Focused {
		t.Fatalf("shift+tab from panel: appFocus=%v panelFocused=%v, want FocusColumn/false", app.appFocus, app.panel.Focused)
	}
	app.Update(shiftTab)
	if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
		t.Fatalf("shift+tab from column: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
	}
	app.Update(shiftTab)
	if app.appFocus != FocusChat || app.chat.Focused() != models.FocusInput {
		t.Fatalf("shift+tab from viewport: appFocus=%v chatFocus=%v, want FocusChat/FocusInput", app.appFocus, app.chat.Focused())
	}
}

// TestShellFocusTabCycleSkipsInvisiblePanes pins the width-dependent stop
// skipping: 96x30 has no panel (input <-> viewport <-> column) and 80x24 has
// neither panel nor column (input <-> viewport).
func TestShellFocusTabCycleSkipsInvisiblePanes(t *testing.T) {
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}

	t.Run("96x30 skips panel", func(t *testing.T) {
		app := createTestApp()
		app.Update(tea.WindowSizeMsg{Width: 96, Height: 30})
		app.columnModel().Update(SessionListMsg{Sessions: sessionColumnFixture()})
		app.setShellFocus(stopInput)

		app.Update(tab)
		if app.chat.Focused() != models.FocusViewport || app.appFocus != FocusChat {
			t.Fatalf("tab 1: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
		}
		app.Update(tab)
		if app.appFocus != FocusColumn {
			t.Fatalf("tab 2: appFocus=%v, want FocusColumn", app.appFocus)
		}
		app.Update(tab)
		if app.appFocus != FocusChat || app.chat.Focused() != models.FocusInput {
			t.Fatalf("tab 3: appFocus=%v chatFocus=%v, want FocusChat/FocusInput (panel skipped)", app.appFocus, app.chat.Focused())
		}
		app.Update(shiftTab)
		if app.appFocus != FocusColumn {
			t.Fatalf("shift+tab from input: appFocus=%v, want FocusColumn", app.appFocus)
		}
	})

	t.Run("80x24 skips column and panel", func(t *testing.T) {
		app := createTestApp()
		app.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		app.setShellFocus(stopInput)

		app.Update(tab)
		if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
			t.Fatalf("tab 1: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
		}
		app.Update(tab)
		if app.appFocus != FocusChat || app.chat.Focused() != models.FocusInput {
			t.Fatalf("tab 2: appFocus=%v chatFocus=%v, want FocusChat/FocusInput", app.appFocus, app.chat.Focused())
		}
	})

	t.Run("non-chat view cycles viewport column panel", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setView(ViewTasks)
		app.setShellFocus(stopViewport)

		app.Update(tab)
		if app.appFocus != FocusColumn {
			t.Fatalf("tab 1 in tasks: appFocus=%v, want FocusColumn (no input stop)", app.appFocus)
		}
		app.Update(tab)
		if app.appFocus != FocusPanel || !app.panel.Focused {
			t.Fatalf("tab 2 in tasks: appFocus=%v panelFocused=%v, want FocusPanel/true", app.appFocus, app.panel.Focused)
		}
		app.Update(tab)
		if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
			t.Fatalf("tab 3 in tasks: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport (no input stop)", app.appFocus, app.chat.Focused())
		}
	})
}

// TestShellPaneFocusSwallowsPlainKeys pins the one-focus-owner rule: while the
// panel or the column holds focus, plain keys never leak into the view or the
// chat composer, while ctrl chords still reach the global handlers.
func TestShellPaneFocusSwallowsPlainKeys(t *testing.T) {
	plain := func(s string) tea.KeyPressMsg {
		return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
	}

	t.Run("panel swallows a plain key in a view", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setView(ViewTasks)
		app.setShellFocus(stopPanel)
		before := app.tasks.PanelSummary().ViewMode
		app.Update(plain("]")) // would cycle the tasks view if it leaked
		if got := app.tasks.PanelSummary().ViewMode; got != before {
			t.Fatalf("panel focus leaked ']' into the tasks view: viewMode %q -> %q", before, got)
		}
	})

	t.Run("panel swallows a printable key in chat", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setShellFocus(stopPanel)
		app.Update(plain("a"))
		if got := app.chat.GetInputValue(); got != "" {
			t.Fatalf("panel focus leaked 'a' into the composer: input=%q", got)
		}
	})

	t.Run("column swallows a printable key in chat", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setShellFocus(stopColumn)
		app.Update(plain("a"))
		if got := app.chat.GetInputValue(); got != "" {
			t.Fatalf("column focus leaked 'a' into the composer: input=%q", got)
		}
	})

	t.Run("ctrl chords still run while a pane holds focus", func(t *testing.T) {
		app := shellFocusApp(t)
		app.setShellFocus(stopPanel)
		app.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
		if app.activeModal != ModalCommandPalette {
			t.Fatalf("ctrl+x with panel focused: activeModal=%v, want ModalCommandPalette", app.activeModal)
		}
	})
}

// TestSessionColumnArrowKeysLoadSession pins: with the column focused, the
// down/up arrows move the selection and load that session into the chat.
func TestSessionColumnArrowKeysLoadSession(t *testing.T) {
	app := shellFocusApp(t)
	app.enterColumnFocus()

	down := tea.KeyPressMsg{Code: tea.KeyDown}
	_, cmd := app.Update(down)
	if cmd == nil {
		t.Fatal("down in column returned no switch command")
	}
	applySwitch(app, cmd)
	if app.currentSession == nil || app.currentSession.ID != "sess-beta" {
		t.Fatalf("after down: currentSession = %+v, want sess-beta loaded", app.currentSession)
	}

	up := tea.KeyPressMsg{Code: tea.KeyUp}
	_, cmd = app.Update(up)
	if cmd == nil {
		t.Fatal("up in column returned no switch command")
	}
	applySwitch(app, cmd)
	if app.currentSession == nil || app.currentSession.ID != "sess-alpha" {
		t.Fatalf("after up: currentSession = %+v, want sess-alpha loaded", app.currentSession)
	}

	_, cmd = app.Update(up)
	if cmd != nil {
		t.Error("up at the top edge returned a command; want a no-op")
	}
}

// TestSessionColumnClickLoadsSession pins the reported bug: a click on a
// session row in the column loads that session into the chat pane.
func TestSessionColumnClickLoadsSession(t *testing.T) {
	app := shellFocusApp(t)
	headerRows := 0
	if app.clientConfig != nil && app.clientConfig.Rendering.ShowHeader {
		headerRows = 1
	}

	lines := strings.Split(app.columnModel().View(app.columnWidth, app.sectionHeight()), "\n")
	betaRow := -1
	for i, line := range lines {
		if strings.Contains(ansi.Strip(line), "beta") {
			betaRow = i
			break
		}
	}
	if betaRow < 0 {
		t.Fatalf("column has no beta row: %q", lines)
	}

	_, cmd := app.Update(tea.MouseClickMsg{X: app.cols.Rail + 1, Y: headerRows + betaRow, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("click on a session row returned no switch command")
	}
	applySwitch(app, cmd)
	if app.currentSession == nil || app.currentSession.ID != "sess-beta" {
		t.Fatalf("after click: currentSession = %+v, want sess-beta loaded", app.currentSession)
	}
	if app.appFocus != FocusColumn {
		t.Errorf("after click: appFocus = %v, want FocusColumn", app.appFocus)
	}
}

// TestSessionColumnProjectLabel pins the project group label: the human
// project directory name, never a UUID project id; a session whose only
// project field is a UUID groups under "unbound".
func TestSessionColumnProjectLabel(t *testing.T) {
	const u = "4a1f0c7e-9b2d-4c3a-8e5f-6a7b8c9d0e1f"
	cases := []struct {
		name string
		s    types.Session
		want string
	}{
		{"project path wins over uuid id", types.Session{ID: "a", ProjectID: u, ProjectPath: "/work/meept-x"}, "meept-x"},
		{"vault path", types.Session{ID: "b", ProjectID: u, WorktreePath: "/work/gpu-jobd/wt"}, "wt"},
		{"uuid id only", types.Session{ID: "c", ProjectID: u}, "unbound"},
		{"non-uuid id", types.Session{ID: "d", ProjectID: "proj-x"}, "proj-x"},
		{"nothing", types.Session{ID: "e"}, "unbound"},
	}
	for _, tc := range cases {
		if got := sessionProjectLabel(tc.s); got != tc.want {
			t.Errorf("%s: sessionProjectLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSessionColumnRowNeverShowsUUID pins the row title: a UUID-looking
// session name or description is treated as unset.
func TestSessionColumnRowNeverShowsUUID(t *testing.T) {
	const u = "4a1f0c7e-9b2d-4c3a-8e5f-6a7b8c9d0e1f"
	col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
	col.Update(SessionListMsg{Sessions: []types.Session{
		{ID: "a", Name: u, ProjectPath: "/work/meept"},
		{ID: "b", Name: u, Description: "real title", ProjectPath: "/work/meept"},
	}})
	out := ansi.Strip(col.View(30, 12))
	if strings.Contains(out, u) || strings.Contains(out, "4a1f0c7e") {
		t.Errorf("column rendered a raw UUID:\n%s", out)
	}
	if !strings.Contains(out, "real title") {
		t.Errorf("row with a UUID name and a real description did not fall back to the description:\n%s", out)
	}
	if !strings.Contains(out, "untitled") {
		t.Errorf("row with no usable name did not render the untitled placeholder:\n%s", out)
	}
	if !strings.Contains(out, "meept") {
		t.Errorf("project group label missing:\n%s", out)
	}
}
