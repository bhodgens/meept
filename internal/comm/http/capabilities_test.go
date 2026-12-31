package http

// Tests for GET /api/v1/capabilities (capabilities.go).
//
// The load-bearing pin is TestCapabilitiesIDServedSetEqualsFlutterDirectory:
// it parses kToolEntries out of the Flutter tools directory and fails when the
// served id list and the GUI's list diverge. That is the cross-language
// contract mechanism this repo already uses for GUI parity (see
// internal/tui/parity_test.go and internal/tui/theme_registry_guard_test.go):
// Go has no Dart runner, so the Go test reads the Dart source and compares.
//
// The other tests pin the parts the endpoint promises:
//   - wire shape (id / state / reason / checked_at, state vocabulary),
//   - honest derivation (every "real signal" path, the `unknown` state for
//     unreadable config and for tools with no probe),
//   - the TTL cache (a hit does not re-probe; expiry re-probes off-path),
//   - single-flight (a concurrent burst costs exactly one pass),
//   - failure containment (a panicking probe cannot wedge the gate; a slow
//     probe cannot slow a request that has a last-good answer to serve).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/services"
)

// curlCapabilities runs the handler once and decodes the wire body.
func curlCapabilities(t *testing.T, srv *Server) []map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/capabilities", http.NoBody)
	w := httptest.NewRecorder()
	srv.handleCapabilities(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("capabilities: HTTP %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var body struct {
		Capabilities []map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode capabilities body: %v (body %s)", err, w.Body.String())
	}
	return body.Capabilities
}

// rowFor finds one served row by id.
func rowFor(t *testing.T, rows []map[string]any, id string) map[string]any {
	t.Helper()
	for _, row := range rows {
		if row["id"] == id {
			return row
		}
	}
	t.Fatalf("capabilities response has no row for %q (rows %v)", id, rowIDs(rows))
	return nil
}

func rowIDs(rows []map[string]any) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// staticProber answers fixed results and counts passes.
type staticProber struct {
	calls   atomic.Int64
	results map[string]capabilityResult
}

func (p *staticProber) probe(context.Context) map[string]capabilityResult {
	p.calls.Add(1)
	return p.results
}

// gatedProber blocks the first (and only) pass until gate is closed, so a
// concurrent burst has a window in which it must queue for that one pass.
type gatedProber struct {
	calls atomic.Int64
	gate  chan struct{}
}

func (p *gatedProber) probe(context.Context) map[string]capabilityResult {
	p.calls.Add(1)
	<-p.gate
	return nil
}

// TestCapabilitiesShapeAndStateVocabulary pins the wire contract the Flutter
// client parses: one row per directory id in directory order, exactly the four
// keys, and a state from the three-word vocabulary.
func TestCapabilitiesShapeAndStateVocabulary(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	srv.capProber = &staticProber{results: map[string]capabilityResult{
		"calendar": {State: capabilityNeedsConfig, Reason: "calendar service not available"},
		"users":    {State: capabilityOff, Reason: "multiuser.enabled = false"},
	}}

	rows := curlCapabilities(t, srv)
	if got, want := rowIDs(rows), capabilityToolIDs; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("served id order = %v, want directory order %v", got, want)
	}

	for _, row := range rows {
		for _, key := range []string{"id", "state", "reason", "checked_at"} {
			if _, ok := row[key]; !ok {
				t.Fatalf("row %v missing key %q", row, key)
			}
		}
		if len(row) != 4 {
			t.Fatalf("row %v carries extra keys; the wire shape is exactly id/state/reason/checked_at", row)
		}
		state, _ := row["state"].(string)
		switch state {
		case capabilityReady, capabilityNeedsConfig, capabilityOff, capabilityUnknown:
		default:
			t.Fatalf("row %v has state %q outside ready|needs_config|off|unknown", row, state)
		}
		at, _ := row["checked_at"].(string)
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
			t.Fatalf("row %v checked_at %q is not RFC3339: %v", row, at, err)
		}
	}

	if got := rowFor(t, rows, "calendar")["state"]; got != capabilityNeedsConfig {
		t.Errorf("calendar state = %v, want %q (from the scripted prober)", got, capabilityNeedsConfig)
	}
	if got := rowFor(t, rows, "users")["state"]; got != capabilityOff {
		t.Errorf("users state = %v, want %q", got, capabilityOff)
	}
}

// TestCapabilitiesIDServedSetEqualsFlutterDirectory is the cross-language pin:
// the daemon's served id set must equal kToolEntries in the Flutter tools
// directory, in the same order. Add a tool to the GUI directory and this test
// is RED until the daemon serves it.
func TestCapabilitiesIDServedSetEqualsFlutterDirectory(t *testing.T) {
	ids := flutterToolEntryIDs(t)

	if len(ids) == 0 {
		t.Fatal("parsed zero ids from kToolEntries — the parser or the Dart file moved")
	}
	if got, want := strings.Join(capabilityToolIDs, ","), strings.Join(ids, ","); got != want {
		t.Fatalf("capabilityToolIDs drift from kToolEntries:\n  daemon:  %s\n  flutter: %s\n"+
			"the served id set MUST be the GUI directory list (capabilities.go)", got, want)
	}

	seen := map[string]bool{}
	for _, id := range capabilityToolIDs {
		if seen[id] {
			t.Errorf("capabilityToolIDs lists %q twice", id)
		}
		seen[id] = true
	}
}

// flutterToolEntryIDs parses the `id: '...'` lines inside the kToolEntries
// list literal in ui/flutter_ui/lib/features/home/tools_dropdown.dart.
func flutterToolEntryIDs(t *testing.T) []string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "ui", "flutter_ui", "lib", "features", "home", "tools_dropdown.dart")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read Flutter tools directory %s: %v", path, err)
	}
	src := string(data)
	const start = "const List<ToolEntry> kToolEntries = ["
	begin := strings.Index(src, start)
	if begin < 0 {
		t.Fatalf("%s has no `%s` declaration", path, start)
	}
	rest := src[begin+len(start):]
	end := strings.Index(rest, "\n];")
	if end < 0 {
		t.Fatalf("kToolEntries list literal in %s is unterminated", path)
	}
	block := rest[:end]

	idLine := regexp.MustCompile(`(?m)^\s+id: '([a-z0-9_-]+)',$`)
	var ids []string
	for _, m := range idLine.FindAllStringSubmatch(block, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// TestCapabilityDefaultProbesCoverServedIDs keeps the probe map and the served
// id set honest with each other: a probe may only answer ids the daemon
// serves, and the config-derived probes (including voice.local.enabled) must
// answer their ids instead of leaving them to the unknown fallback.
func TestCapabilityDefaultProbesCoverServedIDs(t *testing.T) {
	p := &serverProber{
		services:   &services.ServiceRegistry{},
		readConfig: func() (string, error) { return "", nil },
		dialTCP:    func(context.Context, string) error { return nil },
	}
	results := p.probe(context.Background())

	served := map[string]bool{}
	for _, id := range capabilityToolIDs {
		served[id] = true
	}
	for id := range results {
		if !served[id] {
			t.Errorf("default prober answers %q, which the daemon does not serve", id)
		}
	}
	// Empty config: the local voice leg is opt-in and off by default, so the
	// probe reports needs_config instead of leaving voice permanently unknown.
	voice, ok := results["voice"]
	if !ok {
		t.Fatal("voice has no daemon-side probe; expected a voice.local.enabled probe")
	}
	if voice.State != capabilityNeedsConfig {
		t.Errorf("voice state = %q, want %q with voice.local.enabled absent", voice.State, capabilityNeedsConfig)
	}
	if voice.Reason != "voice.local.enabled = false" {
		t.Errorf("voice reason = %q, want voice.local.enabled = false", voice.Reason)
	}
	if len(results) == 0 {
		t.Fatal("default prober answered nothing — the probes stopped running")
	}
}

// TestCapabilityVoiceProbeReadsConfig pins the voice row against the live
// config: [voice.local].enabled true -> ready, false -> needs_config, and an
// unreadable document -> unknown (like users and kanban).
func TestCapabilityVoiceProbeReadsConfig(t *testing.T) {
	cases := []struct {
		name     string
		config   string
		readErr  error
		want     string
		wantText string
	}{
		{"enabled", `{"voice":{"local":{"enabled":true}}}`, nil, capabilityReady, "voice.local.enabled = true"},
		{"disabled", `{"voice":{"local":{"enabled":false}}}`, nil, capabilityNeedsConfig, "voice.local.enabled = false"},
		{"absent", `{}`, nil, capabilityNeedsConfig, "voice.local.enabled = false"},
		{"unreadable", "", errors.New("boom"), capabilityUnknown, "unknown: main config unreadable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &serverProber{
				services:   &services.ServiceRegistry{},
				readConfig: func() (string, error) { return tc.config, tc.readErr },
				dialTCP:    func(context.Context, string) error { return nil },
			}
			results := p.probe(context.Background())
			voice, ok := results["voice"]
			if !ok {
				t.Fatal("voice row missing from probe results")
			}
			if voice.State != tc.want {
				t.Errorf("voice state = %q, want %q", voice.State, tc.want)
			}
			if !strings.Contains(voice.Reason, tc.wantText) {
				t.Errorf("voice reason = %q, want it to contain %q", voice.Reason, tc.wantText)
			}
		})
	}
}

// TestCapabilitiesUnknownStateForUnprobedTools pins the honesty rule: a tool
// with no probe is served `unknown` with an explicit reason, never a confident
// `ready` and never an invented `needs_config`.
func TestCapabilitiesUnknownStateForUnprobedTools(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	srv.capProber = &staticProber{results: map[string]capabilityResult{
		"memory": {State: capabilityReady, Reason: "memory service available"},
	}}

	rows := curlCapabilities(t, srv)
	for _, id := range []string{"voice", "metrics", "kanban", "users"} {
		row := rowFor(t, rows, id)
		if row["state"] != capabilityUnknown {
			t.Errorf("%s with no probe = %v, want %q (never ready by omission)", id, row["state"], capabilityUnknown)
		}
		if row["reason"] != capabilityUnknownReason {
			t.Errorf("%s reason = %v, want %q", id, row["reason"], capabilityUnknownReason)
		}
	}
	if got := rowFor(t, rows, "memory")["reason"]; got != "memory service available" {
		t.Errorf("memory reason = %v, want the prober's answer", got)
	}
}

// TestCapabilitiesCacheTTLHitDoesNotReprobe pins the TTL: a second request
// inside the window is a cache hit (one pass), and the request after expiry
// serves last-good while ONE background pass refreshes the snapshot.
func TestCapabilitiesCacheTTLHitDoesNotReprobe(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	prober := &staticProber{}
	srv.capProber = prober
	srv.capTestTTL = 40 * time.Millisecond

	_ = curlCapabilities(t, srv)
	_ = curlCapabilities(t, srv)
	if got := prober.calls.Load(); got != 1 {
		t.Fatalf("probe passes inside the TTL = %d, want 1 (a cache hit must not re-probe)", got)
	}

	time.Sleep(60 * time.Millisecond)
	_ = curlCapabilities(t, srv)
	// The refresh runs in the background now, so wait for it rather than
	// assuming it finished inside the request.
	if !waitForCalls(prober, 2, 2*time.Second) {
		t.Fatalf("probe passes after TTL expiry = %d, want 2 (the stale read must "+
			"trigger exactly one background pass)", prober.calls.Load())
	}
	if got := prober.calls.Load(); got != 2 {
		t.Fatalf("probe passes after TTL expiry = %d, want 2 (one refresh, not a stampede)", got)
	}
}

// TestCapabilitiesCheckedAtTracksThePass pins checked_at honesty: it is the
// time the PASS ran, so a cached or last-good answer is visibly older than the
// request that served it (staleness is visible, not disguised as now).
func TestCapabilitiesCheckedAtTracksThePass(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	prober := &staticProber{results: map[string]capabilityResult{
		"memory": {State: capabilityReady, Reason: "memory service available"},
	}}
	srv.capProber = prober
	srv.capTestTTL = 60 * time.Millisecond

	first := checkedAtOf(t, curlCapabilities(t, srv), "memory")
	time.Sleep(25 * time.Millisecond)
	// Inside the TTL: the same answer, so the same checked_at.
	if got := checkedAtOf(t, curlCapabilities(t, srv), "memory"); !got.Equal(first) {
		t.Fatalf("cached row checked_at = %s, want the pass time %s (a cache hit must not restamp)", got, first)
	}

	// After expiry a fresh pass runs; its checked_at moves forward.
	time.Sleep(70 * time.Millisecond) // past the 60ms TTL
	mustFetch(t, srv)                 // the stale read kicks the refresh
	if !waitForCalls(prober, 2, 2*time.Second) {
		t.Fatal("no second probe pass ran after the TTL expired")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := checkedAtOf(t, curlCapabilities(t, srv), "memory"); got.After(first) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("checked_at never advanced past %s after a refresh (staleness is invisible)", first)
}

// panicOnceProber panics on its first pass and answers normally afterwards —
// the shape of a probe that died on a nil dereference.
type panicOnceProber struct {
	calls   atomic.Int64
	results map[string]capabilityResult
}

func (p *panicOnceProber) probe(context.Context) map[string]capabilityResult {
	if p.calls.Add(1) == 1 {
		panic("probe exploded")
	}
	return p.results
}

// slowProber answers instantly until block is set, then blocks on gate (or on
// the pass deadline) — the shape of a probe stuck on I/O.
type slowProber struct {
	calls   atomic.Int64
	block   atomic.Bool
	gate    chan struct{}
	results map[string]capabilityResult
}

func (p *slowProber) probe(ctx context.Context) map[string]capabilityResult {
	p.calls.Add(1)
	if p.block.Load() {
		select {
		case <-p.gate:
		case <-ctx.Done():
		}
	}
	return p.results
}

// fetchCapabilities runs the handler without touching testing.T, so it is safe
// from a watchdog goroutine.
func fetchCapabilities(srv *Server) ([]map[string]any, error) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/capabilities", http.NoBody)
	w := httptest.NewRecorder()
	srv.handleCapabilities(w, req)
	if w.Code != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", w.Code)
	}
	var body struct {
		Capabilities []map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		return nil, err
	}
	return body.Capabilities, nil
}

// stateOf reads one row's state out of a decoded body.
func stateOf(rows []map[string]any, id string) string {
	for _, row := range rows {
		if row["id"] == id {
			state, _ := row["state"].(string)
			return state
		}
	}
	return ""
}

// waitForCalls polls until the prober has run want passes (or the deadline
// passes).
func waitForCalls(p *staticProber, want int64, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if p.calls.Load() >= want {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return p.calls.Load() >= want
}

// checkedAtOf parses one row's checked_at.
func checkedAtOf(t *testing.T, rows []map[string]any, id string) time.Time {
	t.Helper()
	row := rowFor(t, rows, id)
	at, _ := row["checked_at"].(string)
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		t.Fatalf("%s checked_at %q is not RFC3339: %v", id, at, err)
	}
	return parsed
}

// TestCapabilitiesPanickingProbeDoesNotWedge is the single-flight safety pin:
// a pass that panics must (a) answer `unknown` instead of killing the request,
// and (b) release the gate, so the NEXT request re-probes and recovers. Before
// the recover was added, capInflight was never cleared: every later request
// blocked on the wait channel forever.
func TestCapabilitiesPanickingProbeDoesNotWedge(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	prober := &panicOnceProber{results: map[string]capabilityResult{
		"memory": {State: capabilityReady, Reason: "memory service available"},
	}}
	srv.capProber = prober
	srv.capTestTTL = 15 * time.Millisecond

	rows := curlCapabilities(t, srv) // must not panic out of the handler
	for _, row := range rows {
		if row["state"] != capabilityUnknown {
			t.Fatalf("after a panicking probe, row %v state = %v, want %q", row["id"], row["state"], capabilityUnknown)
		}
		reason, _ := row["reason"].(string)
		if !strings.Contains(reason, "unknown: capability probe panicked") {
			t.Fatalf("after a panicking probe, reason = %q, want the panic named", reason)
		}
	}
	if got := prober.calls.Load(); got != 1 {
		t.Fatalf("probe passes = %d, want 1", got)
	}

	// The gate must be free: a later request has to make progress (bounded, so
	// a wedged gate fails the test instead of hanging the suite).
	recovered := make(chan bool, 1)
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			rows, err := fetchCapabilities(srv)
			if err != nil {
				recovered <- false
				return
			}
			if stateOf(rows, "memory") == capabilityReady {
				recovered <- true
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		recovered <- false
	}()
	select {
	case ok := <-recovered:
		if !ok {
			t.Fatal("the endpoint never recovered after a panicking probe: the single-flight gate stayed closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a request blocked forever after a panicking probe (single-flight wedged)")
	}
	if got := prober.calls.Load(); got < 2 {
		t.Fatalf("probe passes = %d, want >= 2 (the panic must not be cached for the daemon's lifetime)", got)
	}
}

// TestCapabilitiesSlowProbeDoesNotBlockReaders pins the off-path refresh: once
// a snapshot exists, a request is answered from it even while a probe is stuck
// (bounded well below capabilityProbeTimeout). Before, the pass ran on the
// request path, so one stuck dial delayed every GUI open.
func TestCapabilitiesSlowProbeDoesNotBlockReaders(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	prober := &slowProber{
		gate: make(chan struct{}),
		results: map[string]capabilityResult{
			"memory": {State: capabilityReady, Reason: "memory service available"},
		},
	}
	srv.capProber = prober
	srv.capTestTTL = 15 * time.Millisecond

	// Prime the cache with the fast pass.
	if got := stateOf(mustFetch(t, srv), "memory"); got != capabilityReady {
		t.Fatalf("primed memory state = %q, want %q", got, capabilityReady)
	}

	// From here every pass hangs until gate closes.
	prober.block.Store(true)
	time.Sleep(25 * time.Millisecond) // let the TTL expire

	const readerBound = 500 * time.Millisecond
	for i := range 3 {
		start := time.Now()
		rows, err := fetchCapabilities(srv)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("stale-serving request %d failed: %v", i, err)
		}
		if elapsed > readerBound {
			t.Fatalf("request %d took %s with a stuck probe; a last-good answer must not wait on a probe (bound %s)",
				i, elapsed, readerBound)
		}
		if got := stateOf(rows, "memory"); got != capabilityReady {
			t.Fatalf("request %d served memory = %q, want the last-known %q", i, got, capabilityReady)
		}
	}

	close(prober.gate) // release the stuck pass so it does not outlive the test
}

// mustFetch fails the test on any handler error.
func mustFetch(t *testing.T, srv *Server) []map[string]any {
	t.Helper()
	rows, err := fetchCapabilities(srv)
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	return rows
}

// TestCapabilitiesSingleFlightUnderConcurrentRequests pins the burst guard: N
// concurrent requests while the first pass is still running must queue behind
// it and share its snapshot (one probe pass, N successful responses).
func TestCapabilitiesSingleFlightUnderConcurrentRequests(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
	prober := &gatedProber{gate: make(chan struct{})}
	srv.capProber = prober
	srv.capTestTTL = time.Minute

	const burst = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make([][]map[string]any, burst)
	wg.Add(burst)
	for i := range burst {
		go func(i int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodGet, "/api/v1/capabilities", http.NoBody)
			w := httptest.NewRecorder()
			srv.handleCapabilities(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("burst request %d: HTTP %d, want 200", i, w.Code)
				return
			}
			var body struct {
				Capabilities []map[string]any `json:"capabilities"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Errorf("burst request %d: decode: %v", i, err)
				return
			}
			results[i] = body.Capabilities
		}(i)
	}
	close(start)

	// Wait for the leader to be inside its pass, then let it finish.
	deadline := time.Now().Add(5 * time.Second)
	for prober.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if prober.calls.Load() != 1 {
		t.Fatalf("probe passes during the burst = %d, want 1 single-flight pass", prober.calls.Load())
	}
	close(prober.gate)
	wg.Wait()

	if got := prober.calls.Load(); got != 1 {
		t.Fatalf("probe passes after the burst = %d, want 1 (single-flight fan-out)", got)
	}
	for i, rows := range results {
		if len(rows) != len(capabilityToolIDs) {
			t.Fatalf("burst response %d carried %d rows, want %d", i, len(rows), len(capabilityToolIDs))
		}
	}
}

// capabilityTestProber builds a prober whose config document and dial are
// scripted, so every derivation is tested without touching the host.
func capabilityTestProber(t *testing.T, reg *services.ServiceRegistry, metrics MetricsService, config string, configErr error, dialErr error, dialed *[]string) *serverProber {
	t.Helper()
	return &serverProber{
		services: reg,
		metrics:  metrics,
		readConfig: func() (string, error) {
			if configErr != nil {
				return "", configErr
			}
			return config, nil
		},
		dialTCP: func(_ context.Context, addr string) error {
			if dialed != nil {
				*dialed = append(*dialed, addr)
			}
			return dialErr
		},
	}
}

// TestCapabilityStatesFromRealSignals table-drives every derivation: service
// presence, kanban enablement + reachability, and multiuser.enabled.
func TestCapabilityStatesFromRealSignals(t *testing.T) {
	full := &services.ServiceRegistry{
		Memory:     &services.MemoryService{},
		Search:     &services.SearchService{},
		Reflection: &services.ReflectionService{},
		Prompt:     &services.PromptService{},
		Skills:     &services.SkillsService{},
		Calendar:   &services.CalendarService{},
	}
	var noMetrics MetricsService

	tests := []struct {
		name         string
		reg          *services.ServiceRegistry
		metrics      MetricsService
		config       string
		configErr    error
		dialErr      error
		wantID       string
		wantState    string
		wantReason   string // substring
		wantNoDial   bool
		wantDialAddr string
	}{
		{
			name:       "no service registry: every service-backed tool needs config",
			reg:        nil,
			wantID:     "memory",
			wantState:  capabilityNeedsConfig,
			wantReason: "memory service not available",
		},
		{
			name:       "service present: ready",
			reg:        full,
			metrics:    &mockMetricsService{},
			wantID:     "calendar",
			wantState:  capabilityReady,
			wantReason: "calendar service available",
		},
		{
			name:       "metrics service absent: needs config",
			reg:        full,
			metrics:    noMetrics,
			wantID:     "metrics",
			wantState:  capabilityNeedsConfig,
			wantReason: "metrics service not available",
		},
		{
			name:       "multiuser enabled: users ready",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     `{"multiuser":{"enabled":true},"kanban":{"enabled":false}}`,
			wantID:     "users",
			wantState:  capabilityReady,
			wantReason: "multiuser.enabled = true",
			wantNoDial: true,
		},
		{
			name:       "multiuser default false: users off",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     `{"kanban":{"enabled":false}}`,
			wantID:     "users",
			wantState:  capabilityOff,
			wantReason: "multiuser.enabled = false",
			wantNoDial: true,
		},
		{
			name:       "kanban switched off: needs config, no dial",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     `{"kanban":{"enabled":false}}`,
			wantID:     "kanban",
			wantState:  capabilityNeedsConfig,
			wantReason: "kanban is switched off (kanban.enabled = false)",
			wantNoDial: true,
		},
		{
			name:       "kanban sidecar switched off: needs config, no dial",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     `{"kanban":{"sidecar_enabled":false}}`,
			wantID:     "kanban",
			wantState:  capabilityNeedsConfig,
			wantReason: "kanban sidecar is switched off (kanban.sidecar_enabled = false)",
			wantNoDial: true,
		},
		{
			name:         "sidecar reachable: ready, default bind dialled on loopback",
			reg:          full,
			metrics:      &mockMetricsService{},
			config:       `{"kanban":{"enabled":true,"sidecar_enabled":true}}`,
			wantID:       "kanban",
			wantState:    capabilityReady,
			wantReason:   "kanban sidecar reachable",
			wantDialAddr: "127.0.0.1:8790",
		},
		{
			name:         "wildcard bind dials loopback",
			reg:          full,
			metrics:      &mockMetricsService{},
			config:       `{"kanban":{"sidecar_bind":"0.0.0.0:9000"}}`,
			wantID:       "kanban",
			wantState:    capabilityReady,
			wantReason:   "kanban sidecar reachable",
			wantDialAddr: "127.0.0.1:9000",
		},
		{
			name:       "sidecar unreachable: needs config",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     `{"kanban":{}}`,
			dialErr:    errors.New("connect: connection refused"),
			wantID:     "kanban",
			wantState:  capabilityNeedsConfig,
			wantReason: "kanban sidecar not reachable",
		},
		{
			name:       "config unreadable: both config tools unknown, never ready",
			reg:        full,
			metrics:    &mockMetricsService{},
			configErr:  errors.New("permission denied"),
			wantID:     "users",
			wantState:  capabilityUnknown,
			wantReason: "unknown: main config unreadable",
			wantNoDial: true,
		},
		{
			name:       "config malformed: both config tools unknown, never ready",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     "this is not a config document",
			wantID:     "kanban",
			wantState:  capabilityUnknown,
			wantReason: "unknown: main config unreadable",
			wantNoDial: true,
		},
		{
			name:       "bare JSON5 keys parse (config format tolerance)",
			reg:        full,
			metrics:    &mockMetricsService{},
			config:     `{multiuser:{enabled:true},kanban:{enabled:false}}`,
			wantID:     "users",
			wantState:  capabilityReady,
			wantReason: "multiuser.enabled = true",
			wantNoDial: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dialed []string
			p := capabilityTestProber(t, tt.reg, tt.metrics, tt.config, tt.configErr, tt.dialErr, &dialed)
			results := p.probe(context.Background())

			got, ok := results[tt.wantID]
			if !ok {
				t.Fatalf("%s was not probed at all (got %v)", tt.wantID, keysOf(results))
			}
			if got.State != tt.wantState {
				t.Errorf("%s state = %q, want %q", tt.wantID, got.State, tt.wantState)
			}
			if !strings.Contains(got.Reason, tt.wantReason) {
				t.Errorf("%s reason = %q, want it to contain %q", tt.wantID, got.Reason, tt.wantReason)
			}
			if tt.wantNoDial && len(dialed) != 0 {
				t.Errorf("%s dialled %v, want no dial (a config flag already decided the state)", tt.wantID, dialed)
			}
			if tt.wantDialAddr != "" {
				if len(dialed) != 1 || dialed[0] != tt.wantDialAddr {
					t.Errorf("%s dialled %v, want exactly [%q]", tt.wantID, dialed, tt.wantDialAddr)
				}
			}
		})
	}
}

// TestCapabilityEmptyConfigUsesDaemonDefaults pins the missing-document case:
// ReadMainConfig returns empty content for a missing file, and the probes must
// fall back to the daemon's own defaults (multiuser off, kanban on) instead of
// treating the empty string as unreadable.
func TestCapabilityEmptyConfigUsesDaemonDefaults(t *testing.T) {
	var dialed []string
	p := capabilityTestProber(t, &services.ServiceRegistry{}, &mockMetricsService{}, "", nil, nil, &dialed)
	results := p.probe(context.Background())

	if got := results["users"]; got.State != capabilityOff || !strings.Contains(got.Reason, "multiuser.enabled = false") {
		t.Errorf("users with no config document = %+v, want off via the default", got)
	}
	if got := results["kanban"]; got.State != capabilityReady {
		t.Errorf("kanban with no config document = %+v, want ready (default-on, sidecar reachable)", got)
	}
	if len(dialed) != 1 || dialed[0] != "127.0.0.1:8790" {
		t.Errorf("kanban dialled %v, want the default sidecar bind", dialed)
	}
}

func keysOf(m map[string]capabilityResult) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestCapabilitiesUnreadableConfigServesUnknownOnTheWire is the M8 pin at the
// HTTP boundary (the table test above pins the prober): an unreadable or
// malformed config must reach the client as `unknown` with the reason that
// carries it — never `ready`. `ready` here contradicted the users panel, which
// renders the same default-off flag as off, and it was a guess.
func TestCapabilitiesUnreadableConfigServesUnknownOnTheWire(t *testing.T) {
	full := &services.ServiceRegistry{Memory: &services.MemoryService{}}

	cases := []struct {
		name      string
		config    string
		configErr error
	}{
		{name: "unreadable", configErr: errors.New("permission denied")},
		{name: "malformed", config: "this is not a config document"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer(ServerConfig{}, nil, nil, nil, nil, nil)
			srv.capProber = capabilityTestProber(t, full, &mockMetricsService{}, tc.config, tc.configErr, nil, nil)

			rows := curlCapabilities(t, srv)
			for _, id := range []string{"users", "kanban"} {
				row := rowFor(t, rows, id)
				if row["state"] == capabilityReady {
					t.Fatalf("%s with an unreadable config = ready (the exact guess this endpoint must never make)", id)
				}
				if row["state"] != capabilityUnknown {
					t.Errorf("%s state = %v, want %q", id, row["state"], capabilityUnknown)
				}
				reason, _ := row["reason"].(string)
				if !strings.HasPrefix(reason, "unknown: main config unreadable") {
					t.Errorf("%s reason = %q, want it to lead with the unknown cause", id, reason)
				}
			}
			// A service-backed probe is unaffected: it answered from live state.
			if got := rowFor(t, rows, "memory")["state"]; got != capabilityReady {
				t.Errorf("memory state = %v, want %q (a bad config must not poison unrelated probes)", got, capabilityReady)
			}
		})
	}
}
