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
	"context"
	"net/http"
	"os"
	"path/filepath"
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
		LlamaSwap:       config.LlamaSwapConfig{Enabled: true, Port: 8090, GlobalTTLSeconds: 600},
	}

	mgr := llm.NewRuntimeManager(nil)
	// The REAL hybrid registration path: registerDirectUnroutableRuntimes
	// classifies the provider unroutable and registers its direct endpoint.
	c := &Components{ContainerManager: mgr}
	registerDirectUnroutableRuntimes(c, providers, gateLog())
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, f.mgr, true); err != nil {
		t.Fatalf("unroutable chain member must be direct-served and gate on its own endpoint, got: %v", err)
	}
}
