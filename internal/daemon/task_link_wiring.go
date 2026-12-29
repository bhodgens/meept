package daemon

import (
	"context"
	"log/slog"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

// conversationSessionResolver adapts the session store's conversation-id
// lookup to the dispatcher's conversationResolver seam (session-fidelity leaf
// 05/03, C-E3). Unknown or empty ids report no mapping so the dispatcher
// stores the link as given.
type conversationSessionResolver struct {
	store session.Store
}

func (r conversationSessionResolver) SessionIDForConversation(_ context.Context, convID string) (string, error) {
	if r.store == nil || convID == "" {
		return "", nil
	}
	sess := r.store.GetByConversationID(convID)
	if sess == nil || sess.ID == "" {
		return "", nil
	}
	return sess.ID, nil
}

// migrateTaskSessionLinks rewrites legacy conversation-id-keyed session_tasks
// rows to their canonical session ids at boot (session-fidelity leaf 05/03,
// C-E3). Best-effort: failures are logged and never fail boot.
func migrateTaskSessionLinks(ctx context.Context, store *task.Store, sessions session.Store, logger *slog.Logger) {
	if store == nil || sessions == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	n, err := store.MigrateSessionLinks(ctx, func(legacy string) (string, bool) {
		sess := sessions.GetByConversationID(legacy)
		if sess == nil || sess.ID == "" || sess.ID == legacy {
			return "", false
		}
		return sess.ID, true
	})
	if err != nil {
		logger.Warn("Session task link migration failed", "error", err)
		return
	}
	if n > 0 {
		logger.Info("Session task links normalized", "rows", n)
	}
}
