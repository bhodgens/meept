package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TEST-GATE ONLY (plans/llama-swap-runtime/01-foundation/00T-tests.md, T1).
// These tests pin contract C1 (master.md): the LlamaSwapConfig schema on
// ModelsConfig, its JSON5 key (`llama_swap`), and the Resolved* default
// methods. They FAIL RED until 01-foundation/02-config-schema.md lands;
// the implementing leaf must make them pass WITHOUT editing this file.

// llamaSwapFixture writes a minimal models.json5 and returns its path.
func llamaSwapFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "models.json5")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

const llamaSwapNoBlock = `{
  "model": "fake/general",
  "providers": {
    "cloud": {
      "api": "openai",
      "options": { "baseURL": "https://example.invalid/v1", "apiKey": "k" },
      "models": { "m": { "name": "m", "context_limit": 8192, "max_output": 512 } }
    }
  }
}`

const llamaSwapExplicitBlock = `{
  "model": "fake/general",
  "llama_swap": {
    "enabled": true,
    "port": 9100,
    "global_ttl_seconds": 1200,
    "config_path": "/var/meept/llama-swap.yaml",
    "binary_path": "/usr/local/bin/llama-swap"
  },
  "providers": {
    "cloud": {
      "api": "openai",
      "options": { "baseURL": "https://example.invalid/v1", "apiKey": "k" },
      "models": { "m": { "name": "m", "context_limit": 8192, "max_output": 512 } }
    }
  }
}`

// T1a (C1 inert-absent): a models.json5 with NO llama_swap block decodes
// to a zero-value, DISABLED config. The feature must never default-on:
// absent = inert is the whole cloud-only-compatibility guarantee.
func TestLlamaSwapAbsentBlockIsInert(t *testing.T) {
	path := llamaSwapFixture(t, llamaSwapNoBlock)
	cfg, err := LoadModelsConfig(path)
	if err != nil {
		t.Fatalf("LoadModelsConfig: %v", err)
	}
	if cfg.LlamaSwap.Enabled {
		t.Fatal("absent llama_swap block decoded Enabled=true; absent must be inert (disabled)")
	}
	if cfg.LlamaSwap.Port != 0 {
		t.Errorf("absent block Port = %d, want 0 (no implicit port)", cfg.LlamaSwap.Port)
	}
	if cfg.LlamaSwap.GlobalTTLSeconds != 0 {
		t.Errorf("absent block GlobalTTLSeconds = %d, want 0", cfg.LlamaSwap.GlobalTTLSeconds)
	}
	if cfg.LlamaSwap.ConfigPath != "" {
		t.Errorf("absent block ConfigPath = %q, want empty", cfg.LlamaSwap.ConfigPath)
	}
	if cfg.LlamaSwap.BinaryPath != "" {
		t.Errorf("absent block BinaryPath = %q, want empty", cfg.LlamaSwap.BinaryPath)
	}
}

// T1b (C1 decode): an explicit llama_swap block decodes every field under
// its snake_case JSON5 keys. Explicit values win over the code defaults.
func TestLlamaSwapExplicitBlockDecodes(t *testing.T) {
	path := llamaSwapFixture(t, llamaSwapExplicitBlock)
	cfg, err := LoadModelsConfig(path)
	if err != nil {
		t.Fatalf("LoadModelsConfig: %v", err)
	}
	ls := cfg.LlamaSwap
	if !ls.Enabled {
		t.Error("llama_swap.enabled=true decoded as Enabled=false")
	}
	if ls.Port != 9100 {
		t.Errorf("Port = %d, want 9100 (explicit value must win over the 8090 default)", ls.Port)
	}
	if ls.GlobalTTLSeconds != 1200 {
		t.Errorf("GlobalTTLSeconds = %d, want 1200", ls.GlobalTTLSeconds)
	}
	if ls.ConfigPath != "/var/meept/llama-swap.yaml" {
		t.Errorf("ConfigPath = %q, want /var/meept/llama-swap.yaml", ls.ConfigPath)
	}
	if ls.BinaryPath != "/usr/local/bin/llama-swap" {
		t.Errorf("BinaryPath = %q, want /usr/local/bin/llama-swap", ls.BinaryPath)
	}
}

// T1c (C1 defaults): the Resolved* methods supply the code defaults on a
// zero-value config: port 8090, global TTL 600s, config path under
// $MEEPT_HOME/run, binary resolved from PATH ("llama-swap").
func TestLlamaSwapResolvedDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)

	var ls LlamaSwapConfig
	if got := ls.ResolvedPort(); got != 8090 {
		t.Errorf("ResolvedPort() = %d, want default 8090", got)
	}
	if got := ls.ResolvedGlobalTTLSeconds(); got != 600 {
		t.Errorf("ResolvedGlobalTTLSeconds() = %d, want default 600", got)
	}
	wantPath := filepath.Join(home, "run", "llama-swap.yaml")
	if got := ls.ResolvedConfigPath(); got != wantPath {
		t.Errorf("ResolvedConfigPath() = %q, want %q (under $MEEPT_HOME/run)", got, wantPath)
	}
	if got := ls.ResolvedBinaryPath(); got != "llama-swap" {
		t.Errorf("ResolvedBinaryPath() = %q, want %q (PATH lookup)", got, "llama-swap")
	}
}

// T1d (C1 precedence): explicit values win over defaults in Resolved*.
func TestLlamaSwapResolvedExplicitWins(t *testing.T) {
	t.Setenv("MEEPT_HOME", t.TempDir())

	ls := LlamaSwapConfig{
		Enabled:          true,
		Port:             9100,
		GlobalTTLSeconds: 1200,
		ConfigPath:       "/var/meept/llama-swap.yaml",
		BinaryPath:       "/usr/local/bin/llama-swap",
	}
	if got := ls.ResolvedPort(); got != 9100 {
		t.Errorf("ResolvedPort() = %d, want explicit 9100", got)
	}
	if got := ls.ResolvedGlobalTTLSeconds(); got != 1200 {
		t.Errorf("ResolvedGlobalTTLSeconds() = %d, want explicit 1200", got)
	}
	if got := ls.ResolvedConfigPath(); got != "/var/meept/llama-swap.yaml" {
		t.Errorf("ResolvedConfigPath() = %q, want explicit path", got)
	}
	if got := ls.ResolvedBinaryPath(); got != "/usr/local/bin/llama-swap" {
		t.Errorf("ResolvedBinaryPath() = %q, want explicit path", got)
	}
}
