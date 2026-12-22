package rpc

// goal_reopen_retry_test.go — issue #307 pin: goal.reopen must be
// retry-safe. The handler creates the revision step (StepStore.Create)
// BEFORE persisting the task flip (Registry.Update); a crash between the
// two writes leaves an orphaned pending revision step on a task still
// marked completed. A naive retry would stack a SECOND revision step on
// top of the orphan. These pins drive the REAL task.Registry (scratch DB,
// same migration path the daemon uses) through the handler's reopen seam:
//
//	a) clean first reopen: exactly one revision step, DependsOn the
//	   original, task durably executing (the shape the leaf-07 gate
//	   freezes — must be unchanged);
//	b) simulated crash (step created, flip not persisted) + retry: NO
//	   second revision step is stacked; the orphan is reused;
//	c) second full reopen of the same task: still exactly one revision
//	   step (client double-submit safe);
//	d) T2 ordering stays intact at the RPC seam: an illegal (executing)
//	   task creates NO step, even when a pending orphaned revision is
//	   already chained onto the target (the reuse path must not run
//	   ahead of the state gate).
//
// RED (pre-fix): (b) and (c) find two revision steps; (d) passes only
// because the state gate already ran before any step work.

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// reopenPinRegistry builds a real Registry on a scratch DB (mission-reopen
// gate fixture shape) with the goal.reopen handler wired to it.
func reopenPinRegistry(t *testing.T) (*task.Registry, *GoalReopenHandler) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	reg, err := task.NewRegistry(dbPath, nil, slog.New(slog.NewTextHandler(reopenPinLogWriter{}, nil)))
	if err != nil {
		t.Fatalf("reopen pin: new registry: %v", err)
	}
	t.Cleanup(func() { reg.Close() })
	h := NewGoalReopenHandler(GoalReopenDeps{Tasks: reg})
	return reg, h
}

// seedCompletedTaskWithTerminalStep builds a completed task (state seeded
// directly — no legal write path reaches completed without a live turn)
// with one approved terminal step, through the real store.
func seedCompletedTaskWithTerminalStep(t *testing.T, reg *task.Registry, ctx context.Context, name string) (*task.Task, string) {
	t.Helper()
	created, err := reg.Create(ctx, name, "issue #307 reopen pin fixture")
	if err != nil {
		t.Fatalf("reopen pin: create task: %v", err)
	}
	created.SetState(task.StateExecuting)
	if err := created.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("reopen pin: seed completed: %v", err)
	}
	if err := reg.Update(ctx, created); err != nil {
		t.Fatalf("reopen pin: persist seeded task: %v", err)
	}
	orig := task.NewTaskStep(created.ID, "original terminal step for #307 pin", 0)
	orig.ID = "step-" + created.ID + "-orig"
	orig.State = task.StepApproved
	if err := reg.StepStore().Create(orig); err != nil {
		t.Fatalf("reopen pin: seed terminal step: %v", err)
	}
	return created, orig.ID
}

// revisionStepsOf returns the task's steps whose IDs carry the CreateRevision
// "-rev-" shape (task.IsRevisionStep).
func revisionStepsOf(t *testing.T, reg *task.Registry, taskID string) []*task.TaskStep {
	t.Helper()
	steps, err := reg.StepStore().ListByTaskID(taskID)
	if err != nil {
		t.Fatalf("reopen pin: list steps: %v", err)
	}
	var revs []*task.TaskStep
	for _, s := range steps {
		if task.IsRevisionStep(s.ID) {
			revs = append(revs, s)
		}
	}
	return revs
}

// reopenPinLogWriter is a silent slog sink (devNull lives in the mission-
// reopen e2e package; this pin is unit-side and needs its own).
type reopenPinLogWriter struct{}

func (reopenPinLogWriter) Write(p []byte) (int, error) { return len(p), nil }

var _ io.Writer = reopenPinLogWriter{}

// TestGoalReopenPin_RetryDoesNotStackRevision is the #307 pin: a reopen
// retry — after a simulated crash between the step Create and the durable
// Update, and after a fully-applied reopen — must NEVER leave more than
// one revision step chained onto the target.
func TestGoalReopenPin_RetryDoesNotStackRevision(t *testing.T) {
	ctx := context.Background()
	reg, h := reopenPinRegistry(t)
	tk, origID := seedCompletedTaskWithTerminalStep(t, reg, ctx, "reopen-retry-pin")

	// (a) Clean first reopen: exactly one revision step, DependsOn the
	// original, task durably executing.
	if err := h.reopen(ctx, tk.GoalID, tk.ID, "pin a: clean reopen"); err != nil {
		t.Fatalf("clean reopen: %v", err)
	}
	revs := revisionStepsOf(t, reg, tk.ID)
	if len(revs) != 1 {
		t.Fatalf("clean reopen must create exactly one revision step, got %d", len(revs))
	}
	chained := false
	for _, dep := range revs[0].DependsOn {
		if dep == origID {
			chained = true
		}
	}
	if !chained {
		t.Fatalf("revision step DependsOn %v does not name the original step %q", revs[0].DependsOn, origID)
	}
	fresh, err := reg.Get(ctx, tk.ID)
	if err != nil || fresh == nil {
		t.Fatalf("reload task after clean reopen: %v", err)
	}
	if fresh.State != task.StateExecuting {
		t.Fatalf("task state after clean reopen = %s, want executing", fresh.State)
	}

	// (b) Simulated crash: a first reopen whose step landed but whose
	// durable flip did not — replicated by reopening for real, then
	// rewinding the task row to completed — leaves exactly one orphaned
	// pending revision on a completed task. The retry must reuse it.
	crashTask, _ := seedCompletedTaskWithTerminalStep(t, reg, ctx, "reopen-crash-pin")
	if err := h.reopen(ctx, crashTask.GoalID, crashTask.ID, "pin b: first attempt"); err != nil {
		t.Fatalf("crash fixture first attempt: %v", err)
	}
	// Durable rewind to the crash window: step row exists, task still
	// completed. SetStateChecked cannot express completed -> completed, so
	// mutate the loaded copy and persist it through the plain Update (the
	// same write surface the handler's trailing call uses).
	wound, err := reg.Get(ctx, crashTask.ID)
	if err != nil || wound == nil {
		t.Fatalf("reload crash fixture: %v", err)
	}
	wound.SetState(task.StateCompleted)
	if err := reg.Update(ctx, wound); err != nil {
		t.Fatalf("rewind crash fixture to completed: %v", err)
	}
	if n := len(revisionStepsOf(t, reg, crashTask.ID)); n != 1 {
		t.Fatalf("crash fixture should hold exactly one orphaned revision, got %d", n)
	}
	// The retry: same call a client would replay after the crash.
	if err := h.reopen(ctx, crashTask.GoalID, crashTask.ID, "pin b: retry after crash"); err != nil {
		t.Fatalf("reopen retry after simulated crash: %v", err)
	}
	if got := revisionStepsOf(t, reg, crashTask.ID); len(got) != 1 {
		t.Fatalf("RETRY after crash must NOT stack a second revision step: found %d revision steps (issue #307)", len(got))
	}
	reloaded, err := reg.Get(ctx, crashTask.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("reload crash fixture after retry: %v", err)
	}
	if reloaded.State != task.StateExecuting {
		t.Fatalf("task state after crash retry = %s, want executing", reloaded.State)
	}

	// (c) Crash shape on the SAME task as (a), without any rewind: (a)'s
	// revision is pending and chained onto the target, and the task is now
	// EXECUTING — the exact durable state a crash leaves behind if the
	// daemon had crashed before the flip's Update... which the state gate
	// now rejects (completed is the only reopen source). The realistic
	// double-submit is therefore: rewind to completed (as if the flip had
	// never landed) and retry — the same shape pin (b) proves. Instead,
	// (c) pins the equivalent client-visible guarantee at the RPC seam:
	// re-calling the handler on the ALREADY-reopened task fails cleanly
	// (ErrNotReopenable) and stacks nothing.
	beforeRevs := len(revisionStepsOf(t, reg, tk.ID))
	err = h.reopen(ctx, tk.GoalID, tk.ID, "pin c: double submit")
	if err == nil || !strings.Contains(err.Error(), task.ErrNotReopenable.Error()) {
		t.Fatalf("double submit on an executing task must fail cleanly with ErrNotReopenable, got: %v", err)
	}
	if got := len(revisionStepsOf(t, reg, tk.ID)); got != beforeRevs {
		t.Fatalf("double submit must not touch the revision step count: before=%d after=%d (issue #307)", beforeRevs, got)
	}
}

// TestGoalReopenPin_IllegalStateStillCreatesNoStep keeps the leaf-07 T2
// ordering contract intact at the RPC seam: Reopen (the state gate) runs —
// and fails — BEFORE any step work, INCLUDING the #307 reuse path. An
// executing task with a pending orphaned revision already chained onto its
// target must be rejected and keep its step count frozen.
func TestGoalReopenPin_IllegalStateStillCreatesNoStep(t *testing.T) {
	ctx := context.Background()
	reg, h := reopenPinRegistry(t)
	tk, origID := seedCompletedTaskWithTerminalStep(t, reg, ctx, "reopen-t2-order-pin")

	// Build the orphan shape directly: reopen once, then rewind the task
	// to EXECUTING (not completed — the illegal probe state).
	if err := h.reopen(ctx, tk.GoalID, tk.ID, "t2 pin: build orphan shape"); err != nil {
		t.Fatalf("orphan-shape reopen: %v", err)
	}
	wound, err := reg.Get(ctx, tk.ID)
	if err != nil || wound == nil {
		t.Fatalf("reload t2 fixture: %v", err)
	}
	wound.SetState(task.StateExecuting)
	if err := reg.Update(ctx, wound); err != nil {
		t.Fatalf("rewind t2 fixture to executing: %v", err)
	}
	before := len(revisionStepsOf(t, reg, tk.ID))
	if before != 1 {
		t.Fatalf("t2 fixture should hold exactly one revision step, got %d", before)
	}

	err = h.reopen(ctx, tk.GoalID, tk.ID, "t2 pin: illegal reopen of executing task")
	if err == nil {
		t.Fatalf("goal.reopen on an executing task must be rejected (C4: completed is the only reopen source)")
	}
	if !strings.Contains(err.Error(), task.ErrNotReopenable.Error()) {
		t.Fatalf("rejection must wrap task.ErrNotReopenable, got: %v", err)
	}
	if after := len(revisionStepsOf(t, reg, tk.ID)); after != before {
		t.Fatalf("rejected reopen must create no steps (T2): before=%d after=%d", before, after)
	}

	// And the orphaned pending revision still sits untouched, still
	// chained onto the original — the reuse path never ran.
	steps, err := reg.StepStore().ListByTaskID(tk.ID)
	if err != nil {
		t.Fatalf("list steps after rejection: %v", err)
	}
	for _, s := range steps {
		if s.State == task.StepPending {
			for _, dep := range s.DependsOn {
				if dep == origID {
					return // orphan intact
				}
			}
		}
	}
	t.Fatalf("rejected reopen mutated the pending revision orphan shape on target %q", origID)
}
