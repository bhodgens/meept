package daemon

// Issue #257 boot pins: an open journal run can now legitimately coexist
// with an already-COMPLETED first step-job while a LATER job of the same
// task is the crashed, resumable one (the run close moved to task
// terminalization). The boot requeue closure must select the first
// NON-TERMINAL project_task job for the reset/retry, not the first job
// blindly — the pre-#257 selection took the terminal branch for exactly
// that shape, wrongly closed the run and skipped the resume. The sweep's
// projectTaskResumable predicate scans ALL project_task jobs for the same
// reason.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/queue"
)

// seedJobRounds enqueues `n` project_task jobs for taskID and returns them
// in enqueue order.
func seedJobRounds(t *testing.T, q *queue.PersistentQueue, taskID string, n int) []*queue.Job {
	t.Helper()
	ctx := context.Background()
	out := make([]*queue.Job, 0, n)
	for i := 0; i < n; i++ {
		job, err := queue.NewJob(queue.JobTypeProjectTask,
			json.RawMessage(`{"step_id":"s`+string(rune('a'+i))+`","task_id":"`+taskID+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		job = job.WithTaskID(taskID)
		if err := q.Enqueue(ctx, job); err != nil {
			t.Fatal(err)
		}
		out = append(out, job)
	}
	return out
}

// driveJobToCompleted claims and completes a job the way a worker does.
func driveJobToCompleted(t *testing.T, q *queue.PersistentQueue, job *queue.Job) {
	t.Helper()
	claimed, err := q.Claim(context.Background(), "w-257", nil, "")
	if err != nil || claimed == nil || claimed.ID != job.ID {
		t.Fatalf("claim %s: %v %v", job.ID, claimed, err)
	}
	if err := q.CompleteAttempt(context.Background(), job.ID, "ok", claimed.ClaimToken); err != nil {
		t.Fatalf("complete %s: %v", job.ID, err)
	}
}

// TestBootRequeueSelectsNonTerminalJobOfMultiJobTask: round 1 completed,
// round 2 pending (the mid-task crash shape under the turn-terminal
// close contract). The requeue must count the turn resumed and leave BOTH
// rows sane — the pending round stays claimable and the completed round
// is never reset (the queue's own state machine owns it).
func TestBootRequeueSelectsNonTerminalJobOfMultiJobTask(t *testing.T) {
	j, err := rehydrateSeededJournal(t)
	if err != nil {
		t.Fatal(err)
	}
	q := newTestQueueForRehydrate(t)
	ctx := context.Background()

	jobs := seedJobRounds(t, q, "task-257-multi", 2)
	driveJobToCompleted(t, q, jobs[0])
	// jobs[1] stays pending (the crashed round's row the claim sweep /
	// worker pool would resume).

	// The open journal run (no run_closed — the #257 turn-terminal shape).
	seedOpenRun(t, j, "task-257-multi", jobs[1].ID, []byte(`{"response":"round-1 journaled"}`))

	d := newRehydrateDaemon(t, j, q)
	resumed := d.rehydrateTurnJournal(ctx)
	if resumed != 1 {
		t.Fatalf("resumed = %d, want 1 (the pending second round IS the resume)", resumed)
	}
	got, err := q.Get(ctx, jobs[1].ID)
	if err != nil || got == nil {
		t.Fatalf("second job lost: %v %v", got, err)
	}
	if got.State != queue.StatePending {
		t.Fatalf("second job state = %s, want pending (claimable)", got.State)
	}
	done, err := q.Get(ctx, jobs[0].ID)
	if err != nil || done == nil || done.State != queue.StateCompleted {
		t.Fatalf("completed first job disturbed by rehydrate: %+v (%v)", done, err)
	}
	// The open run must NOT have been closed by the boot pass (the task
	// is not terminal; the run stays for the next crash window).
	runs, err := j.OpenRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].TurnID != "task-257-multi" {
		t.Fatalf("OpenRuns after boot = %+v, want the run still open (a non-terminal task must not close)", runs)
	}
}

// TestBootRequeueFullySettledTaskClosesForRetention: every job completed
// and the run open (a lost close write) — the boot pass closes the run
// for retention, resume count 0.
func TestBootRequeueFullySettledTaskClosesForRetention(t *testing.T) {
	j, err := rehydrateSeededJournal(t)
	if err != nil {
		t.Fatal(err)
	}
	q := newTestQueueForRehydrate(t)
	ctx := context.Background()

	jobs := seedJobRounds(t, q, "task-257-settled", 2)
	driveJobToCompleted(t, q, jobs[0])
	driveJobToCompleted(t, q, jobs[1])
	seedOpenRun(t, j, "task-257-settled", jobs[0].ID, []byte(`{}`))

	d := newRehydrateDaemon(t, j, q)
	if resumed := d.rehydrateTurnJournal(ctx); resumed != 0 {
		t.Fatalf("resumed = %d, want 0 (nothing to resume)", resumed)
	}
	runs, err := j.OpenRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Fatalf("OpenRuns after boot = %v, want none (retention close for a fully-settled task)", runs)
	}
}
