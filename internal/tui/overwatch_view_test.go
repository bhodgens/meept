package tui

// TUI shell gate — plans/20261219-gui-rail-shell/05-tui/00T-tui-gate.md (3).
//
// Pins leaf 05-02's overwatch surface: the header names the project and the
// mission count, one row per mission from `project.missions`, and a real
// empty state (never a blank panel).
//
// RED state today: `ViewOverwatch`, `overwatchMission` and
// `renderOverwatchView` do not exist, so this file fails at COMPILE. Leaf
// 05-02 (overwatch view) implements them and lifts the tag.
//
// Gate assumption recorded in the leaf report: `*RPCClient` is a concrete
// type, so the deterministic seam is the pure renderer —
// `renderOverwatchView(project, missions, width, height)`. Leaf 05-02 fetches
// `project.missions` with the existing RPC client and feeds the decoded rows
// to it; no new RPC method is introduced.

import (
	"strings"
	"testing"
)

// overwatchEmptyText is leaf 05-02's literal empty state (lowercase per the
// repo UI rule).
const overwatchEmptyText = "no missions for this project"

func TestViewOverwatchRenders(t *testing.T) {
	missions := []overwatchMission{
		{GoalID: "goal-1", Name: "ship the rail shell", Phase: "implement", Done: 3, Total: 7, Asks: 1, State: "active"},
		{GoalID: "goal-2", Name: "green the nightlies", Phase: "verify", Done: 2, Total: 2, Asks: 0, State: "done"},
	}

	out := renderOverwatchView("meept", missions, 132, 43)

	if !strings.Contains(out, "meept") {
		t.Errorf("overwatch header does not name the project: %q", out)
	}
	if !strings.Contains(out, "missions") {
		t.Errorf("overwatch header does not name the mission count: %q", out)
	}

	// One row per mission: each objective appears exactly once, on its own
	// line.
	for _, m := range missions {
		if got := strings.Count(out, m.Name); got != 1 {
			t.Errorf("mission %q rendered %d times, want exactly 1 row", m.Name, got)
		}
	}
	rows := 0
	for _, line := range strings.Split(out, "\n") {
		for _, m := range missions {
			if strings.Contains(line, m.Name) {
				rows++
				break
			}
		}
	}
	if rows != 2 {
		t.Errorf("mission rows = %d, want 2 (one per stub mission): %q", rows, out)
	}

	// Phase progress is part of the row anatomy (leaf 05-02).
	if !strings.Contains(out, "3/7") {
		t.Errorf("overwatch row missing phase progress 3/7: %q", out)
	}
}

func TestViewOverwatchEmpty(t *testing.T) {
	out := renderOverwatchView("meept", nil, 96, 30)

	if strings.TrimSpace(out) == "" {
		t.Fatal("empty mission set rendered a blank panel; a real empty state is required")
	}
	if !strings.Contains(out, overwatchEmptyText) {
		t.Errorf("empty state = %q, want it to contain %q", out, overwatchEmptyText)
	}
	if strings.Contains(out, "3/7") {
		t.Errorf("empty state leaked mission rows: %q", out)
	}
}

// Contract delta 2026-12-25 (tui-gui parity review, fix 3): while the first
// project.missions fetch is in flight the board must show the explicit
// 'fetching missions...' marker instead of the empty state, so in-flight is
// distinguishable from genuinely empty (mirrors kanban's 'loading board…').
func TestViewOverwatchInFlightMarker(t *testing.T) {
	app := &App{overwatchLoading: true, overwatchMissions: nil}
	out := app.overwatchView(96, 30)

	if strings.TrimSpace(out) == "" {
		t.Fatal("in-flight board rendered blank; a loading marker is required")
	}
	if strings.Contains(out, overwatchEmptyText) {
		t.Errorf("in-flight board rendered the empty state %q; in-flight must be distinguishable from empty: %q", overwatchEmptyText, out)
	}
	if !strings.Contains(out, overwatchLoadingMissions) {
		t.Errorf("in-flight board missing the %q marker: %q", overwatchLoadingMissions, out)
	}

	// Once rows land (loading released), the marker must not leak into the
	// populated board — or the empty board.
	app.overwatchLoading = false
	app.overwatchMissions = []overwatchMission{{GoalID: "g", Name: "mission x", State: "active"}}
	if out := app.overwatchView(96, 30); strings.Contains(out, overwatchLoadingMissions) {
		t.Errorf("marker leaked into the populated board: %q", out)
	}
	empty := &App{}
	if out := empty.overwatchView(96, 30); strings.Contains(out, overwatchLoadingMissions) {
		t.Errorf("marker leaked into the settled empty board: %q", out)
	}
}
