package agent

// Issue #257: the turn journal's run closes at TASK terminalization, not
// per step-job round. TacticalScheduler owns the close through the narrow
// turnRunCloser seam (SetTurnRunCloser / closeTurnRun): completed AND
// failed-terminal close the run; park paths (awaiting_approval /
// needs_info / strict-completion parks) never do — a parked turn stays
// journal-open and resumable (leaf T4 generalized). These pins mirror
// tactical_completion_test.go's harness shape and the daemon wiring pin
// convention (typed-nil through the REAL setter).

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// recordingRunCloser captures CloseRun calls for the seam pins.
type recordingRunCloser struct {
	mu     sync.Mutex
	closed []string
	err    error // returned once, then nil (the failure pin consumes it)
}

func (r *recordingRunCloser) CloseRun(_ context.Context, turnID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		err := r.err
		r.err = nil
		r.closed = append(r.closed, turnID)
		return err
	}
	r.closed = append(r.closed, turnID)
	return nil
}

func (r *recordingRunCloser) closes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.closed...)
}

// completedTaskRig creates a task whose single step is mid-flight and
// returns the job ID OnJobCompleted consumes.
func completedTaskRig(t *testing.T, ts *TacticalScheduler, name string) (taskID, jobID string) {
	t.Helper()
	parentTask := task.NewTask(name, "turn-terminal close pin")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := task.NewTaskStep(parentTask.ID, "do the only step", 0)
	// The D1 strict gate only blocks evidence-less Unreviewed steps; a
	// tool-issued evidence row is the honest "the work happened" proof
	// these pins need to drive the task to StateCompleted without a
	// review manager. The stamp must ride the persisted row BEFORE
	// OnJobCompleted reloads it.
	step.Evidence = []models.Evidence{{Type: "file_exists", Subject: "proof", Value: "1", Source: "file_write"}}
	if err := ts.stepStore.Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step.ID, "job-"+parentTask.ID); err != nil {
		t.Fatalf("set job id: %v", err)
	}
	return parentTask.ID, "job-" + parentTask.ID
}

// TestTacticalTurnRunClose_OnCompletion: the allDone -> completed
// finalization calls the close seam exactly once with the task ID.
func TestTacticalTurnRunClose_OnCompletion(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	closer := &recordingRunCloser{}
	ts.SetTurnRunCloser(closer)

	taskID, jobID := completedTaskRig(t, ts, "tj257-complete")
	resultJSON, _ := json.Marshal(map[string]any{"success": true, "result": "done"})

	if err := ts.OnJobCompleted(t.Context(), jobID, resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	updated, err := ts.taskStore.GetByID(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != task.StateCompleted {
		t.Fatalf("task state = %s, want completed", updated.State)
	}
	got := closer.closes()
	if len(got) != 1 || got[0] != taskID {
		t.Fatalf("CloseRun calls = %v, want exactly [%s] at task terminalization (issue #257)", got, taskID)
	}
}

// TestTacticalTurnRunClose_OnFailedTerminal: a task that finalizes
// failed-terminal closes the run too — a terminal task has nothing left to
// resume.
func TestTacticalTurnRunClose_OnFailedTerminal(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	closer := &recordingRunCloser{}
	ts.SetTurnRunCloser(closer)

	parentTask := task.NewTask("tj257-failed", "failed-terminal close pin")
	parentTask.TotalJobs = 2
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatal(err)
	}
	// Step 0 already failed hard; step 1 completes and drives the
	// any-failed-step -> StateFailed finalization.
	failedStep := task.NewTaskStep(parentTask.ID, "explode", 0)
	failedStep.State = task.StepFailed
	failedStep.Result = "error: boom"
	if err := ts.stepStore.Create(failedStep); err != nil {
		t.Fatal(err)
	}
	okStep := task.NewTaskStep(parentTask.ID, "report", 1)
	if err := ts.stepStore.Create(okStep); err != nil {
		t.Fatal(err)
	}
	if err := ts.stepStore.SetJobID(okStep.ID, "job-tj257-failed"); err != nil {
		t.Fatal(err)
	}
	resultJSON, _ := json.Marshal(map[string]any{"success": true, "result": "reported"})

	if err := ts.OnJobCompleted(t.Context(), "job-tj257-failed", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	updated, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != task.StateFailed {
		t.Fatalf("task state = %s, want failed (failed-terminal)", updated.State)
	}
	got := closer.closes()
	if len(got) != 1 || got[0] != parentTask.ID {
		t.Fatalf("CloseRun calls = %v, want exactly [%s] on failed-terminal", got, parentTask.ID)
	}
}

// TestTacticalTurnRunClose_AwaitingApprovalNeverCloses: the HI-1
// strict-completion park finalizes the TASK-side flow at awaiting_approval
// and must NOT close the run — the parked turn stays journal-open
// (T4 generalized: open until the task reaches a terminal state).
func TestTacticalTurnRunClose_AwaitingApprovalNeverCloses(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	closer := &recordingRunCloser{}
	ts.SetTurnRunCloser(closer)

	// The D1 park: a review-disabled (Unreviewed), evidence-less
	// successfully-terminal step blocks StateCompleted through
	// strictCompletionBlock — exactly the stamp the review-disabled
	// branch persists (terminalizeStepCompleted unreviewed=true).
	parentTask := task.NewTask("tj257-park", "park stays open pin")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatal(err)
	}
	step := task.NewTaskStep(parentTask.ID, "unreviewed work", 0)
	step.State = task.StepCompleted
	step.Unreviewed = true // no Evidence rows: D1 blocks
	if err := ts.stepStore.Create(step); err != nil {
		t.Fatal(err)
	}
	if err := ts.stepStore.SetJobID(step.ID, "job-tj257-park"); err != nil {
		t.Fatal(err)
	}
	resultJSON, _ := json.Marshal(map[string]any{"success": true, "result": "done but unverified"})

	if err := ts.OnJobCompleted(t.Context(), "job-tj257-park", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	updated, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != task.StateAwaitingApproval {
		t.Fatalf("task state = %s, want awaiting_approval (the HI-1 park precondition)", updated.State)
	}
	if got := closer.closes(); len(got) != 0 {
		t.Fatalf("CloseRun calls = %v on the park path, want none (issue #257: a parked turn stays resumable)", got)
	}
}

// TestTacticalTurnRunClose_NilCloserNoOp: without a wired closer the whole
// seam is inert — pre-#257 deployments without the journal are
// byte-identical, and the task outcome is unaffected.
func TestTacticalTurnRunClose_NilCloserNoOp(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	// No SetTurnRunCloser call: the nil field must survive OnJobCompleted.
	taskID, jobID := completedTaskRig(t, ts, "tj257-nil")
	resultJSON, _ := json.Marshal(map[string]any{"success": true})

	if err := ts.OnJobCompleted(t.Context(), jobID, resultJSON); err != nil {
		t.Fatalf("OnJobCompleted with nil closer: %v", err)
	}
	updated, err := ts.taskStore.GetByID(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != task.StateCompleted {
		t.Fatalf("task state = %s, want completed (nil closer must not affect the outcome)", updated.State)
	}
	// The nil-guarded setter ignores nil explicitly too.
	ts.SetTurnRunCloser(nil) //nolint:staticcheck // the nil-ignore IS the contract
}

// TestTacticalTurnRunClose_TypedNilIgnored: the daemon wires a CONCRETE
// *turnjournal.SQLiteJournal (satisfying turnRunCloser structurally); a
// typed-nil pointer boxed into the interface parameter must be ignored by
// the setter, not stored as non-nil (internal/daemon/AGENTS.md typed-nil
// rule). The call below would panic on a stored typed-nil at first close.
func TestTacticalTurnRunClose_TypedNilIgnored(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	var concrete *sqliteJournalFor257 // typed nil
	ts.SetTurnRunCloser(concrete)

	taskID, jobID := completedTaskRig(t, ts, "tj257-typednil")
	resultJSON, _ := json.Marshal(map[string]any{"success": true})
	if err := ts.OnJobCompleted(t.Context(), jobID, resultJSON); err != nil {
		t.Fatalf("OnJobCompleted with a typed-nil closer: %v", err)
	}
	updated, err := ts.taskStore.GetByID(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != task.StateCompleted {
		t.Fatalf("task state = %s, want completed", updated.State)
	}
}

// sqliteJournalFor257 mirrors the concrete store type the daemon boxes
// into the seam (structural satisfaction of turnRunCloser). Declared here
// (not imported) so this test never depends on the turnjournal package's
// construction surface — the structural-satisfaction claim is compile-time
// verified in the daemon wiring.
type sqliteJournalFor257 struct{ fail bool }

func (s *sqliteJournalFor257) CloseRun(context.Context, string) error {
	if s.fail {
		return errors.New("store down")
	}
	return nil
}

// TestTacticalTurnRunClose_BestEffortFailure: a failing close logs and
// never fails the task's finalization (master C2 best-effort posture).
func TestTacticalTurnRunClose_BestEffortFailure(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	closer := &recordingRunCloser{err: errors.New("sqlite busy")}
	ts.SetTurnRunCloser(closer)

	taskID, jobID := completedTaskRig(t, ts, "tj257-busy")
	resultJSON, _ := json.Marshal(map[string]any{"success": true})
	if err := ts.OnJobCompleted(t.Context(), jobID, resultJSON); err != nil {
		t.Fatalf("a failed close must never fail the task finalization: %v", err)
	}
	updated, err := ts.taskStore.GetByID(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != task.StateCompleted {
		t.Fatalf("task state = %s, want completed despite the close failure", updated.State)
	}
	// The close was ATTEMPTED (the boot rehydrate retries settled turns).
	if got := closer.closes(); len(got) != 1 {
		t.Fatalf("CloseRun attempts = %v, want the one failed attempt", got)
	}
}
