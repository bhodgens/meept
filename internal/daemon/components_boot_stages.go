package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B01). Each body is the original block verbatim --
// same statements, same order, same error semantics -- so boot behaviour is
// unchanged. Later leaves append their own stageNN funcs here; the shell leaf
// (B12) relocates the groups into components_boot_*.go shards.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/gatecapture"
	"github.com/bhodgens/meept/internal/groups"
	"github.com/bhodgens/meept/internal/jevgate"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory/vector"
	"github.com/bhodgens/meept/internal/metrics"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// stageS00Prologue is the constructor prologue: it arms the Components lifecycle
// context, builds the ONE shared spill service, validates the [security.groups]
// config and builds its resolver/overrides seam, wires OTLP metrics + traces,
// and installs the env-script resolvers.
//
// It returns the two handles that cross into later stages: spillSvc (every
// digest/spill consumer) and groupsResolver (tool filtering + loop resolution).
func stageS00Prologue(c *Components, ctx context.Context, cfg *config.Config, msgBus *bus.MessageBus, logger *slog.Logger) (*llm.SpillService, *groups.Resolver, error) {
	c.ctx, c.cancel = context.WithCancel(ctx)

	// Single shared SpillService for every digest/spill consumer (issue
	// #238): the type carries only immutable config (root override +
	// logger; spill.go: "No goroutines, no locks: every Spill call is
	// independent file I/O"), so one instance is safe to share. Hoisted
	// above the earliest use so the template loop, the registry
	// config, and the shell tool all see the same handle. Never nil.
	spillSvc := llm.NewSpillService("")

	// Agent-groups boot hook (leaf 02, task T4): structural validation of
	// the [security.groups] section BEFORE any component wiring — a
	// cyclic group chain or dangling policy reference fails boot with a
	// named defect (fail closed). Leaf 04 extends the same hook with the
	// C6 live-registry tool-name leg. The registry is built just below
	// (tools.NewRegistry), but the LIVE check does NOT run here: since
	// commit 479666b7 it lives in Components.Start, AFTER every
	// registration path has returned (builtin, scheduler, ledger,
	// platform, employee messaging, voice). A construction-time check
	// would reject policy tool names that are only registered later in
	// Start (a real false positive), so Start is the single leg that can
	// see the fully-populated registry — that order constraint is why
	// NewComponents deliberately leaves the C6 leg inert.
	if err := validateGroupsConfig(cfg); err != nil {
		logger.Error("FATAL: groups config invalid", "error", err)
		return nil, nil, err
	}

	// Groups resolver (agent-groups leaf 04): built ONCE from the loaded
	// config and shared by the registry (loop resolution records + the
	// filterTools dispatch intersection). The normalizer injects the
	// agent-grant vocabulary ("shell_execute" -> "shell") so
	// internal/groups never imports internal/agent.
	//
	// Time-boxed overrides (agent-groups leaf 07, C8): the reader loads
	// $MEEPT_HOME/group_overrides.json5 at boot with its clock injected
	// (EnvGroupsNow: MEEPT_GROUPS_NOW for the e2e gate, wall-clock in
	// production). A malformed FILE or entry FAILS BOOT (named error,
	// fail-closed — same posture as validateGroupsConfig); expired
	// entries are skipped with ONE Warn. The loaded set feeds the
	// resolver's per-subject ExtraAllowsFor seam: deny still beats
	// override and the spec stays the ceiling (resolve.go owns that
	// precedence). The seam answers through the QUERY clock each
	// resolution, so entries expire mid-window without a resolver
	// rebuild.
	groupsOverrides, groupsErr := groups.LoadOverrides(groupsOverridesPath(), groups.OverrideLoadOptions{
		Now:  EnvGroupsNow,
		Warn: func(msg string) { logger.Warn(msg) },
	})
	if groupsErr != nil {
		logger.Error("FATAL: groups overrides invalid", "error", groupsErr)
		return nil, nil, groupsErr
	}
	groupsResolver := groups.NewResolver(
		groupsPoliciesFromConfig(cfg.Security.Groups.Policies),
		groupsBindingsFromConfig(cfg.Security.Groups.Bindings),
		cfg.Security.Groups.DefaultManaged,
		&groups.ResolverOptions{
			NormalizeToolName: agent.CanonicalToolName,
			ExtraAllowsFor: func(subject string) []string {
				return groupsOverrides.AllowsFor(subject, EnvGroupsNow())
			},
		},
	)

	// OTLP metrics export (metrics.otlp) -- opt-in, default OFF. The knob
	// is read here, BEFORE construction, so there is no construction-baked
	// config seam: Enabled gates the constructor entirely. Disabled boots
	// log exactly one Warn line and construct nothing (zero steady-state
	// noise, zero goroutines). Enabled boots construct the exporter with
	// the stdlib HTTP JSON sink and Start() it immediately; shutdown is
	// handled in stopComponents.
	c.wireOTLPExporter(logger)

	// OTLP trace export (metrics.otlp_traces, leaf 07-langfuse-sink) --
	// opt-in, default OFF, same posture. Enabled boots also subscribe the
	// span producer to turn.terminal (typed) + task.step_completed (raw);
	// disabled boots construct nothing at all (zero network activity).
	// Leaf 03: the LLM-call observer attaches LATER, right after the llm
	// client exists (below, after SetUsageStore wiring) -- the client is
	// not constructed yet here. c.otlpTraceSubs carries the producer.
	c.TraceExporter, _, c.otlpTraceSubs = wireOTLPTraces(cfg.Metrics.OTLPTraces, msgBus, nil, logger)

	// Install the env-script resolver for config expansion (see
	// internal/llm/envscript.go): process env first, then the executable
	// `env` script in the meept home. Must happen BEFORE the first
	// LoadProvidersConfig so expansion at boot consults the script. The
	// script is never synced (config-sync refuses it -- remote code execution
	// at boot).
	llm.SetEnvScriptResolver(llm.NewEnvScriptResolver())
	// Credential-store overlay (design C3, issue #574): a key stored in
	// $MEEPT_HOME/credentials.json wins over process env and the env script
	// when providers are loaded. A missing or unreadable store is not fatal:
	// warn and keep the env-only resolution.
	if credStore, err := llm.NewCredentialStore(config.MeeptHome()); err != nil {
		logger.Warn("failed to open credential store; provider keys fall back to env",
			"error", err)
	} else {
		llm.SetCredentialStore(credStore)
	}
	// Same seam for the CONFIG package's expander (internal/config
	// cannot import internal/llm — cycle via tools/mcp): without this,
	// models.json5 apiKey references expanded via plain os.LookupEnv only
	// and a daemon launched outside a sourcing shell (zsh/GUI/launchd)
	// booted with EMPTY provider keys (HTTP 401 "Token not provided",
	// callbrief AgnesAI failure 2026-12-02). *llm.envScriptResolver
	// satisfies config.EnvVarResolver structurally.
	config.SetEnvVarResolver(llm.NewEnvScriptResolver())
	return spillSvc, groupsResolver, nil
}

// stageS01ModelsSecurity loads the models configuration (fail explicitly when it
// is missing), initializes the shared OAuth token store + refresh manager, and
// constructs the security checker, the security orchestrator, and the
// per-session fence posture.
func stageS01ModelsSecurity(c *Components, cfg *config.Config, logger *slog.Logger, modelsCfg []*config.ModelsConfig) error {
	// Load models configuration - fail explicitly if not found
	var configPath string
	var err error
	if len(modelsCfg) > 0 && modelsCfg[0] != nil {
		c.ModelsConfig = modelsCfg[0]
		configPath = "<injected>"
	} else {
		c.ModelsConfig, configPath, err = loadModelsConfigWithPath(logger)
		if err != nil {
			logger.Error("FATAL: Failed to load models configuration",
				"error", err,
				"searched_paths", []string{"config/models.json5", "~/.meept/models.json5"},
				"hint", "Copy config/models.json5 to ~/.meept/models.json5 or run daemon from project directory",
			)
			return fmt.Errorf("models configuration required: %w", err)
		}
	}
	c.ModelsConfigPath = configPath
	logger.Info("Loaded models configuration",
		"path", configPath,
		"default_model", c.ModelsConfig.Model,
		"small_model", c.ModelsConfig.SmallModel,
		"providers", getProviderNames(c.ModelsConfig),
	)

	// Initialize shared OAuth token store and refresh manager.
	// This must happen before LLM client creation so that the TokenResolver
	// can be injected into the provider manager for OAuth-backed endpoints.
	c.initializeOAuth(cfg, logger)

	// Create security checker
	secCfg := security.Config{
		AllowedPaths:                cfg.Security.AllowedPaths,
		BlockedPaths:                cfg.Security.BlockedPaths,
		BlockFinancial:              cfg.Security.BlockFinancial,
		RequireConfirmationHigh:     cfg.Security.RequireConfirmationHigh,
		RequireConfirmationCritical: cfg.Security.RequireConfirmationCritical,
	}
	// #304: arm the base-rule confirmation gate. The daemon ALWAYS wires
	// the HITL confirm sink (wireConfirmSink -> tool_calls.confirm +
	// attention feed), so a NeedsConfirm verdict parks as an
	// operator-resolvable pending call instead of hard-denying — the
	// precondition that made this flag dangerous (defaultSendConfirmAutoPass
	// keeps reply_to_user/ask/exit_plan_mode flowing; ask/exit_plan_mode
	// park harmlessly and the model's turn ends with an actionable
	// message) no longer holds.
	secCfg.RequireConfirmSendActions = cfg.Security.RequireConfirmSendActions
	// C5 file backstop (agent-groups 03-mutation-gate): arm the
	// groups-backstop stage when default_managed=true so non-admin agents
	// are denied file/shell access to the users store, agent definitions,
	// and the groups config section. Carried by ConfigSnapshot into every
	// per-session checker clone. admin_agents drive the admin exemption.
	if cfg.Security.Groups.DefaultManaged {
		admins := make(map[string]struct{}, len(cfg.Security.Groups.AdminAgents))
		for _, a := range cfg.Security.Groups.AdminAgents {
			if a != "" {
				admins[a] = struct{}{}
			}
		}
		secCfg.GroupsBackstop = security.GroupsBackstopConfig{
			Enabled:     true,
			Home:        config.MeeptHome(),
			UsersFile:   cfg.MultiUser.UsersFile,
			AdminAgents: admins,
		}
		logger.Info("groups backstop armed (default_managed=true)",
			"admin_agents", cfg.Security.Groups.AdminAgents,
			"users_file", cfg.MultiUser.UsersFile)
	}
	c.SecurityChecker = security.NewPermissionChecker(secCfg)

	// Create security orchestrator for input sanitization, output monitoring, and shell scanning
	c.SecurityOrchestrator = createSecurityOrchestrator(cfg, logger)

	// Fence sandboxing (agent-groups leaf 01): there is NO shared mutable
	// FenceChecker anymore. Every session-scoped loop gets a FRESH,
	// session-owned fence instance (rooted at the session's working
	// directory) injected at loop-creation time via the factory below;
	// enforcement itself is the central FenceStage inside
	// pkg/security.PermissionChecker.CheckPermissionForAgent.
	// c.FenceChecker stays nil (kept for compile compatibility of
	// out-of-tree embedders).
	return nil
}

// stageS02LLMResult carries the LLM-stack handles that later stages read: the
// shared embedding provider (semantic cache tier + memory stack), the budget
// tracker (provider manager, status handler, chat handler, voice supervisor),
// the decision gate (hook wiring) with its shared gate-capture store, and the
// shared decision client (ACP permission lane).
type stageS02LLMResult struct {
	embedder       vector.Provider
	budgetTracker  *llm.Budget
	decisionGate   *builtin.DecisionGateHook
	gateCap        *gateCaptureStore
	decisionClient acp.Decisioner
}

// stageS02LLM builds the whole LLM stack: the shared embedding provider, the
// budget tracker, the token + semantic cache tiers, c.LLMClient (failure
// policy, session affinity, AKV, adaptive pacing), the resolver, the
// decision-model gate + gate-capture store + JeV score gate + shared decision
// client, the pricing syncer, the runtime manager, the teardown coordinator,
// context discovery, the routing logger, the posture scanner, and every
// auxiliary slot client (classifier, summarizer, transcript summarizer,
// extract, memory, planner, critic, hostile critic).
//
// A nil models configuration stays FATAL here, exactly as the inline block was;
// the caller returns the error unchanged.
func stageS02LLM(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) (stageS02LLMResult, error) {
	// Create LLM client with budget tracking
	// Semantic cache tier wiring (llm-serving-tiers leaf 02 T5,
	// wiring-followups-final leaf 05): the ONE shared embedding provider
	// is hoisted ahead of the client build so the semantic cache tier and
	// the memory-stack blocks below reuse the SAME handle - never a
	// duplicate vector.NewProviderFromConfig construction.
	var embedder vector.Provider
	if cfg.Memory.Embeddings.Enabled {
		emb, embErr := vector.NewProviderFromConfig(cfg.Memory.Embeddings)
		if embErr != nil {
			logger.Warn("Failed to create embedding provider, vector search disabled", "error", embErr)
		} else {
			embedder = emb
		}
	}
	llmCfg := createLLMConfig(c.ModelsConfig, logger)
	var budgetTracker *llm.Budget
	// Decision-model irreversibility gate (decision-model leaf 03). Built in
	// the resolver block below when decision_gate_enabled; registered onto
	// the hook registry at the hook-wiring block. Nil = feature off.
	var decisionGate *builtin.DecisionGateHook
	// Gate capture store (jev-command-gate leaf 02, Contract C4): the
	// two-chokepoint capture sink. Built lazily below when EITHER chokepoint
	// source exists (a decision gate OR a shell permission table); nil =
	// capture disabled, every consumer nil-guards. Open failure is logged
	// and degrades to no capture - never blocks boot.
	var gateCap *gateCaptureStore
	// JeV command-score gate (jev-command-gate leaf 01 T5 + wiring-gap
	// leaf 04, issue #87). Built in the resolver block below ONLY when
	// [security.jev_command_gate].enabled; registered onto the hook
	// registry at the hook-wiring block. Nil = feature off (the opt-in
	// default) -- construction and registration both no-op.
	var jevScoreGate *jevgate.ScoreGateHook
	// Shared decision-model client (acp-permission-decision leaf 03,
	// Contract C): ONE *llm.DecisionClient instance serves both consumers --
	// the tool-call gate hook above and the ACP permission lane below --
	// constructed in the resolver block when EITHER is enabled. The
	// interface type holds *llm.DecisionClient (satisfies both seams); nil
	// when neither consumer needs it (zero overhead, no slot resolved).
	var decisionClient acp.Decisioner
	// providersCfg loaded for the resolver is hoisted so the context-discovery
	// endpoint gating below (issue #604) resolves endpoints from the SAME
	// effective models config shape. Nil when the load failed (discovery then
	// wires no provider endpoint at all — Sync skips them).
	var discoveryProvidersCfg *llm.ProvidersConfig
	if llmCfg != nil {
		// Create budget tracker from config. llmBudgetConfigFromConfig applies the
		// single global switch (llm.budget.enabled) and is the only place budget
		// values cross from meept.json5 into enforcement: switch off -> zero
		// config -> the tracker is unlimited.
		budgetTracker = llm.NewBudget(llmBudgetConfigFromConfig(cfg.LLM.Budget), logger.With("component", "budget"))
		// Advisory budget wiring (s-r parity tree, leaf 08, Contract C7): a
		// "steer"-configured budget never refuses a turn; instead it emits one
		// BudgetAdvisorySignal per breach episode. Bridge the llm-side seam onto
		// the EXISTING agent.quota_wait topic with class "budget_advisory" (same
		// posture as the budget park events above) - never a new topic, never a
		// new WS type, and nil-safe when the bus is absent.
		if msgBus != nil {
			budgetTracker.SetAdvisoryPublisher(func(sig llm.BudgetAdvisorySignal) {
				payload := map[string]any{
					"class":    sig.Class,
					"limit":    sig.Limit,
					"used":     sig.Used,
					"cap":      sig.Cap,
					"scope":    sig.Scope,
					"agent_id": "budget",
				}
				msg, err := models.NewBusMessage(models.MessageTypeEvent, "budget", payload)
				if err != nil {
					logger.Warn("budget advisory signal marshal failed — signal dropped", "limit", sig.Limit, "error", err)
					return
				}
				msg.Topic = "agent.quota_wait"
				msgBus.Publish("agent.quota_wait", msg)
			})
		}

		// Start periodic cleanup of stale task/session entries (TTL=24h, run hourly)
		c.BudgetCleanupStop = budgetTracker.StartPeriodicCleanup(24*time.Hour, 1*time.Hour)
		logger.Info("Budget periodic cleanup started", "ttl", "24h", "frequency", "1h")

		// Create token cache if enabled
		var tokenCache *llm.TokenCacheCoordinator
		if cfg.LLM.Cache.Enabled {
			cacheCfg := llm.DefaultCacheConfig()
			cacheCfg.L2DBPath = filepath.Join(cfg.Daemon.DataDir, "token_cache.db")
			// Apply config from TOML if specified
			if cfg.LLM.Cache.L1MaxEntries > 0 {
				cacheCfg.L1MaxEntries = cfg.LLM.Cache.L1MaxEntries
			}
			if cfg.LLM.Cache.L2Enabled {
				cacheCfg.L2Enabled = true
			}
			if cfg.LLM.Cache.DefaultTTLMin > 0 {
				cacheCfg.DefaultTTL = time.Duration(cfg.LLM.Cache.DefaultTTLMin) * time.Minute
			}
			// Metrics store for cache.hit / cache.miss / cache.eviction
			// (context-reduction L02). Built BEFORE the coordinator so it
			// is passed at construction -- never a nil store on the stock
			// wiring. The handle is exposed on Components.MetricsStore so
			// daemon.New reuses it for every other consumer instead of
			// opening a second connection to the same SQLite file. A load
			// failure degrades to a nil store (cache metrics dark, cache
			// itself fully functional) rather than blocking startup -- the
			// same posture as every other metrics-store consumer.
			metricsStore, mErr := metrics.NewStore(&metrics.StoreConfig{
				DatabasePath:  filepath.Join(cfg.Daemon.DataDir, "metrics.db"),
				BatchSize:     100,
				FlushInterval: 10 * time.Second,
			})
			if mErr != nil {
				logger.Warn("Cache metrics store unavailable: cache.hit/cache.miss will not be recorded", "error", mErr)
			} else {
				c.MetricsStore = metricsStore
			}
			var err error
			tokenCache, err = llm.NewTokenCacheCoordinatorWithMetrics(cacheCfg, c.MetricsStore)
			if err != nil {
				logger.Warn("Failed to create token cache", "error", err)
			} else {
				logger.Info("Token cache initialized",
					"l1_max_entries", cacheCfg.L1MaxEntries,
					"l2_enabled", cacheCfg.L2Enabled,
					"db_path", cacheCfg.L2DBPath,
					"default_ttl", cacheCfg.DefaultTTL,
					"metrics_enabled", c.MetricsStore != nil,
				)
			}
		}

		// Build client options
		clientOpts := []llm.ClientOption{
			llm.WithLogger(logger),
			llm.WithBudget(budgetTracker),
		}
		if tokenCache != nil {
			clientOpts = append(clientOpts, llm.WithTokenCache(tokenCache))
		}
		// Semantic cache tier (llm-serving-tiers leaf 02 T5 + wiring-
		// followups-final leaf 05): nil (disabled default or degraded
		// embedder resolution) leaves clientOpts byte-identical -
		// WithSemanticCache ignores a nil cache by contract.
		if semanticCache := buildSemanticCacheTier(cfg, embedder, logger); semanticCache != nil {
			clientOpts = append(clientOpts, llm.WithSemanticCache(semanticCache))
		}
		c.LLMClient = llm.NewClient(llmCfg, clientOpts...)

		// Tree 02 wiring (leaves 03+05): failure-policy retry budget and
		// the adaptive 429 pacer. Both default-safe: ShortRetries <= 0
		// clamps to 3 inside the client; a disabled pacer is never
		// constructed, so wiring is inert when llm.failure_policy.pacing
		// is off (D15 default).
		fp := cfg.LLM.FailurePolicy
		c.LLMClient.SetFailurePolicyConfig(&llm.FailurePolicyConfig{
			Horizon:                fp.Horizon,
			BaseThrottle:           fp.BaseThrottle,
			BaseQuota402Extra:      fp.BaseQuota402Extra,
			PollFloor:              fp.PollFloor,
			ShortRetries:           fp.ShortRetries,
			PacingEnabled:          fp.Pacing.Enabled,
			PacingTarget429PerHour: fp.Pacing.Target429PerHour,
			PacingMinInterval:      fp.Pacing.MinInterval,
			PacingMaxInterval:      fp.Pacing.MaxInterval,
		})
		// Session affinity (session-affinity tree leaf 02): the
		// OpenAI-compatible client sends llm.session_affinity.header
		// on every request by default (DefaultConfig() enables it);
		// Anthropic (leaf 03) and Codex are wired separately.
		sa := cfg.LLM.SessionAffinity
		c.LLMClient.SetSessionAffinityConfig(&llm.AffinityConfig{
			Enabled:         sa.Enabled,
			Header:          sa.Header,
			AnthropicHeader: sa.AnthropicHeader,
			IdleRelease:     sa.IdleRelease,
			TeardownTimeout: sa.TeardownTimeout,
		})
		// AKV payload client (context-engineering 06-03, C10): map
		// [llm.akv] onto the client-level setter (SetSessionAffinityConfig
		// pattern). Zero value = disabled — the drop/reposition fields are
		// never constructed; capability is probed per (host, session) when
		// enabled.
		c.LLMClient.SetAKVConfig(llm.AKVConfig{
			Enabled:         cfg.LLM.AKV.Enabled,
			K:               cfg.LLM.AKV.K,
			RepositionStart: cfg.LLM.AKV.RepositionStart,
			RepositionEvery: cfg.LLM.AKV.RepositionEvery,
		})
		if fp.Pacing.Enabled {
			llmMetricsStore, mErr := llm.NewMetricsStoreForPacing(filepath.Join(cfg.Daemon.DataDir, "llm_metrics.db"))
			if mErr != nil {
				logger.Warn("Adaptive pacing disabled: metrics store unavailable", "error", mErr)
			} else {
				c.LLMClient.SetPacer(llm.NewAdaptivePacer(llmMetricsStore, llm.PacingConfig{
					Enabled:          true,
					Target429PerHour: fp.Pacing.Target429PerHour,
					MinInterval:      fp.Pacing.MinInterval,
					MaxInterval:      fp.Pacing.MaxInterval,
				}))
				logger.Info("Adaptive 429 pacing enabled",
					"target_429_per_hour", fp.Pacing.Target429PerHour,
					"min_interval", fp.Pacing.MinInterval.String(),
					"max_interval", fp.Pacing.MaxInterval.String(),
				)
			}
		}

		c.TokenCache = tokenCache

		// Leaf 03 (llm-hop-tracing, C7): with the trace exporter armed, attach
		// the llm-call observer bridge onto the client so every completed call
		// becomes an llm.call span. The client fires the observer from its own
		// async goroutine (never the request path); nil-guarded, and the
		// disabled posture (no subs) attaches nothing. Secondary clients
		// (Anthropic/Codex set below when the manager builds them) go through
		// the same seam.
		if c.otlpTraceSubs != nil && c.LLMClient != nil {
			c.LLMClient.SetLLMCallObserver(c.otlpTraceSubs.llmCallObserver())
		}

		logger.Info("LLM client initialized successfully",
			"provider", llmCfg.ProviderID,
			"model", llmCfg.ModelID,
			"base_url", llmCfg.BaseURL,
			"budget_hourly_token_limit", cfg.LLM.Budget.HourlyTokenLimit,
			"budget_daily_token_limit", cfg.LLM.Budget.DailyTokenLimit,
			"budget_hourly_cost_limit", cfg.LLM.Budget.HourlyCostLimit,
			"budget_daily_cost_limit", cfg.LLM.Budget.DailyCostLimit,
			"budget_per_task_limit", cfg.LLM.Budget.PerTaskTokenLimit,
			"budget_per_session_limit", cfg.LLM.Budget.PerSessionTokenLimit,
			"budget_aggressiveness", cfg.LLM.Budget.Aggressiveness,
		)

		// Create LLM resolver for skill model resolution (must be initialized
		// before auxiliary clients so they can use alias-based model selection)
		providersCfg, err := llm.LoadProvidersConfigDefault()
		if err != nil {
			logger.Warn("Failed to load providers config for resolver", "error", err)
		} else {
			discoveryProvidersCfg = providersCfg
			c.LLMResolver = llm.NewResolver(providersCfg, logger.With("component", "resolver"))
			// Quota-aware rotation (quota-reset-resilience): gate candidate
			// skipping on llm.quota_retry.
			quotaCfg := llm.ConfigFromSchema(&cfg.LLM.QuotaRetry)
			c.LLMResolver.SetQuotaConfig(&quotaCfg)
			// Unrated-model policy (review-hardening leaf 11, finding K):
			// llm.unrated_policy = warn (default) | floor | exclude. An
			// empty/unknown value parses to warn — the pre-leaf outcome —
			// with a startup warn naming the typo (fail-open, never a
			// boot-fail).
			unratedPolicy, unratedOK := llm.ParseUnratedPolicy(cfg.LLM.UnratedPolicy)
			if !unratedOK {
				logger.Warn("llm.unrated_policy value not recognized; falling back to \"warn\"",
					"value", cfg.LLM.UnratedPolicy)
			}
			c.LLMResolver.SetUnratedPolicy(unratedPolicy)
			logger.Debug("LLM resolver initialized")

			// Decision-model irreversibility gate (decision-model tree leaf
			// 03, docs/plans/decision-model/03-irreversibility-gate.md) +
			// the ACP permission decision lane (acp-permission-decision
			// leaf 03, Contract C). The ONE shared *llm.DecisionClient is
			// constructed when EITHER consumer needs it: the gate hook is
			// opt-in on decision_gate_enabled; the ACP lane opts in on
			// [acp] permission_mode == "decision" (and only arms when
			// [acp] enabled is also true). Neither on => no client built at
			// all (zero overhead). Either on with an unconfigured
			// decision_model slot => Available()==false => the gate stays
			// inert (fail-open) and the ACP lane fails closed per-session
			// (unavailable) -- both without behavior change for installs
			// that opted out. Registration onto the hook registry happens
			// below at the hook-wiring block.
			acpWantsDecision := cfg.ACP.Enabled && (cfg.ACP.PermissionMode == "decision" || cfg.ACP.ResolveRank)
			jevGateEnabled := cfg.Security.JevCommandGate.Enabled
			if providersCfg.DecisionGateEnabled || acpWantsDecision || jevGateEnabled {
				decisionClient = llm.NewDecisionClient(c.LLMResolver, logger.With("component", "decision-client"))
			}
			if providersCfg.DecisionGateEnabled {
				decisionGate = builtin.NewDecisionGateHook(
					decisionClient,
					providersCfg.DecisionEscalationThreshold,
					providersCfg.DecisionGateTools,
					logger,
				)
				decisionGate.SetEnabled(true)
				logger.Info("decision gate armed",
					"threshold", providersCfg.DecisionEscalationThreshold,
					"tools", providersCfg.DecisionGateTools,
				)
			}
			// Gate capture store (jev-command-gate leaf 02, Contract C4).
			// Built when the decision gate armed (chokepoint-1 source) or
			// the jev score gate is enabled (its RecordScore/Escalated
			// seam rides this same store); the permission-table side
			// attaches its arm when the table is wired further down.
			// Best-effort: an open failure logs and leaves capture
			// disabled.
			if (decisionGate != nil || jevGateEnabled) && gateCap == nil {
				gc, gcErr := newGateCaptureStore(gatecapture.DefaultDBPath(), logger)
				if gcErr != nil {
					logger.Warn("gate capture store unavailable; capture disabled",
						"error", gcErr, "path", gatecapture.DefaultDBPath())
				} else {
					gateCap = gc
					c.GateCapture = gc
					logger.Info("gate capture store open", "path", gatecapture.DefaultDBPath())
				}
			}
			// JeV graded command-safety score gate (issue #87;
			// docs/plans/20261031-jev-command-gate leaf 01 T5 +
			// docs/plans/20261103-wiring-gap-remediation/04-jev-gate-wiring.md).
			// Constructed ONLY when [security.jev_command_gate].enabled
			// (opt-in default false = zero behavior change; a nil field is
			// the registration block's "not registered" signal). The scorer
			// is the SAME shared *llm.DecisionClient the decision gate and
			// ACP lane use (its ScoreCommand satisfies jevgate.ScoreClient);
			// jevGateEnabled above already pulled the client into
			// existence. Degraded posture never boot-fails: an unconfigured
			// decision_model slot leaves the client Available()==false, and
			// the hook then escalates every shell call per-branch
			// (fail-closed Contract C3) -- the operator opted in, so ASK is
			// the safe render. A type-assert miss leaves a nil scorer,
			// which BeforeToolCall also routes to ASK. The capture store is
			// both the hook's ConfirmFlow and its Recorder (leaf-02
			// gatecapture_wiring.go adapters); typed-nil guard per
			// internal/daemon/AGENTS.md -- a nil *gateCaptureStore must
			// never be boxed into the interface fields.
			if jevGateEnabled {
				var scorer jevgate.ScoreClient
				if sc, ok := decisionClient.(jevgate.ScoreClient); ok {
					scorer = sc
				}
				var confirmFlow jevgate.ConfirmFlow
				var recorder jevgate.Recorder
				if gateCap != nil {
					confirmFlow = gateCap
					recorder = gateCap
				}
				jevScoreGate = jevgate.NewScoreGateHook(
					scorer,
					jevScoreGateConfigFromConfig(&cfg.Security.JevCommandGate),
					confirmFlow,
					logger,
				)
				jevScoreGate.SetRecorder(recorder)
				c.JevScoreGate = jevScoreGate
				logger.Info("jev score gate armed",
					"score_threshold", cfg.Security.JevCommandGate.ScoreThreshold,
					"confidence_threshold", cfg.Security.JevCommandGate.ConfidenceThreshold,
				)
			}
		}

		// Create pricing syncer for dynamic model pricing
		pricingSyncer := llm.NewPricingSyncer(llm.PricingSyncerConfig{
			OpenRouterURL: "https://openrouter.ai/api/v1/models",
			SyncInterval:  6 * time.Hour,
			Logger:        logger.With("component", "pricing-sync"),
		})
		c.PricingSyncer = pricingSyncer

		// Wire pricing syncer into resolver for live cost enrichment
		if c.LLMResolver != nil {
			c.LLMResolver.SetPricingSyncer(pricingSyncer)
		}

		// Runtime manager construction happens HERE, before the teardown
		// wiring below: the llama teardown adapter captures the manager
		// POINTER at construction. Constructing it later (its old position
		// was after the provider block) left the adapter holding a nil
		// manager for the daemon's lifetime -- Handles() could never resolve
		// a snapshot key to a live runtime and every erase fell to
		// CloudTeardown's no-op (session-affinity leaf-07 live-gate finding:
		// hermetic unit tests pass with an explicitly-constructed manager;
		// only the real wiring order exposes the nil).
		c.ContainerManager = llm.NewRuntimeManager(logger)

		// Contract-2 bus seam (llama-hang-watchdog leaf 03): the manager
		// publishes runtime.health events (verdict tri-state, hang
		// detection + watchdog re-arm) through this closure, which is the
		// ONLY bridge from internal/llm to the bus -- the manager itself
		// stays bus-free and the setter is nil-safe. msgBus is the
		// NewComponents parameter, live at this point; the payload map the
		// manager builds already carries exactly the Contract-2 keys
		// (endpoint_key/verdict/model/detail/ts), so it is marshaled
		// unchanged into the BusMessage.
		c.ContainerManager.SetHealthEventPublisher(func(topic string, payload map[string]any) {
			blob, err := json.Marshal(payload)
			if err != nil {
				logger.Error("runtime health event marshal failed", "topic", topic, "error", err)
				return
			}
			msgBus.Publish(topic, &models.BusMessage{
				ID:        id.Generate("runtime-health-"),
				Type:      models.MessageTypeEvent,
				Topic:     topic,
				Source:    "runtime-manager",
				Timestamp: time.Now().UTC(),
				Payload:   blob,
			})
		})

		// Session teardown (session-affinity leaf 06, master Contract 6):
		// the coordinator subscribes to the session store's lifecycle hook
		// and fans archive/delete/idle events out to the adapters. Keyed on
		// the resolver's session→endpoint snapshot -- the SAME key the sticky
		// map remembers (leaf 01's WithTaskScope accounting session id), so
		// the lookup always matches what was served. The llama adapter
		// reference-counts over the snapshot: only the LAST session on an
		// endpoint triggers an erase.
		if c.LLMResolver != nil {
			endpointsFn := c.LLMResolver.SessionEndpoints
			teardownTimeout := cfg.LLM.SessionAffinity.TeardownTimeout
			adapters := []llm.TeardownAdapter{
				llm.NewLlamaServerTeardown(c.ContainerManager, endpointsFn, teardownTimeout, logger.With("component", "llama-teardown")),
				// Dispatch-registry fallback (llama-swap-runtime 03-verification):
				// the sticky snapshot records SUCCESSES only; a session whose
				// proxy dispatches failed still erases via the dispatch-time
				// registry the RuntimeManager keeps. Snapshot-hit sessions never
				// reach it (the coordinator's own dispatch resolves first).
				llm.SwapDispatchTeardownAdapter(c.ContainerManager, logger.With("component", "swap-dispatch-teardown")),
				llm.NewCloudTeardown(logger.With("component", "cloud-teardown")),
			}
			c.TeardownCoordinator = llm.NewTeardownCoordinator(adapters, endpointsFn, teardownTimeout, logger.With("component", "teardown-coordinator"))
			// Dispatch-registry fallback (llama-swap-runtime 03-verification):
			// the sticky snapshot records SUCCESSES only; a session whose
			// proxy dispatches failed (4xx/5xx upstream) still erases via the
			// dispatch-time registry the RuntimeManager keeps. The registry
			// keys on the dispatch scope ids (session/conversation AND task);
			// a miss by id falls to the session's task lineage via the task
			// store (resolved lazily — the registry is constructed later in
			// boot than this wiring).
			coordinator := c.TeardownCoordinator
			coordinator.SetEndpointFallback(func(id string) (string, bool) {
				if key, ok := c.ContainerManager.SwapDispatchEndpointForSession(id); ok {
					return key, true
				}
				if c.TaskRegistry != nil {
					if tasks, err := c.TaskRegistry.GetTasksForSession(context.Background(), id); err == nil {
						for _, t := range tasks {
							if t == nil {
								continue
							}
							if key, ok := c.ContainerManager.SwapDispatchEndpointForSession(t.ID); ok {
								return key, true
							}
						}
					}
				}
				return "", false
			})
		}

		// Context-length discovery (llm-resilience-forest tree 05 leaf 01,
		// DECISIONS.md D13). Constructed ONLY when enabled: disabled is the
		// default and must mean zero behavior change (no syncer, no
		// network traffic, no fetcher registrations). NO fetcher is ever
		// registered for OpenAI or Anthropic (D13: their endpoints expose
		// no context length).
		if cfg.LLM.ContextDiscovery.Enabled {
			discovery := llm.NewContextDiscovery(llm.ContextDiscoveryConfig{
				Enabled:              true,
				Interval:             cfg.LLM.ContextDiscovery.Interval,
				AllowContextOverride: cfg.LLM.ContextDiscovery.AllowContextOverride,
			}, nil)
			discovery.SetLogger(logger.With("component", "context-discovery"))
			// D13: NO fetcher is ever registered for OpenAI or Anthropic
			// (their endpoints expose no context length).
			//
			// Ollama: local, no auth.
			discovery.RegisterFetcher(llm.ProviderIDOllama, func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
				return llm.FetchOllamaContexts(ctx, discovery.Client(), logger, baseURL, apiKey)
			})
			// OpenRouter: same fetch the pricing sync uses; single fetch
			// per tick keeps it inside the pricing-sync politeness budget.
			if _, ok := llm.GetProviderByID("openrouter"); ok {
				discovery.RegisterFetcher("openrouter", func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
					return llm.FetchOpenRouterContexts(ctx, discovery.Client(), logger, baseURL, apiKey)
				})
			}
			// LM Studio (tree 05 leaf 03): local, no auth. The fetcher reads
			// /v1/models for ids and /api/v0/models for context metadata.
			if _, ok := llm.GetProviderByID(llm.ProviderIDLMStudio); ok {
				discovery.RegisterFetcher(llm.ProviderIDLMStudio, llm.NewLMStudioFetcher(discovery.Client(), logger))
			}
			// vllm + llama-server first-class discovery (review-hardening
			// leaf 10, finding J): same canonical-provider registration
			// shape as lmstudio — tolerant fetchers (unreachable server ->
			// empty map, no merge).
			if _, ok := llm.GetProviderByID(llm.ProviderIDVLLM); ok {
				discovery.RegisterFetcher(llm.ProviderIDVLLM, llm.NewVLLMFetcher(discovery.Client(), logger))
			}
			if _, ok := llm.GetProviderByID(llm.ProviderIDLlamaServer); ok {
				discovery.RegisterFetcher(llm.ProviderIDLlamaServer, llm.NewLlamaServerFetcher(discovery.Client(), logger))
			}
			// llama.cpp local-models: the /props fetch uses the base URL
			// the RuntimeManager resolved for the shared endpoint (spec:
			// endpoint resolution, not provider config). The accessor is
			// consulted per sync tick; when the endpoint is not yet up the
			// fetcher returns an empty map, which is the correct tolerant
			// behavior (nothing discovered, nothing merged).
			discovery.RegisterFetcher(llm.LocalModelsProviderID, func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
				if baseURL == "pending" || c.ContainerManager == nil {
					return map[string]int{}, nil
				}
				base, ok := c.ContainerManager.EndpointBaseURL(llm.LocalModelsProviderID)
				if !ok {
					return map[string]int{}, nil
				}
				modelKeys := c.ContainerManager.ModelKeys(llm.LocalModelsProviderID)
				return llm.FetchLocalModelsContexts(ctx, discovery.Client(), logger, base, modelKeys), nil
			})
			// Endpoint wiring (issues #603/#604): resolved from the
			// effective models config — a provider gets an endpoint ONLY
			// when it is configured there (or is the synthetic local-models
			// runtime endpoint), so the default-on syncer never hammers an
			// unconfigured provider. The SAME helper re-resolves endpoints on
			// a models hot reload (ReloadModelsConfig).
			wireContextDiscoveryEndpoints(discovery, discoveryProvidersCfg, logger.With("component", "context-discovery"))
			if c.LLMResolver != nil {
				discovery.SetResolver(c.LLMResolver)
			}
			c.ContextDiscovery = discovery
			logger.Info("Context discovery enabled",
				"interval", cfg.LLM.ContextDiscovery.Interval,
				"allow_context_override", cfg.LLM.ContextDiscovery.AllowContextOverride)
		}

		// Discovered model metadata persistence (issue #599): the store is
		// opened and read at boot EVEN WHEN network discovery is disabled,
		// so persisted rows backfill blank config values before the first
		// sync (and survive restarts). Failure degrades to memory-only.
		metadataPath := config.MeeptPath("model_metadata.db")
		metadataStore, metaErr := llm.OpenModelMetadataStore(metadataPath, logger.With("component", "model-metadata"))
		if metaErr != nil {
			logger.Warn("Discovered model metadata store unavailable; using in-memory only",
				"path", metadataPath, "error", metaErr)
		} else {
			c.ModelMetadataStore = metadataStore
			if c.ContextDiscovery != nil {
				c.ContextDiscovery.SetMetadataStore(metadataStore)
			}
			if c.LLMResolver != nil {
				stored, loadErr := metadataStore.LoadAll()
				if loadErr != nil {
					logger.Warn("Discovered model metadata load failed; using config defaults", "error", loadErr)
				} else if len(stored) > 0 {
					c.LLMResolver.ApplyModelMetadata(stored,
						cfg.LLM.ContextDiscovery.AllowContextOverride,
						logger.With("component", "model-metadata"))
					logger.Info("Discovered model metadata loaded", "rows", len(stored), "path", metadataPath)
				}
			}
		}

		// Construct routing decision logger and wire it into the resolver.
		// Decisions are persisted to SQLite for later mining (Phase 4
		// student-learns-routing). Best-effort: if the logger fails to
		// construct, the resolver continues without persistence.
		routingLogger, rlErr := llm.NewRoutingLogger(
			filepath.Join(cfg.Daemon.DataDir, "routing.db"),
			logger.With("component", "routing-log"),
		)
		if rlErr != nil {
			logger.Warn("Failed to create routing decision logger", "error", rlErr)
		} else {
			c.RoutingLogger = routingLogger
			if c.LLMResolver != nil {
				c.LLMResolver.SetRoutingLogger(routingLogger)
			}
			logger.Debug("Routing decision logger initialized")
		}

		// Data posture (sovereign-router-parity leaf 05, Contract C4):
		// wire the secret scanner into the resolver's position-1 posture
		// filter. A SEPARATE scanner instance from the tools-side one
		// below (that one guards file/shell tool I/O at the tool
		// boundary; this one guards the OUTBOUND prompt at the routing
		// boundary — the leaf review checklist requires the existing
		// tools-side wiring untouched). The narrow structural seam is
		// required: internal/llm cannot import internal/security
		// (security -> preferences -> tools -> llm cycle; documented in
		// posture.go). Nil would mean the gate fail-opens; the scanner is
		// always constructible, so the gate is live on every install —
		// the OPT-IN dimension is the per-model data_posture key, not the
		// scanner: with no key anywhere every model is Private and the
		// filter allows everything (byte-identical flag-off).
		if c.LLMResolver != nil {
			c.LLMResolver.SetPostureScanner(intsecurity.NewSecretScanner())
			logger.Debug("Posture scanner wired into resolver")
		}

		// Create auxiliary LLM clients for classifier and summarizer
		// Use resolver for alias-based model selection (enables fallback rotation)
		classifierRef := c.ModelsConfig.ClassifierModel
		if classifierRef == "" {
			classifierRef = c.ModelsConfig.SmallModel
		}
		c.ClassifierClient = createAuxiliaryLLMClientWithResolver(
			c.ModelsConfig,
			classifierRef,
			c.LLMResolver,
			logger.With("component", "classifier-llm"),
			budgetTracker,
			c.MetricsStore,
		)
		// Re-resolve the classifier model's ModelConfig so downstream token
		// caps can be derived from its declared max_output. Best-effort: when
		// resolution fails, caps fall back to the classification floor.
		if c.LLMResolver != nil {
			if aliasCfg, err := c.LLMResolver.ResolveForAlias(classifierRef, ""); err == nil {
				c.ClassifierModelConfig = aliasCfg
				logger.Info("Resolved model alias", "alias", classifierRef, "model", aliasCfg.ModelID)
			}
		}
		if c.ClassifierClient != nil {
			logger.Info("Classifier LLM client initialized", "model", classifierRef)
		} else {
			logger.Info("Classifier will use main LLM client", "reason", "no classifier_model or small_model configured")
		}

		summarizerRef := c.ModelsConfig.SummarizerModel
		if summarizerRef == "" {
			summarizerRef = c.ModelsConfig.SmallModel
		}
		c.SummarizerClient = createAuxiliaryLLMClientWithResolver(
			c.ModelsConfig,
			summarizerRef,
			c.LLMResolver,
			logger.With("component", "summarizer-llm"),
			budgetTracker,
			c.MetricsStore,
		)
		if c.SummarizerClient != nil {
			logger.Info("Summarizer LLM client initialized", "model", summarizerRef)
		} else {
			logger.Info("Summarizer will use main LLM client", "reason", "no summarizer_model or small_model configured")
		}

		// Dedicated transcript summarizer: built ONLY when summarize
		// mode is enabled AND a distinct model ref is configured. Empty
		// summarize_model keeps the chain default (SummarizerClient).
		if cfg.Transcript.SummarizeEnabled && cfg.Transcript.SummarizeModel != "" {
			c.TranscriptSummarizerClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				cfg.Transcript.SummarizeModel,
				c.LLMResolver,
				logger.With("component", "transcript-summarizer-llm"),
				budgetTracker,
				c.MetricsStore,
			)
		}

		// Dedicated extraction model for the json_extract tool. Built ONLY
		// when extract_model names a model; nil leaves json_extract
		// reporting not-configured (no silent chat-model fallback).
		if c.ModelsConfig.ExtractModel != "" {
			c.ExtractClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.ExtractModel,
				c.LLMResolver,
				logger.With("component", "extract-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.ExtractClient != nil {
				logger.Info("Extract LLM client initialized", "model", c.ModelsConfig.ExtractModel)
			} else {
				logger.Warn("Extract model unresolvable; json_extract disabled", "model", c.ModelsConfig.ExtractModel)
			}
		}

		// Dedicated memory model for ambient epistemic extraction +
		// distill summarization. Built ONLY when memory_model names a
		// model; nil leaves those paths on the general chat client
		// (byte-identical to the pre-slot behavior).
		if c.ModelsConfig.MemoryModel != "" {
			c.MemoryModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.MemoryModel,
				c.LLMResolver,
				logger.With("component", "memory-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.MemoryModelClient != nil {
				logger.Info("Memory model LLM client initialized", "model", c.ModelsConfig.MemoryModel)
			} else {
				logger.Warn("Memory model unresolvable; extraction/distill falls back to the general chat client", "model", c.ModelsConfig.MemoryModel)
			}
		}

		// Dedicated planner model for the strategic planner (issue #53
		// direction 4). Built ONLY when planner_model names a model; nil
		// leaves the planner loop on the general chat client (byte-identical
		// to the pre-slot behavior).
		if c.ModelsConfig.PlannerModel != "" {
			c.PlannerModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.PlannerModel,
				c.LLMResolver,
				logger.With("component", "planner-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.PlannerModelClient != nil {
				logger.Info("Planner model LLM client initialized", "model", c.ModelsConfig.PlannerModel)
			} else {
				logger.Warn("Planner model unresolvable; planner falls back to its agent default", "model", c.ModelsConfig.PlannerModel)
			}
		}

		// Fresh-context critic slots (plan-20261101-fresh-context-critic
		// contract C9). Same construction shape as planner_model above: a
		// slot that is empty or does not resolve leaves the client nil, which
		// the wiring site reads as "no dedicated chatter" - never a boot
		// failure. critic_model nil = round 1 uses the planner chatter (C2);
		// hostile_critic_model nil = the hostile pass is SKIPPED (C5), and
		// the same-model skip is a runtime check, not a wiring-level one.
		if c.ModelsConfig.CriticModel != "" {
			c.CriticModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.CriticModel,
				c.LLMResolver,
				logger.With("component", "critic-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.CriticModelClient != nil {
				logger.Info("Critic model LLM client initialized", "model", c.ModelsConfig.CriticModel)
			} else {
				logger.Warn("Critic model unresolvable; critic round 1 falls back to the planner chatter", "model", c.ModelsConfig.CriticModel)
			}
		}
		if c.ModelsConfig.HostileCriticModel != "" {
			c.HostileCriticModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.HostileCriticModel,
				c.LLMResolver,
				logger.With("component", "hostile-critic-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.HostileCriticModelClient != nil {
				logger.Info("Hostile critic model LLM client initialized", "model", c.ModelsConfig.HostileCriticModel)
			} else {
				logger.Warn("Hostile critic model unresolvable; hostile second pass is skipped", "model", c.ModelsConfig.HostileCriticModel)
			}
		}
	} else {
		logger.Error("FATAL: No LLM configured - chat will not work",
			"hint", "Check models.json5 configuration and ensure model exists",
		)
		return stageS02LLMResult{}, fmt.Errorf("LLM configuration required but model resolution failed")
	}

	return stageS02LLMResult{
		embedder:       embedder,
		budgetTracker:  budgetTracker,
		decisionGate:   decisionGate,
		gateCap:        gateCap,
		decisionClient: decisionClient,
	}, nil
}
