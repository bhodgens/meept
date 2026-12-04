package llm

import (
	"context"
	"sync"
)

// usageGate is the race-free replacement for the per-client usageWG
// (issue #226 shutdown drain, bughunt B-06). A raw sync.WaitGroup cannot
// satisfy this contract: recordUsageStore's Add runs on live request
// goroutines while the drain's Wait runs on the shutdown goroutine, and
// an Add that fires while the counter sits at zero is the documented
// WaitGroup misuse (flagged by the race detector, broken by contract).
//
// usageGate is a plain mutex-protected counter with a condition
// broadcast, which has no Add/Wait ordering constraint at all:
//   - Add is legal at ANY time, including mid-wait (a record created
//     during a drain simply increments the counter the waiter is
//     watching; the waiter cannot return until it drains back to zero).
//   - waitBounded waits until the counter reaches zero or ctx expires
//     (a watcher goroutine broadcasts so ctx cancellation releases the
//     waiter — sync.Cond has no context form).
//
// Clients embed ONE usageGate and call add around the fire-and-forget
// record goroutine and waitBounded from DrainUsageStores.
type usageGate struct {
	mu    sync.Mutex
	cond  *sync.Cond
	count int
}

func newUsageGate() *usageGate {
	g := &usageGate{}
	g.cond = sync.NewCond(&g.mu)
	return g
}

// add increments the in-flight counter and returns the decrement func
// the record goroutine must defer. Legal at any time.
func (g *usageGate) add() func() {
	g.mu.Lock()
	g.count++
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		g.count--
		g.mu.Unlock()
		g.cond.Broadcast()
	}
}

// inFlight reports the current counter (test seam).
func (g *usageGate) inFlight() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count
}

// waitBounded waits until the counter reaches zero or ctx expires.
// Mid-wait adds are captured: the waiter re-checks count under the same
// mutex at every broadcast, so a record added while draining extends the
// wait rather than being orphaned. Bounded: once ctx is done the waiter
// returns immediately even with count > 0 (leftovers are the caller's
// logged best-effort loss), and the ctx watcher broadcasts to wake a
// parked waiter.
func (g *usageGate) waitBounded(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	stop := watchCtx(ctx, g.cond.Broadcast)
	defer stop()
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.count > 0 && ctx.Err() == nil {
		g.cond.Wait() //nolint:mutexio // sync.Cond.Wait REQUIRES the mutex held; it releases it internally
	}
}

// watchCtx broadcasts on the cond when ctx is done (or immediately if it
// already is). Returns a stop func. Cheap: one goroutine per wait.
func watchCtx(ctx context.Context, broadcast func()) (stop func()) {
	done := make(chan struct{})
	stop = func() { close(done) }
	go func() {
		select {
		case <-ctx.Done():
			broadcast()
		case <-done:
		}
	}()
	return stop
}
