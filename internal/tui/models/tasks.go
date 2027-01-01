package models

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/tableutil"
	"github.com/bhodgens/meept/internal/tui/types"
)

// TasksModel is the model for the tasks view.
type TasksModel struct {
	rpc              TasksRPCClient
	jobs             []types.Job
	tasks            []types.TaskExtended
	table            table.Model
	selectedJob      *types.Job
	selectedTask     *types.TaskExtended
	width            int
	height           int
	loading          bool
	err              error
	showingHelp      bool
	showingDetail    bool         // Task detail modal
	viewMode         TaskViewMode // jobs vs tasks
	filter           TaskFilter
	currentAgentID   string                          // Current agent ID for FilterMine (for agent-mode clients)
	currentSessionID string                          // Current session ID for FilterMine (for TUI clients)
	expandedTaskIDs  map[string]bool                 // Track which parent tasks are expanded
	taskChildren     map[string][]types.TaskExtended // Map parent ID to children

	// detailSteps are the FRESH steps fetched through ListTaskSteps when
	// the detail modal opens (05-navigation T2; W19: the modal used to
	// render only whatever the task list carried, which went stale).
	// Replaced on every modal open (one user Enter = one fetch); the
	// render reads this cache, never calls RPC per frame.
	detailSteps []types.TaskStepView

	// Restore awareness (leaf 05-navigation/03 T1): armed after a
	// session RESUME; the next TasksUpdateMsg (the fetch the App fires
	// on SessionLoadedMsg) reports this session's non-terminal tasks to
	// the sink exactly once, so interrupted work can be marked instead
	// of vanishing. Cleared on SetCurrentSession (a switch re-arms).
	restorePending bool
	restoreSink    RestoreAwarenessSink
}

// nonTerminalTaskStates is the client-side mirror of
// internal/task.State.IsTerminal plus the in-flight set; a restored
// task in any OTHER state is interrupted work worth surfacing.
var nonTerminalTaskStates = map[string]bool{
	"pending":           true,
	"planning":          true,
	"awaiting_approval": true,
	"executing":         true,
	"testing":           true,
	// HI-4 (leaf 12): blocked is non-terminal parked work — exactly the
	// interrupted work restore awareness must surface.
	"blocked": true,
}

// ArmRestoreAwareness marks the next tasks fetch as a post-restore
// rebuild for the given sink (one-shot; nil sink disarms).
func (m *TasksModel) ArmRestoreAwareness(sink RestoreAwarenessSink) {
	m.restoreSink = sink
	m.restorePending = sink != nil
}

// RestoreFetchCmd returns the tasks-fetch command for the post-restore
// awareness rebuild (the App fires it on a resumed SessionLoadedMsg so
// interrupted work surfaces without the user opening the tasks view).
func (m *TasksModel) RestoreFetchCmd() tea.Cmd {
	return m.fetchTasks
}

// consumeRestoreAwareness fires the armed sink with this session's
// non-terminal tasks on the first fetch after a restore, then disarms.
// Tasks whose linked-session list is known and excludes the current
// session are dropped (never surface another session's work); an empty
// list is "unattributed" and stays visible - the store only omits it
// for tasks no session owns.
func (m *TasksModel) consumeRestoreAwareness(tasks []types.TaskExtended) {
	if !m.restorePending {
		return
	}
	m.restorePending = false
	sink := m.restoreSink
	m.restoreSink = nil
	if sink == nil {
		return
	}
	var stale []types.TaskExtended
	for _, t := range tasks {
		if !nonTerminalTaskStates[t.State] {
			continue
		}
		if m.currentSessionID != "" && len(t.LinkedSessions) > 0 &&
			!slices.Contains(t.LinkedSessions, m.currentSessionID) {
			continue
		}
		stale = append(stale, t)
	}
	sink(RestoreAwareness{SessionID: m.currentSessionID, Tasks: stale})
}

// TaskViewMode selects between jobs, tasks, and lineage view.
type TaskViewMode int

const (
	ViewModeJobs TaskViewMode = iota
	ViewModeTasks
	ViewModeLineage
)

// TaskFilter defines filter options.
type TaskFilter int

const (
	FilterAll TaskFilter = iota
	FilterActive
	FilterMine
	FilterCompleted
	FilterFailed
)

// RestoreAwareness is the set of non-terminal tasks a restored session
// carried when the client reconnected - the pending turns the daemon
// never finished (03-context/01 T4 resume contract consumer).
type RestoreAwareness struct {
	SessionID string
	Tasks     []types.TaskExtended
}

// RestoreAwarenessSink receives the first post-restore tasks fetch so
// the App can mark interrupted work in the chat transcript instead of
// letting pending turns vanish silently (F-ORCH-7).
type RestoreAwarenessSink func(RestoreAwareness)

// TasksRPCClient interface for the tasks model.
type TasksRPCClient interface {
	ListJobs() (*types.JobListResponse, error)
	ListTasksExtended() (*types.TaskExtendedListResponse, error)
	ListTaskSteps(taskID string) (*types.TaskStepsResponse, error)
	IsConnected() bool
}

// NewTasksModel creates a new tasks model.
func NewTasksModel(rpc TasksRPCClient) *TasksModel {
	// Initialize with task columns (7) since default viewMode is ViewModeTasks.
	// SetSize() will adjust column widths; setJobsColumns() switches to 4 job columns.
	columns := []table.Column{
		{Title: "name", Width: 20},
		{Title: ColState, Width: 8},
		{Title: "agent", Width: 12},
		{Title: "steps", Width: 7},
		{Title: "progress", Width: 12},
		{Title: "memory", Width: 10},
		{Title: "updated", Width: 10},
	}

	t := table.New(
		table.WithColumns(columns),
		table.WithFocused(true),
		table.WithHeight(10),
	)

	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(paletteColor("border")).
		BorderBottom(true).
		Bold(true).
		Foreground(paletteColor("primary"))

	s.Selected = s.Selected.
		Foreground(paletteColor("#FFFFFF")). // palette-exempt: literal kept for max-contrast white on primary
		Background(paletteColor("primary")).
		Bold(true)

	t.SetStyles(s)

	return &TasksModel{
		rpc:             rpc,
		table:           t,
		viewMode:        ViewModeTasks, // Default to tasks view
		filter:          FilterAll,
		expandedTaskIDs: make(map[string]bool),
		taskChildren:    make(map[string][]types.TaskExtended),
	}
}

// SetViewMode switches the table between jobs, tasks, and lineage view.
// It installs the matching column set and re-renders the cached rows.
func (m *TasksModel) SetViewMode(mode TaskViewMode) {
	m.viewMode = mode
	m.loading = true
	// Columns and rows must move together: leaving the other mode's columns
	// installed makes the table render the wrong headers and panics when the
	// new rows are longer than the column list.
	m.reflowTable()
}

// SetFilter sets the task filter.
func (m *TasksModel) SetFilter(filter TaskFilter) {
	m.filter = filter
	if m.viewMode == ViewModeTasks {
		m.updateTasksTable()
	}
}

// SetCurrentAgent sets the current agent ID for FilterMine filtering.
// This is used when the client is an agent (e.g., in a multi-agent setup).
func (m *TasksModel) SetCurrentAgent(agentID string) {
	m.currentAgentID = agentID
}

// SetCurrentSession sets the current session ID for FilterMine filtering.
// This is used by the TUI to filter tasks linked to the current session.
func (m *TasksModel) SetCurrentSession(sessionID string) {
	// A session SWITCH (different id) invalidates an armed restore: a
	// fetch in flight for the old session must never fire the new
	// session's notice. Re-setting the SAME id, or the first bind at
	// startup (previous id empty, right after loadSessionImpl armed
	// the resume rebuild), keeps the arm.
	if sessionID != m.currentSessionID && m.currentSessionID != "" {
		m.restorePending = false
		m.restoreSink = nil
	}
	m.currentSessionID = sessionID
}

// buildTaskTree builds parent-child relationships from tasks.
func (m *TasksModel) buildTaskTree(tasks []types.TaskExtended) {
	m.taskChildren = make(map[string][]types.TaskExtended)
	for _, task := range tasks {
		if task.InheritedFrom != "" {
			m.taskChildren[task.InheritedFrom] = append(m.taskChildren[task.InheritedFrom], task)
		}
	}
}

// isTaskCollapsible checks if a task has children (subtasks).
func (m *TasksModel) isTaskCollapsible(taskID string) bool {
	children, ok := m.taskChildren[taskID]
	return ok && len(children) > 0
}

// isTaskExpanded checks if a parent task is currently expanded.
func (m *TasksModel) isTaskExpanded(taskID string) bool {
	return m.expandedTaskIDs[taskID]
}

// toggleTaskExpanded toggles the expanded state of a parent task.
func (m *TasksModel) toggleTaskExpanded(taskID string) {
	m.expandedTaskIDs[taskID] = !m.expandedTaskIDs[taskID]
}

// buildFlatListWithChildren builds a flat list for the table, respecting expanded/collapsed state.
// Parent tasks appear first, followed by their subtasks if expanded.
func (m *TasksModel) buildFlatListWithChildren(tasks []types.TaskExtended) []types.TaskExtended {
	var result []types.TaskExtended

	// Build a map of taskID to task for quick lookup
	taskMap := make(map[string]types.TaskExtended)
	for _, task := range tasks {
		taskMap[task.ID] = task
	}

	// First pass: add all parent tasks (tasks with no InheritedFrom)
	var parents []types.TaskExtended
	for _, task := range tasks {
		if task.InheritedFrom == "" {
			parents = append(parents, task)
		}
	}

	// Second pass: build result with parents and their children (if expanded)
	for _, parent := range parents {
		result = append(result, parent)

		// Add children if parent is expanded
		if m.isTaskExpanded(parent.ID) {
			children := m.taskChildren[parent.ID]
			result = append(result, children...)
		}
	}

	return result
}

// SetSize updates the model dimensions.
func (m *TasksModel) SetSize(width, height int) {
	m.width = width
	m.height = height

	// Account for detail panel and padding.
	tableHeight := max(height-12, 5)

	// Width must be set as well as height: the table's viewport starts at
	// width 0, and a zero-width viewport renders no rows at all (header
	// only, blank body) even when the table holds rows.
	tableutil.Size(&m.table, width, tableHeight)

	m.reflowTable()
}

// reflowTable installs the column set for the current view mode and re-renders
// the cached rows, keeping the selection index where it was. Swapping columns
// clears the table's rows (bubbles/table re-renders them inside SetColumns),
// which also discards the cursor, so the index is carried across by hand.
func (m *TasksModel) reflowTable() {
	cursor := m.table.Cursor()

	m.applyViewColumns()
	m.refreshTable()

	if cursor > 0 {
		m.table.SetCursor(cursor) // clamps to the new row count
	}
}

// applyViewColumns installs the column set that matches the current view mode.
func (m *TasksModel) applyViewColumns() {
	if m.viewMode == ViewModeJobs {
		m.setJobsColumns()
		return
	}
	m.setTasksColumns()
}

func (m *TasksModel) setJobsColumns() {
	// SetColumns re-renders the rows that are already installed, so rows must
	// be cleared first: the previous view mode's rows are longer than the new
	// column list and panic inside bubbles/table. The caller repopulates.
	m.table.SetRows([]table.Row{})

	colWidth := max((m.width-20)/4, 10)
	m.table.SetColumns([]table.Column{
		{Title: "name", Width: colWidth},
		{Title: "schedule", Width: colWidth},
		{Title: "next run", Width: colWidth},
		{Title: "status", Width: 10},
	})
}

func (m *TasksModel) setTasksColumns() {
	// SetColumns re-renders the rows that are already installed, so rows must
	// be cleared first: the previous view mode's rows are longer than the new
	// column list and panic inside bubbles/table. The caller repopulates.
	m.table.SetRows([]table.Row{})

	// Task view columns: Name | State | Agent | Steps | Progress | Memory | Updated
	//
	// The widths come from tableutil.FitWidths, NOT from hand-computed
	// percentages: the old "name gets 22% of width-10, the rest are fixed"
	// plus a floor of 15 on name summed to 74 columns of text while the
	// viewport held only 53 at an 80-col terminal, so bubbles/table rendered
	// a box ~37 columns WIDER than its container and MaxWidth-truncated
	// every cell — which is why the tasks golden showed "██" where
	// renderProgressBar always emits "████████ 2/2" (bughunt M9).
	//
	// min carries the width each column needs to show its OWN value without
	// truncation: the progress column must fit a full 8-cell bar plus " n/m",
	// and the state column a "✓ done" icon label. Proportional shares alone
	// starve them at 80 columns; the elastic columns (name) absorb the
	// remainder instead.
	mins := []int{15, 7, 6, 5, 12, 6, 5}
	weights := []int{22, 8, 12, 7, 12, 10, 10}
	widths := tableutil.FitWidthsMin(
		tableutil.ContentBudget(m.table.Width(), len(mins)), mins, weights,
	)

	m.table.SetColumns([]table.Column{
		{Title: "name", Width: widths[0]},
		{Title: ColState, Width: widths[1]},
		{Title: "agent", Width: widths[2]},
		{Title: "steps", Width: widths[3]},
		{Title: "progress", Width: widths[4]},
		{Title: "memory", Width: widths[5]},
		{Title: "updated", Width: widths[6]},
	})
}

// refreshTable renders the rows that belong to the current view mode.
//
// Rows are always re-derived here rather than written by whichever message
// arrived: update events for one view mode arrive while another mode is
// displayed (a late tasks fetch after switching to jobs), and a row must never
// be written against the other mode's columns.
func (m *TasksModel) refreshTable() {
	if m.viewMode == ViewModeJobs {
		m.updateTable()
		return
	}
	m.updateTasksTable()
}

// restoreCursor keeps the selection on the same row index across table
// rebuilds, clamped to the new row count. Resizes and refreshes rebuild rows on
// every window event, so an unconditional GotoTop would pull the user's
// selection back to the first row each time.
func (m *TasksModel) restoreCursor(rowCount int) {
	if rowCount == 0 {
		return
	}
	if cur := m.table.Cursor(); cur >= 0 && cur < rowCount {
		m.table.SetCursor(cur)
		return
	}
	m.table.GotoTop()
}

// JobsUpdateMsg carries the jobs update.
type JobsUpdateMsg struct {
	Jobs []types.Job
	Err  error
}

// TasksUpdateMsg carries the tasks update.
type TasksUpdateMsg struct {
	Tasks []types.TaskExtended
	Err   error
}

// Init initializes the tasks model.
func (m *TasksModel) Init() tea.Cmd {
	if m.viewMode == ViewModeTasks {
		return m.fetchTasks
	}
	return m.fetchJobs
}

func (m *TasksModel) fetchJobs() tea.Msg {
	resp, err := m.rpc.ListJobs()
	if err != nil {
		return JobsUpdateMsg{Err: err}
	}
	return JobsUpdateMsg{Jobs: resp.Jobs}
}

func (m *TasksModel) fetchTasks() tea.Msg {
	resp, err := m.rpc.ListTasksExtended()
	if err != nil {
		return TasksUpdateMsg{Err: err}
	}
	return TasksUpdateMsg{Tasks: resp.Tasks}
}

// Update handles messages for the tasks view.
func (m *TasksModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case JobsUpdateMsg:
		m.loading = false
		if msg.Err != nil {
			m.err = msg.Err
			return nil
		}
		m.err = nil
		m.jobs = msg.Jobs
		if m.viewMode == ViewModeJobs {
			m.updateTable()
		}
		return nil

	case TasksUpdateMsg:
		m.loading = false
		if msg.Err != nil {
			m.err = msg.Err
			return nil
		}
		m.err = nil
		m.tasks = msg.Tasks
		m.consumeRestoreAwareness(msg.Tasks)
		m.buildTaskTree(msg.Tasks)
		// A tasks fetch can still be in flight when the user switches to the
		// jobs view. Writing task rows while the 4 jobs columns are installed
		// makes the table index past its column slice and panic.
		if m.viewMode != ViewModeJobs {
			m.updateTasksTable()
		}
		return nil

	case tea.KeyPressMsg:
		// Handle detail modal first
		if m.showingDetail {
			if msg.String() == KeyEsc || msg.String() == "q" {
				if cmd, consumed := m.HandleEscape(); consumed {
					return cmd
				}
				m.showingDetail = false
				return nil
			}
			// Other keys in modal could be handled here
			return nil
		}

		if m.showingHelp {
			m.showingHelp = false
			return nil
		}

		switch msg.String() {
		case "r":
			// Refresh
			m.loading = true
			if m.viewMode == ViewModeTasks {
				return m.fetchTasks
			}
			return m.fetchJobs

		case "?":
			m.showingHelp = true
			return nil

		case "]", "[":
			// Cycle view mode: tasks -> jobs -> lineage -> tasks. `]` moves
			// forward, `[` moves back (Tab is the shell's pane cycle).
			back := msg.String() == "["
			switch m.viewMode {
			case ViewModeTasks:
				if back {
					m.SetViewMode(ViewModeLineage)
					return m.fetchTasks
				}
				m.SetViewMode(ViewModeJobs)
				return m.fetchJobs
			case ViewModeJobs:
				if back {
					m.SetViewMode(ViewModeTasks)
					return m.fetchTasks
				}
				m.SetViewMode(ViewModeLineage)
				return m.fetchTasks
			default: // ViewModeLineage
				if back {
					m.SetViewMode(ViewModeJobs)
					return m.fetchJobs
				}
				m.SetViewMode(ViewModeTasks)
				return m.fetchTasks
			}

		case "t":
			// Quick toggle lineage view
			if m.viewMode == ViewModeLineage {
				m.SetViewMode(ViewModeTasks)
				return m.fetchTasks
			}
			m.SetViewMode(ViewModeLineage)
			return m.fetchTasks

		case "f":
			// Cycle through filters
			m.filter = (m.filter + 1) % 5
			if m.viewMode == ViewModeTasks {
				m.updateTasksTable()
			}
			return nil

		case KeyEnter:
			// Open detail modal
			if m.viewMode == ViewModeTasks {
				if len(m.tasks) > 0 {
					idx := m.table.Cursor()
					filtered := m.filterTasks()
					if idx >= 0 && idx < len(filtered) {
						m.selectedTask = &filtered[idx]
						m.showingDetail = true
						// W19 detail freshness (05-navigation T2): open
						// the modal on FRESH steps through the
						// ListTaskSteps seam (previously zero callers).
						// Synchronous on the event-loop goroutine (the
						// daemon is local IPC; same discipline as the
						// tasks fetch), fired once per user Enter --
						// never per render.
						m.refreshDetailSteps()
					}
				}
			} else {
				if len(m.jobs) > 0 {
					idx := m.table.Cursor()
					if idx >= 0 && idx < len(m.jobs) {
						m.selectedJob = &m.jobs[idx]
					}
				}
			}
			return nil

		case KeyEsc:
			cmd, _ := m.HandleEscape()
			return cmd

		case "h":
			// Collapse expanded parent task (h only: left/right are the
			// viewport's section tabs).
			if m.viewMode == ViewModeTasks {
				filtered := m.filterTasks()
				idx := m.table.Cursor()
				if idx >= 0 && idx < len(filtered) {
					task := filtered[idx]
					// Only collapse if this task has children and is expanded
					if m.isTaskCollapsible(task.ID) && m.isTaskExpanded(task.ID) {
						m.toggleTaskExpanded(task.ID)
						m.updateTasksTable()
					}
				}
			}
			return nil

		case "l":
			// Expand collapsed parent task (l only: left/right are the
			// viewport's section tabs).
			if m.viewMode == ViewModeTasks {
				filtered := m.filterTasks()
				idx := m.table.Cursor()
				if idx >= 0 && idx < len(filtered) {
					task := filtered[idx]
					// Only expand if this task has children and is collapsed
					if m.isTaskCollapsible(task.ID) && !m.isTaskExpanded(task.ID) {
						m.toggleTaskExpanded(task.ID)
						m.updateTasksTable()
					}
				}
			}
			return nil

		case "up", "down", "j", "k":
			// Let table handle navigation
			var cmd tea.Cmd
			m.table, cmd = m.table.Update(msg)
			// Update selection as we navigate
			idx := m.table.Cursor()
			if m.viewMode == ViewModeTasks {
				filtered := m.filterTasks()
				if idx >= 0 && idx < len(filtered) {
					m.selectedTask = &filtered[idx]
				}
			} else if idx >= 0 && idx < len(m.jobs) {
				m.selectedJob = &m.jobs[idx]
			}
			return cmd
		}
	}

	// Pass other messages to table
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return cmd
}

// HandleEscape runs the tasks view's Esc cascade innermost-context-first:
// detail modal -> help -> selection. It reports whether anything was closed.
// The app calls this once per Esc (esc_context.go) and leaves the view only
// when nothing was consumed and the view has a parent (it never does).
func (m *TasksModel) HandleEscape() (tea.Cmd, bool) {
	if m.showingDetail {
		m.showingDetail = false
		return nil, true
	}
	if m.showingHelp {
		m.showingHelp = false
		return nil, true
	}
	if m.selectedTask != nil || m.selectedJob != nil {
		m.selectedJob = nil
		m.selectedTask = nil
		return nil, true
	}
	return nil, false
}

func (m *TasksModel) updateTable() {
	rows := make([]table.Row, len(m.jobs))
	for i, job := range m.jobs {
		status := "active"
		if job.Paused {
			status = "paused"
		}

		schedule := job.Schedule
		if schedule == "" {
			schedule = job.Trigger
		}
		if schedule == "" {
			schedule = StatusNA
		}

		nextRun := job.NextRunTime
		if nextRun == "" {
			nextRun = StatusNA
		}

		name := job.Name
		if name == "" {
			name = job.ID
		}

		rows[i] = table.Row{
			types.TruncateString(name, 20),
			types.TruncateString(schedule, 20),
			types.TruncateString(nextRun, 20),
			status,
		}
	}
	tableutil.SetRows(&m.table, rows)
	m.restoreCursor(len(rows))
}

func (m *TasksModel) filterTasks() []types.TaskExtended {
	var filtered []types.TaskExtended

	for _, t := range m.tasks {
		include := false
		switch m.filter {
		case FilterAll:
			include = true
		case FilterActive:
			if t.State == StateExecuting || t.State == "planning" || t.State == StatePending {
				include = true
			}
		case FilterCompleted:
			if t.State == StateCompleted {
				include = true
			}
		case FilterFailed:
			if t.State == StateFailed || t.State == "cancelled" {
				include = true
			}
		case FilterMine:
			// Filter by session (for TUI) or agent (for agent-mode clients).
			// Priority: session > agent > fallback to all assigned tasks.
			switch {
			case m.currentSessionID != "":
				// Check if current session is linked to this task
				if slices.Contains(t.LinkedSessions, m.currentSessionID) {
					include = true
				}
			case m.currentAgentID != "":
				if t.AssignedAgent == m.currentAgentID {
					include = true
				}
			case t.AssignedAgent != "":
				// Fallback: show all assigned tasks
				include = true
			}
		default:
			include = true
		}

		if include {
			filtered = append(filtered, t)
		}
	}

	// Build hierarchical list with children
	m.buildTaskTree(filtered)
	return m.buildFlatListWithChildren(filtered)
}

func (m *TasksModel) updateTasksTable() {
	tasks := m.filterTasks()
	rows := make([]table.Row, len(tasks))

	// The progress column's width is a function of the CURRENT column set
	// (setTasksColumns fits it to the viewport), so read it back rather than
	// re-deriving the layout here.
	progressCol := 0
	for i, c := range m.table.Columns() {
		if c.Title == "progress" {
			progressCol = i
			break
		}
	}
	progressColWidth := 0
	if cols := m.table.Columns(); progressCol < len(cols) {
		progressColWidth = cols[progressCol].Width
	}

	for i, task := range tasks {
		// State with icon
		stateIcon := m.getStateIcon(task.State)

		// Agent name (truncated)
		agent := task.AssignedAgent
		if agent == "" {
			agent = "-"
		}

		// Steps column: completed/total from step data
		stepsStr := "-"
		if len(task.Steps) > 0 {
			completedSteps := 0
			for _, s := range task.Steps {
				if s.State == StateCompleted {
					completedSteps++
				}
			}
			stepsStr = fmt.Sprintf("%d/%d", completedSteps, len(task.Steps))
		} else if task.TotalJobs > 0 {
			stepsStr = fmt.Sprintf("%d/%d", task.CompletedJobs, task.TotalJobs)
		}

		// Progress bar. The bar WIDTH is derived from the column the bar renders
		// into, not fixed at 8: a fixed-width bar plus its " n/m" label needs 12
		// columns, which the column cannot hold inside an 80-col terminal once the
		// sidebar takes its 25 (M9). bubbles/table MaxWidth-truncates the cell
		// from the right, so a fixed bar lost the label and the golden came to
		// read "██" — renderProgressBar's output truncated, with the task counts
		// gone. Scaling the bar keeps the whole cell meaningful at any width: the
		// " n/m" counts always render, the bar takes whatever is left.
		progress := m.renderProgressBar(task.CompletedJobs, task.TotalJobs, progressBarWidth(progressColWidth, task.CompletedJobs, task.TotalJobs))

		// Memory indicators: ⚡refs ⬅inherited
		memRefs := len(task.MemoryRefs)
		inherited := 0
		if task.InheritedFrom != "" {
			inherited = 1 // Simplified; could count actual memories
		}
		memory := fmt.Sprintf("⚡%d⬅%d", memRefs, inherited)

		// Updated time
		updated := m.formatTimeAgo(task.UpdatedAt)

		// Name with indentation and expand/collapse icons
		name := task.Name
		if name == "" {
			name = types.TruncateString(task.ID, 15)
		}

		// Add tree indicators
		if task.InheritedFrom != "" {
			// This is a subtask - indent with tree character
			name = "  └─ " + name
		} else if m.isTaskCollapsible(task.ID) {
			// This is a parent task with children
			if m.isTaskExpanded(task.ID) {
				name = "▼ " + name
			} else {
				name = "▶ " + name
			}
		}

		rows[i] = table.Row{
			types.TruncateString(name, 20),
			stateIcon,
			types.TruncateString(agent, 10),
			stepsStr,
			progress,
			memory,
			updated,
		}
	}
	tableutil.SetRows(&m.table, rows)
	m.restoreCursor(len(rows))
}

func (m *TasksModel) getStateIcon(state string) string {
	switch state {
	case "pending":
		return "○ pend"
	case "planning":
		return "◐ plan"
	case "executing":
		return "● exec"
	case "testing":
		return "◑ test"
	case "blocked":
		return "⦸ blkd" // HI-4: parked on an external condition
	case StateCompleted:
		return "✓ done"
	case "failed":
		return "✗ fail"
	case "cancelled":
		return "⊘ stop"
	default:
		return "? " + types.TruncateString(state, 4)
	}
}

// progressBarWidth returns how many cells of bar renderProgressBar may draw
// inside a progress column of colWidth cells, given the counts.
//
// renderProgressBar always emits "<bar> <completed>/<total>", so the label
// (" 2/2" is 4 cells; counts grow with the task count) is not optional — if
// the bar takes the whole column, bubbles/table MaxWidth-truncates the tail
// and the counts vanish, which is the truncated cell the golden captured. The
// bar gets whatever the label leaves; below one cell the bar is dropped
// entirely so the label still renders in full.
func progressBarWidth(colWidth, completed, total int) int {
	label := 1 + len(fmt.Sprintf("%d/%d", completed, total)) // space + "n/m"
	bar := colWidth - label
	if bar < 1 {
		return 0
	}
	// Keep a full bar well under the column at wide sizes rather than
	// stretching a 2/2 task across 40 cells.
	const maxBar = 8
	return min(bar, maxBar)
}

func (m *TasksModel) renderProgressBar(completed, total, width int) string {
	if total == 0 {
		return strings.Repeat("░", width)
	}

	filledWidth := (completed * width) / total
	emptyWidth := width - filledWidth

	if filledWidth > width {
		filledWidth = width
		emptyWidth = 0
	}

	bar := strings.Repeat("█", filledWidth) + strings.Repeat("░", emptyWidth)
	return fmt.Sprintf("%s %d/%d", bar, completed, total)
}

func (m *TasksModel) formatTimeAgo(timestamp string) string {
	// Simplified time formatting
	// In production, parse the timestamp and calculate relative time
	if timestamp == "" {
		return StatusNA
	}
	// Just return last few chars for now
	if len(timestamp) > 5 {
		return types.TruncateString(timestamp[len(timestamp)-8:], 8)
	}
	return timestamp
}

// View renders the tasks view.
func (m *TasksModel) View() string {
	// Task detail modal overlay
	if m.showingDetail && m.selectedTask != nil {
		return m.renderTaskDetailModal()
	}

	if m.showingHelp {
		return m.renderHelp()
	}

	// Lineage view has its own renderer
	if m.viewMode == ViewModeLineage {
		return m.renderLineageView()
	}

	// Check for loading/error based on view mode
	isEmpty := (m.viewMode == ViewModeTasks && len(m.tasks) == 0) ||
		(m.viewMode == ViewModeJobs && len(m.jobs) == 0)

	if m.loading && isEmpty {
		return m.renderLoading()
	}

	if m.err != nil && isEmpty {
		return m.renderError()
	}

	var b strings.Builder

	// Header with view mode toggle and filter
	b.WriteString(m.renderHeader())
	b.WriteString("\n")

	// Table
	tableStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("border"))

	b.WriteString(tableStyle.Render(m.table.View()))
	b.WriteString("\n")

	// Detail panel (preview, not full modal)
	b.WriteString("\n")
	switch {
	case m.viewMode == ViewModeTasks && m.selectedTask != nil:
		b.WriteString(m.renderTaskPreview())
	case m.viewMode == ViewModeJobs && m.selectedJob != nil:
		b.WriteString(m.renderJobDetail())
	default:
		b.WriteString(m.renderEmptyDetail())
	}

	// Help hint
	//
	// The hint is 104 columns of literal text and the table beside it is 53;
	// lipgloss pads a style block to its widest line, so a bare Render made
	// the whole view 104 wide and the sidebar join pushed it to 155 — past
	// the 80-column terminal (M9). Wrapping to the container keeps every
	// hint readable inside the panel instead of overflowing the screen.
	//
	// No MarginTop here either: a margin block pads EVERY line to the block's
	// widest content, which materialized a full-width blank pad row. The
	// separating blank line is written explicitly above.
	hintStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Width(m.width).
		MaxWidth(m.width)

	// The detail panel above ends without a trailing newline, so the hint is
	// separated explicitly: without it the two render as ONE line (a
	// 51-column border edge followed by a 55-column hint = 106 columns), and
	// the whole view inherits that width (M9).
	b.WriteString("\n")

	if m.viewMode == ViewModeTasks {
		b.WriteString(hintStyle.Render("r: refresh | [/]: jobs view | t: lineage | f: filter | h/l: collapse/expand | enter: details | ?: help"))
	} else {
		b.WriteString(hintStyle.Render("r: refresh | [/]: lineage view | enter: select | ?: help"))
	}

	return b.String()
}

func (m *TasksModel) renderHeader() string {
	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary"))

	modeStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Background(paletteColor("surfaceAlt")).
		Padding(0, 1)

	activeStyle := lipgloss.NewStyle().
		Foreground(paletteColor("#FFFFFF")). // palette-exempt: literal kept for max-contrast white on primary
		Background(paletteColor("primary")).
		Bold(true).
		Padding(0, 1)

	filterStyle := lipgloss.NewStyle().
		Foreground(paletteColor("warning")).
		Padding(0, 1)

	var title string
	var tabs string

	switch m.viewMode {
	case ViewModeTasks:
		title = titleStyle.Render("tasks")
		tabs = activeStyle.Render("tasks") + " " + modeStyle.Render("jobs") + " " + modeStyle.Render("lineage")
	case ViewModeLineage:
		title = titleStyle.Render("task lineage")
		tabs = modeStyle.Render("tasks") + " " + modeStyle.Render("jobs") + " " + activeStyle.Render("lineage")
	default:
		title = titleStyle.Render("scheduled jobs")
		tabs = modeStyle.Render("tasks") + " " + activeStyle.Render("jobs") + " " + modeStyle.Render("lineage")
	}

	// Filter indicator
	filterText := ""
	if m.viewMode == ViewModeTasks {
		switch m.filter {
		case FilterAll:
			filterText = filterStyle.Render("[all]")
		case FilterActive:
			filterText = filterStyle.Render("[active]")
		case FilterMine:
			filterText = filterStyle.Render("[mine]")
		case FilterCompleted:
			filterText = filterStyle.Render("[completed]")
		case FilterFailed:
			filterText = filterStyle.Render("[failed]")
		}
	}

	// Layout: Title [tabs] [filter]
	header := lipgloss.JoinHorizontal(
		lipgloss.Left,
		title,
		"  ",
		tabs,
		"  ",
		filterText,
	)

	return header
}

func (m *TasksModel) renderTaskPreview() string {
	task := m.selectedTask
	if task == nil {
		return m.renderEmptyDetail()
	}

	panelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("primary")).
		Padding(0, 1).
		Width(m.width - 4)

	labelStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Width(12)

	valueStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textPrimary"))

	memStyle := lipgloss.NewStyle().
		Foreground(paletteColor("warning"))

	// Quick preview
	var content strings.Builder

	content.WriteString(labelStyle.Render("id:"))
	content.WriteString(valueStyle.Render(types.TruncateString(task.ID, 40)))
	content.WriteString("\n")

	if task.Description != "" {
		content.WriteString(labelStyle.Render("desc:"))
		content.WriteString(valueStyle.Render(types.TruncateString(task.Description, 50)))
		content.WriteString("\n")
	}

	// Memory context summary
	memRefs := len(task.MemoryRefs)
	createdMems := len(task.CreatedMemories)
	inherited := ""
	if task.InheritedFrom != "" {
		inherited = fmt.Sprintf("from %s", types.TruncateString(task.InheritedFrom, 20))
	}

	content.WriteString(labelStyle.Render("memory:"))
	content.WriteString(memStyle.Render(fmt.Sprintf("⚡%d refs  📝%d created  %s", memRefs, createdMems, inherited)))
	content.WriteString("\n")

	// Stats: models used, error count
	if len(task.ModelsUsed) > 0 {
		models := strings.Join(task.ModelsUsed, ", ")
		if len(models) > 40 {
			models = models[:37] + "..."
		}
		content.WriteString(labelStyle.Render("models:"))
		content.WriteString(valueStyle.Render(models))
		content.WriteString("\n")
	}

	if task.ErrorCount > 0 {
		content.WriteString(labelStyle.Render("errors:"))
		content.WriteString(lipgloss.NewStyle().Foreground(paletteColor("error")).Render(fmt.Sprintf("%d", task.ErrorCount)))
		content.WriteString("\n")
	}

	// Child tasks with progress
	if len(task.ChildTasks) > 0 {
		content.WriteString(labelStyle.Render("children:"))
		for i, child := range task.ChildTasks {
			prefix := "├─"
			if i == len(task.ChildTasks)-1 {
				prefix = "└─"
			}
			percent := child.Progress()
			name := types.TruncateString(child.Name, 18)
			fmt.Fprintf(&content, "    %s %s (%.0f%%)\n", prefix, name, percent)
		}
	}

	return panelStyle.Render(content.String())
}

func (m *TasksModel) renderLoading() string {
	style := lipgloss.NewStyle().
		Width(m.width-4).
		Align(lipgloss.Center).
		Padding(4, 0)

	return style.Render("loading jobs...")
}

func (m *TasksModel) renderError() string {
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("error")).
		Padding(1, 2).
		Width(m.width - 4)

	errMsg := "unknown error"
	if m.err != nil {
		errMsg = fmt.Sprintf("%v", m.err)
	}

	return style.Render(
		lipgloss.NewStyle().Foreground(paletteColor("error")).Bold(true).Render("error") +
			"\n\n" +
			errMsg +
			"\n\n" +
			lipgloss.NewStyle().Foreground(paletteColor("textMuted")).Render("press 'r' to refresh"),
	)
}

func (m *TasksModel) renderJobDetail() string {
	job := m.selectedJob

	panelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("primary")).
		Padding(1, 2).
		Width(m.width - 4)

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary"))

	labelStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Width(14)

	valueStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textPrimary"))

	statusColor := paletteHex("success") // Green
	if job.Paused {
		statusColor = paletteHex("warning") // Amber
	}
	statusStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(statusColor)).
		Bold(true)

	status := "active"
	if job.Paused {
		status = "paused"
	}

	content := titleStyle.Render("job detail") + "\n\n"

	name := job.Name
	if name == "" {
		name = job.ID
	}
	content += labelStyle.Render("name:") + valueStyle.Render(name) + "\n"
	content += labelStyle.Render("id:") + valueStyle.Render(job.ID) + "\n"
	content += labelStyle.Render("status:") + statusStyle.Render(status) + "\n"

	schedule := job.Schedule
	if schedule == "" {
		schedule = job.Trigger
	}
	if schedule == "" {
		schedule = StatusNA
	}
	content += labelStyle.Render("schedule:") + valueStyle.Render(schedule) + "\n"

	nextRun := job.NextRunTime
	if nextRun == "" {
		nextRun = StatusNA
	}
	content += labelStyle.Render("next run:") + valueStyle.Render(nextRun) + "\n"

	lastResult := job.LastResult
	if lastResult == "" {
		lastResult = StatusNA
	}
	content += labelStyle.Render("last result:") + valueStyle.Render(lastResult) + "\n"

	if job.Action != "" {
		content += labelStyle.Render("action:") + valueStyle.Render(job.Action) + "\n"
	}

	return panelStyle.Render(content)
}

func (m *TasksModel) renderEmptyDetail() string {
	panelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("border")).
		Padding(1, 2).
		// Cap the border, not just the content: lipgloss sizes a bordered
		// block to max(content, Width)+padding, so a Width that exceeds the
		// container is clamped by Width while a longer CONTENT line is not
		// — the block then grows past its parent and, joined against the
		// sidebar, past the terminal (M9). MaxWidth is the outer bound.
		Width(max(m.width-4, 1)).
		MaxWidth(max(m.width-4, 1))

	content := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Italic(true).
		Render("select a job to view details")

	return panelStyle.Render(content)
}

// refreshDetailSteps fetches FRESH steps for the selected task through
// the ListTaskSteps seam (05-navigation T2; W19). Called once per modal
// open on the Update goroutine; a fetch error leaves the modal on the
// task-list copy (honest degradation, no crash).
func (m *TasksModel) refreshDetailSteps() {
	m.detailSteps = nil
	if m.selectedTask == nil || m.rpc == nil || !m.rpc.IsConnected() {
		return
	}
	resp, err := m.rpc.ListTaskSteps(m.selectedTask.ID)
	if err != nil || resp == nil {
		return
	}
	m.detailSteps = resp.Steps
}

// OpenTaskDetailByID opens the detail modal for a task id directly
// (05-navigation T2: the chat task-chip's Enter lands here through the
// App). The row resolves from the loaded task list; an unknown id
// still opens the modal and fetches its steps, so the detail is never
// an empty shell.
func (m *TasksModel) OpenTaskDetailByID(taskID string) {
	if taskID == "" {
		return
	}
	m.selectedTask = nil
	for i := range m.tasks {
		if m.tasks[i].ID == taskID {
			m.selectedTask = &m.tasks[i]
			break
		}
	}
	if m.selectedTask == nil {
		m.selectedTask = &types.TaskExtended{
			Task: types.Task{ID: taskID, Name: taskID},
		}
	}
	m.showingDetail = true
	m.refreshDetailSteps()
	if m.viewMode != ViewModeTasks {
		m.SetViewMode(ViewModeTasks)
	}
}

func (m *TasksModel) renderTaskDetailModal() string {
	task := m.selectedTask
	if task == nil {
		return ""
	}

	// Modal style - centered overlay
	modalWidth := min(m.width-8, 80)

	modalStyle := lipgloss.NewStyle().
		Border(lipgloss.DoubleBorder()).
		BorderForeground(paletteColor("primary")).
		Padding(1, 2).
		Width(modalWidth)

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary")).
		MarginBottom(1)

	sectionStyle := lipgloss.NewStyle().
		Foreground(paletteColor("warning")).
		Bold(true).
		MarginTop(1)

	labelStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Width(14)

	valueStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textPrimary"))

	statusColor := m.getStateColor(task.State)
	statusStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(statusColor)).
		Bold(true)

	var content strings.Builder

	// Title
	name := task.Name
	if name == "" {
		name = task.ID
	}
	content.WriteString(titleStyle.Render("task: " + types.TruncateString(name, 50)))
	content.WriteString("\n\n")

	// Basic info
	content.WriteString(labelStyle.Render("id:"))
	content.WriteString(valueStyle.Render(task.ID))
	content.WriteString("\n")

	content.WriteString(labelStyle.Render("state:"))
	content.WriteString(statusStyle.Render(m.getStateIcon(task.State)))
	content.WriteString("\n")

	if task.AssignedAgent != "" {
		content.WriteString(labelStyle.Render("agent:"))
		content.WriteString(valueStyle.Render(task.AssignedAgent))
		content.WriteString("\n")
	}

	content.WriteString(labelStyle.Render("created:"))
	content.WriteString(valueStyle.Render(task.CreatedAt))
	content.WriteString("\n")

	content.WriteString(labelStyle.Render("updated:"))
	content.WriteString(valueStyle.Render(task.UpdatedAt))
	content.WriteString("\n\n")

	// Progress section
	content.WriteString(labelStyle.Render("progress:"))
	progress := m.renderProgressBar(task.CompletedJobs, task.TotalJobs, 20)
	percent := float64(0)
	if task.TotalJobs > 0 {
		percent = float64(task.CompletedJobs) / float64(task.TotalJobs) * 100
	}
	content.WriteString(valueStyle.Render(fmt.Sprintf("%s (%.0f%%)", progress, percent)))
	content.WriteString("\n")

	completedStyle := lipgloss.NewStyle().Foreground(paletteColor("success"))
	failedStyle := lipgloss.NewStyle().Foreground(paletteColor("error"))
	pendingStyle := lipgloss.NewStyle().Foreground(paletteColor("textMuted"))

	pending := max(task.TotalJobs-task.CompletedJobs-task.FailedJobs, 0)

	content.WriteString("              ")
	content.WriteString(completedStyle.Render(fmt.Sprintf("✓ %d completed", task.CompletedJobs)))
	content.WriteString("  ")
	content.WriteString(pendingStyle.Render(fmt.Sprintf("○ %d pending", pending)))
	content.WriteString("  ")
	content.WriteString(failedStyle.Render(fmt.Sprintf("✗ %d failed", task.FailedJobs)))
	content.WriteString("\n")

	// Steps section. Fresh ListTaskSteps output (detailSteps) wins;
	// the task-list copy is the fallback (05-navigation T2; W19).
	detailSteps := task.Steps
	if len(m.detailSteps) > 0 {
		detailSteps = m.detailSteps
	}
	if len(detailSteps) > 0 {
		content.WriteString("\n")
		content.WriteString(sectionStyle.Render("─── steps ───"))
		content.WriteString("\n")

		agentStyle := lipgloss.NewStyle().
			Foreground(paletteColor("info")).
			Bold(true)

		for _, step := range detailSteps {
			// Line 1: seq. [agent] description  state_icon state_label
			stepIcon := m.getStepStateIcon(step.State)
			stepLabel := m.getStepStateLabel(step.State)
			stepColor := m.getStepStateColor(step.State)
			stepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(stepColor))

			agentLabel := ""
			if step.AgentID != "" {
				agentLabel = agentStyle.Render(fmt.Sprintf("[%s]", step.AgentID))
			}

			desc := step.Description
			maxDescLen := max(modalWidth-30, 20)
			if len(desc) > maxDescLen {
				desc = desc[:maxDescLen-3] + "..."
			}

			revisionBadge := ""
			if step.RevisionCount > 0 {
				revisionBadge = lipgloss.NewStyle().
					Foreground(paletteColor("warning")).
					Render(fmt.Sprintf(" (rev %d)", step.RevisionCount))
			}

			fmt.Fprintf(&content, " %d. %s %s%s  %s",
				step.Sequence,
				agentLabel,
				valueStyle.Render(desc),
				revisionBadge,
				stepStyle.Render(stepIcon+" "+stepLabel))
			content.WriteString("\n")

			// Line 2: progress bar  percent%  (blocked indicator)
			stepPercent := m.getStepPercent(step.State)
			barWidth := 20
			filled := int(stepPercent / 100 * float64(barWidth))
			empty := barWidth - filled
			if filled > barWidth {
				filled = barWidth
				empty = 0
			}
			bar := strings.Repeat("█", filled) + strings.Repeat("░", empty)

			blockedIndicator := ""
			if step.State == "pending" && len(step.DependsOn) > 0 {
				blockedIndicator = pendingStyle.Render("  (blocked)")
			}

			fmt.Fprintf(&content, "    %s %3.0f%%%s",
				stepStyle.Render(bar),
				stepPercent,
				blockedIndicator)
			content.WriteString("\n")
		}
	} else if task.StepsError != "" {
		// task.get sets steps_error when the step listing failed (G-04 /
		// R3-07). Render it instead of an empty steps section, so a degraded
		// read cannot be mistaken for a task with zero steps. When steps are
		// present they win (fresh detailSteps first) and the stale list
		// marker is not shown.
		content.WriteString("\n")
		content.WriteString(sectionStyle.Render("─── steps ───"))
		content.WriteString("\n")
		content.WriteString(pendingStyle.Render("steps unavailable: " + task.StepsError))
		content.WriteString("\n")
	}

	// Memory Context section
	content.WriteString("\n")
	content.WriteString(sectionStyle.Render("─── memory context ───"))
	content.WriteString("\n")

	if task.InheritedFrom != "" {
		content.WriteString(labelStyle.Render("inherited:"))
		content.WriteString(valueStyle.Render(task.InheritedFrom))
		content.WriteString("\n")
	}

	if len(task.MemoryRefs) > 0 {
		content.WriteString(labelStyle.Render("memory refs:"))
		refs := strings.Join(task.MemoryRefs, ", ")
		if len(refs) > 50 {
			refs = refs[:47] + "..."
		}
		content.WriteString(valueStyle.Render(refs))
		content.WriteString("\n")
	}

	if task.ContextQuery != "" {
		content.WriteString(labelStyle.Render("query:"))
		content.WriteString(valueStyle.Render(fmt.Sprintf("%q", task.ContextQuery)))
		content.WriteString("\n")
	}

	if len(task.CreatedMemories) > 0 {
		content.WriteString(labelStyle.Render("created:"))
		mems := strings.Join(task.CreatedMemories, ", ")
		if len(mems) > 50 {
			mems = mems[:47] + "..."
		}
		content.WriteString(valueStyle.Render(mems))
		content.WriteString("\n")
	}

	// Linked Sessions section
	if len(task.LinkedSessions) > 0 {
		content.WriteString("\n")
		content.WriteString(sectionStyle.Render("─── linked sessions ───"))
		content.WriteString("\n")
		for _, sess := range task.LinkedSessions {
			content.WriteString("  • ")
			content.WriteString(valueStyle.Render(sess))
			content.WriteString("\n")
		}
	}

	// Footer
	content.WriteString("\n")
	footerStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Italic(true)
	content.WriteString(footerStyle.Render("[esc/q] close"))

	return modalStyle.Render(content.String())
}

func (m *TasksModel) getStateColor(state string) string {
	switch state {
	case StatePending:
		return paletteHex("textMuted") // Gray
	case "planning":
		return paletteHex("warning") // Amber
	case "executing":
		return "#3B82F6" // Blue
	case "testing":
		return "#8B5CF6" // Purple
	case "blocked":
		// HI-4: parked, waiting on an external condition — amber like planning.
		return paletteHex("warning") // Amber
	case StateCompleted:
		return paletteHex("success") // Green
	case StateFailed:
		return paletteHex("error") // Red
	case "cancelled":
		return paletteHex("textMuted") // Gray
	default:
		return paletteHex("textMuted")
	}
}

func (m *TasksModel) getStepStateIcon(state string) string {
	switch state {
	case StatePending:
		return "○"
	case StateReady:
		return "◌"
	case "scheduled":
		return "◐"
	case StateRunning:
		return "●"
	case StateReviewing:
		return "🔍"
	case StateApproved:
		return "✔"
	case StateRejected:
		return "✎"
	case StateCompleted:
		return "✓"
	case StateFailed:
		return "✗"
	case "skipped":
		return "⊘"
	default:
		return "?"
	}
}

func (m *TasksModel) getStepStateLabel(state string) string {
	switch state {
	case StatePending:
		return "pend"
	case StateReady:
		return StateReady
	case "scheduled":
		return "sched"
	case StateRunning:
		return "exec"
	case StateReviewing:
		return "rev"
	case StateApproved:
		return "ok"
	case StateRejected:
		return "fix"
	case StateCompleted:
		return "done"
	case StateFailed:
		return "fail"
	case "skipped":
		return "skip"
	default:
		return state
	}
}

func (m *TasksModel) getStepStateColor(state string) string {
	switch state {
	case "pending":
		return paletteHex("textMuted")
	case StateReady:
		return paletteHex("warning")
	case "scheduled":
		return paletteHex("warning")
	case "running":
		return "#3B82F6"
	case StateReviewing:
		return "#8B5CF6"
	case StateApproved:
		return paletteHex("success")
	case StateRejected:
		return paletteHex("warning")
	case StateCompleted:
		return paletteHex("success")
	case "failed":
		return paletteHex("error")
	case "skipped":
		return paletteHex("textMuted")
	default:
		return paletteHex("textMuted")
	}
}

func (m *TasksModel) getStepPercent(state string) float64 {
	switch state {
	case StateCompleted, StateApproved:
		return 100
	case "running", StateReviewing:
		return 50
	case "failed", StateRejected:
		return 100
	default:
		return 0
	}
}

// renderLineageView renders the task lineage tree view.
func (m *TasksModel) renderLineageView() string {
	// Fetch tasks if empty
	if len(m.tasks) == 0 {
		if m.loading {
			return m.renderLoading()
		}
		if m.err != nil {
			return m.renderError()
		}
		// No tasks and no error — show empty state
		emptyStyle := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(paletteColor("border")).
			Padding(1, 2).
			Width(m.width - 4)
		return emptyStyle.Render(
			lipgloss.NewStyle().Foreground(paletteColor("textMuted")).Italic(true).Render("no tasks with lineage information"),
		)
	}

	var b strings.Builder

	// Header
	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary"))

	modeStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		Background(paletteColor("surfaceAlt")).
		Padding(0, 1)

	activeStyle := lipgloss.NewStyle().
		Foreground(paletteColor("#FFFFFF")). // palette-exempt: literal kept for max-contrast white on primary
		Background(paletteColor("primary")).
		Bold(true).
		Padding(0, 1)

	tabs := modeStyle.Render("tasks") + " " + modeStyle.Render("jobs") + " " + activeStyle.Render("lineage")
	b.WriteString(titleStyle.Render("task lineage"))
	b.WriteString("  ")
	b.WriteString(tabs)
	b.WriteString("\n\n")

	// Build the tree from tasks
	// Root tasks have no InheritedFrom, children reference their parent
	parentTasks := make(map[string][]types.TaskExtended) // parent ID -> children
	rootTasks := make([]types.TaskExtended, 0)
	taskMap := make(map[string]types.TaskExtended)

	for _, task := range m.tasks {
		taskMap[task.ID] = task
		if task.InheritedFrom == "" {
			rootTasks = append(rootTasks, task)
		} else {
			parentTasks[task.InheritedFrom] = append(parentTasks[task.InheritedFrom], task)
		}
	}

	// Render tree
	panelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("primary")).
		Padding(1, 2).
		Width(m.width - 4)

	if len(rootTasks) == 0 {
		b.WriteString(panelStyle.Render(
			lipgloss.NewStyle().Foreground(paletteColor("textMuted")).Italic(true).Render("no tasks with lineage information"),
		))
	} else {
		var treeContent strings.Builder
		for i, root := range rootTasks {
			if i > 0 {
				treeContent.WriteString("\n")
			}
			m.renderTaskNode(&treeContent, root, parentTasks, "", true, i == len(rootTasks)-1)
		}
		b.WriteString(panelStyle.Render(treeContent.String()))
	}

	// Footer hints
	hintStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textMuted")).
		MarginTop(1)
	b.WriteString(hintStyle.Render("[/]: tasks view | t: toggle | r: refresh | enter: details | ?: help"))

	return b.String()
}

// renderTaskNode renders a single task node in the lineage tree.
func (m *TasksModel) renderTaskNode(b *strings.Builder, task types.TaskExtended, parentTasks map[string][]types.TaskExtended, prefix string, isRoot, isLast bool) {
	stateIcon := m.getStateIcon(task.State)
	stateColor := m.getStateColor(task.State)
	stateStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(stateColor))

	nameStyle := lipgloss.NewStyle().Foreground(paletteColor("textPrimary"))
	memStyle := lipgloss.NewStyle().Foreground(paletteColor("warning"))
	mutedStyle := lipgloss.NewStyle().Foreground(paletteColor("textMuted"))

	// Task name
	name := task.Name
	if name == "" {
		name = types.TruncateString(task.ID, 20)
	}
	name = fmt.Sprintf("%q", name)

	// Connector for non-root nodes
	connector := ""
	if !isRoot {
		if isLast {
			connector = prefix + "└── "
		} else {
			connector = prefix + "├── "
		}
	}

	// Render task line
	b.WriteString(connector)
	b.WriteString(stateStyle.Render(stateIcon))
	b.WriteString(" ")
	b.WriteString(nameStyle.Render(name))
	b.WriteString(" ")
	b.WriteString(stateStyle.Render(task.State))

	// Show progress if applicable
	if task.TotalJobs > 0 {
		percent := float64(task.CompletedJobs) / float64(task.TotalJobs) * 100
		b.WriteString(mutedStyle.Render(fmt.Sprintf(" (%.0f%%)", percent)))
	}
	b.WriteString("\n")

	// Memory info line
	memRefs := len(task.MemoryRefs)
	createdMems := len(task.CreatedMemories)
	if memRefs > 0 || createdMems > 0 || task.InheritedFrom != "" {
		childPrefix := prefix + "│   "
		if isRoot {
			childPrefix = ""
		} else if isLast {
			childPrefix = prefix + "    "
		}

		var memParts []string
		if task.InheritedFrom != "" {
			parent := types.TruncateString(task.InheritedFrom, 20)
			memParts = append(memParts, mutedStyle.Render("inherited from: ")+memStyle.Render(parent))
		}
		if memRefs > 0 {
			refs := strings.Join(task.MemoryRefs, ", ")
			if len(refs) > 30 {
				refs = refs[:27] + "..."
			}
			memParts = append(memParts, memStyle.Render(fmt.Sprintf("refs: %s", refs)))
		}
		if createdMems > 0 {
			refs := strings.Join(task.CreatedMemories, ", ")
			if len(refs) > 30 {
				refs = refs[:27] + "..."
			}
			memParts = append(memParts, memStyle.Render(fmt.Sprintf("created: %s", refs)))
		}

		if len(memParts) > 0 {
			b.WriteString(childPrefix + strings.Join(memParts, " | ") + "\n")
		}
	}

	// Render children
	children := parentTasks[task.ID]
	childPrefix := prefix + "│   "
	if isRoot {
		childPrefix = "│   "
	} else if isLast {
		childPrefix = prefix + "    "
	}

	for j, child := range children {
		m.renderTaskNode(b, child, parentTasks, childPrefix, false, j == len(children)-1)
	}
}

func (m *TasksModel) renderHelp() string {
	panelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(paletteColor("primary")).
		Padding(2, 4).
		Width(m.width - 4)

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary")).
		MarginBottom(1)

	sectionStyle := lipgloss.NewStyle().
		Foreground(paletteColor("warning")).
		Bold(true).
		MarginTop(1)

	keyStyle := lipgloss.NewStyle().
		Foreground(paletteColor("warning")).
		Bold(true).
		Width(12)

	descStyle := lipgloss.NewStyle().
		Foreground(paletteColor("textPrimary"))

	content := titleStyle.Render("tasks view help") + "\n\n"

	content += sectionStyle.Render("navigation") + "\n"
	content += keyStyle.Render("up/k") + descStyle.Render("move cursor up") + "\n"
	content += keyStyle.Render("down/j") + descStyle.Render("move cursor down") + "\n"
	content += keyStyle.Render("enter") + descStyle.Render("open task detail modal") + "\n"
	content += keyStyle.Render("esc") + descStyle.Render("close modal / clear selection") + "\n"

	content += "\n" + sectionStyle.Render("view controls") + "\n"
	content += keyStyle.Render("[/]") + descStyle.Render("cycle tasks/jobs/lineage views") + "\n"
	content += keyStyle.Render("t") + descStyle.Render("toggle lineage view") + "\n"
	content += keyStyle.Render("f") + descStyle.Render("cycle through filters (all/active/mine/done/failed)") + "\n"
	content += keyStyle.Render("r") + descStyle.Render("refresh data") + "\n"
	content += keyStyle.Render("h/l") + descStyle.Render("collapse/expand task tree") + "\n"
	content += keyStyle.Render("?") + descStyle.Render("toggle this help") + "\n"

	content += "\n" + sectionStyle.Render("memory indicators") + "\n"
	content += keyStyle.Render("⚡N") + descStyle.Render("N memory references") + "\n"
	content += keyStyle.Render("⬅N") + descStyle.Render("N inherited memories") + "\n"
	content += keyStyle.Render("📝N") + descStyle.Render("N memories created") + "\n"

	content += "\n" + sectionStyle.Render("state icons") + "\n"
	content += keyStyle.Render("○") + descStyle.Render("pending") + "\n"
	content += keyStyle.Render("◐") + descStyle.Render("planning") + "\n"
	content += keyStyle.Render("●") + descStyle.Render("executing") + "\n"
	content += keyStyle.Render("⦸") + descStyle.Render("blocked") + "\n"
	content += keyStyle.Render("✓") + descStyle.Render("completed") + "\n"
	content += keyStyle.Render("✗") + descStyle.Render("failed") + "\n"

	content += "\n"
	content += lipgloss.NewStyle().Foreground(paletteColor("textMuted")).Render("press any key to close")

	return panelStyle.Render(content)
}

// TasksPanelSummary is a read-only snapshot of the tasks view for the
// context panel: row counts, per-state counts and the current selection.
type TasksPanelSummary struct {
	Tasks         int
	Jobs          int
	ByState       map[string]int
	ViewMode      string
	SelectedKind  string
	SelectedID    string
	SelectedName  string
	SelectedState string
}

// PanelSummary returns the tasks view's cached counts and selection (no RPC,
// map copied) so the context panel can render section-local state.
func (m *TasksModel) PanelSummary() TasksPanelSummary {
	if m == nil {
		return TasksPanelSummary{}
	}
	s := TasksPanelSummary{
		Tasks:    len(m.tasks),
		Jobs:     len(m.jobs),
		ByState:  make(map[string]int),
		ViewMode: "tasks",
	}
	switch m.viewMode {
	case ViewModeJobs:
		s.ViewMode = "jobs"
	case ViewModeLineage:
		s.ViewMode = "lineage"
	}
	for _, t := range m.tasks {
		state := t.State
		if state == "" {
			state = "unknown"
		}
		s.ByState[state]++
	}
	switch {
	case m.viewMode == ViewModeJobs && m.selectedJob != nil:
		s.SelectedKind = "job"
		s.SelectedID = m.selectedJob.ID
		s.SelectedName = m.selectedJob.Name
		s.SelectedState = "active"
		if m.selectedJob.Paused {
			s.SelectedState = "paused"
		}
	case m.selectedTask != nil:
		s.SelectedKind = "task"
		s.SelectedID = m.selectedTask.ID
		s.SelectedName = m.selectedTask.Name
		s.SelectedState = m.selectedTask.State
	}
	return s
}
