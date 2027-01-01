package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Context panel (TUI-C1): a 34-cell column on the right with ONE header row
// (the section's tabs) and a scrolling body. It appears at 120 columns and up;
// below that the toggle reports why it does nothing instead of resizing the
// shell.
//
// The panel is CONTEXTUAL (audit D-01/D-03/D-07): every section defines its
// own small tab set (panelTabsFor) and its body reads only that section's
// state. Session-scoped data (project, session name, pending changes) is only
// presented on ViewChat's tabs; the other sections render their own summaries.
// A section with no tabs (ViewSearch) hides the column so the shell re-tiles.
//
// The bodies are read-only summaries of state the shell already holds: no
// render-time RPC, ever.

// panelTab identifies one context-panel tab.
type panelTab int

const (
	panelTabSession panelTab = iota
	panelTabPlans
	panelTabTools
	panelTabChanges
	panelTabTasks
	panelTabAgents
	panelTabMissions
	panelTabQueue
	panelTabMemory
	panelTabActivity
	panelTabBoard
)

// panelTabLabels are the header labels, lowercase UI text.
var panelTabLabels = map[panelTab]string{
	panelTabSession:  "session",
	panelTabPlans:    "plans",
	panelTabTools:    "tools",
	panelTabChanges:  "changes",
	panelTabTasks:    "tasks",
	panelTabAgents:   "agents",
	panelTabMissions: "missions",
	panelTabQueue:    "queue",
	panelTabMemory:   "memory",
	panelTabActivity: "activity",
	panelTabBoard:    "board",
}

// panelTabLabel returns the lowercase header label for a tab.
func panelTabLabel(t panelTab) string {
	if label, ok := panelTabLabels[t]; ok {
		return label
	}
	return "tab"
}

// panelTabsFor is the per-section tab set in render order (D-01). ViewSearch
// defines no panel, so its panel is hidden and the shell re-tiles.
func panelTabsFor(view ViewType) []panelTab {
	switch view {
	case ViewChat:
		return []panelTab{panelTabSession, panelTabTools, panelTabChanges}
	case ViewPlans:
		return []panelTab{panelTabPlans}
	case ViewTasks:
		return []panelTab{panelTabTasks}
	case ViewAgents:
		return []panelTab{panelTabAgents, panelTabTools}
	case ViewOverwatch:
		return []panelTab{panelTabMissions}
	case ViewQueue:
		return []panelTab{panelTabQueue}
	case ViewMemory:
		return []panelTab{panelTabMemory}
	case ViewActivity:
		return []panelTab{panelTabActivity}
	case ViewKanban:
		return []panelTab{panelTabBoard}
	default:
		return nil
	}
}

// panelTabAllowed reports whether tab is one of the section's tabs.
func panelTabAllowed(view ViewType, tab panelTab) bool {
	for _, t := range panelTabsFor(view) {
		if t == tab {
			return true
		}
	}
	return false
}

// PanelState is the context panel's state. Hidden is the user's choice and
// defaults to false (visible), so an App built without NewApp still shows the
// panel where the shell has room for it; whether the column HAS room is the
// shell's decision (ShellColumns.Panel).
type PanelState struct {
	Hidden bool
	Tab    panelTab
	Scroll int
	// TabByView remembers the last tab used per section so a return to a
	// section lands on the tab the operator left there.
	TabByView map[ViewType]panelTab
	// Focused routes j/k to the panel body instead of the main view; a
	// click inside the column takes focus and esc releases it.
	Focused bool

	// Changes-tab interaction (leaf 05-03). Card is the selected card,
	// Armed the option key the operator picked but has not activated yet
	// (activation is the second, deliberate keystroke), PerFile the
	// per-file list option B opens, and File the row selected there.
	Card    int
	Armed   string
	PerFile bool
	File    int

	// ChangesSessionID keys the App's pendingChanges list to the session
	// that fetched it (D-04): a list fetched for one session is never
	// rendered under another.
	ChangesSessionID string
}

// panelWidth is the panel's rendered width: zero when the user hid it, the
// terminal is narrower than the panel breakpoint, or the current section
// defines no panel.
func (a *App) panelWidth() int {
	if a.panel.Hidden {
		return 0
	}
	if len(panelTabsFor(a.currentView)) == 0 {
		return 0
	}
	return a.cols.Panel
}

// panelViewWidth is the width View() reserves for the panel column. Named
// apart from panelWidth so the sizing pass and the composition read the same
// value by the same name.
func (a *App) panelViewWidth() int { return a.panelWidth() }

// activePanelTabs returns the current section's tab set.
func (a *App) activePanelTabs() []panelTab { return panelTabsFor(a.currentView) }

// activePanelTab resolves the tab the panel is actually showing for the
// current section: the stored tab when the section allows it, else the
// section's first tab. ok is false when the section has no panel at all.
func (a *App) activePanelTab() (panelTab, bool) {
	tabs := panelTabsFor(a.currentView)
	if len(tabs) == 0 {
		return 0, false
	}
	for _, t := range tabs {
		if t == a.panel.Tab {
			return t, true
		}
	}
	return tabs[0], true
}

// panelView renders the context panel at width x height: one styled header
// row, then the scrolled body padded to the column height. Every row starts
// with a 1-cell border-coloured '│' rule inside the panel's 34 cells, so the
// content area is width-1 cells (C4). Body lines carry the PanelBody style
// (textPrimary on surface) so the panel paints one continuous fill (D-08).
func (a *App) panelView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	// Focus indicator (D-04): the left rule paints in the primary role
	// while the panel holds the keys.
	ruleStyle := a.styles.PanelRule
	if a.panel.Focused {
		ruleStyle = ruleStyle.Foreground(ColorPrimary)
	}
	rule := ruleStyle.Render("│")
	contentW := max(width-1, 1)
	body := a.panelBodyLines(contentW)
	bodyH := height - 1

	lines := make([]string, 0, height)
	header := truncateCells(a.panelHeader(), contentW)
	headerPad := max(contentW-ansi.StringWidth(header), 0)
	// The panel header row sits on the surface fill across the full content
	// width; the padding cells carry the same background.
	lines = append(lines, rule+header+a.styles.PanelHeader.Render(strings.Repeat(" ", headerPad)))
	for i := range bodyH {
		if idx := a.panel.Scroll + i; idx < len(body) {
			content := truncateCells(body[idx], contentW)
			pad := max(contentW-ansi.StringWidth(content), 0)
			styled := a.styles.PanelBody.Render(content)
			lines = append(lines, rule+styled+a.styles.PanelHeader.Render(strings.Repeat(" ", pad)))
			continue
		}
		lines = append(lines, rule+a.styles.PanelHeader.Render(strings.Repeat(" ", contentW)))
	}
	return strings.Join(lines, "\n")
}

// panelHeader renders the single-row tab header for the current section. The
// active tab carries the primary role; the rest stay muted.
func (a *App) panelHeader() string {
	tabs := a.activePanelTabs()
	if len(tabs) == 0 {
		return ""
	}
	active, ok := a.activePanelTab()
	parts := make([]string, 0, len(tabs))
	for _, tab := range tabs {
		name := panelTabLabel(tab)
		if ok && tab == active {
			st := a.styles.PanelTabActive
			if a.panel.Focused {
				// Focus indicator (D-04): the active tab is underlined
				// while the panel owns the keys.
				st = st.Underline(true)
			}
			parts = append(parts, st.Render(name))
			continue
		}
		parts = append(parts, a.styles.PanelTab.Render(name))
	}
	return strings.Join(parts, "  ")
}

// panelBodyLines returns the active tab's body lines for a panel of width
// cells. Bodies stay factual: every line is read from state the app already
// holds, never from a render-time RPC. The body is chosen by section first,
// then tab (D-01), so no section ever renders another section's data.
func (a *App) panelBodyLines(width int) []string {
	tab, ok := a.activePanelTab()
	if !ok {
		return nil
	}
	switch tab {
	case panelTabSession:
		return a.panelSessionLines()
	case panelTabPlans:
		return a.panelPlansLines(width)
	case panelTabTasks:
		return a.panelTasksLines(width)
	case panelTabAgents:
		return a.panelAgentsLines(width)
	case panelTabTools:
		return a.panelToolsLines()
	case panelTabChanges:
		return a.panelChangesLines(width)
	case panelTabMissions:
		return a.panelMissionsLines(width)
	case panelTabQueue:
		return a.panelQueueLines(width)
	case panelTabMemory:
		return a.panelMemoryLines(width)
	case panelTabActivity:
		return a.panelActivityLines()
	case panelTabBoard:
		return a.panelBoardLines(width)
	default:
		return nil
	}
}

// panelSessionLines summarises the session context: the bound project and the
// active session. This is the only place the chat session's identity is
// rendered by the panel; every other section has its own data (D-03).
func (a *App) panelSessionLines() []string {
	project := a.currentProjectName
	if project == "" {
		project = "none"
	}
	session := "none"
	if a.currentSession != nil {
		switch {
		case a.currentSession.Description != "":
			session = a.currentSession.Description
		case a.currentSession.Name != "":
			session = a.currentSession.Name
		}
	}
	lines := []string{
		"project: " + project,
		"session: " + session,
	}
	// The plans-view key row is a binding, not state (D-11): phrase it as
	// "key: <binding>" and omit it entirely when nothing is bound.
	if a.clientConfig != nil {
		if k := a.clientConfig.Keybindings.CommandPalette.ViewPlans; k != "" {
			lines = append(lines, "plans key: "+k)
		}
	}
	return lines
}

// panelPlansLines summarises the plan selected in the plans view (D-05): the
// title, state, step progress, phases and any failed-step blockers. A model
// with no selected plan renders an explicit empty state, never a key hint.
func (a *App) panelPlansLines(width int) []string {
	if a.plans == nil {
		return []string{"plans unavailable"}
	}
	sel, ok := a.plans.SelectedPlan()
	if !ok {
		return []string{"no plan selected"}
	}
	state := sel.State
	if state == "" {
		state = "unknown"
	}
	title := sel.Title
	if title == "" {
		title = sel.ID
	}
	lines := wrapChangeCells("title: "+title, max(width, 8))
	lines = append(lines, "state: "+state)
	lines = append(lines, fmt.Sprintf("progress: %d/%d steps", sel.CompletedSteps, sel.TotalSteps))
	lines = append(lines, fmt.Sprintf("phases: %d", len(sel.Phases)))
	if sel.FailedSteps > 0 {
		lines = append(lines, fmt.Sprintf("blockers: %d failed steps", sel.FailedSteps))
	}
	for i, ph := range sel.Phases {
		if i >= 6 {
			lines = append(lines, fmt.Sprintf("… %d more phases", len(sel.Phases)-i))
			break
		}
		name := ph.Name
		if name == "" {
			name = ph.ID
		}
		st := ph.State
		if st == "" {
			st = "unknown"
		}
		row := fmt.Sprintf("· %s · %s %d/%d", name, st, ph.CompletedSteps, ph.TotalSteps)
		if ph.FailedSteps > 0 {
			row += fmt.Sprintf(" · %d failed", ph.FailedSteps)
		}
		lines = append(lines, fitCells(row, width))
	}
	return lines
}

// panelTasksLines summarises the tasks view: row counts, per-state counts
// and the selected task or job.
func (a *App) panelTasksLines(width int) []string {
	if a.tasks == nil {
		return []string{"tasks unavailable"}
	}
	s := a.tasks.PanelSummary()
	lines := []string{
		"view: " + s.ViewMode,
		fmt.Sprintf("tasks: %d", s.Tasks),
		fmt.Sprintf("jobs: %d", s.Jobs),
	}
	keys := make([]string, 0, len(s.ByState))
	for k := range s.ByState {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("%s: %d", k, s.ByState[k]))
	}
	if s.SelectedID != "" {
		row := "selected: " + s.SelectedID
		if s.SelectedName != "" {
			row = "selected: " + s.SelectedName + " · " + s.SelectedState
		}
		lines = append(lines, fitCells(row, width))
	} else {
		lines = append(lines, "selected: none")
	}
	return lines
}

// panelAgentsLines summarises the agents roster: roster size and the selected
// agent.
func (a *App) panelAgentsLines(width int) []string {
	if a.agents == nil {
		return []string{"agents unavailable"}
	}
	s := a.agents.PanelSummary()
	lines := []string{fmt.Sprintf("agents: %d", s.Count)}
	if s.SelectedID != "" {
		lines = append(lines, fitCells("selected: "+s.SelectedID, width))
	} else {
		lines = append(lines, "selected: none")
	}
	return lines
}

// panelToolsLines summarises the tool plane: live acp sessions, queued
// permission relays and the voice leg when one is up (omitted when no voice
// manager is wired — D-11).
func (a *App) panelToolsLines() []string {
	lines := []string{
		fmt.Sprintf("acp sessions: %d", a.acpLive),
		fmt.Sprintf("acp requests: %d", a.acpPermPending),
	}
	if a.voice != nil {
		if line := a.voice.StatusLine(); line != "" {
			lines = append(lines, "voice: "+line)
			return lines
		}
		lines = append(lines, "voice: off")
	}
	return lines
}

// panelMissionsLines summarises the overwatch mission board for the bound
// project: the mission count, any fetch error / loading marker, and a
// bounded row per mission with its phase, step progress and asks.
func (a *App) panelMissionsLines(width int) []string {
	project := a.overwatchProject
	if project == "" {
		project = "all projects"
	}
	lines := []string{
		fitCells("project: "+project, width),
		fmt.Sprintf("missions: %d", len(a.overwatchMissions)),
	}
	if a.overwatchErr != nil {
		lines = append(lines, fitCells("error: "+a.overwatchErr.Error(), width))
	}
	if a.overwatchLoading && len(a.overwatchMissions) == 0 {
		lines = append(lines, "loading: yes")
	}
	for i, m := range a.overwatchMissions {
		if i >= 8 {
			lines = append(lines, fmt.Sprintf("… %d more missions", len(a.overwatchMissions)-i))
			break
		}
		name := m.Name
		if name == "" {
			name = m.GoalID
		}
		st := m.State
		if st == "" {
			st = "unknown"
		}
		row := fmt.Sprintf("· %s · %s", name, st)
		if m.Phase != "" {
			row += " · " + m.Phase
		}
		if m.Total > 0 {
			row += fmt.Sprintf(" %d/%d", m.Done, m.Total)
		}
		if m.Asks > 0 {
			row += fmt.Sprintf(" · asks %d", m.Asks)
		}
		lines = append(lines, fitCells(row, width))
	}
	return lines
}

// panelQueueLines summarises the queue view: job counts, per-state counts
// from the last stats fetch, and the selected job.
func (a *App) panelQueueLines(width int) []string {
	if a.queue == nil {
		return []string{"queue unavailable"}
	}
	s := a.queue.PanelSummary()
	lines := []string{fmt.Sprintf("jobs: %d", s.Jobs)}
	keys := make([]string, 0, len(s.ByState))
	for k := range s.ByState {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("%s: %d", k, s.ByState[k]))
	}
	if s.Dead > 0 {
		lines = append(lines, fmt.Sprintf("dead: %d", s.Dead))
	}
	if s.SelectedID != "" {
		row := "selected: " + s.SelectedID
		if s.SelectedState != "" {
			row += " · " + s.SelectedState
		}
		lines = append(lines, fitCells(row, width))
	} else {
		lines = append(lines, "selected: none")
	}
	return lines
}

// panelMemoryLines summarises the memory view: result count and the selected
// item, plus the pending review count when one is waiting.
func (a *App) panelMemoryLines(width int) []string {
	if a.memory == nil {
		return []string{"memory unavailable"}
	}
	s := a.memory.PanelSummary()
	lines := []string{fmt.Sprintf("results: %d", s.Results)}
	if s.SelectedID != "" {
		row := "selected: " + s.SelectedID
		if s.SelectedType != "" {
			row += " · " + s.SelectedType
		}
		lines = append(lines, fitCells(row, width))
	} else {
		lines = append(lines, "selected: none")
	}
	if a.memoryReviewPending > 0 {
		lines = append(lines, fmt.Sprintf("review pending: %d", a.memoryReviewPending))
	}
	return lines
}

// panelActivityLines summarises the activity feed health: sort mode, live
// tail, dropped rows from the ring and whether a fetch is in flight.
func (a *App) panelActivityLines() []string {
	if a.activity == nil {
		return []string{"activity unavailable"}
	}
	mode := a.activity.SortMode()
	if mode == "" {
		mode = "chrono"
	}
	tail := "off"
	if a.activity.TailOn() {
		tail = "on"
	}
	loading := "no"
	if a.activity.Loading() {
		loading = "yes"
	}
	return []string{
		"sort: " + mode,
		"tail: " + tail,
		fmt.Sprintf("dropped: %d", a.activity.Dropped()),
		"loading: " + loading,
	}
}

// panelBoardLines summarises the kanban board: board/column/card counts and
// the selected board or card.
func (a *App) panelBoardLines(width int) []string {
	if a.kanban == nil {
		return []string{"kanban unavailable"}
	}
	s := a.kanban.PanelSummary()
	lines := []string{
		fmt.Sprintf("boards: %d", s.Boards),
		fmt.Sprintf("columns: %d", s.Columns),
		fmt.Sprintf("cards: %d", s.Cards),
	}
	if s.BoardName != "" {
		lines = append(lines, fitCells("board: "+s.BoardName, width))
	}
	if s.SelectedID != "" {
		lines = append(lines, fitCells("selected: "+s.SelectedID, width))
	}
	return lines
}

// panelChangesLines renders the changes tab: the GUI-C4 change cards (or the
// per-file list when option B opened it), with the zero case owned by
// renderChangeCards' literal empty state. A session-less app renders an
// explicit state instead of another session's leftovers (D-04).
func (a *App) panelChangesLines(width int) []string {
	if a.currentSession == nil {
		return []string{"no active session"}
	}
	if a.panel.ChangesSessionID != "" && a.panel.ChangesSessionID != a.currentSession.ID {
		return []string{changeCardsEmpty}
	}
	if a.panel.PerFile {
		return a.panelChangeFileLines(width)
	}
	return strings.Split(renderChangeCards(a.changeCards(), width), "\n")
}

// openChangesPanel is the ctrl+d entry point (leaf 05-03): it unhides the
// panel, selects the changes tab and takes body focus in one action. The
// fetch runs immediately so the cards appear without waiting for the poll
// tick, and a session-less app says why instead of showing a stale body.
func (a *App) openChangesPanel() tea.Cmd {
	if a.cols.Panel == 0 {
		a.statusMessage = "context panel needs 120 columns"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	if a.currentSession == nil {
		a.statusMessage = "no active session"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	// The changes tab belongs to ViewChat: from any other section ctrl+d
	// returns to chat so the tab is actually valid there (D-01).
	var viewCmd tea.Cmd
	if !panelTabAllowed(a.currentView, panelTabChanges) {
		viewCmd = a.setView(ViewChat)
	}
	wasHidden := a.panel.Hidden
	a.panel.Hidden = false
	a.panel.Tab = panelTabChanges
	if a.panel.TabByView == nil {
		a.panel.TabByView = map[ViewType]panelTab{}
	}
	a.panel.TabByView[a.currentView] = panelTabChanges
	a.panel.Scroll = 0
	// Take panel focus through the single-owner transition so appFocus,
	// column focus and chat focus stay in sync (A-04).
	a.setShellFocus(stopPanel)
	a.resetChangesInteraction()

	fetch := a.refreshPendingChanges()
	if !wasHidden {
		if viewCmd != nil {
			return tea.Batch(viewCmd, fetch)
		}
		return fetch
	}
	// The main pane gains the column, so re-run the size pass the same way
	// the panel toggle does.
	resize := func() tea.Msg {
		return tea.WindowSizeMsg{Width: a.width, Height: a.height}
	}
	cmds := []tea.Cmd{fetch, resize}
	if viewCmd != nil {
		cmds = append([]tea.Cmd{viewCmd}, cmds...)
	}
	return tea.Batch(cmds...)
}

// handlePanelKey answers a key while the panel holds focus. The changes tab
// owns its own card vocabulary; every other tab keeps the plain body
// scroller (j/k move, esc releases focus).
func (a *App) handlePanelKey(key string) (tea.Cmd, bool) {
	if tab, ok := a.activePanelTab(); ok && tab == panelTabChanges {
		if cmd, handled := a.handleChangesPanelKey(key); handled {
			return cmd, true
		}
	}
	switch key {
	case "j", KeyDown:
		a.panelScrollBy(1)
		return nil, true
	case "k", KeyUp:
		a.panelScrollBy(-1)
		return nil, true
	case KeyEsc:
		a.panel.Focused = false
		return nil, true
	}
	return nil, false
}

// panelTabStep cycles the CURRENT section's valid tabs with wrap and resets
// the changes-tab interaction. The keyboard router (Left/Right on the panel
// pane) calls this; a section with no tabs or delta 0 is a no-op.
func (a *App) panelTabStep(delta int) {
	tabs := panelTabsFor(a.currentView)
	if len(tabs) == 0 || delta == 0 {
		return
	}
	cur, ok := a.activePanelTab()
	idx := 0
	if ok {
		for i, t := range tabs {
			if t == cur {
				idx = i
				break
			}
		}
	}
	n := len(tabs)
	next := ((idx+delta)%n + n) % n
	a.selectPanelTab(tabs[next])
	// Even a single-tab wrap resets the changes-tab interaction.
	a.resetChangesInteraction()
}

// selectPanelTab selects a tab in the current section, resetting the scroll
// offset and the changes-tab interaction and remembering the choice per
// section.
func (a *App) selectPanelTab(tab panelTab) {
	cur, ok := a.activePanelTab()
	if ok && cur == tab && a.panel.Tab == tab {
		return
	}
	a.panel.Tab = tab
	a.panel.Scroll = 0
	a.resetChangesInteraction()
	if a.panel.TabByView == nil {
		a.panel.TabByView = map[ViewType]panelTab{}
	}
	a.panel.TabByView[a.currentView] = tab
}

// panelOnSectionChange runs when setView changes the section (D-02/D-13): it
// saves the departing section's tab, clears panel focus, scroll and the
// changes interaction, and selects the arriving section's remembered or first
// tab.
func (a *App) panelOnSectionChange(prev, next ViewType) {
	if prev != next && panelTabAllowed(prev, a.panel.Tab) {
		if a.panel.TabByView == nil {
			a.panel.TabByView = map[ViewType]panelTab{}
		}
		a.panel.TabByView[prev] = a.panel.Tab
	}
	wasPanelFocus := a.panel.Focused || a.appFocus == FocusPanel
	a.panel.Focused = false
	a.panel.Scroll = 0
	a.resetChangesInteraction()
	if wasPanelFocus {
		// The panel lost focus on the section change: sync the other
		// focus stores now instead of waiting for the next keypress (A-04).
		a.setShellFocus(stopViewport)
	}
	tabs := panelTabsFor(next)
	if len(tabs) == 0 {
		return
	}
	tab := tabs[0]
	if remembered, ok := a.panel.TabByView[next]; ok && panelTabAllowed(next, remembered) {
		tab = remembered
	}
	a.panel.Tab = tab
}

// togglePanel flips the context panel. A section with no panel says so
// without touching the hidden flag (D-10); under 120 columns the column has
// no room, so the toggle says so on the status line and changes nothing.
func (a *App) togglePanel() tea.Cmd {
	if len(panelTabsFor(a.currentView)) == 0 {
		a.statusMessage = "no context panel on this section"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	if a.cols.Panel == 0 {
		a.statusMessage = "context panel needs 120 columns"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	a.panel.Hidden = !a.panel.Hidden
	a.panel.Focused = false
	// The main pane gains or loses the column, so re-run the size pass the
	// same way the sidebar toggle does.
	return func() tea.Msg {
		return tea.WindowSizeMsg{Width: a.width, Height: a.height}
	}
}

// panelScrollBy moves the body scroll offset, clamped to the content.
func (a *App) panelScrollBy(delta int) {
	bodyH := a.sectionHeight() - 1
	// Render width is width-1 (the rule cell is not body content); the
	// clamp must use the same width the body renders at (D-09).
	body := a.panelBodyLines(max(a.panelViewWidth()-1, 1))
	a.panel.Scroll = min(max(a.panel.Scroll+delta, 0), max(len(body)-bodyH, 0))
}

// panelTabAt maps an x offset inside the header row to a tab of the current
// section. The first panel cell is the border rule, so tab labels start at
// offset 1; labels past the rendered content width are unreachable (D-11).
func (a *App) panelTabAt(x int) (panelTab, bool) {
	contentW := max(a.panelViewWidth()-1, 1)
	offset := 1
	for _, tab := range a.activePanelTabs() {
		name := panelTabLabel(tab)
		if offset >= 1+contentW {
			break
		}
		visible := len(name)
		if lim := 1 + contentW - offset; visible > lim {
			visible = lim
		}
		if x >= offset && x < offset+visible {
			return tab, true
		}
		offset += len(name) + 2 // the two-space gap between labels
	}
	return 0, false
}
