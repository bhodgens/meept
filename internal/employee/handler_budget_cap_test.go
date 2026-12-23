package employee

// handler_budget_cap_test.go — issue #290 pins (RPC surface half):
// agents.goals.set_budget_cap is registered, sets and clears the cap
// through the real manager/store path, and rejects a negative cap.

import (
	"context"
	"encoding/json"
	"testing"
)

// TestRPCHandler_GoalsSetBudgetCapRegistered mirrors
// handler_goals_create_test.go: the method must be in the handler map
// (a client never sees method-not-found on a booted daemon).
func TestRPCHandler_GoalsSetBudgetCapRegistered(t *testing.T) {
	h := NewRPCHandler(nil)
	if _, ok := h.Handlers()["agents.goals.set_budget_cap"]; !ok {
		t.Fatal("agents.goals.set_budget_cap not registered")
	}
}

// TestHandleGoalsSetBudgetCap_SetAndClear drives the handler against a
// real manager + goal store: a positive cap persists (and the wire echo
// carries budget_cap_usd), a 0-cap call clears it (key omitted again).
func TestHandleGoalsSetBudgetCap_SetAndClear(t *testing.T) {
	mgr, empID := newGoalTestManager(t)
	ctx := context.Background()

	seed, err := json.Marshal(GoalSpec{
		EmployeeID: empID,
		Title:      "290 handler pin",
		Mandate:    "set_budget_cap round trip",
		Source:     "user",
	})
	if err != nil {
		t.Fatalf("marshal seed spec: %v", err)
	}
	h := NewRPCHandler(mgr)
	if _, err := h.handleGoalsCreate(ctx, seed); err != nil {
		t.Fatalf("seed create: %v", err)
	}
	goals, err := mgr.ListGoals(ctx, empID)
	if err != nil || len(goals) != 1 {
		t.Fatalf("list seeded goals: n=%d err=%v", len(goals), err)
	}
	goalID := goals[0].ID

	// Set.
	params, err := json.Marshal(map[string]any{"id": goalID, "budget_cap_usd": 33.3})
	if err != nil {
		t.Fatalf("marshal set params: %v", err)
	}
	res, err := h.handleGoalsSetBudgetCap(ctx, params)
	if err != nil {
		t.Fatalf("set_budget_cap: %v", err)
	}
	if got := res.(*Goal).BudgetCapUSD; got != 33.3 {
		t.Errorf("handler echo cap = %v, want 33.3", got)
	}
	// Durable: re-read through the manager.
	got, err := mgr.GetGoal(ctx, goalID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.BudgetCapUSD != 33.3 {
		t.Errorf("persisted cap = %v, want 33.3", got.BudgetCapUSD)
	}

	// Clear (0 = no cap).
	params, err = json.Marshal(map[string]any{"id": goalID, "budget_cap_usd": 0})
	if err != nil {
		t.Fatalf("marshal clear params: %v", err)
	}
	if _, err := h.handleGoalsSetBudgetCap(ctx, params); err != nil {
		t.Fatalf("clear: %v", err)
	}
	got, err = mgr.GetGoal(ctx, goalID)
	if err != nil {
		t.Fatalf("re-get: %v", err)
	}
	if got.BudgetCapUSD != 0 {
		t.Errorf("cap after clear = %v, want 0", got.BudgetCapUSD)
	}
}

// TestHandleGoalsSetBudgetCap_NegativeRefused pins the negative-cap
// refusal (a negative cap is a caller bug, not a clear).
func TestHandleGoalsSetBudgetCap_NegativeRefused(t *testing.T) {
	mgr, empID := newGoalTestManager(t)
	ctx := context.Background()
	seed, err := json.Marshal(GoalSpec{
		EmployeeID: empID,
		Title:      "290 negative pin",
		Mandate:    "negative cap refusal",
		Source:     "user",
	})
	if err != nil {
		t.Fatalf("marshal seed spec: %v", err)
	}
	h := NewRPCHandler(mgr)
	if _, err := h.handleGoalsCreate(ctx, seed); err != nil {
		t.Fatalf("seed create: %v", err)
	}
	goals, err := mgr.ListGoals(ctx, empID)
	if err != nil || len(goals) != 1 {
		t.Fatalf("list seeded goals: n=%d err=%v", len(goals), err)
	}
	params, err := json.Marshal(map[string]any{"id": goals[0].ID, "budget_cap_usd": -1})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	if _, err := h.handleGoalsSetBudgetCap(ctx, params); err == nil {
		t.Error("negative cap accepted, want refusal")
	}
}

// TestHandleGoalsSetBudgetCap_MissingID pins the params gate.
func TestHandleGoalsSetBudgetCap_MissingID(t *testing.T) {
	mgr, _ := newGoalTestManager(t)
	h := NewRPCHandler(mgr)
	if _, err := h.handleGoalsSetBudgetCap(context.Background(), []byte(`{}`)); err == nil {
		t.Error("missing id accepted, want params error")
	}
}
