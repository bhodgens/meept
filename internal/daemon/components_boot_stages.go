package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B01). Each body is the original block verbatim --
// same statements, same order, same error semantics -- so boot behaviour is
// unchanged. Later leaves append their own stageNN funcs here; the shell leaf
// (B12) relocates the groups into components_boot_*.go shards.

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/groups"
	"github.com/bhodgens/meept/internal/llm"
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
