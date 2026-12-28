package plan

// manager_list_states_test.go — pins ListPlansInStates, the exported
// approved-family enumeration the n8n promotion wiring uses after the
// live-acceptance finding (2026-12-27): ApprovePlan does not rest at
// "approved" (Synthesize races approved -> synthesizing -> executing ->
// completed), so state=="approved"-only listings find zero candidates
// in production.

import (
	"context"
	"testing"
)

func TestListPlansInStates_MultiStateOrderAndLimit(t *testing.T) {
	mgr := setupTestManager(t)
	ctx := context.Background()

	// One plan per state we care about, driven through the real
	// lifecycle where possible, store-poked where the lifecycle has no
	// seam (synthesizing is a lease claim).
	approved, err := mgr.CreatePlan(ctx, "family approved", "d", "proj", t.TempDir(), "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, approved.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := mgr.ApprovePlan(ctx, approved.ID, "", "tester"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	// Park a second plan at completed and a third at cancelled: only
	// the family states may appear in the listing.
	completed, err := mgr.CreatePlan(ctx, "family completed", "d", "proj", t.TempDir(), "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, completed.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := mgr.ApprovePlan(ctx, completed.ID, "", "tester"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := mgr.store.SetPlanState(ctx, completed.ID, StateCompleted); err != nil {
		t.Fatalf("set completed: %v", err)
	}
	cancelled, err := mgr.CreatePlan(ctx, "family cancelled", "d", "proj", t.TempDir(), "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, cancelled.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := mgr.RejectPlan(ctx, cancelled.ID, "", "tester", "no"); err != nil {
		t.Fatalf("reject: %v", err)
	}

	got, err := mgr.ListPlansInStates(ctx, StateApproved, StateSynthesizing, StateExecuting, StateCompleted, StateConfirmed)
	if err != nil {
		t.Fatalf("ListPlansInStates: %v", err)
	}
	ids := map[string]int{}
	for i, p := range got {
		ids[p.ID] = i
	}
	if _, ok := ids[approved.ID]; !ok {
		t.Errorf("approved plan %s missing from family listing: %v", approved.ID, ids)
	}
	if _, ok := ids[completed.ID]; !ok {
		t.Errorf("completed plan %s missing from family listing: %v", completed.ID, ids)
	}
	if _, ok := ids[cancelled.ID]; ok {
		t.Errorf("cancelled plan %s must NOT appear in the family listing", cancelled.ID)
	}

	// Argument order: the approved-state block precedes the
	// completed-state block (state-major ordering, store's
	// updated_at DESC inside each state).
	if ids[approved.ID] > ids[completed.ID] {
		t.Errorf("order: approved at %d must come before completed at %d (argument order)", ids[approved.ID], ids[completed.ID])
	}

	// Empty argument list yields nothing, no error.
	none, err := mgr.ListPlansInStates(ctx)
	if err != nil || len(none) != 0 {
		t.Errorf("empty states = (%d, %v), want (0, nil)", len(none), err)
	}
}

func TestListPlansInStates_SingleState(t *testing.T) {
	mgr := setupTestManager(t)
	ctx := context.Background()
	p, err := mgr.CreatePlan(ctx, "single state", "d", "proj", t.TempDir(), "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := mgr.SubmitPlan(ctx, p.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}
	// Zero config auto-approves in this harness? setupTestManager has
	// RequireApproval=true, so the plan sits at pending_approval.
	if got, lerr := mgr.ListPlansInStates(ctx, StatePendingApproval); lerr != nil {
		t.Fatalf("ListPlansInStates: %v", lerr)
	} else {
		found := false
		for _, q := range got {
			if q.ID == p.ID {
				found = true
			}
		}
		if !found {
			t.Errorf("pending_approval listing %d rows, want the submitted plan %s", len(got), p.ID)
		}
	}
}
