package agent

import (
	"context"
	"log/slog"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/groups"
	"github.com/bhodgens/meept/internal/learning"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory/memvid"
	"github.com/bhodgens/meept/internal/repomap"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// LoopOption is a functional option for configuring an AgentLoop.
type LoopOption func(*AgentLoop)

// WithLLMClient sets the LLM client (concrete type for backward compatibility).
func WithLLMClient(client *llm.Client) LoopOption {
	return func(l *AgentLoop) {
		if client == nil {
			return
		}
		l.llm = client
		l.llmClient = client
	}
}

// WithLLMChatter sets the LLM chatter interface (supports Client or ProviderManager).
func WithLLMChatter(chatter llm.Chatter) LoopOption {
	return func(l *AgentLoop) {
		if chatter != nil {
			l.llm = chatter
			// Try to extract concrete client for config access
			if client, ok := chatter.(*llm.Client); ok {
				l.llmClient = client
			}
		}
	}
}

// WithResolver sets the model resolver for alias resolution.
func WithResolver(resolver *llm.Resolver) LoopOption {
	return func(l *AgentLoop) {
		l.resolver = resolver

		// Data posture (sovereign-router-parity leaf 05, Contract C4):
		// the resolve-time prompt seam. The resolver reads the loop's
		// per-turn prompt snapshot at alias resolution so the position-1
		// postureFilter can scan the OUTBOUND user text before any model
		// is chosen (sensitive turn -> rotation bypasses non-cleared
		// models wholesale). Nil resolver: no seam — a resolver without
		// this closure fail-opens (no text = non-sensitive), so eval/test
		// resolvers keep the byte-identical posture. The read is LOCK-FREE
		// (atomic snapshot): the resolver may call this while holding its
		// own r.mu on deep re-entry paths, where an l.mu take would
		// self-deadlock (see turnPosturePrompt's field contract).
		if resolver != nil {
			resolver.SetResolvePostureContext(func(sessionID string) string {
				// LOCK-FREE read (see turnPosturePrompt's contract): the
				// resolver calls this while holding its own r.mu on deep
				// re-entry paths; taking l.mu here self-deadlocked
				// (observed live). The atomic snapshot needs no lock.
				if p := l.turnPosturePrompt.Load(); p != nil {
					return *p
				}
				return ""
			})
		}

		// Loop refusal fallback (refusal-fallback tree 03). The resolver
		// backs the ModelResolver seam; the serving ref reads alias
		// resolution through the same resolver. Explicit per-loop overrides
		// (SetRefusal* setters) stay authoritative — wiring must be able to
		// run in any order without clobbering a test/daemon override.
		if l.refusalResolver == nil {
			l.refusalResolver = resolver
		}
		if l.refusalServingRef == nil {
			l.refusalServingRef = l.refusalServingModelRef
		}
		if l.refusalOverrideApplier == nil {
			l.refusalOverrideApplier = l.SetPersistentModelOverride
		}
		if l.refusalOverrideClear == nil {
			l.refusalOverrideClear = l.ClearModelOverride
		}
		// Refusal-supervisor daemon wiring leaf (gh #231): the escalation
		// event publisher previously rode THIS closure — but WithResolver
		// runs BEFORE WithMessageBus on every ConfigSnapshot clone and on
		// registry createLoop (option-slice order), so l.bus was still nil
		// at apply time and the arm guard never fired: session clones and
		// registry specialists shipped no escalation event at all (bughunt
		// B-02, the #231 shape reintroduced). The arming moved OUT of here
		// to NewAgentLoop's post-option phase (armRefusalEventPublisher),
		// which runs after the full option slice on every construction
		// path (template, clones, registry, voice GetOrCreateWired).
	}
}

// armRefusalEventPublisher arms the refusal escalation event publisher
// (gh #231, bughunt B-02 root fix): the bus closure publishes
// TopicAgentModelEscalated-shaped events (mirrors the
// verification-escalation trigger, TopicAgentModelEscalated → WS
// agent_progress). It runs in NewAgentLoop AFTER the full option slice,
// so the bus is final regardless of option order — the previous
// WithResolver-closure arming dead-locked on the seam whenever
// WithResolver preceded WithMessageBus (ConfigSnapshot clones, registry
// createLoop), leaving those loops silent on every refusal escalation.
// Explicit setters stay authoritative: only arm when nil. Nil-safe: no
// bus = nil publisher = no publish, no panic (handleRefusal skips).
func (l *AgentLoop) armRefusalEventPublisher() {
	if l.refusalEventPublisher != nil || l.bus == nil {
		return
	}
	busRef := l.bus
	l.refusalEventPublisher = func(topic string, payload map[string]any) {
		if msg, err := models.NewBusMessage(models.MessageTypeEvent, l.agentID, payload); err == nil {
			busRef.Publish(topic, msg)
		}
	}
}

// WithModelRef sets the model reference (alias name or direct model ref) from the agent spec.
func WithModelRef(modelRef string) LoopOption {
	return func(l *AgentLoop) {
		l.modelRef = modelRef
	}
}

// Chatter returns the loop's LLM chatter (Client, ProviderManager, or a
// wrapper such as the context firewall). Read-only seam for wiring tests.
func (l *AgentLoop) Chatter() llm.Chatter {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.llm
}

// GetModelRef returns the loop's model reference (alias name or direct
// "provider/model" ref; empty = the loop keeps the client it was built
// with). Read-only seam for wiring tests.
func (l *AgentLoop) GetModelRef() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.modelRef
}

// WithAgentSpec sets the agent specification for inference parameter overrides.
func WithAgentSpec(spec *AgentSpec) LoopOption {
	return func(l *AgentLoop) {
		l.spec = spec
		if spec != nil && spec.Model != "" {
			l.modelRef = spec.Model
		}
	}
}

// WithLearningPipeline sets the learning pipeline for pattern extraction.
func WithLearningPipeline(lp LearningPipeline) LoopOption {
	return func(l *AgentLoop) {
		if lp != nil {
			l.learningPipeline = lp
		}
	}
}

// WithLearningCapture wires the LoRA research capture recorder so that
// tool calls are appended to the learning pipeline's raw captures log.
func WithLearningCapture(lc *learning.CaptureRecorder) LoopOption {
	return func(l *AgentLoop) {
		if lc != nil {
			l.learningCapture = lc
		}
	}
}

// WithAdapterRouter wires the LoRA adapter router so that domain-specific
// adapters can be selected at inference time. Nil guard prevents typed-nil
// panic.
func WithAdapterRouter(ar *llm.AdapterRouter) LoopOption {
	return func(l *AgentLoop) {
		if ar != nil {
			l.adapterRouter = ar
		}
	}
}

// WithReflectionCollector wires the immediate self-reflection collector
// (Turbo Thread E). When set, the loop calls ReflectTurn after each
// successful turn. Nil guard prevents typed-nil panic.
func WithReflectionCollector(rc *ReflectionCollector) LoopOption {
	return func(l *AgentLoop) {
		if rc != nil {
			l.reflectionCollector = rc
		}
	}
}

// WithUsageTracker sets the skill usage tracker for closed-loop skill
// evolution. The tracker records per-skill injection counts and outcomes so
// the evolver can identify low performers. Nil guard prevents typed-nil panic.
func WithUsageTracker(ut lifecycleUsageTracker) LoopOption {
	return func(l *AgentLoop) {
		if ut != nil {
			l.usageTracker = ut
		}
	}
}

// WithReviewVerdictEmitter sets the L6 adversarial-verdict emission seam
// for the verification hook this loop registers (nil guard per setter
// convention: a typed-nil publisher leaves the hook non-emitting).
func WithReviewVerdictEmitter(pub ReviewVerdictPublisher) LoopOption {
	return func(l *AgentLoop) {
		if pub != nil {
			l.reviewVerdicts = pub
		}
	}
}

// WithToolRegistry sets the tool registry.
func WithToolRegistry(registry ToolRegistry) LoopOption {
	return func(l *AgentLoop) {
		if registry != nil {
			l.registry = registry
			l.applySchemaModeLocked()
		}
	}
}

// SetToolRegistry replaces the loop's tool registry. Nil is ignored.
// Voice employee turns use this on the per-session clone only, so the
// shared template registry stays the full set.
func (l *AgentLoop) SetToolRegistry(registry ToolRegistry) {
	if l == nil || registry == nil {
		return
	}
	l.mu.Lock()
	l.registry = registry
	l.applySchemaModeLocked()
	l.mu.Unlock()
}

// ToolRegistry returns the registry this loop sends to the model.
// Nil if the loop is nil or no registry is attached.
func (l *AgentLoop) ToolRegistry() ToolRegistry {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.registry
}

// SetSchemaModeConfig supplies the [agent.tools] tool-schema settings
// (loop-economics leaf 02) used to resolve the registry's schema mode.
// Call it any time before or after the registry is attached; when a registry
// is present the mode is applied immediately, otherwise it is applied on
// attach (or at loop-construction time if the option ran first).
func (l *AgentLoop) SetSchemaModeConfig(cfg config.AgentToolsConfig) {
	l.mu.Lock()
	l.schemaModeCfg = cfg
	l.schemaModeSet = true
	l.applySchemaModeLocked()
	l.mu.Unlock()
}

// applySchemaModeWithLock applies the schema-mode config to the attached
// registry under l.mu.
func (l *AgentLoop) applySchemaModeWithLock() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.applySchemaModeLocked()
}

// applySchemaModeLocked pushes the effective tool-schema mode into the
// attached registry. Resolution order (leaf 02): resolved per-model
// schema_mode > provider schema_mode > global [agent.tools].schema_mode
// > "indexed" (indexed is default-on; "full" restores legacy full-schema
// payloads). always_full falls back to config.DefaultAlwaysFullTools().
// l.mu must be held by the caller. No-op when the registry does not expose
// SetSchemaMode (e.g. placeholder registries).
func (l *AgentLoop) applySchemaModeLocked() {
	if l.registry == nil {
		return
	}
	sm, ok := l.registry.(interface {
		SetSchemaMode(tools.SchemaMode, []string)
	})
	if !ok {
		return
	}

	// Global mode from [agent.tools]; "" means the indexed default.
	modeStr := ""
	alwaysFull := config.DefaultAlwaysFullTools()
	if l.schemaModeSet {
		modeStr = l.schemaModeCfg.SchemaMode
		if len(l.schemaModeCfg.AlwaysFull) > 0 {
			alwaysFull = l.schemaModeCfg.AlwaysFull
		}
	}

	// Per-model / per-provider overrides via the resolver and the loop's
	// active model config.
	if l.resolver != nil && l.llmClient != nil {
		if mc := l.llmClient.Config(); mc != nil {
			modeStr = l.resolver.EffectiveSchemaMode(mc.ProviderID, mc.ModelID, modeStr)
		}
	}

	switch modeStr {
	case "full":
		sm.SetSchemaMode(tools.SchemaModeFull, alwaysFull)
	default:
		sm.SetSchemaMode(tools.SchemaModeIndexed, alwaysFull)
	}
}

// WithSecurityChecker sets the security permission checker.
func WithSecurityChecker(checker *security.PermissionChecker) LoopOption {
	return func(l *AgentLoop) {
		l.security = checker
	}
}

// SetSecurityChecker replaces the loop's security permission checker after
// construction (agent-groups leaf 01 T2): session-loop creation injects a
// per-session clone carrying the session's own fence stage. Nil-safe per
// setter convention (a nil checker is a no-op, keeping the current one).
// The executor is re-pointed too: it holds the checker it was constructed
// with, so checkPermission routes through the session-scoped instance.
func (l *AgentLoop) SetSecurityChecker(checker *security.PermissionChecker) {
	if l == nil || checker == nil {
		return
	}
	l.mu.Lock()
	l.security = checker
	if l.executor != nil {
		l.executor.SetSecurityChecker(checker)
	}
	l.mu.Unlock()
}

// WithGroupResolution carries the agent's group policy resolution record
// onto the loop at construction (agent-groups leaf 04 T1). A nil record
// (ungrouped + default_managed=false) is the legacy posture: no group gate.
func WithGroupResolution(res *groups.Resolved) LoopOption {
	return func(l *AgentLoop) {
		l.groupResolution = res
	}
}

// GroupResolution returns the loop's group policy record (nil = unmanaged).
func (l *AgentLoop) GroupResolution() *groups.Resolved {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.groupResolution
}

// Security returns the loop's current permission checker (nil = none).
// Daemon-side consumers (step-job fence arming) read it to derive a
// fence-carrying clone.
func (l *AgentLoop) Security() *security.PermissionChecker {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.security
}

// SetGroupResolution re-points the loop's group resolution record after
// construction (config hot-reload lane: the daemon resolves a fresh record
// and swaps it atomically; the executor is re-pointed too, mirroring
// SetSecurityChecker). Typed-nil safe: a nil record clears the gate (the
// ungrouped legacy posture), never leaves a stale deny list live.
func (l *AgentLoop) SetGroupResolution(res *groups.Resolved) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.groupResolution = res
	if l.executor != nil {
		l.executor.SetGroupResolution(res)
	}
	l.mu.Unlock()
}

// SetExecutorDecisionLogLevel forwards security.groups.decision_log_level
// to this loop's executor (agent-groups leaf 04 daemon wiring): the C2
// permission decision-audit lines log at the configured level. Nil-safe and
// nil-executor safe; the daemon calls it after loop construction.
func (l *AgentLoop) SetExecutorDecisionLogLevel(level string) {
	if l == nil {
		return
	}
	l.mu.RLock()
	exec := l.executor
	l.mu.RUnlock()
	if exec != nil {
		exec.SetDecisionLogLevel(level)
	}
}

// SetMessageBus sets the message bus for event publishing.
func WithMessageBus(b *bus.MessageBus) LoopOption {
	return func(l *AgentLoop) {
		l.bus = b
	}
}

// WithLoopLogger sets the logger.
func WithLoopLogger(logger *slog.Logger) LoopOption {
	return func(l *AgentLoop) {
		l.logger = logger
	}
}

// WithAgentConfig sets the agent configuration.
func WithAgentConfig(config AgentConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config = config
	}
}

// WithRepeatErrorBudget sets the repeat-identical-error breaker's per-key
// failure budget (agent.repeat_error_limit). Values <= 0 fall back to the
// shipped default (maxIdenticalToolErrors, mirrored in
// config.DefaultCfgRepeatErrorLimit) at breaker construction, so the config
// loader can pass the raw field through unchanged. The config is the source
// of truth; this option exists so the daemon wiring path and tests can thread
// the loaded value into NewAgentLoop.
func WithRepeatErrorBudget(n int) LoopOption {
	return func(l *AgentLoop) {
		l.repeatErrorBudget = n
	}
}

// SetSoulProvider attaches the user-authored persona provider (SOUL.md).
// Once set, every system-prompt build site reads the live soul text in the
// Personality slot. Pass nil to detach (falls back to config.Personality).
// The provider's reload hook is wired here so hot reloads are visible to
// subsequent builds without loop restart.
func (l *AgentLoop) SetSoulProvider(sp *SoulProvider) {
	l.mu.Lock()
	l.soul = sp
	hook := func(text string) {
		l.logger.Debug("soul reloaded; next prompt build uses new persona",
			"session_id", l.sessionID, "bytes", len(text))
	}
	l.mu.Unlock()
	if sp != nil {
		sp.SetReloadHook(hook)
	}
}

// effectivePersonality returns the personality text for prompt building:
// the live soul text when a soul provider is attached, else the static
// AgentConfig.Personality. All PromptConfig sites must go through this.
func (l *AgentLoop) effectivePersonality() string {
	l.mu.RLock()
	sp := l.soul
	l.mu.RUnlock()
	if sp != nil {
		return sp.Current()
	}
	return l.config.Personality
}

// WithMemvidClient sets the memvid client for memory injection.
func WithMemvidClient(client *memvid.Client) LoopOption {
	return func(l *AgentLoop) {
		l.memvid = client
	}
}

// WithAgentID sets the agent identifier.
func WithAgentID(id string) LoopOption {
	return func(l *AgentLoop) {
		l.agentID = id
	}
}

// WithTaskStore sets the task store for inherited memory fetching.
func WithTaskStore(store *task.Store) LoopOption {
	return func(l *AgentLoop) {
		l.taskStore = store
	}
}

// WithShadowManager sets the shadow manager for few-shot example injection.
func WithShadowManager(mgr *shadow.Manager) LoopOption {
	return func(l *AgentLoop) {
		l.shadowMgr = mgr
	}
}

// WithSessionAttached marks the loop as bound to a watching chat session.
// Default is TRUE (legacy chat behavior); pass false for detached runners
// (employee goal rounds) whose final text must be delivered as a notify.
func WithSessionAttached(attached bool) LoopOption {
	return func(l *AgentLoop) {
		l.mu.Lock()
		l.sessionAttached = attached
		l.mu.Unlock()
	}
}

// WithIsolatedChild marks the loop as an isolated child (C4): ClassifyRun
// forces SpeakParent so the child can never reach the user.
func WithIsolatedChild(isolated bool) LoopOption {
	return func(l *AgentLoop) {
		l.mu.Lock()
		l.isolatedChild = isolated
		l.mu.Unlock()
	}
}

// WithInteractiveTurns marks this loop's chat turns INTERACTIVE for
// model-slot acquisition (tree 04 leaf 03, D11): when the LLM client's
// concurrency gate is capped, this loop's llm.Chat calls acquire slots on
// the interactive lane, ahead of waiting background callers (verifier
// children, registry specialists, goal loops). Default is FALSE
// (background) — only the daemon's user-facing chat loop opts in.
func WithInteractiveTurns(interactive bool) LoopOption {
	return func(l *AgentLoop) {
		l.mu.Lock()
		l.interactiveTurns = interactive
		l.mu.Unlock()
	}
}

// SetIsolatedChild flips the isolated-child bit after construction (the
// dispatcher decides isolation at spawn time, which can be after the loop
// was built from a template).
func (l *AgentLoop) SetIsolatedChild(isolated bool) {
	l.mu.Lock()
	l.isolatedChild = isolated
	l.mu.Unlock()
}

// SetSessionAttached flips the session-attached bit after construction.
func (l *AgentLoop) SetSessionAttached(attached bool) {
	l.mu.Lock()
	l.sessionAttached = attached
	l.mu.Unlock()
}

// SetAutonomous marks the loop for AUTONOMOUS (job-driven, headless)
// execution. Staging tools consult the marker via the execution context
// (executeToolCalls injects it) and write directly instead of staging a
// pending change that no later turn can accept. Guarded by mu.
func (l *AgentLoop) SetAutonomous(autonomous bool) {
	l.mu.Lock()
	l.autonomous = autonomous
	l.mu.Unlock()
}

// speakContextSnapshot reads the speak wiring under the loop lock.
func (l *AgentLoop) speakContextSnapshot() (router *SpeakRouter, attached, isolated bool) {
	l.mu.RLock()
	router = l.speakRouter
	attached = l.sessionAttached
	isolated = l.isolatedChild
	l.mu.RUnlock()
	return router, attached, isolated
}

// WithResultCache sets the result cache for the agent loop.
func WithResultCache(cache *ResultCache) LoopOption {
	return func(l *AgentLoop) {
		if cache != nil {
			l.cache = cache
		}
	}
}

// WithToolIdempotency wires the tool-call idempotency layer (issue #298
// first slice, tools.idempotency.enabled). Nil layer is a no-op: the
// loop constructs its executor WITHOUT the dedupe seam — byte-identical
// legacy. The layer's scope provider is bound to the loop after
// executor construction (loop_constructor.go), so per-task scopes are
// read live at dispatch time.
func WithToolIdempotency(idem *ToolIdempotency) LoopOption {
	return func(l *AgentLoop) {
		if idem != nil {
			l.idempotency = idem
		}
	}
}

// WithProgressEnabled enables or disables progress event publishing.
func WithProgressEnabled(enabled bool) LoopOption {
	return func(l *AgentLoop) {
		l.progressEnabled = enabled
	}
}

// (WithProgressInterval removed — AGENT-19: field was never read after agent loop refactors)

// WithSecurityOrchestrator sets the security orchestrator for input/output processing.
func WithSecurityOrchestrator(orch *intsecurity.Orchestrator) LoopOption {
	return func(l *AgentLoop) {
		l.securityOrch = orch
	}
}

// SetPiiRestoreHook attaches the PII-unmasking restore lane (pii leaf 02).
// Typed-nil guarded: a nil hook is a no-op (feature off). Called from
// components.go AFTER hook registration. Session clones inherit the lane
// through the ConfigSnapshot seam closure (wiring-gap leaf 01), which
// re-attaches the shared *PiiRestoreHook on every GetOrCreateWired clone
// (its RestoreOutput is stateless per call, scoped by the sessionID
// argument). Verifier children (site 3) intentionally run hook-less:
// their raw output is post-processed by the parent loop's ScanOutput
// path, so the restore lane applies once on the parent's final response.
func (l *AgentLoop) SetPiiRestoreHook(hook *PiiRestoreHook) {
	if hook == nil {
		return
	}
	l.mu.Lock()
	l.piiRestore = hook
	l.mu.Unlock()
}

// PiiRestoreHook returns the attached restore lane (nil when off). The
// ConfigSnapshot seam re-attaches it on per-session clones.
func (l *AgentLoop) PiiRestoreHook() *PiiRestoreHook {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.piiRestore
}

// SetTurnSystemPrefix arms a one-shot system-prompt prefix for the next
// RunOnce on this receiver. Empty prefix is a no-op. The prefix is
// prepended to that turn's system prompt and then cleared. It is never
// written onto the loop's permanent system prompt.
func (l *AgentLoop) SetTurnSystemPrefix(prefix string) {
	if l == nil || prefix == "" {
		return
	}
	l.mu.Lock()
	l.turnSystemPrefix = prefix
	l.mu.Unlock()
}

// consumeTurnSystemPrefix returns the armed one-shot prefix and clears it,
// so a later RunOnce on this receiver does not see it again.
func (l *AgentLoop) consumeTurnSystemPrefix() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prefix := l.turnSystemPrefix
	l.turnSystemPrefix = ""
	return prefix
}

// prependTurnSystemPrefix prepends prefix to a turn's assembled system
// prompt. It does not mutate the loop's permanent prompt config.
func prependTurnSystemPrefix(prefix, systemPrompt string) string {
	if prefix == "" {
		return systemPrompt
	}
	if systemPrompt == "" {
		return prefix
	}
	return prefix + "\n\n" + systemPrompt
}

// LastTurnTokens returns the ACCUMULATED provider TotalTokens for the turn
// that just finished (bughunt M1): the sum of every non-zero provider
// response in the turn, not the last call's snapshot. It is 0 only when
// that turn's provider sent no usage. Because usage is added as it arrives,
// this same value is visible to the per-turn token gate DURING tool
// execution via the executor's turn-tokens provider (loop.go:3125).
func (l *AgentLoop) LastTurnTokens() int {
	if l == nil {
		return 0
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if !l.lastTurnUsageSeen {
		return 0
	}
	return l.lastTurnTokens
}

// LastTurnCostUSD returns the provider dollar cost (llm.Response.CostUSD)
// accumulated across the turn that just finished (goal-loop budget lane).
// It is 0 when that turn's provider reported no cost (unconfigured prices).
func (l *AgentLoop) LastTurnCostUSD() float64 {
	if l == nil {
		return 0
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if !l.lastTurnCostSeen {
		return 0
	}
	return l.lastTurnCostUSD
}

// LastTurnUsage returns the per-field ACCUMULATED provider usage for the
// turn that just finished (issue #492): the sum of every response's
// PromptTokens, CompletionTokens, TotalTokens, CachedTokens,
// ReasoningTokens, and CacheCreationTokens, not the last call's snapshot.
// It is the zero value only when that turn's provider sent no usage.
// Callers projecting the C-D2 envelope map prompt/completion/cached/
// reasoning onto input_tokens/output_tokens/cached_tokens/reasoning_tokens.
func (l *AgentLoop) LastTurnUsage() llm.TokenUsage {
	if l == nil {
		return llm.TokenUsage{}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if !l.lastTurnUsageSeen {
		return llm.TokenUsage{}
	}
	return l.lastTurnUsage
}

// resetLastTurnTokens clears the previous turn's accumulated usage and cost
// at turn start, so a turn that never receives provider usage reports 0 and
// a new turn's accumulation starts fresh from zero.
func (l *AgentLoop) resetLastTurnTokens() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.lastTurnTokens = 0
	l.lastTurnUsageSeen = false
	l.lastTurnUsage = llm.TokenUsage{}
	l.lastTurnCostUSD = 0
	l.lastTurnCostSeen = false
	l.mu.Unlock()
}

// recordTurnProviderUsage ACCUMULATES usage from each provider response
// onto this turn (bughunt M1, issue #492). It mirrors recordTurnCostUSD's
// `+=`: every provider response ADDS its totals and per-field breakdown
// (prompt/completion/total/cached/reasoning/cache-creation) to the running
// turn sums so the per-turn token gate and the step-job envelope see the
// true cumulative counts during tool execution, not the last call's
// snapshot. A zero TokenUsage means the provider sent no usage and is
// ignored, so an absent report neither clobbers the counts nor marks the
// turn as having reported usage. The turn sums are reset at turn start by
// resetLastTurnTokens.
func (l *AgentLoop) recordTurnProviderUsage(usage llm.TokenUsage) {
	if l == nil || usage == (llm.TokenUsage{}) {
		return
	}
	l.mu.Lock()
	l.lastTurnUsageSeen = true
	l.lastTurnTokens += usage.TotalTokens
	l.lastTurnUsage.PromptTokens += usage.PromptTokens
	l.lastTurnUsage.CompletionTokens += usage.CompletionTokens
	l.lastTurnUsage.TotalTokens += usage.TotalTokens
	l.lastTurnUsage.CachedTokens += usage.CachedTokens
	l.lastTurnUsage.ReasoningTokens += usage.ReasoningTokens
	l.lastTurnUsage.CacheCreationTokens += usage.CacheCreationTokens
	l.mu.Unlock()
}

// recordTurnCostUSD accumulates a provider response's dollar cost
// (llm.Response.CostUSD) onto this turn. A zero cost means the provider
// configured no prices and is ignored, so an unseen cost is never
// misread as a reported one.
func (l *AgentLoop) recordTurnCostUSD(costUSD float64) {
	if l == nil || costUSD <= 0 {
		return
	}
	l.mu.Lock()
	l.lastTurnCostSeen = true
	l.lastTurnCostUSD += costUSD
	l.mu.Unlock()
}

// recordTurnTotal is retained as the terminal-return report for the
// routing-funnel C3 lane. Since bughunt M1 the in-flight accumulation in
// recordTurnProviderUsage already holds the true sum (every provider
// response added it as it arrived), so this is intentionally a no-op: the
// terminal totalTokens local would otherwise clobber a larger accumulated
// value on turns that re-enter reasoningCycle (reply-guard rewrite retries,
// skill/task cycles) without going through resetLastTurnTokens between
// cycles. The final LastTurnTokens read therefore stays the exact sum with
// no double-counting.
func (l *AgentLoop) recordTurnTotal(_ int) {
	// No-op: lastTurnTokens is the authoritative accumulated sum. Kept as a
	// named seam so callers and tests can still reference the terminal
	// report point without reintroducing the overwrite bug.
}

// SetConfirmSink arms the confirm sink on the loop's executor (the
// #304 daemon wiring seam — the loop-level twin of SetSecurityChecker,
// which re-points its executor the same way). Nil-safe: a nil loop or a
// nil registry is a no-op; a loop without an executor yet is a no-op.
func (l *AgentLoop) SetConfirmSink(reg *ConfirmPendingRegistry) {
	if l == nil || reg == nil {
		return
	}
	l.mu.Lock()
	if l.executor != nil {
		l.executor.SetConfirmSink(reg)
	}
	l.mu.Unlock()
}

// ConfirmPending returns the loop executor's confirm-pending registry
// (nil when the executor has no sink wired — the tool_calls.confirm RPC
// degrades to "not configured" rather than answering against nothing).
func (l *AgentLoop) ConfirmPending() *ConfirmPendingRegistry {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.executor == nil {
		return nil
	}
	return l.executor.ConfirmPending()
}

// ExecuteApproved dispatches an operator-approved parked call through
// the loop executor's normal path (the tool_calls.confirm approve half;
// #304). Nil loop/executor answers a failure envelope, never a panic.
func (l *AgentLoop) ExecuteApproved(ctx context.Context, row PendingToolCall) *ExecutionResult {
	if l == nil {
		return &ExecutionResult{ToolCallID: row.Call.ID, Success: false, Error: "agent loop not configured"}
	}
	l.mu.RLock()
	exec := l.executor
	l.mu.RUnlock()
	if exec == nil {
		return &ExecutionResult{ToolCallID: row.Call.ID, Success: false, Error: "agent loop has no executor"}
	}
	return exec.ExecuteApproved(ctx, row)
}

// SessionID returns the loop's session identifier (the identity the loop was
// constructed with). Read-only, used for tool-context session attribution
// (DSH-6); may be empty on degenerate loops.
func (l *AgentLoop) SessionID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.sessionID
}

// WithCapabilityIndex sets the capability index for skill discovery.
func WithCapabilityIndex(ci *skills.CapabilityIndex) LoopOption {
	return func(l *AgentLoop) {
		l.capabilityIndex = ci
	}
}

// WithSkillLoader sets the lazy skill loader for on-demand loading.
func WithSkillLoader(loader *skills.LazySkillLoader) LoopOption {
	return func(l *AgentLoop) {
		l.skillLoader = loader
	}
}

// WithPrefetchCallback sets the callback for prefetching memory context.
// This implements the Hermes pattern where context is prefetched at turn completion
// for the next turn, enabling background retrieval and reduced latency.
func WithPrefetchCallback(callback func(query string, maxItems int)) LoopOption {
	return func(l *AgentLoop) {
		l.prefetchCallback = callback
	}
}

// loopWorkerIDKey carries the loop's watchdog worker id (agentID:convID)
// in the turn context so deep seams (tool executors) can credit progress.
type loopWorkerIDKey struct{}

// workerIDFromContext returns the loop's watchdog worker id ("" when the
// turn ran without registration).
func workerIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(loopWorkerIDKey{}).(string); ok {
		return v
	}
	return ""
}

// WithMessageQueue sets the steering/follow-up message queue.
// When nil (default), queue processing is skipped with no behavior change.
func WithMessageQueue(q *MessageQueue) LoopOption {
	return func(l *AgentLoop) {
		l.queue = q
	}
}

// WithAgentRegistry sets the agent registry for queue registration.
// The loop will register/unregister its queue with the registry during RunOnce.
func WithAgentRegistry(r *AgentRegistry) LoopOption {
	return func(l *AgentLoop) {
		l.agentRegistry = r
	}
}

// WithArtifactManager sets the Claude artifact manager for project context injection.
func WithArtifactManager(am *ArtifactManager) LoopOption {
	return func(l *AgentLoop) {
		l.artifactManager = am
	}
}

// WithHallucinationDetector sets the hallucination detector for LLM output validation.
func WithHallucinationDetector(hd *HallucinationDetector) LoopOption {
	return func(l *AgentLoop) {
		l.hallucinationDetector = hd
	}
}

// WithRepoMapGenerator sets the repository map generator for context enrichment.
func WithRepoMapGenerator(gen *repomap.RepoMapGenerator) LoopOption {
	return func(l *AgentLoop) {
		l.repoMapGen = gen
	}
}

// WithWatchdog sets the watchdog for agent loop monitoring.
func WithWatchdog(w *Watchdog) LoopOption {
	return func(l *AgentLoop) {
		l.watchdog = w
	}
}

// WithTTSRManager sets the TT-SR manager for mid-stream rule enforcement.
// When enabled, each streaming delta is checked against loaded rules.
// If a rule matches, the stream is aborted and the rule content is
// retried on the next reasoning cycle.
func WithTTSRManager(mgr *TTSRManager) LoopOption {
	return func(l *AgentLoop) {
		if mgr != nil {
			l.ttsrManager = mgr
		}
	}
}

// WithSharedConversationStore sets a shared conversation store for cross-agent handoffs.
func WithSharedConversationStore(store *ConversationStore) LoopOption {
	return func(l *AgentLoop) {
		if store != nil {
			l.conversations = store
		}
	}
}

// WithEventEmitter sets the event emitter for agent lifecycle events.
func WithEventEmitter(em *EventEmitter) LoopOption {
	return func(l *AgentLoop) {
		if em != nil {
			l.eventEmitter = em
		}
	}
}

// WithHookRegistry sets the hook registry for transform and lifecycle hooks.
func WithHookRegistry(hr *HookRegistry) LoopOption {
	return func(l *AgentLoop) {
		if hr != nil {
			l.hookRegistry = hr
		}
	}
}

// WithNotificationPublisher sets the notification publisher for desktop notifications.
func WithNotificationPublisher(publisher NotificationPublisher) LoopOption {
	return func(l *AgentLoop) {
		if publisher != nil {
			l.notificationPublisher = publisher
		}
	}
}

// WithQuotaTracker sets the quota episode tracker for this agent loop.
// When set, quota-wait errors will be tracked and escalation events will
// be published to the bus.
func WithQuotaTracker(tracker *QuotaEpisodeTracker) LoopOption {
	return func(l *AgentLoop) {
		if tracker != nil {
			l.quotaTracker = tracker
		}
	}
}

// WithMCPServerLister sets the MCP server lister for system prompt context.
func WithMCPServerLister(lister func() []MCPServerInfo) LoopOption {
	return func(l *AgentLoop) {
		l.mcpServerLister = lister
	}
}

// SetModelOverride sets the model override at runtime (thread-safe).
// This is a one-shot override: it auto-clears after one reasoning cycle
// via the consumption site in reasoningCycle. Used by the dispatcher for
// user-driven model reassignment.
func (l *AgentLoop) SetModelOverride(modelRef string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Leaf 04 (audit R1 anti-demotion): a persistent override (escalation
	// fix-loop window, shadow hot-swap) is not demoted to one-shot when the
	// same turn's applyTurnModification replays the already-armed ref.
	if l.modelOverridePersistent && l.modelOverride == modelRef {
		return
	}
	l.modelOverride = modelRef
	l.modelOverridePersistent = false
}

// SetPersistentModelOverride sets a model override that does NOT auto-clear
// after one cycle. Used by shadow training hot-swap so the baked adapter
// persists until ClearModelOverride is explicitly called. Thread-safe.
func (l *AgentLoop) SetPersistentModelOverride(modelRef string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.modelOverride = modelRef
	l.modelOverridePersistent = true
}

// GetModelOverride returns the current model override (thread-safe).
func (l *AgentLoop) GetModelOverride() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.modelOverride
}

// IsModelOverridePersistent returns true if the current override was set via
// SetPersistentModelOverride and should NOT auto-clear after one cycle.
// Thread-safe.
func (l *AgentLoop) IsModelOverridePersistent() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.modelOverridePersistent
}

// ClearModelOverride clears the model override after it has been applied.
// Also resets the persistent flag so subsequent SetModelOverride calls
// behave as one-shot by default.
func (l *AgentLoop) ClearModelOverride() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.modelOverride = ""
	l.modelOverridePersistent = false
}

// ApplyRequestModel applies a client-supplied per-request model ref
// (chat.request "model": an alias name or "provider/model-id") through the
// same one-shot SetModelOverride seam the dispatcher's parsed user
// directives use — so it takes the SAME precedence slot: request model /
// user directive > alias resolution > default ordering. It is one-shot for
// the turn that carries it: reasoningCycle consumes and clears it, and
// nothing is written to the config. An empty ref is a no-op (the turn runs
// the alias/default chain unchanged). Alias names are resolved to their
// first "provider/model-id" member here so the in-cycle override branch
// (which resolves via ResolveRef) can serve the turn; unresolvable refs are
// logged at Warn and dropped, matching the in-cycle branch's behavior.
// Thread-safe.
func (l *AgentLoop) ApplyRequestModel(modelRef string) {
	if modelRef == "" {
		return
	}
	var mc *llm.ModelConfig
	if l.resolver != nil {
		mc = l.resolver.ResolveRef(modelRef)
	}
	if mc == nil {
		if l.resolver != nil && l.resolver.HasAlias(modelRef) {
			// Not a provider/model ref — is it an alias name?
			if resolved, err := l.resolver.ResolveForAlias(modelRef, ""); err == nil && resolved != nil {
				modelRef = resolved.ProviderID + "/" + resolved.ModelID
				mc = resolved
			} else {
				l.logger.Warn("Per-request model alias could not be resolved, using current model chain",
					"agent_id", l.agentID,
					"model_ref", modelRef,
				)
				return
			}
		} else {
			l.logger.Warn("Per-request model could not be resolved, using current model chain",
				"agent_id", l.agentID,
				"model_ref", modelRef,
			)
			return
		}
	}
	l.SetModelOverride(modelRef)
	// dynamic-tools leaf 05: the warn-once capability-gate downgrade. When
	// "search" exposure is configured and the switched-to model is not
	// frontier-class, exactly ONE warn line naming the model is emitted;
	// repeat overrides to the same model do not re-log. No-op when the
	// dynamic flag is off or the tier is not "search" (byte-identical legacy).
	l.applyExposureGate(modelRef, mc)
	l.logger.Info("Per-request model override armed",
		"agent_id", l.agentID,
		"model_ref", modelRef,
	)
}
