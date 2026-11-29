package daemon

// TEST-GATE ONLY (plans/llama-swap-runtime/02-daemon-integration/00T-tests.md,
// T7). Pins contract C5: the F-D8 classifier boot gate keeps its shape under
// llama-swap — when the classifier chain resolves to providers now served
// via the swap endpoint, the gate treats the SWAP endpoint as the classifier
// runtime's endpoint (host 127.0.0.1, swap port), with the health window
// unchanged (spawn timeout + threshold x interval). Preloading
// (hooks.preload, written by the generator) makes /health go green fast, so
// the gate passes quickly against a warm fixture. Cloud-only chains skip the
// gate unchanged. FAILS RED until 02-daemon-integration/03-fd8-preload.md
// lands; the leaf must make these pass WITHOUT editing this file.

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// gateSwapFixture builds the swap-mode world: providers whose classifier
// chain member is served by the swap endpoint (port taken from the stub),
// plus an enabled llama_swap block. The swap stub answers /health per the
// test's needs (immediate 200, or 503-then-200 to prove the wait).
type gateSwapFixture struct {
	providers *llm.ProvidersConfig
	models    *config.ModelsConfig
	stubURL   string
	swapPort  int
	swapCfg   config.LlamaSwapConfig
}

// newGateSwapStub starts an httptest server whose /health answers with the
// given status sequence (each poll consumes one entry; the last repeats).
func newGateSwapStub(t *testing.T, statuses ...int) string {
	t.Helper()
	var idx int32
	if len(statuses) == 0 {
		statuses = []int{http.StatusOK}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		i := int(atomic.AddInt32(&idx, 1)) - 1
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		w.WriteHeader(statuses[i])
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// newGateSwapFixture wires the fixture providers at the stub's base URL and
// enables llama_swap on a config carrying that URL's port. The classifier
// alias member points at a LOCAL lifecycle provider whose baseURL is the
// swap stub — after leaf 03, that provider is swap-served, and the gate must
// resolve its health through the swap endpoint.
func newGateSwapFixture(t *testing.T, statuses ...int) *gateSwapFixture {
	t.Helper()
	base := newGateSwapStub(t, statuses...)
	port := portFromURL(t, base)
	swap := config.LlamaSwapConfig{
		Enabled:          true,
		Port:             port,
		GlobalTTLSeconds: 600,
	}
	f := &gateSwapFixture{
		providers: &llm.ProvidersConfig{
			ClassifierModel: "classifier",
			ModelAliases: map[string]llm.ModelAliasEntry{
				"classifier": {Models: []string{"swap-local/lfm-classifier"}},
			},
			Providers: map[string]llm.ProviderConfig{
				"swap-local": {
					API: "openai",
					Options: llm.ProviderOptionsConfig{
						BaseURL: base + "/v1",
						NoAuth:  true,
					},
					Lifecycle: &llm.RuntimeLifecycleConfig{
						Runtime:      "llama-cpp",
						ModelPath:    "/models/lfm2.5-1.2b-combined-serialized-sft",
						SpawnCommand: []string{"mlx_lm", "server", "--model", "${MODEL_PATH}", "--port", itoa(port)},
						SpawnTimeout: 2,
						HealthCheck:  llm.HealthCheckConfig{IntervalSeconds: 1, UnhealthyThreshold: 2},
					},
					Models: map[string]llm.ModelDef{
						"lfm-classifier": {Name: "classifier", ContextLimit: 8192, MaxOutput: 512},
					},
				},
			},
		},
		models: &config.ModelsConfig{
			ClassifierModel: "classifier",
			Providers:       map[string]config.Provider{},
			LlamaSwap:       swap,
		},
		stubURL:  base,
		swapPort: port,
		swapCfg:  swap,
	}
	return f
}

// portFromURL extracts the port from an httptest URL ("127.0.0.1:NNNNN").
func portFromURL(t *testing.T, baseURL string) int {
	t.Helper()
	i := stringsLastIndexByte(baseURL, ':')
	if i < 0 {
		t.Fatalf("no port in %q", baseURL)
	}
	n := 0
	for _, c := range baseURL[i+1:] {
		if c < '0' || c > '9' {
			t.Fatalf("non-numeric port in %q", baseURL)
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func stringsLastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// TestLlamaSwapGateSwapEndpointWarm pins C5's happy path: the classifier
// chain resolves to a swap-served provider and the swap endpoint's /health
// answers 200 immediately (preload warm) — the gate passes FAST (well under
// the configured window; a gate that polled its full window would trip the
// 3s bound).
//
// T7 verify: go test ./internal/daemon/ -run LlamaSwapGate
// RED reason: the swap-aware resolution does not exist (the gate today
// probes the provider's lifecycle endpoint via GetHealthChecker(providerID),
// which misses for a swap registration — the leaf must resolve through the
// swap endpoint; symbol-level RED comes from the missing seam below).
func TestLlamaSwapGateSwapEndpointWarm(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)

	mgr := llm.NewRuntimeManager(nil)
	endpointKey := "llama-cpp:127.0.0.1:" + itoa(f.swapPort)
	registerGateSwapEndpoint(t, mgr, endpointKey, f.stubURL, f.swapCfg)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := gateClassifierRuntimeHealthLlamaSwap(
		ctx, gateLog(), f.models, f.providers, mgr, true, //nolint:lll // failFast true
	)
	if err != nil {
		t.Fatalf("warm swap endpoint must pass the gate fast: %v", err)
	}
}

// TestLlamaSwapGate503Then200Waits pins the window behavior: a swap endpoint
// whose /health answers 503 twice before 200 makes the gate WAIT (within the
// unchanged window) and pass once warm — llama-swap preloading takes time;
// the gate must tolerate the loading window rather than fail fast.
//
// RED reason: the swap-aware gate does not exist.
func TestLlamaSwapGate503Then200Waits(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK)

	mgr := llm.NewRuntimeManager(nil)
	endpointKey := "llama-cpp:127.0.0.1:" + itoa(f.swapPort)
	registerGateSwapEndpoint(t, mgr, endpointKey, f.stubURL, f.swapCfg)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	if err := gateClassifierRuntimeHealthLlamaSwap(
		ctx, gateLog(), f.models, f.providers, mgr, true,
	); err != nil {
		t.Fatalf("503-then-200 swap endpoint must pass within the window: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Errorf("gate returned in %v; the 503 phase must have produced a real wait", elapsed)
	}
}

// TestLlamaSwapGateCloudOnlySkips pins C5's negative half: a cloud-only
// classifier chain under an ENABLED llama_swap config skips the gate — no
// local runtime exists to wait on, no error, no wait.
//
// RED reason: gateClassifierRuntimeHealthLlamaSwap undefined.
func TestLlamaSwapGateCloudOnlySkips(t *testing.T) {
	providers := &llm.ProvidersConfig{
		ClassifierModel: "classifier",
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"cloud/classifier"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"cloud": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "https://api.example.invalid/v1", APIKey: "k"}, //nolint:gosec // fixture
				Models: map[string]llm.ModelDef{
					"classifier": {Name: "cloud-classifier"},
				},
			},
		},
	}
	models := &config.ModelsConfig{
		ClassifierModel: "classifier",
		Providers:       map[string]config.Provider{},
		LlamaSwap:       config.LlamaSwapConfig{Enabled: true, Port: 8090},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	start := time.Now()
	// No runtime manager at all: cloud-only chain, nothing registered.
	if err := gateClassifierRuntimeHealthLlamaSwap(
		ctx, gateLog(), models, providers, nil, true,
	); err != nil {
		t.Fatalf("cloud-only chain must skip the gate: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Errorf("cloud-only skip took %v; the gate must return without waiting", elapsed)
	}
}

// --- gate helpers ---

// registerGateSwapEndpoint registers + marks the swap endpoint in the
// runtime manager, mirroring leaf 01's registration shape, so the gate can
// resolve health through it.
func registerGateSwapEndpoint(t *testing.T, mgr *llm.RuntimeManager, endpointKey, baseURL string, swap config.LlamaSwapConfig) {
	t.Helper()
	cfg := &llm.RuntimeConfig{
		Type:           llm.RuntimeLlamaCpp,
		EndpointKey:    endpointKey,
		AutoStart:      false,
		AutoStop:       true,
		SpawnCommand:   []string{swap.ResolvedBinaryPath(), "--config", swap.ConfigPath, "--listen", ":8090"},
		SpawnTimeout:   2 * time.Second,
		ModelKeys:      []string{"lfm-classifier"},
		HealthEndpoint: "/health",
		HealthInterval: time.Second,
		HealthTimeout:  time.Second,
	}
	if err := mgr.RegisterConfig("llama-swap", cfg, baseURL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}
	mgr.RegisterSwapEndpoint(endpointKey)
	if hc, ok := mgr.GetHealthChecker("llama-swap"); ok && hc != nil {
		// Start the checker so IsHealthy tracks the stub (the gate polls
		// WaitForHealthy exactly as the production path does).
		hc.Start(context.Background())
		t.Cleanup(hc.Stop)
	}
}

// gateLog keeps gate Debug/Info logs out of test output (discardLogger is
// taken by secrets_wiring_test.go in this package).
func gateLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(discardWriterDaemon{}, &slog.HandlerOptions{Level: slog.LevelError}))
}

type discardWriterDaemon struct{}

func (discardWriterDaemon) Write(p []byte) (int, error) { return len(p), nil }
