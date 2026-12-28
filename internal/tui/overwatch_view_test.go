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

// TestViewOverwatchInFlightMarkerLifecycle pins BOTH real transitions of the
// in-flight marker (bughunt 2026-12-27 scope F, F-6). The pin above builds
// the field by hand; neither the setter nor the clear was covered, so
// dropping the clear in App.Update's overwatchMissionsMsg case left the
// board stuck on "fetching missions..." forever with every test green.
// This test drives the PRODUCTION setter (fetchOverwatchCmd) and the
// PRODUCTION clear (App.Update over the fetch command's own result) over
// the stub RPC.
func TestViewOverwatchInFlightMarkerLifecycle(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	hp.stub.setResult("project.missions", map[string]any{
		"project": map[string]any{"id": "proj-1", "name": "meept"},
		"missions": []any{
			map[string]any{
				"goal":  map[string]any{"id": "goal-1", "objective": "mission x", "state": "active"},
				"tasks": []any{map[string]any{"progress": map[string]any{"completed": 1, "total": 2}}},
			},
		},
	})
	app := hp.app

	// Real setter: the fetch command marks the request in flight before it
	// returns, so the board says "fetching" while the RPC is outstanding.
	cmd := app.fetchOverwatchCmd()
	if cmd == nil {
		t.Fatal("fetchOverwatchCmd produced no command on a live rpc client")
	}
	if !app.overwatchLoading {
		t.Fatal("fetchOverwatchCmd did not set overwatchLoading: the first fetch renders as the empty state")
	}
	if out := app.overwatchView(96, 30); !strings.Contains(out, overwatchLoadingMissions) {
		t.Errorf("in-flight board missing the %q marker: %q", overwatchLoadingMissions, out)
	}

	// Real clear: the fetch result is fed through App.Update, the only
	// place the marker is released.
	msg := cmd()
	if _, ok := msg.(overwatchMissionsMsg); !ok {
		t.Fatalf("fetch command returned %T, want overwatchMissionsMsg", msg)
	}
	app.Update(msg)
	if app.overwatchLoading {
		t.Fatal("overwatchMissionsMsg did not clear overwatchLoading: the board stays on 'fetching missions...' forever")
	}
	out := app.overwatchView(96, 30)
	if strings.Contains(out, overwatchLoadingMissions) {
		t.Errorf("marker survived the fetch result: %q", out)
	}
	if !strings.Contains(out, "mission x") {
		t.Errorf("fetched mission row missing after the fetch landed: %q", out)
	}
}

// TestViewOverwatchInFlightMarkerClearsOnError pins the other landing shape
// the clear must cover: an RPC error still releases the marker (the board
// then explains the failure instead of fetching forever).
func TestViewOverwatchInFlightMarkerClearsOnError(t *testing.T) {
	hp := newHeadlessApp(t, goldenWidth, goldenHeight)
	hp.stub.setError("project.missions", "daemon exploded")
	app := hp.app

	cmd := app.fetchOverwatchCmd()
	if cmd == nil {
		t.Fatal("fetchOverwatchCmd produced no command on a live rpc client")
	}
	if !app.overwatchLoading {
		t.Fatal("fetchOverwatchCmd did not set overwatchLoading")
	}
	app.Update(cmd())
	if app.overwatchLoading {
		t.Fatal("a failed project.missions fetch left overwatchLoading set: the board fetches forever")
	}
	if app.overwatchErr == nil {
		t.Fatal("failed fetch recorded no error; it must not read as the empty board")
	}
}
