package agent

import "github.com/bhodgens/meept/internal/llm"

// GetConversation returns a conversation by ID.
func (l *AgentLoop) GetConversation(id string) *Conversation {
	return l.conversations.GetIfExists(id)
}

// SessionConversation returns the conversation for the given session/conversation
// ID, creating it on first access (ConversationStore.Get auto-vivifies: a miss
// allocates a new Conversation, inserts it into the LRU cache, and returns it,
// so the result is never nil for a non-nil receiver). Unlike GetConversation,
// which only reads existing entries, this is safe to use when the session
// conversation may not exist yet — e.g. recording a task-path exchange into
// the session conversation before any direct-path turn has run. Successive
// calls with the same ID return the same *Conversation (cache identity).
func (l *AgentLoop) SessionConversation(id string) *Conversation {
	return l.conversations.Get(id)
}

// SeedChildConversation stamps a DSH-1 fork child's seed messages onto the
// child agent's conversation (auto-vivified — a fork child's loop may never
// have run a turn, so the fresh conversation becomes its inherited history)
// BEFORE the child's first RunOnce. Bound onto DelegateManager.SetForkSeedWriter
// by the daemon/registry wiring. No-op on an empty seed or a nil receiver.
func (r *AgentRegistry) SeedChildConversation(agentID, conversationID string, seed []llm.ChatMessage) {
	if r == nil || len(seed) == 0 || agentID == "" || conversationID == "" {
		return
	}
	loop, err := r.Get(agentID)
	if err != nil {
		r.logger.Warn("delegate fork seed: child loop unavailable; seed dropped",
			"agent_id", agentID, "error", err)
		return
	}
	conv := loop.SessionConversation(conversationID)
	if conv == nil {
		return
	}
	conv.RestoreFromMessages(seed)
}

// ForkSeedWriter returns the registry's conversation-seed adapter for
// DelegateManager.SetForkSeedWriter binding at daemon wiring.
func (r *AgentRegistry) ForkSeedWriter() func(agentID, conversationID string, seed []llm.ChatMessage) {
	return r.seedChildConversation
}

// ClearConversation removes a conversation. Nil-safe on the store (bughunt
// 2026-11-07 agent-fixes F-A: ChatHandler.ClearConversation now routes here
// instead of touching l.conversations directly, so the exposure-plan prune
// below dies with every real /reset, not only test callers).
func (l *AgentLoop) ClearConversation(id string) {
	if l == nil {
		return
	}
	if l.conversations != nil {
		l.conversations.Delete(id)
	}
	// bughunt agent-core F-4: the episode's exposure plan dies with the
	// conversation. Without this the map grows per conversationID for the
	// loop's whole life (active slice + two name sets per entry) and a
	// recycled conversationID would silently resume a frozen episode
	// instead of starting fresh (design §2.2: a new conversation is a new
	// episode).
	l.exposureMu.Lock()
	delete(l.exposurePlans, id)
	l.exposureMu.Unlock()
}

// SetConfig updates the agent configuration.
func (l *AgentLoop) SetConfig(config AgentConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config = config
}

// GetConfig returns the current configuration.
func (l *AgentLoop) GetConfig() AgentConfig {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.config
}
