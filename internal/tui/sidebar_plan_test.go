package tui

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tui/components"
)

// TestSidebar_PlanPanel_RendersPhases verifies that the sidebar's Plan panel
// renders phase data from SetPlanPhases via the PlanView widget. This covers
// the user-facing wiring requirement: phases set via SetPlanPhases (or a
// SidebarDataMsg carrying PlanPhases) become visible in the sidebar's View().
func TestSidebar_PlanPanel_RendersPhases(t *testing.T) {
	s := &SidebarModel{
		styles: DefaultStyles(),
		expandedPanels: map[SidebarPanel]bool{
			PanelPlan: true,
		},
		panelHeaderY: make(map[SidebarPanel]int),
		planView: components.NewPlanView(components.PlanViewConfig{
			Title: "test plan",
		}),
	}

	phases := []components.PhaseRow{
		{
			Name:           "ingest",
			State:          "completed",
			Sequence:       1,
			TotalSteps:     3,
			CompletedSteps: 3,
			Produces: []components.PhaseArtifact{
				{Name: "dataset", Kind: "file"},
			},
		},
		{
			Name:           "train",
			State:          "active",
			Sequence:       2,
			TotalSteps:     5,
			CompletedSteps: 2,
			Consumes: []components.PhaseArtifact{
				{Name: "dataset", Kind: "file", Required: true},
			},
		},
	}
	s.SetPlanPhases(phases)

	out := s.renderPlanPanel()
	if out == "" {
		t.Fatal("renderPlanPanel returned empty string")
	}
	if !strings.Contains(out, "test plan") {
		t.Errorf("expected output to contain title %q, got: %s", "test plan", out)
	}
	if !strings.Contains(out, "ingest") {
		t.Errorf("expected output to contain phase %q, got: %s", "ingest", out)
	}
	if !strings.Contains(out, "train") {
		t.Errorf("expected output to contain phase %q, got: %s", "train", out)
	}
	if !strings.Contains(out, "produces:") {
		t.Errorf("expected output to contain produces artifact label, got: %s", out)
	}
	if !strings.Contains(out, "consumes:") {
		t.Errorf("expected output to contain consumes artifact label, got: %s", out)
	}
}

// TestSidebar_PlanPanel_EmptyState verifies the panel renders a placeholder
// when no phases have been provided.
func TestSidebar_PlanPanel_EmptyState(t *testing.T) {
	s := &SidebarModel{
		styles: DefaultStyles(),
		expandedPanels: map[SidebarPanel]bool{
			PanelPlan: true,
		},
		panelHeaderY: make(map[SidebarPanel]int),
		planView:     components.NewPlanView(components.PlanViewConfig{}),
	}

	out := s.renderPlanPanel()
	if !strings.Contains(out, "plan") {
		t.Errorf("expected header to contain %q, got: %s", "plan", out)
	}
	// PlanView renders "no phases" when empty.
	if !strings.Contains(out, "no phases") {
		t.Errorf("expected empty-state placeholder, got: %s", out)
	}
}

// TestSidebar_PlanPanel_SetPlanPhasesExpands verifies that SetPlanPhases
// auto-expands the panel when non-empty data arrives, so users see the
// updated plan without manually toggling the panel.
func TestSidebar_PlanPanel_SetPlanPhasesExpands(t *testing.T) {
	s := &SidebarModel{
		styles: DefaultStyles(),
		expandedPanels: map[SidebarPanel]bool{
			PanelPlan: false,
		},
		panelHeaderY: make(map[SidebarPanel]int),
		planView:     components.NewPlanView(components.PlanViewConfig{}),
	}

	s.SetPlanPhases([]components.PhaseRow{{Name: "p1", State: "active"}})
	if !s.expandedPanels[PanelPlan] {
		t.Error("expected PanelPlan to be expanded after SetPlanPhases with non-empty data")
	}
}

// TestSidebar_PlanPanel_NilPlanViewSafe verifies the panel does not panic
// when planView is nil (e.g., if sidebar was constructed without one).
func TestSidebar_PlanPanel_NilPlanViewSafe(t *testing.T) {
	s := &SidebarModel{
		styles: DefaultStyles(),
		expandedPanels: map[SidebarPanel]bool{
			PanelPlan: true,
		},
		panelHeaderY: make(map[SidebarPanel]int),
		planView:     nil,
	}

	// Should not panic and should return the header + placeholder.
	out := s.renderPlanPanel()
	if !strings.Contains(out, "plan") {
		t.Errorf("expected header to contain %q, got: %s", "plan", out)
	}
	if !strings.Contains(out, "no active plan") {
		t.Errorf("expected nil placeholder, got: %s", out)
	}
}

// TestSidebar_SetPlanPhases_NilGuard verifies SetPlanPhases does not panic
// when planView is nil. This satisfies the project-wide typed-nil guard rule.
func TestSidebar_SetPlanPhases_NilGuard(t *testing.T) {
	s := &SidebarModel{
		planView: nil,
	}
	// Must not panic.
	s.SetPlanPhases([]components.PhaseRow{{Name: "x"}})
}

// TestSidebar_MetricsPanel_LabelsOnce is the issue #284 regression: the
// metrics panel printed each series label twice ("queue:   queue:") because
// the sparkline carried a label of its own on top of the panel's label
// column. Every labelled metric row must print its label exactly once.
func TestSidebar_MetricsPanel_LabelsOnce(t *testing.T) {
	s := NewSidebarModel(NewRPCClient("/tmp/meept-test-nonexistent.sock"), nil, DefaultStyles(), false)
	s.SetSize(24, 30)
	s.queueSparkline.SetData([]int{1, 2, 3})
	s.workersSparkline.SetData([]int{0, 1, 1})
	s.agentsSparkline.SetData([]int{2, 2, 2})
	out := s.renderMetricsPanel()
	for _, label := range []string{"queue:", "workers:", "agents:"} {
		if got := strings.Count(out, label); got != 1 {
			t.Errorf("metrics panel shows %q %d times, want exactly 1:\n%s", label, got, out)
		}
	}
	if !strings.Contains(out, "▁") && !strings.Contains(out, "█") {
		t.Errorf("metrics panel rendered no sparkline bars:\n%s", out)
	}
	// One row per series: a wrapped row means the bar area is wider than the
	// label column leaves, which splits the label from its bars (issue #284).
	if got, want := strings.Count(out, "\n"), 4; got != want { // header + 3 series
		t.Errorf("metrics panel rendered %d lines, want %d (header + one row per series):\n%s", got, want, out)
	}
}
