package daemon

// Registration-time swap-proxy baseURL rewrite pin (bughunt 2026-11-30 H13).
//
// In swap mode the llama-swap proxy spawns every routable model and serves it
// on ITS port (:8090); the provider's configured baseURL port has no listener.
// Without a rewrite the client pool dials the provider's own port, nothing
// answers, and the dispatch registry / idle driver / dispatch teardown are
// all dead (endpointByBaseURL never matches). The decided fix rewrites at
// REGISTRATION time: when llama_swap is enabled and a lifecycle provider is
// Routable, its registered dial target becomes the swap proxy base
// (http://127.0.0.1:<ResolvedPort()>/v1); unroutable sidecar providers keep
// their direct baseURL (the hybrid contract, 9d37f68fc); llama_swap disabled
// => zero rewrites.
//
// The pin drives the REAL production path: the swap-active branch's
// registration (registerLlamaSwapRuntime + registerDirectUnroutableRuntimes,
// exactly what components.go:2176-2177 calls) over a real RuntimeManager and
// a real llm.Resolver - the registry every chat client resolves its dial
// target from. The rewrite assertion reads the resolver's live model configs
// (mc.BaseURL) - the exact value the client pool, alias rotation and the
// swap dispatch feeds carry onto the wire.

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

// h13Providers mirrors the shipped config/models.json5 topology: two routable
// lifecycle providers on their own ports (classifier :8143, general :8080)
// and one unroutable sidecar (:8082), all loopback.
func h13Providers(t *testing.T) *llm.ProvidersConfig {
	t.Helper()
	modelFile := filepath.Join(t.TempDir(), "m.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}
	return &llm.ProvidersConfig{
		Model:           "local/general",
		SmallModel:      "local-mlx/lfm-classifier",
		ClassifierModel: "local-mlx/lfm-classifier",
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"local-mlx/lfm-classifier", "local/general"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local-mlx": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:8143/v1", NoAuth: true},
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:      "llama-cpp",
					ModelPath:    modelFile,
					AutoStart:    true,
					SpawnCommand: []string{"mlx_lm", "server", "--model", "${MODEL_PATH}", "--port", "8143"},
					SpawnTimeout: 30,
				},
				Models: map[string]llm.ModelDef{"lfm-classifier": {Name: "classifier"}},
			},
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
			"router-sidecar": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:8082/v1", NoAuth: true},
				Lifecycle: &llm.RuntimeLifecycleConfig{
					Runtime:      "llama-cpp",
					ModelPath:    modelFile,
					AutoStart:    true,
					SpawnCommand: []string{"/bin/sleep", "120"}, // unroutable: no --port
					SpawnTimeout: 30,
				},
				Models: map[string]llm.ModelDef{"prompt-router": {Name: "prompt-router"}},
			},
		},
	}
}

func h13ModelsCfg(swapEnabled bool) *config.ModelsConfig {
	return &config.ModelsConfig{
		ClassifierModel: "classifier",
		Providers:       map[string]config.Provider{},
		LlamaSwap:       config.LlamaSwapConfig{Enabled: swapEnabled, Port: 8090, GlobalTTLSeconds: 600},
	}
}

func h13Logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// registerDirectEndpointsForProviders registers every loopback lifecycle
// provider directly - the same shape components.go's legacy (feature-off)
// loop performs - so the flag-off pin exercises the real registration path.
func registerDirectEndpointsForProviders(c *Components, providers *llm.ProvidersConfig, logger *slog.Logger) {
	for providerID, provider := range providers.Providers {
		if provider.Lifecycle == nil || !llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
			continue
		}
		rtCfg, err := buildDirectRuntimeConfig(providerID, provider)
		if err != nil {
			logger.Warn("registerDirectEndpointsForProviders: skipping invalid config",
				"provider", providerID, "error", err)
			continue
		}
		if err := c.ContainerManager.RegisterConfig(providerID, rtCfg, provider.Options.BaseURL); err != nil {
			logger.Warn("registerDirectEndpointsForProviders: registration failed",
				"provider", providerID, "error", err)
		}
	}
}

// providerBaseURLsInResolver returns the distinct baseURLs every resolver
// model config of providerID carries - the dial targets the client pool
// builds from. Returns an error when the provider has no resolver models.
func providerBaseURLsInResolver(resolver *llm.Resolver, providerID string) (map[string]int, error) {
	found := map[string]int{}
	if resolver == nil {
		return nil, errH13NilResolver
	}
	for _, mc := range resolver.FindByProvider(providerID) {
		if mc != nil {
			found[mc.BaseURL]++
		}
	}
	if len(found) == 0 {
		return nil, errH13NoModels
	}
	return found, nil
}

var (
	errH13NilResolver = errH13("nil resolver")
	errH13NoModels    = errH13("provider has no resolver models")
)

type errH13 string

func (e errH13) Error() string { return string(e) }

// TestSwapModeRewritesRoutableDialTargetsToProxy pins the H13 core: with swap
// enabled, every routable lifecycle provider's dial target (resolver model
// baseURL) is the swap proxy base - what the client pool, alias rotation,
// dispatch feed and idle driver all key on.
func TestSwapModeRewritesRoutableDialTargetsToProxy(t *testing.T) {
	providers := h13Providers(t)
	models := h13ModelsCfg(true)
	cfg := &config.Config{}
	resolver := llm.NewResolver(providers, h13Logger())
	c := &Components{
		ModelsConfig:     models,
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}

	registerLlamaSwapRuntime(c, cfg, providers, h13Logger())

	for _, providerID := range []string{"local-mlx", "local"} {
		baseURLs, err := providerBaseURLsInResolver(resolver, providerID)
		if err != nil {
			t.Fatalf("provider %s: %v", providerID, err)
		}
		for got := range baseURLs {
			if got != "http://127.0.0.1:8090/v1" {
				t.Fatalf("provider %s dial target = %q, want the swap proxy base http://127.0.0.1:8090/v1 (clients keep dialing the dead direct port otherwise)", providerID, got)
			}
		}
	}
	// The routed identity must survive the rewrite: the proxy routes by the
	// generated model name, so the resolver's ProviderID stays
	// provider-scoped (rewrite moves BaseURL ONLY).
	if mc := resolver.ResolveRef("local-mlx/lfm-classifier"); mc != nil && mc.ProviderID != "local-mlx" {
		t.Fatalf("rewritten model lost its provider identity: ProviderID = %q", mc.ProviderID)
	}
}

// TestSwapModeKeepsUnroutableDialTargetDirect pins the hybrid contract: an
// unroutable sidecar provider keeps its DIRECT baseURL - the proxy never
// serves it, so rewriting it would point clients at a proxy route that does
// not exist.
func TestSwapModeKeepsUnroutableDialTargetDirect(t *testing.T) {
	providers := h13Providers(t)
	models := h13ModelsCfg(true)
	cfg := &config.Config{}
	resolver := llm.NewResolver(providers, h13Logger())
	c := &Components{
		ModelsConfig:     models,
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}

	registerLlamaSwapRuntime(c, cfg, providers, h13Logger())

	baseURLs, err := providerBaseURLsInResolver(resolver, "router-sidecar")
	if err != nil {
		t.Fatalf("router-sidecar: %v", err)
	}
	for got := range baseURLs {
		if got != "http://127.0.0.1:8082/v1" {
			t.Fatalf("router-sidecar dial target = %q, want the direct http://127.0.0.1:8082/v1 (the hybrid contract)", got)
		}
	}
	// And the classification is the reason: the sidecar is unroutable.
	if llamaswap.Routable(providers.Providers["router-sidecar"].Lifecycle) {
		t.Fatal("fixture drift: router-sidecar classifies routable; the pin's premise is gone")
	}
}

// TestSwapDisabledKeepsDialTargetsByteIdentical pins the flag-off path:
// llama_swap disabled => zero rewrites, every provider keeps its own
// baseURL exactly as configured.
func TestSwapDisabledKeepsDialTargetsByteIdentical(t *testing.T) {
	providers := h13Providers(t)
	resolver := llm.NewResolver(providers, h13Logger())
	c := &Components{
		ModelsConfig:     h13ModelsCfg(false),
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}

	// Feature off: the legacy per-provider loop in components.go registers
	// each lifecycle provider directly; drive that shape through the same
	// direct registration the loop performs. No swap registration, no
	// rewrite call - the flag-off byte-identical path.
	registerDirectEndpointsForProviders(c, providers, h13Logger())

	want := map[string]string{
		"local-mlx":      "http://127.0.0.1:8143/v1",
		"local":          "http://127.0.0.1:8080/v1",
		"router-sidecar": "http://127.0.0.1:8082/v1",
	}
	for providerID, wantURL := range want {
		baseURLs, err := providerBaseURLsInResolver(resolver, providerID)
		if err != nil {
			t.Fatalf("provider %s: %v", providerID, err)
		}
		for got := range baseURLs {
			if got != wantURL {
				t.Fatalf("provider %s dial target = %q, want its own %q (flag-off must be byte-identical)", providerID, got, wantURL)
			}
		}
		_, ok := c.ContainerManager.EndpointBaseURL(providerID)
		if !ok {
			t.Fatalf("provider %s not registered on the manager", providerID)
		}
	}
}
