package agent

import (
	"context"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

// scopeOptions returns the loop's current task/session scope as prepended
// ChatOptions. Mirrors chatWithFailoverRaw's prepending (loop.go, task-scope
// block): same fields, same lock, same AUDIT FIX H11 restriction — the
// ACCOUNTING session id comes from the dedicated per-turn field
// (turnAccountingSessionID); currentSessionID is a session-identity field
// and is deliberately NOT consulted. Secondary LLM call sites that bypass
// chatWithFailoverRaw (reflection, RLM analysis, trace synthesis, intent
// analysis, classification, reflection collection, skill state runtime) call
// this so their requests carry the same WithTaskScope option. Returns nil
// when both IDs are empty — downstream clients skip empty scope values, and
// no placeholder IDs are invented.
func (l *AgentLoop) scopeOptions() []llm.ChatOption {
	l.mu.RLock()
	taskID, sessionID := l.currentTaskID, l.turnAccountingSessionID
	agentID := l.agentID
	l.mu.RUnlock()
	if taskID == "" && sessionID == "" {
		return nil
	}
	scope := llm.CallScope{
		TaskID:    taskID,
		SessionID: sessionID,
		GoalID:    l.taskGoalID(taskID),
		AgentID:   agentID,
	}
	return []llm.ChatOption{llm.WithCallScopeOption(scope)}
}

// taskGoalID resolves the owning goal for a task through the wired task
// store (empty when no store, no task, or an unresolved task). Used to
// stamp CallScope.GoalID on agent-originated LLM calls; the client-side
// SetGoalResolver seam remains the fallback.
func (l *AgentLoop) taskGoalID(taskID string) string {
	if taskID == "" {
		return ""
	}
	l.mu.RLock()
	store := l.taskStore
	l.mu.RUnlock()
	if store == nil {
		return ""
	}
	t, err := store.GetByID(taskID)
	if err != nil || t == nil {
		return ""
	}
	return t.GoalID
}

// turnCallScope builds the full CallScope for an LLM dispatch from the
// loop's turn fields merged with any CallScope already on ctx. Context
// scope wins for a canonical (non-conv-*) session id; loop fields fill or
// override task/goal/agent identity. The loop's accounting session id is
// preserved verbatim for wire/budget behavior; this scope is the canonical
// attribution side-channel.
func (l *AgentLoop) turnCallScope(ctx context.Context, taskID, sessionID, goalID, agentID, loopSessionID string) llm.CallScope {
	scope := llm.CallScopeFromContext(ctx)
	if taskID != "" {
		scope.TaskID = taskID
	}
	if goalID != "" {
		scope.GoalID = goalID
	}
	if agentID != "" {
		scope.AgentID = agentID
	}
	switch {
	case scope.SessionID != "" && !strings.HasPrefix(scope.SessionID, "conv-"):
		// keep a caller-supplied canonical session id
	case loopSessionID != "" && !strings.HasPrefix(loopSessionID, "conv-"):
		scope.SessionID = loopSessionID
	case sessionID != "":
		scope.SessionID = sessionID
	case loopSessionID != "":
		scope.SessionID = loopSessionID
	}
	return scope
}

// chatScopeProvider is the seam secondary clients use to obtain the owning
// loop's task/session scope. *AgentLoop satisfies it via scopeOptions.
// Secondary components (ReflectionEngine, RLMAnalyzer, SynthesizeTracesTool,
// IntentAnalyzer, LLMClassifier, ReflectionCollector, SkillStateRuntime)
// hold one optionally: nil means no scope is known — their calls stay
// unchanged, matching the pre-threading behavior instead of inventing IDs.
type chatScopeProvider interface {
	scopeOptions() []llm.ChatOption
}

// prependScope returns caller opts with the provider's scope options
// PREPENDED — scope first in the slice, mirroring chatWithFailoverRaw's
// append order (loop.go task-scope block). A nil provider or nil/empty
// scope leaves the caller opts untouched. Used by every secondary LLM call
// site threaded by leaf 01 of docs/plans/20261016-session-affinity.
func prependScope(provider chatScopeProvider, opts []llm.ChatOption) []llm.ChatOption {
	if provider == nil {
		return opts
	}
	scope := provider.scopeOptions()
	if len(scope) == 0 {
		return opts
	}
	return append(scope, opts...)
}

// --- Per-call scope threading (context seam) ---
//
// Singleton components (ReflectionEngine, RLMAnalyzer,
// SynthesizeTracesTool, ReflectionCollector) are shared across sessions,
// so a wire-once scopeProvider on them is either unwired (dead) or a
// cross-session hazard (the ReflectionCollector race the leaf-01 audit
// found). The per-call alternative: the CALLER — which knows the serving
// session — attaches the captured scope options to the context, and the
// secondary call site prefers them over any wired provider.

type scopeOptionsCtxKey struct{}

// WithScopeOptions attaches caller-captured task/session scope options to
// ctx for secondary LLM call sites (resolveCallScope). Nil/empty opts are
// a no-op passthrough.
func WithScopeOptions(ctx context.Context, opts []llm.ChatOption) context.Context {
	if ctx == nil || len(opts) == 0 {
		return ctx
	}
	return context.WithValue(ctx, scopeOptionsCtxKey{}, opts)
}

// resolveCallScope returns the per-call scope (WithScopeOptions) prepended
// to opts when present, else falls back to the component's wired
// scopeProvider (prependScope). Same ordering contract: scope options
// first.
func resolveCallScope(ctx context.Context, provider chatScopeProvider, opts []llm.ChatOption) []llm.ChatOption {
	if ctx != nil {
		if scoped, ok := ctx.Value(scopeOptionsCtxKey{}).([]llm.ChatOption); ok && len(scoped) > 0 {
			return append(append([]llm.ChatOption(nil), scoped...), opts...)
		}
	}
	return prependScope(provider, opts)
}

// SetScopeProvider wires the owning agent loop so fix-request LLM calls
// carry the loop's current task/session scope (leaf 01
// session-affinity). Nil guard prevents typed-nil panic.
func (re *ReflectionEngine) SetScopeProvider(provider chatScopeProvider) {
	if provider == nil {
		return
	}
	re.scopeProvider = provider
}

// SetPiiMaskHook attaches the session-scoped PII mask lane used for the
// fix-request side send (finding C21). Nil is a no-op (setter nil-guard
// rule): with no hook the raw context passes through byte-identically.
func (re *ReflectionEngine) SetPiiMaskHook(hook *PiiRestoreHook) {
	if re == nil || hook == nil {
		return
	}
	re.piiMask = hook
}

// IdempotencyScopeID returns the scope identity tool-call idempotency
// keys are minted over (issue #298 first slice): the current task id,
// falling back to the per-turn accounting session id (the same pair
// scopeOptions reads). A retried turn (park-resume, requeue, client
// re-submit) re-mints the SAME scope, so the retried identical call
// hits the recorded key and replays instead of re-executing. Empty
// when both are unknown (interactive ad-hoc loop before any task) —
// the key then forms over tool+args alone, which still dedupes exact
// re-submissions within the store's lifetime.
func (l *AgentLoop) IdempotencyScopeID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.currentTaskID != "" {
		return l.currentTaskID
	}
	return l.turnAccountingSessionID
}
