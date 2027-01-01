package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

const modelsReloadFixtureA = `{
  "model": "local/a",
  "small_model": "local/a",
  "providers": {
    "local": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59991/v1", "noAuth": true },
      "models": {
        "a": { "name": "a", "context_limit": 100 },
        "b": { "name": "b", "context_limit": 200 },
        "c": { "name": "c" }
      }
    }
  },
  "model_aliases": {
    "fast": { "models": ["local/a"] }
  }
}`

const modelsReloadFixtureB = `{
  "model": "local/b",
  "small_model": "local/b",
  "providers": {
    "local": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59991/v1", "noAuth": true, "defaultModel": "b" },
      "models": {
        "a": { "name": "a", "context_limit": 100 },
        "b": { "name": "b", "context_limit": 200 },
        "c": { "name": "c" }
      }
    }
  },
  "model_aliases": {
    "fast": { "models": ["local/b"] },
    "second": { "models": ["local/a"] }
  }
}`

// TestReloadModelsConfig_HotReload pins issue #598: editing models.json5 on
// disk and running the reload seam re-applies the effective config to the
// live Resolver alias/model tables, the ProviderManager pool, and the
// persisted discovered-metadata tier — no restart.
func TestReloadModelsConfig_HotReload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	modelsPath := filepath.Join(home, "models.json5")
	if err := os.WriteFile(modelsPath, []byte(modelsReloadFixtureA), 0o600); err != nil {
		t.Fatalf("seed models.json5: %v", err)
	}

	logger := slog.Default()
	modelsCfg, err := config.LoadModelsConfigDefault()
	if err != nil {
		t.Fatalf("load models config: %v", err)
	}
	providersCfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		t.Fatalf("load providers config: %v", err)
	}
	resolver := llm.NewResolver(providersCfg, logger)
	providerConfigs := buildProviderConfigs(modelsCfg, logger, nil)
	if len(providerConfigs) != 1 {
		t.Fatalf("boot provider configs = %d, want 1", len(providerConfigs))
	}
	pm := llm.NewProviderManager(llm.ProviderManagerConfig{Providers: providerConfigs, Logger: logger})

	// Persisted discovered metadata row for the blank model c: boot does not
	// apply it here (we only construct the store), the reload seam must.
	store, err := llm.OpenModelMetadataStore(llm.ModelMetadataDBPath(), logger)
	if err != nil {
		t.Fatalf("open metadata store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Upsert(llm.ModelMetadata{
		Provider: "local", Model: "c", ContextLimit: 1_000_000, Source: "discovery",
	}); err != nil {
		t.Fatalf("seed metadata: %v", err)
	}

	c := &Components{
		LLMResolver:        resolver,
		ProviderManager:    pm,
		ModelsConfig:       modelsCfg,
		ModelMetadataStore: store,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}

	// Boot state.
	if _, err := resolver.ResolveForAlias("fast", ""); err != nil {
		t.Fatalf("boot alias fast: %v", err)
	}
	if resolver.HasAlias("second") {
		t.Fatal("alias second must not exist before reload")
	}
	if got := pm.Config(); got == nil || got.ModelID != "a" {
		t.Fatalf("boot primary model = %+v, want a", got)
	}

	// Edit models.json5 on disk (alias retargeted, alias added, slot changed,
	// provider defaultModel changed) and run the reload seam.
	if err := os.WriteFile(modelsPath, []byte(modelsReloadFixtureB), 0o600); err != nil {
		t.Fatalf("rewrite models.json5: %v", err)
	}
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}

	resolved, err := resolver.ResolveForAlias("fast", "")
	if err != nil {
		t.Fatalf("alias fast after reload: %v", err)
	}
	if resolved.ModelID != "b" {
		t.Errorf("alias fast resolved %q after reload, want b", resolved.ModelID)
	}
	if !resolver.HasAlias("second") {
		t.Error("alias second missing after reload")
	}
	if dm := resolver.DefaultModel(); dm == nil || dm.ModelID != "b" {
		t.Errorf("resolver default model after reload = %+v, want b", dm)
	}
	if got := pm.Config(); got == nil || got.ModelID != "b" {
		t.Errorf("provider manager primary model after reload = %+v, want b", got)
	}
	if c.ModelsConfig == nil || c.ModelsConfig.Model != "local/b" {
		t.Errorf("components.ModelsConfig not swapped: %+v", c.ModelsConfig)
	}
	// Disambiguate a blank-config model by id c: discovered metadata tier
	// applied after reload.
	var modelC *llm.ModelConfig
	for _, m := range resolver.AllModels() {
		if m.ProviderID == "local" && m.ModelID == "c" {
			modelC = m
			break
		}
	}
	if modelC == nil {
		t.Fatal("model local/c missing from resolver after reload")
	}
	if modelC.ContextLimit != 1_000_000 {
		t.Errorf("blank model c context after reload = %d, want 1000000 (discovered tier)", modelC.ContextLimit)
	}
}

// TestReloadModelsConfig_ErrorSurfaces pins that the reload seam returns an
// error (never claims success) when the effective models config cannot be
// loaded — the HTTP handlers depend on this to answer 5xx.
func TestReloadModelsConfig_ErrorSurfaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	// An unparseable user models.json5 makes the effective-config load fail
	// deterministically (regardless of any bundled config on disk).
	if err := os.WriteFile(filepath.Join(home, "models.json5"), []byte("{ not json5"), 0o600); err != nil {
		t.Fatalf("seed broken models.json5: %v", err)
	}
	logger := slog.Default()
	modelsCfg := &config.ModelsConfig{Model: "local/a"}
	c := &Components{
		LLMResolver:  llm.NewResolver(&llm.ProvidersConfig{}, logger),
		ModelsConfig: modelsCfg,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}
	if err := d.ReloadModelsConfig(context.Background()); err == nil {
		t.Fatal("expected an error when no models.json5 is loadable")
	}
	if c.ModelsConfig != modelsCfg {
		t.Error("failed reload must leave the live models config untouched")
	}
}
