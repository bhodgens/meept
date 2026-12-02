package daemon

// Hybrid-mode classifier-gate classification pins (bughunt 2026-11-30 H11 +
// H12). The world is the REAL gate entry point over a REAL RuntimeManager
// registration — no hand-built doubles:
//
//   - the classifier chain member carries a lifecycle block whose
//     spawn_command declares NO --port token (the unroutable sidecar shape,
//     llama-swap hybrid mode per 9d37f68fc);
//   - the sidecar is registered exactly the way components.go registers it
//     in swap mode (registerDirectUnroutableRuntimes -> RegisterConfig),
//     so the manager holds its real health checker;
//   - the gate runs through gateClassifierRuntimeHealthLlamaSwap.
//
// At HEAD (pre-H11) the unroutable member is classified swap-served
// (Lifecycle != nil + loopback baseURL), no swap endpoint exists for it, and
// the gate dies on the registration gap ("has no health checker" / bogus
// cloud-only skip) - the daemon refuses to boot. After the fix the member is
// DIRECT-served and the gate health-waits it like any plain local runtime.

import (
	"fmt"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// hybridGateFixture builds the hybrid-mode gate world: one UNROUTABLE
// lifecycle provider (no --port token in spawn_command) whose baseURL points
// at the httptest stub, registered on the manager as a direct endpoint. The
// stub answers /health per the given status sequence.
type hybridGateFixture struct {
	providers *llm.ProvidersConfig
	models    *config.ModelsConfig
	mgr       *llm.RuntimeManager
	stubURL   string
}

func newHybridGateFixture(t *testing.T, statuses ...int) *hybridGateFixture {
	t.Helper()
	base := newGateSwapStub(t, statuses...)
	_ = portFromURL(t, base)

	modelFile := filepath.Join(t.TempDir(), "router-encoder.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}

	providers := &llm.ProvidersConfig{
		ClassifierModel: "classifier",
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"router-sidecar/prompt-router"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"router-sidecar": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: base + "/v1", NoAuth: true},
				// No --port token: the unroutable sidecar shape.
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:   "llama-cpp",
					ModelPath: modelFile,
					AutoStart: true,
					// No --port token: the unroutable sidecar shape. The spawn
					// keeps a live process (sleep) so the manager's
					// process-alive probe stays true; the httptest stub is what
					// actually answers /health on the endpoint.
					SpawnCommand: []string{"/bin/sleep", "120"},
					SpawnTimeout: 2,
					HealthCheck:  llm.HealthCheckConfig{IntervalSeconds: 1, UnhealthyThreshold: 2},
				},
				Models: map[string]llm.ModelDef{
					"prompt-router": {Name: "prompt-router", ContextLimit: 8192, MaxOutput: 256},
				},
			},
		},
	}
	models := &config.ModelsConfig{
		ClassifierModel: "classifier",
		Providers:       map[string]config.Provider{},
		LlamaSwap:       config.LlamaSwapConfig{Enabled: true, Port: portFromURL(t, base), GlobalTTLSeconds: 600},
	}

	mgr := llm.NewRuntimeManager(nil)
	// The REAL hybrid registration path: registerDirectUnroutableRuntimes
	// classifies the provider unroutable and registers its direct endpoint
	// (pending spawn - bughunt 2026-11-30 B7). The post-sweep arm is what
	// spawns it in production (ArmDirectUnroutableSpawn / StartAll), so the
	// fixture performs the same spawn here before the gate runs.
	c := &Components{ContainerManager: mgr}
	registerDirectUnroutableRuntimes(c, providers, gateLog())
	// A dead-endpoint fixture (never-200 stub) fails StartProvider's own
	// health wait by design - the error is expected and the gate's fail-closed
	// behavior is exactly what the pin asserts.
	spawnCtx, spawnCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer spawnCancel()
	if err := mgr.StartProvider(spawnCtx, "router-sidecar"); err != nil {
		t.Logf("fixture: StartProvider health wait failed (expected for a dead-endpoint fixture): %v", err)
	}
	if hc, ok := mgr.GetHealthChecker("router-sidecar"); !ok || hc == nil {
		t.Fatal("hybrid fixture: sidecar health checker missing after direct registration")
	} else {
		hc.Start(context.Background())
		t.Cleanup(hc.Stop)
		// The checker's canary defaults ON for a lifecycle block (an absent
		// enabled key = enabled); the stub is not a real model server, so
		// disable the canary on this test's checker only.
		hc.DisableCanary()
	}
	return &hybridGateFixture{providers: providers, models: models, mgr: mgr, stubURL: base}
}

// TestGateUnroutableChainMemberIsDirectServed pins H11's decided semantics:
// an unroutable lifecycle chain member is DIRECT-served, so the gate must NOT
// demand a swap endpoint for it. The registration-gap fatal at HEAD (the
// daemon refusing to boot on the hybrid mode's own concept) is the red shape.
func TestGateUnroutableChainMemberIsDirectServed(t *testing.T) {
	f := newHybridGateFixture(t, http.StatusOK)

	// Classification proof first: the member must not classify swap-served.
	provID, key, swapServed := classifierRefSwapServed(f.providers, "router-sidecar/prompt-router")
	if swapServed {
		t.Fatalf("classifierRefSwapServed(router-sidecar/prompt-router) = true (provider %q model %q); an unroutable sidecar is DIRECT-served", provID, key)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, f.mgr, true); err != nil {
		t.Fatalf("unroutable chain member must be direct-served and gate on its own endpoint, got: %v", err)
	}
}

// TestGateHybridChainHealthWaits pins H12: in a hybrid chain (swap-served
// routable member + direct unroutable member) both lanes are health-waited.
// Both alive -> the gate passes.
func TestGateHybridChainHealthWaits(t *testing.T) {
	f := newHybridGateFixture(t, http.StatusOK)

	// Arm the swap lane too: a routable peer whose /health is served by the
	// same stub through the real swap-endpoint registration shape.
	registerGateSwapEndpoint(t, f.mgr, fmt.Sprintf("llama-cpp:127.0.0.1:%d", f.models.LlamaSwap.Port), f.stubURL, f.models.LlamaSwap)

	// Give the chain a swap-served member: a second provider whose spawn
	// declares --port (routable), pointing at the swap proxy port. Rebuild
	// the alias entry wholesale (Go forbids assigning into a map's struct
	// field through the value copy).
	f.providers.ModelAliases["classifier"] = llm.ModelAliasEntry{
		Models: []string{
			"router-sidecar/prompt-router",
			"swap-local/lfm-classifier",
		},
	}
	f.providers.Providers["swap-local"] = llm.ProviderConfig{
		API:     "openai",
		Options: llm.ProviderOptionsConfig{BaseURL: fmt.Sprintf("http://127.0.0.1:%d/v1", f.models.LlamaSwap.Port), NoAuth: true},
		Lifecycle: &llm.RuntimeLifecycleConfig{
			Runtime:      "llama-cpp",
			ModelPath:    "/models/lfm-classifier",
			SpawnCommand: []string{"mlx_lm", "server", "--model", "${MODEL_PATH}", "--port", fmt.Sprintf("%d", f.models.LlamaSwap.Port)},
			SpawnTimeout: 2,
			HealthCheck:  llm.HealthCheckConfig{IntervalSeconds: 1, UnhealthyThreshold: 2},
		},
		Models: map[string]llm.ModelDef{
			"lfm-classifier": {Name: "classifier", ContextLimit: 8192, MaxOutput: 512},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, f.mgr, true); err != nil {
		t.Fatalf("hybrid chain with both endpoints alive must pass the gate: %v", err)
	}
}

// TestGateHybridChainDeadDirectEndpointFailsClosed pins H12's fail-closed
// half: the unroutable member's direct endpoint answers 503 forever, so the
// gate must fail and NAME the dead endpoint - not pass on the swap lane
// alone (the HEAD behavior let the chain through unprobed).
func TestGateHybridChainDeadDirectEndpointFailsClosed(t *testing.T) {
	// The sidecar's endpoint never turns healthy: 503 on every probe.
	f := newHybridGateFixture(t, http.StatusServiceUnavailable)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, f.mgr, true)
	if err == nil {
		t.Fatal("hybrid chain with a dead direct endpoint must fail the gate; got nil (the swap lane alone satisfied the gate - the H12 bug)")
	}
	if !strings.Contains(err.Error(), "http://127.0.0.1:") || !strings.Contains(err.Error(), "router-sidecar") {
		t.Fatalf("gate error must name the dead direct endpoint and its provider, got: %v", err)
	}
}

// TestGateHybridChainDirectWaitActuallyWaits guards the wait against a
// vacuous pass-through: with a 503-then-200 sidecar endpoint the gate must
// spend real time in the direct health wait (a fix that classifies the
// member direct but never waits would return immediately).
func TestGateHybridChainDirectWaitActuallyWaits(t *testing.T) {
	f := newHybridGateFixture(t, http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := time.Now()
	if err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, f.mgr, true); err != nil {
		t.Fatalf("503-then-200 direct endpoint must pass within its window: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Errorf("gate returned in %v; the direct health wait must produce a real wait", elapsed)
	}
}
