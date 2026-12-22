package agent

// ConfigSnapshot returns a slice of LoopOptions that capture this loop's
// current configuration (LLM client, tool registry, skills, hooks, etc.).
// Applying these options to a fresh AgentLoop reproduces this loop's
// wired dependencies (excluding session-specific fields like sessionID,
// workingDir, projectID).
//
// Used by Manager.GetOrCreateWired to spin up per-session loops that
// inherit the singleton daemon loop's configuration.
func (l *AgentLoop) ConfigSnapshot() []LoopOption {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return []LoopOption{
		// --- Core LLM + resolver ---
		WithLLMChatter(l.llm),
		WithResolver(l.resolver),
		WithModelRef(l.modelRef),
		WithAgentSpec(l.spec),
		// --- Loop-carried group resolution (agent-groups leaf 04 T1,
		// three-site rule site 2: session clones). Clones inherit the
		// template's record so dispatched/chat turns are gated exactly
		// like the template loop; a nil record clones as nil (unmanaged).
		func(l2 *AgentLoop) {
			if res := l.GroupResolution(); res != nil {
				l2.SetGroupResolution(res)
			}
		},
		// --- Decision-log level (agent-groups leaf 04 daemon wiring):
		// clones inherit the template executor's C2 decision-audit level
		// so the knob covers session-scoped turns too.
		func(l2 *AgentLoop) {
			if e := l.executor; e != nil {
				e.mu.RLock()
				level := e.decisionLogLevel
				e.mu.RUnlock()
				l2.SetExecutorDecisionLogLevel(level)
			}
		},
		// --- Bughunt F5: the global models.json5 refusal_model slot must
		// survive the clone — without it a per-session loop cloned from the
		// daemon template had refusalFallbackRef() == "" and silently ran
		// with the fallback feature off (spec.RefusalModel empty + global
		// slot lost). Mirrors the SetGlobalRefusalModel wiring call in
		// components.go on the template itself.
		WithGlobalRefusalModel(l.globalRefusalModel),

		// --- Refusal-supervisor branch 03 leaf 01 (A1/D2): the global
		// models.json5 supervisor_model slot must survive the clone the
		// same way — without it a per-session loop had
		// supervisorRefForSpec resolve "" on the global tier and silently
		// fell through to the classifier lane even with the slot
		// configured. Mirrors the SetGlobalSupervisorModel wiring call on
		// the template itself.
		WithGlobalSupervisorModel(l.globalSupervisorModel),

		// --- Refusal-supervisor daemon wiring leaf (gh #231, mirrors the
		// refusal-fallback twin above): the armed refusal_supervisor
		// config block must survive the clone exactly like the model
		// slots do — without it a per-session loop cloned from the
		// daemon template ran with supervisor == nil (feature OFF) even
		// with refusal_supervisor.enabled=true in meept.json5. A
		// disabled/zero config still arms the SLOT (the shape the
		// wiring pin asserts); the lane's own !cfg.Enabled guard keeps
		// flag-off byte-identical.
		// Bughunt B-07: this closure body runs when NewAgentLoop applies
		// the option — AFTER the snapshot's RLock has been released — so
		// it must never touch l.supervisor.cfg raw. Read through
		// supervisorConfig, which takes its own RLock (same posture as
		// the momentRenderer twin above); a nil slot returns armed=false
		// and the closure is a no-op (feature-off clone).
		func(l2 *AgentLoop) {
			if cfg, armed := l.supervisorConfig(); armed {
				l2.SetRefusalSupervisorConfig(cfg)
			}
		},

		// --- Moment renderer (plan 20261110-situational leaf 01/02):
		// per-session clones (chat manager + voice GetOrCreateWired) must
		// inherit the daemon-wired renderer so both lanes render the
		// employee's moment block. Read under the snapshot lock; a nil
		// template renderer (awareness off) clones as nil = inert (D1).
		func(l2 *AgentLoop) {
			l.mu.RLock()
			render := l.momentRenderer
			l.mu.RUnlock()
			if render != nil {
				l2.SetMomentRenderer(render)
			}
		},

		// --- Config ---
		WithAgentConfig(l.config),
		// --- Repeat-error breaker budget (agent.repeat_error_limit):
		// per-session clones must keep the daemon template's breaker
		// budget, or a raised limit would silently revert to the default
		// 3 on every cloned chat loop. ---
		WithRepeatErrorBudget(l.repeatErrorBudget),
		// --- D11 slot priority (tree 04 leaf 03): per-session chat
		// loops cloned from the daemon template keep the interactive
		// lane; the flag default-false keeps specialists background. ---
		WithInteractiveTurns(l.interactiveTurns),
		// --- AUDIT FIX C2 (bughunt 2026-09-03): per-session chat loops
		// cloned from the daemon template must inherit the turn parker —
		// without it their throttled turns fall back to the visible-error
		// pass-through and never park (universal-parking invariant D9).
		// Nil-guarded: loops without a parker (registry specialists)
		// stay parker-less, same as today. The parker is shared (one
		// drain loop serves every clone), matching SetThrottleParker's
		// merged-queue design (leaf 03). ---
		func(l2 *AgentLoop) {
			if p := l.TurnParker(); p != nil {
				l2.SetTurnParker(p)
			}
		},

		// --- Tools + security ---
		WithToolRegistry(l.registry),
		WithSecurityChecker(l.security),
		WithSecurityOrchestrator(l.securityOrch),
		WithMessageBus(l.bus),
		WithLoopLogger(l.logger),

		// [agent.tools] tool-schema + exposure config (dynamic-tools leaf 05):
		// per-session clones must inherit the daemon template's tool-schema
		// settings or the capability-gate downgrade seam (ApplyRequestModel)
		// cannot resolve the active mode. Idempotent: the clone already had
		// it stamped by applySchemaModeLocked on attach, and re-stamping
		// the same values is a no-op.
		func(l2 *AgentLoop) {
			l.mu.RLock()
			cfg, set := l.schemaModeCfg, l.schemaModeSet
			l.mu.RUnlock()
			if set {
				l2.SetSchemaModeConfig(cfg)
			}
		},

		// --- Memory + task ---
		WithMemvidClient(l.memvid),
		WithTaskStore(l.taskStore),

		// --- Learning + reflection ---
		WithLearningPipeline(l.learningPipeline),
		WithLearningCapture(l.learningCapture),
		WithAdapterRouter(l.adapterRouter),
		WithReflectionCollector(l.reflectionCollector),
		WithUsageTracker(l.usageTracker),
		// L6: the adversarial-verdict emitter rides the snapshot too, so
		// per-session clones (and their verification hooks) publish the
		// same lane as the template loop.
		WithReviewVerdictEmitter(l.reviewVerdicts),
		WithShadowManager(l.shadowMgr),
		WithSkillStateRuntime(l.skillStateRuntime),

		// --- Session-affinity scope threading (leaf 01): the reflection
		// collector is SHARED across clones and holds no per-loop state —
		// each loop captures its own scope at turn end and passes it per
		// ReflectTurnWithScope call (the former SetScopeProvider rewire
		// here re-pointed the shared singleton at the newest clone: a
		// race and a cross-session misattribution). SkillStateRuntime
		// already holds the loop pointer it was built with
		// (NewSkillStateRuntime(l)), and clones re-wire it via
		// WithSkillStateRuntime above; both read their serving loop's
		// scope through loopScopeProvider/scopeOptions at call time. The
		// intent analyzer and LLM classifier are wired daemon-side
		// (dispatcher) where the loop does not yet exist — their
		// scopeProvider stays nil there (call sites remain nil-safe),
		// matching this leaf's no-placeholder-IDs contract.

		// --- Cache + progress ---
		WithResultCache(l.cache),
		WithProgressEnabled(l.progressEnabled),

		// --- Tool-call idempotency (issue #298 first slice): shared
		// singleton like the cache — the layer reads the OWNING loop's
		// scope through the provider bound at its construction loop;
		// clones share the store, which is the point (a retried turn on
		// ANY clone hits the same key).
		WithToolIdempotency(l.idempotency),

		// --- Quota episode tracking (shared singleton) ---
		WithQuotaTracker(l.quotaTracker),

		// --- External acp turn producer (dim 3A): clones inherit the
		// daemon's executor so a session-scoped loop of an executor: acp
		// agent routes identically to the singleton. ---
		func(l2 *AgentLoop) {
			if e := l.ACPExecutor(); e != nil {
				l2.SetACPExecutor(e)
			}
		},

		// --- Skills ---
		WithCapabilityIndex(l.capabilityIndex),
		WithSkillLoader(l.skillLoader),
		WithSkillStateRuntime(l.skillStateRuntime),

		// --- Prefetch + queue ---
		WithPrefetchCallback(l.prefetchCallback),
		// C3 clone isolation (01-safety/02-queue-lifecycle): NEVER carry the
		// template's queue pointer into a session clone -- one shared
		// instance meant clone A's turn-end Close killed clone B's steering.
		// Each clone gets its own instance inheriting config/bus/agent-id/
		// logger; RunOnce then registers a fresh per-turn queue from it.
		func(l2 *AgentLoop) {
			if l.queue != nil {
				l2.queue = NewMessageQueue(
					WithQueueConfig(l.queue.config),
					WithQueueBus(l.queue.bus),
					WithQueueAgentID(l.queue.agentID),
					WithQueueLogger(l.queue.logger),
				)
			}
		},
		WithAgentRegistry(l.agentRegistry),

		// --- Artifacts + detection ---
		WithArtifactManager(l.artifactManager),
		WithHallucinationDetector(l.hallucinationDetector),
		WithRepoMapGenerator(l.repoMapGen),
		WithWatchdog(l.watchdog),

		// --- TTSR ---
		WithTTSRManager(l.ttsrManager),

		// --- Events + hooks ---
		WithEventEmitter(l.eventEmitter),
		WithHookRegistry(l.hookRegistry),
		WithNotificationPublisher(l.notificationPublisher),
		WithMCPServerLister(l.mcpServerLister),

		// --- Metrics ---
		WithTaskCollector(l.taskCollector),
		WithResponseAnalyzer(l.responseAnalyzer),
		WithPromptSectionRecorder(l.promptSectionRecorder),
		WithCompressionPipeline(l.compressionPipeline),
		WithAgentReasoning(l.agentReasoning),

		// --- Agent identity (shared from daemon template) ---
		WithAgentID(l.agentID),

		// --- Upload store ---
		WithUploadStore(l.uploadStore),

		// --- File watcher ---
		WithFileWatcher(l.fileWatcher),

		// --- Session refresher ---
		WithSessionRefresher(l.sessionRefresher),

		// --- Context enrichment ---
		WithContextInjectorFunc(l.contextInjector),
		WithHTTPHooks(l.httpHooks),

		// --- Session persistence + branch navigation ---
		// These are unexported interface types; inline closures avoid
		// exposing them publicly while still propagating the daemon-level
		// singletons to per-session clones.
		func(l2 *AgentLoop) {
			if l.sessionStore != nil {
				l2.sessionStore = l.sessionStore
			}
			// Conversation-restore wiring (session-continuity leaf 02):
			// clones get their own ConversationStore, so each clone needs
			// the reader + restore fn or a cache miss would start empty.
			// conversationRestoreFn is stateless (captures reader + limit),
			// so sharing the template's instance is safe.
			l2.restoreMessageLimit = l.restoreMessageLimit
			if l.sessionReader != nil {
				l2.sessionReader = l.sessionReader
				l2.conversationRestoreFn = l.conversationRestoreFn
			}
			// Prefix-block rehydration wiring (04-04): clones share the
			// stateless block reader so a cloned session restores its
			// persisted blocks too.
			if l.restorePrefixBlocks != nil {
				l2.restorePrefixBlocks = l.restorePrefixBlocks
			}
			// Dependency-edge store wiring (leaf 05-03): clones share the
			// store capability so a cloned session persists + reads its
			// edge table the same as the template.
			if l.messageEdges != nil {
				l2.messageEdges = l.messageEdges
			}
		},
		func(l2 *AgentLoop) {
			if l.branchManager != nil {
				l2.branchManager = l.branchManager
			}
		},

		// --- Context-assembler + PII-restore seams (wiring-gap leaf
		// 01-snapshot-seams, three-site rule site 2: session clones).
		// Without this block a GetOrCreateWired clone silently lost all
		// four: the assembler config + tier provider never arrived, so
		// contextSeamIfEnabled() stayed nil and the clone ran the
		// un-budgeted static path forever; the PII restore lane never
		// re-attached, so a masked reply shipped raw to the user. The
		// seam materializes lazily from (cfg, provider), so propagating
		// both inputs is sufficient; the LoopSeam pointer itself stays
		// per-loop. SetTierBudgetProvider is typed-nil-guarded, so the
		// interface read is unconditional.
		func(l2 *AgentLoop) {
			if l.contextAssemblerSet {
				l2.SetContextAssemblerConfig(l.contextAssemblerCfg)
			}
			if l.tierProvider != nil {
				l2.SetTierBudgetProvider(l.tierProvider)
			}
			if hook := l.piiRestore; hook != nil {
				l2.SetPiiRestoreHook(hook)
			}
		},

		// NOTE: The following fields are deliberately EXCLUDED:
		// - sessionID, workingDir, projectID, detectionContext, workerID:
		//   per-session fields set explicitly by GetOrCreateWired.
		// - isActive (atomic.Bool): runtime state, not config.
		// - conversations (ConversationStore): each loop gets its own via
		//   NewAgentLoop; cross-agent sharing is opt-in via
		//   WithSharedConversationStore.
		// - contextFirewall: created per-loop from config during
		//   NewAgentLoop initialization; sharing would double-wrap the LLM.
		// - modelOverride / modelOverridePersistent: transient runtime state.
		// - reasoningOverride / reasoningForNextTurn: transient per-turn state.
		// - cycleDetector / convergenceDetector: per-loop runtime state.
		// - budgetTracker: created per-loop during NewAgentLoop.
		// - promptBuilder: created per-loop during NewAgentLoop.
		// - executor: created per-loop during NewAgentLoop.
		// - turnCounter: per-loop counter.
		// - currentTaskID / currentSessionID: per-session runtime state.
		// - sessionStore / branchManager: interface types set via Set* with
		//   `any` params; included via a dedicated option below for loops
		//   that need session persistence.
	}
}
