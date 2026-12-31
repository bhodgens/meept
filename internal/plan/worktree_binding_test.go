package plan

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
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
// worktrees (the loser reports false instead of overwriting), ClearPlanWorktree
// removes both and re-arms binding, and an unbound task is a no-op.
func TestPlanWorktreeBindingRecordAndClear(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	mgr := NewPlanManager(store, nil, config.PlansConfig{Mode: "off"}, nil, slog.Default())

	p := newTestPlan("worktree binding")
	if err := store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	mgr.RegisterTaskPlan("task-wt", p.ID)

	won, err := mgr.RecordWorktreeByTask(ctx, "task-wt", "/state/phase-worktrees/task-wt-build", "feat/planwt")
	if err != nil {
		t.Fatalf("RecordWorktreeByTask: %v", err)
	}
	if !won {
		t.Fatal("RecordWorktreeByTask won = false; want true for the first acquisition")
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

	// A later phase worktree must not overwrite the plan-level binding, and
	// the loser must be TOLD it lost (won == false).
	won, err = mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/task-wt-deploy", "feat/other")
	if err != nil {
		t.Fatalf("SetPlanWorktree(second): %v", err)
	}
	if won {
		t.Error("second acquisition won = true; want false (first acquisition wins)")
	}
	kept, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after second: %v", err)
	}
	if kept.WorktreePath != got.WorktreePath || kept.WorktreeBranch != got.WorktreeBranch {
		t.Errorf("second acquisition overwrote binding: (%q, %q)", kept.WorktreePath, kept.WorktreeBranch)
	}

	// Clearing (the worktree-removed path) removes both fields.
	won, err = mgr.ClearWorktreeByTask(ctx, "task-wt")
	if err != nil {
		t.Fatalf("ClearWorktreeByTask: %v", err)
	}
	if !won {
		t.Error("ClearWorktreeByTask won = false; want true (a binding existed)")
	}
	cleared, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after clear: %v", err)
	}
	if cleared.WorktreePath != "" || cleared.WorktreeBranch != "" {
		t.Errorf("cleared binding = (%q, %q); want both empty", cleared.WorktreePath, cleared.WorktreeBranch)
	}

	// A clear re-arms binding: the next acquisition wins again (the M1
	// stale-forever defect was that "first acquisition wins" blocked this).
	won, err = mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/task-wt-rebuild", "feat/rebound")
	if err != nil {
		t.Fatalf("SetPlanWorktree after clear: %v", err)
	}
	if !won {
		t.Error("re-bind after clear won = false; want true (a cleared row must be bindable again)")
	}
	rebound, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after re-bind: %v", err)
	}
	if rebound.WorktreePath != "/state/phase-worktrees/task-wt-rebuild" {
		t.Errorf("re-bound WorktreePath = %q; want the new path", rebound.WorktreePath)
	}

	// An unbound task is a silent no-op (no plan, no error).
	if won, err := mgr.RecordWorktreeByTask(ctx, "task-unbound", "/x", "y"); err != nil || won {
		t.Errorf("RecordWorktreeByTask(unbound) = (%v, %v); want (false, nil)", won, err)
	}
	if won, err := mgr.ClearWorktreeByTask(ctx, "task-unbound"); err != nil || won {
		t.Errorf("ClearWorktreeByTask(unbound) = (%v, %v); want (false, nil)", won, err)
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
	if won, err := mgr.SetPlanWorktree(ctx, p.ID, "", "feat/ghost"); err != nil || won {
		t.Fatalf("SetPlanWorktree = (%v, %v); want (false, nil)", won, err)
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

// TestPlanWorktreeDetachedMarkerRoundTrip pins the M2 representation: a plan
// whose worktree is detached stores an explicit marker ("detached at <sha>"),
// never the project branch it was created from and never the literal "HEAD".
func TestPlanWorktreeDetachedMarkerRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	mgr := NewPlanManager(store, nil, config.PlansConfig{Mode: "off"}, nil, slog.Default())

	p := newTestPlan("detached binding")
	if err := store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}

	ref := DetachedWorktreeRef("a1b2c3d4")
	if ref != "detached at a1b2c3d4" {
		t.Fatalf("DetachedWorktreeRef = %q; want %q", ref, "detached at a1b2c3d4")
	}
	if won, err := mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/task-d", ref); err != nil || !won {
		t.Fatalf("SetPlanWorktree = (%v, %v); want (true, nil)", won, err)
	}
	got, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if !IsDetachedWorktreeRef(got.WorktreeBranch) {
		t.Fatalf("WorktreeBranch = %q; want the detached marker", got.WorktreeBranch)
	}
	if got.WorktreeBranch == "HEAD" || got.WorktreeBranch == "main" {
		t.Errorf("WorktreeBranch = %q; a detached worktree must not claim a branch", got.WorktreeBranch)
	}
	if sha := DetachedWorktreeRefSHA(got.WorktreeBranch); sha != "a1b2c3d4" {
		t.Errorf("DetachedWorktreeRefSHA = %q; want a1b2c3d4", sha)
	}
	// A real branch is not mistaken for a detached marker.
	if IsDetachedWorktreeRef("feat/planwt") || DetachedWorktreeRef("") != "" {
		t.Error("marker helpers misclassify a branch or an empty sha")
	}
}

// TestPlanWorktreeBindingConcurrentSetDoesNotLoseUpdate is the M3 pin: the
// bind is a guarded column update, so concurrent frontier dispatch cannot
// silently lose the first acquisition or overwrite it with a second. Several
// rounds of racers keep the (small) interleaving window covered: with the old
// unguarded read-modify-write a stale read lets more than one writer through.
func TestPlanWorktreeBindingConcurrentSetDoesNotLoseUpdate(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	mgr := NewPlanManager(store, nil, config.PlansConfig{Mode: "off"}, nil, slog.Default())

	const racers = 16
	const rounds = 20
	for round := 0; round < rounds; round++ {
		p := newTestPlan(fmt.Sprintf("concurrent binding %d", round))
		if err := store.CreatePlan(ctx, p); err != nil {
			t.Fatalf("CreatePlan: %v", err)
		}

		paths := make([]string, racers)
		for i := range paths {
			paths[i] = fmt.Sprintf("/state/phase-worktrees/task-race-%d-%d", round, i)
		}
		won := make([]bool, racers)
		errs := make([]error, racers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < racers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start // release all racers together
				won[i], errs[i] = mgr.SetPlanWorktree(ctx, p.ID, paths[i], fmt.Sprintf("feat/race-%d-%d", round, i))
			}(i)
		}
		close(start)
		wg.Wait()

		winners := 0
		winnerPath := ""
		for i := 0; i < racers; i++ {
			if errs[i] != nil {
				t.Fatalf("round %d racer %d: %v", round, i, errs[i])
			}
			if won[i] {
				winners++
				winnerPath = paths[i]
			}
		}
		if winners != 1 {
			t.Fatalf("round %d winners = %d; want exactly 1 (the row starts unbound, so one guarded UPDATE must match)", round, winners)
		}
		final, err := mgr.GetPlan(ctx, p.ID)
		if err != nil {
			t.Fatalf("GetPlan: %v", err)
		}
		if final.WorktreePath != winnerPath {
			t.Fatalf("round %d final WorktreePath = %q; want the winner's %q (a loser overwrote the binding)",
				round, final.WorktreePath, winnerPath)
		}

		// And a post-hoc set on the now-bound row loses cleanly: no overwrite.
		if won, err := mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/late", "feat/late"); err != nil || won {
			t.Fatalf("late SetPlanWorktree = (%v, %v); want (false, nil)", won, err)
		}
		late, err := mgr.GetPlan(ctx, p.ID)
		if err != nil {
			t.Fatalf("GetPlan after late set: %v", err)
		}
		if late.WorktreePath != winnerPath {
			t.Fatalf("round %d late set overwrote the binding: %q; want %q", round, late.WorktreePath, winnerPath)
		}
	}
}

// TestPlanWorktreeClearByPath pins the removal-path seam (M1): a path that
// no longer has a plan id clears the binding by directory, an unrelated path
// clears nothing, and the cleared row re-binds.
func TestPlanWorktreeClearByPath(t *testing.T) {
	ctx := context.Background()
	store := setupTestStore(t)
	mgr := NewPlanManager(store, nil, config.PlansConfig{Mode: "off"}, nil, slog.Default())

	p := newTestPlan("clear by path")
	if err := store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	if won, err := mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/task-p-build", "feat/bypath"); err != nil || !won {
		t.Fatalf("SetPlanWorktree = (%v, %v); want (true, nil)", won, err)
	}

	// A different directory owns no binding.
	if won, err := mgr.ClearPlanWorktreeByPath(ctx, "/state/phase-worktrees/other-task"); err != nil || won {
		t.Fatalf("ClearPlanWorktreeByPath(other) = (%v, %v); want (false, nil)", won, err)
	}
	still, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if still.WorktreeBranch != "feat/bypath" {
		t.Fatalf("unrelated clear dropped the binding: %q", still.WorktreeBranch)
	}

	// The bound directory clears it.
	if won, err := mgr.ClearPlanWorktreeByPath(ctx, "/state/phase-worktrees/task-p-build"); err != nil || !won {
		t.Fatalf("ClearPlanWorktreeByPath(bound) = (%v, %v); want (true, nil)", won, err)
	}
	cleared, err := mgr.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan after clear: %v", err)
	}
	if cleared.WorktreePath != "" || cleared.WorktreeBranch != "" {
		t.Fatalf("binding after path clear = (%q, %q); want both empty", cleared.WorktreePath, cleared.WorktreeBranch)
	}

	// Re-binding after the clear wins (a cleared row is bindable again).
	if won, err := mgr.SetPlanWorktree(ctx, p.ID, "/state/phase-worktrees/task-p-rebuild", "feat/rebuilt"); err != nil || !won {
		t.Fatalf("SetPlanWorktree after path clear = (%v, %v); want (true, nil)", won, err)
	}
}
