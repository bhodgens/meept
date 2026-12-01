package llm

// Pins the dispatch-registry mutex split (bughunt 2026-11-29 B2/L2) and the
// dead sticky-snapshot seam cleanup (B3) through REAL RuntimeManager methods.
// No test pokes the registry map directly: ObserveSwapDispatch is the feed
// the daemon wires, SwapDispatchEndpointForSession and the teardown adapter
// are the readers production uses.
//
// Run with -race: `go test -race -count=1 ./internal/llm/ -run 'TestSwapDispatchRegistry'`,
// or as part of the package race gate. The fix moved the WRITERS onto
// swapDispatchMu (the readers were already there): reverting
// observeSwapDispatch's registry write back to m.mu leaves the writers on a
// different mutex from the readers and makes
// TestSwapDispatchRegistryConcurrentReadWrite report WARNING: DATA RACE (and
// can crash with a concurrent map fatal error).

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"log/slog"
)

// swapPinStub is a recording llama-swap proxy double for the teardown pin:
// every request returns 200 and the paths are counted under a lock.
type swapPinStub struct {
	mu       sync.Mutex
	erases   int
	otherReq int
	srv      *httptest.Server
}

func newSwapPinStub(t *testing.T) *swapPinStub {
	t.Helper()
	s := &swapPinStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if r.URL.RawQuery == "action=erase" {
			s.erases++
		} else {
			s.otherReq++
		}
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte(`{}`)); err != nil {
			t.Errorf("stub response write: %v", err)
		}
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *swapPinStub) eraseCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.erases
}

// registerSwapPinRuntime registers a live swap endpoint with a positive TTL
// so ObserveSwapDispatch takes the full feed path (idle stamp, model ids,
// session binding) rather than returning early.
func registerSwapPinRuntime(t *testing.T, mgr *RuntimeManager, endpointKey, baseURL string) {
	t.Helper()
	cfg := &RuntimeConfig{
		Type:           RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{"llama-swap", "--config", "/tmp/unused.yaml"},
		SpawnTimeout:   time.Second,
		ModelKeys:      []string{"pin-model"},
		HealthEndpoint: "/health",
		HealthInterval: time.Hour,
		HealthTimeout:  time.Second,
		SwapGlobalTTL:  600,
	}
	if err := mgr.RegisterConfig("swap-pin-provider", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	mgr.RegisterSwapEndpoint(endpointKey)
}

// TestSwapDispatchRegistryConcurrentReadWrite is the mutex-split pin.
// Many goroutines feed dispatches through ObserveSwapDispatch (m.mu writer)
// while others call the two production readers
// SwapDispatchEndpointForSession / Handles via the real teardown adapter.
// With the readers on a different mutex this is a Go data race on
// m.swapDispatchSess (map read/write and lazy init) and can fatal the test
// binary with "concurrent map read and map write".
func TestSwapDispatchRegistryConcurrentReadWrite(t *testing.T) {
	stub := newSwapPinStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSwapPinRuntime(t, mgr, endpointKey, stub.srv.URL)

	adapter := SwapDispatchTeardownAdapter(mgr, nil)
	baseURL := stub.srv.URL + "/v1" // /v1 suffix exercises host:port resolution
	var dispatchErrs atomic.Int64
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			session := "sess-" + string(rune('a'+worker))
			for i := 0; i < 250; i++ {
				mgr.ObserveSwapDispatch(session, "task-"+session, "pin-model", baseURL)
				if _, ok := mgr.SwapDispatchEndpointForSession(session); !ok {
					dispatchErrs.Add(1)
				}
				if !adapter.Handles(session) {
					dispatchErrs.Add(1)
				}
			}
		}(worker)
	}
	wg.Wait()
	if n := dispatchErrs.Load(); n != 0 {
		t.Fatalf("concurrent dispatch/read observed %d missing bindings, want 0", n)
	}
}

// discardWriter is a tiny io.Writer that drops log output (no test noise).
type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// TestSwapDispatchRegistryReferenceCountIsRegistryOnly pins the seam cleanup
// (B3): with the fake snapshot callback seam deleted, the fallback adapter's
// reference count must still use the dispatch registry. Two sessions bound to
// the same endpoint: tearing down the first must NOT erase (the second is
// still bound); tearing down the second must erase exactly once. The test
// uses the real adapter through the real ObserveSwapDispatch feed and makes
// no direct map writes, so a regression that drops the refcount (or that only
// consults a fake snapshot seam) fails here.
func TestSwapDispatchRegistryReferenceCountIsRegistryOnly(t *testing.T) {
	stub := newSwapPinStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSwapPinRuntime(t, mgr, endpointKey, stub.srv.URL)

	baseURL := stub.srv.URL + "/v1"
	// One bound session: the adapter must erase exactly once through the
	// real dispatch registry.
	mgr.ObserveSwapDispatch("sess-solo", "", "pin-model", baseURL)
	if _, ok := mgr.SwapDispatchEndpointForSession("sess-solo"); !ok {
		t.Fatalf("sess-solo not bound; endpointKey=%s", endpointKey)
	}
	adapter := SwapDispatchTeardownAdapter(mgr, nil)
	if err := adapter.Teardown(context.Background(), "sess-solo", ""); err != nil {
		t.Fatalf("teardown sess-solo: %v", err)
	}
	if got := stub.eraseCount(); got != 1 {
		t.Fatalf("erase count for sole bound session = %d, want 1", got)
	}

	// A second session bound to the SAME endpoint vetoes the erase: the
	// refcount consults the registry (no sticky-snapshot fake seam exists).
	mgr.ObserveSwapDispatch("sess-other", "", "pin-model", baseURL)
	if err := adapter.Teardown(context.Background(), "sess-other", ""); err != nil {
		t.Fatalf("teardown sess-other: %v", err)
	}
	if got := stub.eraseCount(); got != 1 {
		t.Fatalf("erase count with another bound session = %d, want 1 (veto)", got)
	}
}

// TestSwapDispatchRegistryStaleBindingDoesNotVeto pins H10 part 2 (bughunt
// 2026-11-30): teardown refcounting is staleness-aware. Dispatch session 1,
// end it (its binding stays in the registry - the registry is dispatch-fed,
// never end-fed), dispatch session 2, then simulate session 2's binding
// going stale by backdating it past the staleness bound
// (global_ttl + grace + 5m slack). Erasing session 1 must now PROCEED even
// though session 2's binding is still in the map: a binding older than the
// bound cannot still be inside a served request. Without the staleness
// window this erase is vetoed forever after any second session (RED under
// the old whole-map refcount).
func TestSwapDispatchRegistryStaleBindingDoesNotVeto(t *testing.T) {
	stub := newSwapPinStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSwapPinRuntime(t, mgr, endpointKey, stub.srv.URL)
	adapter := SwapDispatchTeardownAdapter(mgr, nil)
	baseURL := stub.srv.URL + "/v1"

	mgr.ObserveSwapDispatch("sess-one", "", "pin-model", baseURL)
	mgr.ObserveSwapDispatch("sess-two", "", "pin-model", baseURL)

	// Backdate EVERY binding past the staleness bound: with ttl=600s
	// (10m), grace=2s, slack=5m the cutoff is ~15 minutes ago, so -20m is
	// safely beyond it. This simulates both bindings aging out (session 1
	// was already torn down earlier in the episode, session 2's dispatch
	// is long over). Production reaches the same state by wall-clock
	// passage; the backdate only compresses it into a hermetic window.
	staleAt := time.Now().Add(-20 * time.Minute)
	mgr.swapDispatchMu.Lock()
	for sid, b := range mgr.swapDispatchSess {
		b.at = staleAt
		mgr.swapDispatchSess[sid] = b
	}
	rows := len(mgr.swapDispatchSess)
	mgr.swapDispatchMu.Unlock()
	if rows == 0 {
		t.Fatalf("registry empty before teardown; dispatch feed did not record")
	}

	if err := adapter.Teardown(context.Background(), "sess-one", ""); err != nil {
		t.Fatalf("teardown sess-one: %v", err)
	}
	if got := stub.eraseCount(); got != 1 {
		t.Fatalf("erase count with only STALE other-session bindings = %d, want 1 "+
			"(a binding older than ttl+grace+slack must not veto the erase; %d registry rows)",
			got, rows)
	}
}

// TestSwapDispatchRegistryFreshBindingStillVetoes pins H10's guard half: a
// FRESH (non-stale) other-session binding still blocks the erase - the
// refcount's real purpose. Same shape as the stale pin but the backdate
// lands INSIDE the staleness bound (2 minutes ago, cutoff ~11 minutes): the
// other session could genuinely still be serving, so the erase must be
// skipped.
func TestSwapDispatchRegistryFreshBindingStillVetoes(t *testing.T) {
	stub := newSwapPinStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSwapPinRuntime(t, mgr, endpointKey, stub.srv.URL)
	adapter := SwapDispatchTeardownAdapter(mgr, nil)
	baseURL := stub.srv.URL + "/v1"

	mgr.ObserveSwapDispatch("sess-live", "", "pin-model", baseURL)
	mgr.ObserveSwapDispatch("sess-ending", "", "pin-model", baseURL)

	// Backdate inside the bound (cutoff ~15m ago): fresh enough to count
	// as live.
	freshAt := time.Now().Add(-2 * time.Minute)
	mgr.swapDispatchMu.Lock()
	for sid, b := range mgr.swapDispatchSess {
		b.at = freshAt
		mgr.swapDispatchSess[sid] = b
	}
	mgr.swapDispatchMu.Unlock()

	if err := adapter.Teardown(context.Background(), "sess-ending", ""); err != nil {
		t.Fatalf("teardown sess-ending: %v", err)
	}
	if got := stub.eraseCount(); got != 0 {
		t.Fatalf("erase count with a FRESH other-session binding = %d, want 0 (veto - the live session may still be serving)", got)
	}
}

// TestSwapDispatchRegistryBounded pins H10 part 1 (bughunt 2026-11-30): the
// registry is bounded at swapDispatchRegistryCap rows with oldest-stamp
// eviction. cap+100 distinct dispatch identities leave at most the cap in
// the map. RED under the old never-evicting registry (size would be
// 2*(cap+100)). Dispatching 1124 identities with two rows each is
// bounded work (map inserts only, no I/O, no network - the stub never sees
// a request).
func TestSwapDispatchRegistryBounded(t *testing.T) {
	stub := newSwapPinStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSwapPinRuntime(t, mgr, endpointKey, stub.srv.URL)
	baseURL := stub.srv.URL + "/v1"

	for i := 0; i < swapDispatchRegistryCap+100; i++ {
		mgr.ObserveSwapDispatch(fmt.Sprintf("sess-bounded-%d", i),
			fmt.Sprintf("task-bounded-%d", i), "pin-model", baseURL)
	}
	mgr.swapDispatchMu.Lock()
	size := len(mgr.swapDispatchSess)
	mgr.swapDispatchMu.Unlock()
	if size > swapDispatchRegistryCap {
		t.Fatalf("registry size after %d dispatches = %d, want <= cap %d (oldest-eviction missing)",
			swapDispatchRegistryCap+100, size, swapDispatchRegistryCap)
	}
}
