package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/browser"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/gatecapture"
	"github.com/bhodgens/meept/internal/jevgate"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/memory/knowledge"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/pty"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/runtime"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/security/ssrf"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/shadow/adapters"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// loadModelsConfigWithPath loads models config and returns the path it was loaded from.
// Priority: user config ($MEEPT_HOME/models.json5, default ~/.meept/models.json5)
// > project config (config/models.json5)
func loadModelsConfigWithPath(logger *slog.Logger) (*config.ModelsConfig, string, error) {
	// Honor MEEPT_HOME (config.MeeptPath is THE resolution point, AGENTS.md).
	// Previously this used os.UserHomeDir() directly, so an isolated rig
	// launched with MEEPT_HOME still read the operator's real
	// ~/.meept/models.json5 -- the daemon honored MEEPT_HOME for certs,
	// sockets and logs but silently leaked into the user's model config
	// (found 2026-09-12 while standing up a clean researcher-path rig).
	homePath := config.MeeptPath("models.json5")
	if _, err := os.Stat(homePath); err == nil {
		logger.Debug("Found models config", "path", homePath)
		cfg, err := config.LoadModelsConfig(homePath)
		if err != nil {
			return nil, "", fmt.Errorf("failed to load %s: %w", homePath, err)
		}
		return cfg, homePath, nil
	}

	// Fall back to project-local config
	localPath := "config/models.json5"
	if _, err := os.Stat(localPath); err == nil {
		logger.Debug("Found models config", "path", localPath)
		cfg, err := config.LoadModelsConfig(localPath)
		if err != nil {
			return nil, "", fmt.Errorf("failed to load %s: %w", localPath, err)
		}
		return cfg, localPath, nil
	}

	return nil, "", fmt.Errorf("models.json5 not found in ~/.meept/ or config/")
}

// getProviderNames returns a list of configured provider names.
func getProviderNames(cfg *config.ModelsConfig) []string {
	names := make([]string, 0, len(cfg.Providers))
	for name := range cfg.Providers {
		names = append(names, name)
	}
	return names
}

// getQueueDB extracts the *sql.DB from the job queue for queue persistence.
// Returns nil if the queue is not a PersistentQueue or has no DB.
func getQueueDB(c *Components) *sql.DB {
	if c.Queue == nil {
		return nil
	}
	if pq, ok := c.Queue.(*queue.PersistentQueue); ok {
		return pq.DB()
	}
	return nil
}

// parkQueueBackend returns the C-A2 queue park backend (tree 20261110-
// parked-turns-as-jobs leaf 02) for one parker when [parking]
// queue_backend is enabled AND a persistent job queue is available —
// parked turns then persist as "parked_turn" queue jobs (wake =
// next_retry_at, owner = claimed_by) instead of parks.db rows. Returns
// nil when the flag is off (the default): callers skip the SetBackend
// call entirely, so the sqlite park path stays byte-identical (opt-in
// defaults invariant, docs/agents/opt-in-defaults.md).
func (c *Components) parkQueueBackend(kind agent.ParkKind, owner string) *agent.QueueParkBackend {
	if c.Config == nil || !c.Config.Parking.QueueBackend {
		return nil
	}
	pq, ok := c.Queue.(*queue.PersistentQueue)
	if !ok {
		return nil
	}
	return agent.NewQueueParkBackend(pq.Store(), kind, owner)
}

// createLLMConfig creates an LLM model config from the models configuration.
// Returns the config and logs detailed information about the resolution.
func createLLMConfig(cfg *config.ModelsConfig, logger *slog.Logger) *llm.ModelConfig {
	if cfg == nil {
		logger.Error("Cannot create LLM config: models configuration is nil")
		return nil
	}

	// Find the default model
	modelRef := cfg.Model
	if modelRef == "" {
		logger.Error("Cannot create LLM config: no default model specified in config")
		return nil
	}

	return resolveModelRef(cfg, modelRef, logger)
}

// createAuxiliaryLLMClientWithResolver creates an LLM client for an auxiliary role
// with support for alias-based model fallback. If the modelRef is an alias defined
// in model_aliases, it uses the resolver to get the current model with automatic
// failover. If modelRef is empty or resolution fails, returns nil.
func createAuxiliaryLLMClientWithResolver(
	cfg *config.ModelsConfig,
	modelRef string,
	resolver *llm.Resolver,
	logger *slog.Logger,
	budget *llm.Budget,
	metricsStore *metrics.Store,
) *llm.Client {
	if modelRef == "" {
		return nil
	}

	// Check if modelRef is an alias - try to resolve it first
	var llmCfg *llm.ModelConfig
	if resolver != nil {
		aliasCfg, err := resolver.ResolveForAlias(modelRef, "")
		if err == nil {
			// modelRef is an alias, use the resolved model
			logger.Info("Resolved model alias", "alias", modelRef, "model", aliasCfg.ModelID)
			llmCfg = aliasCfg
		} else {
			// Not an alias or alias resolution failed, try direct model reference
			logger.Debug("Model alias resolution failed, trying direct reference", "error", err)
			llmCfg = resolveModelRef(cfg, modelRef, logger)
		}
	} else {
		// No resolver available, use direct model reference
		llmCfg = resolveModelRef(cfg, modelRef, logger)
	}

	if llmCfg == nil {
		return nil
	}

	opts := []llm.ClientOption{llm.WithLogger(logger)}
	if budget != nil {
		opts = append(opts, llm.WithBudget(budget))
	}
	cli := llm.NewClient(llmCfg, opts...)
	// Attach the app-level metrics store so auxiliary clients (classifier,
	// summarizer, extract, etc.) record their calls into llm_calls like the
	// main client does (daemon.go daemon usageStore wiring). Without this,
	// classifier/intent requests were invisible to llm_calls — the exact
	// "how many requests and when" visibility gap for routing latency.
	// nil-safe: no store = byte-identical prior behavior.
	if metricsStore != nil {
		cli.SetUsageStore(metricsStore)
	}
	return cli
}

// attachLLMGoalResolver applies the taskID->goalID resolver (mission-control
// foundation leaf 02) to the given clients. Nil-safe on both sides: an
// unwired resolver (no task store) leaves every client byte-identical to the
// pre-leaf posture (goal_id "" rows). The ProviderManager primary chatter
// may be an AnthropicClient/CodexClient (createChatterFor selects by
// provider), not just *llm.Client — those reach the same embedded seam via
// llm.AttachGoalResolver.
func (c *Components) attachLLMGoalResolver(clis ...*llm.Client) {
	if c == nil || (c.llmGoalResolver == nil && c.llmSessionResolver == nil) {
		return
	}
	for _, cli := range clis {
		if cli == nil {
			continue
		}
		if c.llmGoalResolver != nil {
			cli.SetGoalResolver(c.llmGoalResolver)
		}
		if c.llmSessionResolver != nil {
			cli.SetSessionResolver(c.llmSessionResolver)
		}
	}
}

// attachChatterGoalResolver is the Chatter-typed twin of
// attachLLMGoalResolver for the ProviderManager primary slot, whose
// Chatter is a concrete client of ANY class (OpenAI-compatible,
// Anthropic, Codex — createChatterFor). Nil-safe.
func (c *Components) attachChatterGoalResolver(ch llm.Chatter) {
	if c == nil || (c.llmGoalResolver == nil && c.llmSessionResolver == nil) {
		return
	}
	if c.llmGoalResolver != nil {
		llm.AttachGoalResolver(ch, c.llmGoalResolver)
	}
	if c.llmSessionResolver != nil {
		llm.AttachSessionResolver(ch, c.llmSessionResolver)
	}
}

// resolveModelRef resolves a "provider/model-id" reference into an LLM config.
func resolveModelRef(cfg *config.ModelsConfig, modelRef string, logger *slog.Logger) *llm.ModelConfig {
	logger.Info("Resolving model", "model_ref", modelRef)

	// Parse provider/model format
	var targetProvider, targetModel string
	if parts := splitModelRef(modelRef); len(parts) == 2 {
		targetProvider = parts[0]
		targetModel = parts[1]
		logger.Debug("Parsed model reference", "provider", targetProvider, "model", targetModel)
	} else {
		targetModel = modelRef
		logger.Debug("Model reference has no provider prefix, searching all providers", "model", targetModel)
	}

	// Search for the model in providers
	for providerID, provider := range cfg.Providers {
		// If provider is specified, only check that provider
		if targetProvider != "" && providerID != targetProvider {
			continue
		}

		for id, model := range provider.Models {
			if id != targetModel && model.Name != targetModel {
				continue
			}
			caps := make(map[string]bool)
			for _, capName := range model.Capabilities {
				caps[capName] = true
			}

			apiKey := provider.Options.APIKey
			//nolint:gosec // field name, not a secret
			// FIX #0004 - hasKey is true if provider is NoAuth OR has a valid API key
			hasKey := provider.Options.NoAuth || (apiKey != "" && apiKey != "${GALA_API_KEY}")

			logger.Info("Resolved model configuration",
				"provider", providerID,
				"model_id", id,
				"model_name", model.Name,
				"base_url", provider.Options.BaseURL,
				"has_api_key", hasKey,
				"capabilities", model.Capabilities,
				"context_limit", model.ContextLimit,
				"max_output", model.MaxOutput,
			)

			// Only warn if API key is missing AND provider is not marked as NoAuth
			if !hasKey && !provider.Options.NoAuth {
				logger.Warn("API key not set or not expanded",
					"expected_env", "GALA_API_KEY",
					"hint", "Set GALA_API_KEY environment variable",
				)
			}

			return &llm.ModelConfig{
				ProviderAPI:          provider.API,
				BaseURL:              provider.Options.BaseURL,
				ModelID:              model.Name, // Use the actual model name, not the config key
				APIKey:               apiKey,
				CostPerMillionInput:  model.InputCost,
				CostPerMillionOutput: model.OutputCost,
				MaxTokens:            model.MaxOutput,
				Temperature:          model.Temperature,
				ContextLimit:         model.ContextLimit,
				Capabilities:         caps,
				ProviderID:           providerID,
				Timeout:              time.Duration(provider.Options.Timeout) * time.Second,
			}
		}
	}

	// Model not found - log all available models
	var available []string
	for providerID, provider := range cfg.Providers {
		for id := range provider.Models {
			available = append(available, providerID+"/"+id)
		}
	}
	logger.Error("Model not found in any provider",
		"requested", modelRef,
		"available_models", available,
	)

	return nil
}

// splitModelRef splits "provider/model" into parts.
func splitModelRef(ref string) []string {
	for i, c := range ref {
		if c == '/' {
			return []string{ref[:i], ref[i+1:]}
		}
	}
	return []string{ref}
}

// createSecurityOrchestrator creates a security orchestrator from configuration.
func createSecurityOrchestrator(cfg *config.Config, logger *slog.Logger) *intsecurity.Orchestrator {
	orchCfg := intsecurity.OrchestratorConfig{
		SanitizeInputs:     cfg.Security.SanitizeInputs,
		SanitizeStrictness: intsecurity.ParseStrictnessLevel(cfg.Security.SanitizeStrictness),
		// G-SEC F7 (leaf 09): security.injection_mode tier. Empty/unset ->
		// InjectionModeUnset -> today's behavior byte-identical.
		InjectionMode:     intsecurity.ParseInjectionMode(cfg.Security.InjectionMode),
		MonitorOutput:     cfg.Security.MonitorOutput,
		RedactOutput:      cfg.Security.RedactOutput,
		ScanShellCommands: cfg.Security.ScanShellCommands,
		TirithBinary:      cfg.Security.TirithBinary,
		EnableAuditLog:    cfg.Security.EnableAuditLog,
		AuditDBPath:       cfg.Security.AuditDBPath,
	}

	orch := intsecurity.NewOrchestrator(orchCfg, logger)

	// Wire taint tracking if enabled
	if cfg.Security.Taint.Enabled {
		taintTracker := taint.NewExtendedTracker(logger.With("component", "taint-tracker"))
		orch.SetTaintTracker(taintTracker)
		logger.Info("Taint tracking wired into security orchestrator")
	}

	return orch
}

// newTaintTrackerIfEnabled builds the shared ExtendedTracker for the
// inter-agent taint lane ([security.taint], leaf 02). Nil when disabled —
// every consumer treats a nil tracker as "lane off" (typed-nil discipline:
// labeling, scanning, and the hook all skip silently).
func newTaintTrackerIfEnabled(cfg *config.Config, logger *slog.Logger) *taint.ExtendedTracker {
	if cfg == nil || !cfg.Security.Taint.Enabled {
		return nil
	}
	return taint.NewExtendedTracker(logger.With("component", "taint-tracker"))
}

// buildTaintHookConfig maps [security] config onto the taint hook config:
// sink knobs pass through unchanged; the per-handoff segment check mode is
// wired from security.agent_handoff_mode (R0 decision D3: "off"/"" ->
// TaintModeMonitor, "block" -> TaintModeEnforce). The shipped code default
// is TaintModeMonitor (audit-first); an explicit config value of "block"
// is what arms enforcement.
func buildTaintHookConfig(sec *config.SecurityConfig) agent.TaintHookConfig {
	hookCfg := agent.TaintHookConfig{
		BlockUserInputShell: sec.Taint.Sinks.BlockUserInputShell,
		BlockSecretNetwork:  sec.Taint.Sinks.BlockSecretNetwork,
		BlockUntrustedAgent: sec.Taint.Sinks.BlockUntrustedAgent,
		BlockExternalShell:  sec.Taint.Sinks.BlockExternalShell,
	}
	if sec.AgentHandoffMode == "block" {
		hookCfg.Mode = agent.TaintModeEnforce
	}
	return hookCfg
}

// jevScoreGateConfigFromConfig maps the [security.jev_command_gate] knob
// (config.JevGateConfig) onto jevgate.ScoreGateConfig field-for-field
// (issue #87; the schema struct mirrors these names, see
// internal/config/schema.go JevGateConfig). SecurityConfig.Validate already
// normalizes the thresholds when Enabled, so zero/unset values never reach
// here on an armed boot; jevgate's effectiveThreshold/effectiveConfFloor
// clamp anything that does.
func jevScoreGateConfigFromConfig(g *config.JevGateConfig) jevgate.ScoreGateConfig {
	if g == nil {
		return jevgate.DefaultScoreGateConfig()
	}
	return jevgate.ScoreGateConfig{
		Enabled:         g.Enabled,
		ScoreThreshold:  g.ScoreThreshold,
		ConfidenceFloor: g.ConfidenceThreshold,
	}
}

// newCollabHandoffBoundary builds the collaboration drivers' handoff seam
// from config (leaf 02): the shared taint tracker (nil when [security.taint]
// is disabled -> labeling/scanning skip silently) plus the inter-agent
// deny-pattern boundary (D2). Nil result keeps drivers at pre-taint
// behavior.
func newCollabHandoffBoundary(cfg *config.Config, tracker *taint.ExtendedTracker, logger *slog.Logger) *agent.HandoffBoundary {
	if cfg == nil {
		return nil
	}
	if tracker == nil && cfg.Security.AgentHandoffMode == "off" {
		// Nothing to do at all: no labeling, no scanning.
		return nil
	}
	var boundary *intsecurity.InterAgentBoundary
	if cfg.Security.AgentHandoffMode != "off" {
		boundary = intsecurity.NewInterAgentBoundary(logger.With("component", "inter-agent-boundary"))
	}
	return agent.NewHandoffBoundary(tracker, boundary, cfg.Security.AgentHandoffMode, logger)
}

// shadowOllamaProviderID is the provider name under which baked adapter models
// are registered in Ollama. Used to construct "ollama/<baked-name>" refs that
// the resolver can route to.
const shadowOllamaProviderID = "ollama"

// shadowOllamaActivator adapts *adapters.OllamaAdapter to the
// shadow.OllamaActivator interface. OllamaAdapter.CreateModelWithAdapter has
// the exact signature the interface wants, but a different method name; this
// thin wrapper bridges that gap so the shadow package doesn't need to import
// the adapters package.
type shadowOllamaActivator struct {
	adapter *adapters.OllamaAdapter
}

func (a *shadowOllamaActivator) ActivateAdapter(ctx context.Context, baseName, adapterName, adapterPath string) error {
	return a.adapter.CreateModelWithAdapter(ctx, baseName, adapterName, adapterPath)
}

// convertShadowConfig converts config.ShadowConfig to shadow.Config.
func convertShadowConfig(cfg config.ShadowConfig) *shadow.Config {
	return &shadow.Config{
		Enabled: cfg.Enabled,
		DataDir: cfg.DataDir,
		Shadowing: shadow.ShadowingConfig{
			Mode:          shadow.ShadowMode(cfg.Shadowing.Mode),
			MinComplexity: shadow.Complexity(cfg.Shadowing.MinComplexity),
			Domains:       cfg.Shadowing.Domains,
			TaskTypes:     cfg.Shadowing.TaskTypes,
			SampleRate:    cfg.Shadowing.SampleRate,
			QueueSize:     cfg.Shadowing.QueueSize,
			WorkerCount:   cfg.Shadowing.WorkerCount,
		},
		Teacher: shadow.TeacherConfig{
			Model:             cfg.Teacher.Model,
			FallbackModel:     cfg.Teacher.FallbackModel,
			Temperature:       cfg.Teacher.Temperature,
			MaxTokens:         cfg.Teacher.MaxTokens,
			TimeoutSeconds:    cfg.Teacher.TimeoutSeconds,
			MaxDailyQueries:   cfg.Teacher.MaxDailyQueries,
			MaxDailyCost:      cfg.Teacher.MaxDailyCost,
			RequestsPerMinute: cfg.Teacher.RequestsPerMinute,
		},
		Quality: shadow.QualityConfig{
			Method:               shadow.QualityMethod(cfg.Quality.Method),
			HighQualityThreshold: cfg.Quality.HighQualityThreshold,
			TrainableThreshold:   cfg.Quality.TrainableThreshold,
			PreferenceMargin:     cfg.Quality.PreferenceMargin,
			HeuristicWeights: shadow.HeuristicWeights{
				Relevance:    cfg.Quality.HeuristicWeights.Relevance,
				Completeness: cfg.Quality.HeuristicWeights.Completeness,
				Correctness:  cfg.Quality.HeuristicWeights.Correctness,
				Style:        cfg.Quality.HeuristicWeights.Style,
			},
			EvalPromptTemplate: cfg.Quality.EvalPromptTemplate,
		},
		Examples: shadow.ExamplesConfig{
			Enabled:          cfg.Examples.Enabled,
			MaxPerCategory:   cfg.Examples.MaxPerCategory,
			MinQuality:       cfg.Examples.MinQuality,
			DefaultCount:     cfg.Examples.DefaultCount,
			MaxCount:         cfg.Examples.MaxCount,
			SimilarityWeight: cfg.Examples.SimilarityWeight,
			RecencyWeight:    cfg.Examples.RecencyWeight,
			QualityWeight:    cfg.Examples.QualityWeight,
			MaxContextTokens: cfg.Examples.MaxContextTokens,
		},
		Export: shadow.ExportConfig{
			OutputDir:                cfg.Export.OutputDir,
			Formats:                  cfg.Export.Formats,
			MinRecords:               cfg.Export.MinRecords,
			IncludeLowQuality:        cfg.Export.IncludeLowQuality,
			Deduplicate:              cfg.Export.Deduplicate,
			DedupSimilarityThreshold: cfg.Export.DedupSimilarityThreshold,
		},
		Adapters: shadow.AdaptersConfig{
			Enabled:        cfg.Adapters.Enabled,
			OllamaEndpoint: cfg.Adapters.OllamaEndpoint,
			AutoTrain:      cfg.Adapters.AutoTrain,
			TrainThreshold: cfg.Adapters.TrainThreshold,
			TrainSchedule:  cfg.Adapters.TrainSchedule,
			AdapterDir:     cfg.Adapters.AdapterDir,
			HotSwapEnabled: cfg.Adapters.HotSwapEnabled,
			EvalThreshold:  cfg.Adapters.EvalThreshold,
			LoRA: shadow.LoRAConfig{
				Rank:                 cfg.Adapters.LoRA.Rank,
				Alpha:                cfg.Adapters.LoRA.Alpha,
				Dropout:              cfg.Adapters.LoRA.Dropout,
				TargetModules:        cfg.Adapters.LoRA.TargetModules,
				LearningRate:         cfg.Adapters.LoRA.LearningRate,
				Epochs:               cfg.Adapters.LoRA.Epochs,
				BatchSize:            cfg.Adapters.LoRA.BatchSize,
				GradientAccumulation: cfg.Adapters.LoRA.GradientAccumulation,
				WarmupRatio:          cfg.Adapters.LoRA.WarmupRatio,
				MaxGradNorm:          cfg.Adapters.LoRA.MaxGradNorm,
			},
			DPO: shadow.DPOConfig{
				Beta:     cfg.Adapters.DPO.Beta,
				LossType: cfg.Adapters.DPO.LossType,
			},
		},
	}
}

// registerSkillAuthoringTools constructs and registers the agent-facing
// skill authoring tools (skill-authoring-and-media-ingest leaves 02/03).
// skillCtx must carry a non-nil writer and registry: both handles come from
// the skills system initialized earlier in NewComponents (initializeSkills
// runs at components.go:869 and assigns SkillWriter at :1183, before
// registerBuiltinTools executes at :2237). The wiring test
// TestSkillAuthoringToolsRegisteredWithLiveHandles proves the handles are
// live by executing the tools end-to-end. Registration is unconditional:
// self-modification risk is governed by the security engine (skills_create /
// skills_patch seed HIGH), not by an enable flag.
func registerSkillAuthoringTools(
	registry *tools.Registry,
	skillCtx skillAuthoringContext,
	logger *slog.Logger,
) {
	createTool := builtin.NewSkillCreateTool(skillCtx.writer, logger)
	if skillCtx.registry != nil {
		createTool.SetRegistry(skillCtx.registry)
	}
	registry.Register(createTool)

	registry.Register(builtin.NewSkillPatchTool(skillCtx.registry, skillCtx.writer, logger))
}

// skillAuthoringContext bundles the skill-system handles the authoring
// tools need. A nil-field construction is a programming error at the call
// site (the wiring test fails loudly); the tools themselves still nil-guard
// at Execute time.
type skillAuthoringContext struct {
	writer   *lifecycle.Writer
	registry *skills.Registry
}

// registerBuiltinTools registers all builtin tools with the registry.
// gateCap is the leaf-02 capture sink for chokepoint 2 (permission-table
// ask); securityEngine receives its arm side when both are non-nil. Both
// may be nil (capture disabled) - nil-guards everywhere, flow unchanged.
func registerBuiltinTools(
	registry *tools.Registry,
	checker *security.PermissionChecker,
	secOrch *intsecurity.Orchestrator,
	memoryMgr *memory.Manager,
	taskStore *task.Store,
	pendingChangesRegistry *builtin.PendingChangesRegistry,
	changeJournal *builtin.Journal,
	containerMgr *runtime.ContainerManager,
	ptyMgr *pty.Manager,
	llmClient *llm.Client,
	summarizerChatter llm.Chatter,
	logger *slog.Logger,
	mediaCfg config.MediaConfig,
	resolver *llm.Resolver,
	ssrfCfg config.SSRFConfig,
	browserCfg config.BrowserConfig,
	transcriptCfg config.TranscriptConfig,
	summarizerClient *llm.Client,
	skillWriter *lifecycle.Writer,
	skillRegistry *skills.Registry,
	tokenStore llm.TokenResolver,
	mcpManager *mcp.Manager,
	knowledgeCfg config.KnowledgeConfig,
	knowledgeDataDir string,
	knowledgeConsolidationStore *knowledge.Store,
	knowledgeStoreOut **knowledge.Store,
	shellPermCfg config.ShellPermissionsConfig,
	gateCap **gateCaptureStore,
	securityEngine *intsecurity.Engine,
	probeTimeoutEnabled bool,
	permTableOut **intsecurity.PermissionTable,
	shellToolOut **builtin.ShellExecuteTool,
	spillSvc *llm.SpillService,
) {
	readCache := builtin.NewReadCache(30)

	// timeout_probe (tool-surface 01, e2e F9): registration is gated on the
	// opt-in flag so production registries never carry the instrumentation
	// tool. The harness sets agent.tool_timeout_probe_enabled to exercise the
	// declared TOOL_TIMEOUT path through the live executor.
	if probeTimeoutEnabled {
		registry.Register(builtin.NewTimeoutProbeTool())
		logger.Debug("timeout_probe tool registered (agent.tool_timeout_probe_enabled)")
	}

	// Filesystem tools
	// NOTE (agent-groups leaf 01 T3): per-tool SetFenceChecker wiring is
	// REMOVED -- fence enforcement moved into the central FenceStage inside
	// security.PermissionChecker.CheckPermissionForAgent (pkg/security).
	// Every loop's executor consults the fence centrally, so tools no
	// longer each need (or get) a fence checker instance.
	//
	// Issue #157: the #138 per-session path jail that originally hung off
	// this per-tool field is NOT dead anymore -- it was RE-HOMED onto the
	// session FenceStage (agent.NewSessionFenceStage, wired at the
	// SetSessionFenceFactory sites above), so the jail semantics (in-jail
	// short-circuit, out-of-jail refusal past AllowRead) engage centrally
	// on every session loop without any per-tool wiring. The tools'
	// checkPathJailed helpers stay nil-safe and inert here BY DESIGN; do
	// not re-add per-tool fence checkers.
	secretScanner := intsecurity.NewSecretScanner()
	readFileTool := builtin.NewReadFileTool(checker, readCache)
	readFileTool.SetSecretScanner(secretScanner)
	writeFileTool := builtin.NewWriteFileTool(checker)
	if secOrch != nil {
		readFileTool.SetSecurityOrchestrator(secOrch)
		writeFileTool.SetSecurityOrchestrator(secOrch)
	}
	if pendingChangesRegistry != nil {
		writeFileTool.SetPendingChangesRegistry(pendingChangesRegistry)
	}
	registry.Register(readFileTool)
	registry.Register(writeFileTool)
	// Use the shared pending changes registry passed by the caller so that
	// file_edit, file_write, ast_edit, and lsp_rename all share the same registry.
	pendingChanges := pendingChangesRegistry

	fileEditTool := builtin.NewFileEditTool(checker, readCache)
	if pendingChanges != nil {
		fileEditTool.SetPendingChangesRegistry(pendingChanges)
	}
	if secOrch != nil {
		fileEditTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(fileEditTool)

	deleteFileTool := builtin.NewDeleteFileTool(checker)
	if secOrch != nil {
		deleteFileTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(deleteFileTool)
	if pendingChanges != nil {
		registry.Register(builtin.NewResolveTool(pendingChanges))
	} else {
		// Fallback: create a resolve tool with a local registry
		localPC := builtin.NewPendingChangesRegistry()
		registry.Register(builtin.NewResolveTool(localPC))
	}
	// Wire the change journal into every resolve tool (typed-nil guarded
	// inside SetJournal) so accepted changes are revertible via
	// `meept changes revert <id>`.
	if changeJournal != nil {
		for _, tool := range registry.List() {
			if rt, ok := tool.(*builtin.ResolveTool); ok {
				rt.SetJournal(changeJournal)
			}
		}
	}
	listDirTool := builtin.NewListDirectoryTool(checker)
	fileFindTool := builtin.NewFileFindTool(checker)
	fileGrepTool := builtin.NewFileGrepTool(checker)
	if secOrch != nil {
		listDirTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(listDirTool)
	registry.Register(fileFindTool)
	registry.Register(fileGrepTool)

	// Shell tool with security orchestrator for Tirith scanning.
	// Pass empty workingDir -- the shell tool resolves ~ (user home) as
	// default. The daemon's CWD is NOT the user's project directory.
	shellTool := builtin.NewShellExecuteTool("", 60*time.Second, ptyMgr)
	if secOrch != nil {
		shellTool.SetSecurityOrchestrator(secOrch)
		logger.Debug("Shell tool configured with security orchestrator")
	}
	if shellPermCfg.Preset != "" || len(shellPermCfg.Rules) > 0 {
		permTable, err := intsecurity.BuildPermissionTable(shellPermCfg.Preset, shellRulesFromConfig(shellPermCfg.Rules))
		if err != nil {
			logger.Error("shell permission table disabled: config invalid", "error", err)
		} else {
			shellTool.SetPermissionTable(permTable)
			// job-tools: hand the SAME table to the scheduler guard builder;
			// never build a second permission table.
			if permTableOut != nil {
				*permTableOut = permTable
			}
			logger.Info("Shell permission table wired",
				"preset", shellPermCfg.Preset, "rules", len(shellPermCfg.Rules))
			// CHOKEPOINT 2 (jev-command-gate leaf 02, Contract C4): the
			// permission-table ask arm. The store is opened lazily here too
			// (a table without a decision gate is a valid capture source).
			// Best-effort: open failure logs and capture stays disabled.
			//
			// Bughunt A1-4 fix: gateCap is an OUT-_PARAM pointer (like the
			// neighbouring knowledgeStoreOut), not a by-value sink. Assigned
			// by value, this lazy open never reached the NewComponents
			// caller: gateCap at the call site stayed nil on the default
			// (permission-table-only) boot, wireGateCaptureResolve never
			// ran, no permission_table_ask row was ever RESOLVED, and the
			// orphan store was never Closed. Threading it back keeps the
			// chokepoint-2 lane wired and the handle owned.
			if *gateCap == nil && securityEngine != nil {
				gc, gcErr := newGateCaptureStore(gatecapture.DefaultDBPath(), logger)
				if gcErr != nil {
					logger.Warn("gate capture store unavailable; capture disabled",
						"error", gcErr, "path", gatecapture.DefaultDBPath())
				} else {
					*gateCap = gc
					logger.Info("gate capture store open", "path", gatecapture.DefaultDBPath())
				}
			}
			if *gateCap != nil && securityEngine != nil {
				securityEngine.SetGateAskCapture(*gateCap)
			}
		}
	}
	shellTool.SetSecretScanner(secretScanner)
	if runtimeWireSandboxLater != nil {
		wire := runtimeWireSandboxLater
		switch {
		case wire.resolveErr != nil && wire.require:
			// Fail closed: refuse every command rather than degrade to
			// unsandboxed direct exec.
			shellTool.SetRefusingBackend(wire.resolveErr)
			logger.Error("Shell tool wired to REFUSING backend (sandbox required, unavailable)",
				"error", wire.resolveErr)
		case wire.resolveErr != nil:
			// Non-require resolution failure: preserve pre-leaf posture
			// (no manager wiring => direct exec) -- logged at startup.
		case wire.resolved != nil:
			shellTool.SetBackend(wire.resolved)
			logger.Info("Shell tool wired to resolved backend", "backend", wire.resolved.Name())
		default:
			// Resolution produced no backend: leave direct-exec posture.
		}
		runtimeWireSandboxLater = nil // consume; avoid stale reuse on re-init
	}
	if containerMgr != nil && !shellTool.BackendWired() {
		// Legacy path: manager built without sandbox resolution (e.g. tests
		// constructing components directly) still gets default-backend wiring.
		shellTool.SetRuntimeManager(containerMgr)
		logger.Info("Shell tool wired to runtime manager", "backend", containerMgr.DefaultBackend())
	}
	if ptyMgr != nil {
		logger.Info("Shell tool wired to PTY manager")
	}
	// Tool-layer spill: oversized shell output is tail-truncated and the full
	// combined output is spilled to $MEEPT_HOME/spill/tools/<session>/<id>.txt
	// via the shared SpillService (leaf 01; the sibling leaf 02 owns the TTL
	// sweep of this tree). Best-effort -- a spill failure never fails a command.
	// Uses the single hoisted daemon-wide instance (issue #238).
	shellTool.SetSpillWriter(spillSvc)
	registry.Register(shellTool)
	// job-tools: hand the registered shell tool to the scheduler guard builder
	// so it reuses the tool's exported risk classifier (no duplicated logic).
	if shellToolOut != nil {
		*shellToolOut = shellTool
	}

	// Git tools for commit workflow (workingDir set per-session)
	gitOverviewTool := builtin.NewGitOverviewTool("")
	gitSplitTool := builtin.NewGitSplitTool("")
	gitCommitTool := builtin.NewGitCommitTool("")
	registry.Register(gitOverviewTool)
	registry.Register(gitSplitTool)
	registry.Register(gitCommitTool)
	registry.Register(builtin.NewGitValidateTool())

	// Centralized SSRF guard for web tools ([security.ssrf], enabled by
	// default). When disabled the tools fall back to the legacy built-in
	// checks and a startup warning is logged.
	var webSSRFGuard *ssrf.Guard
	if ssrfCfg.Enabled {
		g, err := ssrf.NewGuard(ssrf.GuardConfig{
			AllowedHosts: ssrfCfg.AllowedHosts,
			AllowedCIDRs: ssrfCfg.AllowedCIDRs,
			BlockedCIDRs: ssrfCfg.BlockedCIDRs,
			MaxRedirects: ssrfCfg.MaxRedirects,
		})
		if err != nil {
			logger.Error("SSRF guard configuration invalid; web tools fall back to legacy checks", "error", err)
		} else {
			webSSRFGuard = g
		}
	} else {
		logger.Warn("SSRF guard disabled ([security.ssrf] enabled=false): web_fetch/web_search use legacy checks and are less protected against SSRF")
	}

	// Web fetch tool
	webFetchTool := builtin.NewWebFetchTool(30*time.Second, 100000)
	if secOrch != nil {
		webFetchTool.SetSecurityOrchestrator(secOrch)
	}
	if webSSRFGuard != nil {
		webFetchTool.SetSSRFGuard(webSSRFGuard)
	}
	registry.Register(webFetchTool)

	// PDF reading tool (plan 20260905-research-audit-tools, Contract A):
	// text-layer extraction for PDF URLs/files; scanned PDFs return an
	// explicit no-text-layer note rather than binary garbage.
	pdfReadTool := builtin.NewPDFReadTool(100000, webSSRFGuard)
	if secOrch != nil {
		pdfReadTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(pdfReadTool)

	// spreadsheet_write (plan 20260905-research-audit-tools, Contract C):
	// CSV/XLSX output for audit data; writes pass through the session
	// working-dir fence.
	registry.Register(builtin.NewSpreadsheetWriteTool())

	// Office tools (dsh-convergence leaf 06, contract C11.2-C11.5): the
	// model-facing office_docx / office_pptx / office_workbook authoring
	// tools, registered at the daemon seam exactly like the spreadsheet
	// precedent above. Each is the backing tool of a requires-tools-gated
	// skill in config/skills/office; execution of the skill is refused when
	// the tool is unavailable (internal/skills executor checkRequiredTools).
	registry.Register(builtin.NewOfficeDocxTool())
	registry.Register(builtin.NewOfficePptxTool())
	registry.Register(builtin.NewOfficeWorkbookTool())

	// Web search tool (MCP-first: searxng when connected; DuckDuckGo
	// direct-scrape fallback). The MCP manager is built earlier in
	// NewComponents (components.go:2159), so the provider can be attached
	// here; a nil manager leaves the tool on the DuckDuckGo-only path.
	webSearchTool := builtin.NewWebSearchTool(15 * time.Second)
	if webSSRFGuard != nil {
		webSearchTool.SetSSRFGuard(webSSRFGuard)
	}
	ensureMCPSearchProvider(webSearchTool, mcpManager)
	registry.Register(webSearchTool)

	// Browser automation tools ([browser], disabled by default). When
	// enabled, a per-session headless Chrome family is registered behind
	// the centralized SSRF guard. Disabled => tools absent from registry.
	if browserCfg.Enabled {
		browserMgr, err := browser.NewManager(browser.Config{
			Enabled:    true,
			ChromePath: browserCfg.ChromePath,
			Headless:   browserCfg.HeadlessEnabled(),
			MaxPages:   browserCfg.MaxPages,
		}, webSSRFGuard, logger)
		if err != nil {
			logger.Error("browser tools disabled: manager init failed", "error", err)
		} else {
			for _, bt := range builtin.NewBrowserTools(browserMgr) {
				registry.Register(bt)
			}
			logger.Info("browser automation tools registered", "headless", browserCfg.HeadlessEnabled(), "max_pages", browserCfg.MaxPages)
		}
	}

	// transcript_fetch ([transcript], disabled by default -- external
	// Python dependency, opt-in like [browser]). Disabled => the tool is
	// absent from the registry. Configured fields (python path, module,
	// timeout) flow straight into the tool's subprocess invocation.
	if transcriptCfg.Enabled {
		tool := builtin.NewTranscriptFetchTool(builtin.TranscriptConfig{
			PythonPath:        transcriptCfg.PythonPath,
			ModuleName:        transcriptCfg.ModuleName,
			TimeoutSeconds:    transcriptCfg.TimeoutSeconds,
			FallbackOutputDir: transcriptCfg.FallbackOutputDir,
		}, logger)
		// Summarize gating: a chatter is injected ONLY when
		// summarize_enabled (SetSummarizer is not called otherwise, so
		// summarize=true yields the tool's honest nil-chatter config
		// error). The threaded client is the chain default
		// (SummarizerClient) or the dedicated summarize_model client
		// when one was built -- selected at the NewComponents call site.
		// A nil client leaves the chatter unset and the tool's config
		// error is the honest runtime answer.
		if transcriptCfg.SummarizeEnabled {
			if summarizerClient != nil {
				tool.SetSummarizer(summarizerClient)
			}
			modelRef := "summarizer chain"
			if transcriptCfg.SummarizeModel != "" {
				modelRef = transcriptCfg.SummarizeModel
			}
			logger.Info("transcript summarize enabled", "model", modelRef)
		}
		registry.Register(tool)
		logger.Info("transcript_fetch tool registered",
			"python_path", transcriptCfg.PythonPath,
			"module_name", transcriptCfg.ModuleName,
			"timeout_seconds", transcriptCfg.TimeoutSeconds,
			"fallback_output_dir", transcriptCfg.FallbackOutputDir,
		)
	}

	// Knowledge-asset tools ([memory.knowledge], tree 04, disabled by
	// default). Disabled => the tools are absent from the registry
	// entirely (SHARED-CONVENTIONS §2.5: nothing enters prompts). The
	// consolidation-side store (knowledgeStore, opened by
	// wireKnowledgeAssets earlier in NewComponents) is shared when
	// available; otherwise (consolidation passes skipped -- no
	// ingest_dir/code_dirs -- or failed open) a fallback handle is opened
	// HERE and parked on knowledgeStoreOut so stopComponents closes it at
	// daemon shutdown (a function-local defer would close it as soon as
	// this function returns). A failed open is non-fatal: the tools stay
	// unregistered, an honest Error is logged.
	if knowledgeCfg.Enabled {
		knowledgeStore := knowledgeConsolidationStore
		if knowledgeStore == nil {
			ks, kErr := knowledge.New(knowledgeDataDir, knowledgeCfg.MaxPages, logger.With("component", "knowledge-store"))
			if kErr != nil {
				logger.Error("knowledge tools disabled: store open failed", "error", kErr, "data_dir", knowledgeDataDir)
				// Not fatal here -- only the knowledge tool family is skipped.
				// Previously this was a bare `return` that aborted the WHOLE
				// registerBuiltinTools call, silently gutting the rest of the
				// registry (memory, task, scheduler, image/video, tool_view).
				// Leave knowledgeStore nil; the guard below skips this family
				// while every later registration still happens (bughunt H2).
				knowledgeStore = nil
			} else {
				knowledgeStore = ks
				if knowledgeStoreOut != nil {
					*knowledgeStoreOut = ks
				}
			}
		}
		if knowledgeStore != nil {
			toolStore := knowledge.NewToolStore(knowledgeStore)
			registry.Register(builtin.NewKnowledgeSearchTool(toolStore))
			registry.Register(builtin.NewKnowledgeReadTool(toolStore))
			registry.Register(builtin.NewKnowledgeIngestTool(toolStore))
			// knowledge_impact completes the family (tree 04 L4): the
			// code-index impact surface, bound to the same store.
			registerKnowledgeImpactTool(registry, knowledgeStore)
			logger.Info("knowledge tools registered", "data_dir", knowledgeDataDir, "max_pages", knowledgeCfg.MaxPages)
		}
	}

	// skills_create / skills_patch (skill authoring). Unconditionally
	// registered: the writer and registry come from the skills system,
	// initialized earlier in NewComponents, so the handles are live here.
	// Self-modification risk is governed by the security engine's HIGH
	// seed rules, not by an enable flag.
	registerSkillAuthoringTools(registry, skillAuthoringContext{
		writer:   skillWriter,
		registry: skillRegistry,
	}, logger)
	logger.Info("skill authoring tools registered", "tools", []string{"skills_create", "skills_patch"})

	// Image/video generation (models.json5 refs)
	media := config.EffectiveMediaConfig(mediaCfg)
	timeout := time.Duration(media.TimeoutSeconds) * time.Second
	imageTool := builtin.NewGenerateImageTool(resolver, media.OutputDir, timeout)
	videoTool := builtin.NewGenerateVideoTool(resolver, media.OutputDir, timeout)
	if tokenStore != nil {
		imageTool.SetTokenResolver(tokenStore)
		videoTool.SetTokenResolver(tokenStore)
	}
	registry.Register(imageTool)
	registry.Register(videoTool)

	// Memory tools (only if memory manager is available AND successfully initialized)
	if memoryMgr != nil && memoryMgr.IsInitialized() {
		registry.Register(builtin.NewMemoryStoreTool(memoryMgr))
		registry.Register(builtin.NewMemorySearchTool(memoryMgr))
		// memory_fact_search (harness-eval leaf 12, contract C6): typed
		// user-memory fact retrieval over the FactStore.
		registry.Register(builtin.NewMemoryFactSearchTool(memoryMgr))
		registry.Register(builtin.NewMemoryGetContextTool(memoryMgr))
		registry.Register(builtin.NewMemoryGetVersionTool(memoryMgr))
		registry.Register(builtin.NewMemoryVoteTool(memoryMgr))
		registry.Register(builtin.NewMemoryGetVersionHistoryTool(memoryMgr))

		// Memory curation tools (retain/recall/reflect)
		registry.Register(builtin.NewMemoryRetainTool(memoryMgr))
		registry.Register(builtin.NewMemoryRecallTool(memoryMgr))
		// Memory reflect tool requires LLM client
		if llmClient != nil {
			reflectTool := builtin.NewMemoryReflectTool(memoryMgr, llmClient)
			// Wire the knowledge graph so the reflect tool can surface
			// contradiction/superseded epistemic edges in its output.
			if g := memoryMgr.Graph(); g != nil {
				reflectTool.SetGraph(g)
			}
			registry.Register(reflectTool)
			logger.Debug("Registered memory_reflect tool")
		}
		logger.Debug("Registered memory curation tools")

		logger.Debug("Registered memory tools")

		// Epistemic memory tools (Path A: explicit retention + destructive actions)
		registry.Register(builtin.NewRetainClaimTool(memoryMgr))
		registry.Register(builtin.NewListExpiredClaimsTool(memoryMgr))
		registry.Register(builtin.NewRetainDecisionTool(memoryMgr))
		registry.Register(builtin.NewRetainPredictionTool(memoryMgr))
		registry.Register(builtin.NewMarkSupersededTool(memoryMgr, memoryMgr.Graph()))
		registry.Register(builtin.NewMarkResolvedTool(memoryMgr))
		registry.Register(builtin.NewRecordReviewTool(memoryMgr))
		registry.Register(builtin.NewRejectClaimTool(memoryMgr))
		registry.Register(builtin.NewPurgeAutoClaimsTool(memoryMgr))
		logger.Debug("Registered epistemic memory tools")
	} else if memoryMgr != nil {
		logger.Warn("Memory tools not registered: memory manager not initialized")
	}

	// Task tools (only if task store is available)
	if taskStore != nil {
		registry.Register(builtin.NewTaskCreateTool(taskStore))
		registry.Register(builtin.NewTaskGetTool(taskStore))
		registry.Register(builtin.NewTaskListTool(taskStore))
		registry.Register(builtin.NewTaskUpdateTool(taskStore))
		// task_summarize: optional LLM summary of a task.
		if summarizerChatter != nil {
			if st := builtin.NewTaskSummarizeTool(summarizerChatter); st != nil {
				st.SetStore(taskStore)
				registry.Register(st)
			}
		}
		logger.Debug("Registered task tools")
	}

	// tool_view (leaf 02): exposes full parameter schemas on demand so
	// indexed schema mode can stub non-core tools in GetDefinitions(). The
	// registry itself always returns full-fidelity tools via Get(name), so
	// expansions never lose schema data. LRU size 0 -> builtin default 32.
	registry.Register(builtin.NewToolViewTool(registry, 0))

	// tool_search (leaf 04): the search meta-tool for indexed/predicted
	// exposure. It scans the FULL registry (the role ceiling), never the
	// filtered active subset, so unlisted-but-in-ceiling tools stay
	// discoverable. The daemon registers it against the full registry; the
	// exposure engine (leaf 05) re-bounds it to a ceiling-filtered view via
	// SetScope when dynamic exposure is on.
	registry.Register(builtin.NewToolSearchTool(registry))

	logger.Info("Registered builtin tools", "count", registry.Count())
}

// detectProjectLanguage probes for common project manifest files and returns
// the primary language, or an empty string when no indicator is found.
func detectProjectLanguage(dir string) string {
	indicators := []struct {
		file string
		lang string
	}{
		{"go.mod", "go"},
		{"package.json", "javascript"},
		{"Cargo.toml", "rust"},
		{"pyproject.toml", "python"},
		{"requirements.txt", "python"},
		{"pom.xml", "java"},
		{"build.gradle", "java"},
		{"build.gradle.kts", "java"},
		{"CMakeLists.txt", "c++"},
		{"Makefile", "make"},
		{"mix.exs", "elixir"},
		{"Gemfile", "ruby"},
	}
	for _, ind := range indicators {
		if _, err := os.Stat(filepath.Join(dir, ind.file)); err == nil {
			return ind.lang
		}
	}
	return ""
}

// registerPlatformTools registers platform introspection tools.
// Called after AgentRegistry is created since platform_agents needs it.
func registerPlatformTools(
	registry *tools.Registry,
	agentRegistry *agent.AgentRegistry,
	statusHandler *StatusHandler,
	mcpManager *mcp.Manager,
	msgBus *bus.MessageBus,
	logger *slog.Logger,
) {
	// Platform status tool - uses StatusHandler.getStatus
	var statusFunc func() map[string]any
	if statusHandler != nil {
		statusFunc = func() map[string]any {
			return map[string]any{
				KeyStatus:        StateRunning,
				"uptime_seconds": time.Since(statusHandler.startTime).Seconds(),
				"version":        "0.2.0-go",
			}
		}
	}
	registry.Register(builtin.NewPlatformStatusTool(statusFunc))

	// Project info tool - resolves current project metadata at call time.
	// The closure receives a workingDir string: when non-empty (set via
	// SetWorkingDirFunc from a session-scoped loop), it probes THAT directory;
	// when empty, it returns "no project bound" -- the daemon's own CWD is
	// almost never the user's project, so probing it is misleading.
	projectInfoFunc := func(workingDir string) map[string]any {
		if workingDir == "" {
			return map[string]any{"status": "no project bound"}
		}
		wd := workingDir
		info := map[string]any{
			"name": filepath.Base(wd),
			"path": wd,
		}
		if branch, err := exec.Command("git", "-C", wd, "branch", "--show-current").Output(); err == nil {
			info["branch"] = strings.TrimSpace(string(branch))
		}
		if statusOut, err := exec.Command("git", "-C", wd, "status", "--porcelain").Output(); err == nil {
			info["dirty"] = strings.TrimSpace(string(statusOut)) != ""
		}
		if lang := detectProjectLanguage(wd); lang != "" {
			info["language"] = lang
		}
		return info
	}
	registry.Register(builtin.NewProjectInfoTool(projectInfoFunc))

	// Platform agents tool
	platformAgentsTool := builtin.NewPlatformAgentsTool(agentRegistry)
	registry.Register(platformAgentsTool)

	// Platform tools tool
	registry.Register(builtin.NewPlatformToolsTool(registry))

	// Delegate task tool (for multi-agent routing)
	registry.Register(builtin.NewDelegateTaskTool(agentRegistry))

	// Request handoff tool (dynamic mid-task agent re-routing)
	agentExistFn := func(agentID string) bool {
		_, ok := agentRegistry.GetSpec(agentID)
		return ok
	}
	handoffTool := builtin.NewRequestHandoffTool(msgBus, agentExistFn)
	// Unknown-target errors list the roster so the calling agent can
	// self-correct (named-agent routing follow-up -- roster agents outside
	// the capability table, executor: acp employees included).
	handoffTool.SetAgentLister(func() []string {
		var names []string
		for _, spec := range agentRegistry.ListSpecs() {
			if spec != nil && spec.Enabled {
				names = append(names, spec.ID)
			}
		}
		return names
	})
	registry.Register(handoffTool)

	// Request review tool (inline review during agent execution)
	registry.Register(builtin.NewRequestReviewTool(agentRegistry, nil))

	// MCP servers tool - lists connected MCP servers
	if mcpManager != nil {
		registry.Register(builtin.NewMCPServersTool(func() []builtin.MCPServerInfo {
			serverNames := mcpManager.ListServers()
			infos := make([]builtin.MCPServerInfo, 0, len(serverNames))
			for _, name := range serverNames {
				info := builtin.MCPServerInfo{
					Name:      name,
					Connected: mcpManager.IsServerConnected(name),
				}
				if client := mcpManager.GetClient(name); client != nil {
					info.ToolCount = len(client.ListTools())
				}
				infos = append(infos, info)
			}
			return infos
		}))
	}

	logger.Debug("Registered platform tools")
}

// registerTemplateTools registers template-related tools if the template
// registry is available. These tools allow agents to discover, invoke, and
// manage prompt templates at runtime.
func registerTemplateTools(
	registry *tools.Registry,
	templateRegistry *templates.Registry,
	logger *slog.Logger,
) {
	if templateRegistry == nil {
		logger.Debug("Template tools not registered: no template registry")
		return
	}

	registry.Register(builtin.NewTemplateInvokeTool(templateRegistry))
	registry.Register(builtin.NewTemplateListTool(templateRegistry))
	registry.Register(builtin.NewTemplateClearTool(templateRegistry))

	logger.Debug("Registered template tools", "template_count", templateRegistry.Count())
}

// registerCollaborationTools registers workspace_yield and initiate_collaboration tools,
// wiring their callbacks into the CollaborationEngine.
func registerCollaborationTools(
	registry *tools.Registry,
	collabEngine *agent.CollaborationEngine,
	logger *slog.Logger,
) {
	if collabEngine == nil {
		logger.Debug("Collaboration tools not registered: no collaboration engine")
		return
	}

	// Workspace yield tool for pair programming turn management
	yieldTool := builtin.NewWorkspaceYieldTool()
	yieldTool.SetCallback(func(ctx context.Context, action, feedback string) error {
		// The yield callback is a no-op at the tool level; the PairProgrammingDriver
		// manages turn state directly via its own TurnManager. The callback exists
		// so the driver can intercept yields when wired through the engine.
		return nil
	})
	registry.Register(yieldTool)

	// Initiate collaboration tool for agent-initiated sessions
	collabTool := builtin.NewInitiateCollaborationTool()
	collabTool.SetCallback(collabEngine.HandleInitiatedCollaboration)
	registry.Register(collabTool)

	logger.Debug("Registered collaboration tools", "tools", "workspace_yield,initiate_collaboration")
}

// setDispatchSubmitter sets the dispatch submitter used by the team.assign
// node-prefix routing. Thread-safe; called by wireClusterResources.
func (c *Components) setDispatchSubmitter(ds rpc.DispatchSubmitter) {
	c.dispatchSubmitterMu.Lock()
	defer c.dispatchSubmitterMu.Unlock()
	c.dispatchSubmitter = ds
}

// getDispatchSubmitter returns the current dispatch submitter. Thread-safe.
func (c *Components) getDispatchSubmitter() rpc.DispatchSubmitter {
	c.dispatchSubmitterMu.RLock()
	defer c.dispatchSubmitterMu.RUnlock()
	return c.dispatchSubmitter
}

// registerTeamTools registers all team tools (including preset teams) with the
// tool registry, wiring their callbacks into the TeamOrchestrator.
// dispatchSubmitterFn is an optional callback that returns the current
// dispatch submitter; when non-nil and an agent ID has the "node:" prefix,
// the task is routed via gRPC dispatch (spec §2.3 α).
func registerTeamTools(
	registry *tools.Registry,
	teamOrch *agent.TeamOrchestrator,
	msgBus *bus.MessageBus,
	logger *slog.Logger,
	dispatchSubmitterFn func() rpc.DispatchSubmitter,
) {
	if teamOrch == nil {
		logger.Debug("Team tools not registered: no team orchestrator")
		return
	}

	callbacks := &builtin.TeamCallbacks{
		CreateTeam: func(ctx context.Context, config builtin.TeamCreateConfig) (string, error) {
			req := agent.TeamStartRequest{
				TaskID:          config.TaskDescription,
				LeadAgent:       config.LeadAgent,
				Roster:          config.Roster,
				TaskDescription: config.TaskDescription,
				MaxConcurrent:   config.MaxConcurrent,
			}
			// Generate a session ID
			req.SessionID = id.Generate("team-")

			// Publish to team.start bus topic so the TeamOrchestrator picks it up
			payload, err := json.Marshal(req)
			if err != nil {
				return "", fmt.Errorf("failed to marshal team start request: %w", err)
			}
			busMsg := &models.BusMessage{
				ID:        id.Generate("team-create-"),
				Type:      models.MessageTypeEvent,
				Topic:     agent.TopicTeamStart,
				Source:    "daemon-team-tools",
				Timestamp: time.Now().UTC(),
				Payload:   payload,
			}
			msgBus.Publish(agent.TopicTeamStart, busMsg)
			logger.Debug("Published team.start event", "session_id", req.SessionID)

			return req.SessionID, nil
		},
		CreatePresetTeam: func(ctx context.Context, presetName string, taskDescription string, maxConcurrentOverride int) (string, error) {
			teamCfg, err := agent.ApplyPreset(presetName, taskDescription)
			if err != nil {
				return "", fmt.Errorf("invalid preset: %w", err)
			}
			if maxConcurrentOverride > 0 {
				teamCfg.MaxConcurrent = maxConcurrentOverride
			}

			req := agent.TeamStartRequest{
				SessionID:       id.Generate("team-"),
				TaskID:          taskDescription,
				LeadAgent:       teamCfg.LeadAgent,
				Roster:          teamCfg.Roster,
				TaskDescription: taskDescription,
				MaxConcurrent:   teamCfg.MaxConcurrent,
				MemberTimeout:   teamCfg.MemberTimeout,
			}

			// Publish to team.start bus topic so the TeamOrchestrator picks it up
			payload, err := json.Marshal(req)
			if err != nil {
				return "", fmt.Errorf("failed to marshal preset team start request: %w", err)
			}
			busMsg := &models.BusMessage{
				ID:        id.Generate("team-preset-"),
				Type:      models.MessageTypeEvent,
				Topic:     agent.TopicTeamStart,
				Source:    "daemon-team-tools",
				Timestamp: time.Now().UTC(),
				Payload:   payload,
			}
			msgBus.Publish(agent.TopicTeamStart, busMsg)
			logger.Debug("Published team.start event for preset", "session_id", req.SessionID, "preset", presetName)

			return req.SessionID, nil
		},
		AssignTask: func(ctx context.Context, teamID string, assignment builtin.TaskAssignment) error {
			// Cluster dispatch: detect "node:<nodeID>:<agentID>" prefix
			// and route to the remote daemon via gRPC dispatch (spec §2.3 α).
			if strings.HasPrefix(assignment.AgentID, "node:") {
				nodeID, remainingAgentID, ok := rpc.SplitNodePrefixedAgentID(assignment.AgentID)
				if ok && nodeID != "" && remainingAgentID != "" {
					if dispatchSubmitterFn != nil {
						ds := dispatchSubmitterFn()
						if ds != nil {
							_, err := rpc.DispatchTaskViaNode(ctx, ds, nodeID, remainingAgentID, assignment.Subtask)
							return err
						}
					}
					return fmt.Errorf("dispatch feature not enabled: cannot route to node %s", nodeID)
				}
				return fmt.Errorf("invalid node-prefixed agent ID: %s", assignment.AgentID)
			}
			return teamOrch.AssignSubtask(ctx, teamID, agent.SubtaskAssignment{
				AgentID:  assignment.AgentID,
				Subtask:  assignment.Subtask,
				Priority: assignment.Priority,
			})
		},
		GetStatus: func(ctx context.Context, teamID string) (*builtin.TeamStatusResult, error) {
			state, err := teamOrch.Status(ctx, teamID)
			if err != nil {
				return nil, err
			}

			memberResults := make(map[string]*builtin.MemberStatusInfo, len(state.MemberResults))
			for agentID, mr := range state.MemberResults {
				memberResults[agentID] = &builtin.MemberStatusInfo{
					AgentID: mr.AgentID,
					Status:  string(mr.Status),
					Output:  mr.Output,
					Error:   mr.Error,
				}
			}

			return &builtin.TeamStatusResult{
				SessionID:     state.SessionID,
				LeadAgent:     state.LeadAgent,
				Phase:         state.Phase,
				MemberResults: memberResults,
			}, nil
		},
		SendMessage: func(ctx context.Context, teamID string, msg builtin.TeamMessage) error {
			return teamOrch.BroadcastMessage(ctx, teamID, agent.TeamBroadcastMessage{
				Content:     msg.Content,
				TargetAgent: msg.TargetAgent,
				MessageType: msg.MessageType,
			})
		},
		SubmitResult: func(ctx context.Context, teamID string, result builtin.MemberResult) error {
			return teamOrch.ReceiveResult(ctx, teamID, agent.TeamMemberResultSubmission{
				AgentID:   result.AgentID,
				Output:    result.Output,
				Status:    result.Status,
				Artifacts: result.Artifacts,
			})
		},
	}

	builtin.RegisterTeamTools(registry, callbacks)

	logger.Debug("Registered team tools with preset support",
		"tools", "platform_team_create,team_preset_create,team_assign,team_status,team_message,team_result",
	)
}

// registerMCPTools registers all tools from MCP servers with the tool registry.
// When sanitizer is non-nil, each MCPTool is configured to scrub result content
// for injection patterns before it reaches the LLM.
func registerMCPTools(
	registry *tools.Registry,
	mcpManager *mcp.Manager,
	sanitizer mcp.Sanitizer,
	logger *slog.Logger,
) {
	if mcpManager == nil {
		return
	}

	// Get all LLM tool definitions from MCP servers
	defs := mcpManager.AllLLMDefinitions()
	if len(defs) == 0 {
		logger.Debug("No MCP tools to register")
		return
	}

	// Register each tool
	for _, def := range defs {
		// Extract server name from the prefixed tool name
		serverName := ""
		if idx := findDot(def.Function.Name); idx > 0 {
			serverName = def.Function.Name[:idx]
		}

		tool := mcp.NewMCPTool(def, mcpManager, serverName)
		if sanitizer != nil {
			tool.SetSanitizer(sanitizer)
		}
		registry.Register(tool)
	}

	logger.Info("Registered MCP tools", "count", len(defs))
}

// newMCPSanitizer adapts a *intsecurity.Orchestrator to the mcp.Sanitizer
// interface. Returns nil when orch is nil or has no InputSanitizer, so the
// caller can pass the result directly to registerMCPTools / SetSanitizer
// without an additional nil-guard.
func newMCPSanitizer(orch *intsecurity.Orchestrator) mcp.Sanitizer {
	if orch == nil || orch.InputSanitizer() == nil {
		return nil
	}
	return mcp.NewSecuritySanitizer(func(text string) mcp.SanitizeResult {
		r := orch.InputSanitizer().Sanitize(text)
		return mcp.SanitizeResult{
			CleanText:       r.CleanText,
			WasModified:     r.WasModified,
			ThreatsDetected: len(r.ThreatsDetected),
		}
	})
}

// findDot finds the index of the first dot in a string.
func findDot(s string) int {
	for i, c := range s {
		if c == '.' {
			return i
		}
	}
	return -1
}
