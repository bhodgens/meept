package main

// M1 pin: `meept worktree prune --apply` is the production removal path for
// linked worktrees (including the per-phase worktrees under
// <state>/phase-worktrees). It must clear the plan -> worktree binding that
// pointed at the removed directory, or the GUI keeps advertising a branch for
// a dead path and "first acquisition wins" blocks every re-bind forever.
//
// The binding is recorded in the daemon's plans.db (<state_dir>/plans.db;
// gateIsolateHome points MEEPT_HOME there, which is what the clearer resolves
// when the command runs outside cobra, as in these tests).

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/plan"
)

// seedBoundPlan creates <home>/plans.db with one plan bound to worktreePath
// and returns the plan id.
func seedBoundPlan(t *testing.T, home, worktreePath, branch string) string {
	t.Helper()
	store, err := plan.NewSQLiteStore(filepath.Join(home, "plans.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	defer store.Close()
	p := plan.NewPlan("prune binding", "d", "proj", "/plans/prune.md", "sess")
	p.WorktreePath = worktreePath
	p.WorktreeBranch = branch
	if err := store.CreatePlan(context.Background(), p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	return p.ID
}

// loadPlan reads a plan row back out of <home>/plans.db.
func loadPlan(t *testing.T, home, id string) *plan.Plan {
	t.Helper()
	store, err := plan.NewSQLiteStore(filepath.Join(home, "plans.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	defer store.Close()
	p, err := store.GetPlan(context.Background(), id)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	return p
}

// TestWorktreePruneClearsPlanBinding pins the full M1 loop: prune --apply
// removes the worktree AND clears the plan binding, and the cleared row can be
// bound again (a re-provision re-binds instead of being blocked forever).
func TestWorktreePruneClearsPlanBinding(t *testing.T) {
	home := gateIsolateHome(t)
	repo := gateInitRepo(t)
	wt := gateAddWorktree(t, repo, "binding-prune")
	gateMakeMerged(t, repo, wt, "binding-prune")

	const marker = plan.DetachedWorktreeRefPrefix + "cafebab"
	planID := seedBoundPlan(t, home, wt, marker)

	code, out := gatePruneRun("prune", "--repo", repo, "--apply")
	if code != 0 {
		t.Fatalf("prune --apply exit = %d, want 0; out=%q", code, out)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree %s survived --apply", wt)
	}
	if !strings.Contains(out, "cleared stale plan binding") {
		t.Errorf("prune output does not report the cleared binding; out=%q", out)
	}

	got := loadPlan(t, home, planID)
	if got.WorktreePath != "" || got.WorktreeBranch != "" {
		t.Fatalf("binding after prune = (%q, %q); want both empty (stale binding survived the removal)",
			got.WorktreePath, got.WorktreeBranch)
	}

	// Re-provision re-binds: exactly one acquisition wins on a cleared row.
	store, err := plan.NewSQLiteStore(filepath.Join(home, "plans.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	defer store.Close()
	mgr := plan.NewPlanManager(store, nil, config.PlansConfig{}, nil, slog.New(slog.DiscardHandler))
	won, err := mgr.SetPlanWorktree(context.Background(), planID,
		"/state/phase-worktrees/task-rebuilt", plan.DetachedWorktreeRefPrefix+"deadbee")
	if err != nil {
		t.Fatalf("SetPlanWorktree after prune: %v", err)
	}
	if !won {
		t.Fatal("re-bind after prune lost; a cleared binding must be acquirable again")
	}
	rebound := loadPlan(t, home, planID)
	if rebound.WorktreePath != "/state/phase-worktrees/task-rebuilt" {
		t.Fatalf("re-bound path = %q; want the new provisioned path", rebound.WorktreePath)
	}
}

// TestWorktreePruneReportOnlyKeepsBinding pins the honest boundary: without
// --apply nothing is removed, so nothing is cleared either.
func TestWorktreePruneReportOnlyKeepsBinding(t *testing.T) {
	home := gateIsolateHome(t)
	repo := gateInitRepo(t)
	wt := gateAddWorktree(t, repo, "binding-keep")
	gateMakeMerged(t, repo, wt, "binding-keep")

	planID := seedBoundPlan(t, home, wt, "feat/keep")

	code, out := gatePruneRun("prune", "--repo", repo)
	if code != 0 {
		t.Fatalf("report-only exit = %d, want 0; out=%q", code, out)
	}
	got := loadPlan(t, home, planID)
	if got.WorktreePath != wt || got.WorktreeBranch != "feat/keep" {
		t.Fatalf("report-only run changed the binding: (%q, %q); want it intact",
			got.WorktreePath, got.WorktreeBranch)
	}
}

// TestWorktreePruneMissingPlanStoreIsNoop pins that pruning an unbound
// worktree in a home with no plans.db neither fails nor creates the store.
func TestWorktreePruneMissingPlanStoreIsNoop(t *testing.T) {
	home := gateIsolateHome(t)
	repo := gateInitRepo(t)
	wt := gateAddWorktree(t, repo, "binding-none")
	gateMakeMerged(t, repo, wt, "binding-none")

	code, out := gatePruneRun("prune", "--repo", repo, "--apply")
	if code != 0 {
		t.Fatalf("prune --apply exit = %d, want 0; out=%q", code, out)
	}
	if _, err := os.Stat(filepath.Join(home, "plans.db")); !os.IsNotExist(err) {
		t.Fatalf("prune created %s; it must not mint plan store state", filepath.Join(home, "plans.db"))
	}
}
