package agent

import (
	"github.com/bhodgens/meept/internal/compress"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/session"
)

// SetReasoningOverride installs a per-turn reasoning directive (highest
// precedence in the §10.1 chain). Nil-guarded and thread-safe.
func (l *AgentLoop) SetReasoningOverride(rc *llm.ReasoningConfig) {
	if l == nil || rc == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reasoningOverride = rc
}

// ClearReasoningOverride removes any per-turn reasoning override. Called
// after the turn completes so the next turn is unaffected. Thread-safe.
func (l *AgentLoop) ClearReasoningOverride() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reasoningOverride = nil
}

// SetReasoningForNextTurn records a dispatcher-suggested effort tier
// (e.g. "xhigh" for IntentPlan). Applied on the next reasoning cycle
// subject to the agent's min/max bounds when AllowSelfModulation is true.
// No-op when AllowSelfModulation is false. Nil-guarded and thread-safe.
func (l *AgentLoop) SetReasoningForNextTurn(effort string) {
	if l == nil || effort == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.agentReasoning != nil && !l.agentReasoning.AllowSelfModulation {
		return
	}
	clamped := effort
	if l.agentReasoning != nil {
		if l.agentReasoning.MinEffort != "" && reasoningEffortLess(clamped, l.agentReasoning.MinEffort) {
			clamped = l.agentReasoning.MinEffort
		}
		if l.agentReasoning.MaxEffort != "" && reasoningEffortLess(l.agentReasoning.MaxEffort, clamped) {
			clamped = l.agentReasoning.MaxEffort
		}
	}
	l.reasoningForNextTurn = clamped
}

// CurrentReasoningEffort returns the effective reasoning effort tier for
// the next turn, walking the precedence chain: per-turn override →
// dispatcher-suggested next-turn effort → agent-configured default.
// Returns ReasoningMedium when no agent config is set.
func (l *AgentLoop) CurrentReasoningEffort() string {
	if l == nil {
		return llm.ReasoningMedium
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.reasoningOverride != nil && l.reasoningOverride.Effort != "" {
		return l.reasoningOverride.Effort
	}
	if l.reasoningForNextTurn != "" {
		return l.reasoningForNextTurn
	}
	if l.agentReasoning != nil && l.agentReasoning.Effort != "" {
		return l.agentReasoning.Effort
	}
	return llm.ReasoningMedium
}

// reasoningEffortRank maps effort tier names to an ordinal for clamp
// comparisons. Unknown tiers sort highest.
var reasoningEffortRank = map[string]int{
	"none":   0,
	"low":    1,
	"medium": 2,
	"high":   3,
	"xhigh":  4,
	"max":    5,
}

// reasoningEffortLess returns true if a ranks strictly below b.
func reasoningEffortLess(a, b string) bool {
	ra, oka := reasoningEffortRank[a]
	rb, okb := reasoningEffortRank[b]
	if !oka {
		ra = 99
	}
	if !okb {
		rb = 99
	}
	return ra < rb
}

// WithTaskCollector sets the task collector for metrics recording.
func WithTaskCollector(tc *metrics.TaskCollector) LoopOption {
	return func(l *AgentLoop) {
		if tc != nil {
			l.taskCollector = tc
		}
	}
}

// SetTaskCollector sets the task collector after agent loop creation.
// This is used when the task collector depends on a metrics store
// created after the agent loop (e.g. in daemon wiring).
func (l *AgentLoop) SetTaskCollector(tc *metrics.TaskCollector) {
	if tc != nil {
		l.taskCollector = tc
	}
}

// WithResponseAnalyzer sets the response analyzer for quality metrics.
func WithResponseAnalyzer(ra *metrics.ResponseAnalyzer) LoopOption {
	return func(l *AgentLoop) {
		if ra != nil {
			l.responseAnalyzer = ra
		}
	}
}

// SetResponseAnalyzer sets the response analyzer after agent loop creation.
// This is used when the metrics store (from which the analyzer is created)
// is created after the agent loop.
func (l *AgentLoop) SetResponseAnalyzer(ra *metrics.ResponseAnalyzer) {
	if ra != nil {
		l.responseAnalyzer = ra
	}
}

// SetRetryMetrics sets the retry metrics collector after agent loop creation.
// It also propagates the collector to the executor if one is already attached.
// Nil-guarded per CLAUDE.md setter convention.
func (l *AgentLoop) SetRetryMetrics(m *RetryMetrics) {
	if m == nil {
		return
	}
	l.retryMetrics = m
	if l.executor != nil {
		l.executor.SetRetryMetrics(m)
	}
}

// RetryMetricsSnapshot returns a point-in-time copy of retry metrics.
// Returns an empty snapshot if no collector is wired.
func (l *AgentLoop) RetryMetricsSnapshot() RetryMetricsSnapshot {
	if l.retryMetrics == nil {
		return RetryMetricsSnapshot{}
	}
	return l.retryMetrics.Snapshot()
}

// WithCompressionPipeline sets the compression pipeline for prompt compression.
// This enables CCR-based compression of tool results and messages.
func WithCompressionPipeline(pipeline *compress.Pipeline) LoopOption {
	return func(l *AgentLoop) {
		if pipeline != nil {
			l.compressionPipeline = pipeline
		}
	}
}

// WithAgentReasoning wires per-agent reasoning config from AGENT.md
// frontmatter into the loop (spec §4.4 middle layer).
func WithAgentReasoning(rc *llm.AgentReasoningConfig) LoopOption {
	return func(l *AgentLoop) {
		if rc != nil {
			l.agentReasoning = rc
		}
	}
}

// WithUploadStore sets the upload store for resolving image file references.
func WithUploadStore(store llm.UploadStore) LoopOption {
	return func(l *AgentLoop) {
		if store != nil {
			l.uploadStore = store
		}
	}
}

// WithFileWatcher sets the file watcher hook for filesystem-level hooks.
func WithFileWatcher(fw *FileWatcherHook) LoopOption {
	return func(l *AgentLoop) {
		if fw != nil {
			l.fileWatcher = fw
		}
	}
}

// WithSessionRefresher sets the session refresher for periodic title updates.
func WithSessionRefresher(r *session.SessionRefresher) LoopOption {
	return func(l *AgentLoop) {
		if r != nil {
			l.sessionRefresher = r
		}
	}
}

// WithContextInjectorFunc sets the context injector for system prompt enrichment.
func WithContextInjectorFunc(injector *ContextInjector) LoopOption {
	return func(l *AgentLoop) {
		if injector != nil {
			l.contextInjector = injector
		}
	}
}

// WithHTTPHooks sets the hook batch executor for outbound HTTP notifications.
func WithHTTPHooks(executor *HookBatchExecutor) LoopOption {
	return func(l *AgentLoop) {
		if executor != nil {
			l.httpHooks = executor
		}
	}
}

// SetCompressionPipeline sets the compression pipeline after agent loop creation.
// This is used when the compression pipeline depends on components created
// after the agent loop (e.g. in daemon wiring).
func (l *AgentLoop) SetCompressionPipeline(pipeline *compress.Pipeline) {
	if pipeline != nil {
		l.compressionPipeline = pipeline
		l.config.ProactiveCompression = true
	}
}

// CompressionPipeline returns the compression pipeline, or nil if not set.
func (l *AgentLoop) CompressionPipeline() *compress.Pipeline {
	if l == nil {
		return nil
	}
	return l.compressionPipeline
}
