package daemon

import (
	"log/slog"
	"os"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

// context_discovery_wiring.go — context-discovery provider endpoint resolution
// shared by daemon boot (components_boot_stages.go) and the models.json5 hot
// reload path (models_reload.go).
//
// Issue #603: discovery endpoints were resolved once at boot, so a provider
// base_url / apiKey edit in models.json5 was never seen by a live discovery
// syncer. Issue #604 (discovery default-on): wiring endpoints for providers
// the user has not configured makes the syncer issue noisy failed fetches, so
// a provider only gets an endpoint when it is configured in the EFFECTIVE
// models config.

// discoveryEndpointProviders are the providers whose endpoints the
// context-discovery syncer can fetch context lengths from. D13: OpenAI and
// Anthropic expose no context length — they never get a fetcher or endpoint.
var discoveryEndpointProviders = []string{
	llm.ProviderIDOllama,
	"openrouter",
	llm.ProviderIDLMStudio,
	llm.ProviderIDVLLM,
	llm.ProviderIDLlamaServer,
}

// resolveDiscoveryEndpoint resolves the base URL + API key a provider's
// discovery fetcher should use, from the effective providers config. ok=false
// when the provider is NOT configured in the effective models config (it then
// gets no endpoint and Sync skips it).
//
// An explicit user-configured options.baseURL always wins over the registry
// default; the API key comes from the provider's options (env expansion /
// credential overlay already applied by LoadProvidersConfigDefault), falling
// back to the registry provider's APIKeyEnvVar.
func resolveDiscoveryEndpoint(providerID string, providersCfg *llm.ProvidersConfig) (baseURL, apiKey string, ok bool) {
	if providersCfg == nil {
		return "", "", false
	}
	provider, configured := providersCfg.Providers[providerID]
	if !configured {
		return "", "", false
	}
	baseURL = strings.TrimSpace(provider.Options.BaseURL)
	def, hasDef := llm.GetProviderByID(providerID)
	if baseURL == "" && hasDef {
		baseURL = def.BaseURL
	}
	if baseURL == "" {
		return "", "", false
	}
	apiKey = provider.Options.APIKey
	if apiKey == "" && hasDef && def.APIKeyEnvVar != "" {
		apiKey = os.Getenv(def.APIKeyEnvVar)
	}
	return baseURL, apiKey, true
}

// wireContextDiscoveryEndpoints (re)resolves the context-discovery endpoint
// for every discovery-capable provider from the effective models config and
// pushes it onto the syncer via SetEndpoint.
//
//   - A provider absent from the effective models config gets NO endpoint; a
//     previously wired provider that was removed has its endpoint cleared (an
//     empty baseURL is skipped by Sync) so the live syncer never keeps
//     fetching from a stale URL.
//   - An explicit user-configured options.baseURL is kept verbatim.
//   - The local-models runtime endpoint keeps its "pending" wiring: it is a
//     synthetic runtime provider (pulled GGUFs registered through the
//     RuntimeManager), not a models.json5 provider entry, and its fetcher
//     resolves the real endpoint per sync tick, returning an empty map (no
//     network fetch) while no runtime is up.
//
// Nil discovery is a no-op. Returns the provider ids that now carry an
// endpoint (for logging/tests).
func wireContextDiscoveryEndpoints(discovery *llm.ContextDiscovery, providersCfg *llm.ProvidersConfig, logger *slog.Logger) []string {
	if discovery == nil {
		return nil
	}
	wired := make([]string, 0, len(discoveryEndpointProviders)+1)
	for _, providerID := range discoveryEndpointProviders {
		baseURL, apiKey, ok := resolveDiscoveryEndpoint(providerID, providersCfg)
		if !ok {
			discovery.SetEndpoint(providerID, "", "")
			continue
		}
		discovery.SetEndpoint(providerID, baseURL, apiKey)
		wired = append(wired, providerID)
	}
	discovery.SetEndpoint(llm.LocalModelsProviderID, "pending", "")
	wired = append(wired, llm.LocalModelsProviderID)
	if logger != nil {
		logger.Debug("context discovery endpoints wired", "providers", wired)
	}
	return wired
}
