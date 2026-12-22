package agent

// Issue #293 (HI-1 fix) pins at the tactical seam: only the review-DISABLED
// terminalization branch stamps ReviewWaived, so under completion_strict=true
//   - a review-disabled deployment's step (Unreviewed+ReviewWaived, no
//     evidence rows) passes strictCompletionBlock and the task completes;
//   - a review-ENABLED no-review path (reviewer error -> bare Unreviewed,
//     no evidence rows) keeps blocking and the task parks at
//     awaiting_approval.
// The registry-side D3 twin lives in internal/task/registry_reviewwaived_pin_test.go.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// driveSingleStepCompletion creates a one-step executing task and drives
// OnJobCompleted for its only job; the step runs no evidence-producing flow,
// so the terminalization branch under test decides the strict outcome.
func driveSingleStepCompletion(t *testing.T, ts *TacticalScheduler, taskName string, jobID string) *task.Task {
	t.Helper()

	parentTask := task.NewTask(taskName, "issue 293 strict completion pin")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	step := task.NewTaskStep(parentTask.ID, "do the work", 0)
	if err := ts.stepStore.Create(step); err != nil {
		t.Fatalf("failed to create step: %v", err)
	}
	if err := ts.stepStore.SetJobID(step.ID, jobID); err != nil {
		t.Fatalf("failed to set job ID: %v", err)
	}
	resultJSON, _ := json.Marshal(map[string]any{"success": true, "result": "done"})
	if err := ts.OnJobCompleted(t.Context(), jobID, resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	got, err := ts.taskStore.GetByID(parentTask.ID)
	if err != nil {
		t.Fatalf("failed to get task after completion: %v", err)
	}
	return got
}

// TestTacticalScheduler_ReviewDisabledStrictCompletes pins the #293 waiver:
// with NO review manager and completion_strict=true (the shipped default),
// the review-disabled terminalization stamps the step Unreviewed+ReviewWaived
// and the task COMPLETES — before the fix this exact fixture parked at
// awaiting_approval forever, because strict D1 demanded evidence rows the
// review pipeline could never have produced.
func TestTacticalScheduler_ReviewDisabledStrictCompletes(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()
	// newTacticalTestSetup wires no ReviewManager: review is disabled.
	// completionStrict is already true (the shipped default).

	got := driveSingleStepCompletion(t, ts, "293-review-disabled-strict", "job-293-rd-1")

	if got.State != task.StateCompleted {
		t.Fatalf("task state = %q, want %q — a review-disabled deployment must satisfy strict completion via the review_waived stamp (issue #293)", got.State, task.StateCompleted)
	}

	steps, err := ts.stepStore.ListByTaskID(got.ID)
	if err != nil {
		t.Fatalf("ListByTaskID: %v", err)
	}
	if len(steps) != 1 {
		t.Fatalf("step count = %d, want 1", len(steps))
	}
	if !steps[0].Unreviewed || !steps[0].ReviewWaived {
		t.Fatalf("step stamps: unreviewed=%v review_waived=%v, want both true — the review-disabled terminalization must persist the waiver (and it must survive the store round-trip)", steps[0].Unreviewed, steps[0].ReviewWaived)
	}
}

// TestTacticalScheduler_ReviewEnabledReviewerErrorNoWaiver pins the #293
// scope rule on the other no-review path: with a review manager ENABLED
// whose ReviewStep call errors, the terminalization stamps NEITHER flag —
// no Unreviewed (pre-existing F3 behavior: a reviewer crash must not block
// the task, pinned by TestTacticalScheduler_ReviewerErrorDoesNotBlockTask)
// and, new with #293, no ReviewWaived. The waiver marks the
// review-DISABLED branch ONLY; if it ever leaked onto the reviewer-error
// path, a review-enabled deployment could lose review coverage silently.
//
// Fixture mirrors TestTacticalScheduler_ReviewerErrorDoesNotBlockTask: the
// registered reviewer spec has no LLM client, so RunOnce fails with
// ErrNoLLMClient and ReviewStep returns an error — the reviewer-ERROR
// terminalization path. Three steps so the policy skips the trivial-task
// heuristic and actually attempts review.
func TestTacticalScheduler_ReviewEnabledReviewerErrorNoWaiver(t *testing.T) {
	var registry *AgentRegistry
	ts, _, _, cleanup := newGateTestScheduler(t, func(cfg *TacticalSchedulerConfig) {
		registry = NewAgentRegistry(RegistryConfig{Logger: slogDiscardLogger()})
		if err := registry.RegisterSpec(&AgentSpec{ID: "test-reviewer", Name: "test-reviewer"}); err != nil {
			t.Fatalf("register reviewer spec: %v", err)
		}
		cfg.ReviewManager = NewReviewManager(ReviewManagerConfig{
			Registry:  registry,
			StepStore: cfg.StepStore,
			TaskStore: cfg.TaskStore,
			Logger:    slogDiscardLogger(),
		})
	})
	defer cleanup()
	ts.completionStrict = true

	parent := newGateTestTask(t, ts, "293-reviewer-error-park", 3)
	for range 2 {
		done := newGateTestStep(t, ts, parent.ID, "", "", "already done")
		if err := ts.stepStore.SetState(done.ID, task.StepCompleted); err != nil {
			t.Fatalf("complete sibling step: %v", err)
		}
	}
	step := newGateTestStep(t, ts, parent.ID, "job-293-re-1", "file_write", "artifact produced")

	resultJSON, err := json.Marshal(map[string]any{"success": true, "result": "artifact produced"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.OnJobCompleted(t.Context(), "job-293-re-1", resultJSON); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	persisted, err := ts.stepStore.GetByID(step.ID)
	if err != nil || persisted == nil {
		t.Fatalf("failed to re-read step: %v", err)
	}
	if persisted.Unreviewed {
		t.Fatal("step unreviewed = true — the reviewer-error path passes unreviewed=false (pre-existing F3 behavior); a stamp here is fixture/scope drift")
	}
	if persisted.ReviewWaived {
		t.Fatal("step review_waived = true — the reviewer-error path must NOT stamp the waiver; only the review-disabled branch waives (issue #293 scope rule)")
	}
	if persisted.State != task.StepCompleted {
		t.Fatalf("persisted step state = %q, want %q — the reviewer-error path must terminalize (F3)", persisted.State, task.StepCompleted)
	}
}

// TestTacticalScheduler_ReviewWaivedExemptsD1 drives strictCompletionBlock
// directly through the tactical gate: an Unreviewed+ReviewWaived terminal
// step with zero evidence rows yields no block reason, while the identical
// bare-Unreviewed step still blocks. This isolates the D1 predicate from the
// task-finalization flow.
func TestTacticalScheduler_ReviewWaivedExemptsD1(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()

	parentTask := task.NewTask("293-d1-isolation", "direct D1 predicate pin")
	parentTask.TotalJobs = 1
	parentTask.SetState(task.StateExecuting)
	if err := ts.taskStore.Create(parentTask); err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	waived := task.NewTaskStep(parentTask.ID, "waived step", 0)
	waived.State = task.StepCompleted
	waived.Unreviewed = true
	waived.ReviewWaived = true
	if err := ts.stepStore.Create(waived); err != nil {
		t.Fatalf("seed waived step: %v", err)
	}
	if reason := ts.strictCompletionBlock(parentTask.ID); reason != "" {
		t.Fatalf("strictCompletionBlock = %q, want \"\" for an Unreviewed+ReviewWaived terminal step (waiver must exempt D1)", reason)
	}

	bare := task.NewTaskStep(parentTask.ID, "bare unreviewed step", 1)
	bare.State = task.StepCompleted
	bare.Unreviewed = true
	if err := ts.stepStore.Create(bare); err != nil {
		t.Fatalf("seed bare step: %v", err)
	}
	reason := ts.strictCompletionBlock(parentTask.ID)
	if reason == "" {
		t.Fatal("strictCompletionBlock = \"\" with a bare Unreviewed evidence-less step present — strictness lost; the waiver must be the ONLY exemption")
	}
	if !strings.Contains(reason, bare.ID) {
		t.Fatalf("block reason %q does not name the offending step %s", reason, bare.ID)
	}
}
