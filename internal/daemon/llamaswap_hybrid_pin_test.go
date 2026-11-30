package daemon

// Hybrid direct-endpoint pin (llama-swap-6). Asserts that an unroutable
// lifecycle provider is registered with a config that can ACTUALLY be
// spawned and health-checked: exact spawn argv, /health endpoint, loopback
// endpoint key (base URL), a real PID file, real model keys, and an
// in-use gate that marks it would-start. A registration that is visible in
// runtime.status but has a "." PID file or an empty health path fails here
// — the exact shape that left the hybrid sidecar dead in the e2e gate.

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

func hybridPinLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func hybridPinProvider(t *testing.T) (string, llm.ProviderConfig) {
	t.Helper()
	model := filepath.Join(t.TempDir(), "router-encoder.gguf")
	if err := os.WriteFile(model, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write model: %v", err)
	}
	baseURL := "http://127.0.0.1:18082/v1"
	argv := []string{"/usr/bin/env", "ROUTER_PORT=18082", "python3", "/opt/router/fake_sidecar.py"}
	return "router-sidecar", llm.ProviderConfig{
		API:     "openai",
		Options: llm.ProviderOptionsConfig{BaseURL: baseURL, NoAuth: true},
		Lifecycle: &llm.RuntimeLifecycleConfig{
			Runtime:      "llama-cpp",
			ModelPath:    model,
			AutoStart:    true,
			SpawnCommand: argv,
			SpawnTimeout: 30,
		},
		Models: map[string]llm.ModelDef{
			"prompt-router": {Name: "prompt-router", ContextLimit: 8192, MaxOutput: 256},
		},
	}
}

// TestHybridDirectEndpointConfig pins the SPAWNABLE config shape for a hybrid
// direct endpoint. This is the non-vacuous core: a registered-but-dead
// sidecar (empty health path, "." PID file) fails this test.
func TestHybridDirectEndpointConfig(t *testing.T) {
	providerID, provider := hybridPinProvider(t)

	cfg, err := buildDirectRuntimeConfig(providerID, provider)
	if err != nil {
		t.Fatalf("buildDirectRuntimeConfig: %v", err)
	}

	// Spawn argv must survive verbatim — no --port token was added and no
	// token was expanded away; the python sidecar is launched exactly as
	// configured.
	wantArgv := provider.Lifecycle.SpawnCommand
	if !reflect.DeepEqual(cfg.SpawnCommand, wantArgv) {
		t.Errorf("spawn command = %v, want %v", cfg.SpawnCommand, wantArgv)
	}
	if cfg.HealthEndpoint != "/health" {
		t.Errorf("health endpoint = %q, want /health (omitted health_check.endpoint must default)", cfg.HealthEndpoint)
	}
	wantKey := "llama-cpp:127.0.0.1:18082"
	if cfg.EndpointKey != wantKey {
		t.Errorf("endpoint key = %q, want %q (loopback base URL port must be the direct endpoint's own port)", cfg.EndpointKey, wantKey)
	}
	wantPID := filepath.Join(config.MeeptPath("run"), "router-sidecar.pid")
	if cfg.PIDFile != wantPID {
		t.Errorf("pid file = %q, want %q (an omitted pid_file normalizes to '.', which cannot be written)", cfg.PIDFile, wantPID)
	}
	if !filepath.IsAbs(cfg.PIDFile) || strings.Contains(cfg.PIDFile, "..") {
		t.Errorf("pid file %q is not a clean absolute path", cfg.PIDFile)
	}
	if !reflect.DeepEqual(cfg.ModelKeys, []string{"prompt-router"}) {
		t.Errorf("model keys = %v, want [prompt-router] (in-use gate matches provider/model)", cfg.ModelKeys)
	}
	if !cfg.AutoStart {
		t.Error("AutoStart = false, want true (the direct endpoint must be spawned)")
	}
}

// TestHybridDirectEndpointRegisteredAndInUse pins the wiring end: the
// unroutable provider is registered on the RuntimeManager and the in-use
// gate marks it would-start, so StartAll spawns it.
func TestHybridDirectEndpointRegisteredAndInUse(t *testing.T) {
	providerID, provider := hybridPinProvider(t)

	c := &Components{ContainerManager: llm.NewRuntimeManager(nil)}
	providers := &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{providerID: provider},
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"router-sidecar/prompt-router"}},
		},
	}
	if !ShouldUseLlamaSwap(&config.Config{}, &config.ModelsConfig{
		LlamaSwap: config.LlamaSwapConfig{Enabled: true},
	}, providers) {
		t.Fatal("ShouldUseLlamaSwap = false, want true")
	}

	// Seed the in-use set the way registerLlamaSwapRuntime does: BuildModelsInUse
	// expands the alias that references the sidecar's real model ID.
	inUse := llm.BuildModelsInUse(nil, llm.ModelSlots{}, providers.ModelAliases, nil)
	c.ContainerManager.SetModelsInUse(inUse)
	registerDirectUnroutableRuntimes(c, providers, hybridPinLogger())

	st, ok := c.ContainerManager.StatusForProvider(providerID)
	if !ok {
		t.Fatal("direct endpoint router-sidecar was not registered")
	}
	if !st.WouldStart {
		t.Errorf("direct endpoint would_start = false, want true (in-use gate would skip its spawn)")
	}
	if st.ProcessGroup != "llama-cpp:127.0.0.1:18082" {
		t.Errorf("registered endpoint = %q, want llama-cpp:127.0.0.1:18082", st.ProcessGroup)
	}
}
