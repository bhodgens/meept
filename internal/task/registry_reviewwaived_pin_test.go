package task

// Issue #293 reconciliation (owner ruling, 2026-12-21): the review-DISABLED
// terminalization branch stamps steps Unreviewed+ReviewWaived, but the stamp
// is an AUDIT marker only — it does NOT exempt a step from the D3 predicate
// (AllStepsHaveTerminalEvidence). The owner chose option (b) "keep the
// approval gate, surface as awaiting-approval" for review-disabled
// deployments, so a waived, evidence-less terminal step keeps D3 false and
// the strict auto-complete PARKS the task, same as a bare Unreviewed step.
// These pins live at the registry seam:
//   - waived: D3 stays false -> CompleteJob parks at awaiting_approval;
//   - bare Unreviewed: same park (the strictness baseline, unchanged).
// Persistence of the stamp is covered by the round-trip test below and the
// column-parity pin (step_phase_column_parity_test.go, 31 placeholders).

import (
	"context"
	"testing"
)

// TestCompleteJobStrictReviewWaivedStepParks pins the reconciled #293
// semantics at the D3 gate: a terminal step stamped Unreviewed+ReviewWaived
// with ZERO evidence rows must NOT satisfy AllStepsHaveTerminalEvidence —
// the audit stamp never bypasses the strict gate — so CompleteJob parks the
// task at awaiting_approval (owner option (b)) instead of completing it.
// An earlier draft exempted waived steps; the owner ruling supersedes it.
func TestCompleteJobStrictReviewWaivedStepParks(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "293 d3 waived pin", "review-disabled strict park")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	step := NewTaskStep(created.ID, "review-disabled complete", 0)
	step.State = StepCompleted
	step.Unreviewed = true
	step.ReviewWaived = true
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.AllStepsHaveTerminalEvidence() {
		t.Fatal("AllStepsHaveTerminalEvidence() = true for an Unreviewed+ReviewWaived terminal step — the audit stamp must NOT satisfy D3 (issue #293(b) owner ruling: review-disabled deployments PARK, they do not complete)")
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}
	got, err = reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get after CompleteJob: %v", err)
	}
	if got.State != StateAwaitingApproval {
		t.Fatalf("state = %s, want awaiting_approval — a waived, evidence-less step must keep the strict park (owner option (b)); the stamp is audit-only", got.State)
	}
}

// TestCompleteJobStrictBareUnreviewedStepParks pins the strictness baseline:
// an Unreviewed terminal step WITHOUT the stamp (a no-review path inside a
// review-ENABLED deployment — reviewer error, pair-managed handoff) blocks:
// evidence rows the review pipeline could have produced were not, so the
// strict park at awaiting_approval must hold. Same outcome as the waived
// shape above — the stamp differs only as audit provenance.
func TestCompleteJobStrictBareUnreviewedStepParks(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "293 d3 no-waiver pin", "review-enabled no-review path keeps blocking")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	step := NewTaskStep(created.ID, "reviewer-error terminalization", 0)
	step.State = StepCompleted
	step.Unreviewed = true
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.AllStepsHaveTerminalEvidence() {
		t.Fatal("AllStepsHaveTerminalEvidence() = true for a bare Unreviewed terminal step — strictness must be preserved for no-review paths inside review-ENABLED deployments (issue #293 scope rule)")
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}
	got, err = reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get after CompleteJob: %v", err)
	}
	if got.State != StateAwaitingApproval {
		t.Fatalf("state = %s, want awaiting_approval — a bare Unreviewed step must keep the strict park (no stamp stamped)", got.State)
	}
}

// TestStepStore_ReviewWaivedRoundTrip pins the persistence surface: the
// review_waived stamp survives Create->GetByID and ListByTaskID, and an
// Update cannot silently drop it (the full-width UPDATE serializes it like
// every other column — parity pinned at 31 placeholders).
func TestStepStore_ReviewWaivedRoundTrip(t *testing.T) {
	store := newTestStepStore(t)

	waived := NewTaskStep("task-293-rt", "waived step", 0)
	waived.State = StepCompleted
	waived.Unreviewed = true
	waived.ReviewWaived = true
	if err := store.Create(waived); err != nil {
		t.Fatalf("Create: %v", err)
	}
	bare := NewTaskStep("task-293-rt", "bare unreviewed step", 1)
	bare.State = StepCompleted
	bare.Unreviewed = true
	if err := store.Create(bare); err != nil {
		t.Fatalf("Create bare: %v", err)
	}

	gotWaived, err := store.GetByID(waived.ID)
	if err != nil {
		t.Fatalf("GetByID waived: %v", err)
	}
	if !gotWaived.Unreviewed || !gotWaived.ReviewWaived {
		t.Fatalf("waived step round-trip lost its stamps: unreviewed=%v review_waived=%v, want both true", gotWaived.Unreviewed, gotWaived.ReviewWaived)
	}

	gotBare, err := store.GetByID(bare.ID)
	if err != nil {
		t.Fatalf("GetByID bare: %v", err)
	}
	if gotBare.ReviewWaived {
		t.Fatal("bare step round-trip gained review_waived=true — the audit stamp must be set only by the review-disabled branch")
	}

	steps, err := store.ListByTaskID("task-293-rt")
	if err != nil {
		t.Fatalf("ListByTaskID: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("ListByTaskID returned %d steps, want 2", len(steps))
	}
	// Full-width UPDATE must serialize the stamp: flip the bare step to the
	// review-disabled shape and confirm the column persists.
	gotBare.ReviewWaived = true
	if err := store.Update(gotBare); err != nil {
		t.Fatalf("Update: %v", err)
	}
	after, err := store.GetByID(bare.ID)
	if err != nil {
		t.Fatalf("GetByID after update: %v", err)
	}
	if !after.ReviewWaived {
		t.Fatal("Update dropped review_waived=true — the full-width UPDATE must serialize the audit stamp")
	}
}
