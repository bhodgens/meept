package daemon

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// models_reload.go — models.json5 hot reload (issue #598).
//
// The daemon boots a set of models-config consumers that capture their
// resolved state once (the LLM Resolver's alias/model tables, the
// ProviderManager pool, auxiliary classifier/summarizer/extract/planner
// clients, and the llama-swap routing YAML). ReloadModelsConfig is the ONE
// seam that re-reads the effective models config (user models.json5 over
// the bundled defaults) and re-applies it to every one of them WITHOUT a
// restart. It is called from:
//
//   - reloadConfig (SIGHUP / config.reload),
//   - PUT /api/v1/config/models/structured (after a successful write),
//   - POST /api/v1/config/models (after a successful save).
//
// Behavior is unchanged when the user models.json5 is absent: the effective
// config is just the bundled defaults, exactly as at boot.

// ReloadModelsConfig re-reads models.json5 (effective config: user over
// bundled) and re-applies it to every live runtime consumer.
//
// Returns an error when either config leg fails to load or the resolver
// rejects the reload; callers must surface the failure instead of claiming
// success (HTTP handlers return a 5xx). On error no consumer is mutated:
// both config loads happen before any mutation.
func (d *Daemon) ReloadModelsConfig(_ context.Context) error {
	if d == nil || d.components == nil {
		return nil
	}
	logger := d.logger
	if logger == nil {
		logger = slog.Default()
	}
	c := d.components

	// 1. Load both config views BEFORE mutating anything.
	var freshModels *config.ModelsConfig
	if loaded, err := config.LoadModelsConfigDefault(); err == nil && loaded != nil {
		freshModels = loaded
	} else {
		// Preserve the boot-time copy when models.json5 cannot be loaded
		// (e.g. neither user file nor bundled config present): reloading
		// must not wipe the live config. The bundled fallback covers the
		// absent-user-file case inside LoadModelsConfigDefault; a true
		// load failure IS surfaced so a PUT that wrote an unloadable file
		// never reports success.
		if err == nil {
			err = fmt.Errorf("models config resolved to nil")
		}
		return fmt.Errorf("models reload: load models config: %w", err)
	}

	providersCfg, err := llm.LoadProvidersConfigDefault()
	if err != nil || providersCfg == nil {
		if err == nil {
			err = fmt.Errorf("providers config resolved to nil")
		}
		return fmt.Errorf("models reload: load providers config: %w", err)
	}

	allowOverride := false
	if d.fullConfig != nil {
		allowOverride = d.fullConfig.LLM.ContextDiscovery.AllowContextOverride
	}

	// 2. Resolver alias/model tables (same *Resolver object: auxiliary
	// clients, the decision client, context discovery, and the PM sticky
	// hook all keep their captured pointer).
	if c.LLMResolver != nil {
		if err := c.LLMResolver.Reload(providersCfg); err != nil {
			return fmt.Errorf("models reload: resolver: %w", err)
		}
		// Re-apply persisted discovered metadata onto the rebuilt model
		// set so the precedence (config > discovered > catalog) holds
		// after a reload exactly as at boot.
		if c.ModelMetadataStore != nil {
			if stored, loadErr := c.ModelMetadataStore.LoadAll(); loadErr == nil && len(stored) > 0 {
				c.LLMResolver.ApplyModelMetadata(stored, allowOverride, logger.With("component", "model-metadata"))
			} else if loadErr != nil {
				logger.Warn("models reload: stored model metadata load failed", "error", loadErr)
			}
		}
	}

	// 3. ProviderManager pool (multi-provider topology). Rebuilds the
	// provider entries/chatters from the fresh models config; preserves the
	// PM object identity and its retained settings.
	if c.ProviderManager != nil {
		loopbackLifecycle := loopbackLifecycleSet(providersCfg)
		providerConfigs := buildProviderConfigs(freshModels, logger, loopbackLifecycle)
		if len(providerConfigs) > 0 {
			if err := c.ProviderManager.Reload(providerConfigs); err != nil {
				return fmt.Errorf("models reload: provider manager: %w", err)
			}
		} else {
			logger.Warn("models reload: no provider configs resolved; keeping existing provider pool")
		}
	}

	// 4. Auxiliary clients captured a resolved ModelConfig at boot; push the
	// fresh resolution through Client.Reconfigure so their alias/model
	// changes take effect in the same process.
	classifierRef := freshModels.ClassifierModel
	if classifierRef == "" {
		classifierRef = freshModels.SmallModel
	}
	if mc := reconfigureAuxClient(c.ClassifierClient, classifierRef, c.LLMResolver, providersCfg, logger); mc != nil {
		c.ClassifierModelConfig = mc
	}
	// Issue #603: the classification token caps (and provenance model) were
	// computed once from the boot-time ClassifierModelConfig. Recompute them
	// from the reloaded classifier model config on the live classifier and
	// intent analyzer — no restart needed.
	if c.Dispatcher != nil {
		if c.ClassifierModelConfig != nil {
			c.Dispatcher.SetClassifierModelConfig(c.ClassifierModelConfig)
		}
		// Issue #605: the classifier failover alias was captured from
		// ModelsConfig.ClassifierModel at boot. Re-stamp it from the fresh
		// config so a classifier_model edit/rename applies without a restart
		// (empty keeps the boot-time "classifier" default).
		c.Dispatcher.SetClassifierAlias(freshModels.ClassifierModel)
	}
	summarizerRef := freshModels.SummarizerModel
	if summarizerRef == "" {
		summarizerRef = freshModels.SmallModel
	}
	reconfigureAuxClient(c.SummarizerClient, summarizerRef, c.LLMResolver, providersCfg, logger)
	reconfigureAuxClient(c.ExtractClient, freshModels.ExtractModel, c.LLMResolver, providersCfg, logger)
	reconfigureAuxClient(c.MemoryModelClient, freshModels.MemoryModel, c.LLMResolver, providersCfg, logger)
	reconfigureAuxClient(c.PlannerModelClient, freshModels.PlannerModel, c.LLMResolver, providersCfg, logger)
	reconfigureAuxClient(c.CriticModelClient, freshModels.CriticModel, c.LLMResolver, providersCfg, logger)
	reconfigureAuxClient(c.HostileCriticModelClient, freshModels.HostileCriticModel, c.LLMResolver, providersCfg, logger)
	// Transcript summarizer has its own slot in meept.json5; its resolved
	// client still points into models.json5, so refresh it when present.
	if c.TranscriptSummarizerClient != nil && c.Config != nil && c.Config.Transcript.SummarizeModel != "" {
		reconfigureAuxClient(c.TranscriptSummarizerClient, c.Config.Transcript.SummarizeModel, c.LLMResolver, providersCfg, logger)
	}
	// Global refusal / supervisor slots (issue #603): mirrored onto every
	// loop at wiring time and copied into per-session clones via
	// ConfigSnapshot. Re-stamp the live template loop, the ChatHandler's
	// scoped loops + loop manager, the Dispatcher's scoped loops + registry,
	// and the registry's cached specialist loops so slot changes (including a
	// slot removed from models.json5) apply without a restart.
	if c.AgentLoop != nil {
		c.AgentLoop.SetGlobalRefusalModel(freshModels.RefusalModel)
		c.AgentLoop.SetGlobalSupervisorModel(freshModels.SupervisorModel)
	}
	if c.ChatHandler != nil {
		c.ChatHandler.SetModelSlots(freshModels.RefusalModel, freshModels.SupervisorModel)
	}
	if c.Dispatcher != nil {
		c.Dispatcher.SetModelSlots(freshModels.RefusalModel, freshModels.SupervisorModel)
	}
	if c.AgentRegistry != nil {
		c.AgentRegistry.SetModelSlots(freshModels.RefusalModel, freshModels.SupervisorModel)
	}
	// Primary OpenAI-compatible client (single-provider topology and the
	// shadow/token-cache consumers that captured it at boot).
	if c.LLMClient != nil && freshModels.Model != "" {
		if mc := resolveReloadModelConfig(freshModels.Model, c.LLMResolver, providersCfg); mc != nil {
			c.LLMClient.Reconfigure(mc)
		}
	}

	// 5. Context-discovery provider endpoints (issue #603): base URLs / API
	// keys were resolved once at boot from the providers config. Re-resolve
	// and re-SetEndpoint every discovery endpoint from the freshly loaded
	// providers config so base_url / api_key edits apply without a restart
	// (and a provider removed from the config loses its endpoint; see
	// wireContextDiscoveryEndpoints for the #604 configured-provider gate).
	if c.ContextDiscovery != nil {
		wireContextDiscoveryEndpoints(c.ContextDiscovery, providersCfg, logger.With("component", "context-discovery"))
	}

	// 6. Swap the live models config pointer so dynamic readers observe the
	// fresh slots (JSON-serializable config.ModelsConfig).
	c.ModelsConfig = freshModels
	// Issue #605: the reasoning RPC handler captured the boot-time
	// *config.ModelsConfig pointer; push the swapped pointer so its
	// model-default reads observe the reloaded config.
	if d.reasoningHandler != nil {
		d.reasoningHandler.SetModelsConfig(freshModels)
	}
	if freshModels.Model != "" && d.rpc != nil {
		d.rpc.SetDefaultModel(freshModels.Model)
	}

	// 7. llama-swap routing YAML: regenerate from the fresh config
	// (best-effort, identical-bytes skip keeps unchanged configs inert).
	d.regenerateLlamaSwapConfig()

	logger.Info("models config reloaded",
		"model", freshModels.Model,
		"small_model", freshModels.SmallModel,
		"aliases", len(providersCfg.ModelAliases),
		"providers", len(providersCfg.Providers),
	)
	return nil
}

// loopbackLifecycleSet derives the loopback-lifecycle provider set the boot
// path hands to buildProviderConfigs (provider carries a lifecycle block on
// a loopback baseURL).
func loopbackLifecycleSet(providersCfg *llm.ProvidersConfig) map[string]bool {
	out := map[string]bool{}
	if providersCfg == nil {
		return out
	}
	for providerID, provider := range providersCfg.Providers {
		if provider.Lifecycle != nil && llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
			out[providerID] = true
		}
	}
	return out
}

// resolveReloadModelConfig resolves a models.json5 slot ref (alias or
// provider/model) against the freshly loaded resolver/config.
func resolveReloadModelConfig(ref string, resolver *llm.Resolver, providersCfg *llm.ProvidersConfig) *llm.ModelConfig {
	if ref == "" {
		return nil
	}
	if resolver != nil {
		if mc, err := resolver.ResolveForAlias(ref, ""); err == nil && mc != nil {
			return mc
		}
	}
	return llm.ResolveModelRef(ref, providersCfg)
}

// reconfigureAuxClient resolves ref and pushes the fresh ModelConfig onto an
// auxiliary client. Nil client/ref is a no-op; an unresolvable ref keeps the
// boot-time config (warn, never fail the reload).
func reconfigureAuxClient(client *llm.Client, ref string, resolver *llm.Resolver, providersCfg *llm.ProvidersConfig, logger *slog.Logger) *llm.ModelConfig {
	if client == nil || ref == "" {
		return nil
	}
	mc := resolveReloadModelConfig(ref, resolver, providersCfg)
	if mc == nil {
		logger.Warn("models reload: auxiliary model ref unresolvable; keeping boot config", "ref", ref)
		return nil
	}
	client.Reconfigure(mc)
	return mc
}
