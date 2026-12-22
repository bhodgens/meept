package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B04): the template agent loop's option list and
// the typed-event/hook wiring that constructs the loop. Each body is the
// original block verbatim -- same statements, same order, same error
// semantics -- so boot behaviour is unchanged. The S08 stage keeps its inline
// failure cleanup: the soul seed/provider errors return from the stage exactly
// where they returned from NewComponents, and the caller returns them at the
// same logical position.

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/groups"
	"github.com/bhodgens/meept/internal/llm"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/security/pii"
	"github.com/bhodgens/meept/internal/tools/builtin"
)

// stageS07AgentLoopResult carries the two handles S07 produces that cross the
// stage boundary: the template loop's option list (consumed by the S08
// hook/loop-construction stage) and the shared quota-episode tracker (mirrored
// into the agent registry config much later in the boot).
type stageS07AgentLoopResult struct {
	agentOpts    []agent.LoopOption
	quotaTracker *agent.QuotaEpisodeTracker
}

// stageS07AgentLoop builds the template agent loop's option list: message bus +
// logger, interactive-lane slot priority, the repeat-error breaker budget, the
// shared quota-episode tracker, the LLM chatter (provider manager or primary
// client), the model resolver, and every construction-time config mirror
// (compaction, append-only prompt, selection, tool digest, prompt masking)
// plus the optional dependencies already built by earlier stages (security,
// tool registry, shadow, learning, capture, adapters, usage tracker, trace
// writer, result cache, watchdog, hallucination detector, artifact manager,
// TT-SR, reflection collector).
func stageS07AgentLoop(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) stageS07AgentLoopResult {
	// Create agent loop
	agentOpts := []agent.LoopOption{
		agent.WithMessageBus(msgBus),
		agent.WithLoopLogger(logger),
		// Tool-call idempotency (issue #298 first slice): nil when
		// tools.idempotency.enabled is false or the store failed to
		// open — the loop then constructs its executor without the
		// dedupe seam (byte-identical legacy). Shared with per-session
		// clones via ConfigSnapshot's executor clone.
		agent.WithToolIdempotency(c.ToolIdempotency),
		// D11 slot priority (tree 04 leaf 03): the daemon loop is the
		// user-facing chat loop -- its llm.Chat turns acquire model
		// slots on the interactive lane when concurrency is capped.
		// Per-session clones inherit the flag via ConfigSnapshot.
		agent.WithInteractiveTurns(true),
		// Repeat-error breaker budget (agent.guards.repeat_error_limit):
		// the config is the source of truth; the option threads the
		// loaded value into the loop (<=0 raw values fall back to the
		// default 3 at the breaker). Per-session clones inherit it via
		// ConfigSnapshot; the registry path carries it through
		// RegistryConfig.Guards.
		agent.WithRepeatErrorBudget(cfg.Agent.Guards.RepeatErrorLimit),
	}

	// Quota episode tracker (quota-reset-resilience): shared singleton that
	// tracks provider quota episodes, fires 12h/20h/24h escalation events on
	// its background reaper, and drives the agent state machine
	// running -> quota_wait -> blocked -> idle. Shared with per-session
	// clones via AgentLoop.ConfigSnapshot and the agent registry below.
	quotaTracker := agent.NewQuotaEpisodeTracker(logger.With("component", "quota-tracker"))
	agentOpts = append(agentOpts, agent.WithQuotaTracker(quotaTracker))
	// Use provider manager if available, otherwise use client directly
	if c.LLMProvider != nil {
		agentOpts = append(agentOpts, agent.WithLLMChatter(c.LLMProvider))
	} else if c.LLMClient != nil {
		agentOpts = append(agentOpts, agent.WithLLMClient(c.LLMClient))
	}
	// Model resolver (decision-compaction lane + alias resolution): the
	// template loop's ContextFirewall derives its DecisionClient from
	// loop.resolver AT CONSTRUCTION -- without the resolver the client is
	// never Available() and selectSummarizerForCompressor always passes
	// the legacy summarizer through, silently killing the
	// compaction.decision_enabled lane for every clone too.
	if c.LLMResolver != nil {
		agentOpts = append(agentOpts, agent.WithResolver(c.LLMResolver))
	}
	// Compaction config must reach the loop BEFORE NewAgentLoop bakes the
	// ContextFirewall (the firewall's summarizer selection is
	// construction-time; the later SetCompactionConfig call only updates
	// the loop config, not the already-built firewall).
	agentOpts = append(agentOpts, agent.WithCompactionConfig(cfg.Compaction))
	// Append-only turn prompt (20261202-context-engineering C3): plain
	// config copy via WithAgentConfig merge — per-session clones inherit
	// it through WithAgentConfig in ConfigSnapshot.
	agentOpts = append(agentOpts, agent.WithAppendOnlyPromptConfig(cfg.Agent.AppendOnlyPrompt))
	// Scored membership selection (20261202-context-engineering C8,
	// leaves 05-01+05-02): construction-time wiring; the
	// SetSelectionConfig call below catches post-construction config
	// reloads.
	agentOpts = append(agentOpts, agent.WithSelectionConfig(cfg.Agent.Selection))
	// Tool digest-at-entry (20261202-context-engineering leaf 03-03):
	// construction-time wiring; the SetToolDigestConfig call below catches
	// post-construction config reloads.
	agentOpts = append(agentOpts, agent.WithToolDigestConfig(cfg.Agent.ToolDigest))
	// Break-even observation masking (20261202-context-engineering C4,
	// leaf 03-02): construction-time wiring; the SetPromptMaskingConfig
	// call below catches post-construction config reloads.
	agentOpts = append(agentOpts, agent.WithPromptMaskingConfig(cfg.Agent.PromptMasking))
	if c.SecurityChecker != nil {
		agentOpts = append(agentOpts, agent.WithSecurityChecker(c.SecurityChecker))
	}
	if c.SecurityOrchestrator != nil {
		agentOpts = append(agentOpts, agent.WithSecurityOrchestrator(c.SecurityOrchestrator))
		logger.Info("Agent loop configured with security orchestrator")
	}
	if c.ToolRegistry != nil {
		agentOpts = append(agentOpts, agent.WithToolRegistry(c.ToolRegistry))
	}
	if c.ShadowManager != nil {
		agentOpts = append(agentOpts, agent.WithShadowManager(c.ShadowManager))
		logger.Info("Agent loop configured with shadow training")
	}
	// Wire learning pipeline for pattern extraction
	if c.LearningPipeline != nil {
		lpAdapter := &learningPipelineAdapter{pipeline: c.LearningPipeline}
		agentOpts = append(agentOpts, agent.WithLearningPipeline(lpAdapter))
		logger.Info("Agent loop configured with learning pipeline")
	}
	// Wire LoRA learning capture recorder
	if c.LearningCapture != nil {
		agentOpts = append(agentOpts, agent.WithLearningCapture(c.LearningCapture))
		logger.Info("agent loop configured with learning capture")
	}
	// Wire LoRA adapter router for domain-routed inference
	if c.AdapterRouter != nil {
		agentOpts = append(agentOpts, agent.WithAdapterRouter(c.AdapterRouter))
		logger.Info("agent loop configured with adapter router")
	}
	// Wire skill usage tracker for closed-loop skill evolution
	if c.SkillUsageTracker != nil {
		utAdapter := &skillUsageTrackerAdapter{tracker: c.SkillUsageTracker}
		agentOpts = append(agentOpts, agent.WithUsageTracker(utAdapter))
		logger.Info("Agent loop configured with skill usage tracker")
	}
	// Wire turn-level trace persistence (WikiSkill raw layer): every
	// learning-eligible turn -- success AND failure -- records an immutable
	// trace through the shared store. Opt-in with [skills.wiki]; nil store
	// (wiki disabled) keeps the loop unwired.
	if c.TraceStore != nil {
		ts := c.TraceStore
		agentOpts = append(agentOpts, agent.WithTraceWriter(
			agent.NewTraceStoreWriter(func(p agent.TraceRecordPayload) (string, error) {
				return traceStorePersist(ts, p)
			}),
		))
		logger.Info("Agent loop configured with trace writer")
	}
	// Wire result cache
	if c.ResultCache != nil {
		agentOpts = append(agentOpts, agent.WithResultCache(c.ResultCache))
		logger.Info("Agent loop configured with result cache")
	}
	// Wire progress tracking
	if cfg.Agent.ProgressEnabled {
		agentOpts = append(agentOpts, agent.WithProgressEnabled(true))
		logger.Info("Agent loop configured with progress tracking")
	}
	// Wire watchdog for stuck/timeout monitoring
	if c.Watchdog != nil {
		agentOpts = append(agentOpts, agent.WithWatchdog(c.Watchdog))
		logger.Info("Agent loop configured with watchdog")
	}
	// Wire hallucination detection
	if c.HallucinationDetector != nil {
		agentOpts = append(agentOpts, agent.WithHallucinationDetector(c.HallucinationDetector))
		logger.Info("Agent loop configured with hallucination detection")
	}
	// Wire artifact manager for CLAUDE.md context injection
	if c.ArtifactManager != nil {
		agentOpts = append(agentOpts, agent.WithArtifactManager(c.ArtifactManager))
		logger.Info("Agent loop configured with artifact manager")
	}
	// Wire TT-SR stream rule enforcement
	if c.TTSRManager != nil {
		agentOpts = append(agentOpts, agent.WithTTSRManager(c.TTSRManager))
		logger.Info("Agent loop configured with TT-SR stream rule enforcement",
			"rules", len(c.TTSRManager.Rules()),
		)
	}
	// Wire immediate self-reflection (Turbo Thread E)
	// Leaf 03 (voice-comms-fixes): reflection used to receive c.LLMClient —
	// the main chat client resolved from c.ModelsConfig, whose ${VAR}
	// expansion is process-env-only (internal/config ExpandEnvVars). Under a
	// launchd-spawned daemon the cloud key in models.json5 expanded to
	// empty, so every per-turn reflection call hit the default cloud model
	// unauthenticated and logged "reflection failed: HTTP 401 ... Token not
	// provided" once per turn. The auxiliary clients are resolver-built
	// (env-script expansion + noAuth local runtimes); prefer them.
	if rcClassifier := reflectionClassifierClient(c); cfg.ReflectionCollector.Enabled && rcClassifier != nil {
		reflectionLoader := agent.NewDaemonPlannerTemplateLoader("config/prompts")
		reflectionCollector := agent.NewReflectionCollector(
			cfg.ReflectionCollector,
			rcClassifier,
			"", // classifierModel -- empty = use Client's configured model
			reflectionLoader,
			".meept/improvements.md",
			logger.With("component", "reflection-collector"),
		)
		agentOpts = append(agentOpts, agent.WithReflectionCollector(reflectionCollector))
		c.ReflectionCollector = reflectionCollector
		logger.Info("Agent loop configured with reflection collector",
			"inactivity_minutes", cfg.ReflectionCollector.InactivityMinutes,
			"timer_interval_minutes", cfg.ReflectionCollector.TimerIntervalMinutes,
		)
	}
	// Always set an agent ID for security checks - use "default" when multi-agent is disabled
	agentOpts = append(agentOpts, agent.WithAgentID("default"))
	return stageS07AgentLoopResult{
		agentOpts:    agentOpts,
		quotaTracker: quotaTracker,
	}
}

// stageS08HooksAndGates wires the typed event emitter and the hook registry
// (security before-tool-call + transform-context, inter-agent taint, secret
// obfuscation, PII restore, decision gate with its gate-capture store, JeV
// score gate), appends the event/hook options, and then constructs the
// template loop itself -- skill-state runtime option, NewAgentLoop, group
// resolution, multiuser scope, refusal/supervisor mirrors, the soul provider,
// and the loop-side config mirrors (context firewall, schema mode, compaction,
// tool digest + spill service, append-only prompt, selection, prompt masking).
//
// The soul seed/provider failures return from here exactly as they returned
// from NewComponents (partial construction, caller returns the error), so the
// inline failure cleanup is preserved byte for byte.
func stageS08HooksAndGates(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, agentOpts []agent.LoopOption, decisionGate *builtin.DecisionGateHook, gateCap *gateCaptureStore, spillSvc *llm.SpillService, groupsResolver *groups.Resolver) (*agent.HookRegistry, error) {
	// Wire typed event system and hooks
	hookRegistry := agent.NewHookRegistry(logger.With("component", "hook-registry"))
	emitter := agent.NewEventEmitter("default", msgBus, logger.With("component", "event-emitter"))

	// Register security hooks if security orchestrator is available
	if c.SecurityOrchestrator != nil {
		if beforeTC := agent.NewSecurityBeforeToolCall(c.SecurityOrchestrator, logger.With("hook", "security-before-tool")); beforeTC != nil {
			hookRegistry.RegisterBeforeToolCall("security-before-tool", agent.HookPriorityCritical, beforeTC)
			logger.Info("Registered security BeforeToolCall hook with comprehensive logging")
		}
		if transformCtx := agent.NewSecurityTransformContext(c.SecurityOrchestrator, logger.With("hook", "security-transform")); transformCtx != nil {
			hookRegistry.RegisterTransformContext("security-transform", agent.HookPriorityCritical, transformCtx)
			logger.Info("Registered security TransformContext hook with comprehensive logging")
		}
	}

	// Register the inter-agent taint hook (agent-boundary-hardening leaf 02,
	// contract C5-A): gated on [security.taint] enabled, HookPriorityCritical
	// peer registered directly AFTER security-before-tool (equal-priority
	// peers keep insertion order). Typed-nil guards at every seam: a nil
	// hook (constructor refuses a nil tracker) skips registration, never
	// panics. Disabled config = absent, byte-identical daemon behavior.
	c.TaintTracker = newTaintTrackerIfEnabled(cfg, logger)
	if c.Security.Taint.Enabled && c.TaintTracker != nil {
		taintHook := agent.NewTaintBeforeToolCall(c.TaintTracker, logger.With("hook", "inter-agent-taint"), buildTaintHookConfig(&c.Security))
		if taintHook != nil {
			hookRegistry.RegisterBeforeToolCall("inter-agent-taint", agent.HookPriorityCritical, taintHook)
			logger.Info("Registered inter-agent taint BeforeToolCall hook",
				"mode", c.Security.AgentHandoffMode,
			)
		}
	}

	// Register secret obfuscation hook to protect secrets from LLM exposure.
	secretObfuscator := intsecurity.NewSecretObfuscator()
	// Resolve through config so MEEPT_HOME applies (isolated rigs never read
	// the operator's ~/.meept/secrets.json5).
	secretsPath := config.MeeptPath("secrets.json5")
	if err := secretObfuscator.LoadFromConfig(secretsPath); err != nil {
		logger.Warn("failed to load secrets config", "path", secretsPath, "error", err)
	}
	if secretHook := agent.NewSecretObfuscationHook(secretObfuscator, logger.With("hook", "secret-obfuscation")); secretHook != nil {
		hookRegistry.RegisterTransformContext("secret-obfuscation", agent.HookPriorityCritical, secretHook)
		logger.Info("Registered secret obfuscation hook")
	}

	// PII unmasking proxy restore lane ([security.pii], pii leaf 02).
	// Opt-in default-off: no config, no store, no registration -
	// byte-identical daemon behavior. When enabled: a durable session-
	// scoped swap store under MEEPT_HOME/pii_swap backs the Swapper, the
	// restore hook rides the loop's ScanOutput choke point (output side),
	// and the pii-restore TransformContext registration sits immediately
	// AFTER secret-obfuscation (C5-B order, pinned by
	// internal/agent/pii_hook_order_test.go). Typed-nil guards at both
	// seams: a failed store open or a nil hook skips registration, never
	// panics.
	c.AgentLoopPiiCfg = cfg.Security.Pii
	if cfg.Security.Pii.Enabled {
		swapStore, err := pii.NewSwapStore(config.MeeptPath("pii_swap"))
		if err != nil {
			logger.Warn("pii swap store unavailable; pii restore lane disabled",
				"error", err,
			)
		} else {
			c.PiiSwapStore = swapStore
			// Restore window (research D4): 0 = session lifetime. The
			// window is stamped per row at Put time and enforced in the
			// store's Resolve paths.
			swapStore.SetRestoreWindow(cfg.Security.Pii.RestoreWindow)
			detectorCfg := pii.Config{Enabled: true, Classes: cfg.Security.Pii.Classes}
			swapper := pii.NewSwapperWithDetector(swapStore, pii.NewDetector(detectorCfg))
			restoreHook := agent.NewPiiRestoreHook(swapper, secretObfuscator, cfg.Security.Pii, logger.With("hook", "pii-restore"))
			if restoreHook != nil {
				// C5-B: registered directly after secret-obfuscation
				// (equal HookPriorityCritical peers keep insertion order).
				hookRegistry.RegisterTransformContext("pii-restore", agent.HookPriorityCritical, restoreHook)
				logger.Info("Registered pii restore hook",
					"classes", len(cfg.Security.Pii.Classes),
					"secret_restore", cfg.Security.Pii.SecretRestore,
				)
			}
			// C19: remember the hook so the agent registry construction
			// below can thread it into every registry-built loop.
			c.PiiRestoreHook = restoreHook
			agentOpts = append(agentOpts, func(l *agent.AgentLoop) {
				l.SetPiiRestoreHook(restoreHook)
			})
		}
	}

	// Decision-model irreversibility gate (decision-model leaf 03): deny
	// destructive tool calls when the decision model's confidence is below
	// decision_escalation_threshold; the loop converts the deny into the
	// phase-1 confirmation shape. High priority (after security-critical,
	// before normal hooks). Nil (feature off / no resolver) = not registered.
	if decisionGate != nil {
		hookRegistry.RegisterBeforeToolCall("decision-gate", agent.HookPriorityHigh, decisionGate)
		logger.Info("Registered decision gate BeforeToolCall hook")
		if gateCap != nil {
			// CHOKEPOINT 1 (jev-command-gate leaf 02, Contract C4):
			// decision-gate deny -> human resolves. Nil-tolerant capture;
			// wiring it never changes the deny/confirm flow.
			decisionGate.SetGateCapture(gateCap)
		}
	}

	// JeV graded command-safety score gate (issue #87): registered as the
	// decision-gate's BeforeToolCallHook peer at the same High priority
	// (equal-priority peers keep insertion order, so it runs AFTER
	// decision-gate and after the security-critical hooks). A nil field is
	// the ONLY registration source: disabled default = no registration =
	// zero behavior (04-jev-gate-wiring.md pins this).
	if c.JevScoreGate != nil {
		hookRegistry.RegisterBeforeToolCall("jev-score-gate", agent.HookPriorityHigh, c.JevScoreGate)
		logger.Info("Registered jev score gate BeforeToolCall hook")
	}

	agentOpts = append(agentOpts, agent.WithEventEmitter(emitter), agent.WithHookRegistry(hookRegistry))
	c.AgentEventEmitter = emitter

	// Note: memvid and taskStore are wired AFTER their initialization below
	// workingDir is empty at init; set per-session when a project is bound.
	// Wire SKILL.state mode (WikiSkill state layer, arXiv:2608.26263).
	// Opt-in: no-op unless [skills.state] is enabled. The runtime is built
	// inside a LoopOption closure because it needs the loop's chatter and
	// tool-execution seam, which exist only once NewAgentLoop applies the
	// options gathered here (the loop does not exist before that call --
	// this is the ~:1076 options block, deliberately placed at its tail).
	// The WithSkillStateRuntime option then stores it mutex-guarded on the
	// loop, and ConfigSnapshot propagates it to per-session clones.
	if cfg.Skills.State.Enabled {
		agentOpts = append(agentOpts, func(l *agent.AgentLoop) {
			stateRuntime := agent.NewSkillStateRuntime(
				l,
				agent.SkillStateConfig{
					MaxStateChars: cfg.Skills.State.MaxStateChars,
					MaxIterations: 0, // 0 = runtime default (25)
				},
				logger.With("component", "skill-state"),
			).WithToolRunner(l.ExecuteSkillToolCalls)
			// State-run traces: adapt the shared TraceStore through the
			// exported payload seam (traceRecordMirror is unexported).
			if c.TraceStore != nil {
				ts := c.TraceStore
				stateRuntime = stateRuntime.WithStateTraceWriter(
					agent.NewTraceStoreWriter(func(p agent.TraceRecordPayload) (string, error) {
						return traceStorePersist(ts, p)
					}),
				)
			}
			c.SkillStateRuntime = stateRuntime
			if c.PiiRestoreHook != nil {
				stateRuntime.SetPiiMaskHook(c.PiiRestoreHook)
			}
			agent.WithSkillStateRuntime(stateRuntime)(l)
			logger.Info("Agent loop configured with skill state runtime",
				"max_state_chars", cfg.Skills.State.MaxStateChars,
				"trace_writer", c.TraceStore != nil,
			)
		})
	}
	c.AgentLoop = agent.NewAgentLoop("daemon", "", agentOpts...)
	// Loop-carried group resolution (agent-groups leaf 04 T1, wiring
	// remediation GRP-2): the template loop executes plain chat turns, so it
	// must carry the SAME group policy record the registry lane stamps at
	// createLoop (registry.go:783-790) — under security.groups.default_managed
	// a nil record skipped the executor's call-time gate entirely, making the
	// template lane a bypass the leaf's security posture claims to close.
	// Managed=false records are stamped too (the gate reads Managed and skips
	// explicitly), and an empty-table resolver is the no-op legacy posture
	// (D7), mirroring the registry lane. Session clones inherit the record via
	// ConfigSnapshot; the executor is re-pointed by SetGroupResolution.
	if groupsResolver != nil {
		res := groupsResolver.ResolveForAgent("daemon", nil, nil)
		c.AgentLoop.SetGroupResolution(&res)
		logger.Info("groups resolution wired to daemon template loop",
			"managed", res.Managed,
			"allowed_tools", len(res.AllowedTools),
		)
	}
	// Memory-scope multiuser bit (leaf 03-agent-recall-wiring, Flag 3):
	// the daemon-wide multiuser.enabled flag ORs into the scope resolution
	// so an identity gap under enabled multiuser fails closed.
	c.AgentLoop.SetMultiUserScopeEnabled(cfg.MultiUser.Enabled)
	// Wire the global refusal-fallback default (refusal-fallback tree 02+03):
	// the loop package cannot import internal/config, so the models.json5
	// refusal_model slot is mirrored onto the loop here. Per-agent spec
	// RefusalModel outranks it (loop-side precedence); both empty = off.
	if c.ModelsConfig != nil && c.ModelsConfig.RefusalModel != "" {
		c.AgentLoop.SetGlobalRefusalModel(c.ModelsConfig.RefusalModel)
		logger.Info("Global refusal fallback configured", "ref", c.ModelsConfig.RefusalModel)
	}
	// Wire the global supervisor judge default (refusal-supervisor branch
	// 03 leaf 01, A1/D2): the loop package cannot import internal/config,
	// so the models.json5 supervisor_model slot is mirrored onto the loop
	// here. Per-agent spec supervisor_model outranks it
	// (supervisorRefForSpec); empty slot = the classifier lane serves.
	if c.ModelsConfig != nil && c.ModelsConfig.SupervisorModel != "" {
		c.AgentLoop.SetGlobalSupervisorModel(c.ModelsConfig.SupervisorModel)
		logger.Info("global supervisor model configured", "ref", c.ModelsConfig.SupervisorModel)
	}
	// Wire the refusal-supervisor judge lane (refusal-supervisor daemon
	// wiring leaf, gh #231 — mirrors the SetGlobalRefusalModel /
	// SetGlobalSupervisorModel twins above): the loop package cannot
	// import internal/config, so the loaded meept.json5
	// [refusal_supervisor] block is mirrored onto the template loop here.
	// Per-session clones inherit it via ConfigSnapshot (the snapshot
	// closure beside WithGlobalSupervisorModel); registry-built
	// specialists inherit it via RegistryConfig.RefusalSupervisor fed
	// below (the GlobalSupervisorModel mirror site). Flag-off contract:
	// a disabled/absent block arms the SLOT with a non-nil disabled
	// config — the lane's !cfg.Enabled guard keeps flag-off
	// byte-identical — while an UNTIMED-nil slot (never wired) is the
	// historical OFF shape. Wiring runs UNCONDITIONALLY so a live rig
	// flipping the flag gets the judge lane; the config zero value is
	// itself the disabled posture (C-RS1).
	c.AgentLoop.SetRefusalSupervisorConfig(cfg.RefusalSupervisor)
	if cfg.RefusalSupervisor.Enabled {
		logger.Info("refusal supervisor judge lane configured",
			"model", cfg.RefusalSupervisor.Model,
			"actions", strings.Join(cfg.RefusalSupervisor.ResolvedActions(), ","),
		)
	}
	// Wire the user-authored persona (SOUL.md). Startup policy:
	//   - missing file  → seed the shipped default, proceed
	//   - invalid file  → refuse component creation (daemon start fails)
	// Runtime policy lives in SoulProvider: invalid edits keep the last
	// accepted copy and log; the watcher follows the components ctx so
	// daemon shutdown also stops the watcher.
	soulPath := agent.SoulPath()
	seeded, err := agent.SeedSoulIfMissing(soulPath)
	if err != nil {
		return nil, fmt.Errorf("soul seed: %w", err)
	}
	if seeded {
		logger.Info("soul.md seeded with shipped default", "path", soulPath)
	}
	soul, err := agent.NewSoulProvider(soulPath, logger.With("component", "soul"))
	if err != nil {
		return nil, fmt.Errorf("%w (fix or delete %s to restore the shipped default)", err, soulPath)
	}
	c.Soul = soul
	c.AgentLoop.SetSoulProvider(soul)
	// Context firewall / schema-mode / compaction wiring continues below.
	// Wire context firewall settings from LLM config
	c.AgentLoop.SetContextFirewallConfig(cfg.LLM.ContextFirewall)
	// Wire the context assembler's TierBudgetProvider adapter (leaf 03
	// T6): constructs branch-B store handles AFTER the memory manager and
	// registers them on the loop. Opt-in: agent.context_assembler.enabled
	// (default false) leaves the loop untouched.
	WireContextAssembler(c, cfg)
	// Wire tool-schema mode (leaf 02): [agent.tools].schema_mode resolves
	// per-model > provider > global, indexed default-on; also applies on
	// later registry attach via applySchemaModeWithLock.
	c.AgentLoop.SetSchemaModeConfig(cfg.Agent.Tools)
	applyGBNFConstrainedFromConfig(cfg.Agent.Tools)
	c.AgentLoop.SetCompactionConfig(cfg.Compaction)
	c.AgentLoop.SetToolDigestConfig(cfg.Agent.ToolDigest)
	// Digest-at-entry + spill recall (20261202-context-engineering leaf
	// 03-03): [agent.tool_digest] config plus a SpillService handle for
	// the loop — the ONE shared daemon instance (issue #238, hoisted at
	// the top of NewComponents), shared with the registry loops and the
	// shell tool's spill writer. Opt-in; flag-off leaves the legacy
	// truncation path untouched.
	c.AgentLoop.SetToolDigestService(spillSvc)
	// Append-only turn prompt (20261202-context-engineering C3): same
	// wiring shape as SetCompactionConfig (idempotent merge; the
	// WithAppendOnlyPromptConfig option above already carried it at
	// construction — this catches post-construction config reloads).
	c.AgentLoop.SetAppendOnlyPromptConfig(cfg.Agent.AppendOnlyPrompt)
	// Scored membership selection (20261202-context-engineering C8):
	// same wiring shape — the WithSelectionConfig option above already
	// carried it at construction; this catches post-construction config
	// reloads. Opt-in; flag-off keeps GetWindowedMessages byte-identical.
	c.AgentLoop.SetSelectionConfig(cfg.Agent.Selection)
	// Break-even observation masking (20261202-context-engineering C4,
	// leaf 03-02): same wiring shape — the WithPromptMaskingConfig option
	// above already carried it at construction; this catches
	// post-construction config reloads. Opt-in; flag-off keeps the pass
	// inert (Decide is never called).
	c.AgentLoop.SetPromptMaskingConfig(cfg.Agent.PromptMasking)
	return hookRegistry, nil
}
