package tui

// Context panel contextuality tests (audit D-01/D-02/D-03/D-04/D-07/D-08/
// D-11): every section renders its own tab set and data, no session name or
// session data leaks into the other sections' own tabs, and a section change
// clears panel focus, scroll and the changes-tab interaction.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// panelTestApp is a 132x43 app with a named session, a bound project and a
// pending-change list already fetched, so any leak of session-scoped data is
// visible in the rendered body.
func panelTestApp(t *testing.T) *App {
	t.Helper()
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 43})
	app.currentSession = &types.Session{ID: "sess-panel", Name: "panel-sess-name", Description: "panel-sess-desc"}
	app.currentProjectName = "panel-project"
	app.changesAPI = &fakeChangesAPI{changes: twoChangesInOneDir()}
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	return app
}

func panelTabLabelsFor(view ViewType) []string {
	tabs := panelTabsFor(view)
	out := make([]string, 0, len(tabs))
	for _, tab := range tabs {
		out = append(out, panelTabLabel(tab))
	}
	return out
}

// TestPanelPerSectionTabs pins the per-section tab set in render order (D-01).
func TestPanelPerSectionTabs(t *testing.T) {
	want := map[ViewType][]string{
		ViewChat:      {"session", "tools", "changes"},
		ViewPlans:     {"plans", "session"},
		ViewTasks:     {"tasks", "session"},
		ViewAgents:    {"agents", "tools"},
		ViewOverwatch: {"missions"},
		ViewQueue:     {"queue"},
		ViewMemory:    {"memory"},
		ViewActivity:  {"activity"},
		ViewKanban:    {"board"},
		ViewSearch:    nil,
	}
	for view, wantLabels := range want {
		got := panelTabLabelsFor(view)
		if strings.Join(got, ",") != strings.Join(wantLabels, ",") {
			t.Errorf("panel tabs for view %d = %v, want %v", view, got, wantLabels)
		}
	}

	// The header renders the section's own labels, not the old fixed set.
	app := panelTestApp(t)
	for view, wantHeader := range map[ViewType]string{
		ViewChat:      "session  tools  changes",
		ViewPlans:     "plans  session",
		ViewTasks:     "tasks  session",
		ViewAgents:    "agents  tools",
		ViewOverwatch: "missions",
		ViewQueue:     "queue",
		ViewMemory:    "memory",
		ViewActivity:  "activity",
		ViewKanban:    "board",
	} {
		app.currentView = view
		app.panel.Tab = panelTabsFor(view)[0]
		got := ansi.Strip(app.panelHeader())
		if got != wantHeader {
			t.Errorf("panel header for view %d = %q, want %q", view, got, wantHeader)
		}
	}
}

// TestPanelNonChatSectionsDoNotLeakSessionData pins D-03: the section's own
// tabs never render the chat session's name/description. ViewPlans and
// ViewTasks carry an explicit `session` tab (the bound-session link), so only
// that tab is allowed to mention it; every other tab must be clean.
func TestPanelNonChatSectionsDoNotLeakSessionData(t *testing.T) {
	const (
		sessName = "panel-sess-name"
		sessDesc = "panel-sess-desc"
	)
	views := []ViewType{ViewPlans, ViewTasks, ViewAgents, ViewOverwatch, ViewQueue, ViewMemory, ViewActivity, ViewKanban}
	for _, view := range views {
		app := panelTestApp(t)
		app.setView(view)
		tabs := panelTabsFor(view)
		if len(tabs) == 0 {
			t.Fatalf("view %d has no panel tabs", view)
		}

		// The default tab must not contain session data.
		body := ansi.Strip(strings.Join(app.panelBodyLines(app.panelViewWidth()), "\n"))
		if strings.Contains(body, sessName) || strings.Contains(body, sessDesc) {
			t.Errorf("view %d default tab leaks session data: %q", view, body)
		}
		if strings.Contains(body, "approve 2 changes") || strings.Contains(body, "nothing pending") {
			t.Errorf("view %d default tab leaks pending changes: %q", view, body)
		}

		// Every tab without an explicit session tab must stay clean.
		hasSessionTab := panelTabAllowed(view, panelTabSession)
		for _, tab := range tabs {
			if tab == panelTabSession && hasSessionTab {
				continue
			}
			app.selectPanelTab(tab)
			body := ansi.Strip(strings.Join(app.panelBodyLines(app.panelViewWidth()), "\n"))
			if strings.Contains(body, sessName) || strings.Contains(body, sessDesc) {
				t.Errorf("view %d tab %q leaks session data: %q", view, panelTabLabel(tab), body)
			}
		}
	}
}

// TestPanelPlansTabShowsPlanNotKeyHint pins D-05/D-11: the plans tab renders
// the selected plan or an explicit empty state, never a keybinding hint.
func TestPanelPlansTabShowsPlanNotKeyHint(t *testing.T) {
	app := panelTestApp(t)
	app.setView(ViewPlans)

	body := ansi.Strip(strings.Join(app.panelBodyLines(app.panelViewWidth()), "\n"))
	if !strings.Contains(body, "no plan selected") {
		t.Errorf("plans tab with no selection = %q, want explicit 'no plan selected'", body)
	}
	if strings.Contains(strings.ToLower(body), "key") || strings.Contains(body, "unbound") {
		t.Errorf("plans tab renders a keybinding hint instead of state: %q", body)
	}

	// With a selected plan the summary carries title, state, progress and
	// failed-step blockers.
	app.plans.Update(models.PlansUpdateMsg{Plans: []types.PlanExtended{{
		ID:             "plan-1",
		Title:          "ship contextual panel",
		State:          "executing",
		TotalSteps:     4,
		CompletedSteps: 1,
		FailedSteps:    1,
		Phases: []types.PlanPhaseView{
			{Name: "audit", State: "completed", TotalSteps: 2, CompletedSteps: 2},
			{Name: "build", State: "executing", TotalSteps: 2, CompletedSteps: 1, FailedSteps: 1},
		},
	}}})
	// Selecting row zero takes one j (no auto-select on first load).
	app.plans.Update(keyPress('j', 0))
	if _, ok := app.plans.SelectedPlan(); !ok {
		t.Fatal("plans model did not select the loaded plan")
	}
	body = ansi.Strip(strings.Join(app.panelBodyLines(app.panelViewWidth()), "\n"))
	for _, want := range []string{"title: ship contextual panel", "state: executing", "progress: 1/4", "blockers: 1 failed"} {
		if !strings.Contains(body, want) {
			t.Errorf("plans tab missing %q: %q", want, body)
		}
	}
}

// TestPanelOtherSectionBodies pins that each section's own tab renders that
// section's state (counts / explicit unavailable), not chat data.
func TestPanelOtherSectionBodies(t *testing.T) {
	cases := []struct {
		view ViewType
		want string
	}{
		{ViewTasks, "tasks: 0"},
		{ViewAgents, "agents unavailable"},
		{ViewOverwatch, "missions: 0"},
		{ViewQueue, "jobs: 0"},
		{ViewMemory, "results: 0"},
		{ViewActivity, "tail: off"},
		{ViewKanban, "kanban unavailable"},
	}
	for _, tc := range cases {
		app := panelTestApp(t)
		app.setView(tc.view)
		body := ansi.Strip(strings.Join(app.panelBodyLines(app.panelViewWidth()), "\n"))
		if !strings.Contains(body, tc.want) {
			t.Errorf("view %d body = %q, want it to contain %q", tc.view, body, tc.want)
		}
	}

	// Tools tab omits the voice row when no voice manager is wired (D-11).
	app := panelTestApp(t)
	app.voice = nil
	app.panel.Tab = panelTabTools
	tools := ansi.Strip(strings.Join(app.panelBodyLines(app.panelViewWidth()), "\n"))
	if strings.Contains(tools, "voice:") {
		t.Errorf("tools tab printed a voice row with no voice manager: %q", tools)
	}
}

// TestPanelFocusResetsOnSetView pins D-02/D-13: a section change clears panel
// focus, scroll and the changes interaction, and selects the section's tab.
func TestPanelFocusResetsOnSetView(t *testing.T) {
	app := panelTestApp(t)
	app.panel.Tab = panelTabChanges
	app.panel.Focused = true
	app.panel.Scroll = 3
	app.panel.Armed = "A"
	app.panel.PerFile = true
	app.panel.File = 2

	app.setView(ViewTasks)

	if app.panel.Focused {
		t.Error("setView left panel focus active across a section change")
	}
	if app.panel.Scroll != 0 {
		t.Errorf("panel scroll = %d after setView, want 0", app.panel.Scroll)
	}
	if app.panel.Armed != "" || app.panel.PerFile || app.panel.File != 0 || app.panel.Card != 0 {
		t.Errorf("changes interaction survived setView: armed=%q perFile=%v file=%d card=%d",
			app.panel.Armed, app.panel.PerFile, app.panel.File, app.panel.Card)
	}
	if app.panel.Tab != panelTabTasks {
		t.Errorf("panel tab on ViewTasks = %v, want the section's first tab", app.panel.Tab)
	}

	// Returning to chat restores the remembered chat tab, still unfocused.
	app.setView(ViewChat)
	if app.panel.Tab != panelTabChanges {
		t.Errorf("returning to chat restored tab %v, want the remembered changes tab", app.panel.Tab)
	}
	if app.panel.Focused || app.panel.Scroll != 0 {
		t.Error("returning to chat kept panel focus/scroll")
	}
}

// TestPanelHiddenOnSearch pins D-07 for ViewSearch: no tabs, panel width 0,
// and the rendered shell still tiles the terminal width.
func TestPanelHiddenOnSearch(t *testing.T) {
	app := panelTestApp(t)
	if app.panelViewWidth() == 0 {
		t.Fatal("panel width is 0 on ViewChat, expected it visible at 132 cols")
	}
	app.setView(ViewSearch)
	if got := app.panelViewWidth(); got != 0 {
		t.Errorf("panel width on ViewSearch = %d, want 0 (no tabs, hidden)", got)
	}
	if got := app.panelBodyLines(33); len(got) != 0 {
		t.Errorf("ViewSearch panel body = %v, want none", got)
	}
	for i, line := range strings.Split(ansi.Strip(app.View().Content), "\n") {
		if w := ansi.StringWidth(line); w > app.width {
			t.Errorf("ViewSearch line %d renders %d cells in a %d-cell terminal: %q", i+1, w, app.width, line)
		}
	}
}

// TestPanelTabStepCycles pins panelTabStep: cycles the current section's tabs
// with wrap and resets the changes interaction.
func TestPanelTabStepCycles(t *testing.T) {
	tests := []struct {
		name  string
		view  ViewType
		delta int
		want  panelTab
	}{
		{"chat forward", ViewChat, 1, panelTabTools},
		{"chat wrap forward", ViewChat, 2, panelTabChanges},
		{"chat wrap back", ViewChat, -1, panelTabChanges},
		{"plans forward", ViewPlans, 1, panelTabSession},
		{"single tab wrap", ViewOverwatch, 1, panelTabMissions},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := panelTestApp(t)
			app.setView(tc.view)
			app.panel.Armed = "A"
			app.panel.PerFile = true
			app.panel.File = 1
			app.panelTabStep(tc.delta)
			if app.panel.Tab != tc.want {
				t.Errorf("panelTabStep(%d) on view %d -> %v, want %v", tc.delta, tc.view, app.panel.Tab, tc.want)
			}
			if app.panel.Armed != "" || app.panel.PerFile || app.panel.File != 0 {
				t.Errorf("panelTabStep left changes interaction: armed=%q perFile=%v file=%d",
					app.panel.Armed, app.panel.PerFile, app.panel.File)
			}
		})
	}

	// A section with no tabs is a no-op.
	app := panelTestApp(t)
	app.panel.Tab = panelTabChanges
	app.setView(ViewSearch)
	app.panel.Tab = panelTabChanges
	app.panelTabStep(1)
	if app.panel.Tab != panelTabChanges {
		t.Errorf("panelTabStep on ViewSearch changed the tab to %v", app.panel.Tab)
	}
}

// TestPanelMouseFocus pins D-02: a header click takes panel focus, a click
// outside the panel releases it.
func TestPanelMouseFocus(t *testing.T) {
	app := panelTestApp(t)
	headerRows := 1 // ShowHeader default
	// Click the "tools" tab in the chat header (offset 1 + len("session")+2).
	x := app.width - app.panelViewWidth() + 1 + len("session") + 2
	app.Update(tea.MouseClickMsg{X: x, Y: headerRows, Button: tea.MouseLeft})
	if app.panel.Tab != panelTabTools {
		t.Errorf("header click selected tab %v, want tools", app.panel.Tab)
	}
	if !app.panel.Focused {
		t.Error("header click did not take panel focus")
	}

	// Click in the main pane releases panel focus.
	app.Update(tea.MouseClickMsg{X: app.cols.Rail + app.columnWidth + 2, Y: headerRows + 2, Button: tea.MouseLeft})
	if app.panel.Focused {
		t.Error("click outside the panel left panel focus active")
	}
}

// TestPanelChangesKeyedToSession pins D-04: pending changes are keyed to the
// session that fetched them, cleared on a session switch, cleared on a
// mismatch error, and the no-session body is explicit.
func TestPanelChangesKeyedToSession(t *testing.T) {
	api := &fakeChangesAPI{changes: twoChangesInOneDir()}
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 43})
	app.changesAPI = api
	app.currentSession = &types.Session{ID: "sess-a", Name: "a"}
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	if app.pendingChangesCount != 2 {
		t.Fatalf("pending changes after fetch = %d, want 2", app.pendingChangesCount)
	}

	// Session switch: the next refresh drops the previous session's list at
	// once, before the new fetch lands.
	app.currentSession = &types.Session{ID: "sess-b", Name: "b"}
	cmd := app.refreshPendingChanges()
	if app.pendingChangesCount != 0 || len(app.pendingChanges) != 0 {
		t.Errorf("session switch kept stale pending changes: count=%d len=%d",
			app.pendingChangesCount, len(app.pendingChanges))
	}
	app.Update(runTUIMsg(t, cmd))
	if app.pendingChangesCount != 2 {
		t.Fatalf("pending changes for the new session = %d, want 2", app.pendingChangesCount)
	}

	// A mismatch error clears the keyed list instead of preserving it.
	api.listErr = errString("session mismatch")
	app.Update(runTUIMsg(t, app.refreshPendingChanges()))
	if app.pendingChangesCount != 0 || len(app.pendingChanges) != 0 {
		t.Errorf("mismatch error kept stale pending changes: count=%d len=%d",
			app.pendingChangesCount, len(app.pendingChanges))
	}

	// No session: explicit state, never another session's cards.
	api.listErr = nil
	app.currentSession = nil
	if cmd := app.refreshPendingChanges(); cmd != nil {
		app.Update(runTUIMsg(t, cmd))
	}
	if got := app.panelChangesLines(33); len(got) != 1 || got[0] != "no active session" {
		t.Errorf("panel changes body without a session = %v, want [no active session]", got)
	}
}

// errString is a tiny error carrying a message (kept local so the test does
// not depend on fmt).
type errString string

func (e errString) Error() string { return string(e) }
