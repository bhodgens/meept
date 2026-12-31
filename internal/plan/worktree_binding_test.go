package plan

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// TestPlanWorktreeColumnsRoundTrip covers the persistence shape of the
// plan -> worktree/branch binding: the two columns survive INSERT, the
// single-row scan, the list scan, and an UpdatePlan that clears them.
func TestPlanWorktreeColumnsRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)

	p := newTestPlan("worktree round trip")
	p.WorktreePath = "/tmp/phase-worktrees/task-x-build"
	p.WorktreeBranch = "feat/planwt"
	if err := store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}

	got, err := store.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if got.WorktreePath != p.WorktreePath {
		t.Errorf("WorktreePath = %q; want %q", got.WorktreePath, p.WorktreePath)
	}
	if got.WorktreeBranch != p.WorktreeBranch {
		t.Errorf("WorktreeBranch = %q; want %q", got.WorktreeBranch, p.WorktreeBranch)
	}

	// The list path scans through scanPlans, a separate column list.
	list, err := store.ListPlans(ctx, "test-project", 10)
	if err != nil {
		t.Fatalf("ListPlans: %v", err)
	}
	var listed *Plan
	for _, row := range list {
		if row.ID == p.ID {
			listed = row
			break
		}
	}
	if listed == nil {
		t.Fatal("plan missing from ListPlans")
	}
	if listed.WorktreePath != p.WorktreePath || listed.WorktreeBranch != p.WorktreeBranch {
		t.Errorf("listed binding = (%q, %q); want (%q, %q)",
			listed.WorktreePath, listed.WorktreeBranch, p.WorktreePath, p.WorktreeBranch)
	}

	// Clearing writes NULL/empty and reads back empty.
	got.WorktreePath = ""
	got.WorktreeBranch = ""
	if err := store.UpdatePlan(ctx, got); err != nil {
		t.Fatalf("UpdatePlan(clear): %v", err)
	}
	cleared, err := store.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after clear: %v", err)
	}
	if cleared.WorktreePath != "" || cleared.WorktreeBranch != "" {
		t.Errorf("cleared binding = (%q, %q); want both empty", cleared.WorktreePath, cleared.WorktreeBranch)
	}
}

// TestPlanWorktreeBindingRecordAndClear covers the manager seam the
// provisioner writes through: RecordWorktreeByTask binds path+branch on the
// plan registered for the task, first acquisition wins over later phase
// worktrees, ClearPlanWorktree removes both, and an unbound task is a no-op.
func TestPlanWorktreeBindingRecordAndClear(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	mgr := NewPlanManager(store, nil, config.PlansConfig{Mode: "off"}, nil, slog.Default())

	p := newTestPlan("worktree binding")
	if err := store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	mgr.RegisterTaskPlan("task-wt", p.ID)

	if err := mgr.RecordWorktreeByTask(ctx, "task-wt", "/state/phase-worktrees/task-wt-build", "feat/planwt"); err != nil {
		t.Fatalf("RecordWorktreeByTask: %v", err)
	}
	got, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if got.WorktreePath != "/state/phase-worktrees/task-wt-build" {
		t.Errorf("WorktreePath = %q; want the provisioned path", got.WorktreePath)
	}
	if got.WorktreeBranch != "feat/planwt" {
		t.Errorf("WorktreeBranch = %q; want feat/planwt", got.WorktreeBranch)
	}

	// A later phase worktree must not overwrite the plan-level binding.
	if err := mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/task-wt-deploy", "feat/other"); err != nil {
		t.Fatalf("SetPlanWorktree(second): %v", err)
	}
	kept, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after second: %v", err)
	}
	if kept.WorktreePath != got.WorktreePath || kept.WorktreeBranch != got.WorktreeBranch {
		t.Errorf("second acquisition overwrote binding: (%q, %q)", kept.WorktreePath, kept.WorktreeBranch)
	}

	// Clearing (the worktree-removed path) removes both fields.
	if err := mgr.ClearWorktreeByTask(ctx, "task-wt"); err != nil {
		t.Fatalf("ClearWorktreeByTask: %v", err)
	}
	cleared, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after clear: %v", err)
	}
	if cleared.WorktreePath != "" || cleared.WorktreeBranch != "" {
		t.Errorf("cleared binding = (%q, %q); want both empty", cleared.WorktreePath, cleared.WorktreeBranch)
	}

	// An unbound task is a silent no-op (no plan, no error).
	if err := mgr.RecordWorktreeByTask(ctx, "task-unbound", "/x", "y"); err != nil {
		t.Errorf("RecordWorktreeByTask(unbound) = %v; want nil", err)
	}
	if err := mgr.ClearWorktreeByTask(ctx, "task-unbound"); err != nil {
		t.Errorf("ClearWorktreeByTask(unbound) = %v; want nil", err)
	}
}

// TestPlanWorktreeBindingEmptyPathNoop pins that a SetPlanWorktree with no
// path cannot bind a branch alone (the drawer keys the tag on a branch, but a
// branch without the worktree it was created for would be a lie).
func TestPlanWorktreeBindingEmptyPathNoop(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	mgr := NewPlanManager(store, nil, config.PlansConfig{Mode: "off"}, nil, slog.Default())

	p := newTestPlan("empty path")
	if err := store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if err := mgr.SetPlanWorktree(ctx, p.ID, "", "feat/ghost"); err != nil {
		t.Fatalf("SetPlanWorktree: %v", err)
	}
	got, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if got.WorktreePath != "" || got.WorktreeBranch != "" {
		t.Errorf("binding = (%q, %q); want both empty", got.WorktreePath, got.WorktreeBranch)
	}
	if strings.TrimSpace(got.WorktreeBranch) != "" {
		t.Errorf("branch alone was bound: %q", got.WorktreeBranch)
	}
}
