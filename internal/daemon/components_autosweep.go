package daemon

// Auto-project sweep scheduling for the session lifecycle hook (finding M-3).
//
// teardownStoreHook is built in components.go; its sweep was extracted here so
// components.go stays inside the #251 line ratchet. The contract: the sweep
// runs ASYNC and DEADLINE-BOUNDED, coalesced to one in-flight pass, because the
// store fires the lifecycle hook on the archive/delete caller's goroutine with
// a context.Background() and SweepAutoProjects shells out to git per candidate.

import (
	"context"
	"log/slog"
	"time"
)

// projectAutoSweeper is the narrow auto-project sweep seam: the real
// *project.ProjectManager in production, an interface so the hook's
// async/bounded scheduling contract is pinnable without a live manager.
type projectAutoSweeper interface {
	SweepAutoProjects(ctx context.Context, referenced func(projectID string) bool) ([]string, error)
}

// autoProjectSweepTimeout bounds one lifecycle-triggered auto-project sweep.
// SweepAutoProjects shells out to git (status/rev-list) per candidate through
// autoGit, which has no deadline of its own; without this bound a hung git (or
// a stalled network mount) wedged the sweep goroutine forever.
const autoProjectSweepTimeout = 60 * time.Second

// sweepAutoProjects runs the lifecycle cleanup tie-in when wired and the
// auto root is armed (SweepAutoProjects no-ops on an unwired root). Never
// fails the caller (hook best-effort contract).
func (h teardownStoreHook) sweepAutoProjects(ctx context.Context) {
	if h.autoProjectSweeper == nil {
		return
	}
	// Top-level list failure: log-and-continue — best-effort contract.
	// Per-candidate failures are logged inside SweepAutoProjects.
	if _, err := h.autoProjectSweeper.SweepAutoProjects(ctx, h.autoProjectReferencer); err != nil {
		slog.Warn("auto-project sweep failed", "error", err)
	}
}

// scheduleAutoProjectSweep runs sweepAutoProjects OFF the lifecycle hook's
// critical path, bounded by autoProjectSweepTimeout, and coalesced to one
// in-flight sweep per daemon.
//
// The store fires this hook synchronously inside Delete/Archive with a
// context.Background() (session.fireLifecycle drops the caller's ctx), so an
// inline sweep shelled git out on the user's archive/delete goroutine with no
// deadline: a slow or hung git blocked the RPC indefinitely. The sweep is
// best-effort cleanup, so it runs on its own goroutine with the deadline, and
// an event arriving while a sweep is in flight is satisfied by that sweep
// (the referencer re-reads the live session store, so it sees the newer state).
func (h teardownStoreHook) scheduleAutoProjectSweep() {
	if h.autoProjectSweeper == nil {
		return
	}
	release := func() {}
	if h.sweepSlots != nil {
		select {
		case h.sweepSlots <- struct{}{}:
			release = func() { <-h.sweepSlots }
		default:
			// A sweep is already in flight; it covers this event.
			return
		}
	}
	go func() {
		defer release()
		ctx, cancel := context.WithTimeout(context.Background(), autoProjectSweepTimeout)
		defer cancel()
		h.sweepAutoProjects(ctx)
	}()
}
