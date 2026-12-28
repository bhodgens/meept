package task

// Bughunt C-05 pins: an attempt's stamps never outlive the attempt. A step
// reset to pending (the boot sweep's blanket failed->pending sibling reset, a
// requeue-then-promote cycle) must carry NEITHER started_at NOR completed_at,
// and the next dispatch must stamp a FRESH started_at instead of inheriting
// the previous attempt's terminal stamp. Both stamp writers (SetState and
// SetStateWithReason, which share buildStepStateUpdate) are covered.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// prevAttemptStamp is far enough in the past that a fresh stamp can never
// equal it (the inheritance assertion is then unambiguous).
const prevAttemptStamp = "2020-01-01T00:00:00Z"

func seedFailedAttempt(t *testing.T, store *StepStore, stepID string) {
	t.Helper()
	if err := store.SetState(stepID, StepScheduled); err != nil {
		t.Fatalf("SetState(scheduled): %v", err)
	}
	if err := store.SetState(stepID, StepFailed); err != nil {
		t.Fatalf("SetState(failed): %v", err)
	}
	// Backdate BOTH stamps: the first attempt "ran long ago".
	if _, err := store.db.Exec(
		`UPDATE task_steps SET started_at = ?, completed_at = ? WHERE id = ?`,
		prevAttemptStamp, prevAttemptStamp, stepID); err != nil {
		t.Fatalf("backdate attempt stamps: %v", err)
	}
}

func assertAttemptCleared(t *testing.T, store *StepStore, stepID, label string) {
	t.Helper()
	got, err := store.GetByID(stepID)
	if err != nil {
		t.Fatalf("%s: GetByID: %v", label, err)
	}
	if got.StartedAt != nil {
		t.Errorf("%s: reset step kept started_at %v (previous attempt's stamp survived)",
			label, got.StartedAt)
	}
	if got.CompletedAt != nil {
		t.Errorf("%s: reset step kept completed_at %v (previous attempt's terminal stamp survived)",
			label, got.CompletedAt)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal: %v", label, err)
	}
	if strings.Contains(string(raw), "started_at") || strings.Contains(string(raw), "completed_at") {
		t.Errorf("%s: pending step wire carries attempt stamps: %s", label, raw)
	}
}

// TestStepResetToPendingClearsAttemptStamps pins the SetState path end to end:
// a failed step reset to pending has no stamps, its next dispatch starts a
// fresh attempt, and that attempt terminates on its own stamp.
func TestStepResetToPendingClearsAttemptStamps(t *testing.T) {
	store := newInteractiveStepStore(t)
	step := NewTaskStep("task-attempts-1", "fails then retries", 0)
	if err := store.Create(step); err != nil {
		t.Fatalf("create: %v", err)
	}

	seedFailedAttempt(t, store, step.ID)
	if err := store.SetState(step.ID, StepPending); err != nil {
		t.Fatalf("SetState(pending) reset: %v", err)
	}
	assertAttemptCleared(t, store, step.ID, "SetState reset")

	// Attempt 2: dispatch stamps a FRESH started_at, never the 2020 value.
	before := time.Now().UTC().Add(-2 * time.Second)
	if err := store.SetState(step.ID, StepScheduled); err != nil {
		t.Fatalf("SetState(scheduled) attempt 2: %v", err)
	}
	fresh, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID re-dispatched: %v", err)
	}
	if fresh.StartedAt == nil {
		t.Fatal("re-dispatched step has no started_at")
	}
	if fresh.StartedAt.Before(before) {
		t.Errorf("re-dispatched step inherited a previous attempt's started_at: %v", fresh.StartedAt)
	}
	if fresh.CompletedAt != nil {
		t.Errorf("re-running step carries completed_at %v", fresh.CompletedAt)
	}

	// Attempt 2 terminates on its OWN terminal stamp.
	if err := store.SetState(step.ID, StepCompleted); err != nil {
		t.Fatalf("SetState(completed) attempt 2: %v", err)
	}
	done, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID completed: %v", err)
	}
	if done.CompletedAt == nil || done.CompletedAt.Before(before) {
		t.Errorf("second attempt's completed_at = %v, want a fresh stamp", done.CompletedAt)
	}
}

// TestStepResetToPendingWithReasonClearsAttemptStamps pins the same contract on
// the reasoned transition writer the reset lanes use.
func TestStepResetToPendingWithReasonClearsAttemptStamps(t *testing.T) {
	store := newInteractiveStepStore(t)
	step := NewTaskStep("task-attempts-2", "boot-sweep sibling", 0)
	if err := store.Create(step); err != nil {
		t.Fatalf("create: %v", err)
	}

	seedFailedAttempt(t, store, step.ID)
	if err := store.SetStateWithReason(step.ID, StepPending, "boot_sweep_requeue"); err != nil {
		t.Fatalf("SetStateWithReason(pending): %v", err)
	}
	assertAttemptCleared(t, store, step.ID, "SetStateWithReason reset")

	before := time.Now().UTC().Add(-2 * time.Second)
	if err := store.SetStateWithReason(step.ID, StepScheduled, "promote"); err != nil {
		t.Fatalf("SetStateWithReason(scheduled): %v", err)
	}
	fresh, err := store.GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if fresh.StartedAt == nil || fresh.StartedAt.Before(before) {
		t.Errorf("re-dispatched started_at = %v, want a fresh stamp", fresh.StartedAt)
	}
	if fresh.CompletedAt != nil {
		t.Errorf("re-running step carries completed_at %v", fresh.CompletedAt)
	}
}
