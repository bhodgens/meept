package agent

// QueuePersister tests (issue #189 / A2-9 revision).
//
// The write-behind path (EnqueueAsync buffer, flush timer, Flush,
// LoadPending, ClearPending) was DELETED as zero-caller dead code — see
// the header comment in queue_persister.go. Its pins went with it. What
// remains pins the live surface: schema init, PersistSync (the only
// production write path), the commit-before-event contract, conversation
// isolation, the nil-bus guard, and Stop idempotency at the
// QueuePersisterOps seam.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	_ "github.com/mattn/go-sqlite3"
)

// newTestDB creates an in-memory SQLite database for testing.
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	// :memory: is per-connection; pin the pool so the schema the
	// persister initializes is visible to every later query.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

// newTestDBFile creates a file-based SQLite database with WAL mode for
// tests that need concurrent access.
func newTestDBFile(t *testing.T) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		os.Remove(dbPath)
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	})
	return db
}

// persistedRowCount reads the queued_followups row count for a message id
// straight from the DB (the LoadPending helper is gone with the dead
// async path; production reads the table directly via queue_recovery.go).
func persistedRowCount(t *testing.T, db *sql.DB, messageID string) int {
	t.Helper()
	var n int
	err := db.QueryRow(`SELECT count(*) FROM queued_followups WHERE message_id = ?`, messageID).Scan(&n)
	if err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	return n
}

func newTestPersister(t *testing.T, conversationID string) *QueuePersister {
	t.Helper()
	db := newTestDB(t)
	p, err := NewQueuePersister(db, conversationID, slog.Default())
	if err != nil {
		t.Fatalf("NewQueuePersister failed: %v", err)
	}
	t.Cleanup(func() { p.Stop() })
	return p
}

func TestQueuePersister_New(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	p, err := NewQueuePersister(db, "conv-123", nil)
	if err != nil {
		t.Fatalf("NewQueuePersister failed: %v", err)
	}
	defer p.Stop()

	if p == nil {
		t.Fatal("NewQueuePersister returned nil")
	}
	if p.conversationID != "conv-123" {
		t.Errorf("conversationID = %q, want %q", p.conversationID, "conv-123")
	}

	// Verify schema was created by checking the table exists.
	var name string
	err = db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='queued_followups'").Scan(&name)
	if err != nil {
		t.Fatalf("queued_followups table not found: %v", err)
	}

	// Verify index was created.
	err = db.QueryRow("SELECT name FROM sqlite_master WHERE type='index' AND name='idx_queued_followups_conversation'").Scan(&name)
	if err != nil {
		t.Fatalf("index idx_queued_followups_conversation not found: %v", err)
	}
}

func TestQueuePersister_NewWithNilLogger(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	p, err := NewQueuePersister(db, "conv-nil", nil)
	if err != nil {
		t.Fatalf("NewQueuePersister with nil logger failed: %v", err)
	}
	defer p.Stop()

	if p.logger == nil {
		t.Error("logger should default to slog.Default() when nil is passed")
	}
}

func TestQueuePersister_PersistSync(t *testing.T) {
	t.Parallel()

	p := newTestPersister(t, "conv-abc")

	msg := QueuedMessage{
		ID:        "msg-1",
		Content:   "hello world",
		QueueType: QueueTypeFollowUp,
		Timestamp: time.Now().UTC(),
		Source:    "user",
	}

	if err := p.PersistSync(msg); err != nil {
		t.Fatalf("PersistSync failed: %v", err)
	}

	// Verify the message is in the database.
	var gotID, gotContent, gotQueueType, gotSource string
	err := p.db.QueryRow(`SELECT message_id, content, queue_type, source FROM queued_followups WHERE conversation_id = 'conv-abc'`).
		Scan(&gotID, &gotContent, &gotQueueType, &gotSource)
	if err != nil {
		t.Fatalf("row not found after PersistSync: %v", err)
	}
	if gotID != "msg-1" {
		t.Errorf("ID = %q, want %q", gotID, "msg-1")
	}
	if gotContent != "hello world" {
		t.Errorf("Content = %q, want %q", gotContent, "hello world")
	}
	if gotQueueType != string(QueueTypeFollowUp) {
		t.Errorf("QueueType = %q, want %q", gotQueueType, QueueTypeFollowUp)
	}
	if gotSource != "user" {
		t.Errorf("Source = %q, want %q", gotSource, "user")
	}
}

func TestQueuePersister_PersistSync_Upsert(t *testing.T) {
	t.Parallel()

	p := newTestPersister(t, "conv-upsert")

	msg := QueuedMessage{
		ID:        "msg-dup",
		Content:   "original",
		QueueType: QueueTypeFollowUp,
		Timestamp: time.Now().UTC(),
		Source:    "user",
	}

	if err := p.PersistSync(msg); err != nil {
		t.Fatalf("first PersistSync failed: %v", err)
	}

	// Same ID, different content (INSERT OR REPLACE).
	msg.Content = "updated"
	if err := p.PersistSync(msg); err != nil {
		t.Fatalf("second PersistSync failed: %v", err)
	}

	var count int
	var content string
	if err := p.db.QueryRow(`SELECT count(*), max(content) FROM queued_followups WHERE message_id = 'msg-dup'`).Scan(&count, &content); err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 row after upsert, got %d", count)
	}
	if content != "updated" {
		t.Errorf("Content = %q, want %q (should be updated)", content, "updated")
	}
}

func TestQueuePersister_PersistSync_ConversationIsolation(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)

	p1, err := NewQueuePersister(db, "conv-1", nil)
	if err != nil {
		t.Fatalf("NewQueuePersister conv-1 failed: %v", err)
	}
	defer p1.Stop()

	p2, err := NewQueuePersister(db, "conv-2", nil)
	if err != nil {
		t.Fatalf("NewQueuePersister conv-2 failed: %v", err)
	}
	defer p2.Stop()

	msg1 := QueuedMessage{ID: "m1", Content: "a", QueueType: QueueTypeFollowUp, Timestamp: time.Now().UTC(), Source: "user"}
	msg2 := QueuedMessage{ID: "m2", Content: "b", QueueType: QueueTypeFollowUp, Timestamp: time.Now().UTC(), Source: "user"}

	if err := p1.PersistSync(msg1); err != nil {
		t.Fatalf("p1 PersistSync failed: %v", err)
	}
	if err := p2.PersistSync(msg2); err != nil {
		t.Fatalf("p2 PersistSync failed: %v", err)
	}

	if persistedRowCount(t, db, "m1") != 1 || persistedRowCount(t, db, "m2") != 1 {
		t.Fatal("both conversations should own their rows")
	}
	var convOfM1 string
	if err := db.QueryRow(`SELECT conversation_id FROM queued_followups WHERE message_id = 'm1'`).Scan(&convOfM1); err != nil {
		t.Fatalf("query: %v", err)
	}
	if convOfM1 != "conv-1" {
		t.Errorf("m1 conversation_id = %q, want conv-1", convOfM1)
	}
}

func TestQueuePersister_Stop_Idempotent(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	p, err := NewQueuePersister(db, "conv-stop-idem", slog.Default())
	if err != nil {
		t.Fatalf("NewQueuePersister failed: %v", err)
	}

	// Multiple stops should not panic (MessageQueue.Close and the loop
	// defer can both reach Stop on the same persister).
	p.Stop()
	p.Stop()
	p.Stop()
}

func TestQueuePersister_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	// Use a file-based DB with WAL mode for concurrent access.
	db := newTestDBFile(t)
	p, err := NewQueuePersister(db, "conv-concurrent", slog.Default())
	if err != nil {
		t.Fatalf("NewQueuePersister failed: %v", err)
	}
	defer p.Stop()

	var wg sync.WaitGroup
	const writers = 10
	const messagesPerWriter = 20
	var errCount atomic.Int64

	// Concurrent PersistSync calls.
	for w := range writers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range messagesPerWriter {
				msg := QueuedMessage{
					ID:        fmt.Sprintf("cw-%d-%d", workerID, i),
					Content:   "concurrent msg",
					QueueType: QueueTypeFollowUp,
					Timestamp: time.Now().UTC(),
					Source:    "worker",
				}
				if err := p.PersistSync(msg); err != nil {
					errCount.Add(1)
				}
			}
		}(w)
	}

	// Concurrent reads via the production read shape (raw SELECT — the
	// boot-recovery path queries the table directly).
	for range 5 {
		wg.Go(func() {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM queued_followups`).Scan(&n); err != nil {
				errCount.Add(1)
			}
		})
	}

	wg.Wait()

	if errs := errCount.Load(); errs > 0 {
		t.Errorf("concurrent operations had %d errors", errs)
	}

	var total int
	if err := db.QueryRow(`SELECT count(*) FROM queued_followups`).Scan(&total); err != nil {
		t.Fatalf("count: %v", err)
	}
	expectedCount := writers * messagesPerWriter
	if total != expectedCount {
		t.Errorf("expected %d total messages, got %d", expectedCount, total)
	}
}

func TestQueuePersister_WithBus(t *testing.T) {
	t.Parallel()

	p := newTestPersister(t, "conv-bus")

	// WithBus should set the bus field without panicking.
	// We pass nil bus to verify no nil-pointer dereference on publish.
	p.WithBus(nil)

	msg := QueuedMessage{ID: "bus-1", Content: "bus test", QueueType: QueueTypeFollowUp, Timestamp: time.Now().UTC(), Source: "user"}
	if err := p.PersistSync(msg); err != nil {
		t.Fatalf("PersistSync with nil bus failed: %v", err)
	}

	// Should succeed silently (publishPersistedEvent checks for nil bus).
	if persistedRowCount(t, p.db, "bus-1") != 1 {
		t.Errorf("expected 1 message, got 0")
	}
}

func TestQueuePersister_FailedWritePublishesNoEvent(t *testing.T) {
	t.Parallel()

	b := newTestBus()
	defer b.Close()
	sub := b.Subscribe("qp-fail", bus.EventQueuePersisted)
	defer b.Unsubscribe(sub)

	// Closed DB: every write fails, so no persisted event may fire. This
	// is the A2-9 commit-before-event contract on the surviving sync path.
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	p, err := NewQueuePersister(db, "conv-fail", slog.Default())
	if err != nil {
		t.Fatalf("NewQueuePersister: %v", err)
	}
	db.Close()

	if err := p.PersistSync(QueuedMessage{ID: "fail-1", Content: "x", QueueType: QueueTypeFollowUp, Timestamp: time.Now().UTC(), Source: "user"}); err == nil {
		t.Fatal("PersistSync on closed DB should error")
	}
	select {
	case msg := <-sub.Channel:
		t.Fatalf("failed PersistSync published an event: %v", msg)
	case <-time.After(100 * time.Millisecond):
	}

	// And the success case: row lands, event carries the payload.
	db2 := newTestDB(t)
	p2, err := NewQueuePersister(db2, "conv-fail", slog.Default())
	if err != nil {
		t.Fatalf("NewQueuePersister p2: %v", err)
	}
	defer p2.Stop()
	p2.WithBus(b)
	if err := p2.PersistSync(QueuedMessage{ID: "ok-1", Content: "y", QueueType: QueueTypeFollowUp, Timestamp: time.Now().UTC(), Source: "user"}); err != nil {
		t.Fatalf("PersistSync p2: %v", err)
	}
	select {
	case msg, ok := <-sub.Channel:
		if !ok {
			t.Fatal("channel closed")
		}
		var payload QueueEventPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.MessageID != "ok-1" {
			t.Errorf("event message_id = %q, want ok-1", payload.MessageID)
		}
		if n := persistedRowCount(t, db2, "ok-1"); n != 1 {
			t.Errorf("row visible when event arrived: count=%d, want 1", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("successful PersistSync published no persisted event")
	}
}
