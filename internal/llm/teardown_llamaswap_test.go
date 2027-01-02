package llm_test

// TEST-GATE ONLY (plans/llama-swap-runtime/02-daemon-integration/00T-tests.md,
// T5). Pins contract C4's teardown half: the llama-swap endpoint's KV erase
// routes through the proxy's /upstream/<model_id>/ passthrough (NO /v1
// strip — the swap path is a root-level passthrough route, not a versioned
// llama-server route); unknown models skip the erase; the direct (non-swap)
// llama-server path stays byte-identical to today. FAILS RED until
// 02-daemon-integration/02-teardown-status-rpc.md lands; the leaf must make
// these pass WITHOUT editing this file.
//
// Route contract (C4, exact string):
//   POST http://127.0.0.1:<port>/upstream/<model_id>/slots/0?action=erase
// Swap-endpoint detection (leaf 02's preferred shape): the manager learns
// the swap endpoint key explicitly at registration via
// RegisterSwapEndpoint(endpointKey); the adapter resolves the erase target
// model from the endpoint's registered ModelKeys (first in-use match).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// swapStub is a recording llama-swap proxy double: it answers every request
// 200 and records method+path+query, so the gate pins the exact wire shape
// of the erase route.
type swapStub struct {
	mu   sync.Mutex
	reqs []string // "METHOD path?query" in arrival order
	srv  *httptest.Server
}

func newSwapStub(t *testing.T) *swapStub {
	t.Helper()
	s := &swapStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.reqs = append(s.reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *swapStub) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reqs...)
}

// registerSwapRuntime registers a llama-cpp runtime under the swap endpoint
// key pointing at the stub, with model keys the erase must resolve against,
// then marks the endpoint as the swap endpoint (RegisterSwapEndpoint — leaf
// 02's detection seam).
func registerSwapRuntime(t *testing.T, mgr *llm.RuntimeManager, endpointKey, baseURL string, modelKeys []string) {
	t.Helper()
	cfg := &llm.RuntimeConfig{
		Type:           llm.RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{"llama-swap", "--config", "/tmp/unused.yaml"},
		SpawnTimeout:   fixtureSpawnTimeout,
		ModelKeys:      modelKeys,
		HealthEndpoint: "/health",
		HealthInterval: time.Hour,
		HealthTimeout:  time.Second,
	}
	if err := mgr.RegisterConfig("swap-test-provider", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	mgr.RegisterSwapEndpoint(endpointKey)
}

// TestLlamaSwapTeardownEraseRoute pins the C4 route: an erase on the swap
// endpoint POSTs to /upstream/<model_id>/slots/0?action=erase on the PROXY
// base URL — the /v1 strip must NOT apply to this route.
//
// T5 verify: go test ./internal/llm/ -run LlamaSwapTeardown$
// RED reason: RegisterSwapEndpoint undefined (detection seam missing) and
// the /upstream/ route branch does not exist (the adapter would today POST
// /slots/0, which this test fails on).
func TestLlamaSwapTeardownEraseRoute(t *testing.T) {
	stub := newSwapStub(t)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapRuntime(t, mgr, endpointKey, stub.srv.URL,
		[]string{"lfm-classifier", "lfm2-extract", "lfm-8b-gguf"})

	adapter := llm.NewLlamaServerTeardown(mgr, nil, 2*time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-swap", endpointKey); err != nil {
		t.Fatalf("swap endpoint teardown: %v", err)
	}

	got := stub.snapshot()
	if len(got) != 1 {
		t.Fatalf("swap teardown recorded %d requests (%v), want exactly one erase", len(got), got)
	}
	req := got[0]
	if !slices.Contains([]string{"POST /upstream/lfm-classifier/slots/0?action=erase",
		"POST /upstream/lfm2-extract/slots/0?action=erase",
		"POST /upstream/lfm-8b-gguf/slots/0?action=erase"}, req) {
		t.Errorf("swap erase wire shape = %q; want POST /upstream/<model_id>/slots/0?action=erase "+
			"(C4 exact route, model resolved from the endpoint's ModelKeys)", req)
	}
}

// TestLlamaSwapTeardownUnknownModelSkips pins the unknown-model guard: when
// the endpoint's registered ModelKeys cannot resolve the erase target (no
// keys registered), the erase is SKIPPED — no blind POST against the proxy.
//
// RED reason: the skip branch does not exist (RegisterSwapEndpoint missing).
func TestLlamaSwapTeardownUnknownModelSkips(t *testing.T) {
	stub := newSwapStub(t)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.srv.URL)
	registerSwapRuntime(t, mgr, endpointKey, stub.srv.URL, nil) // no ModelKeys

	adapter := llm.NewLlamaServerTeardown(mgr, nil, time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-x", endpointKey); err != nil {
		t.Fatalf("unknown-model teardown must skip with nil, got %v", err)
	}
	if got := stub.snapshot(); len(got) != 0 {
		t.Fatalf("unknown model must skip the erase (Debug log, no HTTP), got requests %v", got)
	}
}

// TestLlamaSwapTeardownFallbackRoute pins leaf 02 T2's fallback: when the
// /upstream/ route 404s (an older llama-swap without the passthrough), the
// adapter retries against the DISCOVERED UPSTREAM port directly (the classic
// /slots/0?action=erase route), logging a Warn once per endpoint. The stub
// 404s /upstream/* and answers 200 on the direct route.
//
// RED reason: the fallback path does not exist.
func TestLlamaSwapTeardownFallbackRoute(t *testing.T) {
	var mu sync.Mutex
	var reqs []string
	mux := http.NewServeMux()
	mux.HandleFunc("/upstream/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		http.NotFound(w, r) // 404: passthrough route unavailable
	})
	mux.HandleFunc("/slots/0", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, srv.URL)
	registerSwapRuntime(t, mgr, endpointKey, srv.URL, []string{"lfm-classifier"})

	adapter := llm.NewLlamaServerTeardown(mgr, nil, 2*time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-fb", endpointKey); err != nil {
		t.Fatalf("fallback teardown: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) == 0 {
		t.Fatal("fallback teardown recorded no requests")
	}
	// The passthrough attempt happened and failed with 404; the fallback
	// must have fired the direct route afterwards.
	sawUpstream := false
	sawFallback := false
	for _, r := range reqs {
		if len(r) > 8 && r[:8] == "POST /up" {
			sawUpstream = true
		}
		if r == "POST /slots/0?action=erase" {
			sawFallback = true
		}
	}
	if !sawUpstream {
		t.Errorf("expected the /upstream/ route to be attempted first, got %v", reqs)
	}
	if !sawFallback {
		t.Errorf("404 on /upstream/ must fall back to POST /slots/0?action=erase (discovered upstream), got %v", reqs)
	}
}

// TestLlamaSwapTeardownNonSwapPathsUnchanged pins the safety rail: the DIRECT
// llama-server path stays byte-identical — an endpoint NOT marked as swap
// still erases via the classic POST /slots/0?action=erase route (existing
// behavior, existing tests keep passing; this gate adds the explicit pin so
// a swap regression cannot silently rewrite the direct path).
//
// RED reason: none for the direct route itself — this test fails only via
// RegisterSwapEndpoint's absence if used to mark; here it does NOT mark, so
// it passes TODAY and guards tomorrow. (A gate that is green pre-leaf is
// intentional for the unchanged-behavior half; the RED half of this leaf
// lives in the three tests above.)
func TestLlamaSwapTeardownNonSwapPathsUnchanged(t *testing.T) {
	var mu sync.Mutex
	var reqs []string
	mux := http.NewServeMux()
	mux.HandleFunc("/slots/0", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, srv.URL)
	registerTeardownRuntime(t, mgr, endpointKey, srv.URL) // NOT marked as swap

	adapter := llm.NewLlamaServerTeardown(mgr, nil, 2*time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-direct", endpointKey); err != nil {
		t.Fatalf("direct teardown: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 1 || reqs[0] != "POST /slots/0?action=erase" {
		t.Fatalf("direct llama-server erase = %v, want exactly [POST /slots/0?action=erase] (byte-identical to today)", reqs)
	}
}

// TestSwapEndpointMarkerIsPerManager pins the isolation of the llama-swap
// endpoint marker: it lives on the RuntimeManager, NOT in process-global
// state. A key registered on one manager must not classify the same key as
// swap on another manager — a process-global marker let an earlier test's
// ephemeral httptest host:port leak into a later test whose server reused
// the port, silently routing its direct erase into the swap branch (which
// skips with 0 erases when no ModelKeys are registered; TestSharedRuntimeSkip
// under CI load).
func TestSwapEndpointMarkerIsPerManager(t *testing.T) {
	stub := newSwapStub(t)
	key := "llama-cpp:" + hostPortOf(t, stub.srv.URL)

	swapMgr := llm.NewRuntimeManager(teardownLogger())
	swapMgr.RegisterSwapEndpoint(key)
	if !swapMgr.IsSwapEndpoint(key) || !swapMgr.HasSwapEndpoint() {
		t.Fatal("registering manager must report the swap endpoint")
	}

	directMgr := llm.NewRuntimeManager(teardownLogger())
	if directMgr.IsSwapEndpoint(key) || directMgr.HasSwapEndpoint() {
		t.Fatal("swap marker leaked across managers (process-global state)")
	}
	registerTeardownRuntime(t, directMgr, key, stub.srv.URL)
	adapter := llm.NewLlamaServerTeardown(directMgr, func() map[string]string {
		return map[string]string{"sess-direct": key}
	}, 2*time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-direct", key); err != nil {
		t.Fatalf("direct teardown: %v", err)
	}
	got := stub.snapshot()
	if len(got) != 1 || got[0] != "POST /slots/0?action=erase" {
		t.Fatalf("direct erase = %v, want exactly [POST /slots/0?action=erase]", got)
	}
}
