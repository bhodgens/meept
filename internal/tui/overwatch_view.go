package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Overwatch view (plan 20260719-gui-rail-shell TUI-C2, leaf 05-02).
//
// The board answers one question per project: which missions exist, where is
// each one, and is anything waiting on the operator. Data comes from the SAME
// RPC the GUI overwatch tab uses — `project.missions` (OW-C1), whose per-
// mission `asks` count is the length of the project-scoped attention feed
// (OW-C2), so the badge and the feed agree by construction. No RPC method is
// added here; the app calls the existing client.
//
// The pure renderer below is the deterministic seam: the fetch lives in
// fetchOverwatchCmd, the renderer takes decoded rows only.

// overwatchMission is one decoded mission row of the overwatch board.
type overwatchMission struct {
	GoalID string // goal id (stable row key)
	Name   string // goal objective
	Phase  string // current phase name ("" when the mission has no phases)
	Done   int    // completed steps across the mission's tasks
	Total  int    // total steps across the mission's tasks
	Asks   int    // open attention items for this mission (OW-C2)
	State  string // goal state, e.g. "active", "done", "blocked"
}

// overwatchMissionsMsg carries one project.missions fetch result. Err is set
// when the daemon is unreachable or the call failed; the view then explains
// itself instead of rendering a misleading empty board.
type overwatchMissionsMsg struct {
	Project  string
	Missions []overwatchMission
	Err      error
}

// errOverwatchDisconnected is returned when the fetch runs without a live
// RPC connection.
var errOverwatchDisconnected = errors.New("daemon not connected")

// overwatchLoadingMissions is the in-flight marker shown while the first
// project.missions fetch is outstanding (lowercase per the repo UI rule).
// Without it the board renders the empty state during the fetch, which reads
// as "genuinely no missions" (2026-12-25 parity review, Check 1).
const overwatchLoadingMissions = "fetching missions..."

// overwatchEmptyMissions is the literal empty state (lowercase per the repo
// UI rule).
const overwatchEmptyMissions = "no missions for this project"

// overwatchWireResponse mirrors the OW-C1 project.missions result. Only the
// fields the board renders are decoded; the contract keys are frozen, so a
// missing block simply leaves its column blank.
type overwatchWireResponse struct {
	Project *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	Missions []overwatchWireMission `json:"missions"`
}

type overwatchWireMission struct {
	Goal *struct {
		ID        string `json:"id"`
		Objective string `json:"objective"`
		State     string `json:"state"`
	} `json:"goal"`
	Plans []struct {
		State  string `json:"state"`
		Phases []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"phases"`
	} `json:"plans"`
	Tasks []struct {
		Progress struct {
			Completed int `json:"completed"`
			Total     int `json:"total"`
		} `json:"progress"`
	} `json:"tasks"`
	Asks int `json:"asks"`
}

// overwatchMissionFromWire folds one wire mission into the board row: the
// active plan's first unfinished phase is the current phase, and step
// progress sums the mission's task progress blocks (falling back to phase
// counts when a mission has plans but no tasks yet).
func overwatchMissionFromWire(m overwatchWireMission) overwatchMission {
	row := overwatchMission{Asks: m.Asks}
	if m.Goal != nil {
		row.GoalID = m.Goal.ID
		row.Name = m.Goal.Objective
		row.State = m.Goal.State
	}
	if row.Name == "" {
		row.Name = row.GoalID
	}

	for _, t := range m.Tasks {
		row.Done += t.Progress.Completed
		row.Total += t.Progress.Total
	}

	// Phase: prefer the active/running plan, else the first plan.
	plan := -1
	for i, p := range m.Plans {
		if isActiveMissionState(p.State) {
			plan = i
			break
		}
	}
	if plan < 0 && len(m.Plans) > 0 {
		plan = 0
	}
	if plan >= 0 {
		phases := m.Plans[plan].Phases
		donePhases := 0
		for _, ph := range phases {
			if ph.State != "" && !isActiveMissionState(ph.State) {
				donePhases++
			}
		}
		for _, ph := range phases {
			if isActiveMissionState(ph.State) {
				row.Phase = ph.Name
				break
			}
		}
		if row.Phase == "" && len(phases) > 0 {
			row.Phase = phases[len(phases)-1].Name
		}
		if row.Total == 0 && len(phases) > 0 {
			row.Done = donePhases
			row.Total = len(phases)
		}
	}
	return row
}

// isActiveMissionState reports whether a plan/phase state means "in flight".
func isActiveMissionState(state string) bool {
	switch strings.ToLower(state) {
	case "active", "running", "in_progress", "in-progress", "executing", "started":
		return true
	}
	return false
}

// fetchOverwatchCmd fetches the current project's missions over the existing
// RPC client. An empty project id asks for the all-projects view (the OW-C1
// "Unassigned" bucket included), which is what an unbound session sees.
func (a *App) fetchOverwatchCmd() tea.Cmd {
	if a.rpc == nil {
		return nil
	}
	// Mark the fetch in flight BEFORE returning the command: overwatchView
	// renders the loading marker while this is set and no rows are cached,
	// so first entry is distinguishable from genuinely empty.
	a.overwatchLoading = true
	rpcClient := a.rpc
	projectID := a.currentProjectID
	projectName := a.currentProjectName

	return func() tea.Msg {
		if !rpcClient.IsConnected() {
			return overwatchMissionsMsg{Project: projectName, Err: errOverwatchDisconnected}
		}
		raw, err := rpcClient.Call("project.missions", map[string]string{"project_id": projectID})
		if err != nil {
			return overwatchMissionsMsg{Project: projectName, Err: err}
		}
		var resp overwatchWireResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return overwatchMissionsMsg{Project: projectName, Err: fmt.Errorf("decode missions: %w", err)}
		}
		name := projectName
		if name == "" && resp.Project != nil {
			name = resp.Project.Name
		}
		missions := make([]overwatchMission, 0, len(resp.Missions))
		for _, m := range resp.Missions {
			missions = append(missions, overwatchMissionFromWire(m))
		}
		return overwatchMissionsMsg{Project: name, Missions: missions}
	}
}

// overwatchView renders the app's current overwatch state. A fetch error is
// shown as itself — an unreachable daemon must not read as "no missions".
// While the first fetch is in flight (no rows cached yet, no error), the
// board shows an explicit loading marker instead of the empty state, so
// in-flight is distinguishable from genuinely empty.
func (a *App) overwatchView(width, height int) string {
	if a.overwatchErr != nil {
		msg := lipgloss.NewStyle().Foreground(ColorError).Render("overwatch: " + a.overwatchErr.Error())
		return fitRegion(msg, width, height)
	}
	if a.overwatchLoading && len(a.overwatchMissions) == 0 {
		loading := lipgloss.NewStyle().Foreground(ColorMuted).Render("  " + overwatchLoadingMissions)
		return fitRegion(loading, width, height)
	}
	return renderOverwatchView(a.overwatchProject, a.overwatchMissions, width, height)
}

// overwatchStateStyle colours the state cell by mission state.
func overwatchStateStyle(state string) lipgloss.Style {
	switch strings.ToLower(state) {
	case "done", "complete", "completed", "approved", "succeeded":
		return lipgloss.NewStyle().Foreground(ColorSuccess)
	case "active", "running", "in_progress", "in-progress", "executing":
		return lipgloss.NewStyle().Foreground(ColorPrimary)
	case "blocked", "failed", "error", "errored":
		return lipgloss.NewStyle().Foreground(ColorError)
	case "pending", "queued", "paused", "planned":
		return lipgloss.NewStyle().Foreground(ColorWarning)
	default:
		return lipgloss.NewStyle().Foreground(ColorMuted)
	}
}

// renderOverwatchView renders the board: a header naming the project and the
// mission count, one row per mission with its current phase and step
// progress, an asks badge when the attention feed has items, and the real
// empty state. It is a pure function of its arguments, so layout is testable
// without a daemon.
func renderOverwatchView(project string, missions []overwatchMission, width, height int) string {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}

	title := strings.TrimSpace(project)
	if title == "" {
		title = "all projects"
	}
	count := fmt.Sprintf("%d missions", len(missions))
	header := lipgloss.NewStyle().Bold(true).Foreground(ColorPrimary).Render(title) +
		lipgloss.NewStyle().Foreground(ColorMuted).Render(" · overwatch · "+count)

	lines := []string{header, strings.Repeat("─", width)}

	if len(missions) == 0 {
		lines = append(lines, "", "  "+overwatchEmptyMissions)
		return clipOverwatchLines(lines, width, height)
	}

	// Name column: a third of the frame, clamped to a readable range.
	nameWidth := width / 3
	if nameWidth < 16 {
		nameWidth = 16
	}
	if nameWidth > 44 {
		nameWidth = 44
	}

	for _, m := range missions {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = "untitled mission"
		}
		phase := strings.TrimSpace(m.Phase)
		if phase == "" {
			phase = "—"
		}
		progress := "—"
		if m.Total > 0 {
			progress = fmt.Sprintf("%d/%d", m.Done, m.Total)
		}

		row := "  " + lipgloss.NewStyle().Bold(true).Render(fitCells(name, nameWidth)) +
			"  " + fitCells(phase, 14) + " " + padLeftCells(progress, 7)
		if m.Asks > 0 {
			row += "  " + lipgloss.NewStyle().Foreground(ColorWarning).
				Render(fmt.Sprintf("asks %d", m.Asks))
		}
		state := strings.ToLower(strings.TrimSpace(m.State))
		if state == "" {
			state = "unknown"
		}
		row += "  " + overwatchStateStyle(state).Render(state)
		lines = append(lines, row)
	}
	return clipOverwatchLines(lines, width, height)
}

// clipOverwatchLines clips every rendered line to width cells and the list to
// height lines, so an over-wide or over-tall board can never push a sibling
// shell region off the frame.
func clipOverwatchLines(lines []string, width, height int) string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, ansi.Truncate(line, width, ""))
	}
	if len(out) > height {
		out = out[:height]
	}
	return strings.Join(out, "\n")
}

// padLeftCells right-aligns s in a field of width cells (ANSI-safe).
func padLeftCells(s string, width int) string {
	w := ansi.StringWidth(s)
	if w >= width {
		return s
	}
	return strings.Repeat(" ", width-w) + s
}
