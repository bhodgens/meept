package llm_test

// Completion-feed gate (llama-swap completion twin, Option A): the idle
// driver's unload decision keys on max(lastRequest, lastCompletion) +
// swapCompletionGrace instead of wall-clock since dispatch. Pins:
//
//   (a) dispatch then completion → the baseline refreshes: past
//       ttl-after-completion there is NO unload POST (the long request is
//       not unloaded mid-flight by MEEPT's own driver);
//   (b) dispatch only, ttl elapses → unload POST fires (pre-existing
//       behavior, kept);
//   (c) completion, then ANOTHER dispatch, then ttl elapses → unload
//       fires (a fresh dispatch re-arms a completion-refreshed episode);
//   (d) completion against a NON-swap endpoint is a no-op.
//
// All pins go through the REAL production seams — ObserveSwapDispatch /
// ObserveSwapCompletion / SwapDispatchTTL — never a direct map poke. Time
// is simulated by shrinking the TTL (RuntimeConfig.SwapGlobalTTL, the e2e
// suite's 2s hermetic pattern) plus real sleeps against the 1s
// swapIdleScanInterval ticker; the grace is 2s, so the case-(a) waits stay
// bounded (ttl=2s: dispatch-only unload at ~4s, completion-suppressed at
// ~8s with zero POSTs checked along the way).

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// completionSwapStub is a recording llama-swap proxy double: 200 for
// everything, unload POSTs counted (paths recorded for diagnosis).
type completionSwapStub struct {
	mu       sync.Mutex
	unloads  []string
	unloadAt []time.Time
	born     time.Time
	srv      *httptest.Server
}

func newCompletionSwapStub(t *testing.T) *completionSwapStub {
	t.Helper()
	s := &completionSwapStub{born: time.Now()}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if strings.HasPrefix(r.URL.Path, "/api/models/unload/") {
			s.unloads = append(s.unloads, r.URL.Path)
			s.unloadAt = append(s.unloadAt, time.Now())
		}
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *completionSwapStub) unloadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.unloads)
}

func (s *completionSwapStub) unloadPaths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.unloads...)
}

// unloadLog returns each unload path with its arrival offset from the
// stub's creation (diagnostics: WHEN did the unload land relative to the
// dispatch/completion timeline).
func (s *completionSwapStub) unloadLog() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.unloadAt))
	for _, at := range s.unloadAt {
		out = append(out, "unload at +"+at.Sub(s.born).Round(time.Millisecond).String())
	}
	return out
}

// registerCompletionSwapRuntime registers a live swap endpoint with the
// given (short) TTL so both feeds take the full idle-driver path.
func registerCompletionSwapRuntime(t *testing.T, mgr *llm.RuntimeManager, endpointKey, baseURL string, ttlSeconds int) {
	t.Helper()
	cfg := &llm.RuntimeConfig{
		Type:           llm.RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{"llama-swap", "--config", "/tmp/unused.yaml"},
		SpawnTimeout:   2 * time.Second,
		ModelKeys:      []string{"model-a", "model-b"},
		HealthEndpoint: "/health",
		HealthInterval: time.Hour,
		HealthTimeout:  time.Second,
		SwapGlobalTTL:  ttlSeconds,
	}
	if err := mgr.RegisterConfig("swap-completion-provider", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	mgr.RegisterSwapEndpoint(endpointKey)
}

// waitTotal polls stub until count() returns want or the deadline passes;
// returns the final count (assertions decide pass/fail — a too-early
// return with the wrong count fails the caller's assertion, a deadline
// expiry with the right count passes).
func waitTotal(t *testing.T, stub *completionSwapStub, want int, timeout time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if stub.unloadCount() >= want {
			return stub.unloadCount()
		}
		time.Sleep(100 * time.Millisecond)
	}
	return stub.unloadCount()
}

// TestSwapIdleCompletionRefreshesBaseline pins (a): dispatch model-b then
// completion for model-b; even well past ttl-after-COMPLETION the driver
// must NOT have unloaded (baseline = max(dispatch, completion) + grace).
// The dispatch happens now; the completion arrives ~ttl later (a long
// request outliving the TTL). Old behavior: wall-clock since dispatch
// crosses ttl → unload POST; the pin fails RED on that shape.
func TestSwapIdleCompletionRefreshesBaseline(t *testing.T) {
	stub := newCompletionSwapStub(t)
	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerCompletionSwapRuntime(t, mgr, endpointKey, stub.srv.URL, 2) // ttl 2s

	baseURL := stub.srv.URL + "/v1"
	mgr.ObserveSwapDispatch("sess-long", "task-long", "model-b", baseURL)

	// The long request finishes AFTER the dispatch-only TTL would have
	// fired (ttl 2s < 3.5s), refreshing the baseline at completion.
	time.Sleep(3500 * time.Millisecond)
	mgr.ObserveSwapCompletion("sess-long", "task-long", "model-b", baseURL)

	// Dispatch-only baseline would expire ~2s after dispatch (already past
	// at completion time + grace); completion baseline expires ~5.5s after
	// dispatch (3.5s + grace 2s). Wait past BOTH the old-code unload moment
	// and the new baseline: zero POSTs is the pin.
	time.Sleep(4500 * time.Millisecond)
	if got := stub.unloadCount(); got != 0 {
		t.Fatalf("completion-refreshed endpoint unloaded %d time(s) (%v | timeline %v); want 0 — the idle baseline must key on max(dispatch, completion) + grace", got, stub.unloadPaths(), stub.unloadLog())
	}
}

// TestSwapIdleDispatchOnlyStillUnloads pins (b): dispatch with NO
// completion, ttl elapses → the unload POST fires (pre-existing behavior,
// preserved by the max() baseline reading lastRequest alone).
func TestSwapIdleDispatchOnlyStillUnloads(t *testing.T) {
	stub := newCompletionSwapStub(t)
	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerCompletionSwapRuntime(t, mgr, endpointKey, stub.srv.URL, 2)

	mgr.ObserveSwapDispatch("sess-idle", "task-idle", "model-a", stub.srv.URL+"/v1")

	// ttl 2s + grace 2s + tick margin. (The grace pads the baseline too:
	// a dispatch-only episode now idles at ttl+grace — the documented
	// design shape, still a bounded hermetic window.)
	got := waitTotal(t, stub, 1, 9*time.Second)
	if got == 0 {
		t.Fatalf("dispatch-only endpoint never unloaded within 9s; want exactly one unload episode")
	}
}

// TestSwapIdleCompletionThenDispatchReArms pins (c): completion arrives,
// then ANOTHER dispatch, then ttl (+grace) elapses with no further
// activity → the unload fires. A completion must not permanently disarm
// the endpoint; the next dispatch re-arms the episode.
func TestSwapIdleCompletionThenDispatchReArms(t *testing.T) {
	stub := newCompletionSwapStub(t)
	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerCompletionSwapRuntime(t, mgr, endpointKey, stub.srv.URL, 2)

	baseURL := stub.srv.URL + "/v1"
	mgr.ObserveSwapDispatch("sess-rearm", "task-rearm", "model-b", baseURL)
	mgr.ObserveSwapCompletion("sess-rearm", "task-rearm", "model-b", baseURL)
	// A second, later dispatch re-arms; nothing completes it (the caller
	// abandoned the request shape), so the episode goes idle.
	time.Sleep(1500 * time.Millisecond)
	mgr.ObserveSwapDispatch("sess-rearm", "task-rearm", "model-b", baseURL)

	// Baseline = that last dispatch + grace; expires ~3.5s from here.
	got := waitTotal(t, stub, 1, 9*time.Second)
	if got == 0 {
		t.Fatalf("completion-then-dispatch endpoint never re-armed/unloaded within 9s; want exactly one unload episode")
	}
}

// TestSwapIdleCompletionNonSwapEndpointNoOp pins (d): a completion against
// an endpoint that is NOT a registered swap runtime resolves no endpoint
// and is a no-op (no panic, no state, no POST).
func TestSwapIdleCompletionNonSwapEndpointNoOp(t *testing.T) {
	stub := newCompletionSwapStub(t)
	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerCompletionSwapRuntime(t, mgr, endpointKey, stub.srv.URL, 2)

	// A different (unregistered) port: resolution must miss.
	mgr.ObserveSwapCompletion("sess-noop", "task-noop", "model-a", "http://127.0.0.1:9/v1")
	mgr.ObserveSwapCompletion("sess-noop2", "", "model-a", "")

	time.Sleep(1500 * time.Millisecond)
	if got := stub.unloadCount(); got != 0 {
		t.Fatalf("non-swap completion produced %d unload POST(s) (%v); want 0", got, stub.unloadPaths())
	}
}
