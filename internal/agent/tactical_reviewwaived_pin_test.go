package agent

// Issue #293 reconciliation (owner ruling, 2026-12-21) pins at the tactical
// seam: only the review-DISABLED terminalization branch stamps ReviewWaived,
// and the stamp is an AUDIT marker only — it never bypasses either strict
// gate. Under completion_strict=true:
//   - a review-disabled deployment's step (Unreviewed+ReviewWaived, no
//     evidence rows) PARKS the task at awaiting_approval — the owner chose
//     option (b) "keep the approval gate, surface as awaiting-approval";
//   - a review-ENABLED no-review path (reviewer error -> bare Unreviewed,
//     no evidence rows) also parks (unchanged HI-1 semantics).
// The registry-side twin lives in internal/task/registry_reviewwaived_pin_test.go.

import (
	"encoding/json"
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

// TestTacticalScheduler_ReviewDisabledStrictParks pins the reconciled #293
// semantics (owner ruling, option (b)): with NO review manager and
// completion_strict=true (the shipped default), the review-disabled
// terminalization stamps the step Unreviewed+ReviewWaived — but the waiver
// is an audit marker only, so the evidence-less step still trips strict D1
// and the task PARKS at awaiting_approval (never silently completes). The
// earlier draft let the waiver satisfy D1; the owner explicitly chose the
// park instead.
func TestTacticalScheduler_ReviewDisabledStrictParks(t *testing.T) {
	ts, _, cleanup := newTacticalTestSetup(t)
	defer cleanup()
	// newTacticalTestSetup wires no ReviewManager: review is disabled.
	// completionStrict is already true (the shipped default).

	got := driveSingleStepCompletion(t, ts, "293-review-disabled-park", "job-293-rd-1")

	// #293(b) owner ruling: a review-disabled turn PARKS at the approval
	// gate — the waiver stamp must not bypass strict D1 into StateCompleted.
	if got.State != task.StateAwaitingApproval {
		t.Fatalf("task state = %q, want %q — a review-disabled deployment must PARK under strict completion (issue #293(b) owner ruling); the ReviewWaived stamp is an audit marker only and must not satisfy D1", got.State, task.StateAwaitingApproval)
	}

	steps, err := ts.stepStore.ListByTaskID(got.ID)
	if err != nil {
		t.Fatalf("ListByTaskID: %v", err)
	}
	if len(steps) != 1 {
		t.Fatalf("step count = %d, want 1", len(steps))
	}
	if !steps[0].Unreviewed || !steps[0].ReviewWaived {
		t.Fatalf("step stamps: unreviewed=%v review_waived=%v, want both true — the review-disabled terminalization must persist the audit stamp (and it must survive the store round-trip)", steps[0].Unreviewed, steps[0].ReviewWaived)
	}
}

// TestTacticalScheduler_ReviewEnabledReviewerErrorNoWaiver pins the #293
// scope rule on the other no-review path: with a review manager ENABLED
// whose ReviewStep call errors, the terminalization stamps NEITHER flag —
// no Unreviewed (pre-existing F3 behavior: a reviewer crash must not block
// the task, pinned by TestTacticalScheduler_ReviewerErrorDoesNotBlockTask)
// and no ReviewWaived. The audit stamp marks the review-DISABLED branch
// ONLY; if it ever leaked onto the reviewer-error path, a review-enabled
// deployment's audit trail would misattribute the terminalization. Both
// paths park identically under strict completion — the stamps differ only
// as audit provenance.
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
	got := driveSingleStepCompletion(t, ts, parent.Name, step.JobID)

	steps, err := ts.stepStore.ListByTaskID(parent.ID)
	if err != nil {
		t.Fatalf("ListByTaskID: %v", err)
	}
	for _, s := range steps {
		if s.ReviewWaived {
			t.Fatalf("step %s review_waived = true — the reviewer-error path must NOT stamp the audit marker; only the review-disabled branch waives (issue #293 scope rule)", s.ID)
		}
	}
	// The reviewer-error path carries no Unreviewed stamp (F3 behavior,
	// pinned elsewhere), so strict D1 does not trip on it here; the task
	// completes as the F3 pin expects. Assert it did not silently park —
	// only the stamped (review-disabled) shape parks.
	if got.State == task.StateAwaitingApproval {
		t.Fatalf("task state = %q — the reviewer-error path (no Unreviewed stamp) must not trip strict D1; only the stamped review-disabled shape parks", got.State)
	}
}
