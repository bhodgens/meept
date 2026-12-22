// Pins issue #258: a step row the boot-time RecoverStaleTasks sweep
// force-failed (result = "daemon_shutdown") must not fail the task when the
// queue reclaim re-runs that same step and the resumed execution COMPLETES.
//
// Before the fix, every failure predicate in tactical (failedStepsForTask,
// allStepsTerminalWithFailures) and review (stepHasError) read the stale
// row, so the resumed turn's work landed (journal run_closed + live
// executor output) while the task row read failed — the kill9-resume-01
// e2e shape pinned log-only at e2e/suites/turn-journal/main_test.go.
package agent

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/task"
)

// newShutdownRowHarness builds a TacticalScheduler over a temp store with
// one task whose single step is in the #258 artifact shape: FAILED with the
// daemon_shutdown result the boot sweep stamps. Returns the generated task
// ID — the store mints task IDs, tests never assume one.
func newShutdownRowHarness(t *testing.T) (*TacticalScheduler, *task.Store, *task.Task, *task.TaskStep) {
	t.Helper()
	store, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), nil)
	if err != nil {
		t.Fatalf("task.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ts := NewTacticalScheduler(TacticalSchedulerConfig{
		TaskStore: store,
		StepStore: store.StepStore(),
	})
	if ts == nil {
		t.Fatal("NewTacticalScheduler returned nil")
	}

	now := time.Now().UTC()
	tk := task.NewTask("resumed mission", "resumed mission")
	tk.State = task.StateExecuting
	if err := store.Create(tk); err != nil {
		t.Fatalf("Create task: %v", err)
	}
	step := &task.TaskStep{
		ID:          tk.ID + "-step-inflight",
		TaskID:      tk.ID,
		Description: "in flight at the kill",
		State:       task.StepFailed,
		Result:      "daemon_shutdown", // the boot sweep's stamp (internal/task/store.go)
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := store.StepStore().Create(step); err != nil {
		t.Fatalf("Create step: %v", err)
	}
	return ts, store, tk, step
}

// TestFailedStepsForTask_IgnoresBootShutdownArtifact pins the completion
// predicate: a daemon_shutdown-stamped FAILED row is not a live failure, so
// the resumed execution's completion can finalize the task as COMPLETED
// instead of failed.
func TestFailedStepsForTask_IgnoresBootShutdownArtifact(t *testing.T) {
	ts, _, tk, _ := newShutdownRowHarness(t)

	failed, err := ts.failedStepsForTask(tk.ID)
	if err != nil {
		t.Fatalf("failedStepsForTask: %v", err)
	}
	if len(failed) != 0 {
		t.Fatalf("failedStepsForTask = %d entries, want 0 (daemon_shutdown row is the #258 boot artifact, not a live failure)", len(failed))
	}
}

// TestFailedStepsForTask_RealFailureStillCounts pins the narrowness of the
// exclusion: an ordinary FAILED row (any other result, including a real
// error text the resumed execution wrote) still fails the task.
func TestFailedStepsForTask_RealFailureStillCounts(t *testing.T) {
	ts, store, tk, step := newShutdownRowHarness(t)

	// A real failure overwrites the sentinel with the error text.
	if err := store.StepStore().SetResult(step.ID, "provider 500: quota exhausted"); err != nil {
		t.Fatalf("SetResult: %v", err)
	}
	failed, err := ts.failedStepsForTask(tk.ID)
	if err != nil {
		t.Fatalf("failedStepsForTask: %v", err)
	}
	if len(failed) != 1 {
		t.Fatalf("failedStepsForTask = %d entries, want 1 (a real failure result is never excluded)", len(failed))
	}
}

// TestAllStepsTerminalWithFailures_ShutdownRowTaskCompletes pins the
// finalization predicate end-to-end: every step terminal, the only failed
// row carries the boot-sweep sentinel — the task is NOT failure-shaped, so
// the resumed completion may finalize it as completed.
func TestAllStepsTerminalWithFailures_ShutdownRowTaskCompletes(t *testing.T) {
	ts, _, tk, _ := newShutdownRowHarness(t)

	terminal, err := ts.allStepsTerminalWithFailures(tk.ID)
	if err != nil {
		t.Fatalf("allStepsTerminalWithFailures: %v", err)
	}
	if terminal {
		t.Fatal("allStepsTerminalWithFailures = true, want false (a daemon_shutdown-only task is not failure-finalizable; its resumed completion owns the outcome)")
	}
}

// TestAllStepsTerminalWithFailures_RealFailureStillFinalizes pins the other
// half of the finalization predicate: with a REAL failure result on the row,
// the task is failure-finalizable exactly as before the fix.
func TestAllStepsTerminalWithFailures_RealFailureStillFinalizes(t *testing.T) {
	ts, store, tk, step := newShutdownRowHarness(t)

	if err := store.StepStore().SetResult(step.ID, "provider 500: quota exhausted"); err != nil {
		t.Fatalf("SetResult: %v", err)
	}
	terminal, err := ts.allStepsTerminalWithFailures(tk.ID)
	if err != nil {
		t.Fatalf("allStepsTerminalWithFailures: %v", err)
	}
	if !terminal {
		t.Fatal("allStepsTerminalWithFailures = false, want true (a real failed step still makes the task failure-finalizable)")
	}
}

// TestStepHasError_ShutdownRowIsNotAnError pins the review-side twin: the
// pre-policy review gate must not reject the resumed execution because the
// row it is judging still carries the boot sweep's stale stamp.
func TestStepHasError_ShutdownRowIsNotAnError(t *testing.T) {
	ts, _, _, step := newShutdownRowHarness(t)
	rm := NewReviewManager(ReviewManagerConfig{
		StepStore: ts.stepStore,
	})
	if rm == nil {
		t.Fatal("NewReviewManager returned nil")
	}
	if rm.stepHasError(step) {
		t.Error("stepHasError(daemon_shutdown row) = true, want false (issue #258: the stale boot artifact is not this execution's error)")
	}
	// And a real error on the same row still trips the gate.
	step.Result = `{"success":false,"error":"step failed for real"}`
	if !rm.stepHasError(step) {
		t.Error("stepHasError(real failure) = false, want true (the exclusion must not mask live errors)")
	}
}
