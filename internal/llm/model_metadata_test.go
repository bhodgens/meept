package llm

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"
)

func testMetadataStore(t *testing.T) (*SQLiteModelMetadataStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "model_metadata.db")
	store, err := OpenModelMetadataStore(path, nil)
	if err != nil {
		t.Fatalf("open metadata store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, path
}

func TestModelMetadataStore_RoundTripAndRestart(t *testing.T) {
	store, path := testMetadataStore(t)

	now := time.Now().UTC().Truncate(time.Second)
	want := ModelMetadata{
		Provider:     "ollama",
		Model:        "llama3.2",
		ContextLimit: 131072,
		MaxOutput:    4096,
		Capabilities: []string{"tools", "vision"},
		InputCost:    1.5,
		OutputCost:   2.5,
		Source:       "discovery",
		FetchedAt:    now,
		UpdatedAt:    now,
	}
	if err := store.Upsert(want); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	all, err := store.LoadAll()
	if err != nil {
		t.Fatalf("load all: %v", err)
	}
	got, ok := all["ollama/llama3.2"]
	if !ok {
		t.Fatalf("row missing after upsert: %v", all)
	}
	if got.ContextLimit != want.ContextLimit || got.MaxOutput != want.MaxOutput ||
		got.InputCost != want.InputCost || got.OutputCost != want.OutputCost ||
		got.Source != want.Source {
		t.Errorf("row mismatch: got %+v want %+v", got, want)
	}
	if len(got.Capabilities) != 2 || got.Capabilities[0] != "tools" || got.Capabilities[1] != "vision" {
		t.Errorf("capabilities = %v, want [tools vision]", got.Capabilities)
	}
	if !got.FetchedAt.Equal(now) {
		t.Errorf("fetched_at = %v, want %v", got.FetchedAt, now)
	}

	// Additive upsert: a context-only refresh keeps max_output/capabilities/
	// pricing from the earlier row and updates only context.
	if err := store.Upsert(ModelMetadata{
		Provider: "ollama", Model: "llama3.2", ContextLimit: 32768, Source: "discovery",
	}); err != nil {
		t.Fatalf("additive upsert: %v", err)
	}
	all, err = store.LoadAll()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got = all["ollama/llama3.2"]
	if got.ContextLimit != 32768 {
		t.Errorf("context = %d, want 32768", got.ContextLimit)
	}
	if got.MaxOutput != 4096 || len(got.Capabilities) != 2 || got.InputCost != 1.5 || got.OutputCost != 2.5 {
		t.Errorf("additive upsert erased prior fields: %+v", got)
	}

	// Restart simulation: a NEW store instance over the same file reads the
	// persisted rows.
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	restarted, err := OpenModelMetadataStore(path, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = restarted.Close() }()
	loaded, err := restarted.LoadAll()
	if err != nil {
		t.Fatalf("restart load: %v", err)
	}
	row, ok := loaded["ollama/llama3.2"]
	if !ok || row.ContextLimit != 32768 || row.MaxOutput != 4096 {
		t.Fatalf("persisted row lost across restart: %+v", loaded)
	}
}

func TestModelMetadata_NilSafeStore(t *testing.T) {
	var nilStore *SQLiteModelMetadataStore
	if err := nilStore.Upsert(ModelMetadata{Provider: "p", Model: "m", ContextLimit: 1}); err != nil {
		t.Errorf("nil Upsert = %v, want nil", err)
	}
	if all, err := nilStore.LoadAll(); err != nil || len(all) != 0 {
		t.Errorf("nil LoadAll = %v, %v; want empty,nil", all, err)
	}
	if err := nilStore.Close(); err != nil {
		t.Errorf("nil Close = %v, want nil", err)
	}
}

func metadataResolverFixture(t *testing.T, contextLimit, maxOutput int, marks map[string]ModelExplicit) *Resolver {
	t.Helper()
	cfg := &ProvidersConfig{
		ExplicitModels: marks,
		Providers: map[string]ProviderConfig{
			"prov": {
				Options: ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1/v1"},
				Models: map[string]ModelDef{
					"m": {ContextLimit: contextLimit, MaxOutput: maxOutput},
				},
			},
		},
	}
	return NewResolver(cfg, slog.Default())
}

func TestModelMetadata_BlankConfigBackfill(t *testing.T) {
	resolver := metadataResolverFixture(t, 0, 0, nil)
	stored := map[string]ModelMetadata{
		"prov/m": {
			Provider: "prov", Model: "m",
			ContextLimit: 1_000_000, MaxOutput: 8192,
			Capabilities: []string{"tools"}, InputCost: 1.0, OutputCost: 2.0,
			Source: "discovery",
		},
	}
	resolver.ApplyModelMetadata(stored, false, slog.Default())
	m := resolverModelByKey(t, resolver, "prov/m")
	if m.ContextLimit != 1_000_000 {
		t.Errorf("blank context not backfilled: %d", m.ContextLimit)
	}
	if m.MaxTokens != 8192 {
		t.Errorf("blank max_output not backfilled: %d", m.MaxTokens)
	}
	if !m.Capabilities["tools"] {
		t.Errorf("blank capabilities not backfilled: %v", m.Capabilities)
	}
	if m.CostPerMillionInput != 1.0 || m.CostPerMillionOutput != 2.0 {
		t.Errorf("blank pricing not backfilled: %f/%f", m.CostPerMillionInput, m.CostPerMillionOutput)
	}
}

func TestModelMetadata_ConfigOverridesDatabase(t *testing.T) {
	// Pinned example from issue #599: discovered context 1_000_000 but config
	// sets 500_000_000 -> effective 500_000_000 (explicit config ALWAYS wins).
	resolver := metadataResolverFixture(t, 500_000_000, 16000, nil)
	stored := map[string]ModelMetadata{
		"prov/m": {Provider: "prov", Model: "m", ContextLimit: 1_000_000, MaxOutput: 4096, Source: "discovery"},
	}
	for _, override := range []bool{false, true} {
		resolver.ApplyModelMetadata(stored, override, slog.Default())
		m := resolverModelByKey(t, resolver, "prov/m")
		if m.ContextLimit != 500_000_000 {
			t.Errorf("override=%v: context = %d, want 500000000 (explicit config wins)", override, m.ContextLimit)
		}
		if m.MaxTokens != 16000 {
			t.Errorf("override=%v: max_output = %d, want 16000 (explicit config wins)", override, m.MaxTokens)
		}
	}
}

func TestModelMetadata_BuiltinDefaultYieldsUnderOverride(t *testing.T) {
	// A non-zero value NOT declared explicitly in the user models.json5 is a
	// bundled built-in default: discovered metadata replaces it under
	// allow_context_override=true, which ships as the default since issue
	// #604 (2027-01-01), so detected metadata beats built-in defaults out
	// of the box. override=false remains a meaningful opt-out that pins
	// bundled defaults.
	marks := map[string]ModelExplicit{} // non-nil: nothing explicit
	resolver := metadataResolverFixture(t, 4096, 1024, marks)
	stored := map[string]ModelMetadata{
		"prov/m": {Provider: "prov", Model: "m", ContextLimit: 1_000_000, MaxOutput: 8192, Source: "discovery"},
	}

	resolver.ApplyModelMetadata(stored, false, slog.Default())
	m := resolverModelByKey(t, resolver, "prov/m")
	if m.ContextLimit != 4096 || m.MaxTokens != 1024 {
		t.Errorf("override=false: bundled defaults must stand on opt-out, got context=%d max=%d", m.ContextLimit, m.MaxTokens)
	}

	resolver.ApplyModelMetadata(stored, true, slog.Default())
	m = resolverModelByKey(t, resolver, "prov/m")
	if m.ContextLimit != 1_000_000 || m.MaxTokens != 8192 {
		t.Errorf("override=true (shipped default): discovered should replace built-in defaults, got context=%d max=%d", m.ContextLimit, m.MaxTokens)
	}
}

// TestModelMeta_DefaultOnPrecedence pins the issue #604 effective-metadata
// chain on the structured surface: explicit models.json5 value > discovered
// metadata > bundled/built-in/catalog defaults, with allow_context_override
// shipping true and explicit values never yielding.
func TestModelMeta_DefaultOnPrecedence(t *testing.T) {
	cfg := &ProvidersConfig{
		ExplicitModels: map[string]ModelExplicit{
			"prov/explicit": {ContextLimit: true},
		},
		Providers: map[string]ProviderConfig{
			"prov": {
				Models: map[string]ModelDef{
					"explicit": {ContextLimit: 500_000_000},
					"bundled":  {ContextLimit: 4096},
					"blank":    {},
				},
			},
		},
	}
	stored := map[string]ModelMetadata{
		"prov/explicit": {Provider: "prov", Model: "explicit", ContextLimit: 1_000_000, Source: "discovery"},
		"prov/bundled":  {Provider: "prov", Model: "bundled", ContextLimit: 1_000_000, Source: "discovery"},
		"prov/blank":    {Provider: "prov", Model: "blank", ContextLimit: 1_000_000, Source: "discovery"},
	}

	// Shipped default (allow_context_override=true): discovered beats
	// bundled defaults; the explicit config value still wins.
	on := BuildModelMeta(cfg, stored, true)
	if got := on["prov/explicit"]; got.ContextLimit != 500_000_000 || got.ContextSource != ContextSourceConfig {
		t.Errorf("override=true explicit = %+v, want {500000000 config}", got)
	}
	if got := on["prov/bundled"]; got.ContextLimit != 1_000_000 || got.ContextSource != ContextSourceDiscovered {
		t.Errorf("override=true bundled = %+v, want {1000000 discovered}", got)
	}
	if got := on["prov/blank"]; got.ContextLimit != 1_000_000 || got.ContextSource != ContextSourceDiscovered {
		t.Errorf("override=true blank = %+v, want {1000000 discovered}", got)
	}

	// Opt-out: bundled default stands; explicit still wins; blank still fills.
	off := BuildModelMeta(cfg, stored, false)
	if got := off["prov/explicit"]; got.ContextLimit != 500_000_000 || got.ContextSource != ContextSourceConfig {
		t.Errorf("override=false explicit = %+v, want {500000000 config}", got)
	}
	if got := off["prov/bundled"]; got.ContextLimit != 4096 || got.ContextSource != ContextSourceConfig {
		t.Errorf("override=false bundled = %+v, want {4096 config}", got)
	}
	if got := off["prov/blank"]; got.ContextLimit != 1_000_000 || got.ContextSource != ContextSourceDiscovered {
		t.Errorf("override=false blank = %+v, want {1000000 discovered}", got)
	}
}

func TestContextDiscovery_PersistAndFailureKeepsRows(t *testing.T) {
	store, _ := testMetadataStore(t)
	cfg := &ProvidersConfig{
		Providers: map[string]ProviderConfig{
			"prov": {
				Options: ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1/v1"},
				Models:  map[string]ModelDef{"m": {}},
			},
		},
	}
	resolver := NewResolver(cfg, slog.Default())
	discovery := NewContextDiscovery(ContextDiscoveryConfig{Enabled: true}, nil)
	discovery.SetResolver(resolver)
	discovery.SetMetadataStore(store)
	discovery.SetEndpoint("prov", "http://endpoint.invalid", "")
	var failMu sync.Mutex
	fail := false
	discovery.RegisterFetcher("prov", func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
		failMu.Lock()
		defer failMu.Unlock()
		if fail {
			return nil, fmt.Errorf("provider down")
		}
		return map[string]int{"prov/m": 1_000_000}, nil
	})

	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if rows["prov/m"].ContextLimit != 1_000_000 {
		t.Fatalf("fetched value not persisted: %+v", rows)
	}

	// Discovery failure: previous stored rows survive and the resolver keeps
	// the last-known metadata.
	failMu.Lock()
	fail = true
	failMu.Unlock()
	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatalf("failed fetch must not fail Sync: %v", err)
	}
	rows, err = store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if rows["prov/m"].ContextLimit != 1_000_000 {
		t.Fatalf("failed discovery erased stored row: %+v", rows)
	}
	if got := resolverModelByKey(t, resolver, "prov/m").ContextLimit; got != 1_000_000 {
		t.Fatalf("resolver lost discovered context after failure: %d", got)
	}
}

func TestContextDiscovery_DisabledZeroWrites(t *testing.T) {
	store, path := testMetadataStore(t)
	discovery := NewContextDiscovery(ContextDiscoveryConfig{Enabled: false}, nil)
	discovery.SetMetadataStore(store)
	discovery.SetEndpoint("prov", "http://endpoint.invalid", "")
	var calls int
	var mu sync.Mutex
	discovery.RegisterFetcher("prov", func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return map[string]int{"prov/m": 1234}, nil
	})
	if err := discovery.Sync(context.Background()); err != nil {
		t.Fatalf("disabled sync = %v", err)
	}
	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 0 {
		t.Errorf("disabled discovery performed %d network fetches, want 0", got)
	}
	rows, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("disabled discovery wrote %d rows, want 0: %+v", len(rows), rows)
	}
	if path == "" {
		t.Fatal("model metadata store path is empty")
	}
}

func TestResolverReload_ModelsConfigHotReload(t *testing.T) {
	logger := slog.Default()
	cfgA := &ProvidersConfig{
		Model:      "prov/a",
		SmallModel: "prov/a",
		Providers: map[string]ProviderConfig{
			"prov": {
				Options: ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1/v1"},
				Models: map[string]ModelDef{
					"a": {ContextLimit: 100},
				},
			},
		},
		ModelAliases: map[string]ModelAliasEntry{
			"fast": {Models: []string{"prov/a"}},
		},
	}
	resolver := NewResolver(cfgA, logger)
	if got := resolverModelByKey(t, resolver, "prov/a").ContextLimit; got != 100 {
		t.Fatalf("boot context = %d, want 100", got)
	}
	if _, err := resolver.ResolveForAlias("fast", ""); err != nil {
		t.Fatalf("boot alias fast: %v", err)
	}

	cfgB := &ProvidersConfig{
		Model:      "prov/b",
		SmallModel: "prov/b",
		Providers: map[string]ProviderConfig{
			"prov": {
				Options: ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1/v1"},
				Models: map[string]ModelDef{
					"a": {ContextLimit: 100},
					"b": {ContextLimit: 200},
				},
			},
		},
		ModelAliases: map[string]ModelAliasEntry{
			"fast": {Models: []string{"prov/b"}},
			"new":  {Models: []string{"prov/a"}},
		},
	}
	if err := resolver.Reload(cfgB); err != nil {
		t.Fatalf("reload: %v", err)
	}
	resolved, err := resolver.ResolveForAlias("fast", "")
	if err != nil {
		t.Fatalf("alias fast after reload: %v", err)
	}
	if resolved.ModelID != "b" {
		t.Errorf("alias fast resolved %q, want b (reloaded alias table)", resolved.ModelID)
	}
	if !resolver.HasAlias("new") {
		t.Error("alias new missing after reload")
	}
	if resolver.DefaultModel() == nil || resolver.DefaultModel().ModelID != "b" {
		t.Errorf("default model not reloaded: %+v", resolver.DefaultModel())
	}
}

func TestProviderManagerReload(t *testing.T) {
	pm := NewProviderManager(ProviderManagerConfig{
		Providers: []*ModelConfig{
			{ProviderID: "p1", ModelID: "m1", BaseURL: "http://127.0.0.1:1/v1", APIKey: "test-key-1"},
			{ProviderID: "p2", ModelID: "m2", BaseURL: "http://127.0.0.1:2/v1", APIKey: "test-key-2"},
		},
	})
	if pm.ProviderCount() != 2 {
		t.Fatalf("boot provider count = %d, want 2", pm.ProviderCount())
	}
	if err := pm.Reload([]*ModelConfig{
		{ProviderID: "p1", ModelID: "m3", BaseURL: "http://127.0.0.1:1/v1", APIKey: "test-key-1"},
		{ProviderID: "p3", ModelID: "m4", BaseURL: "http://127.0.0.1:3/v1", APIKey: "test-key-3"},
	}); err != nil {
		t.Fatalf("pm reload: %v", err)
	}
	if pm.ProviderCount() != 2 {
		t.Fatalf("after reload provider count = %d, want 2", pm.ProviderCount())
	}
	var ids, models []string
	for _, h := range pm.GetProviderHealth() {
		ids = append(ids, h.ProviderID)
	}
	sort.Strings(ids)
	if len(ids) != 2 || ids[0] != "p1" || ids[1] != "p3" {
		t.Errorf("provider ids after reload = %v, want [p1 p3]", ids)
	}
	for _, e := range pm.providers {
		models = append(models, e.Config.ModelID)
	}
	sort.Strings(models)
	if len(models) != 2 || models[0] != "m3" || models[1] != "m4" {
		t.Errorf("provider models after reload = %v, want [m3 m4]", models)
	}
}
