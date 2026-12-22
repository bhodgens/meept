package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B03): the tool registry, the LLM provider pool,
// the runtime backend registration, and the learning stack. Each body is the
// original block verbatim -- same statements, same order, same error semantics
// -- so boot behaviour is unchanged. The S02 stage in components_boot_stages.go
// builds the handles these stages read; later leaves add their own stages here.

import (
	"context"
	"log/slog"
	"path/filepath"
	"sort"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/learning"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/shadow/adapters"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/tools"
)

// stageS03ToolRegistryResult carries the providers config loaded AHEAD of the
// provider pool build: the pool uses it for the loopback-lifecycle set and the
// boot alias-reachability audit, and the runtime-registration stage reuses the
// same load (one LoadProvidersConfigDefault per boot).
type stageS03ToolRegistryResult struct {
	llmProvidersCfg    *llm.ProvidersConfig
	llmProvidersCfgErr error
	loopbackLifecycle  map[string]bool
}

// armToolRegistryTimeouts is the SINGLE arming site for the HI-3 registry
// tool-execution timeouts: it applies the root [tools] section of cfg onto
// reg — tools.default_timeout_secs as the registry-wide budget,
// tools.timeouts as per-name overrides. Both the boot path
// (stageS03ToolRegistry) and the reload paths (reloadConfig SIGHUP, the
// config-sync meept.json5 hook) route through this one function so boot and
// reload can never diverge in how a budget is derived.
//
// Atomicity: SetDefaultToolTimeout/SetToolTimeout each take the registry's
// mu, and Registry.Execute resolves the budget (timeoutFor) under the same
// mutex per call, so a re-arm racing a live execution either applies before
// the resolution read (new budget applies to that call) or after (the call
// completes under the old budget) — never a torn read, and never a
// cancellation of an in-flight call (re-arming only swaps the durations;
// existing derived contexts keep their old deadlines).
func armToolRegistryTimeouts(reg *tools.Registry, cfg *config.Config) {
	if reg == nil || cfg == nil {
		return
	}
	if d := cfg.Tools.DefaultToolTimeout(); d > 0 {
		reg.SetDefaultToolTimeout(d)
	} else {
		// d <= 0 (default_timeout_secs = 0 or an unset block resolving to
		// zero) disables the wrapper: the boot path skips arming when the
		// budget is absent, so the reload path must be able to DIS-arm to
		// stay symmetric.
		reg.SetDefaultToolTimeout(0)
	}
	// Whole-map swap (not per-name Set): an override that disappeared
	// from the reloaded [tools] block must stop applying — per-name sets
	// would leave the stale budget live forever (issue #263).
	overrides := make(map[string]time.Duration, len(cfg.Tools.Timeouts))
	for name := range cfg.Tools.Timeouts {
		if d, ok := cfg.Tools.ToolTimeout(name); ok {
			overrides[name] = d
		}
	}
	reg.ReplaceToolTimeouts(overrides)
}

// stageS03ToolRegistry builds the tool registry (with the HI-3 execution
// timeouts), initializes the skills and templates systems, constructs the
// shadow training manager, and loads the llm-side providers config shared by
// the provider pool and the runtime scanning below.
func stageS03ToolRegistry(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) stageS03ToolRegistryResult {
	// Create tool registry (builtin tools registered after all dependencies are available)
	c.ToolRegistry = tools.NewRegistry(logger)
	// HI-3 (leaf 03): arm the registry tool-execution timeout from the
	// root [tools] section. Shared with the reload paths through
	// armToolRegistryTimeouts so a config reload re-arms the SAME budget
	// derivation boot used (issue #263).
	armToolRegistryTimeouts(c.ToolRegistry, cfg)

	// Initialize skills system. The hot-reload watcher rides the
	// NewComponents msgBus parameter directly (leaf 03's skills/change
	// publishes need the live bus; c.msgBus is only set later in Start-time
	// employee wiring, too late for a boot-time watcher).
	if cfg.Skills.Enabled {
		c.initializeSkillsWithBus(cfg, logger, msgBus)
	}

	// Initialize templates system (shares the skills enabled flag since
	// templates use the same discovery pattern).
	c.initializeTemplates(cfg, logger)

	// Create shadow training manager early (before agent loop) so it can be injected
	if cfg.Shadow.Enabled {
		shadowCfg := convertShadowConfig(cfg.Shadow)
		shadowMgr, err := shadow.NewManager(shadow.ManagerConfig{
			Config:     shadowCfg,
			PrimaryLLM: c.LLMClient,
			Logger:     logger.With("component", "shadow"),
		})
		if err != nil {
			logger.Error("Failed to create shadow manager", "error", err)
		} else {
			c.ShadowManager = shadowMgr
			logger.Info("Shadow training manager initialized",
				"data_dir", shadowCfg.DataDir,
				"teacher_model", shadowCfg.Teacher.Model,
			)

			// Wire Ollama activator for hot-swap. The activator wraps
			// OllamaAdapter.CreateModelWithAdapter (which bakes LoRA weights
			// into a new Ollama model) behind the shadow.OllamaActivator
			// interface so the shadow manager doesn't depend on the
			// concrete adapters package.
			if shadowCfg.Adapters.Enabled && shadowCfg.Adapters.HotSwapEnabled {
				ollamaAdapter := adapters.NewOllamaAdapter(
					shadowCfg.Adapters.OllamaEndpoint, nil,
				)
				shadowMgr.SetOllamaActivator(&shadowOllamaActivator{
					adapter: ollamaAdapter,
				})
				logger.Info("Shadow hot-swap Ollama activator wired",
					"endpoint", shadowCfg.Adapters.OllamaEndpoint,
				)
			}
		}
	}

	// Load the llm-side providers config ONCE, ahead of the pool build:
	// it feeds (a) the loopback-lifecycle set that raises the
	// no-api-key skip to WARN in buildProviderConfigs, (b) the boot
	// alias-reachability audit below, and (c) the runtime-lifecycle
	// scanning further down (former lifecycleCfg load, relocated here).
	llmProvidersCfg, llmProvidersCfgErr := llm.LoadProvidersConfigDefault()
	loopbackLifecycle := map[string]bool{}
	if llmProvidersCfgErr == nil {
		for providerID, provider := range llmProvidersCfg.Providers {
			if provider.Lifecycle != nil && llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
				loopbackLifecycle[providerID] = true
			}
		}
	}

	// Hand the providers config to the pool build (loopback set + alias
	// audit) and to the runtime scanning block.
	return stageS03ToolRegistryResult{
		llmProvidersCfg:    llmProvidersCfg,
		llmProvidersCfgErr: llmProvidersCfgErr,
		loopbackLifecycle:  loopbackLifecycle,
	}
}

// stageS04Providers builds the multi-provider LLM manager when more than one
// provider is configured (OAuth registration, alias-reachability audit,
// swap-dispatch feeds, tier policy) and otherwise falls back to the single
// primary client as c.LLMProvider.
func stageS04Providers(c *Components, cfg *config.Config, logger *slog.Logger, budgetTracker *llm.Budget, loopbackLifecycle map[string]bool, llmProvidersCfg *llm.ProvidersConfig, llmProvidersCfgErr error) {
	// Create multi-provider LLM manager if multiple providers configured
	providerCount := len(c.ModelsConfig.Providers)
	if providerCount > 1 {
		providerConfigs := buildProviderConfigs(c.ModelsConfig, logger, loopbackLifecycle)
		if len(providerConfigs) > 1 {
			pmCfg := llm.ProviderManagerConfig{
				Providers: providerConfigs,
				Budget:    budgetTracker,
				Logger:    logger.With("component", "provider-manager"),
			}
			// Inject the OAuth token resolver so that providers with
			// OAuthProvider set can resolve access tokens at chat time.
			if c.TokenStore != nil {
				pmCfg.TokenResolver = c.TokenStore
			}
			pm := llm.NewProviderManager(pmCfg)
			// Quota persistence (quota-reset-resilience): block quota'd
			// credentials across requests, capped by llm.quota_retry.max_wait.
			pm.SetQuotaMaxWait(cfg.LLM.QuotaRetry.MaxWait)
			// Session affinity (session-affinity tree leaf 02): propagate
			// llm.session_affinity onto every OpenAI-compatible chatter
			// (existing and future), mirroring SetQuotaMaxWait wiring.
			pm.SetSessionAffinityConfig(&llm.AffinityConfig{
				Enabled:         cfg.LLM.SessionAffinity.Enabled,
				Header:          cfg.LLM.SessionAffinity.Header,
				AnthropicHeader: cfg.LLM.SessionAffinity.AnthropicHeader,
				IdleRelease:     cfg.LLM.SessionAffinity.IdleRelease,
				TeardownTimeout: cfg.LLM.SessionAffinity.TeardownTimeout,
			})
			// AKV payload client (context-engineering 06-03, C10): the PM
			// propagates [llm.akv] onto every OpenAI-compatible chatter
			// (existing and future), mirroring the affinity propagation.
			pm.SetAKVConfig(llm.AKVConfig{
				Enabled:         cfg.LLM.AKV.Enabled,
				K:               cfg.LLM.AKV.K,
				RepositionStart: cfg.LLM.AKV.RepositionStart,
				RepositionEvery: cfg.LLM.AKV.RepositionEvery,
			})
			// Session-endpoint preference (session-affinity tree leaf 04,
			// master Contract 4): the resolver owns the sticky map; the PM
			// reports successful serves through the single reporting seam.
			// c.LLMResolver is constructed earlier in this function, so the
			// wire is always non-nil here.
			pm.SetStickyEndpointResolver(c.LLMResolver)
			// Serving-tier policy (llm-serving-tiers leaf 01 T5 arm-up,
			// issue #82): map llm.tiers onto llm.TierPolicy and install
			// via SetTierPolicy. Disabled default installs nil - the
			// rotation stays unbounded with zero metadata change.
			applyTierPolicyToProviderManager(pm, cfg)
			c.ProviderManager = pm
			pm.SetSwapDispatchFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
				if cm := c.ContainerManager; cm != nil {
					// First arg is providerID, dropped: the swap dispatch
					// resolution keys on baseURL only (the config id never
					// matches the manager's synthetic registration).
					cm.ObserveSwapDispatch(sessionID, taskID, modelID, baseURL)
				}
			})
			pm.SetSwapCompletionFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
				if cm := c.ContainerManager; cm != nil {
					// Completion twin (same nil-guard, providerID dropped
					// the same way): fires once per request when the
					// transport lane is done producing, so the idle-TTL
					// driver's baseline covers requests outliving the TTL.
					cm.ObserveSwapCompletion(sessionID, taskID, modelID, baseURL)
				}
			})

			// llm-hop-tracing fan-out (bughunt llm-daemon F-1): the boot
			// attach above only reaches the primary OpenAI-compatible
			// client; the manager seam puts the observer on EVERY
			// chatter (Anthropic/Codex included) and on providers added
			// later (OAuth registration, AddProvider). No-op when traces
			// are disabled (otlpTraceSubs nil).
			if c.otlpTraceSubs != nil {
				pm.SetLLMCallObserver(c.otlpTraceSubs.llmCallObserver())
			}

			// Dynamically register OAuth-backed LLM providers that have
			// stored tokens but are not already in the static config.
			c.registerOAuthProviders(pm, logger)

			// Boot alias-reachability audit (2026-10-23 outage fix):
			// every alias member is checked against the ACTUAL pool
			// membership -- the registered ids from buildProviderConfigs
			// plus any dynamically OAuth-registered ones (read back
			// through GetProviderHealth, which covers AddProvider'd
			// entries). The registered map OVERRIDES the static config
			// predicate, so OAuth-only providers count as reachable.
			// Report-only: findings are Info/Warn lines, never fatal.
			if llmProvidersCfgErr == nil && llmProvidersCfg != nil {
				registered := map[string]bool{}
				for _, pc := range providerConfigs {
					registered[pc.ProviderID] = true
				}
				for _, h := range pm.GetProviderHealth() {
					if h != nil && h.ProviderID != "" {
						registered[h.ProviderID] = true
					}
				}
				findings := llm.AuditAliasReachability(llmProvidersCfg, registered)
				llm.LogAliasAudit(logger.With("component", "alias-audit"), findings)
			} else {
				logger.Debug("Skipping boot alias-reachability audit: providers config unavailable",
					"error", llmProvidersCfgErr)
			}

			c.LLMProvider = pm
			logger.Info("Multi-provider LLM manager initialized",
				"providers", len(providerConfigs),
			)
		}
	}
	// Fall back to single client if no provider manager
	if c.LLMProvider == nil && c.LLMClient != nil {
		c.LLMClient.SetSwapDispatchFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
			// llama-swap dispatch feed, SINGLE-provider topology
			// (llama-swap-runtime 03-verification/01): no ProviderManager
			// exists, so the primary client is the only dispatch choke
			// point. DISPATCH-time (not success-only) so the idle-TTL
			// unload driver and the dispatch-fed teardown registry see
			// every attempt even when the proxy 4xx/5xxes. The manager's
			// observer no-ops on non-swap providers. First arg (providerID)
			// dropped: resolution keys on baseURL only.
			if cm := c.ContainerManager; cm != nil {
				cm.ObserveSwapDispatch(sessionID, taskID, modelID, baseURL)
			}
		})
		c.LLMClient.SetSwapCompletionFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
			// Completion twin, same single-provider topology: fires once
			// per finished request (success OR error) so the idle-TTL
			// driver's baseline covers requests outliving the TTL.
			// First arg (providerID) dropped, same as dispatch.
			if cm := c.ContainerManager; cm != nil {
				cm.ObserveSwapCompletion(sessionID, taskID, modelID, baseURL)
			}
		})
		c.LLMProvider = c.LLMClient
	}
}

// stageS05Runtime registers the runtime backends on the container manager:
// the llama-swap proxy or one entry per loopback-lifecycle provider, plus the
// in-use model set StartAll gates on. Start is deliberately NOT synchronous
// here -- Run() starts runtimes in a background goroutine.
func stageS05Runtime(c *Components, cfg *config.Config, logger *slog.Logger, llmProvidersCfg *llm.ProvidersConfig, llmProvidersCfgErr error) {
	// (Runtime manager construction moved above the teardown wiring -- the
	// adapter captures the manager pointer at construction.)

	// Reuse the relocated load from above the pool build (audit + loopback
	// set) -- one LoadProvidersConfigDefault per boot, identical semantics.
	lifecycleCfg, lifecycleCfgErr := llmProvidersCfg, llmProvidersCfgErr
	if lifecycleCfgErr != nil {
		logger.Debug("No providers config available for runtime scanning", "error", lifecycleCfgErr)
	} else if ShouldUseLlamaSwap(cfg, c.ModelsConfig, lifecycleCfg) {
		// llama-swap mode (C3): ONE proxy endpoint replaces the per-provider
		// lifecycle loop for every ROUTABLE provider. Generate + atomic
		// write + RegisterConfig of the swap proxy; the in-use set gains
		// the generated model IDs inside registerLlamaSwapRuntime so
		// StartAll spawns the proxy. UNROUTABLE lifecycle providers
		// (spawn_command without a --port token: python sidecars like the
		// prompt-router) fall through to the direct registration loop
		// below — swap mode must not orphan them.
		registerLlamaSwapRuntime(c, cfg, lifecycleCfg, logger)
		registerDirectUnroutableRuntimes(c, lifecycleCfg, logger)
	} else {
		for providerID, provider := range lifecycleCfg.Providers {
			if provider.Lifecycle == nil {
				continue
			}

			// Localhost gate: only register lifecycle configs whose baseURL
			// host is a loopback address. This prevents accidental remote
			// process spawns when a user reuses a provider block for a
			// public endpoint.
			if !llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
				logger.Warn("Skipping runtime config: baseURL is not loopback",
					"provider", providerID,
					"base_url", provider.Options.BaseURL)
				continue
			}

			rtCfg, err := llm.ValidateAndNormalize(*provider.Lifecycle)
			if err != nil {
				// When the provider is configured to auto_start, the user
				// explicitly expects the runtime to come up. A validation
				// failure here will surface downstream as an opaque EOF on
				// the first chat request, so elevate to ERROR and make the
				// log line self-contained: the reader should know exactly
				// which config key to fix without grepping for context.
				msg := "Skipping invalid runtime config"
				modelPath := provider.Lifecycle.ModelPath
				if modelPath == "" && len(provider.Lifecycle.ModelPaths) > 0 {
					for _, p := range provider.Lifecycle.ModelPaths {
						modelPath = p
						break
					}
				}
				fields := []any{
					"provider", providerID,
					"auto_start", provider.Lifecycle.AutoStart,
					"model_path", modelPath,
					"error", err,
				}
				if provider.Lifecycle.AutoStart {
					msg = "Local LLM runtime skipped -- see model_path and error"
					logger.Error(msg, fields...)
				} else {
					logger.Warn(msg, fields...)
				}
				continue
			}

			baseURL := provider.Options.BaseURL
			rtCfg.EndpointKey = llm.ComputeEndpointKey(string(rtCfg.Type), baseURL)
			// Populate the authoritative model-key list from the provider's
			// models map. This lets the in-use gate match against the real
			// "provider/<model-id>" references even when the lifecycle block
			// uses the legacy singular `model_path` (which ValidateAndNormalize
			// mirrors under the synthetic "default" key in ModelPaths).
			if len(provider.Models) > 0 {
				rtCfg.ModelKeys = make([]string, 0, len(provider.Models))
				for modelID := range provider.Models {
					rtCfg.ModelKeys = append(rtCfg.ModelKeys, modelID)
				}
				sort.Strings(rtCfg.ModelKeys)
			}
			if err := c.ContainerManager.RegisterConfig(providerID, rtCfg, baseURL); err != nil {
				logger.Error("Failed to register runtime config", "provider", providerID, "error", err)
			}
		}

		// Compute the in-use model set from agent definitions and slot
		// assignments so Section 2's gate has input before StartAll runs.
		// All four slot fields are populated: model + small_model directly,
		// and classifier_model + summarizer_model (which may themselves be
		// alias names that BuildModelsInUse expands).
		agentRefs := loadAgentModelRefs(cfg, logger)
		slots := llm.ModelSlots{
			Model:           lifecycleCfg.Model,
			SmallModel:      lifecycleCfg.SmallModel,
			ClassifierModel: lifecycleCfg.ClassifierModel,
			SummarizerModel: lifecycleCfg.SummarizerModel,
			ExtractModel:    lifecycleCfg.ExtractModel,
			RefusalModel:    lifecycleCfg.RefusalModel,
			SupervisorModel: lifecycleCfg.SupervisorModel,
			DecisionModel:   lifecycleCfg.DecisionModel,
		}
		inUse := llm.BuildModelsInUse(agentRefs, slots, lifecycleCfg.ModelAliases, lifecycleCfg.DisabledProviders)
		// llama-swap union (llama-swap-runtime 03-verification): when the
		// swap endpoint is registered, its generated model IDs must survive
		// this overwrite — swapModelTargetLocked (the C4 unload/erase
		// target resolution) reads the in-use set under the llama-swap
		// provider prefix, and the plain BuildModelsInUse set keys only
		// directly-registered providers (none in swap mode).
		if cm := c.ContainerManager; cm != nil && cm.HasSwapEndpoint() {
			if inUse == nil {
				inUse = make(map[string]struct{})
			}
			for _, endpointKey := range cm.SwapEndpointKeys() {
				for _, id := range cm.LlamaSwapModelIDs(endpointKey) {
					inUse["llama-swap/"+id] = struct{}{}
				}
			}
		}
		if len(inUse) > 0 {
			c.ContainerManager.SetModelsInUse(inUse)
		}
		// LLM runtime start is intentionally NOT synchronous here.
		// Run() (daemon.go) starts runtimes in a background goroutine so a
		// slow-loading model (~90s llama.cpp warm start observed) cannot
		// delay pidfile/RPC socket readiness. Keep construction cheap:
		// registration + in-use set only.
	}
}

// stageS06Learning builds the self-improve learning pipeline and controller,
// the skill knowledge (wiki/trace) stores, the LoRA capture recorder and
// adapter registry, the skill usage tracker/writer/versioner, the result
// cache, the agent validation components, and the TT-SR rule manager.
func stageS06Learning(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
	// Create learning pipeline
	if cfg.SelfImprove.Enabled {
		lpCfg := selfimprove.DefaultLearningConfig()
		dataDir := cfg.SelfImprove.DataDir
		if dataDir == "" {
			dataDir = filepath.Join(cfg.Daemon.DataDir, "learning")
		}
		c.LearningPipeline = selfimprove.NewLearningPipeline(lpCfg, c.LLMClient, dataDir, logger.With("component", "learning"))
		// C7 gate (harness-eval leaf 08): patterns promote only from
		// judged-pass trajectories. Judgments live beside the eval run
		// records (~/.meept/eval/<id>.judgment.json); unknown or failed
		// judgments drop the pattern (unjudged rows are not lessons).
		c.LearningPipeline.SetJudgmentLoader(newEvalJudgmentLoader())
		if err := c.LearningPipeline.Initialize(context.Background()); err != nil {
			logger.Error("Failed to initialize learning pipeline", "error", err)
			c.LearningPipeline = nil
		} else {
			logger.Info("Learning pipeline initialized", "data_dir", dataDir)
		}

		// Create self-improve controller for full 5-phase cycles
		siDataPath := cfg.SelfImprove.DataDir
		if siDataPath == "" {
			siDataPath = filepath.Join(cfg.Daemon.DataDir, "selfimprove")
		}
		siCfg := selfimprove.DefaultConfig()
		siCfg.Enabled = true
		siCfg.DataPath = siDataPath
		siCfg.MaxIterationsPerCycle = cfg.SelfImprove.MaxIterationsPerCycle
		siCfg.MaxFixesPerCycle = cfg.SelfImprove.MaxFixesPerCycle
		// Map safety config fields from config to runtime SelfImprove config.
		siCfg.Safety.RequireHumanApproval = cfg.SelfImprove.Safety.RequireHumanApproval
		siCfg.Safety.RequireTestsPass = cfg.SelfImprove.Safety.RequireTestsPass
		siCfg.Safety.RequireBuildSuccess = true // sandbox Validate enforces this by default
		siCfg.Safety.ProtectedPatterns = cfg.SelfImprove.Safety.BlockedPaths
		siCfg.Safety.MaxConsecutiveFailures = 5 // use default; circuit breaker is defensive
		siCfg.Safety.MaxFailuresPerIssue = 3    // use default per-issue cap

		// FIX #0056 - Map detection config fields from schema to runtime
		siCfg.Detection.ScanPytest = cfg.SelfImprove.Detection.ScanPytest
		siCfg.Detection.ScanLint = cfg.SelfImprove.Detection.ScanLint
		siCfg.Detection.ScanTypeCheck = cfg.SelfImprove.Detection.ScanTypeCheck
		siCfg.Detection.ScanRuntimeLogs = cfg.SelfImprove.Detection.ScanRuntimeLogs
		siCfg.Detection.LogFile = cfg.SelfImprove.Detection.LogFile
		siCfg.Detection.LogLookbackHours = cfg.SelfImprove.Detection.LogLookbackHours
		siCfg.Detection.PytestArgs = cfg.SelfImprove.Detection.PytestArgs
		siCfg.Detection.MypyArgs = cfg.SelfImprove.Detection.MypyArgs
		siCfg.Detection.RuffArgs = cfg.SelfImprove.Detection.RuffArgs
		siCfg.Detection.CodeErrorPatterns = cfg.SelfImprove.Detection.CodeErrorPatterns
		siCfg.Detection.MaxCodeIssuesPerFile = cfg.SelfImprove.Detection.MaxCodeIssuesPerFile
		siCfg.Detection.DeduplicateTODOs = cfg.SelfImprove.Detection.DeduplicateTODOs

		c.SelfImproveCtrl = selfimprove.NewController(
			siCfg,
			msgBus,
			c.LLMClient,
			"",
			logger.With("component", "selfimprove"),
		)
		if err := c.SelfImproveCtrl.Initialize(context.Background()); err != nil {
			logger.Error("Failed to initialize self-improve controller", "error", err)
			c.SelfImproveCtrl = nil
		} else {
			logger.Info("Self-improve controller initialized", "data_path", siDataPath)
		}

		// Start scheduler if interval is configured
		if cfg.SelfImprove.AutoRunIntervalHours > 0 && c.SelfImproveCtrl != nil {
			interval := time.Duration(cfg.SelfImprove.AutoRunIntervalHours) * time.Hour
			c.SelfImproveSched = selfimprove.NewScheduler(
				c.SelfImproveCtrl,
				interval,
				logger.With("component", "selfimprove.scheduler"),
			)
			// Note: Scheduler.Start() is called in Components.Start(ctx) with proper context
		}
	}

	// Construct skill knowledge stores (WikiSkill raw trace layer + wiki
	// layer, arXiv:2608.27454). Runs regardless of SelfImprove.Enabled: the
	// wiki store is attached to the learning pipeline when one exists and
	// handed to the evolver below when the evolver is enabled. With
	// [skills.wiki] disabled this is a no-op (nil stores, no directories).
	c.TraceStore, c.WikiStore = wireSkillKnowledgeStores(cfg, c.LearningPipeline, logger.With("component", "skill-knowledge"))

	// Create learning capture recorder (LoRA learning pipeline).
	// Gated on both master switch and capture.enabled so operators can keep
	// adapters/training enabled while pausing passive capture.
	if cfg.Learning.Enabled && cfg.Learning.Capture.Enabled {
		ldataDir := cfg.Learning.DataDir
		if ldataDir == "" {
			ldataDir = filepath.Join(cfg.Daemon.DataDir, "learning")
		}
		cap, err := learning.NewCaptureRecorder(ldataDir)
		if err != nil {
			logger.Error("learning capture init failed", "error", err)
		} else {
			cap.Configure(cfg.Learning.Capture.IncludeTools)
			c.LearningCapture = cap
			logger.Info("learning capture initialized",
				"data_dir", ldataDir,
				"include_tools", cfg.Learning.Capture.IncludeTools,
			)
		}
	}

	// Load LoRA adapter registry for domain-routed inference (Phase 6).
	adapterRegistryPath := filepath.Join(cfg.Daemon.DataDir, "adapter_registry.json")
	if cfg.Learning.AdaptersDir != "" {
		adapterRegistryPath = filepath.Join(filepath.Dir(cfg.Learning.AdaptersDir), "adapter_registry.json")
	}
	adapterRegistry, err := llm.LoadAdapterRegistry(adapterRegistryPath)
	if err != nil {
		logger.Warn("failed to load adapter registry", "error", err, "path", adapterRegistryPath)
	} else if len(adapterRegistry.Adapters) > 0 {
		lfmLoader := llm.NewLFMLoader(cfg.Learning.Training.DefaultModel, "", logger.With("component", "lfm_loader"))
		if err := lfmLoader.LoadAllAdapters(adapterRegistry); err != nil {
			logger.Warn("failed to load adapters", "error", err)
		} else {
			c.AdapterRouter = llm.NewAdapterRouterFromLoader(lfmLoader)
			logger.Info("lora adapters loaded",
				"count", len(lfmLoader.Adapters),
				"fallback", lfmLoader.Fallback != nil,
			)
		}
	}

	// Create skill usage tracker and writer (closed-loop skill evolution).
	// Gated on cfg.Skills.Enabled (not cfg.SelfImprove.Enabled) so skill
	// tracking works even when self-improve is off.
	if cfg.Skills.Enabled {
		skillsDBPath := filepath.Join(cfg.Daemon.DataDir, "skills.db")
		tracker, err := lifecycle.NewUsageTracker(skillsDBPath, logger.With("component", "skill-usage"))
		if err != nil {
			logger.Error("Failed to create skill usage tracker", "error", err)
		} else {
			c.SkillUsageTracker = tracker
			logger.Info("Skill usage tracker initialized", "db", skillsDBPath)
		}

		skillsDir := filepath.Join(cfg.Daemon.DataDir, "skills")
		c.SkillWriter = lifecycle.NewWriter(skillsDir, logger.With("component", "skill-writer"))
		c.SkillVersioner = lifecycle.NewVersioner(skillsDir, logger.With("component", "skill-versioner"))
		if c.SkillVersioner != nil {
			c.SkillWriter.SetVersioner(c.SkillVersioner)
		}
		logger.Info("Skill writer + versioner initialized", "dir", skillsDir)
	}

	// Create result cache if enabled in config
	if cfg.Agent.Cache.Enabled {
		cacheConfig := agent.DefaultCacheConfig()

		// Override with config values if specified
		if cfg.Agent.Cache.MaxEntries > 0 {
			cacheConfig.MaxEntries = cfg.Agent.Cache.MaxEntries
		}
		if cfg.Agent.Cache.DefaultTTLSeconds > 0 {
			cacheConfig.DefaultTTL = time.Duration(cfg.Agent.Cache.DefaultTTLSeconds) * time.Second
		}
		if cfg.Agent.Cache.CleanupFreqSeconds > 0 {
			cacheConfig.CleanupFreq = time.Duration(cfg.Agent.Cache.CleanupFreqSeconds) * time.Second
		}
		if len(cfg.Agent.Cache.EnabledTools) > 0 {
			cacheConfig.EnabledTools = cfg.Agent.Cache.EnabledTools
		}

		c.ResultCache = agent.NewResultCache(cacheConfig, logger.With("component", "cache"))
		logger.Info("Result cache enabled", "max_entries", cacheConfig.MaxEntries)
	} else {
		logger.Info("Result cache disabled")
	}

	// Create agent validation components
	c.Watchdog = agent.NewWatchdog(cfg.Agent.Watchdog, logger.With("component", "watchdog"))
	logger.Info("Watchdog initialized",
		"enabled", cfg.Agent.Watchdog.Enabled,
		"timeout_min", cfg.Agent.Watchdog.TimeoutMinutes,
		"heartbeat_interval", cfg.Agent.Watchdog.HeartbeatIntervalSec,
	)

	c.HallucinationDetector = agent.NewHallucinationDetector(
		agent.DefaultHallucinationConfig(),
		logger.With("component", "hallucination-detector"),
	)
	logger.Info("Hallucination detector initialized")

	c.ArtifactManager = agent.NewArtifactManager(logger.With("component", "artifact-manager"))
	// Project root is set per-session when a project is bound, not from the
	// daemon's own CWD (which is wherever the daemon binary was launched).
	logger.Info("Artifact manager initialized")

	// Create TT-SR stream rule manager and load rules from all skills directories
	c.TTSRManager = agent.NewTTSRManager(logger)
	ttsrDirs := ttsrSkillsDirs()
	if err := c.TTSRManager.LoadRulesFromDirs(ttsrDirs); err != nil {
		logger.Warn("Failed to load TT-SR rules", "error", err)
	}
}
