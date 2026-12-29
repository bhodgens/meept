package llm

import (
	"context"
	"strings"
)

// CallScope carries per-call attribution (session-fidelity C-D1 / master
// GC6). Every production LLM call should log a canonical session id plus
// task/goal/agent identity where known. A scope travels with context so
// auxiliary callers inherit it without threading options everywhere.
type CallScope struct {
	SessionID string
	TaskID    string
	GoalID    string
	AgentID   string
}

type callScopeCtxKey struct{}

// WithCallScope attaches s to ctx. A nil ctx falls back to
// context.Background so callers never have to nil-check.
func WithCallScope(ctx context.Context, s CallScope) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, callScopeCtxKey{}, s)
}

// CallScopeFromContext returns the CallScope carried by ctx, or the zero
// value when none is attached (nil ctx included).
func CallScopeFromContext(ctx context.Context) CallScope {
	if ctx == nil {
		return CallScope{}
	}
	s, _ := ctx.Value(callScopeCtxKey{}).(CallScope)
	return s
}

// WithCallScopeOption folds a CallScope into explicit chat options. Empty
// fields are no-ops (mirroring WithAgentScope), so a caller can layer the
// option over earlier scope options without erasing them.
func WithCallScopeOption(s CallScope) ChatOption {
	return func(o *chatOptions) {
		if o == nil {
			return
		}
		if s.SessionID != "" {
			o.sessionID = s.SessionID
		}
		if s.TaskID != "" {
			o.taskID = s.TaskID
		}
		if s.GoalID != "" {
			o.goalID = s.GoalID
		}
		if s.AgentID != "" {
			o.agentID = s.AgentID
		}
	}
}

// WithGoalScope sets the goal id for the chat request. Explicit options
// outrank the taskID -> goalID resolver, which outranks context scope.
// applyCallScope fills empty attribution fields on o from a context
// CallScope. Explicit chat options were already applied, so they win
// field-by-field; the full ctx scope is also retained for record-time
// canonical session resolution.
func applyCallScope(ctx context.Context, o *chatOptions) {
	if o == nil {
		return
	}
	s := CallScopeFromContext(ctx)
	o.callScope = s
	if o.sessionID == "" {
		o.sessionID = s.SessionID
	}
	if o.taskID == "" {
		o.taskID = s.TaskID
	}
	if o.goalID == "" {
		o.goalID = s.GoalID
	}
	if o.agentID == "" {
		o.agentID = s.AgentID
	}
}

// goalIDFromChatOpts returns the explicit/context goal id stamped on the
// request, if any.
func goalIDFromChatOpts(o *chatOptions) string {
	if o == nil {
		return ""
	}
	return o.goalID
}

// callScopeSessionFromChatOpts returns the context-derived session id
// retained on the request for record-time canonicalization fallback.
func callScopeSessionFromChatOpts(o *chatOptions) string {
	if o == nil {
		return ""
	}
	return o.callScope.SessionID
}

func isConversationID(id string) bool {
	return strings.HasPrefix(id, "conv-")
}

// setSessionResolver attaches the conversation-id -> session-id resolver
// used to canonicalize attribution before an llm_calls record is written.
// Nil-safe (nil receiver and nil fn ignored, mirroring setGoalResolver).
func (g *goalResolverSeam) setSessionResolver(fn func(conversationID string) string) {
	if g == nil || fn == nil {
		return
	}
	g.sessionResolver.Store(&fn)
}

// resolveSessionID maps a conv-* id to its canonical session-* id through
// the injected resolver, hitting the bounded positive cache first. "" for
// no resolver or an unresolvable/malformed answer.
func (g *goalResolverSeam) resolveSessionID(conversationID string) string {
	if g == nil || conversationID == "" || !isConversationID(conversationID) {
		return ""
	}
	resolverPtr := g.sessionResolver.Load()
	if resolverPtr == nil {
		return ""
	}

	g.sessionCacheMu.Lock()
	if cached := g.sessionCache[conversationID]; cached != "" {
		g.sessionCacheMu.Unlock()
		return cached
	}
	g.sessionCacheMu.Unlock()

	resolved := (*resolverPtr)(conversationID)
	if resolved == "" || isConversationID(resolved) {
		return ""
	}

	g.sessionCacheMu.Lock()
	if g.sessionCache == nil {
		g.sessionCache = make(map[string]string, 16)
	}
	if len(g.sessionCache) >= goalCacheMaxEntries {
		g.sessionCache = make(map[string]string, 16)
	}
	g.sessionCache[conversationID] = resolved
	g.sessionCacheMu.Unlock()
	return resolved
}

// canonicalAttributionSession enforces the C-D1 ledger rule: a recorded
// session id is never a conv-* conversation id. Non-conversation ids pass
// through unchanged; a conv-* id resolves through the injected session
// store callback, falling back to a non-conversation ctx-scope session id,
// and records empty when neither is available.
func (g *goalResolverSeam) canonicalAttributionSession(raw, ctxScopeSession string) string {
	if raw == "" {
		raw = ctxScopeSession
	}
	if raw == "" {
		return ""
	}
	if !isConversationID(raw) {
		return raw
	}
	if resolved := g.resolveSessionID(raw); resolved != "" {
		return resolved
	}
	if ctxScopeSession != "" && !isConversationID(ctxScopeSession) {
		return ctxScopeSession
	}
	return ""
}

// Client.SetSessionResolver attaches the conversation-id -> session-id
// resolver used to canonicalize llm_calls session attribution (C-D1).
// Nil-safe; internal/llm never imports internal/session, so the daemon
// wires a closure over the session store.
func (c *Client) SetSessionResolver(fn func(conversationID string) string) {
	if c == nil {
		return
	}
	c.setSessionResolver(fn)
}

// WithSessionResolver is the ClientOption form of SetSessionResolver.
// AnthropicClient.SetSessionResolver mirrors Client.SetSessionResolver.
func (c *AnthropicClient) SetSessionResolver(fn func(conversationID string) string) {
	if c == nil {
		return
	}
	c.setSessionResolver(fn)
}

// CodexClient.SetSessionResolver mirrors Client.SetSessionResolver.
func (c *CodexClient) SetSessionResolver(fn func(conversationID string) string) {
	if c == nil {
		return
	}
	c.setSessionResolver(fn)
}

// SessionResolverSetter is implemented by LLM clients that accept the
// conversation-id -> session-id canonicalization seam.
type SessionResolverSetter interface {
	SetSessionResolver(fn func(conversationID string) string)
}

// AttachSessionResolver attaches the canonical session resolver to a
// Chatter when the underlying client implements SessionResolverSetter.
// No-op otherwise; nil-safe, mirroring AttachGoalResolver.
func AttachSessionResolver(chatter Chatter, fn func(conversationID string) string) {
	if chatter == nil || fn == nil {
		return
	}
	if sr, ok := chatter.(SessionResolverSetter); ok {
		sr.SetSessionResolver(fn)
	}
}

// ProviderManager.SetSessionResolver fans the canonical session resolver
// out to every managed provider chatter that supports the seam.
func (pm *ProviderManager) SetSessionResolver(fn func(conversationID string) string) {
	if pm == nil || fn == nil {
		return
	}
	pm.mu.RLock()
	providers := append([]*ProviderEntry(nil), pm.providers...)
	pm.mu.RUnlock()
	for _, entry := range providers {
		if entry != nil {
			AttachSessionResolver(entry.Chatter, fn)
		}
	}
}
