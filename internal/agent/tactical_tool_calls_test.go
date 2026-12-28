package agent

import (
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// T4 persist: OnJobCompleted decodes result["tool_calls"] and persists the
// per-step ledger via StepStore.SetToolCalls (roundtrip through GetByID).
func TestTacticalScheduler_OnJobCompletedPersistsToolCalls(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	parentTask := task.NewTask("tc-persist-task", "task carries tool calls")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("create task: %v", err)
	}

	step := task.NewTaskStep(parentTask.ID, "call tools", 0)
	if err := ts.stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step.ID, "job-tc-persist-1"); err != nil {
		t.Fatalf("set job id: %v", err)
	}

	calls := []task.StepToolCall{
		{Tool: "file_read", ArgsSummary: `{"path":"/tmp/a"}`, ResultSize: 12, DurationMS: 7, Timestamp: "2026-12-27T00:00:00Z"},
		{Tool: "shell_exec", ArgsSummary: `{"cmd":"false"}`, ResultSize: 0, DurationMS: 3, Error: "exit 1", Timestamp: "2026-12-27T00:00:01Z"},
	}
	resultJSON, err := json.Marshal(map[string]any{
		"success":    true,
		"result":     "status reported",
		"tool_calls": calls,
	})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}

	if err := ts.OnJobCompleted(t.Context(), "job-tc-persist-1", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	got, err := ts.stepStore.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.ToolCalls) != len(calls) {
		t.Fatalf("persisted ToolCalls = %d, want %d", len(got.ToolCalls), len(calls))
	}
	for i := range calls {
		if got.ToolCalls[i] != calls[i] {
			t.Errorf("persisted ToolCalls[%d] = %+v, want %+v", i, got.ToolCalls[i], calls[i])
		}
	}
}
