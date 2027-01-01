package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// esc_context_test.go pins the Esc context-only rule (esc_context.go):
//   - a focused pane releases to its parent (panel -> viewport, column -> the
//     chat input in chat / viewport elsewhere), never jumping to the composer;
//   - each view's own Esc cascade runs once, innermost context first;
//   - the ONLY parent jump is ViewSearch -> ViewChat.

func escKeyFor(s string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

var escPress = tea.KeyPressMsg{Code: tea.KeyEscape}

// newEscApp builds an app at 132x43 (all four shell regions) with the
// chrome-wired sub-models the shell needs.
func newEscApp(t *testing.T) *App {
	t.Helper()
	app := shellFocusApp(t)
	app.agents = NewAgentsPanel(app.rpc)
	app.kanban = NewKanbanPanel(app.rpc)
	app.search = models.NewSearchModel(nil, nil)
	return app
}

// TestHandleEscPanelReleasesToViewport: Esc while the context panel holds
// focus releases to the viewport (never the composer).
func TestHandleEscPanelReleasesToViewport(t *testing.T) {
	app := newEscApp(t)
	app.setShellFocus(stopInput)
	app.setShellFocus(stopPanel)
	if !app.panel.Focused || app.appFocus != FocusPanel {
		t.Fatalf("premise: panelFocused=%v appFocus=%v", app.panel.Focused, app.appFocus)
	}

	app.Update(escPress)
	if app.panel.Focused {
		t.Fatal("panel still focused after esc")
	}
	if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
		t.Fatalf("after panel esc: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
	}
}

// TestHandleEscPanelChangesCascadeFirst: on the changes tab an armed option is
// cleared first and the panel stays focused; the next Esc releases it.
func TestHandleEscPanelChangesCascadeFirst(t *testing.T) {
	app := newEscApp(t)
	app.currentSession = &types.Session{ID: "sess-alpha", Name: "alpha"}
	app.panel.Hidden = false
	app.panel.Tab = panelTabChanges
	app.pendingChanges = []PendingChange{{ID: "c1", FilePath: "a.go", Diff: "+x\n"}}
	app.panel.Armed = "A"
	app.setShellFocus(stopPanel)

	app.Update(escPress)
	if app.panel.Armed != "" {
		t.Fatalf("first esc did not clear the armed option: Armed=%q", app.panel.Armed)
	}
	if !app.panel.Focused {
		t.Fatal("first esc released panel focus while the changes cascade still owned the esc")
	}

	app.Update(escPress)
	if app.panel.Focused {
		t.Fatal("second esc did not release panel focus")
	}
	if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
		t.Fatalf("after release: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
	}
}

// TestHandleEscColumnReleasesToParent: Esc on the session column closes the
// focused column and returns to the viewport in EVERY view, including chat
// (A-02: Esc never jumps into the composer).
func TestHandleEscColumnReleasesToParent(t *testing.T) {
	t.Run("chat view -> viewport, not composer", func(t *testing.T) {
		app := newEscApp(t)
		app.setShellFocus(stopColumn)
		app.Update(escPress)
		if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
			t.Fatalf("after column esc: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
		}
		if app.columnModel().focused {
			t.Fatal("column still focused after esc")
		}
	})

	t.Run("tasks view -> viewport", func(t *testing.T) {
		app := newEscApp(t)
		app.setView(ViewTasks)
		app.setShellFocus(stopColumn)
		app.Update(escPress)
		if app.currentView != ViewTasks {
			t.Fatalf("column esc switched view to %v, want ViewTasks", app.currentView)
		}
		if app.appFocus != FocusChat || app.chat.Focused() != models.FocusViewport {
			t.Fatalf("after column esc in tasks: appFocus=%v chatFocus=%v, want FocusChat/FocusViewport", app.appFocus, app.chat.Focused())
		}
		if app.columnModel().focused {
			t.Fatal("column still focused after esc")
		}
	})
}

// TestHandleEscChatSlashPopupHidesOnly: Esc with the slash popup visible hides
// the popup and leaves the input text untouched (A-12).
func TestHandleEscChatSlashPopupHidesOnly(t *testing.T) {
	app := newEscApp(t)
	app.slashAutocomplete = NewSlashAutocomplete(app.styles)
	app.chat.SetInputValue("/hel")
	app.slashAutocomplete.Show("hel")
	if !app.slashAutocomplete.IsVisible() {
		t.Fatal("premise: popup did not open")
	}

	app.Update(escPress)
	if app.slashAutocomplete.IsVisible() {
		t.Fatal("esc did not hide the slash popup")
	}
	if got := app.chat.GetInputValue(); got != "/hel" {
		t.Fatalf("esc with popup open changed the input to %q, want /hel", got)
	}
}

// TestEscContextTasks pins the tasks cascade: detail -> selection -> stay.
func TestEscContextTasks(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewTasks)
	app.tasks.OpenTaskDetailByID("task-1")

	app.Update(escPress) // closes detail only
	if app.currentView != ViewTasks {
		t.Fatalf("esc closed detail but left the view: %v", app.currentView)
	}
	if got := app.tasks.PanelSummary().SelectedID; got != "task-1" {
		t.Fatalf("after detail esc: SelectedID=%q, want task-1 kept", got)
	}

	app.Update(escPress) // clears selection
	if got := app.tasks.PanelSummary().SelectedID; got != "" {
		t.Fatalf("after selection esc: SelectedID=%q, want cleared", got)
	}
	if app.currentView != ViewTasks {
		t.Fatalf("esc clearing selection switched view to %v, want ViewTasks", app.currentView)
	}

	app.Update(escPress) // nothing left: stay
	if app.currentView != ViewTasks {
		t.Fatalf("esc with nothing open switched view to %v, want ViewTasks", app.currentView)
	}
}

// TestEscContextPlans pins the plans cascade: reject input -> detail ->
// selection -> stay.
func TestEscContextPlans(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewPlans)
	app.Update(models.PlansUpdateMsg{Plans: []types.PlanExtended{
		{ID: "p1", Title: "plan one", State: "pending_approval"},
	}})
	app.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // select the row
	if _, ok := app.plans.SelectedPlan(); !ok {
		t.Fatal("premise: no plan selected after down")
	}

	// 'd' arms the reject-reason input; Enter/Esc cascade out of it.
	_, cmd := app.Update(escKeyFor("d"))
	if cmd == nil {
		t.Fatal("premise: d did not arm the reject input")
	}
	app.Update(cmd())

	app.Update(escPress) // cancels reject input, selection kept
	if app.currentView != ViewPlans {
		t.Fatalf("esc cancelling reject input switched view to %v, want ViewPlans", app.currentView)
	}
	if _, ok := app.plans.SelectedPlan(); !ok {
		t.Fatal("esc cancelling reject input cleared the selection too")
	}

	// Enter opens the detail; Esc closes only the detail.
	app.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	app.Update(escPress)
	if app.currentView != ViewPlans {
		t.Fatalf("esc closing detail switched view to %v, want ViewPlans", app.currentView)
	}
	if _, ok := app.plans.SelectedPlan(); !ok {
		t.Fatal("esc closing detail cleared the selection too")
	}

	app.Update(escPress) // clears selection
	if _, ok := app.plans.SelectedPlan(); ok {
		t.Fatal("esc did not clear the plan selection")
	}
	app.Update(escPress) // nothing left: stay
	if app.currentView != ViewPlans {
		t.Fatalf("esc with nothing open switched view to %v, want ViewPlans", app.currentView)
	}
}

// TestEscContextMemory pins the memory cascade: selected result -> search
// focus -> stay.
func TestEscContextMemory(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewMemory)
	app.Update(models.MemoryQueryMsg{Items: []types.MemoryItem{
		{ID: "m1", Content: "remember this"},
		{ID: "m2", Content: "and this"},
	}})
	app.Update(escKeyFor("]"))                     // focus the results list
	app.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // select an item
	if got := app.memory.PanelSummary().SelectedID; got == "" {
		t.Fatal("premise: no memory item selected")
	}

	app.Update(escPress) // clears selection
	if got := app.memory.PanelSummary().SelectedID; got != "" {
		t.Fatalf("esc left SelectedID=%q, want cleared", got)
	}
	if app.currentView != ViewMemory {
		t.Fatalf("esc clearing memory selection switched view to %v, want ViewMemory", app.currentView)
	}

	app.Update(escPress) // focuses search
	app.Update(escPress) // nothing left: stay
	if app.currentView != ViewMemory {
		t.Fatalf("esc with nothing open switched view to %v, want ViewMemory", app.currentView)
	}
}

// TestEscContextQueue pins the queue cascade: selected job -> stay.
func TestEscContextQueue(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewQueue)
	app.Update(models.QueueUpdateMsg{Jobs: []types.QueueJob{
		{ID: "job-1", State: "pending", Priority: 2},
		{ID: "job-2", State: "failed", Priority: 2},
	}})
	app.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // select the job row
	if got := app.queue.PanelSummary(); got.SelectedID == "" {
		t.Fatalf("premise: no queue job selected (summary=%+v)", got)
	}

	app.Update(escPress) // clears selection
	if got := app.queue.PanelSummary().SelectedID; got != "" {
		t.Fatalf("esc left SelectedID=%q, want cleared", got)
	}
	if app.currentView != ViewQueue {
		t.Fatalf("esc clearing queue selection switched view to %v, want ViewQueue", app.currentView)
	}

	app.Update(escPress) // nothing left: stay
	if app.currentView != ViewQueue {
		t.Fatalf("esc with nothing open switched view to %v, want ViewQueue", app.currentView)
	}
}

// TestEscContextSearchIsTheOnlyParentJump: the search view is the one view
// whose Esc returns to chat.
func TestEscContextSearchIsTheOnlyParentJump(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewSearch)
	app.Update(escPress)
	if app.currentView != ViewChat {
		t.Fatalf("esc in search ended on %v, want ViewChat (the one allowed parent jump)", app.currentView)
	}

	// Every other view stays on itself when nothing is open.
	for _, v := range []ViewType{ViewTasks, ViewPlans, ViewMemory, ViewQueue, ViewActivity, ViewAgents, ViewKanban, ViewOverwatch} {
		app.setView(v)
		app.Update(escPress)
		if app.currentView != v {
			t.Fatalf("esc with nothing open in %v switched to %v", v, app.currentView)
		}
	}
}

// TestEscContextActivity pins the activity cascade: findings panel -> stay.
func TestEscContextActivity(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewActivity)
	app.Update(escKeyFor("p")) // open findings + drift panel
	if !app.activity.PanelOpen() {
		t.Fatal("premise: findings panel did not open")
	}

	app.Update(escPress)
	if app.activity.PanelOpen() {
		t.Fatal("esc did not close the findings panel")
	}
	if app.currentView != ViewActivity {
		t.Fatalf("esc closing findings switched view to %v, want ViewActivity", app.currentView)
	}
	app.Update(escPress)
	if app.currentView != ViewActivity {
		t.Fatalf("esc with findings closed switched view to %v, want ViewActivity", app.currentView)
	}
}

// TestEscContextAgents pins the agents cascade: sub-view -> list -> stay.
func TestEscContextAgents(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewAgents)
	app.Update(escKeyFor("2")) // approvals sub-view
	if app.agents.subView == agentsViewList {
		t.Fatal("premise: key 2 did not enter a sub-view")
	}

	app.Update(escPress)
	if app.agents.subView != agentsViewList {
		t.Fatalf("esc did not return to the agents list: subView=%v", app.agents.subView)
	}
	if app.currentView != ViewAgents {
		t.Fatalf("esc closing the sub-view switched view to %v, want ViewAgents", app.currentView)
	}
	app.Update(escPress)
	if app.currentView != ViewAgents {
		t.Fatalf("esc on the agents list switched view to %v, want ViewAgents", app.currentView)
	}
}

// TestEscContextKanban pins the kanban cascade: prompt -> detail -> board ->
// stay.
func TestEscContextKanban(t *testing.T) {
	app := newEscApp(t)
	app.setView(ViewKanban)

	// Card detail open.
	app.kanban.subView = kanbanViewDetail
	app.kanban.detailCard = &kanbanCardRow{ID: "card-1"}
	app.Update(escPress)
	if app.kanban.subView != kanbanViewBoard {
		t.Fatalf("esc did not close the kanban detail: subView=%v", app.kanban.subView)
	}
	if app.currentView != ViewKanban {
		t.Fatalf("esc closing detail switched view to %v, want ViewKanban", app.currentView)
	}

	// Comment prompt open on top of the board.
	app.kanban.prompt = kanbanPromptComment
	app.kanban.inputBuf = "draft"
	app.Update(escPress)
	if app.kanban.prompt != kanbanPromptNone {
		t.Fatalf("esc did not cancel the kanban prompt: prompt=%v", app.kanban.prompt)
	}
	if app.kanban.inputBuf != "" {
		t.Fatalf("esc cancelling the prompt left inputBuf=%q", app.kanban.inputBuf)
	}
	if app.currentView != ViewKanban {
		t.Fatalf("esc cancelling prompt switched view to %v, want ViewKanban", app.currentView)
	}

	// Board with nothing open: stay.
	app.Update(escPress)
	if app.currentView != ViewKanban {
		t.Fatalf("esc on the kanban board switched view to %v, want ViewKanban", app.currentView)
	}
}
