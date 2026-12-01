package llm

// B12 pins (bughunt 2026-11-30): scanSwapIdle deletes the idle state under
// lock, releases, then POSTs the unload - a dispatch landing in that window
// used to get its cache erased mid-flight. The fix re-validates under m.mu
// immediately before each POST: a newer dispatch (a lastRequest stamp after
// the claimed baseline) cancels the remaining unloads (DEBUG log).
//
// The window is exercised through the REAL sweep body (scanSwapIdle is what
// the 1s ticker runs) against a live stub and a 2s hermetic TTL (the e2e
// suite's shape). The claim-to-POST gap is microseconds wide, so the pin
// WIDENS it deterministically: the stub delays model-a's unload response by
// 1.5s, the test fires the racing dispatch as soon as model-a's unload
// REQUEST arrives (the claim has then definitely happened), and model-b's
// recheck runs before its own POST. Old code (no recheck) POSTs model-b too.
//
// Run: go test -count=1 ./internal/llm/ -run 'TestSwapIdleSweep'

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"log/slog"
)

// sweepRevalStub counts unload POSTs per model and delays model-a's
// response (the deterministic claim-to-POST window).
type sweepRevalStub struct {
	mu         sync.Mutex
	unloads    map[string]int // model id -> POST count
	modelASeen chan struct{}  // closed when model-a's unload request arrives
	srv        *httptest.Server
}

func newSweepRevalStub(t *testing.T) *sweepRevalStub {
	t.Helper()
	s := &sweepRevalStub{
		unloads:    make(map[string]int),
		modelASeen: make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/models/unload/"); ok {
			model := strings.TrimPrefix(rest, "/")
			s.mu.Lock()
			s.unloads[model]++
			first := s.unloads[model] == 1
			s.mu.Unlock()
			if model == "model-a" && first {
				close(s.modelASeen)
				// Widen the claim-to-POST window: the racing dispatch
				// lands while THIS response is still pending.
				time.Sleep(1500 * time.Millisecond)
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *sweepRevalStub) unloadCount(model string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unloads[model]
}

// registerSweepRevalRuntime registers a live swap endpoint with a short TTL.
func registerSweepRevalRuntime(t *testing.T, mgr *RuntimeManager, endpointKey, baseURL string) {
	t.Helper()
	cfg := &RuntimeConfig{
		Type:           RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{"llama-swap", "--config", "/tmp/unused.yaml"},
		SpawnTimeout:   time.Second,
		ModelKeys:      []string{"model-a", "model-b"},
		HealthEndpoint: "/health",
		HealthInterval: time.Hour,
		HealthTimeout:  time.Second,
		SwapGlobalTTL:  2, // 2s hermetic idle window (the e2e suite's shape)
	}
	if err := mgr.RegisterConfig("swap-sweep-provider", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	mgr.RegisterSwapEndpoint(endpointKey)
}

// TestSwapIdleSweepRacingDispatchSuppressesUnload pins the race shape: a
// dispatch landing in the sweep's claim-to-POST window cancels the
// REMAINING unload(s). model-a's POST is already on the wire when the
// racing dispatch lands (unavoidable), but model-b's recheck must see the
// fresh lastRequest and CANCEL. RED under the OLD no-recheck sweep:
// model-b is POSTed too (count 2).
func TestSwapIdleSweepRacingDispatchSuppressesUnload(t *testing.T) {
	stub := newSweepRevalStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSweepRevalRuntime(t, mgr, endpointKey, stub.srv.URL)
	baseURL := stub.srv.URL + "/v1"

	// Dispatch now: idle baseline = now + grace(2s); ttl 2s => due ~4s.
	mgr.ObserveSwapDispatch("sess-race", "task-race", "model-a", baseURL)

	// Wait until the sweep's claim has definitely happened (model-a's
	// unload request is on the wire), then fire the racing dispatch INSIDE
	// the claim-to-POST window (model-a's response is delayed 1.5s).
	<-stub.modelASeen
	mgr.ObserveSwapDispatch("sess-race2", "task-race2", "model-b", baseURL)

	// model-a's response returns ~1.5s after the dispatch; the recheck
	// then cancels model-b. Assert before the racing dispatch's OWN
	// episode comes due (dispatch+grace+ttl ~= +4s): at +2.5s only
	// model-a may have been POSTed.
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if stub.unloadCount("model-b") > 0 {
			t.Fatalf("model-b unload POSTed despite a dispatch racing the sweep window (%d model-a, %d model-b); "+
				"a newer dispatch must cancel the mid-sweep unload",
				stub.unloadCount("model-a"), stub.unloadCount("model-b"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := stub.unloadCount("model-a"); got != 1 {
		t.Fatalf("model-a unload count = %d, want exactly 1", got)
	}
}

// TestSwapIdleSweepQuietWindowUnloads pins the quiet shape: NO dispatch in
// the sweep window -> every registered model's unload POST fires
// (pre-existing behavior preserved by the re-validation). A dispatch-only
// baseline idles at ttl+grace ~= 4s; both POSTs land by ~7s.
func TestSwapIdleSweepQuietWindowUnloads(t *testing.T) {
	stub := newSweepRevalStub(t)
	mgr := NewRuntimeManager(slog.New(slog.NewTextHandler(discardWriter{}, nil)))
	endpointKey := "llama-cpp:" + strings.TrimPrefix(stub.srv.URL, "http://")
	registerSweepRevalRuntime(t, mgr, endpointKey, stub.srv.URL)

	mgr.ObserveSwapDispatch("sess-quiet", "task-quiet", "model-a", stub.srv.URL+"/v1")

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if stub.unloadCount("model-a") >= 1 && stub.unloadCount("model-b") >= 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("quiet-window endpoint did not unload both models within 10s (model-a=%d model-b=%d); want both",
		stub.unloadCount("model-a"), stub.unloadCount("model-b"))
}
