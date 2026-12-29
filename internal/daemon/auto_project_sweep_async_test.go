package daemon

// Pin for delta-audit finding M-3 (2026-12-28 scope A), verified at f0ffb751a:
// teardownStoreHook.dispatch ran SweepAutoProjects SYNCHRONOUSLY on the
// archive/delete caller's goroutine, with the lifecycle hook's
// context.Background() and no deadline. SweepAutoProjects shells out to git
// (status/rev-list) per candidate through autoGit, which has no bound of its
// own, so a slow or hung git blocked the user's archive/delete RPC
// indefinitely.
//
// The pin requires: (1) dispatch returns while the sweep is still running
// (off the critical path), (2) the sweep receives a DEADLINE-bounded context,
// and (3) a second event while a sweep is in flight is coalesced into that
// sweep instead of stacking another git-shelling goroutine.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

// blockingSweeper blocks until released (or its ctx is cancelled) and records
// the context it was handed plus how many sweeps were started.
type blockingSweeper struct {
	mu       sync.Mutex
	calls    int
	started  chan context.Context
	release  chan struct{}
	finished chan struct{}
}

func newBlockingSweeper() *blockingSweeper {
	return &blockingSweeper{
		started:  make(chan context.Context, 8),
		release:  make(chan struct{}),
		finished: make(chan struct{}, 8),
	}
}

func (b *blockingSweeper) SweepAutoProjects(ctx context.Context, _ func(projectID string) bool) ([]string, error) {
	b.mu.Lock()
	b.calls++
	b.mu.Unlock()
	select {
	case b.started <- ctx:
	default:
	}
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	b.finished <- struct{}{}
	return nil, nil
}

func (b *blockingSweeper) callCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func TestTeardownHookSweepIsAsyncAndBounded(t *testing.T) {
	coord := llm.NewTeardownCoordinator(nil, func() map[string]string { return nil }, time.Second, nil)
	sweeper := newBlockingSweeper()
	t.Cleanup(func() {
		select {
		case <-sweeper.release:
		default:
			close(sweeper.release)
		}
	})

	hook := teardownStoreHook{
		coordinator:           coord,
		autoProjectSweeper:    sweeper,
		autoProjectReferencer: func(string) bool { return true },
		sweepSlots:            make(chan struct{}, 1),
	}

	// 1. dispatch must return while the sweep is still blocked inside git.
	done := make(chan struct{})
	go func() {
		hook.OnSessionEvent(context.Background(), "sweep-async-1", session.SessionEventArchive)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("dispatch blocked on the auto-project sweep — the sweep runs on the archive/delete critical path")
	}

	// 2. the sweep received a bounded context.
	var sweepCtx context.Context
	select {
	case sweepCtx = <-sweeper.started:
	case <-time.After(2 * time.Second):
		t.Fatalf("auto-project sweep never started")
	}
	if _, hasDeadline := sweepCtx.Deadline(); !hasDeadline {
		t.Errorf("sweep context has no deadline — a hung git can wedge the sweep forever")
	}

	// 3. a second event while the sweep is in flight is coalesced.
	hook.OnSessionEvent(context.Background(), "sweep-async-2", session.SessionEventDelete)
	if n := sweeper.callCount(); n != 1 {
		t.Errorf("sweeps started while one is in flight = %d, want 1 (coalesced through sweepSlots)", n)
	}

	// 4. after the first sweep finishes, the next event starts a new one
	//    (positive control: coalescing does not wedge the feature off).
	close(sweeper.release)
	select {
	case <-sweeper.finished:
	case <-time.After(2 * time.Second):
		t.Fatalf("first sweep never finished after release")
	}
	hook.OnSessionEvent(context.Background(), "sweep-async-3", session.SessionEventDelete)
	deadline := time.Now().Add(2 * time.Second)
	for sweeper.callCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := sweeper.callCount(); n != 2 {
		t.Errorf("sweeps after the in-flight one finished = %d, want 2 (a later event must still sweep)", n)
	}
}
