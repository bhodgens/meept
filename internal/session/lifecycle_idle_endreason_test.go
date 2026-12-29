package session

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// countingEndReasonStore counts SetEndReason attempts per session. Get always
// reports a reason-less session so a re-armed episode writes again (the
// existing-reason guard is covered by TestEndReasonIdleReaperWriter).
type countingEndReasonStore struct {
	mu    sync.Mutex
	calls map[string]int
}

func newCountingEndReasonStore() *countingEndReasonStore {
	return &countingEndReasonStore{calls: make(map[string]int)}
}

func (c *countingEndReasonStore) Get(id string) *Session {
	return &Session{ID: id}
}

func (c *countingEndReasonStore) SetEndReason(_ context.Context, sessionID, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls[sessionID]++
	return nil
}

func (c *countingEndReasonStore) count(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[id]
}

// TestHooklessIdleReaperEndReasonOncePerEpisode pins L-1: the idle reaper may
// be wired WITHOUT a lifecycle hook, and in that shape it still owns the C-G1
// end_reason writer. The episode state (idleFired) must survive ticks — the
// old code emptied idleFired at the top of the hookless branch and then
// re-tested it, so every idle session was "newly idle" on every tick.
func TestHooklessIdleReaperEndReasonOncePerEpisode(t *testing.T) {
	tracker := NewActivityTracker()
	ers := newCountingEndReasonStore()
	r := NewIdleReaper(tracker, nil, slog.Default()) // hookless shape
	r.SetIdleRelease(time.Minute)
	r.SetEndReasonStore(ers)

	tracker.RecordActivity("sess-x", "client")
	backdate := func(age time.Duration) {
		tracker.mu.Lock()
		tracker.activity["sess-x"].LastActivity = time.Now().Add(-age)
		tracker.mu.Unlock()
	}

	backdate(2 * time.Minute)
	r.reaperTick(context.Background())
	if got := ers.count("sess-x"); got != 1 {
		t.Fatalf("first idle tick wrote end_reason %d times, want 1", got)
	}

	// Still idle on the next tick: the episode is already fired, so no
	// rewrite. This is the regression line for L-1.
	r.reaperTick(context.Background())
	if got := ers.count("sess-x"); got != 1 {
		t.Fatalf("hookless idle reaper rewrote end_reason on a second idle tick: %d writes, want 1 (once-per-episode idleFired state was reset every tick)", got)
	}

	// Fresh activity re-arms the episode; a later lapse writes once more.
	tracker.RecordActivity("sess-x", "client")
	r.reaperTick(context.Background()) // observe the fresh activity -> un-arm
	backdate(2 * time.Minute)
	r.reaperTick(context.Background())
	if got := ers.count("sess-x"); got != 2 {
		t.Fatalf("re-armed idle episode wrote end_reason %d times total, want 2", got)
	}

	// A session the tracker no longer knows is pruned from the episode map
	// in the hookless shape too (bounded state, same as the hook path).
	tracker.Evict("sess-x")
	r.reaperTick(context.Background())
	r.mu.Lock()
	_, still := r.idleFired["sess-x"]
	n := len(r.idleFired)
	r.mu.Unlock()
	if still || n != 0 {
		t.Fatalf("hookless reaper did not prune evicted session: idleFired=%v (size %d)", still, n)
	}
}
