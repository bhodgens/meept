package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Issue #292 pins (owner ask 2026-12-19): goal.budget_continue raises the
// per-task cost cap and resumes the budget-stopped goal; every refusal is
// user-language, never a silent no-op. RED-proof: before
// GoalControlDeps.CostSnapshot/SetCostCap/ResumeBudgetStopped and the
// handler existed, this file failed to compile (unknown fields) — it
// cannot pass against a pre-change tree.

func budgetContinueHandler(costSnapshot func(ctx context.Context, taskID string) (cap, cost float64),
	setCap func(ctx context.Context, newCap float64) (previous float64),
	resume func(ctx context.Context, goalID string) error,
) *GoalControlHandler {
	return NewGoalControlHandler(GoalControlDeps{
		CostSnapshot:        costSnapshot,
		SetCostCap:          setCap,
		ResumeBudgetStopped: resume,
	})
}

func mustBudgetContinue(t *testing.T, h *GoalControlHandler, raw string) (map[string]any, error) {
	t.Helper()
	res, err := h.handleBudgetContinue(context.Background(), json.RawMessage(raw))
	if err != nil {
		return nil, err
	}
	obj, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("result shape = %T, want map", res)
	}
	return obj, nil
}

func TestBudgetContinue_HappyPath(t *testing.T) {
	var raisedTo float64
	h := budgetContinueHandler(
		func(_ context.Context, _ string) (float64, float64) { return 10.0, 12.5 },
		func(_ context.Context, newCap float64) float64 { raisedTo = newCap; return 10.0 },
		func(_ context.Context, _ string) error { return nil },
	)
	obj, err := mustBudgetContinue(t, h,
		`{"goal_id":"g-1","task_id":"t-1","new_cap_usd":50.0,"reason":"operator continue"}`)
	if err != nil {
		t.Fatalf("budget_continue: %v", err)
	}
	if obj["ok"] != true {
		t.Errorf("ok = %v, want true", obj["ok"])
	}
	if obj["previous_cap"] != 10.0 || obj["new_cap"] != 50.0 {
		t.Errorf("cap report = %v/%v, want 10.0/50.0", obj["previous_cap"], obj["new_cap"])
	}
	if raisedTo != 50.0 {
		t.Errorf("SetCostCap received %v, want 50.0", raisedTo)
	}
	goal, ok := obj["goal"].(map[string]any)
	if !ok || goal["id"] != "g-1" {
		t.Errorf("goal echo missing/ wrong: %v", obj["goal"])
	}
}

func TestBudgetContinue_Refusals(t *testing.T) {
	const capNotRaised = "a continue must raise the cap"
	const belowSpent = "raise it past the spent amount"
	cases := []struct {
		name     string
		params   string
		snapshot func(ctx context.Context, taskID string) (float64, float64)
		contains string
	}{
		{
			name:     "missing goal_id",
			params:   `{"task_id":"t-1","new_cap_usd":50}`,
			contains: "goal_id is required",
		},
		{
			name:     "missing task_id",
			params:   `{"goal_id":"g-1","new_cap_usd":50}`,
			contains: "task_id is required",
		},
		{
			name:     "non-positive cap",
			params:   `{"goal_id":"g-1","task_id":"t-1","new_cap_usd":0}`,
			snapshot: func(_ context.Context, _ string) (float64, float64) { return 10, 12.5 },
			contains: "must be positive",
		},
		{
			name:     "cap not actually raised",
			params:   `{"goal_id":"g-1","task_id":"t-1","new_cap_usd":10}`,
			snapshot: func(_ context.Context, _ string) (float64, float64) { return 10, 12.5 },
			contains: capNotRaised,
		},
		{
			name:     "cap still below spent",
			params:   `{"goal_id":"g-1","task_id":"t-1","new_cap_usd":12}`,
			snapshot: func(_ context.Context, _ string) (float64, float64) { return 10, 12.5 },
			contains: belowSpent,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := budgetContinueHandler(
				tc.snapshot,
				func(_ context.Context, _ float64) float64 { return 10 },
				func(_ context.Context, _ string) error { return nil },
			)
			_, err := mustBudgetContinue(t, h, tc.params)
			if err == nil {
				t.Fatalf("expected refusal, got success")
			}
			if tc.contains != "" && !testContains(err.Error(), tc.contains) {
				t.Errorf("refusal %q missing %q", err.Error(), tc.contains)
			}
		})
	}
}

// TestBudgetContinue_RefusalIsUserLanguage pins the "never a silent
// no-op" rule from the other side: every refusal names the state the
// operator must react to, in plain words (the strings above are the
// contract; this test pins that the resume failure path also reports the
// half-applied cap state).
func TestBudgetContinue_ResumeFailureNamesHalfAppliedState(t *testing.T) {
	h := budgetContinueHandler(
		func(_ context.Context, _ string) (float64, float64) { return 10, 12.5 },
		func(_ context.Context, _ float64) float64 { return 10 },
		func(_ context.Context, _ string) error { return errors.New("goal is retired") },
	)
	_, err := mustBudgetContinue(t, h,
		`{"goal_id":"g-1","task_id":"t-1","new_cap_usd":50}`)
	if err == nil {
		t.Fatalf("expected refusal when resume fails")
	}
	for _, want := range []string{"cap was raised", "10.00", "50.00", "could not resume", "goal is retired"} {
		if !testContains(err.Error(), want) {
			t.Errorf("refusal %q missing %q", err.Error(), want)
		}
	}
}

// TestBudgetContinue_NotConfigured pins the degraded-daemon posture: an
// unwired budget seam answers a clean refusal (never method-not-found,
// never a nil-deref).
func TestBudgetContinue_NotConfigured(t *testing.T) {
	h := NewGoalControlHandler(GoalControlDeps{})
	_, err := mustBudgetContinue(t, h,
		`{"goal_id":"g-1","task_id":"t-1","new_cap_usd":50}`)
	if err == nil || !testContains(err.Error(), "not configured") {
		t.Fatalf("unconfigured seam: err = %v, want a clean not-configured refusal", err)
	}
}

// testContains is strings.Contains.
func testContains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
