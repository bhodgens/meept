package daemon

// Snapshot-handoff pin (bughunt 2026-11-30 B6). The F-D8 boot gate must
// consume the SAME providers snapshot the swap-active registration used, not
// a fresh providers.json reload: a config edit between registration
// (components.go) and the gate (daemon.Run) - a SIGHUP mid-boot - must not
// flip ShouldUseLlamaSwap and fail the boot. The pin drives the REAL
// production seam (registerLlamaSwapRuntime -> runClassifierBootGate) with a
// MUTATED disk config between the two steps and proves the gate's
// classification never changes.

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

// TestBootGateConsumesRegistrationSnapshotNotReload pins B6 through the real
// seam: registration runs with a snapshot whose providers point at the swap
// stub; the CALLER then passes a DIFFERENT snapshot (the mutated-on-disk
// world a SIGHUP reload would produce - no lifecycle providers at all). The
// gate must still select the swap gate and classify against the stashed
// registration snapshot, passing against the warm swap endpoint.
func TestBootGateConsumesRegistrationSnapshotNotReload(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)
	mgr := llm.NewRuntimeManager(nil)
	registerGateSwapEndpoint(t, mgr, "llama-cpp:127.0.0.1:"+itoa(f.swapPort), f.stubURL, f.swapCfg)

	modelFile := filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}
	models := &config.ModelsConfig{
		ClassifierModel: "classifier",
		Providers:       map[string]config.Provider{},
		LlamaSwap:       config.LlamaSwapConfig{Enabled: true, Port: f.swapPort, GlobalTTLSeconds: 600},
	}
	regProviders := &llm.ProvidersConfig{
		ClassifierModel: "classifier",
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"swap-local/lfm-classifier"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"swap-local": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:" + itoa(f.swapPort) + "/v1", NoAuth: true},
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:      "llama-cpp",
					ModelPath:    modelFile,
					AutoStart:    true,
					SpawnCommand: []string{"mlx_lm", "server", "--model", "${MODEL_PATH}", "--port", itoa(f.swapPort)},
					SpawnTimeout: 2,
				},
				Models: map[string]llm.ModelDef{"lfm-classifier": {Name: "classifier"}},
			},
		},
	}

	c := &Components{
		ModelsConfig:     models,
		ContainerManager: mgr,
		LLMResolver:      llm.NewResolver(regProviders, gateLog()),
	}
	// The REAL registration: stashes the snapshot as a side effect.
	registerLlamaSwapRuntime(c, &config.Config{}, regProviders, gateLog())
	if _, ok := stashedBootProvidersSnapshot(); !ok {
		t.Fatal("registerLlamaSwapRuntime stashed no providers snapshot; the B6 handoff regressed")
	}

	// The caller's (daemon.Run's) argument: what a fresh LoadProvidersConfig
	// would return after a mid-boot SIGHUP edit - the lifecycle provider is
	// GONE, so a naive reload would select the LEGACY gate and fail the boot
	// with "not registered".
	reloaded := &llm.ProvidersConfig{Providers: map[string]llm.ProviderConfig{}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runClassifierBootGate(ctx, &config.Config{}, gateLog(), models, reloaded, mgr, true); err != nil {
		t.Fatalf("gate must consume the registration snapshot (not the reloaded config) and pass: %v", err)
	}
}

// TestRunClassifierBootGateWithoutStashUsesCallerArg pins the fallback: with
// no swap registration having run (nothing stashed), the gate uses the
// caller's argument exactly as before - the legacy path is byte-identical.
func TestRunClassifierBootGateWithoutStashUsesCallerArg(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)
	mgr := llm.NewRuntimeManager(nil)
	registerGateSwapEndpoint(t, mgr, "llama-cpp:127.0.0.1:"+itoa(f.swapPort), f.stubURL, f.swapCfg)

	// Simulate "no swap registration ran": clear the stash (test seam) and
	// make sure the caller's swap-classified snapshot drives the selection.
	clearBootProvidersSnapshotForTest()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runClassifierBootGate(ctx, &config.Config{}, gateLog(), f.models, f.providers, mgr, true); err != nil {
		t.Fatalf("no-stash fallback must use the caller's providers argument and pass: %v", err)
	}
}
