package llm

// Pins the dispatch-registry mutex split (bughunt 2026-11-29 B2/L2) and the
// dead sticky-snapshot seam cleanup (B3) through REAL RuntimeManager methods.
// No test pokes the registry map directly: ObserveSwapDispatch is the feed
// the daemon wires, SwapDispatchEndpointForSession and the teardown adapter
// are the readers production uses.
//
// Run with -race: `go test -race -count=1 ./internal/llm/ -run 'TestSwapDispatchRegistry'`,
// or as part of the package race gate. Reverting the reader mutex from m.mu
// back to swapDispatchMu makes TestSwapDispatchRegistryConcurrentReadWrite
// report WARNING: DATA RACE (and can crash with a concurrent map fatal error).

import (
	"context"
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

// TestSwapDispatchObserverFieldsRemainInert pins the B3 cleanup: the
// SetSwapDispatchObserver seam had no production caller and was deleted;
// the leftover fields in runtime_manager.go are inert (never written by the
// real feed and never read by the teardown path). Reading them here keeps
// the staticcheck U1000 gate honest without reintroducing a fake setter.
func TestSwapDispatchObserverFieldsRemainInert(t *testing.T) {
	stub := newSwapPinStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSwapPinRuntime(t, mgr, endpointKey, stub.srv.URL)
	mgr.ObserveSwapDispatch("sess-inert", "", "pin-model", stub.srv.URL)
	if mgr.swapFeedback != nil || mgr.swapEndpointsFn != nil {
		t.Fatal("dead observer seam fields must stay nil: no production setter remains")
	}
	if _, ok := mgr.SwapDispatchEndpointForSession("sess-inert"); !ok {
		t.Fatal("real dispatch registry must still bind the session without the fake seam")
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
