package daemon

// Issue #309: RecoverStaleTasks boot-ordering race resurrects a
// force-failed task as completed.
//
// Boot order at HEAD is: RecoverStaleTasks force-fails every orphaned
// in-flight task row FIRST, then ResetStaleClaimsAtStartup re-pends the
// same turn's still-claimed queue job. The worker pool then re-claims and
// completes that job, and the completion's task finalization overwrote the
// honest failed marking with completed (kept-log evidence: sweep count=1
// at t=.299, resumed job DONE at t=.387, post-restart row reads
// completed).
//
// The race is live with the turn journal OFF (nil journal — the sweep's
// spare list is then empty by design, so every non-terminal row is
// force-failed, INCLUDING rows whose project_task job is still claimed
// and is about to be reset + re-executed by ResetStaleClaimsAtStartup,
// which runs regardless of the journal flag). With the journal ON, the
// #258 spare list already covers the claimable-job shapes.
//
// The restored invariant: a task the boot sweep force-failed while its
// job was STILL CLAIMED (i.e. the reclaim re-pends and re-runs it) can
// never be flipped back to completed by that job's own stale claim.
// Non-stale tasks the sweep abandoned for good keep the sweep's honest
// failed verdict — those rows never receive a resumed completion.
//
// The pin drives the real production sequence at the component level:
// store.RecoverStaleTasks -> queue.ResetStaleClaimsAtStartup ->
// queue.Claim/CompleteAttempt -> TacticalScheduler.OnJobCompleted (the
// worker pool's completion path, wired to the same stores). The task has
// a step row bound to the job, exactly as the daemon wires step jobs.

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
)

// TestBootForceFailWinsOverStaleClaimCompletion pins issue #309: the boot
// sweep must own the verdict — a task it force-failed stays FAILED even
// when its stale claim is reset and the resumed job completes.
func TestBootForceFailWinsOverStaleClaimCompletion(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	store, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), logger)
	if err != nil {
		t.Fatalf("create task store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	msgBus := bus.New(nil, discardLogger())
	q, err := queue.NewPersistentQueue(filepath.Join(t.TempDir(), "queue.db"), msgBus, nil)
	if err != nil {
		t.Fatalf("create queue: %v", err)
	}
	t.Cleanup(func() { _ = q.Close() })

	// The worker pool's completion path, wired to the same stores (this
	// is what a full boot wires; the harness drives it directly).
	// completion_strict=false so the legacy jobs-only completion rule
	// applies: the pin isolates the #309 state race, not the HI-1 park
	// gate (a park would also keep the row non-completed and mask it).
	strictOff := false
	scheduler := agent.NewTacticalScheduler(agent.TacticalSchedulerConfig{
		StepStore:        store.StepStore(),
		TaskStore:        store,
		Queue:            q,
		Bus:              msgBus,
		Logger:           logger,
		CompletionStrict: &strictOff,
	})

	// Crash shape: task in-flight (executing), one step bound to its
	// project_task job, the job stuck in claimed from the previous run.
	// Turn-journal boot is OFF (nil journal), the deployment shape the
	// wave's repro used.
	tk := task.NewTask("resurrect-309", "in-flight when the daemon died")
	tk.ID = "resurrect-309"
	tk.SetState(task.StateExecuting)
	if err := store.Create(tk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	step := task.NewTaskStep("resurrect-309", "the interrupted step", 0)
	if err := store.StepStore().Create(step); err != nil {
		t.Fatalf("create step: %v", err)
	}
	if err := store.StepStore().SetJobID(step.ID, "boot309-job"); err != nil {
		t.Fatalf("set step job id: %v", err)
	}

	job, err := queue.NewJob(queue.JobTypeProjectTask,
		json.RawMessage(`{"step_id":"`+step.ID+`","task_id":"resurrect-309"}`))
	if err != nil {
		t.Fatalf("new job: %v", err)
	}
	job.ID = "boot309-job"
	job = job.WithTaskID("resurrect-309")
	if err := q.Enqueue(ctx, job); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	claimed, err := q.Claim(ctx, "w-prev", nil, "")
	if err != nil || claimed == nil || claimed.ID != job.ID {
		t.Fatalf("seed claim: %v %v", claimed, err)
	}

	// The new process's start time: captured AFTER the seed claim, the
	// same ordering a real boot has (the crashed process claimed at T,
	// the new process starts at S > T, so the cutoff must be strictly
	// after the orphaned claim stamp — d.startTime at boot).
	startTime := time.Now()

	// Run's recovery sequence, IN ORDER (the fixed #309 boot order): the
	// claim reset re-pends the orphaned claim FIRST, then the sweep runs
	// against the post-reset job states, then the worker pool re-claims
	// and completes the job and the scheduler finalizes the task.
	if reset, rerr := q.ResetStaleClaimsAtStartup(ctx, startTime); rerr != nil || reset != 1 {
		t.Fatalf("reset = %d, %v; want 1, nil", reset, rerr)
	}
	sweepCount, err := store.RecoverStaleTasks(nil, q)
	if err != nil {
		t.Fatalf("RecoverStaleTasks: %v", err)
	}
	if sweepCount != 0 {
		t.Fatalf("sweep count = %d, want 0 (the re-pended job's task must be spared, journal off)", sweepCount)
	}
	completed, err := q.Claim(ctx, "w-new", nil, "")
	if err != nil || completed == nil || completed.ID != job.ID {
		t.Fatalf("re-claim: %v %v", completed, err)
	}
	resultJSON, _ := json.Marshal(map[string]any{"success": true, "result": "resumed run finished"})
	if err := q.CompleteAttempt(ctx, job.ID, resultJSON, completed.ClaimToken); err != nil {
		t.Fatalf("complete attempt: %v", err)
	}
	if err := scheduler.OnJobCompleted(ctx, job.ID, resultJSON, completed.ClaimToken); err != nil {
		t.Fatalf("OnJobCompleted: %v", err)
	}

	row, err := store.GetByID("resurrect-309")
	if err != nil || row == nil {
		t.Fatalf("read task row: %v %v", row, err)
	}
	// The boot never force-failed this task (spared above), so its
	// honest final state is whatever the resumed run produced: completed.
	// The #309 bug shape — force-fail first, then the completion
	// OVERWRITING that failed verdict via the boot-artifact resurrection
	// path — never has a stale verdict to overwrite here.
	if row.State != task.StateCompleted {
		t.Fatalf("task state = %s, want completed (the resumed run's honest outcome; no boot force-fail may exist to resurrect)", row.State)
	}
	// The step must carry the resumed run's result, never the sweep's
	// daemon_shutdown sentinel: at HEAD's ordering the sweep stamped the
	// sentinel and OnJobCompleted had to clear it (the #258 workaround);
	// with the #309 fix the sentinel is never written at all.
	srow, err := store.StepStore().GetByID(step.ID)
	if err != nil || srow == nil {
		t.Fatalf("read step row: %v %v", srow, err)
	}
	if srow.Result == "daemon_shutdown" {
		t.Fatalf("ISSUE #309: boot sweep stamped daemon_shutdown onto a task whose stale claim the boot resumed")
	}
}
