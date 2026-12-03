package agent

import (
	"database/sql"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

// QueuePersister implements synchronous SQLite persistence for follow-up
// messages.
//
// A2-9 (bughunt 2026-11-25 gaps, issue #189): this file used to also carry
// a write-behind path — EnqueueAsync buffer, debounced flush timer,
// Flush/flushPending, LoadPending, ClearPending, QueuePersisterConfig.
// None of it had a single non-test caller: production persistence runs
// exclusively through PersistSync (queue.go AddFollowUp/Close), and the
// daemon boot-recovery read side (queue_recovery.go) queries the
// queued_followups table directly rather than through LoadPending/
// ClearPending. The archived steering/followup-queues plan sketched
// EnqueueAsync on the hot path, but the wiring-gap restoration (loop.go
// "This restores the producer for queued_followups") deliberately landed
// sync-only, and no live feature was ever meant to call the buffer. Per
// the deadcode-wiring-triage wire-or-delete rule the dead async path is
// DELETED: the event-in-transaction defect (EventQueuePersisted published
// before tx.Commit, phantom persists on rollback re-enqueue) sat entirely
// on that path and is now structurally impossible — the only publish site
// follows a completed, error-checked INSERT.
type QueuePersister struct {
	db             *sql.DB
	bus            *bus.MessageBus
	logger         *slog.Logger
	conversationID string
}

const queuedFollowupsSchema = `
CREATE TABLE IF NOT EXISTS queued_followups (
    conversation_id TEXT NOT NULL,
    message_id      TEXT PRIMARY KEY,
    content         TEXT NOT NULL,
    queue_type      TEXT NOT NULL,
    source          TEXT NOT NULL,
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME DEFAULT CURRENT_TIMESTAMP
);
`

const createQueuedFollowupsIndex = `
CREATE INDEX IF NOT EXISTS idx_queued_followups_conversation
    ON queued_followups(conversation_id);
`

// NewQueuePersister creates a new persister.
// It initializes the database schema immediately.
func NewQueuePersister(db *sql.DB, conversationID string, logger *slog.Logger) (*QueuePersister, error) {
	if logger == nil {
		logger = slog.Default()
	}

	p := &QueuePersister{
		db:             db,
		logger:         logger,
		conversationID: conversationID,
	}

	// Initialize schema.
	if err := p.initSchema(); err != nil {
		return nil, err
	}

	return p, nil
}

// initSchema creates the necessary tables and indexes.
func (p *QueuePersister) initSchema() error {
	if _, err := p.db.Exec(queuedFollowupsSchema); err != nil {
		return err
	}
	if _, err := p.db.Exec(createQueuedFollowupsIndex); err != nil {
		return err
	}
	return nil
}

// Stop satisfies QueuePersisterOps (MessageQueue.Close calls it). The
// write-behind flush timer it used to halt was deleted with the dead
// async path (A2-9), so this is now an idempotent no-op kept at the seam
// so queue.go and its pins keep their exact posture.
func (p *QueuePersister) Stop() {}

// PersistSync immediately inserts a message into SQLite.
func (p *QueuePersister) PersistSync(msg QueuedMessage) error {
	now := time.Now().UTC().Format(time.RFC3339)

	_, err := p.db.Exec(`
		INSERT OR REPLACE INTO queued_followups
			(conversation_id, message_id, content, queue_type, source, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		p.conversationID,
		msg.ID,
		msg.Content,
		string(msg.QueueType),
		msg.Source,
		now,
		now,
	)

	if err != nil {
		p.logger.Warn("queue persister: failed to persist follow-up", "id", msg.ID, "err", err)
		return err
	}

	// A2-9 event-order contract: the persisted event fires ONLY after the
	// row write succeeded, so a subscriber can always read the row back —
	// the phantom-persist window the old transactional flush left open.
	p.publishPersistedEvent(msg)
	p.logger.Debug("queue persister: persisted follow-up", "id", msg.ID)
	return nil
}

// publishPersistedEvent publishes a bus event when a message is persisted.
func (p *QueuePersister) publishPersistedEvent(msg QueuedMessage) {
	if p.bus == nil {
		return
	}

	payload := QueueEventPayload{
		ConversationID: p.conversationID,
		QueueType:      string(msg.QueueType),
		MessageID:      msg.ID,
		ContentPreview: previewContent(msg.Content),
		Source:         msg.Source,
	}

	ev, err := models.NewBusMessage(models.MessageTypeEvent, "queue", payload)
	if err != nil {
		p.logger.Warn("queue persister: failed to marshal event", "err", err)
		return
	}

	// Publish returns the bus sequence int (not an error); no subscriber
	// is required for this advisory event, so the value is intentionally
	// unused — plain call, no _ = sink (errors hook).
	p.bus.Publish(bus.EventQueuePersisted, ev)
}

// WithBus attaches a message bus for event publishing on persist.
func (p *QueuePersister) WithBus(b *bus.MessageBus) {
	p.bus = b
}
