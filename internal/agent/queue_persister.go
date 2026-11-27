package agent

import (
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

const (
	defaultFlushDelay = 5 * time.Second
)

// QueuePersister implements write-behind persistence for follow-up messages.
type QueuePersister struct {
	db             *sql.DB
	bus            *bus.MessageBus
	logger         *slog.Logger
	mu             sync.Mutex
	pending        []QueuedMessage
	flushTimer     *time.Timer
	flushDelay     time.Duration
	conversationID string
	maxPending     int
}

// QueuePersisterConfig holds configuration for QueuePersister.
type QueuePersisterConfig struct {
	FlushDelay time.Duration
	MaxPending int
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

// NewQueuePersister creates a new write-behind persister.
// It initializes the database schema immediately.
func NewQueuePersister(db *sql.DB, conversationID string, logger *slog.Logger) (*QueuePersister, error) {
	if logger == nil {
		logger = slog.Default()
	}

	p := &QueuePersister{
		db:             db,
		logger:         logger,
		flushDelay:     defaultFlushDelay,
		conversationID: conversationID,
		pending:        make([]QueuedMessage, 0),
		maxPending:     DefaultQueuePersisterConfig().MaxPending,
	}

	// A2-9 (bughunt 2026-11-25 gaps, 02-agent-plan.md): the constructor
	// used to arm a 5s flush timer here. Persisters are created per turn
	// (loop.go) and production only calls PersistSync, so every turn armed
	// a timer that fired once into an empty flush before Stop(). The timer
	// is now armed lazily by EnqueueAsync, the only path that buffers.

	// Initialize schema.
	if err := p.initSchema(); err != nil {
		return nil, err
	}

	return p, nil
}

// DefaultQueuePersisterConfig returns defaults.
func DefaultQueuePersisterConfig() QueuePersisterConfig {
	return QueuePersisterConfig{
		FlushDelay: defaultFlushDelay,
		MaxPending: 100,
	}
}

// Flush writes all pending buffered messages to SQLite.
func (p *QueuePersister) Flush() {
	p.mu.Lock()
	if len(p.pending) == 0 {
		p.mu.Unlock()
		return
	}
	pending := p.pending
	p.pending = make([]QueuedMessage, 0)
	p.mu.Unlock()

	p.flushPending(pending)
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

// flushPending writes messages to SQLite in a single transaction, re-enqueuing failures.
// Caller must NOT hold p.mu -- this method acquires and releases the lock internally.
func (p *QueuePersister) flushPending(pending []QueuedMessage) {
	tx, err := p.db.Begin()
	if err != nil {
		p.logger.Warn("queue persister: failed to begin flush transaction", "err", err)
		// Re-enqueue everything
		p.mu.Lock()
		p.pending = append(p.pending, pending...)
		p.resetFlushTimerLocked()
		p.mu.Unlock()
		return
	}

	var failed []QueuedMessage
	// A2-9: the event publish used to fire inside the open transaction, so
	// a later rollback announced EventQueuePersisted for rows that never
	// landed (phantom persist). Publishes now queue up here and go out only
	// after a successful Commit.
	var committed []QueuedMessage
	now := time.Now().UTC().Format(time.RFC3339)
	for _, msg := range pending {
		_, err := tx.Exec(`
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
			p.logger.Warn("queue persister: failed to persist follow-up in batch", "id", msg.ID, "err", err)
			failed = append(failed, msg)
		} else {
			committed = append(committed, msg)
		}
	}

	if err := tx.Commit(); err != nil {
		p.logger.Warn("queue persister: failed to commit flush transaction", "err", err)
		// All messages may or may not have been written; re-enqueue everything
		p.mu.Lock()
		p.pending = append(p.pending, pending...)
		p.resetFlushTimerLocked()
		p.mu.Unlock()
		return
	}

	// Commit succeeded: the rows landed, so announce them now. A failed
	// commit above returns early with zero events published.
	for _, msg := range committed {
		p.publishPersistedEvent(msg)
	}

	// Re-enqueue only the individual failures
	if len(failed) > 0 {
		p.mu.Lock()
		p.pending = append(p.pending, failed...)
		p.resetFlushTimerLocked()
		p.mu.Unlock()
	}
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

	_ = p.bus.Publish(bus.EventQueuePersisted, ev)
}

// resetFlushTimerLocked (re)arms the debounced flush timer. The timer is
// created on first use because NewQueuePersister no longer arms one per
// turn (A2-9: PersistSync is the only live production path, and an armed
// timer per turn only ever fired into an empty flush). Caller holds p.mu.
func (p *QueuePersister) resetFlushTimerLocked() {
	if p.flushTimer == nil {
		p.flushTimer = time.AfterFunc(p.flushDelay, func() {
			p.Flush()
		})
		return
	}
	if !p.flushTimer.Stop() {
		select {
		case <-p.flushTimer.C:
		default:
		}
	}
	p.flushTimer.Reset(p.flushDelay)
}

// Stop halts the flush timer and flushes any remaining pending messages.
// The timer stop runs under p.mu: flushPending and EnqueueAsync arm and
// reset the field under the same lock (A2-9), and reading it unlocked here
// was a data race once the field became lazily created.
func (p *QueuePersister) Stop() {
	p.mu.Lock()
	if p.flushTimer != nil {
		p.flushTimer.Stop()
	}
	p.mu.Unlock()
	p.Flush()
}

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

	p.publishPersistedEvent(msg)
	p.logger.Debug("queue persister: persisted follow-up", "id", msg.ID)
	return nil
}

// LoadPending returns all persisted follow-ups for this conversation.
func (p *QueuePersister) LoadPending() ([]QueuedMessage, error) {
	rows, err := p.db.Query(`
		SELECT message_id, content, queue_type, source, created_at
		FROM queued_followups
		WHERE conversation_id = ?
		ORDER BY created_at ASC
	`, p.conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var messages []QueuedMessage
	for rows.Next() {
		var msg QueuedMessage
		var createdAt string
		if err := rows.Scan(&msg.ID, &msg.Content, (*string)(&msg.QueueType), &msg.Source, &createdAt); err != nil {
			return nil, err
		}
		msg.Timestamp, _ = time.Parse(time.RFC3339, createdAt)
		messages = append(messages, msg)
	}

	return messages, rows.Err()
}

// ClearPending removes all persisted follow-ups for this conversation.
func (p *QueuePersister) ClearPending() error {
	_, err := p.db.Exec(`
		DELETE FROM queued_followups WHERE conversation_id = ?
	`, p.conversationID)
	return err
}

// EnqueueAsync buffers a message for later flushing.
// It starts or resets the flush timer (debounced write-behind).
// If the pending buffer reaches MaxPending, an immediate flush is triggered first.
func (p *QueuePersister) EnqueueAsync(msg QueuedMessage) {
	p.mu.Lock()

	if len(p.pending) >= p.maxPending {
		p.logger.Warn("queue persister: max pending reached, flushing",
			"pending", len(p.pending),
			"max_pending", p.maxPending,
		)
		// Snapshot pending under lock, release for I/O, then re-acquire.
		pending := p.pending
		p.pending = make([]QueuedMessage, 0)
		p.mu.Unlock()

		// Flush without holding the lock (SQLite I/O).
		p.flushPending(pending)

		// Re-acquire the lock to append the new message and reset the timer.
		p.mu.Lock()
	}

	p.pending = append(p.pending, msg)

	// Reset the flush timer (debounce) — must be inside the lock to prevent
	// concurrent manipulation from the timer goroutine in flushPending.
	p.resetFlushTimerLocked()

	p.mu.Unlock()
}

// WithBus attaches a message bus for event publishing on persist.
func (p *QueuePersister) WithBus(b *bus.MessageBus) {
	p.bus = b
}
