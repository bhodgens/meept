package worker

// M2: a job returned to `pending` by Retry/Requeue/RecoverFromDeadLetter must
// WAKE a parked worker, exactly like Enqueue does. Only Enqueue used to signal,
// so the event-driven wake-up silently degraded to polling on the retry path: a
// requeued job waited for the worker's poll timer — up to maxIdleBackoff = 15s —
// with no log line anywhere explaining the delay.
//
// SUBTLETY this pin exists to nail down: Retry and Requeue park a job at a
// FUTURE next_retry_at (exponential backoff / provider-wait resume time), so
// waking waiters at the moment of the TRANSITION buys nothing — every woken
// worker re-polls, finds the claim gate closed, and sleeps again. The wake has
// to land when the gate OPENS. Hence the queue-side signalClaimableAt; this
// test drives a real PersistentQueue end to end and proves the re-claim is
// delivered by that gate-open wake, not by the worker's own poll timer.

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/queue"
)

// TestWorker_RetryWakesIdleWorker (M2 pin): a worker parked on its idle backoff
// must re-claim the retried job — and it must be the QUEUE's gate-open wake, not
// the worker's poll timer, that delivers the reclaim.
//
// WHY THIS IS DETERMINISTIC (and why the old wall-clock pin was not): the
// regression this guards against is "the retry path never wakes the worker, so
// the reclaim only happens on a poll tick". The previous version asserted a
// re-claim latency under 400ms — a margin a poll-only worker (first poll ≥ 1s)
// could not sneak under. That is a true discriminator, but it is a WALL-CLOCK
// threshold: under host load a correctly-woken reclaim was observed taking
// 3.99s, which fails the 400ms line even though the wake path worked.
//
// Instead of measuring speed, this test removes the poll timer as a possible
// wake source: the worker is configured with PollInterval and MaxIdleBackoff of
// one hour (Config.PollInterval/MaxIdleBackoff). With the poll timer an hour
// out, the ONLY thing that can produce the second execution inside the test's
// generous ceiling is the queue's signalClaimableAt wake firing at the moment
// the retry gate opens. A poll-only regression — or a bug that wakes only at
// the transition (gate still closed, so the worker re-polls and goes back to
// an hour-long sleep) — never re-claims and fails the bounded wait below. The
// "under one poll cycle" intent survives as documentation; the pass/fail line
// is the bounded wait for the worker to PROCESS the retried job.
func TestWorker_RetryWakesIdleWorker(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "retry-wake.db")
	msgBus := bus.New(nil, nil)
	q, err := queue.NewPersistentQueue(dbPath, msgBus, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewPersistentQueue: %v", err)
	}
	t.Cleanup(func() { q.Close() })

	// Seed one job so the worker's first Claim succeeds and the failure path
	// (Fail + Retry) runs.
	job, err := queue.NewJob(queue.JobTypeOneOff, map[string]string{"prompt": "retry-wake"})
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := q.Enqueue(context.Background(), job); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	// The processor records the re-claim latency for the log line only; the
	// assertion below does not depend on it.
	proc := &timedProcessor{store: q.Store(), jobID: job.ID}
	wakeCh := make(chan struct{}, 1)
	unregister := q.WakeWaiter(wakeCh)
	defer unregister()

	// pollTimeout pins every run-loop timer an hour out so none can fire inside
	// the test: the idle poll, the post-error backoff, and the idle backoff cap.
	// The only wake source left is the queue's gate-open signal.
	const pollTimeout = time.Hour
	w, err := NewWorker(Config{
		ID:              "w-retry-wake",
		Queue:           q,
		Processor:       proc,
		Logger:          slog.New(slog.DiscardHandler),
		WakeCh:          wakeCh,
		PollInterval:    pollTimeout,
		MaxIdleBackoff:  pollTimeout,
		ErrorBackoffMax: pollTimeout,
	})
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}

	ctx := t.Context()
	if err := w.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		if sErr := w.Stop(stopCtx); sErr != nil && !errors.Is(sErr, context.DeadlineExceeded) {
			t.Logf("worker stop: %v", sErr)
		}
	})

	// The pass/fail line: wait (bounded, and generous enough that host load
	// cannot create a false red — the poll timer is an hour out, so there is no
	// tight margin to blow) for the worker to re-execute the retried job. With
	// the poll pinned away, a second execution IS proof the gate-open wake
	// fired and the worker consumed it.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if proc.executions() >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if proc.executions() < 2 {
		t.Fatalf("worker never re-claimed the retried job within 30s "+
			"(executions=%d); with the poll timer pinned an hour out, this means "+
			"the retry gate-open wake did NOT reach the worker (audit M2)",
			proc.executions())
	}

	// Documentation, not a gate: the reclaim landed this long after the retry
	// gate opened. A poll-driven reclaim would land at the poll interval (an
	// hour in this fixture), so any sub-second value here was the wake path —
	// but the pass/fail decision is the bounded wait above, which is immune to
	// the host-load jitter that made a fixed 400ms threshold flaky.
	t.Logf("re-claim after retry gate opened: %v (informational; the poll timer "+
		"is pinned to %v, so this cannot be a poll-driven reclaim)", proc.gateToReclaim(), pollTimeout)
}

// timedProcessor fails the first execution and succeeds afterwards, recording
// (a) the moment the first failure RETURNED, (b) the moment the retry gate
// opened (queried from the store once the job is visible as pending), and
// (c) when the second execution started.
type timedProcessor struct {
	mu        sync.Mutex
	count     int
	firstEnd  time.Time
	gateOpen  time.Time
	reclaimAt time.Time

	store *queue.Store
	jobID string
}

func (p *timedProcessor) Process(_ context.Context, j *queue.Job) (any, error) {
	p.mu.Lock()
	p.count++
	n := p.count
	if n == 1 {
		p.jobID = j.ID
		p.mu.Unlock()
		// Stamp AFTER the failure is on its way out: Fail + Retry + the wake
		// all happen after this returns, so this is the t=0 of the measurement.
		defer func() {
			p.mu.Lock()
			p.firstEnd = time.Now()
			p.mu.Unlock()
		}()
		return nil, errors.New("transient failure")
	}
	p.reclaimAt = time.Now()
	// The gate opening is recorded on the first pass past the retry: read the
	// stored next_retry_at to see when the job was/will be claimable.
	if p.gateOpen.IsZero() && p.store != nil {
		if gate := p.store.PendingGate(j.ID); !gate.IsZero() {
			p.gateOpen = gate
		}
	}
	p.mu.Unlock()
	return map[string]string{"result": "ok"}, nil
}

func (p *timedProcessor) executions() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.count
}

// gateToReclaim is the latency from the moment the retry gate opened to the
// moment the worker re-claimed the job. Clamped at zero: a re-claim can land in
// the same instant the gate opens (or the gate read can race slightly), and a
// negative value is not a latency worth reporting.
func (p *timedProcessor) gateToReclaim() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reclaimAt.IsZero() {
		return time.Hour
	}
	gate := p.gateOpen
	if gate.IsZero() {
		// Gate unknown (read raced the reset): fall back to the failure return,
		// which only makes the measurement LONGER.
		gate = p.firstEnd
	}
	d := p.reclaimAt.Sub(gate)
	if d < 0 {
		return 0
	}
	return d
}

// Compile-time guard: the persistent queue must keep satisfying the wake
// contract the worker probes for, or this test would pass on a silently
// poll-only worker.
var _ queue.WakeNotifier = (*queue.PersistentQueue)(nil)
