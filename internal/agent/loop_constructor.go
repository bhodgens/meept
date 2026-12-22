package agent

import (
	"context"
	"log/slog"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

// NewAgentLoop creates a new agent loop with explicit session context.
// sessionID identifies the session this loop belongs to.
// workingDir is the project directory for agent execution. May be empty at
// construction for two-phase initialization (registry creates loops with
// empty workingDir, then calls SetWorkingDir when the session binds to a
// project); callers that know the directory up-front should pass it.
func NewAgentLoop(sessionID string, workingDir string, opts ...LoopOption) *AgentLoop {
	if sessionID == "" {
		slog.Error("NewAgentLoop: sessionID required")
		return nil
	}
	loop := &AgentLoop{
		sessionID:       sessionID,
		workingDir:      workingDir,
		config:          DefaultAgentConfig(),
		detectionConfig: DefaultDetectionConfig(),
		conversations:   NewConversationStore(100),
		logger:          slog.Default(),
		// Leaf 11: loops are session-attached (bubble path) unless a
		// detached runner opts out via WithSessionAttached(false).
		sessionAttached: true,
	}

	for _, opt := range opts {
		opt(loop)
	}

	// Apply the effective tool-schema mode to the attached registry
	// (loop-economics leaf 02). Covers registries supplied through option
	// functions that ran before WithResolver / SetSchemaModeConfig.
	loop.applySchemaModeWithLock()

	// Arm the refusal escalation event publisher (gh #231, bughunt B-02
	// root fix). Runs AFTER the full option slice on EVERY construction
	// path — NewAgentLoop itself, ConfigSnapshot clones (manager
	// GetOrCreateWired, handler, dispatcher, voice GetOrCreateWired, daemon
	// components), and registry createLoop all funnel through here — so
	// option order (WithResolver before WithMessageBus on the snapshot)
	// can no longer dead the seam. Only-arm-when-nil keeps explicit
	// test/daemon setters authoritative; no bus leaves it nil (nil-safe).
	loop.armRefusalEventPublisher()

	// Initialize state machine
	if loop.logger == nil {
		loop.logger = slog.Default()
	}
	loop.stateMachine = NewAgentStateMachine(loop.logger)

	// Publish state transitions to the message bus (Phase 3.3 of agent state
	// machine formalization plan). Listener is registered after the bus field
	// is wired (via WithMessageBus option applied above).
	if loop.bus != nil {
		busRef := loop.bus
		loop.stateMachine.OnTransition(func(t StateTransition) {
			msg, err := models.NewBusMessage(models.MessageTypeEvent, loop.agentID, t)
			if err != nil {
				loop.logger.Debug("state-change bus marshal failed",
					"error", err, "to", t.To)
				return
			}
			msg.Topic = bus.EventAgentStateChanged
			busRef.Publish(bus.EventAgentStateChanged, msg)
		})
	}

	// Wire quota tracker to publish events to the bus.
	if loop.quotaTracker != nil && loop.bus != nil {
		busRef := loop.bus
		loop.quotaTracker.SetPublisher(func(topic string, msg any) {
			if qe, ok := msg.(*QuotaEvent); ok {
				if m, err := models.NewBusMessage(models.MessageTypeEvent, loop.agentID, qe); err == nil {
					m.Topic = "agent.quota_wait"
					busRef.Publish("agent.quota_wait", m)
				}
			}
		})
	}

	// Wire quota tracker to drive the agent state machine. Tracker
	// transitions (quota_wait on episode entry, blocked on 24h escalation,
	// idle on quota_cleared) flow through SafeTransition so an invalid
	// transition (e.g. a racing terminal state) is logged, never panics.
	// Guarded against a nil stateMachine — although NewAgentLoop always
	// initializes one, per-session clone paths may not have run this yet.
	if loop.quotaTracker != nil {
		loop.quotaTracker.SetStateSetter(func(agentID string, state AgentState, reason string) {
			if loop.stateMachine == nil {
				return
			}
			loop.stateMachine.SafeTransition(state, reason, map[string]any{
				"agent_id": agentID,
				"source":   "quota_tracker",
			})
		})
	}

	// Initialize detectors
	loop.cycleDetector = newCycleDetector(loop.detectionConfig, loop.logger)
	loop.convergenceDetector = newConvergenceDetector(loop.detectionConfig, loop.logger)

	// Initialize loop guards (leaf 07). Zero-value config normalizes to
	// ship-on defaults.
	loop.guards = loop.config.Guards.Normalized()
	// Repeat-error breaker budget (agent.guards.repeat_error_limit): the
	// normalized guards value is the source of truth (config loads raw
	// <=0 values and Normalized falls them back to the default 3). An
	// explicit non-zero WithRepeatErrorBudget option (daemon wiring /
	// tests) outranks it.
	if loop.repeatErrorBudget == 0 {
		loop.repeatErrorBudget = loop.guards.RepeatErrorLimit
	}
	loop.noProgress = NewNoProgressLadder()
	loop.searchRollbk = NewSearchRollback(loop.guards.RollbackWindow)
	loop.reasonWatch = NewReasoningWatchdog()

	// Create executor if we have a registry
	if loop.registry != nil {
		executorOpts := []ExecutorOption{
			WithExecutorLogger(loop.logger),
		}
		if loop.agentID != "" {
			executorOpts = append(executorOpts, WithExecutorAgentID(loop.agentID))
		}
		if loop.cache != nil {
			executorOpts = append(executorOpts, WithExecutorCache(loop.cache))
			loop.logger.Debug("Wired result cache to executor")
		}
		// Tool-call idempotency (issue #298 first slice,
		// tools.idempotency.enabled): nil when the flag is off or the
		// store failed to open — the executor keeps the legacy path.
		if loop.idempotency != nil {
			executorOpts = append(executorOpts, WithExecutorIdempotency(loop.idempotency))
			loop.logger.Debug("Wired tool idempotency layer to executor")
		}
		// Claim-vs-evidence validation (e2e run 7 rkl3Th): the executor's
		// tool.execution.complete events are the channel that carries
		// TOOL-issued Evidence (paths, hashes, exit codes) to the daemon's
		// step validation gate. WithExecutorBus existed but was applied
		// nowhere, so the executor's bus stayed nil and no evidence event
		// ever shipped — the gate starved. Wire the loop's bus into the
		// executor so evidence flows whenever the loop itself has one.
		if loop.bus != nil {
			executorOpts = append(executorOpts, WithExecutorBus(loop.bus))
		}
		loop.executor = NewExecutor(
			loop.registry,
			loop.security,
			executorOpts...,
		)
		// Tool-call idempotency scope (issue #298 first slice): the layer
		// keys over (tool, scope, args) where scope is the current
		// task/turn identity, read at dispatch time so a retried TURN
		// re-mints the SAME key and replays instead of re-executing.
		// Nil layer (flag off) = no wiring, byte-identical legacy.
		if loop.executor.idempotency != nil {
			loop.executor.idempotency.SetScopeProvider(loop.IdempotencyScopeID)
		}
		// MaxTokensPerTurn constitution gate (enforcement.go reads
		// details["turn_tokens"]): the executor asks the loop for the
		// accumulated turn total so every tool call in this turn is
		// checked against the cap. LastTurnTokens is the same sum the
		// routing-funnel C3 lane reports; it resets each turn.
		loop.executor.SetTurnTokensProvider(loop.LastTurnTokens)
		// Loop-carried group resolution (agent-groups leaf 04 T1): the
		// executor's call-time gate consults the same record the loop
		// carries (applied AFTER options ran, so WithGroupResolution on
		// the loop wins over any executor-side default).
		if res := loop.groupResolution; res != nil {
			loop.executor.SetGroupResolution(res)
		}
	}

	// Build prompt builder from config
	loop.promptBuilder = NewPromptBuilderFromConfig(PromptConfig{
		Constitution: loop.config.Constitution,
		Restrictions: loop.config.Restrictions,
		Purpose:      loop.config.Purpose,
		Personality:  loop.effectivePersonality(),
	})

	// Initialize verification tracker when verification is enabled for this
	// agent (Tree 01 Leaf 03). The tracker counts file-modifying tool calls
	// and triggers adversarial verification at the configured threshold.
	// The threshold defaults to 3 (matching daemon AutoTriggerThreshold).
	if loop.spec != nil && loop.spec.Verification.Enabled && loop.spec.Verification.AutoTrigger {
		loop.verificationTracker = NewVerificationTracker(3)
		// Register the auto-trigger hook if a hook registry is available.
		if loop.hookRegistry != nil {
			trigger := NewVerificationAutoTrigger(loop.verificationTracker, loop.spec.Verification)
			trigger.SetSpawner(loop) // AgentLoop implements VerifierSpawner
			// Leaf 04: escalation seams — resolver, persistent override applier
			// (R1: full max_fix_loops budget), fresh-turn clear, and bus
			// observability (agent.model_escalated → agent_progress).
			trigger.SetAgentSpec(loop.spec)
			if loop.resolver != nil {
				trigger.SetResolver(loop.resolver)
			}
			trigger.SetOverrideApplier(loop.SetPersistentModelOverride)
			trigger.SetClearOverride(loop.ClearModelOverride)
			if loop.bus != nil {
				bus := loop.bus
				trigger.SetEventPublisher(func(topic string, payload map[string]any) {
					if msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload); err == nil {
						bus.Publish(topic, msg)
					}
				})
			}
			trigger.SetAgentIDSource(func() string { return loop.agentID })
			// L6: adversarial verdicts publish to the collector lane via
			// the registry-propagated ReviewManager seam (nil = stays
			// non-emitting). Task id comes from the loop's mutex-guarded
			// current task.
			if loop.reviewVerdicts != nil {
				trigger.SetReviewVerdictEmitter(loop.reviewVerdicts)
				trigger.SetTaskIDSource(func() string {
					loop.mu.RLock()
					defer loop.mu.RUnlock()
					return loop.currentTaskID
				})
			}
			loop.hookRegistry.RegisterPrepareNextTurn("verification_auto_trigger", HookPriorityNormal, trigger)
		}
	}

	// Roster quality gate (leaf 04-coder-gates): built from the AGENT.md
	// `gate:` block converted onto the spec. Nil spec / nil Gate = no gate.
	// Independent of verification and of employees.defaults.gate.enabled.
	if loop.spec != nil && loop.spec.Gate != nil {
		loop.rosterGate = NewRosterGate(*loop.spec.Gate)
	}

	// Tool-retry circuit breaker (harness-eval leaf 05): vetoes re-invoking
	// a tool call that has failed identically five consecutive times.
	// Unconditional: the breaker is inert until Observe sees a failure.
	loop.toolBreaker = NewToolRetryBreaker()

	// Repeat-identical-error breaker (tool-boundary-hardening leaf 02):
	// constructed ONCE per loop instance — its memory is per logical work
	// scope (this loop), not per turn, so it survives the
	// abort→escalation→replan cycle that re-enters this same instance
	// (see repeatErrorBreaker struct comment). Never reset by
	// resetTurnGuards.
	loop.repeatErr = newRepeatErrorBreakerWithBudget(loop.repeatErrorBudget)

	// Wrap LLM with ContextFirewall for context budget enforcement
	if loop.llm != nil {
		var modelConfig *llm.ModelConfig
		var model *llm.ModelConfig

		// Try to get model config from llmClient if available
		if loop.llmClient != nil {
			modelConfig = loop.llmClient.Config()
		}

		// If we have a model config, use it; otherwise use a default
		if modelConfig != nil {
			model = modelConfig
		} else {
			// Default model config for firewall
			model = &llm.ModelConfig{
				ContextLimit: 32768, // Default context window
			}
		}

		// Create tokenizer for the model
		tokenizer := llm.NewTokenizerForModel(model.ModelID)

		// Create ContextFirewall with default enabled config
		firewall := llm.NewContextFirewall(
			loop.llm,
			model,
			loop.contextFirewallConfig(),
			nil, // summaryModel - uses inner by default
			loop.logger,
			tokenizer,
		)
		// Wire compactor if compaction is enabled in config.
		if loop.config.Compaction.Enabled {
			compactorCfg := llm.CompactorConfig{
				ReserveTokens:     loop.config.Compaction.ReserveTokens,
				KeepRecentTokens:  loop.config.Compaction.KeepRecentTokens,
				MaxResponseTokens: loop.config.Compaction.MaxResponseTokens,
				SummaryFormat:     loop.config.Compaction.SummaryFormat,
				TrackFileOps:      loop.config.Compaction.TrackFileOps,
				TimeoutSeconds:    loop.config.Compaction.TimeoutSeconds,
				SpillEnabled:      loop.config.Compaction.SpillEnabled,
			}
			var compactorModel llm.Chatter
			if loop.llm != nil {
				compactorModel = loop.llm
			}
			if compactorModel != nil {
				compactor := llm.NewContextCompactor(compactorCfg, compactorModel, tokenizer, loop.logger)
				compactor.SetSpillSessionID(loop.currentSessionID)
				firewall.SetCompactor(compactor, loop.config.Compaction.TriggerRatio)
				loop.logger.Info("context compaction enabled",
					"summary_format", loop.config.Compaction.SummaryFormat,
					"trigger_ratio", loop.config.Compaction.TriggerRatio,
				)
			}
		}

		loop.llm = firewall
		loop.contextFirewall = firewall
		loop.logger.Debug("ContextFirewall enabled for agent loop")

		// Progressive lane (context-engineering 04-03, C6): construct the
		// background summarizer when [compaction.progressive].enabled and
		// arm the firewall demotion (the utilization-driven inline Compact
		// trigger is owned by the lane from here). Opt-in: flag off leaves
		// nothing constructed and the firewall trigger byte-identical.
		if loop.config.Compaction.Progressive.Enabled && loop.llmClient != nil && loop.sessionStore != nil {
			if segStore, ok := any(loop.sessionStore).(interface {
				GetMessageIDRange(sessionID string, fromID, toID int64) ([]llm.SegmentMessage, error)
			}); ok {
				// Normalize zero numeric fields through the C6 shipped
				// defaults (an enabled-but-unconfigured block still
				// behaves sanely; explicit config values win).
				progCfg := loop.config.Compaction.Progressive
				def := llm.DefaultProgressiveConfig()
				if progCfg.TauSoft <= 0 {
					progCfg.TauSoft = def.TauSoft
				}
				if progCfg.TauHard <= 0 {
					progCfg.TauHard = def.TauHard
				}
				if progCfg.SummaryCapTokens <= 0 {
					progCfg.SummaryCapTokens = def.SummaryCapTokens
				}
				if progCfg.TailBudgetTokens <= 0 {
					progCfg.TailBudgetTokens = def.TailBudgetTokens
				}
				if progCfg.PrefixSoftCapTokens <= 0 {
					progCfg.PrefixSoftCapTokens = def.PrefixSoftCapTokens
				}
				if progCfg.MaxInflight <= 0 {
					progCfg.MaxInflight = def.MaxInflight
				}
				loop.progressiveCompactor = llm.NewProgressiveCompactor(
					progCfg,
					progressiveStoreAdapter{store: segStore},
					loop.llm,
					loop.logger,
				)
				if loop.progressiveCompactor != nil {
					firewall.SetProgressiveActive(true)
					loop.logger.Info("progressive compaction lane enabled",
						"tau_soft", loop.config.Compaction.Progressive.TauSoft,
						"tau_hard", loop.config.Compaction.Progressive.TauHard,
						"prefix_soft_cap_tokens", loop.config.Compaction.Progressive.PrefixSoftCapTokens,
					)
				}
			}
		}
	}

	// Multi-turn budget tracker is OPT-IN, like the hierarchical budget: it
	// stays nil here and is created by SetBudgetConfig when
	// llm.budget.enabled is true and a positive total is configured.
	//
	// It used to be constructed unconditionally with a hardcoded 100000 total
	// / 30000 per turn / 10 turns, so every loop entered its warning zone,
	// suppressed tools and pushed a wrap-up instruction whatever the config
	// said. Budgets are off by default, so this default is gone. Both readers
	// nil-check (see reasoningCycle and the usage recorder).

	// Initialize retry metrics collector and wire to executor.
	loop.retryMetrics = NewRetryMetrics()
	if loop.executor != nil {
		loop.executor.SetRetryMetrics(loop.retryMetrics)
	}

	// Hierarchical budget tracker is OPT-IN: budgetHierarchy stays nil here and
	// is only constructed by SetBudgetConfig, which the daemon calls when
	// agent.budget.enabled is true and a positive total is configured.
	//
	// It used to be constructed unconditionally with a hardcoded 100000 task
	// budget and a 90000 phase budget, so every loop (including registry-created
	// specialists) had an enforcing budget no matter what the config said - a
	// fresh install was budget-limited by default. The nil case is safe:
	// every reader nil-checks (see RecordUsage, BudgetStatus, AdvancePhase).

	return loop
}

// SetPrefetchCallback sets the callback for prefetching memory context.
// This is used to wire the memory manager's QueuePrefetch method after construction.
func (l *AgentLoop) SetPrefetchCallback(callback func(query string, maxItems int)) {
	if callback == nil {
		return
	}
	l.mu.Lock()
	l.prefetchCallback = callback
	l.mu.Unlock()
}

// SetContextInjector wires the ContextInjector that enriches the system
// prompt with standing user instructions and learned patterns. Nil-safe
// per CLAUDE.md setter convention. When non-nil, BuildSystemPrompt is
// invoked from the system-prompt builders to append an "# Active Context"
// section after the existing content.
func (l *AgentLoop) SetContextInjector(injector *ContextInjector) {
	if injector == nil {
		return
	}
	l.mu.Lock()
	l.contextInjector = injector
	l.mu.Unlock()
}

// ContextInjector returns the wired context injector, or nil if not set.
func (l *AgentLoop) ContextInjector() *ContextInjector {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.contextInjector
}

// SetHTTPHooks registers a HookBatchExecutor for outbound HTTP
// notifications. Nil-safe per CLAUDE.md setter convention. When non-nil,
// the executor's ExecuteAll is invoked for lifecycle events (turn complete,
// session start/end, errors).
func (l *AgentLoop) SetHTTPHooks(executor *HookBatchExecutor) {
	if executor == nil {
		return
	}
	l.mu.Lock()
	l.httpHooks = executor
	l.mu.Unlock()
}

// FireHTTPHooks is an exported helper that agent code calls to signal HTTP
// hook events. It builds a HookPayload from the provided data and fires all
// registered hooks in parallel, respecting context lifetime.
func (l *AgentLoop) FireHTTPHooks(ctx context.Context, event string, data map[string]any) {
	l.mu.RLock()
	executor := l.httpHooks
	agentID := l.agentID
	currentSession := l.currentSessionID
	l.mu.RUnlock()

	if executor == nil {
		return
	}

	payload := NewHookPayload(event, agentID, currentSession, data)
	executor.ExecuteAll(ctx, payload)
}

// SetContextFirewallConfig wires context firewall settings from the user-facing
// config schema into the agent loop config.
func (l *AgentLoop) SetContextFirewallConfig(fw config.LLMContextFirewallConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.ProactiveCompression = fw.ProactiveCompression
	l.config.ModelContextLimit = fw.ModelContextLimit
	l.config.HierarchicalSummarization = fw.HierarchicalSummarization
	l.config.MaxSummaryLevel = fw.MaxSummaryLevel
	l.config.SummaryLevelThreshold = fw.SummaryLevelThreshold
	l.config.OverflowStrategy = fw.OverflowStrategy
}

// contextFirewallConfig assembles the llm.ContextFirewallConfig the loop
// bakes into its ContextFirewall at construction. Extracted from the
// NewAgentLoop firewall block so tests can pin the decision-compaction
// lane wiring (DecisionCompaction + DecisionClient over the loop's
// resolver) without constructing a full firewall.
func (l *AgentLoop) contextFirewallConfig() llm.ContextFirewallConfig {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return llm.ContextFirewallConfig{
		Enabled:                   true,
		SummarizeHistory:          true,
		ChunkLargeInputs:          true,
		IterationBudgetRatio:      0.30,
		ConversationBudgetRatio:   0.50,
		ProactiveCompression:      l.config.ProactiveCompression,
		ModelContextLimit:         l.config.ModelContextLimit,
		HierarchicalSummarization: l.config.HierarchicalSummarization,
		MaxSummaryLevel:           l.config.MaxSummaryLevel,
		SummaryLevelThreshold:     l.config.SummaryLevelThreshold,
		OverflowStrategy:          l.config.OverflowStrategy,
		DecisionCompaction:        l.config.Compaction.DecisionEnabled,
		DecisionKeepBar:           l.config.Compaction.DecisionKeepBar,
		DecisionClient:            llm.NewDecisionClient(l.resolver, l.logger),
	}
}

// WithCompactionConfig wires the user-facing compaction config block into
// the loop's AgentConfig BEFORE construction completes, so the
// ContextFirewall baked inside NewAgentLoop sees DecisionEnabled and the
// resolver-derived DecisionClient (decision-compaction lane). The
// post-construction SetCompactionConfig setter runs too late for the
// firewall — the summarizer selection is baked at construction — so
// production wiring must pass this option (daemon template agentOpts and
// the agent registry both do).
func WithCompactionConfig(cfg config.CompactionConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.Compaction = CompactionAgentConfig{
			Enabled:           cfg.Enabled,
			ReserveTokens:     cfg.ReserveTokens,
			KeepRecentTokens:  cfg.KeepRecentTokens,
			MaxResponseTokens: cfg.MaxResponseTokens,
			SummaryFormat:     cfg.SummaryFormat,
			TrackFileOps:      cfg.TrackFileOps,
			TimeoutSeconds:    cfg.TimeoutSeconds,
			TriggerRatio:      cfg.TriggerRatio,
			SpillEnabled:      cfg.SpillEnabled,
			DecisionEnabled:   cfg.DecisionEnabled,
			DecisionKeepBar:   cfg.DecisionKeepBar,
			Progressive: llm.ProgressiveConfig{
				Enabled:             cfg.Progressive.Enabled,
				TauSoft:             cfg.Progressive.TauSoft,
				TauHard:             cfg.Progressive.TauHard,
				SummaryCapTokens:    cfg.Progressive.SummaryCapTokens,
				TailBudgetTokens:    cfg.Progressive.TailBudgetTokens,
				PrefixSoftCapTokens: cfg.Progressive.PrefixSoftCapTokens,
				MaxInflight:         cfg.Progressive.MaxInflight,
			},
		}
	}
}

// SetAppendOnlyPromptConfig wires the append-only turn prompt settings from
// the user-facing config schema into the agent loop config (contract C3,
// plan 20261202-context-engineering leaf 02). No-op keeps the legacy render
// path; the daemon calls this alongside SetCompactionConfig and per-session
// clones inherit the setting through WithAgentConfig in ConfigSnapshot.
func (l *AgentLoop) SetAppendOnlyPromptConfig(cfg config.AppendOnlyPromptConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.AppendOnlyPrompt = AppendOnlyPromptAgentConfig{
		Enabled:          cfg.Enabled,
		OverflowFallback: cfg.OverflowFallback,
	}
}

// WithAppendOnlyPromptConfig wires the append-only turn prompt config block
// into the loop's AgentConfig (contract C3, leaf 02). Plain config copy —
// the feature reads l.config.AppendOnlyPrompt per turn, so construction-time
// vs post-construction wiring are equivalent (unlike the firewall-baked
// compaction lane). Daemon template wiring uses this option; clones inherit
// through WithAgentConfig in ConfigSnapshot.
func WithAppendOnlyPromptConfig(cfg config.AppendOnlyPromptConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.AppendOnlyPrompt = AppendOnlyPromptAgentConfig{
			Enabled:          cfg.Enabled,
			OverflowFallback: cfg.OverflowFallback,
		}
	}
}

// SetToolDigestConfig wires the [agent.tool_digest] digest-at-entry settings
// (plan 20261202-context-engineering leaf 03-03) into the loop config.
// Mirrors SetAppendOnlyPromptConfig: plain config copy, read per turn; zero
// values (Enabled false) keep the legacy truncation path byte-identical.
// Per-session clones inherit through WithAgentConfig in ConfigSnapshot.
func (l *AgentLoop) SetToolDigestConfig(cfg config.ToolDigestConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.ToolDigest = ToolDigestAgentConfig{
		Enabled:          cfg.Enabled,
		ThresholdTokens:  cfg.ThresholdTokens,
		VerbatimMaxChars: cfg.VerbatimMaxChars,
	}
}

// SetToolDigestService attaches the SpillService the digest entry hook spills
// originals to (leaf 03-03). Mirrors the Set* family: nil-guarded, safe to
// call any time; a nil service disables the spill lane (the digest hook then
// stays inert even when config enables it — no digest without a recall
// affordance, Manus rule).
func (l *AgentLoop) SetToolDigestService(svc *llm.SpillService) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.toolDigestSpill = svc
}

// WithToolDigestConfig wires the [agent.tool_digest] config block into the
// loop's AgentConfig (leaf 03-03), mirroring WithAppendOnlyPromptConfig.
func WithToolDigestConfig(cfg config.ToolDigestConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.ToolDigest = ToolDigestAgentConfig{
			Enabled:          cfg.Enabled,
			ThresholdTokens:  cfg.ThresholdTokens,
			VerbatimMaxChars: cfg.VerbatimMaxChars,
		}
	}
}

// SetPromptMaskingConfig wires the [agent.prompt_masking] break-even
// masking settings (plan 20261202-context-engineering contract C4, leaf
// 03-02) into the loop config. Mirrors SetToolDigestConfig: plain config
// copy, read per turn; zero values (Enabled false) keep the masking pass
// inert — Decide is never called and the resend view stays byte-identical.
// Per-session clones inherit through WithAgentConfig in ConfigSnapshot.
func (l *AgentLoop) SetPromptMaskingConfig(cfg config.PromptMaskingConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.PromptMasking = PromptMaskingAgentConfig{
		Enabled:               cfg.Enabled,
		KeepRecent:            cfg.KeepRecent,
		CadenceMultiplier:     cfg.CadenceMultiplier,
		CachePriceRatio:       cfg.CachePriceRatio,
		BreakEven:             cfg.BreakEven,
		MinSavingsFloorTokens: cfg.MinSavingsFloorTokens,
		StaticRemainingCalls:  cfg.StaticRemainingCalls,
	}
}

// WithPromptMaskingConfig wires the [agent.prompt_masking] config block
// into the loop's AgentConfig (leaf 03-02), mirroring WithToolDigestConfig.
func WithPromptMaskingConfig(cfg config.PromptMaskingConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.PromptMasking = PromptMaskingAgentConfig{
			Enabled:               cfg.Enabled,
			KeepRecent:            cfg.KeepRecent,
			CadenceMultiplier:     cfg.CadenceMultiplier,
			CachePriceRatio:       cfg.CachePriceRatio,
			BreakEven:             cfg.BreakEven,
			MinSavingsFloorTokens: cfg.MinSavingsFloorTokens,
			StaticRemainingCalls:  cfg.StaticRemainingCalls,
		}
	}
}

// SetCompactionConfig wires compaction settings from the user-facing config
// schema into the agent loop config. This bridges the top-level `compaction`
// config block to the agent loop so the ContextCompactor actually gets
// created during firewall construction.
func (l *AgentLoop) SetCompactionConfig(cfg config.CompactionConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.Compaction = CompactionAgentConfig{
		Enabled:           cfg.Enabled,
		ReserveTokens:     cfg.ReserveTokens,
		KeepRecentTokens:  cfg.KeepRecentTokens,
		MaxResponseTokens: cfg.MaxResponseTokens,
		SummaryFormat:     cfg.SummaryFormat,
		TrackFileOps:      cfg.TrackFileOps,
		TimeoutSeconds:    cfg.TimeoutSeconds,
		TriggerRatio:      cfg.TriggerRatio,
		SpillEnabled:      cfg.SpillEnabled,
		DecisionEnabled:   cfg.DecisionEnabled,
		DecisionKeepBar:   cfg.DecisionKeepBar,
		Progressive: llm.ProgressiveConfig{
			Enabled:             cfg.Progressive.Enabled,
			TauSoft:             cfg.Progressive.TauSoft,
			TauHard:             cfg.Progressive.TauHard,
			SummaryCapTokens:    cfg.Progressive.SummaryCapTokens,
			TailBudgetTokens:    cfg.Progressive.TailBudgetTokens,
			PrefixSoftCapTokens: cfg.Progressive.PrefixSoftCapTokens,
			MaxInflight:         cfg.Progressive.MaxInflight,
		},
	}
}

// FirewallStats returns a map snapshot of the context firewall counters.
// Returns nil if the context firewall is not enabled on this agent loop.
func (l *AgentLoop) FirewallStats() map[string]any {
	if l.contextFirewall == nil {
		return nil
	}
	stats := l.contextFirewall.Stats()
	return map[string]any{
		"summarization_failures":        stats.SummarizationFailures,
		"dropped_messages":              stats.DroppedMessages,
		"drop_events":                   stats.DropEvents,
		"compression_warning_events":    stats.CompressionWarningEvents,
		"compression_summarize_events":  stats.CompressionSummarizeEvents,
		"compression_aggressive_events": stats.CompressionAggressiveEvents,
		"compression_hard_limit_events": stats.CompressionHardLimitEvents,
		"compression_tokens_saved":      stats.CompressionTokensSaved,
		"avg_quality_score":             stats.AvgQualityScore,
		"total_compressions":            stats.TotalCompressions,
	}
}
