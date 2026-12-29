package llm

import (
	"sync"
	"sync/atomic"
	"time"
)

// goalResolverSeam is the mission-control-foundation leaf 02 seam shared by
// every client class (Client, AnthropicClient, CodexClient): when set,
// recordUsageStore derives the GoalID for a task-attributed call by
// resolving taskID -> goalID through the injected closure (the daemon wires
// a closure over the task store; internal/llm never imports internal/task).
//
// Embed by value in each client struct. It must never be copied after
// construction (atomic.Pointer + Mutex inside), which struct embedding
// satisfies — clients are always used by pointer.
type goalResolverSeam struct {
	// goalResolver is the leaf-02 seam: when set, recordUsageStore derives
	// the GoalID for a task-attributed call by resolving taskID -> goalID
	// through it. Atomic, mirroring llmCallObserver: SetGoalResolver
	// writes while every completed call's record goroutine reads.
	goalResolver atomic.Pointer[func(taskID string) string]
	// goalCache bounds the resolver's store hits: positive resolutions
	// (goal linked) are cached for the client's lifetime — a task's goal
	// link is append-only in practice — and negative resolutions
	// (no goal yet / unknown task) get a short TTL so SetGoalID landing
	// mid-session still reflects without hammering tasks.db per call.
	// Guarded by goalCacheMu; the resolver call itself runs OUTSIDE the
	// lock (no I/O under mutex).
	goalCacheMu sync.Mutex
	goalCache   map[string]goalCacheEntry

	// sessionResolver is the C-D1 canonical-session seam: when set, a
	// conv-* session id is resolved to its canonical session-* id before
	// the llm_calls record is written (the daemon wires a closure over
	// the session store; internal/llm never imports internal/session).
	// Unresolved conv-* ids record empty — a conversation id is never
	// written to the ledger.
	sessionResolver atomic.Pointer[func(conversationID string) string]
	// sessionCache bounds conv -> session lookup hits (positives only: a
	// conversation-to-session mapping is stable once created, while a
	// miss re-probes so a row created after the first call can resolve).
	// Guarded by sessionCacheMu; the resolver call runs OUTSIDE the lock.
	sessionCacheMu sync.Mutex
	sessionCache   map[string]string
}

// goalCacheEntry is one cached taskID -> goalID resolution. Empty GoalID
// with a future ExpiresAt is a cached miss (re-probed after the TTL);
// non-empty GoalID never expires (cached positive).
type goalCacheEntry struct {
	GoalID    string
	ExpiresAt time.Time
}

// goalCacheMaxEntries bounds the taskID->goalID cache; goalCacheNegTTL is
// how long a "no goal for this task" answer stays cached.
const (
	goalCacheMaxEntries = 1024
	goalCacheNegTTL     = 30 * time.Second
)

// setGoalResolver attaches the taskID -> goalID resolver used to stamp
// GoalID on llm_calls records (mission-control-foundation leaf 02).
// Nil-safe (nil receiver and nil fn ignored, mirroring SetLLMCallObserver's
// attach-only contract). The resolver is called from the record goroutine
// OFF the request path; results are cached per client.
func (g *goalResolverSeam) setGoalResolver(fn func(taskID string) string) {
	if g == nil || fn == nil {
		return
	}
	g.goalResolver.Store(&fn)
}

// resolveGoalID maps a task id to its goal id via the injected resolver,
// hitting the bounded cache first. "" for: empty taskID, no resolver set,
// or a resolver that reports no goal (unknown task / task without a goal
// link). Never panics on resolver errors — the daemon-side closure owns
// its error handling and returns "" for anything unresolvable.
func (g *goalResolverSeam) resolveGoalID(taskID string) string {
	if g == nil || taskID == "" {
		return ""
	}
	rp := g.goalResolver.Load()
	if rp == nil {
		return ""
	}
	resolver := *rp

	now := time.Now()
	g.goalCacheMu.Lock()
	if entry, ok := g.goalCache[taskID]; ok {
		if entry.GoalID != "" || now.Before(entry.ExpiresAt) {
			g.goalCacheMu.Unlock()
			return entry.GoalID
		}
	}
	g.goalCacheMu.Unlock()

	goalID := resolver(taskID)

	g.goalCacheMu.Lock()
	if g.goalCache == nil {
		g.goalCache = make(map[string]goalCacheEntry, 16)
	}
	if len(g.goalCache) >= goalCacheMaxEntries {
		// Bounded: purge expired entries first; if still full (all
		// positives), drop the cache wholesale — it is a pure
		// performance cache, correctness never depends on it.
		for k, e := range g.goalCache {
			if e.GoalID == "" && !now.Before(e.ExpiresAt) {
				delete(g.goalCache, k)
			}
		}
		if len(g.goalCache) >= goalCacheMaxEntries {
			g.goalCache = make(map[string]goalCacheEntry, 16)
		}
	}
	entry := goalCacheEntry{GoalID: goalID}
	if goalID == "" {
		entry.ExpiresAt = now.Add(goalCacheNegTTL)
	}
	g.goalCache[taskID] = entry
	g.goalCacheMu.Unlock()
	return goalID
}
