package plan

// Issue #272 producer wiring pins: Synthesize stamps EVERY phase child task
// it creates with the parent task's ID through the TaskInheritanceSetter
// seam, so the dep-cascade blocked producer (agent blockPendingDependents)
// finds still-pending dependents when the parent fails or is rejected. The
// production creator chain is daemon.taskCreatorAdapter -> task.Registry
// (SetInheritedFrom); here the seam is exercised through a creator that
// delegates to a REAL task.Store, proving the edge survives a full
// create -> persist -> re-read round trip.

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// inheritanceCreator wraps countingCreator and forwards BOTH creation and the
// TaskInheritanceSetter seam to a real task store — the same shape the
// production taskCreatorAdapter + task.Registry pair implements (CreateTask
// persists, SetInheritedFrom stamps the edge).
type inheritanceCreator struct {
	countingCreator
	store *task.Store
}

func (c *inheritanceCreator) CreateTask(_ context.Context, name, description string) (*task.Task, error) {
	t := task.NewTask(name, description)
	if err := c.store.Create(t); err != nil {
		return nil, err
	}
	return t, nil
}

func (c *inheritanceCreator) SetInheritedFrom(_ context.Context, childTaskID, parentTaskID string) error {
	t, err := c.store.GetByID(childTaskID)
	if err != nil {
		return err
	}
	if t == nil {
		return context.Canceled // stands in for task.ErrTaskNotFound
	}
	t.WithInheritedFrom(parentTaskID)
	return c.store.Update(t)
}

// TestSynthesizeStampsPhaseChildInheritance pins the producer-side wiring:
// after a successful synthesis every phase child task carries
// InheritedFrom == the parent task's ID, persisted through the store.
func TestSynthesizeStampsPhaseChildInheritance(t *testing.T) {
	ctx := t.Context()
	mgr := setupTestManager(t)

	ts := newRealStoreForPlan(t)
	mgr.taskCreator = &inheritanceCreator{store: ts}

	p := NewPlan("dep-inherit-272", "d", "", "", "")
	p.State = StateApproved
	if err := mgr.store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	seedExpandablePhase(t, mgr, p.ID)
	if err := mgr.store.SetPlanState(ctx, p.ID, StateApproved); err != nil {
		t.Fatalf("SetPlanState: %v", err)
	}

	if err := mgr.Synthesize(ctx, p.ID); err != nil {
		t.Fatalf("Synthesize: %v", err)
	}

	got, err := mgr.store.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	if got.TaskID == "" {
		t.Fatal("synthesis did not persist task_id")
	}

	parent, err := ts.GetByID(got.TaskID)
	if err != nil || parent == nil {
		t.Fatalf("get parent task %s: %v (nil: %v)", got.TaskID, err, parent == nil)
	}

	deps, err := ts.ListPendingDependents(parent.ID)
	if err != nil {
		t.Fatalf("ListPendingDependents: %v", err)
	}
	if len(deps) == 0 {
		t.Fatal("no pending dependents found — the phase child carries no InheritedFrom edge")
	}
	for _, dep := range deps {
		if dep.InheritedFrom != parent.ID {
			t.Errorf("dependent %s InheritedFrom = %q, want parent %q",
				dep.ID, dep.InheritedFrom, parent.ID)
		}
		if dep.State != task.StatePending {
			t.Errorf("dependent %s state = %q, want pending (child starts pending)",
				dep.ID, dep.State)
		}
	}
}

// TestSynthesizeWithoutInheritanceSeamLegacyLegal pins the seam's optionality:
// a creator without TaskInheritanceSetter synthesizes children with no edge
// (legacy-legal) and Synthesize still succeeds.
func TestSynthesizeWithoutInheritanceSeamLegacyLegal(t *testing.T) {
	ctx := t.Context()
	mgr := setupTestManager(t)

	ts := newRealStoreForPlan(t)
	// countingCreator has NO SetInheritedFrom — the legacy creator shape.
	mgr.taskCreator = &legacyNoSeamCreator{store: ts}

	p := NewPlan("dep-inherit-legacy", "d", "", "", "")
	p.State = StateApproved
	if err := mgr.store.CreatePlan(ctx, p); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	seedExpandablePhase(t, mgr, p.ID)
	if err := mgr.store.SetPlanState(ctx, p.ID, StateApproved); err != nil {
		t.Fatalf("SetPlanState: %v", err)
	}

	if err := mgr.Synthesize(ctx, p.ID); err != nil {
		t.Fatalf("Synthesize (no seam) must succeed: %v", err)
	}

	got, err := mgr.store.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetPlan: %v", err)
	}
	deps, err := ts.ListPendingDependents(got.TaskID)
	if err != nil {
		t.Fatalf("ListPendingDependents: %v", err)
	}
	if len(deps) != 0 {
		t.Errorf("found %d dependents without the seam, want 0 (no edge stamped)", len(deps))
	}
}

// legacyNoSeamCreator is a TaskCreator WITHOUT the TaskInheritanceSetter
// seam, writing through a real store — the pre-#272 creator shape.
type legacyNoSeamCreator struct {
	countingCreator
	store *task.Store
}

func (c *legacyNoSeamCreator) CreateTask(_ context.Context, name, description string) (*task.Task, error) {
	t := task.NewTask(name, description)
	if err := c.store.Create(t); err != nil {
		return nil, err
	}
	return t, nil
}

func newRealStoreForPlan(t *testing.T) *task.Store {
	t.Helper()
	store, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), slog.Default())
	if err != nil {
		t.Fatalf("task.NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}
