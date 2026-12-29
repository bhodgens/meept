package agent

// B-07 pin: a step-usage store rejection is surfaced to the caller (a non-nil
// error) instead of dying as an internal Warn behind a dead bool contract.
// Accounting still never fails a completion — the caller logs and continues —
// but the gap is observable at the call site.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

func TestApplyEnvelopeTokenUsage_SurfacesStoreRejection(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	tk := task.NewTask("b07-task", "usage store failure")
	if err := ts.taskStore.Create(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	st := task.NewTaskStep(tk.ID, "b07 step", 0)
	st.AgentID = "coder"
	if err := ts.stepStore.Create(st); err != nil {
		t.Fatalf("create step: %v", err)
	}

	// Close the store so ApplyStepTokenUsage fails at BeginTx.
	if err := ts.taskStore.Close(); err != nil {
		t.Fatalf("close task store: %v", err)
	}

	err := ts.applyEnvelopeTokenUsage(context.Background(), st,
		stepEnvelopeTokenUsage{usage: task.TokenUsage{InputTokens: 12, OutputTokens: 3}})
	if err == nil {
		t.Fatal("applyEnvelopeTokenUsage returned nil on a store rejection; the failure is swallowed (B-07)")
	}
	if st.TokenUsage != 0 {
		t.Fatalf("step.TokenUsage = %d after a failed apply, want 0 (no partial record)", st.TokenUsage)
	}
}
