package agent

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/task"
)

// Bughunt 2026-11-24 M4: the model-blame join raced the async llm_calls
// insert. internal/llm/client.go records the call on a fire-and-forget
// goroutine while the C3 join in enrichedReviewPayload runs synchronously
// from the review-completion path, so on the loss race
// Store.ResolveReviewedModel answered ("", nil) (row not committed yet) and
// reviewed_model_id silently fell back to the CONFIGURED alias — the rating
// panel blamed the wrong model for that step. The suite never caught it
// because tests insert rows synchronously.
//
// Pin posture (acceptance: "pin with a slow-insert fake store that proves
// the join WAITS, not just falls back"):
//  1. late insert → the join re-resolves and stamps the REAL model id;
//  2. row never arrives → the fallback is unchanged and the wait is bounded;
//  3. a real store error is NOT retried (bounded-cost rule).

// slowInsertResolver fakes the async write side: the first emptyAnswers
// resolves answer ("", nil) — the row has not landed — then it lands model.
type slowInsertResolver struct {
	emptyAnswers int
	model        string
	err          error
	calls        int
}

func (f *slowInsertResolver) ResolveReviewedModel(_, _ string) (string, error) {
	f.calls++
	if f.calls <= f.emptyAnswers {
		return "", nil
	}
	if f.err != nil {
		return "", f.err
	}
	return f.model, nil
}

func newBlameRaceManager(t *testing.T, fake reviewedModelResolver) *ReviewManager {
	t.Helper()
	sstore := newTestStepStore(t)
	if err := sstore.Create(&task.TaskStep{
		ID:      "step-race-1",
		TaskID:  "task-blame-race",
		AgentID: "coder",
	}); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	rm := NewReviewManager(ReviewManagerConfig{
		StepStore: sstore,
		Bus:       bus.New(nil, slogDiscardLogger()),
		Logger:    slogDiscardLogger(),
	})
	rm.metricsStore = fake
	rm.blameJoinSleeper = func(time.Duration) {} // no real time in the pin
	return rm
}

// Pin 1 (RED at the pre-fix single-resolve posture): the row lands after the
// first two clean empties; the join must wait and stamp the real model id.
func TestBlameJoinRetriesLateLLMCallsInsert(t *testing.T) {
	fake := &slowInsertResolver{emptyAnswers: 2, model: "m-real"}
	rm := newBlameRaceManager(t, fake)

	payload := rm.enrichedReviewPayload("step-race-1", "task-blame-race", &ReviewResult{
		Status:     ReviewApproved,
		ReviewerID: "code-reviewer",
	}, 0)

	if got, _ := payload["reviewed_model_id"].(string); got != "m-real" {
		t.Errorf("reviewed_model_id = %q, want m-real: the join did NOT wait for the late insert (resolves=%d)", got, fake.calls)
	}
	if fake.calls != 3 {
		t.Errorf("resolves = %d, want 3 (two empties + the landed row)", fake.calls)
	}
}

// Pin 2: a row that never arrives falls back to the configured ref and the
// wait stays bounded (blameJoinBudget), never hanging the completion path.
func TestBlameJoinAbsentRowFallsBackWithinBudget(t *testing.T) {
	fake := &slowInsertResolver{emptyAnswers: 1_000_000}
	rm := newBlameRaceManager(t, fake)

	start := time.Now()
	resolved, attempts, err := rm.resolveBlameModel("stp-step-race-1", "coder")
	elapsed := time.Since(start)

	if err != nil || resolved != "" {
		t.Errorf("resolved=%q err=%v, want clean empty fallback", resolved, err)
	}
	if attempts != blameJoinAttempts {
		t.Errorf("attempts = %d, want %d", attempts, blameJoinAttempts)
	}
	if elapsed > 2*blameJoinBudget {
		t.Errorf("waited %v, want <= %v (bounded-cost rule)", elapsed, 2*blameJoinBudget)
	}

	// The payload path must carry the fallback, never an empty blame.
	rm2 := newBlameRaceManager(t, &slowInsertResolver{emptyAnswers: 1_000_000})
	payload := rm2.enrichedReviewPayload("step-race-1", "task-blame-race", &ReviewResult{
		Status:     ReviewApproved,
		ReviewerID: "code-reviewer",
	}, 0)
	if got, _ := payload["reviewed_model_id"].(string); got == "m-real" {
		t.Errorf("fallback path stamped a resolved model %q", got)
	}
}

// Pin 3: a real store error stops after ONE resolve — it is not a race, and
// the completion path must not hammer a broken store.
func TestBlameJoinDoesNotRetryRealStoreError(t *testing.T) {
	boom := errors.New("store on fire")
	fake := &slowInsertResolver{emptyAnswers: 0, err: boom}
	rm := newBlameRaceManager(t, fake)

	_, attempts, err := rm.resolveBlameModel("stp-step-race-1", "coder")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the store error", err)
	}
	if attempts != 1 || fake.calls != 1 {
		t.Errorf("attempts=%d calls=%d, want 1 (real errors are not retried)", attempts, fake.calls)
	}
}

// realStoreSlowInsert is the acceptance-shape fake metrics store: it wraps
// the REAL *metrics.Store (real SQLite reads) but exposes firstReadDone,
// closed right after the join's FIRST resolve reads the store. The test's
// insert goroutine waits on it and only THEN starts the fire-and-forget
// RecordLLMCall — deterministically reproducing the production race
// (internal/llm/client.go recordUsage inserts on a goroutine while the
// blame join runs synchronously): the first read is guaranteed to see zero
// rows, so a final answer of the real model id can only come from the
// bounded re-resolve waiting.
type realStoreSlowInsert struct {
	store         *metrics.Store
	firstReadDone chan struct{}
	calls         int
	mu            sync.Mutex
}

func (f *realStoreSlowInsert) ResolveReviewedModel(traceID, agentID string) (string, error) {
	f.mu.Lock()
	f.calls++
	first := f.calls == 1
	f.mu.Unlock()
	modelID, err := f.store.ResolveReviewedModel(traceID, agentID)
	if first {
		close(f.firstReadDone)
	}
	return modelID, err
}

// Pin 4 (slow-insert fake over the REAL store + production sleeper): the
// blame join must WAIT for the late llm_calls row and stamp the real model,
// NOT fall back to the configured alias. This is the issue #186 acceptance
// proof end-to-end: real Store.ResolveReviewedModel SQL, real time.Sleep
// backoff, async insert landing only after the first read miss.
func TestBlameJoinWaitsForRealStoreSlowInsert(t *testing.T) {
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	fake := &realStoreSlowInsert{
		store:         store,
		firstReadDone: make(chan struct{}),
	}
	landed := make(chan struct{})
	// Fire-and-forget insert mirroring client.go recordUsage: the goroutine
	// only STARTS after the join's first read missed, so the miss is
	// guaranteed and the row's arrival exercises the retry lane.
	go func() {
		<-fake.firstReadDone
		store.RecordLLMCall(metrics.LLMCallRecord{
			Provider:  "prov",
			ModelID:   "m-slow",
			AgentID:   "coder",
			LatencyMs: 120,
			TraceID:   "stp-step-race-4",
		})
		close(landed)
	}()

	sstore := newTestStepStore(t)
	if err := sstore.Create(&task.TaskStep{
		ID:      "step-race-4",
		TaskID:  "task-blame-race",
		AgentID: "coder",
	}); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	rm := NewReviewManager(ReviewManagerConfig{
		StepStore: sstore,
		Bus:       bus.New(nil, slogDiscardLogger()),
		Logger:    slogDiscardLogger(),
	})
	rm.metricsStore = fake
	// NO sleeper override: this pin exercises the production time.Sleep
	// backoff (50/100/200ms, 400ms budget).

	payload := rm.enrichedReviewPayload("step-race-4", "task-blame-race", &ReviewResult{
		Status:     ReviewApproved,
		ReviewerID: "code-reviewer",
	}, 0)
	<-landed

	// The first read is guaranteed to miss (the insert goroutine starts on
	// its close); a final answer of m-slow therefore proves the join WAITS
	// and re-resolves instead of falling back.
	if got, _ := payload["reviewed_model_id"].(string); got != "m-slow" {
		t.Errorf("reviewed_model_id = %q, want m-slow: the blame join fell back instead of waiting for the async insert (resolves=%d)", got, fake.calls)
	}
	fake.mu.Lock()
	calls := fake.calls
	fake.mu.Unlock()
	if calls < 2 {
		t.Errorf("resolves = %d, want >= 2 (the retry lane never ran)", calls)
	}
}
