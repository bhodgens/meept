package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/rpc"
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

// modelsReloadFixtureC is the boot config for the issue #603 consumer tests:
// classifier/slot refs point at local/a (max_output 1024) and the ollama
// discovery provider is configured with an explicit base URL + api key.
const modelsReloadFixtureC = `{
  "model": "local/a",
  "small_model": "local/a",
  "classifier_model": "local/a",
  "refusal_model": "local/a",
  "supervisor_model": "local/a",
  "providers": {
    "local": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59991/v1", "noAuth": true },
      "models": {
        "a": { "name": "a", "context_limit": 100, "max_output": 1024 },
        "b": { "name": "b", "context_limit": 200, "max_output": 1536 }
      }
    },
    "ollama": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59992/v1", "apiKey": "old-key", "noAuth": true },
      "models": {
        "m": { "name": "m", "context_limit": 100 }
      }
    }
  },
  "model_aliases": {
    "fast": { "models": ["local/a"] }
  }
}`

// modelsReloadFixtureD is the edited config: slots retargeted to local/b
// (max_output 1536) and the ollama base URL + api key changed.
const modelsReloadFixtureD = `{
  "model": "local/b",
  "small_model": "local/b",
  "classifier_model": "local/b",
  "refusal_model": "local/b",
  "supervisor_model": "local/b",
  "providers": {
    "local": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59991/v1", "noAuth": true },
      "models": {
        "a": { "name": "a", "context_limit": 100, "max_output": 1024 },
        "b": { "name": "b", "context_limit": 200, "max_output": 1536 }
      }
    },
    "ollama": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59993/v1", "apiKey": "new-key", "noAuth": true },
      "models": {
        "m": { "name": "m", "context_limit": 100 }
      }
    }
  },
  "model_aliases": {
    "fast": { "models": ["local/b"] }
  }
}`

// modelsReloadFixtureE configures ONLY lmstudio (explicit base URL); ollama
// is absent — the #604 gate must leave ollama without a discovery endpoint.
const modelsReloadFixtureE = `{
  "model": "lmstudio/m",
  "small_model": "lmstudio/m",
  "providers": {
    "lmstudio": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59994/v1", "noAuth": true },
      "models": {
        "m": { "name": "m", "context_limit": 100 }
      }
    }
  }
}`

// modelsReloadFixtureF configures NO discovery-capable provider (only the
// custom local provider) — every discovery endpoint must be cleared.
const modelsReloadFixtureF = `{
  "model": "local/a",
  "small_model": "local/a",
  "providers": {
    "local": {
      "api": "openai",
      "options": { "baseURL": "http://127.0.0.1:59991/v1", "noAuth": true },
      "models": {
        "a": { "name": "a", "context_limit": 100 }
      }
    }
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

// seedModelsFixture writes fixture into $MEEPT_HOME/models.json5 and returns
// the path.
func seedModelsFixture(t *testing.T, home, fixture string) string {
	t.Helper()
	path := filepath.Join(home, "models.json5")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatalf("seed models.json5: %v", err)
	}
	return path
}

// loadModelsAndProviders loads the effective models + providers configs the
// way the daemon boot does, for a test Components fixture.
func loadModelsAndProviders(t *testing.T, logger *slog.Logger) (*config.ModelsConfig, *llm.ProvidersConfig, *llm.Resolver) {
	t.Helper()
	modelsCfg, err := config.LoadModelsConfigDefault()
	if err != nil {
		t.Fatalf("load models config: %v", err)
	}
	providersCfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		t.Fatalf("load providers config: %v", err)
	}
	return modelsCfg, providersCfg, llm.NewResolver(providersCfg, logger)
}

// TestReloadModelsConfig_RestswampsChatHandlerSlotSnapshots pins issue #603
// gap 1: the global refusal_model / supervisor_model slots that ChatHandler,
// its loop manager's session clones, and the template loop captured at boot
// are re-stamped by ReloadModelsConfig — no restart.
func TestReloadModelsConfig_RestswampsChatHandlerSlotSnapshots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	seedModelsFixture(t, home, modelsReloadFixtureC)
	logger := slog.Default()

	modelsCfg, _, resolver := loadModelsAndProviders(t, logger)

	// Boot wiring: template loop carries the boot slots; a manager session
	// clone captured them through ConfigSnapshot.
	template := agent.NewAgentLoop("daemon", "")
	template.SetGlobalRefusalModel("local/a")
	template.SetGlobalSupervisorModel("local/a")
	t.Cleanup(template.Close)

	mgr := agent.NewManager(agent.ManagerConfig{})
	clone, err := mgr.GetOrCreateWired("sess-reload", t.TempDir(), template)
	if err != nil {
		t.Fatalf("GetOrCreateWired: %v", err)
	}
	t.Cleanup(clone.Close)

	chat := agent.NewChatHandler(template, nil, nil, logger)
	chat.SetAgentLoopManager(mgr)

	c := &Components{
		LLMResolver:  resolver,
		ModelsConfig: modelsCfg,
		AgentLoop:    template,
		ChatHandler:  chat,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}

	// Boot state: clone captured the OLD slots.
	if got := clone.GlobalRefusalModelSlot(); got != "local/a" {
		t.Fatalf("boot clone refusal slot = %q, want local/a", got)
	}

	seedModelsFixture(t, home, modelsReloadFixtureD)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}

	if got := template.GlobalRefusalModelSlot(); got != "local/b" {
		t.Errorf("template refusal slot after reload = %q, want local/b", got)
	}
	if got := template.GlobalSupervisorModelSlot(); got != "local/b" {
		t.Errorf("template supervisor slot after reload = %q, want local/b", got)
	}
	if got := clone.GlobalRefusalModelSlot(); got != "local/b" {
		t.Errorf("ChatHandler manager-clone refusal slot after reload = %q, want local/b", got)
	}
	if got := clone.GlobalSupervisorModelSlot(); got != "local/b" {
		t.Errorf("ChatHandler manager-clone supervisor slot after reload = %q, want local/b", got)
	}
}

// TestReloadModelsConfig_RecomputesClassificationCaps pins issue #603 gap 2:
// the classification token caps derived from ClassifierModelConfig recompute
// from the reloaded classifier model config (max_output 1024 -> 1536).
func TestReloadModelsConfig_RecomputesClassificationCaps(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	seedModelsFixture(t, home, modelsReloadFixtureC)
	logger := slog.Default()

	modelsCfg, _, resolver := loadModelsAndProviders(t, logger)

	bootCfg := &llm.ModelConfig{ProviderID: "local", ModelID: "a", MaxTokens: 1024}
	classifierClient := llm.NewClient(bootCfg)
	dispatcher := agent.NewDispatcher(agent.DispatcherConfig{
		Logger:                logger,
		ClassifierClient:      classifierClient,
		ClassifierModelConfig: bootCfg,
	})
	if cl, an := dispatcher.ClassifierTokenCaps(); cl != 1024 || an != 1024 {
		t.Fatalf("boot classification caps = (%d,%d), want (1024,1024)", cl, an)
	}

	c := &Components{
		LLMResolver:           resolver,
		ModelsConfig:          modelsCfg,
		ClassifierClient:      classifierClient,
		ClassifierModelConfig: bootCfg,
		Dispatcher:            dispatcher,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}

	seedModelsFixture(t, home, modelsReloadFixtureD)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}

	if c.ClassifierModelConfig == nil || c.ClassifierModelConfig.MaxTokens != 1536 {
		t.Fatalf("reloaded ClassifierModelConfig = %+v, want MaxTokens 1536", c.ClassifierModelConfig)
	}
	if cl, an := dispatcher.ClassifierTokenCaps(); cl != 1536 || an != 1536 {
		t.Errorf("classification caps after reload = (%d,%d), want (1536,1536)", cl, an)
	}
}

// discoveryCall records one fake discovery fetcher invocation.
type discoveryCall struct {
	baseURL string
	apiKey  string
}

// discoveryCallLog captures fake fetcher invocations per provider.
type discoveryCallLog struct {
	mu   sync.Mutex
	byID map[string][]discoveryCall
}

func newDiscoveryCallLog() *discoveryCallLog {
	return &discoveryCallLog{byID: map[string][]discoveryCall{}}
}

func (l *discoveryCallLog) fetcher(providerID string) llm.Fetcher {
	return func(_ context.Context, baseURL, apiKey string) (map[string]int, error) {
		l.mu.Lock()
		l.byID[providerID] = append(l.byID[providerID], discoveryCall{baseURL: baseURL, apiKey: apiKey})
		l.mu.Unlock()
		return map[string]int{}, nil
	}
}

func (l *discoveryCallLog) calls(providerID string) []discoveryCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]discoveryCall(nil), l.byID[providerID]...)
}

func (l *discoveryCallLog) reset() {
	l.mu.Lock()
	l.byID = map[string][]discoveryCall{}
	l.mu.Unlock()
}

// TestReloadModelsConfig_RefreshesContextDiscoveryEndpoints pins issue #603
// gap 3: a provider base_url / api key edit in models.json5 is observed by
// ContextDiscovery.Sync after ReloadModelsConfig — the fetcher receives the
// reloaded base URL and API key.
func TestReloadModelsConfig_RefreshesContextDiscoveryEndpoints(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	seedModelsFixture(t, home, modelsReloadFixtureC)
	logger := slog.Default()

	modelsCfg, providersCfg, resolver := loadModelsAndProviders(t, logger)

	discovery := llm.NewContextDiscovery(llm.ContextDiscoveryConfig{Enabled: true}, nil)
	calls := newDiscoveryCallLog()
	discovery.RegisterFetcher(llm.ProviderIDOllama, calls.fetcher(llm.ProviderIDOllama))
	discovery.RegisterFetcher(llm.ProviderIDLMStudio, calls.fetcher(llm.ProviderIDLMStudio))

	// Boot wiring (same helper components_boot_stages.go calls).
	wireContextDiscoveryEndpoints(discovery, providersCfg, logger)

	c := &Components{
		LLMResolver:      resolver,
		ModelsConfig:     modelsCfg,
		ContextDiscovery: discovery,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}

	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatalf("boot Sync: %v", err)
	}
	bootCalls := calls.calls(llm.ProviderIDOllama)
	if len(bootCalls) != 1 {
		t.Fatalf("boot ollama discovery calls = %d, want 1", len(bootCalls))
	}
	if bootCalls[0].baseURL != "http://127.0.0.1:59992/v1" || bootCalls[0].apiKey != "old-key" {
		t.Fatalf("boot ollama endpoint = %+v, want old url/key", bootCalls[0])
	}
	if got := len(calls.calls(llm.ProviderIDLMStudio)); got != 0 {
		t.Fatalf("unconfigured lmstudio fetched %d times at boot, want 0", got)
	}

	// Edit the ollama base URL + API key on disk and reload.
	seedModelsFixture(t, home, modelsReloadFixtureD)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}
	calls.reset()

	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatalf("post-reload Sync: %v", err)
	}
	after := calls.calls(llm.ProviderIDOllama)
	if len(after) != 1 {
		t.Fatalf("post-reload ollama discovery calls = %d, want 1", len(after))
	}
	if after[0].baseURL != "http://127.0.0.1:59993/v1" {
		t.Errorf("post-reload ollama baseURL = %q, want http://127.0.0.1:59993/v1", after[0].baseURL)
	}
	if after[0].apiKey != "new-key" {
		t.Errorf("post-reload ollama apiKey = %q, want new-key", after[0].apiKey)
	}
	if got := len(calls.calls(llm.ProviderIDLMStudio)); got != 0 {
		t.Errorf("unconfigured lmstudio fetched %d times after reload, want 0", got)
	}
}

// TestReloadModelsConfig_UnconfiguredProviderGetsNoDiscoveryEndpoint pins the
// issue #604 gate: a provider absent from the effective models config gets no
// discovery endpoint (Sync skips it, no failed fetch), a configured provider
// keeps its explicit user base URL, and a provider removed by a reload has its
// endpoint cleared. lmstudio is used as the configured provider and
// llama-server as the unconfigured one — neither is in the bundled defaults, so
// presence is decided purely by the user models.json5 under test.
func TestReloadModelsConfig_UnconfiguredProviderGetsNoDiscoveryEndpoint(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	seedModelsFixture(t, home, modelsReloadFixtureE)
	logger := slog.Default()

	modelsCfg, providersCfg, resolver := loadModelsAndProviders(t, logger)

	// Direct resolution view first: the gate only admits configured providers.
	if _, _, ok := resolveDiscoveryEndpoint(llm.ProviderIDLlamaServer, providersCfg); ok {
		t.Error("unconfigured llama-server resolved a discovery endpoint, want none")
	}
	lmsURL, _, ok := resolveDiscoveryEndpoint(llm.ProviderIDLMStudio, providersCfg)
	if !ok {
		t.Fatal("configured lmstudio did not resolve a discovery endpoint")
	}
	if lmsURL != "http://127.0.0.1:59994/v1" {
		t.Errorf("lmstudio discovery baseURL = %q, want the configured explicit URL", lmsURL)
	}

	discovery := llm.NewContextDiscovery(llm.ContextDiscoveryConfig{Enabled: true}, nil)
	calls := newDiscoveryCallLog()
	discovery.RegisterFetcher(llm.ProviderIDLlamaServer, calls.fetcher(llm.ProviderIDLlamaServer))
	discovery.RegisterFetcher(llm.ProviderIDLMStudio, calls.fetcher(llm.ProviderIDLMStudio))
	wireContextDiscoveryEndpoints(discovery, providersCfg, logger)

	c := &Components{
		LLMResolver:      resolver,
		ModelsConfig:     modelsCfg,
		ContextDiscovery: discovery,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}

	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatalf("boot Sync: %v", err)
	}
	if got := len(calls.calls(llm.ProviderIDLlamaServer)); got != 0 {
		t.Errorf("unconfigured llama-server fetched %d times, want 0", got)
	}
	lmsCalls := calls.calls(llm.ProviderIDLMStudio)
	if len(lmsCalls) != 1 || lmsCalls[0].baseURL != "http://127.0.0.1:59994/v1" {
		t.Errorf("configured lmstudio calls = %+v, want one call with the explicit base URL", lmsCalls)
	}

	// Reload to a config with NO discovery-capable provider: the endpoint
	// must be cleared so the syncer stops fetching from the stale URL.
	seedModelsFixture(t, home, modelsReloadFixtureF)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}
	calls.reset()
	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatalf("post-reload Sync: %v", err)
	}
	if got := len(calls.calls(llm.ProviderIDLMStudio)); got != 0 {
		t.Errorf("removed lmstudio fetched %d times after reload, want 0", got)
	}
	if got := len(calls.calls(llm.ProviderIDLlamaServer)); got != 0 {
		t.Errorf("unconfigured llama-server fetched %d times after reload, want 0", got)
	}
}

// TestReloadModelsConfig_RestswampsClassifierFailoverAlias pins issue #605:
// the classifier failover alias name captured from ModelsConfig.ClassifierModel
// at boot is re-stamped by ReloadModelsConfig on both the LLM classifier and
// the intent analyzer (no restart), and a missing classifier_model keeps the
// documented "classifier" default exactly as NewDispatcher derives it.
func TestReloadModelsConfig_RestswampsClassifierFailoverAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	seedModelsFixture(t, home, modelsReloadFixtureC)
	logger := slog.Default()

	bootModels, _, resolver := loadModelsAndProviders(t, logger)
	if bootModels.ClassifierModel != "local/a" {
		t.Fatalf("fixture boot classifier_model = %q, want local/a", bootModels.ClassifierModel)
	}

	bootCfg := &llm.ModelConfig{ProviderID: "local", ModelID: "a", MaxTokens: 1024}
	classifierClient := llm.NewClient(bootCfg)
	// Boot wiring mirror of components_boot_multagent.go: ClassifierAlias
	// comes from ModelsConfig.ClassifierModel.
	dispatcher := agent.NewDispatcher(agent.DispatcherConfig{
		Logger:                logger,
		ClassifierClient:      classifierClient,
		ClassifierModelConfig: bootCfg,
		Resolver:              resolver,
		ClassifierAlias:       bootModels.ClassifierModel,
		ClassifierModel:       bootModels.ClassifierModel,
	})
	if cl, an := dispatcher.ClassifierAliases(); cl != "local/a" || an != "local/a" {
		t.Fatalf("boot classifier aliases = (%q,%q), want (local/a,local/a)", cl, an)
	}

	c := &Components{
		LLMResolver:           resolver,
		ModelsConfig:          bootModels,
		ClassifierClient:      classifierClient,
		ClassifierModelConfig: bootCfg,
		Dispatcher:            dispatcher,
	}
	d := &Daemon{logger: logger, components: c, fullConfig: &config.Config{}}

	// Reload to fixture D: classifier_model retargeted local/a -> local/b.
	seedModelsFixture(t, home, modelsReloadFixtureD)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}
	if c.ModelsConfig == nil || c.ModelsConfig.ClassifierModel != "local/b" {
		t.Fatalf("reloaded ModelsConfig.ClassifierModel = %+v, want local/b", c.ModelsConfig)
	}
	if cl, an := dispatcher.ClassifierAliases(); cl != "local/b" || an != "local/b" {
		t.Errorf("classifier aliases after reload = (%q,%q), want (local/b,local/b)", cl, an)
	}

	// Reload to fixture F: no classifier_model -> documented "classifier"
	// default, same derivation as NewDispatcher at boot.
	seedModelsFixture(t, home, modelsReloadFixtureF)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig (no classifier_model): %v", err)
	}
	if cl, an := dispatcher.ClassifierAliases(); cl != "classifier" || an != "classifier" {
		t.Errorf("classifier aliases with empty classifier_model = (%q,%q), want (classifier,classifier)", cl, an)
	}
}

// TestReloadModelsConfig_PushesModelsConfigToReasoningHandler pins issue #605:
// rpc.ReasoningHandler captured the boot-time *config.ModelsConfig pointer;
// after ReloadModelsConfig swaps components.ModelsConfig the handler must read
// through the NEW pointer.
func TestReloadModelsConfig_PushesModelsConfigToReasoningHandler(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	seedModelsFixture(t, home, modelsReloadFixtureC)
	logger := slog.Default()

	bootModels, _, resolver := loadModelsAndProviders(t, logger)
	handler := rpc.NewReasoningHandler(nil, nil, "", bootModels, "")
	if got := handler.ModelsConfig(); got != bootModels {
		t.Fatalf("boot handler models config = %p, want %p", got, bootModels)
	}

	c := &Components{
		LLMResolver:  resolver,
		ModelsConfig: bootModels,
	}
	d := &Daemon{
		logger:           logger,
		components:       c,
		fullConfig:       &config.Config{},
		reasoningHandler: handler,
	}

	seedModelsFixture(t, home, modelsReloadFixtureD)
	if err := d.ReloadModelsConfig(context.Background()); err != nil {
		t.Fatalf("ReloadModelsConfig: %v", err)
	}
	if c.ModelsConfig == bootModels {
		t.Fatal("components.ModelsConfig pointer was not swapped on reload")
	}
	got := handler.ModelsConfig()
	if got != c.ModelsConfig {
		t.Errorf("ReasoningHandler models config = %p, want the swapped pointer %p", got, c.ModelsConfig)
	}
	if got == nil || got.Model != "local/b" || got.ClassifierModel != "local/b" {
		t.Errorf("ReasoningHandler models config content = %+v, want reloaded local/b config", got)
	}

	// Nil-safe setter guard: a nil config must not wipe the live pointer.
	handler.SetModelsConfig(nil)
	if handler.ModelsConfig() != c.ModelsConfig {
		t.Error("SetModelsConfig(nil) must keep the current models config")
	}
}
