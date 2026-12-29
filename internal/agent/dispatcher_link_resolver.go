package agent

import "context"

// conversationResolver maps a conversation-scoped identifier to its canonical
// session id (session-fidelity leaf 05/03, C-E3). The daemon wires an adapter
// over the session store; internal/agent never reaches into the session store
// for this mapping.
type conversationResolver interface {
	SessionIDForConversation(ctx context.Context, convID string) (string, error)
}

// SetConversationResolver wires the conversation-id -> canonical-session-id
// resolver createTask consults before persisting a session_tasks link. Nil is
// a no-op; without a resolver ids are stored as given (legacy behavior).
func (d *Dispatcher) SetConversationResolver(r conversationResolver) {
	if r != nil {
		d.conversationResolver = r
	}
}

// canonicalSessionLinkID resolves id through the wired resolver. Unresolved
// ids (empty, error, or no mapping) are returned unchanged: the link is
// stored as given, never dropped (C-E3).
func (d *Dispatcher) canonicalSessionLinkID(ctx context.Context, id string) string {
	if id == "" || d.conversationResolver == nil {
		return id
	}
	resolved, err := d.conversationResolver.SessionIDForConversation(ctx, id)
	if err != nil {
		if d.logger != nil {
			d.logger.Warn("Conversation resolver failed; linking task under the given id",
				"conversation", id, "error", err)
		}
		return id
	}
	if resolved == "" {
		return id
	}
	return resolved
}
