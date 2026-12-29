package session

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
)

// Focused tests for the #491 open-time backfill markers in
// session_store_meta. The gate tests (TestGateTrigramBackfill,
// TestGateTSBackfillLegacyTimestamps) pin the original backfill behavior;
// these pin marker lifecycle and the steady-state skip/repair split.

func markerTestOpen(t *testing.T, dbPath string) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore(%s): %v", dbPath, err)
	}
	return store
}

func markerTestHas(t *testing.T, store *SQLiteStore, key string) bool {
	t.Helper()
	_, ok, err := store.metaGet(context.Background(), key)
	if err != nil {
		t.Fatalf("metaGet(%q): %v", key, err)
	}
	return ok
}

// TestMigrateBackfillMarkers pins the marker lifecycle: the trigram marker
// is set on first open; the message-timestamp marker is set once a populated
// store has completed a pass; with the timestamp marker present a legacy
// timestamp injected afterwards is NOT rewritten on reopen (the full scan is
// skipped entirely).
func TestMigrateBackfillMarkers(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sessions.db")

	// First open: empty store. Trigram marker is set; the timestamp marker
	// stays absent because the table has no rows yet.
	first := markerTestOpen(t, dbPath)
	if !markerTestHas(t, first, metaKeyBackfillTrigramFTS) {
		t.Fatal("first open did not set trigram backfill marker")
	}
	if markerTestHas(t, first, metaKeyBackfillMessageTS) {
		t.Fatal("first open on an empty store set message timestamp marker; want unset until populated")
	}
	sess := sfLifeCreateSession(t, first, "marker-lifecycle")
	if err := first.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "marker seeded message", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := first.GetMessages(sess.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages = (%d, %v), want 1, nil", len(msgs), err)
	}
	msgID := msgs[0].ID
	// Reopen with the message present: the timestamp pass now sets its marker.
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}
	second := markerTestOpen(t, dbPath)
	if !markerTestHas(t, second, metaKeyBackfillTrigramFTS) {
		t.Fatal("reopen lost trigram backfill marker")
	}
	if !markerTestHas(t, second, metaKeyBackfillMessageTS) {
		t.Fatal("populated reopen did not set message timestamp marker")
	}
	// Seed a legacy-shaped (offset-bearing) timestamp via raw SQL AFTER the
	// marker is set.
	const legacyTS = "2026-01-02T03:04:05+02:00"
	if _, err := second.DB().Exec(`UPDATE session_messages SET timestamp = ? WHERE id = ?`, legacyTS, msgID); err != nil {
		t.Fatalf("seed legacy timestamp: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close second: %v", err)
	}

	// Reopen: marker present => no full backfill => the seeded legacy row
	// must be left untouched.
	third := markerTestOpen(t, dbPath)
	defer third.Close()
	var got string
	if err := third.DB().QueryRow(`SELECT timestamp FROM session_messages WHERE id = ?`, msgID).Scan(&got); err != nil {
		t.Fatalf("read message timestamp: %v", err)
	}
	if got != legacyTS {
		t.Fatalf("legacy timestamp rewritten to %q on reopen despite marker; want untouched %q", got, legacyTS)
	}
}

// TestMigrateTrigramRepairProbe pins the cheap repair probe: with the
// trigram marker already present, wiping the trigram mirror empty still
// triggers a rebuild on the next open (TestGateTrigramBackfill relies on
// this), and a steady-state reopen after the rebuild leaves the marker and
// rows intact.
func TestMigrateTrigramRepairProbe(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store := markerTestOpen(t, dbPath)
	if !markerTestHas(t, store, metaKeyBackfillTrigramFTS) {
		t.Fatal("first open did not set trigram backfill marker")
	}
	sess := sfLifeCreateSession(t, store, "marker-repair")
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "repairneedle alpha", EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: "repairneedle beta", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	ids := sfLifeMessageIDs(t, store, sess.ID)
	if len(ids) != 2 {
		t.Fatalf("message ids = %v, want 2", ids)
	}
	if _, err := store.DB().Exec("DELETE FROM session_messages_fts_trigram"); err != nil {
		t.Fatalf("wipe trigram table: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened := markerTestOpen(t, dbPath)
	if got := sfLifeTrigramRowIDs(t, reopened); !sfLifeInt64sEqual(got, ids) {
		t.Fatalf("trigram rowids after marker-gated repair = %v, want %v", got, ids)
	}
	if !markerTestHas(t, reopened, metaKeyBackfillTrigramFTS) {
		t.Fatal("trigram marker missing after repair reopen")
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("close reopened: %v", err)
	}

	steady := markerTestOpen(t, dbPath)
	defer steady.Close()
	if got := sfLifeTrigramRowIDs(t, steady); !sfLifeInt64sEqual(got, ids) {
		t.Errorf("trigram rowids after steady-state reopen = %v, want %v", got, ids)
	}
}
