package agent

// Issue #492: tactical structured-envelope path decodes the five-field
// task.TokenUsage object and persists the step + task JSON breakdown via
// ApplyStepTokenUsage, idempotently on retry.

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

func TestTacticalScheduler_StructuredTokenUsageJSONPersisted(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	parentTask := task.NewTask("structured-usage", "json persistence")
	parentTask.TotalJobs = 2
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step1 := task.NewTaskStep(parentTask.ID, "structured step", 0)
	step1.AgentID = "coder"
	if err := ts.stepStore.Create(step1); err != nil {
		t.Fatalf("create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step1.ID, "job-structured-usage"); err != nil {
		t.Fatalf("set job id: %v", err)
	}
	if err := ts.stepStore.SetState(step1.ID, task.StepScheduled); err != nil {
		t.Fatalf("set scheduled: %v", err)
	}
	step2 := task.NewTaskStep(parentTask.ID, "blocked step", 1)
	step2.State = task.StepPending
	step2.DependsOn = []string{"nonexistent-structured-dep"}
	if err := ts.stepStore.Create(step2); err != nil {
		t.Fatalf("create step 2: %v", err)
	}

	payload, err := json.Marshal(map[string]any{
		"success": true,
		"result":  "step completed successfully",
		"token_usage": map[string]any{
			"input_tokens":     1200,
			"output_tokens":    300,
			"cached_tokens":    40,
			"reasoning_tokens": 25,
			"cost_usd":         0.0123,
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := ts.OnJobCompleted(t.Context(), "job-structured-usage", payload); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	gotStep, err := ts.stepStore.GetByID(step1.ID)
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	gotTask, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if gotStep.TokenUsage != 1500 || gotTask.TokenUsage != 1500 {
		t.Errorf("integer token_usage step=%d task=%d, want 1500/1500", gotStep.TokenUsage, gotTask.TokenUsage)
	}
	want := task.TokenUsage{InputTokens: 1200, OutputTokens: 300, CachedTokens: 40, ReasoningTokens: 25, CostUSD: 0.0123}
	for name, raw := range map[string]string{"step": gotStep.TokenUsageJSON, "task": gotTask.TokenUsageJSON} {
		got, err := task.ParseTokenUsageJSON(raw)
		if err != nil {
			t.Fatalf("parse %s token_usage_json: %v", name, err)
		}
		if got.InputTokens != want.InputTokens || got.OutputTokens != want.OutputTokens ||
			got.CachedTokens != want.CachedTokens || got.ReasoningTokens != want.ReasoningTokens ||
			math.Abs(got.CostUSD-want.CostUSD) > 1e-9 {
			t.Errorf("%s token_usage_json = %+v, want %+v", name, got, want)
		}
	}

	// Retried completion with a different payload: the C-05 attempt reset
	// clears only the timestamps, so the step still carries attempt 1's
	// usage. B-03: attempt 2's spend must be ACCRUED (not silently dropped by
	// the old "already recorded" no-op) — step and task totals become the sum
	// of both attempts, and the JSON breakdown merges field-wise.
	if err := ts.stepStore.SetState(step1.ID, task.StepPending); err != nil {
		t.Fatalf("reset step for retry: %v", err)
	}
	payload2, err := json.Marshal(map[string]any{
		"success": true,
		"result":  "step completed successfully",
		"token_usage": map[string]any{
			"input_tokens":     9999,
			"output_tokens":    1111,
			"cached_tokens":    222,
			"reasoning_tokens": 333,
			"cost_usd":         9.5,
		},
	})
	if err != nil {
		t.Fatalf("marshal retry payload: %v", err)
	}
	if err := ts.OnJobCompleted(t.Context(), "job-structured-usage", payload2); err != nil {
		t.Fatalf("OnJobCompleted retry: %v", err)
	}
	afterStep, err := ts.stepStore.GetByID(step1.ID)
	if err != nil {
		t.Fatalf("get step after retry: %v", err)
	}
	afterTask, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil {
		t.Fatalf("get task after retry: %v", err)
	}
	// attempt 1: 1200+300 = 1500; attempt 2: 9999+1111 = 11110; total 12610.
	if afterStep.TokenUsage != 12610 || afterTask.TokenUsage != 12610 {
		t.Errorf("integer token_usage after retry step=%d task=%d, want 12610/12610 (attempt 2 accrued, B-03)",
			afterStep.TokenUsage, afterTask.TokenUsage)
	}
	wantMerged := task.TokenUsage{
		InputTokens:     1200 + 9999,
		OutputTokens:    300 + 1111,
		CachedTokens:    40 + 222,
		ReasoningTokens: 25 + 333,
		CostUSD:         0.0123 + 9.5,
	}
	for name, raw := range map[string]string{"step": afterStep.TokenUsageJSON, "task": afterTask.TokenUsageJSON} {
		got, err := task.ParseTokenUsageJSON(raw)
		if err != nil {
			t.Fatalf("parse %s token_usage_json after retry: %v", name, err)
		}
		if got.InputTokens != wantMerged.InputTokens || got.OutputTokens != wantMerged.OutputTokens ||
			got.CachedTokens != wantMerged.CachedTokens || got.ReasoningTokens != wantMerged.ReasoningTokens ||
			math.Abs(got.CostUSD-wantMerged.CostUSD) > 1e-9 {
			t.Errorf("%s token_usage_json after retry = %+v, want %+v", name, got, wantMerged)
		}
	}
}
