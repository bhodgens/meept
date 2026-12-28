package task

import (
	"context"
	"errors"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
)

// T3 (IC2): task.list_extended resolves plan_id/plan_name via goal_id in ONE
// batched lookup per response; unbound tasks stay empty; lister failures
// never fail the list.
func TestHandler_ListExtendedPlanJoin(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)

	bound, err := reg.Create(ctx, "bound task", "has goal")
	if err != nil {
		t.Fatalf("create bound task: %v", err)
	}
	if err := reg.SetGoalID(ctx, bound.ID, "goal-1"); err != nil {
		t.Fatalf("SetGoalID: %v", err)
	}
	unbound, err := reg.Create(ctx, "unbound task", "no goal")
	if err != nil {
		t.Fatalf("create unbound task: %v", err)
	}
	unmatched, err := reg.Create(ctx, "unmatched goal task", "goal without plan")
	if err != nil {
		t.Fatalf("create unmatched task: %v", err)
	}
	if err := reg.SetGoalID(ctx, unmatched.ID, "goal-none"); err != nil {
		t.Fatalf("SetGoalID unmatched: %v", err)
	}

	msgBus := bus.New(nil, nil)
	h := NewHandler(reg, msgBus, nil)
	lookupCalls := 0
	h.SetPlanLister(func(context.Context) ([]PlanSummary, error) {
		lookupCalls++
		return []PlanSummary{
			{ID: "plan-1", GoalID: "goal-1", Title: "Plan One"},
			{ID: "plan-nogoal", GoalID: "", Title: "Unbound Plan"},
		}, nil
	})

	out, err := h.handleListExtended(ctx, nil)
	if err != nil {
		t.Fatalf("handleListExtended: %v", err)
	}
	if lookupCalls != 1 {
		t.Errorf("plan lister calls = %d, want 1 batched lookup for %d rows", lookupCalls, 3)
	}
	payload, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("response type %T, want map[string]any", out)
	}
	rows, ok := payload["tasks"].([]TaskExtendedResponse)
	if !ok {
		t.Fatalf("tasks field type %T, want []TaskExtendedResponse", payload["tasks"])
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	byID := make(map[string]TaskExtendedResponse, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	if got := byID[bound.ID]; got.PlanID != "plan-1" || got.PlanName != "Plan One" || got.GoalID != "goal-1" {
		t.Errorf("bound row plan fields = {%q, %q, %q}, want {plan-1, Plan One, goal-1}", got.PlanID, got.PlanName, got.GoalID)
	}
	if got := byID[unbound.ID]; got.PlanID != "" || got.PlanName != "" || got.GoalID != "" {
		t.Errorf("unbound row plan fields = {%q, %q, %q}, want empty", got.PlanID, got.PlanName, got.GoalID)
	}
	if got := byID[unmatched.ID]; got.PlanID != "" || got.PlanName != "" || got.GoalID != "goal-none" {
		t.Errorf("unmatched row = {%q, %q, %q}, want empty plan for goal-none", got.PlanID, got.PlanName, got.GoalID)
	}

	t.Run("lister error never fails the list", func(t *testing.T) {
		h.SetPlanLister(func(context.Context) ([]PlanSummary, error) {
			return nil, errors.New("plan store offline")
		})
		out, err := h.handleListExtended(ctx, nil)
		if err != nil {
			t.Fatalf("handleListExtended with failing lister: %v", err)
		}
		rows := out.(map[string]any)["tasks"].([]TaskExtendedResponse)
		for _, row := range rows {
			if row.PlanID != "" || row.PlanName != "" {
				t.Errorf("row %s carries plan fields on lister failure: %q/%q", row.ID, row.PlanID, row.PlanName)
			}
		}
	})
}
