package task

// Issue #293 (HI-1 fix): the review-DISABLED terminalization branch stamps
// steps Unreviewed+ReviewWaived because the review pipeline could never
// produce evidence rows in that deployment. Both strict gates (agent D1,
// registry D3) must EXEMPT such steps; a bare Unreviewed step (a no-review
// path inside a review-ENABLED deployment — reviewer error, pair-managed
// handoff) keeps blocking. These pins live at the registry seam:
//   - waived: AllStepsHaveTerminalEvidence true -> strict auto-complete fires;
//   - bare Unreviewed: predicate false -> the park at awaiting_approval holds.
// Persistence of the stamp is covered by the round-trip test below and the
// column-parity pin (step_phase_column_parity_test.go, now 31 placeholders).

import (
	"context"
	"testing"
)

// TestCompleteJobStrictReviewWaivedStepCompletes pins the #293 waiver at the
// D3 gate: a terminal step stamped Unreviewed+ReviewWaived with ZERO
// evidence rows must satisfy AllStepsHaveTerminalEvidence and let the strict
// auto-complete fire — review-disabled deployments would otherwise park
// every task forever under the shipped completion_strict=true default.
func TestCompleteJobStrictReviewWaivedStepCompletes(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "293 d3 waiver pin", "review-disabled strict completion")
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
	if !got.AllStepsHaveTerminalEvidence() {
		t.Fatal("AllStepsHaveTerminalEvidence() = false for an Unreviewed+ReviewWaived terminal step — the #293 waiver is not wired into D3; review-disabled deployments park forever under strict")
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}
	got, err = reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get after CompleteJob: %v", err)
	}
	if got.State != StateCompleted {
		t.Fatalf("state = %s, want completed — a waived Unreviewed step must satisfy strict completion (issue #293)", got.State)
	}
}

// TestCompleteJobStrictBareUnreviewedStepParks pins the strictness boundary:
// an Unreviewed terminal step WITHOUT the waiver (a no-review path inside a
// review-ENABLED deployment — reviewer error, pair-managed handoff) keeps
// blocking: evidence rows the review pipeline could have produced were not,
// so the strict park at awaiting_approval must hold.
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
		t.Fatalf("state = %s, want awaiting_approval — a bare Unreviewed step must keep the strict park (no waiver stamped)", got.State)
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
	if !gotWaived.ReviewWaived {
		t.Fatal("ReviewWaived lost on GetByID — the stamp is not persisted on Create/scan")
	}
	if !gotWaived.Unreviewed {
		t.Fatal("Unreviewed lost on GetByID — fixture drift")
	}

	gotBare, err := store.GetByID(bare.ID)
	if err != nil {
		t.Fatalf("GetByID bare: %v", err)
	}
	if gotBare.ReviewWaived {
		t.Fatal("ReviewWaived = true on a step created without it — the DEFAULT FALSE / bind order leaks across rows")
	}

	// The full-width Update path must carry the stamp too: flip bare -> waived.
	gotBare.ReviewWaived = true
	if err := store.Update(gotBare); err != nil {
		t.Fatalf("Update: %v", err)
	}
	after, err := store.GetByID(bare.ID)
	if err != nil {
		t.Fatalf("GetByID after Update: %v", err)
	}
	if !after.ReviewWaived {
		t.Fatal("ReviewWaived not persisted by Update — the full-width UPDATE drops the column")
	}

	// The batch listing must see both stamps (scanStepRows shape).
	listed, err := store.ListByTaskID("task-293-rt")
	if err != nil {
		t.Fatalf("ListByTaskID: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("listed %d steps, want 2", len(listed))
	}
	for _, s := range listed {
		if !s.ReviewWaived {
			t.Errorf("step %s: ReviewWaived = false after %s was flipped — the batch SELECT/scan misses the column", s.ID, bare.ID)
		}
		if !s.Unreviewed {
			t.Errorf("step %s: Unreviewed lost in the batch scan — fixture/scan drift", s.ID)
		}
	}
}
