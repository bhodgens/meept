package task

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/queue"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func makeTask(id, name string, state TaskState) *Task {
	now := time.Now().UTC()
	return &Task{
		ID:        id,
		Name:      name,
		State:     state,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// TestStore_List_ReturnsTasks verifies basic round-trip of List.
func TestStore_List_ReturnsTasks(t *testing.T) {
	s := newTestStore(t)

	if err := s.Create(makeTask("t1", "first", StatePending)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.Create(makeTask("t2", "second", StateCompleted)); err != nil {
		t.Fatalf("Create: %v", err)
	}

	tasks, err := s.List(nil, 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(tasks) != 2 {
		t.Errorf("expected 2 tasks, got %d", len(tasks))
	}
}

// TestStore_ListPropagatesIterError verifies that if the DB connection is
// closed during iteration, the error is surfaced rather than silently
// returning a partial result.
func TestStore_ListPropagatesIterError(t *testing.T) {
	s := newTestStore(t)

	if err := s.Create(makeTask("t1", "first", StatePending)); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Close the DB. Subsequent queries should fail with a wrapped error
	// (either from Query or from rows.Err()), not return (nil, nil) or a
	// partial successful result.
	if err := s.db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	_, err := s.List(nil, 10)
	if err == nil {
		t.Error("expected error from List after DB close, got nil")
	}
}

// TestListActive_LogsScanErrors is an indirect test: ListActive should still
// complete successfully when there is valid data, and propagate DB-level
// iteration errors. Scan errors on individual rows are logged and skipped.
func TestListActive_ReturnsActiveAndPropagatesError(t *testing.T) {
	s := newTestStore(t)

	if err := s.Create(makeTask("a1", "active", StatePending)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.Create(makeTask("a2", "done", StateCompleted)); err != nil {
		t.Fatalf("Create: %v", err)
	}

	tasks, err := s.ListActive()
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	if len(tasks) != 1 {
		t.Errorf("expected 1 active task, got %d", len(tasks))
	}

	// After closing the DB, ListActive should return an error.
	if err := s.db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_, err = s.ListActive()
	if err == nil {
		t.Error("expected error from ListActive after DB close, got nil")
	}
}

// TestRecoverStaleTasks_SparesJournalReclaimableTurn pins issue 110: a
// journaled in-flight step the turn journal can reclaim is not force-failed.
// Abandoned rows (no open run, terminal job, nil queue) still sweep to
// failed / daemon_shutdown.
//
// Contract delta (issue #309, 2026-12-22): a task whose project_task job
// is still non-terminal is now spared by the QUEUE-STATE half of the
// spare predicate regardless of journal state — the claim reset re-pends
// that job and the worker pool re-runs it on every boot, so a boot
// force-fail here would be resurrected by the job's own completion. The
// closed-run task below (claimed job, closed journal run) moved from
// swept to spared under that rule.
func TestRecoverStaleTasks_SparesJournalReclaimableTurn(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "tasks.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	journal, err := turnjournal.NewSQLiteJournal(filepath.Join(dir, "turnjournal.db"), nil)
	if err != nil {
		t.Fatalf("NewSQLiteJournal: %v", err)
	}
	t.Cleanup(func() { _ = journal.Close() })

	jobs, err := queue.NewPersistentQueue(filepath.Join(dir, "queue.db"), nil, nil)
	if err != nil {
		t.Fatalf("NewPersistentQueue: %v", err)
	}
	t.Cleanup(func() { _ = jobs.Close() })

	const (
		reclaimable = "task-reclaim"
		abandoned   = "task-abandoned"
		closedRun   = "task-closed"
		terminalJob = "task-terminal-job"
	)
	seedExecuting(t, store, reclaimable)
	seedExecuting(t, store, abandoned)
	seedExecuting(t, store, closedRun)
	seedExecuting(t, store, terminalJob)

	ctx := t.Context()
	if err := journal.Append(ctx, turnjournal.Record{TurnID: reclaimable, SessionID: "s", Kind: turnjournal.KindRunStarted}); err != nil {
		t.Fatalf("append open run: %v", err)
	}
	if err := journal.Append(ctx, turnjournal.Record{TurnID: closedRun, SessionID: "s", Kind: turnjournal.KindRunStarted}); err != nil {
		t.Fatalf("append closed run start: %v", err)
	}
	if err := journal.CloseRun(ctx, closedRun); err != nil {
		t.Fatalf("close run: %v", err)
	}
	if err := journal.Append(ctx, turnjournal.Record{TurnID: terminalJob, SessionID: "s", Kind: turnjournal.KindRunStarted}); err != nil {
		t.Fatalf("append terminal-job run: %v", err)
	}

	enqueueJob(t, jobs, reclaimable, queue.StateClaimed)
	enqueueJob(t, jobs, closedRun, queue.StateClaimed)
	enqueueJob(t, jobs, terminalJob, queue.StateCompleted)

	n, err := store.RecoverStaleTasks(journal, jobs)
	if err != nil {
		t.Fatalf("RecoverStaleTasks: %v", err)
	}
	// #309 delta: closedRun's claimed job is non-terminal, so it is
	// spared now (3 -> 2 recovered).
	if n != 2 {
		t.Errorf("recovered = %d, want 2 (abandoned + terminal job; closed run spared by its claimed job)", n)
	}

	if got := taskState(t, store, reclaimable); got != StateExecuting {
		t.Errorf("reclaimable task state = %q, want executing", got)
	}
	if got := stepState(t, store, reclaimable); got != StepRunning {
		t.Errorf("reclaimable step state = %q, want running", got)
	}
	assertSwept(t, store, abandoned)
	assertSwept(t, store, terminalJob)
	// #309: a claimed job means the boot can still re-run the turn —
	// the closed journal run no longer makes the row sweepable.
	if got := taskState(t, store, closedRun); got != StateExecuting {
		t.Errorf("closed-run task with a claimed job state = %q, want executing (spared, issue #309)", got)
	}
}

// TestRecoverStaleTasks_NilQueueJobSweepPost309 pins the #309 queue-state
// spare half with the journal OFF: the claim reset re-pends crash-orphaned
// claims and the worker pool re-runs those jobs on every boot whether or
// not the turn journal is enabled, so a task whose project_task job is
// still non-terminal must NOT be force-failed — its own completion would
// resurrect the boot's failed verdict (the kept-log evidence in #309).
// A task with a TERMINAL job and journal off still sweeps: the queue's
// own state machine settled the turn and no completion can arrive.
func TestRecoverStaleTasks_NilQueueJobSweepPost309(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "tasks.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	jobs, err := queue.NewPersistentQueue(filepath.Join(dir, "queue.db"), nil, nil)
	if err != nil {
		t.Fatalf("NewPersistentQueue: %v", err)
	}
	t.Cleanup(func() { _ = jobs.Close() })

	const (
		resumable = "task-flag-off-resumable"
		settled   = "task-flag-off-settled"
	)
	seedExecuting(t, store, resumable)
	seedExecuting(t, store, settled)
	enqueueJob(t, jobs, resumable, queue.StateProcessing)
	enqueueJob(t, jobs, settled, queue.StateCompleted)

	n, err := store.RecoverStaleTasks(nil, jobs)
	if err != nil {
		t.Fatalf("RecoverStaleTasks: %v", err)
	}
	if n != 1 {
		t.Errorf("recovered = %d, want 1 (only the settled-job task; resumable spared per #309)", n)
	}
	if got := taskState(t, store, resumable); got != StateExecuting {
		t.Errorf("resumable task state = %q, want executing (spared: its job can still complete, issue #309)", got)
	}
	assertSwept(t, store, settled)
}

// TestRecoverStaleTasks_NilQueueSweepsOpenRun pins a journal with no queue:
// rehydrate skips, so the open run is abandoned and still sweeps.
func TestRecoverStaleTasks_NilQueueSweepsOpenRun(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "tasks.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	journal, err := turnjournal.NewSQLiteJournal(filepath.Join(dir, "turnjournal.db"), nil)
	if err != nil {
		t.Fatalf("NewSQLiteJournal: %v", err)
	}
	t.Cleanup(func() { _ = journal.Close() })

	const id = "task-no-queue"
	seedExecuting(t, store, id)
	if err := journal.Append(t.Context(), turnjournal.Record{TurnID: id, SessionID: "s", Kind: turnjournal.KindRunStarted}); err != nil {
		t.Fatalf("append open run: %v", err)
	}

	n, err := store.RecoverStaleTasks(journal, nil)
	if err != nil {
		t.Fatalf("RecoverStaleTasks: %v", err)
	}
	if n != 1 {
		t.Errorf("recovered = %d, want 1", n)
	}
	assertSwept(t, store, id)
}

func seedExecuting(t *testing.T, store *Store, id string) {
	t.Helper()
	if err := store.Create(makeTask(id, id, StateExecuting)); err != nil {
		t.Fatalf("Create %s: %v", id, err)
	}
	now := time.Now().UTC()
	step := &TaskStep{
		ID:          "step-" + id,
		TaskID:      id,
		Description: "in flight",
		State:       StepRunning,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := store.StepStore().Create(step); err != nil {
		t.Fatalf("Create step %s: %v", id, err)
	}
}

func enqueueJob(t *testing.T, jobs *queue.PersistentQueue, taskID string, state queue.JobState) {
	t.Helper()
	job, err := queue.NewJob(queue.JobTypeProjectTask, map[string]string{"task": taskID})
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	job.TaskID = taskID
	job.State = state
	if err := jobs.Enqueue(t.Context(), job); err != nil {
		t.Fatalf("Enqueue %s: %v", taskID, err)
	}
}

func taskState(t *testing.T, store *Store, id string) TaskState {
	t.Helper()
	got, err := store.GetByID(id)
	if err != nil {
		t.Fatalf("GetByID %s: %v", id, err)
	}
	return got.State
}

func stepState(t *testing.T, store *Store, taskID string) StepState {
	t.Helper()
	steps, err := store.StepStore().ListByTaskID(taskID)
	if err != nil {
		t.Fatalf("ListByTaskID %s: %v", taskID, err)
	}
	if len(steps) != 1 {
		t.Fatalf("steps for %s = %d, want 1", taskID, len(steps))
	}
	return steps[0].State
}

func assertSwept(t *testing.T, store *Store, id string) {
	t.Helper()
	if got := taskState(t, store, id); got != StateFailed {
		t.Errorf("task %s state = %q, want failed", id, got)
	}
	steps, err := store.StepStore().ListByTaskID(id)
	if err != nil {
		t.Fatalf("ListByTaskID %s: %v", id, err)
	}
	if len(steps) != 1 {
		t.Fatalf("steps for %s = %d, want 1", id, len(steps))
	}
	if steps[0].State != StepFailed {
		t.Errorf("step %s state = %q, want failed", id, steps[0].State)
	}
	if steps[0].Result != "daemon_shutdown" {
		t.Errorf("step %s result = %q, want daemon_shutdown", id, steps[0].Result)
	}
}

// TestRecoverStaleTasksAtStartup_SparesThisBootsTasks pins the boot cutoff:
// the startup sweep can land after the RPC transport accepts a request, so
// it must only recover rows that predate process start. A task created or
// advanced by this boot stays non-terminal (the restore gate fixture was
// executing→failed-flipped by the sweep at boot+200ms).
func TestRecoverStaleTasksAtStartup_SparesThisBootsTasks(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "tasks.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	seedExecuting(t, store, "task-this-boot")
	seedExecuting(t, store, "task-prior-boot")
	// seedExecuting leaves UpdatedAt zero; stamp the fresh row like the
	// registry does at create time (AFTER the process-start cutoff) and
	// backdate the prior-boot row.
	bootTime := time.Now().UTC()
	if _, err := store.db.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`,
		bootTime.Add(time.Second).Format(time.RFC3339), "task-this-boot"); err != nil {
		t.Fatalf("stamp this-boot task: %v", err)
	}
	if _, err := store.db.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`,
		"2020-01-01T00:00:00Z", "task-prior-boot"); err != nil {
		t.Fatalf("backdate prior-boot task: %v", err)
	}

	n, err := store.RecoverStaleTasksAtStartup(nil, nil, bootTime)
	if err != nil {
		t.Fatalf("RecoverStaleTasksAtStartup: %v", err)
	}
	if n != 1 {
		t.Errorf("recovered = %d, want 1 (only the pre-boot row)", n)
	}
	if got := taskState(t, store, "task-this-boot"); got != StateExecuting {
		t.Errorf("this-boot task state = %q, want executing (spared by the start cutoff)", got)
	}
	assertSwept(t, store, "task-prior-boot")
}
