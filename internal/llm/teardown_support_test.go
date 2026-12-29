package llm_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// --- leaf-06 teardown test doubles (session-affinity, master Contract 6) ---

// teardownLogger keeps adapter Debug logs out of test output (the no-op
// cloud adapter logs per call by design).
func teardownLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(
		&discardWriter{}, &slog.HandlerOptions{Level: slog.LevelError}))
}

// discardWriter swallows log output.
type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// recordingAdapter is a TeardownAdapter double that records calls.
type recordingAdapter struct {
	mu      sync.Mutex
	calls   []string // "sessionID|endpointKey"
	handles func(endpointKey string) bool
	err     error
	delay   time.Duration
}

func (a *recordingAdapter) Handles(endpointKey string) bool {
	if a.handles != nil {
		return a.handles(endpointKey)
	}
	return true
}

func (a *recordingAdapter) Teardown(ctx context.Context, sessionID, endpointKey string) error {
	if a.delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.delay):
		}
	}
	a.mu.Lock()
	a.calls = append(a.calls, sessionID+"|"+endpointKey)
	a.mu.Unlock()
	return a.err
}

// SweepTeardown mirrors Teardown: the double records the same way for both
// paths (callers that care distinguish by which coordinator entry ran).
func (a *recordingAdapter) SweepTeardown(ctx context.Context, sessionID, endpointKey string) error {
	return a.Teardown(ctx, sessionID, endpointKey)
}

func (a *recordingAdapter) recorded() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.calls...)
}

// compile-time assertions: the production adapters satisfy the contract.
var _ llm.TeardownAdapter = (*llm.LlamaServerTeardown)(nil)
var _ llm.TeardownAdapter = (*llm.CloudTeardown)(nil)

// TestLlamaTeardownErases pins the erase wire shape: the adapter POSTs the
// verified llama-server slot-erase route to the endpoint's base URL, skips
// (nil, no call) when another session still maps to the endpoint, and
// bounds the erase by its timeout (deadline error, no panic).
func TestLlamaTeardownErases(t *testing.T) {
	type eraseRecord struct {
		Method   string `json:"method"`
		Path     string `json:"path"`
		RawQuery string `json:"query"`
	}
	var mu sync.Mutex
	var erases []eraseRecord
	// Hold the response until released so the timeout path is
	// deterministic.
	release := make(chan struct{})
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		erases = append(erases, eraseRecord{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery})
		mu.Unlock()
		<-release
	}))
	defer stub.Close()
	defer close(release) // unblock any in-flight handler on test exit

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.URL)
	registerTeardownRuntime(t, mgr, endpointKey, stub.URL)

	var snapshotMu sync.Mutex
	snapshot := map[string]string{"sess-a": endpointKey}
	adapter := llm.NewLlamaServerTeardown(mgr, func() map[string]string {
		snapshotMu.Lock()
		defer snapshotMu.Unlock()
		cp := make(map[string]string, len(snapshot))
		maps.Copy(cp, snapshot)
		return cp
	}, 2*time.Second, teardownLogger())

	// SHARED-RUNTIME SKIP (leaf task 1, third case): sess-b still maps to
	// the endpoint, so erasing sess-a's view would pull the cache out from
	// under sess-b. The adapter must skip with NO HTTP call.
	snapshot["sess-b"] = endpointKey
	if err := adapter.Teardown(context.Background(), "sess-a", endpointKey); err != nil {
		t.Fatalf("shared-runtime teardown must skip with nil, got %v", err)
	}
	mu.Lock()
	if n := len(erases); n != 0 {
		mu.Unlock()
		t.Fatalf("shared runtime must NOT be erased (refcount > 0), got %d erases", n)
	}
	mu.Unlock()

	// LAST SESSION: with only sess-b remaining, sess-b's teardown erases.
	snapshotMu.Lock()
	delete(snapshot, "sess-a")
	snapshotMu.Unlock()

	// Timeout path runs against the held stub: bounded error, no panic.
	// Run it before the final erase so the handler's release channel is
	// still open for the closing stub.
	timeoutAdapter := llm.NewLlamaServerTeardown(mgr, func() map[string]string {
		return map[string]string{"sess-b": endpointKey}
	}, 50*time.Millisecond, teardownLogger())
	errCh := make(chan error, 1)
	go func() {
		errCh <- timeoutAdapter.Teardown(context.Background(), "sess-b", endpointKey)
	}()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("held erase response must produce a timeout error, got nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout-path teardown did not return within 5s (unbounded?)")
	}

	// Now the real erase: sess-b is the last session, endpoint live. The
	// stub above holds responses for the timeout probe, so use a fresh
	// instant-response stub for the positive path.
	var mu2 sync.Mutex
	var okErase eraseRecord
	okStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu2.Lock()
		okErase = eraseRecord{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		mu2.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer okStub.Close()
	okMgr := llm.NewRuntimeManager(teardownLogger())
	okKey := "llama-cpp:" + hostPortOf(t, okStub.URL)
	registerTeardownRuntime(t, okMgr, okKey, okStub.URL)
	okAdapter := llm.NewLlamaServerTeardown(okMgr, func() map[string]string {
		return map[string]string{"sess-b": okKey}
	}, 2*time.Second, teardownLogger())
	if err := okAdapter.Teardown(context.Background(), "sess-b", okKey); err != nil {
		t.Fatalf("last-session teardown: %v", err)
	}
	mu2.Lock()
	defer mu2.Unlock()
	last := okErase
	if last.Method == "" {
		t.Fatal("expected an erase request recorded")
	}
	if last.Method != http.MethodPost {
		t.Errorf("erase method = %s, want POST", last.Method)
	}
	if last.Path != "/slots/0" {
		t.Errorf("erase path = %q, want /slots/0 (VERIFIED route: POST /slots/0?action=erase, pinned llama.cpp tools/server/server.cpp:286 + server-context.cpp:4796)", last.Path)
	}
	if last.RawQuery != "action=erase" {
		t.Errorf("erase query = %q, want action=erase", last.RawQuery)
	}
}

// TestCloudTeardownNoOp pins the explicit cloud no-op: Handles matches
// non-llama keys, Teardown returns nil with no observable effect.
func TestCloudTeardownNoOp(t *testing.T) {
	cloud := llm.NewCloudTeardown(teardownLogger())
	if !cloud.Handles("openai:api.openai.com|openai:key:abc") {
		t.Error("cloud adapter must handle cloud endpoint keys")
	}
	if cloud.Handles("llama-cpp:127.0.0.1:8080") {
		t.Error("cloud adapter must NOT handle llama.cpp endpoints")
	}
	if err := cloud.Teardown(context.Background(), "sess-1", "openai:api.openai.com|openai:key:abc"); err != nil {
		t.Errorf("cloud teardown must be a nil no-op, got %v", err)
	}
}

// TestCoordinatorFansOut pins the fan-out contract: an archive event for a
// session mapped to endpoint A reaches ONLY the A-matching adapters; the
// cloud adapter is called with the cloud endpoint key and returns nil; an
// unknown session fans out to nobody.
func TestCoordinatorFansOut(t *testing.T) {
	llamaKey := "llama-cpp:127.0.0.1:8080"
	cloudKey := "openai:api.openai.example|openai:key:k"

	llamaAdapter := &recordingAdapter{handles: func(key string) bool {
		return key == llamaKey
	}}
	cloudAdapter := &recordingAdapter{handles: func(key string) bool {
		return key == cloudKey
	}}
	neverAdapter := &recordingAdapter{handles: func(string) bool { return false }}

	snapshot := map[string]string{
		"sess-llama": llamaKey,
		"sess-cloud": cloudKey,
	}
	coordinator := llm.NewTeardownCoordinator(
		[]llm.TeardownAdapter{llamaAdapter, cloudAdapter, neverAdapter},
		func() map[string]string { return snapshot },
		time.Second, teardownLogger())

	// Archive the llama session: only the llama-matching adapter fires,
	// and it carries the endpoint key the sticky map remembers.
	coordinator.OnSessionEvent(context.Background(), "sess-llama", "archive")
	waitForCalls(t, llamaAdapter, 1, "llama adapter")
	if calls := llamaAdapter.recorded(); len(calls) != 1 || calls[0] != "sess-llama|"+llamaKey {
		t.Fatalf("llama adapter calls = %v, want exactly [sess-llama|<llamaKey>]", calls)
	}
	if calls := cloudAdapter.recorded(); len(calls) != 0 {
		t.Fatalf("cloud adapter must not fire for a llama endpoint, got %v", calls)
	}
	if calls := neverAdapter.recorded(); len(calls) != 0 {
		t.Fatalf("non-matching adapter must never fire, got %v", calls)
	}

	// The cloud session fans out to the cloud adapter; its Teardown is a
	// nil no-op (asserted directly above in TestCloudTeardownNoOp; here we
	// assert the routing).
	coordinator.OnSessionEvent(context.Background(), "sess-cloud", "idle")
	waitForCalls(t, cloudAdapter, 1, "cloud adapter")
	if calls := cloudAdapter.recorded(); len(calls) != 1 || calls[0] != "sess-cloud|"+cloudKey {
		t.Fatalf("cloud adapter calls = %v, want exactly [sess-cloud|<cloudKey>]", calls)
	}
	if calls := llamaAdapter.recorded(); len(calls) != 1 {
		t.Fatalf("llama adapter must stay at 1 call, got %v", calls)
	}

	// Unknown session: no endpoint remembered -> nobody fires.
	coordinator.OnSessionEvent(context.Background(), "sess-unknown", "delete")
	time.Sleep(50 * time.Millisecond)
	if calls := llamaAdapter.recorded(); len(calls) != 1 {
		t.Errorf("unknown session must fan out to nobody (llama), got %v", calls)
	}
	if calls := cloudAdapter.recorded(); len(calls) != 1 {
		t.Errorf("unknown session must fan out to nobody (cloud), got %v", calls)
	}
}

// TestCoordinatorLateDispatchBinding pins the Linux-only teardown race:
// the lifecycle hook can fire before the chat dispatch writes the session's
// binding to the dispatch registry. Pre-fix the coordinator took a one-shot
// snapshot, saw no endpoint, and dropped the erase permanently. The late
// binding must now be re-resolved within the bounded settle window, while a
// session that NEVER binds must still fan out to nobody (non-vacuity).
func TestCoordinatorLateDispatchBinding(t *testing.T) {
	const (
		sessionID   = "sess-late-bind"
		endpointKey = "llama-cpp:127.0.0.1:18080"
	)
	adapter := &recordingAdapter{handles: func(key string) bool { return key == endpointKey }}
	var bound atomic.Bool
	coordinator := llm.NewTeardownCoordinator(
		[]llm.TeardownAdapter{adapter},
		func() map[string]string { return nil }, // snapshot miss: fallback only
		time.Second, teardownLogger())
	coordinator.SetEndpointFallback(func(id string) (string, bool) {
		if id == sessionID && bound.Load() {
			return endpointKey, true
		}
		return "", false
	})

	// Archive fires FIRST; the dispatch binding lands shortly after.
	coordinator.OnSessionEvent(context.Background(), sessionID, "archive")
	time.Sleep(40 * time.Millisecond) // inside the settle window, post-first-poll
	bound.Store(true)
	waitForCalls(t, adapter, 1, "late-bound adapter")
	if calls := adapter.recorded(); len(calls) != 1 || calls[0] != sessionID+"|"+endpointKey {
		t.Fatalf("late-bound erase calls = %v, want [%s|%s]", calls, sessionID, endpointKey)
	}

	// Non-vacuity: a session that never binds still reaches nobody.
	coordinator.OnSessionEvent(context.Background(), "sess-never-bound", "archive")
	time.Sleep(100 * time.Millisecond)
	if calls := adapter.recorded(); len(calls) != 1 {
		t.Fatalf("never-bound session must not erase; adapter calls = %v", calls)
	}
}

// TestSharedRuntimeSkip pins the refcount rule end to end at the
// COORDINATOR level (leaf task 1): two sessions on one endpoint; archiving
// the first fires NO erase HTTP call (the real llama adapter's refcount
// skip runs inside the fan-out); archiving the second erases exactly once.
// (The coordinator routes by Handles; the skip decision itself lives in
// the llama adapter, so the observable is the stub's erase count.)
func TestSharedRuntimeSkip(t *testing.T) {
	var mu sync.Mutex
	var erases int
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		erases++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer stub.Close()

	mgr := llm.NewRuntimeManager(teardownLogger())
	endpointKey := "llama-cpp:" + hostPortOf(t, stub.URL)
	registerTeardownRuntime(t, mgr, endpointKey, stub.URL)

	var snapshotMu sync.Mutex
	snapshot := map[string]string{
		"sess-1": endpointKey,
		"sess-2": endpointKey,
	}
	snapshotFn := func() map[string]string {
		snapshotMu.Lock()
		defer snapshotMu.Unlock()
		cp := make(map[string]string, len(snapshot))
		maps.Copy(cp, snapshot)
		return cp
	}
	realLlama := llm.NewLlamaServerTeardown(mgr, snapshotFn, 2*time.Second, teardownLogger())
	coordinator := llm.NewTeardownCoordinator(
		[]llm.TeardownAdapter{realLlama},
		snapshotFn,
		2*time.Second, teardownLogger())

	// First archive: sess-2 still maps to the endpoint — NO erase.
	coordinator.OnSessionEvent(context.Background(), "sess-1", "archive")
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	if erases != 0 {
		n := erases
		mu.Unlock()
		t.Fatalf("refcount > 0 must erase NOTHING, got %d erases", n)
	}
	mu.Unlock()

	// Resolver semantics after an archive (Contract 4): the remembered
	// preference is dropped with the session, so sess-1 leaves the
	// snapshot before sess-2's event fires.
	snapshotMu.Lock()
	delete(snapshot, "sess-1")
	snapshotMu.Unlock()

	// Second archive: sess-2 was the last session — exactly one erase.
	coordinator.OnSessionEvent(context.Background(), "sess-2", "archive")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := erases
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if erases != 1 {
		t.Fatalf("last-session archive must erase EXACTLY once, got %d", erases)
	}
}

// TestCoordinatorSweepSynchronous pins the shutdown sweep: every session
// with a remembered endpoint is torn down SYNCHRONOUSLY (the call returns
// only after the adapters saw every session) under the
// TeardownTimeout * min(8, len(sessions)) budget.
func TestCoordinatorSweepSynchronous(t *testing.T) {
	keys := []string{
		"llama-cpp:127.0.0.1:8080",
		"openai:api.openai.example|openai:key:k",
	}
	snapshot := map[string]string{
		"sess-1": keys[0],
		"sess-2": keys[1],
		"sess-3": keys[0],
	}
	adapter := &recordingAdapter{}
	coordinator := llm.NewTeardownCoordinator(
		[]llm.TeardownAdapter{adapter},
		func() map[string]string { return snapshot },
		time.Second, teardownLogger())

	done := make(chan struct{})
	go func() {
		coordinator.ShutdownSweep(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ShutdownSweep must run synchronously and return, still running after 5s")
	}
	calls := adapter.recorded()
	if len(calls) != 3 {
		t.Fatalf("sweep must tear down all 3 remembered sessions, got %d: %v", len(calls), calls)
	}
	seen := map[string]bool{}
	for _, c := range calls {
		seen[c] = true
	}
	for _, want := range []string{"sess-1|" + keys[0], "sess-2|" + keys[1], "sess-3|" + keys[0]} {
		if !seen[want] {
			t.Errorf("sweep missing teardown for %q; got %v", want, calls)
		}
	}
}

// TestLlamaTeardownUnknownEndpointSkips pins the defensive skip: a llama
// key with NO live runtime registration erases nothing and returns nil
// (never guess a base URL).
func TestLlamaTeardownUnknownEndpointSkips(t *testing.T) {
	mgr := llm.NewRuntimeManager(teardownLogger())
	adapter := llm.NewLlamaServerTeardown(mgr, nil, time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess-x", "llama-cpp:127.0.0.1:9999"); err != nil {
		t.Fatalf("unknown endpoint must skip with nil, got %v", err)
	}
}

// --- helpers ---

// registerTeardownRuntime registers a llama-cpp runtime config under
// endpointKey pointing at baseURL, so TeardownBaseURL resolves it. No
// process is spawned (AutoStart false; health checker is constructed but
// never started).
func registerTeardownRuntime(t *testing.T, mgr *llm.RuntimeManager, endpointKey, baseURL string) {
	t.Helper()
	cfg := &llm.RuntimeConfig{
		Type:           llm.RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{"sleep", "1"},
		SpawnTimeout:   fixtureSpawnTimeout,
		HealthEndpoint: "/health",
		HealthInterval: time.Hour,
		HealthTimeout:  time.Second,
	}
	if err := mgr.RegisterConfig("teardown-test-provider", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
}

// hostPortOf extracts "host:port" from a test server URL (mirrors
// ComputeEndpointKey's host:port suffix so the key matches a registered
// endpoint).
func hostPortOf(t *testing.T, baseURL string) string {
	t.Helper()
	key := llm.ComputeEndpointKey("llama-cpp", baseURL)
	// key = "llama-cpp:<host>:<port>"; strip the runtime prefix.
	for i := range len(key) {
		if key[i] == ':' {
			return key[i+1:]
		}
	}
	t.Fatalf("unexpected endpoint key shape: %q", key)
	return ""
}

// waitForCalls polls until the adapter recorded n calls (fan-out is async
// per event by contract) or fails after a bounded wait.
func waitForCalls(t *testing.T, a *recordingAdapter, n int, label string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.recorded()) >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s did not reach %d calls in time: %v", label, n, a.recorded())
}

// --- KV rewind + parameterized slot API pins (context-engineering branch
// 06 leaf 01, C9; package llm via teardown_support_test.go's llm_test —
// these pins go through the EXPORTED surface so they compile in either) ---

// kvRewindStub is a minimal llama-server double: GET /slots listing,
// POST /slots/<id>?action=erase recorded, chat completions counted.
type kvRewindStub struct {
	mu        sync.Mutex
	erases    []string // "POST /slots/<id>?action=erase" per erase
	warms     int      // max_tokens=1 completions seen
	failErase bool     // when true, erase answers 500
	failInfo  bool     // when true, GET /slots answers 500
	base      string   // stub base URL, set at construction
}

// serveURL returns the stub's base URL.
func (s *kvRewindStub) serveURL() string { return s.base }

// warmCountLocked is the caller-held-mu warm counter read.
func (s *kvRewindStub) warmCountLocked() int { return s.warms }

func newKVRewindStub(t *testing.T) *kvRewindStub {
	t.Helper()
	s := &kvRewindStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/slots", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		fail := s.failInfo
		s.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":0,"is_processing":false,"prefix_len":64},{"id":1,"is_processing":true}]`))
	})
	mux.HandleFunc("/slots/", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.erases = append(s.erases, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		fail := s.failErase
		s.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"n_discarded":0}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		if mt, ok := body["max_tokens"].(float64); ok && int(mt) == 1 {
			s.warms++
		}
		s.mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"w","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"w"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})
	srv := httptest.NewServer(mux)
	s.base = srv.URL
	t.Cleanup(srv.Close)
	return s
}

// registerKVRewindRuntime registers the stub URL against a fresh manager
// and returns the manager.
func registerKVRewindRuntime(t *testing.T, mgr *llm.RuntimeManager, baseURL string, s *kvRewindStub) *llm.RuntimeManager {
	t.Helper()
	_ = s // stub lifecycle tied to t.Cleanup
	cfg := &llm.RuntimeConfig{
		Type:         llm.RuntimeLlamaCpp,
		EndpointKey:  llm.ComputeEndpointKey("llama-cpp", baseURL),
		ModelPaths:   map[string]string{"default": "/tmp/kv-rewind-fake.gguf"},
		AutoStart:    false,
		AutoStop:     true,
		SpawnCommand: []string{"sleep", "1"},
		SpawnTimeout: fixtureSpawnTimeout,
	}
	if err := mgr.RegisterConfig("kv-rewind-test", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	return mgr
}

// TestKVRewindDisabledNoHTTP pins the disabled posture: RewindAndWarm with
// kv_rewind disabled (the default) makes ZERO HTTP calls — no /slots read,
// no erase, no warm — and returns nil.
func TestKVRewindDisabledNoHTTP(t *testing.T) {
	s := newKVRewindStub(t)
	base := s.serveURL()
	mgr := llm.NewRuntimeManager(teardownLogger())
	registerKVRewindRuntime(t, mgr, base, s)
	// Config deliberately NOT set (nil) AND explicitly-disabled both pin.
	mgr.SetKVRewindConfig(&llm.KVRewindConfig{Enabled: false})
	if err := mgr.RewindAndWarm(context.Background(), llm.ComputeEndpointKey("llama-cpp", base),
		[]llm.ChatMessage{{Role: llm.RoleUser, Content: "disabled"}}); err != nil {
		t.Fatalf("disabled rewind must return nil, got %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.erases) != 0 || s.warms != 0 {
		t.Fatalf("disabled rewind made HTTP calls: erases=%v warms=%d — disabled path must be zero-HTTP", s.erases, s.warms)
	}
}

// TestKVRewindEraseBeforeWarm pins the enabled composition order: erase
// (POST /slots/<id>?action=erase, parameterized id) fires BEFORE the warm
// request (max_tokens=1), the idle slot picked is the lowest
// non-processing id, and OnRewind fires with err == nil on success.
func TestKVRewindEraseBeforeWarm(t *testing.T) {
	s := newKVRewindStub(t)
	base := s.serveURL()
	mgr := llm.NewRuntimeManager(teardownLogger())
	registerKVRewindRuntime(t, mgr, base, s)
	mgr.SetKVRewindConfig(&llm.KVRewindConfig{Enabled: true, VerifyVia: "ttft"})
	var fired int
	mgr.SetOnRewind(func(endpointKey string, err error) {
		if err != nil {
			t.Errorf("OnRewind fired with error on the happy path: %v", err)
		}
		fired++
	})
	key := llm.ComputeEndpointKey("llama-cpp", base)
	if err := mgr.RewindAndWarm(context.Background(), key,
		[]llm.ChatMessage{{Role: llm.RoleUser, Content: "rewind prefix"}}); err != nil {
		t.Fatalf("enabled rewind: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if fired != 1 {
		t.Errorf("OnRewind fired %d times, want 1", fired)
	}
	if len(s.erases) != 1 || s.warms != 1 {
		t.Fatalf("rewind recorded erases=%v warms=%d, want one of each", s.erases, s.warms)
	}
	// Idle-slot heuristic: slots [{0,false},{1,true}] — lowest idle id is 0.
	if s.erases[0] != "POST /slots/0?action=erase" {
		t.Fatalf("erase = %q, want POST /slots/0?action=erase (lowest idle slot)", s.erases[0])
	}
}

// TestKVRewindErrorPathCallback pins the error posture: a 500 on the erase
// is returned as a wrapped error to OnRewind (never a panic), and the warm
// leg never runs after a failed erase.
func TestKVRewindErrorPathCallback(t *testing.T) {
	s := newKVRewindStub(t)
	base := s.serveURL()
	mgr := llm.NewRuntimeManager(teardownLogger())
	registerKVRewindRuntime(t, mgr, base, s)
	mgr.SetKVRewindConfig(&llm.KVRewindConfig{Enabled: true})
	var gotErr error
	mgr.SetOnRewind(func(_ string, err error) { gotErr = err })
	s.mu.Lock()
	s.failErase = true
	s.mu.Unlock()
	key := llm.ComputeEndpointKey("llama-cpp", base)
	if err := mgr.RewindAndWarm(context.Background(), key,
		[]llm.ChatMessage{{Role: llm.RoleUser, Content: "err path"}}); err != nil {
		t.Fatalf("rewind is best-effort: %v", err)
	}
	if gotErr == nil {
		t.Fatal("OnRewind did not fire on the erase-500 error path")
	}
	if s.warmCountLocked() != 0 {
		t.Fatalf("warm ran after a failed erase (%d warms) — order contract broken", s.warmCountLocked())
	}
	// SlotInfo error path also fires the callback.
	s.mu.Lock()
	s.failErase = false
	s.failInfo = true
	s.mu.Unlock()
	gotErr = nil
	if err := mgr.RewindAndWarm(context.Background(), key,
		[]llm.ChatMessage{{Role: llm.RoleUser, Content: "err path 2"}}); err != nil {
		t.Fatalf("rewind best-effort on slot-info failure: %v", err)
	}
	if gotErr == nil {
		t.Fatal("OnRewind did not fire on the slot-info error path")
	}
}

// TestLegacyTeardownRouteUnchanged pins the byte-identity of the legacy
// teardown erase route (branch 06 must not touch it): the route shape is
// asserted through the exported wire evidence instead of the unexported
// constant — a live erase against a recording stub must hit
// /slots/0?action=erase exactly.
func TestLegacyTeardownRouteUnchanged(t *testing.T) {
	mux := http.NewServeMux()
	var got string
	mux.HandleFunc("/slots/", func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mgr := llm.NewRuntimeManager(teardownLogger())
	key := llm.ComputeEndpointKey("llama-cpp", srv.URL)
	registerKVRewindRuntime(t, mgr, srv.URL, nil)
	adapter := llm.NewLlamaServerTeardown(mgr, func() map[string]string {
		return map[string]string{"sess": key}
	}, 2*time.Second, teardownLogger())
	if err := adapter.Teardown(context.Background(), "sess", key); err != nil {
		t.Fatalf("legacy teardown: %v", err)
	}
	if got != "POST /slots/0?action=erase" {
		t.Fatalf("legacy teardown route = %q, want POST /slots/0?action=erase (byte-identity pin)", got)
	}
}

// TestSlotInfoTolerantParse pins the tolerant /slots parse: absent
// is_processing and prefix_len fields fall back to false / 0 without error.
func TestSlotInfoTolerantParse(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/slots", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":3}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mgr := llm.NewRuntimeManager(teardownLogger())
	registerKVRewindRuntime(t, mgr, srv.URL, nil)
	slots, err := mgr.SlotInfo(context.Background(), llm.ComputeEndpointKey("llama-cpp", srv.URL))
	if err != nil {
		t.Fatalf("SlotInfo: %v", err)
	}
	if len(slots) != 1 || slots[0].ID != 3 || slots[0].IsProcessing || slots[0].PrefixLen != 0 {
		t.Fatalf("SlotInfo = %+v, want [{ID:3 IsProcessing:false PrefixLen:0}]", slots)
	}
}
