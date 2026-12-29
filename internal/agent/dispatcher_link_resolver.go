package agent

import (
	"context"
	"sort"

	"github.com/bhodgens/meept/internal/task"
)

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

// tasksForSession returns the tasks linked to sessionID. C-E3 persists new
// session_tasks links under the canonical session row id, while dispatcher
// callers still pass the session conversation id. Resolve through the wired
// conversation resolver before the lookup, and merge legacy conversation-keyed
// rows for stores that have not run the boot migration yet. Rows are returned
// newest-updated first, matching task.Store.GetTasksForSession.
func (d *Dispatcher) tasksForSession(sessionID string) ([]*task.Task, error) {
	if d == nil || d.taskStore == nil || sessionID == "" {
		return nil, nil
	}
	key := d.canonicalSessionLinkID(context.Background(), sessionID)
	tasks, err := d.taskStore.GetTasksForSession(key)
	if err != nil {
		return nil, err
	}
	if key == sessionID {
		return tasks, nil
	}
	legacy, legacyErr := d.taskStore.GetTasksForSession(sessionID)
	if legacyErr != nil || len(legacy) == 0 {
		return tasks, nil
	}
	seen := make(map[string]struct{}, len(tasks))
	for _, t := range tasks {
		if t != nil {
			seen[t.ID] = struct{}{}
		}
	}
	merged := false
	for _, t := range legacy {
		if t == nil {
			continue
		}
		if _, ok := seen[t.ID]; ok {
			continue
		}
		tasks = append(tasks, t)
		merged = true
	}
	if merged {
		sort.SliceStable(tasks, func(i, j int) bool {
			if tasks[i] == nil || tasks[j] == nil {
				return tasks[i] != nil
			}
			return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt)
		})
	}
	return tasks, nil
}
