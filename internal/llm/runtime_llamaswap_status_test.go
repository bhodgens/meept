package llm_test

// TEST-GATE ONLY (plans/llama-swap-runtime/02-daemon-integration/00T-tests.md,
// T6). Pins contract C4's status/RPC half and C7:
//
//   RuntimeStatus.RunningModels []string — populated from llama-swap's
//   GET /running when the endpoint is the swap endpoint (plain http.Client,
//   bounded timeout; a fetch error yields an empty list, never a panic).
//
//   LlamaSwapModelIDs(endpointKey) []string (C7) — the ModelKeys registered
//   for the swap endpoint.
//
//   runtime stop mapping — stopping a provider served by the swap endpoint
//   maps to POST /api/models/unload/<model_id> against the proxy (NOT a
//   process stop of the shared swap child).
//
// FAILS RED until 02-daemon-integration/02-teardown-status-rpc.md lands.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// runningStub is a llama-swap proxy double that serves GET /running with a
// fixed model list and records every request (method+path), so the gate
// pins both the /running read and the unload POST path.
type runningStub struct {
	mu   sync.Mutex
	reqs []string
	srv  *httptest.Server
}

func newRunningStub(t *testing.T, runningJSON string) *runningStub {
	t.Helper()
	s := &runningStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/running", func(w http.ResponseWriter, r *http.Request) {
		s.record(r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(runningJSON))
	})
	mux.HandleFunc("/api/models/unload/", func(w http.ResponseWriter, r *http.Request) {
		s.record(r)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *runningStub) record(r *http.Request) {
	s.mu.Lock()
	s.reqs = append(s.reqs, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
}

func (s *runningStub) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reqs...)
}

// registerSwapStatusRuntime registers a swap-shaped runtime against the stub
// and marks the endpoint as the swap endpoint (leaf 02's seam).
func registerSwapStatusRuntime(t *testing.T, mgr *llm.RuntimeManager, endpointKey, baseURL string) {
	t.Helper()
	cfg := &llm.RuntimeConfig{
		Type:           llm.RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{"llama-swap", "--config", "/tmp/unused.yaml"},
		SpawnTimeout:   fixtureSpawnTimeout,
		ModelKeys:      []string{"lfm-classifier", "lfm2-extract", "lfm-8b-gguf"},
		HealthEndpoint: "/health",
		HealthInterval: time.Hour,
		HealthTimeout:  time.Second,
	}
	if err := mgr.RegisterConfig("swap-status-provider", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	mgr.RegisterSwapEndpoint(endpointKey)
}

// TestLlamaSwapStatusRunningModels pins C4's status surface: the swap
// endpoint's RuntimeStatus gains RunningModels from GET /running (the
// documented shape: a JSON object of model id -> state, e.g.
// {"lfm-classifier":{"state":"ready"}}; the documented single-model form
// {"model":"x","state":"ready"} and a bare list are accepted variants — the
// gate asserts over the SET of model ids extracted, so the leaf may parse
// any documented shape).
//
// T6 verify: go test ./internal/llm/ -run LlamaSwapStatus
// RED reason: RunningModels field missing on RuntimeStatus (json decode
// target), LlamaSwapModelIDs missing.
func TestLlamaSwapStatusRunningModels(t *testing.T) {
	// Documented /running payload (PR #474 shape): object keyed by model id
	// with state fields. Empty object = nothing running.
	stub := newRunningStub(t, `{
  "lfm-classifier": {"state": "ready", "uptimeMs": 1000},
  "lfm2-extract":   {"state": "stopped"},
  "lfm-8b-gguf":    {"state": "ready"}
}`)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapStatusRuntime(t, mgr, endpointKey, stub.srv.URL)

	statuses := mgr.Status()
	if len(statuses) != 1 {
		t.Fatalf("Status() returned %d entries, want 1", len(statuses))
	}
	st := statuses[0]

	// C7 accessor: the swap endpoint's model-ID list.
	ids := mgr.LlamaSwapModelIDs(endpointKey)
	wantIDs := []string{"lfm-8b-gguf", "lfm-classifier", "lfm2-extract"}
	if len(ids) != len(wantIDs) {
		t.Fatalf("LlamaSwapModelIDs = %v, want %v", ids, wantIDs)
	}
	for _, id := range wantIDs {
		if !slices.Contains(ids, id) {
			t.Errorf("LlamaSwapModelIDs missing %q (got %v)", id, ids)
		}
	}

	// RunningModels: present on the status and fed by /running. The gate
	// asserts the field exists and carries the READY models from the stub
	// payload ("stopped" entries may be included or filtered by state — the
	// invariant is that the field is populated FROM /running, not from
	// ModelKeys alone).
	if st.RunningModels == nil {
		t.Fatal("RuntimeStatus.RunningModels is nil; the swap endpoint's status must be populated from llama-swap GET /running")
	}
	if !slices.Contains(st.RunningModels, "lfm-classifier") {
		t.Errorf("RunningModels %v missing the ready classifier model from /running", st.RunningModels)
	}

	// The /running fetch must have actually hit the stub (not fabricated
	// from ModelKeys): the stub saw GET /running.
	sawRunning := false
	for _, r := range stub.snapshot() {
		if strings.HasPrefix(r, "GET /running") {
			sawRunning = true
		}
	}
	if !sawRunning {
		t.Errorf("status did not fetch /running; stub saw %v", stub.snapshot())
	}
}

// TestLlamaSwapStatusRunningModelsErrorYieldsNil pins the bounded-error
// contract: when /running is unreachable (connection refused / non-200),
// RunningModels degrades to an EMPTY list — the status surface stays
// up (never panics, never fails Status()).
//
// RED reason: RunningModels field missing.
func TestLlamaSwapStatusRunningModelsErrorYieldsNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, srv.URL)
	registerSwapStatusRuntime(t, mgr, endpointKey, srv.URL)

	// Must not panic; status must come back.
	sts := mgr.Status()
	if len(sts) != 1 {
		t.Fatalf("Status() with a dead /running returned %d entries, want 1", len(sts))
	}
	if len(sts[0].RunningModels) != 0 {
		t.Errorf("RunningModels on /running failure = %v, want an empty list", sts[0].RunningModels)
	}
}

// TestLlamaSwapStopMapsToUnload pins C4's runtime.stop mapping: stopping a
// provider served by the swap endpoint POSTs /api/models/unload/<model_id>
// to the proxy (the swap child itself keeps running — a process stop would
// kill every model behind the proxy).
//
// RED reason: the unload mapping does not exist (StopProvider would attempt
// a process stop of a non-running child and record nothing).
func TestLlamaSwapStopMapsToUnload(t *testing.T) {
	stub := newRunningStub(t, `{}`)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapStatusRuntime(t, mgr, endpointKey, stub.srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := mgr.StopProvider(ctx, "swap-status-provider"); err != nil {
		t.Fatalf("StopProvider on a swap-served provider: %v", err)
	}

	reqs := stub.snapshot()
	unloads := []string{}
	for _, r := range reqs {
		if strings.HasPrefix(r, "POST /api/models/unload/") {
			unloads = append(unloads, r)
		}
	}
	if len(unloads) == 0 {
		t.Fatalf("runtime stop on a swap provider must POST /api/models/unload/<model_id>; stub saw %v", reqs)
	}
	// The unload targets a registered model id (any one of the ModelKeys).
	ok := false
	for _, u := range unloads {
		for _, id := range []string{"lfm-classifier", "lfm2-extract", "lfm-8b-gguf"} {
			if u == fmt.Sprintf("POST /api/models/unload/%s", id) {
				ok = true
			}
		}
	}
	if !ok {
		t.Errorf("unload path(s) %v do not target a registered model id", unloads)
	}
}
