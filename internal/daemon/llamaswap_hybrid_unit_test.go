package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

func TestHybridDirectUnroutableRegistration(t *testing.T) {
	modelFile := filepath.Join(t.TempDir(), "s.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder: %v", err)
	}
	c := &Components{}
	c.ContainerManager = llm.NewRuntimeManager(nil)
	providers := &llm.ProvidersConfig{
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"local-swap/lfm-a", "router-sidecar/prompt-router"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local-swap": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:59999/v1", NoAuth: true},
				Lifecycle: &llm.RuntimeLifecycleConfig{Runtime: "llama-cpp", ModelPath: modelFile, AutoStart: true,
					SpawnCommand: []string{"llama-server", "--model", "${MODEL_PATH}", "--port", "8080"}},
				Models: map[string]llm.ModelDef{"lfm-a": {Name: "a"}},
			},
			"router-sidecar": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:59998/v1", NoAuth: true},
				Lifecycle: &llm.RuntimeLifecycleConfig{Runtime: "llama-cpp", ModelPath: modelFile, AutoStart: true,
					SpawnCommand: []string{"/usr/bin/env", "ROUTER_PORT=59998", "python3", "/tmp/side.py"}},
				Models: map[string]llm.ModelDef{"prompt-router": {Name: "p"}},
			},
		},
	}
	if !ShouldUseLlamaSwap(&config.Config{}, &config.ModelsConfig{LlamaSwap: config.LlamaSwapConfig{Enabled: true}}, providers) {
		t.Fatal("ShouldUseLlamaSwap = false, want true")
	}
	registerDirectUnroutableRuntimes(c, providers, hybridTestLogger())
	st := c.ContainerManager.Status()
	if len(st) != 1 {
		t.Fatalf("direct runtimes registered = %d (%+v), want exactly 1 (router-sidecar)", len(st), st)
	}
	if st[0].ProviderID != "router-sidecar" {
		t.Fatalf("direct runtime = %s, want router-sidecar", st[0].ProviderID)
	}
	// Gate check: StartAll's endpointHasInUseLocked decision for the sidecar.
	// Replicate registerLlamaSwapRuntime's in-use union (alias member).
	inUse := map[string]struct{}{"router-sidecar/prompt-router": {}}
	c.ContainerManager.SetModelsInUse(inUse)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.ContainerManager.StartAll(ctx); err != nil {
		t.Logf("StartAll err (sidecar spawn may fail on the fake script; the DECISION is what matters): %v", err)
	}
	after, ok := c.ContainerManager.StatusForProvider("router-sidecar")
	if !ok {
		t.Fatal("StatusForProvider(router-sidecar) not found after StartAll")
	}
	t.Logf("after StartAll: running=%v pid=%d wouldStart=%v", after.Running, after.PID, after.WouldStart)
	if !after.WouldStart {
		t.Fatal("sidecar WouldStart=false — StartAll would never attempt it")
	}
}

func hybridTestLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
