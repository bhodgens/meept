package daemon

// Tilde expansion pin for the llama-swap config_path (bughunt 2026-11-30 B9).
//
// An explicit config_path of "~/..." used to ride through verbatim: the
// generated YAML was written into a literal "~/<path>" directory under CWD
// and the proxy was handed the same literal. The decided fix expands ~ at
// the SAME layer binary_path uses (llamaSwapSpawnCommand via
// pathutil.ExpandMeeptPath), so the generated YAML and the proxy argv carry
// the resolved $HOME path. The pin asserts the generated --config argv value
// AND the path WriteLlamaSwapConfig lands the YAML at resolve to $HOME.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

// b9Providers is the minimal one-routable-provider world Generate needs.
func b9Providers(t *testing.T) *llm.ProvidersConfig {
	t.Helper()
	modelFile := filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}
	return &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"local": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:8080/v1", NoAuth: true},
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:      "llama-cpp",
					ModelPath:    modelFile,
					AutoStart:    true,
					SpawnCommand: []string{"llama-server", "--model", "${MODEL_PATH}", "--port", "8080"},
					SpawnTimeout: 30,
				},
				Models: map[string]llm.ModelDef{"general": {Name: "general"}},
			},
		},
	}
}

// TestConfigPathTildeExpandsInSpawnArgvAndWritePath pins B9 end to end: with
// config_path "~/.meept/custom/llama-swap.yaml" (MEEPT_HOME unset -> real
// home), both the proxy argv's --config value and the write target resolve
// under $HOME - never a literal "~/..." path.
func TestConfigPathTildeExpandsInSpawnArgvAndWritePath(t *testing.T) {
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	t.Setenv("MEEPT_HOME", "")

	swap := config.LlamaSwapConfig{
		Enabled:    true,
		Port:       8090,
		ConfigPath: "~/.meept/custom/llama-swap.yaml",
	}
	want := filepath.Join(realHome, ".meept", "custom", "llama-swap.yaml")

	argv := llamaSwapSpawnCommand(swap)
	i := slices.Index(argv, "--config")
	if i < 0 || i+1 >= len(argv) {
		t.Fatalf("spawn argv %v carries no --config value", argv)
	}
	if got := argv[i+1]; got != want {
		t.Fatalf("spawn argv --config = %q, want the $HOME-resolved %q (a literal ~ path would create a '~/' directory under CWD)", got, want)
	}
	if got := swap.ResolvedConfigPath(); got == want {
		t.Errorf("ResolvedConfigPath() = %q; the raw config value stays literal by design, but then every consumer must expand it", got)
	}

	// The write path expands the same way (the generated YAML must land at
	// the resolved location, not a literal ~/ directory).
	providers := b9Providers(t)
	gen, err := llamaswap.Generate(providers, &config.ModelsConfig{LlamaSwap: swap}, swap, nil)
	if err != nil || gen == nil {
		t.Fatalf("Generate: %v (gen nil=%v)", err, gen == nil)
	}
	if err := WriteLlamaSwapConfig(swap, gen); err != nil {
		t.Fatalf("WriteLlamaSwapConfig: %v", err)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("generated YAML not found at the $HOME-resolved path %s: %v", want, err)
	}
	if len(data) == 0 {
		t.Fatalf("generated YAML at %s is empty", want)
	}
	// And the literal ~ path was never created under CWD.
	if _, err := os.Stat("~/.meept/custom/llama-swap.yaml"); err == nil {
		t.Fatal("a literal '~/.meept/custom/llama-swap.yaml' directory entry exists under CWD; the expansion regressed")
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(realHome, ".meept", "custom")) })
}

// TestConfigPathWithoutTildeStaysVerbatim pins the negative half: an absolute
// config_path passes through unchanged (expansion must not touch it).
func TestConfigPathWithoutTildeStaysVerbatim(t *testing.T) {
	t.Setenv("MEEPT_HOME", t.TempDir())
	swap := config.LlamaSwapConfig{Enabled: true, ConfigPath: "/var/meept/llama-swap.yaml"}
	argv := llamaSwapSpawnCommand(swap)
	if got := argv[2]; got != "/var/meept/llama-swap.yaml" {
		t.Fatalf("spawn argv --config = %q, want the verbatim absolute path", got)
	}
}
