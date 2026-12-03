package session

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// seedThreadSession inserts the parent sessions row so session_threads'
// session_id FK holds.
func seedThreadSession(t *testing.T, db *sql.DB, sessionID string) {
	t.Helper()
	_, err := db.Exec(`
		INSERT OR IGNORE INTO sessions (id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids)
		VALUES (?, ?, ?, '2026-03-14T09:26:53.000000000Z', '2026-03-14T09:26:53.000000000Z', '[]', '[]')
	`, sessionID, sessionID, "conv-"+sessionID)
	if err != nil {
		t.Fatalf("seed session %s: %v", sessionID, err)
	}
}

// seedThread injects a session_threads row with RAW timestamp strings so
// pins can control the exact stored width (legacy second-precision vs
// fixed-width).
func seedThread(t *testing.T, db *sql.DB, id, sessionID, createdAt, lastActivity string) {
	t.Helper()
	seedThreadSession(t, db, sessionID)
	_, err := db.Exec(`
		INSERT INTO session_threads (id, session_id, topic_label, conversation_id, created_at, last_activity, summary, is_active)
		VALUES (?, ?, ?, ?, ?, ?, '', 0)
	`, id, sessionID, id, "conv-"+id, createdAt, lastActivity)
	if err != nil {
		t.Fatalf("seed thread %s: %v", id, err)
	}
}

// TestSQLiteThreadStore_RecencySubSecondListOrder is the issue #225 pin:
// two threads touched inside ONE wall second in REVERSE desired order
// must list newest-activity first under ListThreadsBySession. The writer
// must emit fixed-width sub-second stamps so the lexical
// ORDER BY last_activity DESC is chronological, not fetch-order.
func TestSQLiteThreadStore_RecencySubSecondListOrder(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	ctx := context.Background()
	base := time.Date(2026, 3, 14, 9, 26, 53, 0, time.UTC)

	// The session_threads FK needs the parent sessions row; seed it raw.
	seedThreadSession(t, store.db, "sess-threads")

	// Created in this order (early first = fetch order), desired listing
	// order is the REVERSE: late thread must come first.
	early := &Thread{
		ID:             "thread-early",
		SessionID:      "sess-threads",
		TopicLabel:     "early",
		ConversationID: "conv-early",
		CreatedAt:      base,
		LastActivityAt: base.Add(100 * time.Millisecond), // :53.100
		IsActive:       false,
	}
	late := &Thread{
		ID:             "thread-late",
		SessionID:      "sess-threads",
		TopicLabel:     "late",
		ConversationID: "conv-late",
		CreatedAt:      base,
		LastActivityAt: base.Add(700 * time.Millisecond), // :53.700
		IsActive:       false,
	}
	if err := store.CreateThread(ctx, early); err != nil {
		t.Fatalf("create early thread: %v", err)
	}
	if err := store.CreateThread(ctx, late); err != nil {
		t.Fatalf("create late thread: %v", err)
	}

	threads, err := store.ListThreadsBySession(ctx, "sess-threads")
	if err != nil {
		t.Fatalf("list threads: %v", err)
	}
	if len(threads) != 2 {
		t.Fatalf("listed %d threads, want 2", len(threads))
	}
	if threads[0].ID != "thread-late" || threads[1].ID != "thread-early" {
		t.Fatalf("same-second list order = [%s, %s], want [thread-late, thread-early] (recency-desc, not fetch-order)", threads[0].ID, threads[1].ID)
	}

	// Update path too: bump the EARLY thread past the late one; it must
	// now take row 0.
	early.LastActivityAt = base.Add(900 * time.Millisecond) // :53.900
	if err := store.UpdateThread(ctx, early); err != nil {
		t.Fatalf("update early thread: %v", err)
	}
	threads, err = store.ListThreadsBySession(ctx, "sess-threads")
	if err != nil {
		t.Fatalf("re-list threads: %v", err)
	}
	if len(threads) != 2 || threads[0].ID != "thread-early" {
		t.Fatalf("after update list order = %v, want [thread-early, thread-late] (UpdateThread recency bump must reorder)", threadIDs(threads))
	}

	// Stored values must be fixed width (30 chars), not RFC3339-trimmed.
	var raw string
	if err := store.db.QueryRow(`SELECT last_activity FROM session_threads WHERE id = 'thread-early'`).Scan(&raw); err != nil {
		t.Fatalf("read raw last_activity: %v", err)
	}
	if len(raw) != migrate.FixedWidthTimeLen {
		t.Fatalf("stored last_activity %q is %d chars, want %d (fixed-width recency layout)", raw, len(raw), migrate.FixedWidthTimeLen)
	}

	// Parsed reads must preserve sub-second precision (fraction not lost).
	if got := threads[0].LastActivityAt; got.Nanosecond() != 900_000_000 {
		t.Fatalf("parsed LastActivity nanos = %d, want 900000000", got.Nanosecond())
	}
}

// TestSQLiteThreadStore_LegacyPaddingBackfill pins the migration claim for
// session_threads: a legacy second-precision (20-char) row and a new
// fixed-width row in the SAME second must order chronologically after the
// migrate() padding pass — the padded legacy stamp is a strict prefix of
// the fractional one and sorts below it.
func TestSQLiteThreadStore_LegacyPaddingBackfill(t *testing.T) {
	bootstrap, dbPath := testHelper(t)
	bootstrap.Close()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	// Seed legacy rows with RAW second-precision stamps, injected BEFORE
	// the store re-opens and runs migrate().
	seedThread(t, db, "legacy-same-sec", "sess-legacy", "2026-03-14T09:26:53Z", "2026-03-14T09:26:53Z")
	seedThread(t, db, "legacy-earlier", "sess-legacy", "2026-03-14T09:26:52Z", "2026-03-14T09:26:52Z")
	if err := db.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen store (migration): %v", err)
	}
	defer store.Close()

	// The migrate() backfill must have padded the 20-char rows.
	for _, id := range []string{"legacy-same-sec", "legacy-earlier"} {
		var raw string
		if err := store.db.QueryRow(`SELECT last_activity FROM session_threads WHERE id = ?`, id).Scan(&raw); err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if len(raw) != migrate.FixedWidthTimeLen {
			t.Fatalf("legacy row %s not padded by migration: %q (%d chars, want %d)", id, raw, len(raw), migrate.FixedWidthTimeLen)
		}
	}

	// Add a NEW fixed-width thread in the same wall second as
	// legacy-same-sec, with a later fraction. True instant order:
	// new (:53.700) > legacy-same-sec (:53.0) > legacy-earlier (:52).
	ctx := context.Background()
	newer := &Thread{
		ID:             "thread-new-same-sec",
		SessionID:      "sess-legacy",
		TopicLabel:     "new-same-sec",
		ConversationID: "conv-new-same-sec",
		CreatedAt:      time.Date(2026, 3, 14, 9, 26, 53, 700_000_000, time.UTC),
		LastActivityAt: time.Date(2026, 3, 14, 9, 26, 53, 700_000_000, time.UTC),
		IsActive:       false,
	}
	// The parent session row was seeded raw (with legacy-shaped stamps);
	// the CreateThread path here needs the FK satisfied, which the seed
	// already covers — insert the new thread via the store.
	if err := store.CreateThread(ctx, newer); err != nil {
		t.Fatalf("create new thread: %v", err)
	}

	threads, err := store.ListThreadsBySession(ctx, "sess-legacy")
	if err != nil {
		t.Fatalf("list threads: %v", err)
	}
	if got := threadIDs(threads); !equalIDs(got, []string{"thread-new-same-sec", "legacy-same-sec", "legacy-earlier"}) {
		t.Fatalf("cross-format order = %v, want [thread-new-same-sec legacy-same-sec legacy-earlier] (padded legacy same-second row must sort BELOW the fractional row by the prefix rule)", got)
	}

	// Legacy rows must parse correctly on read.
	first := threads[1]
	if want := time.Date(2026, 3, 14, 9, 26, 53, 0, time.UTC); !first.LastActivityAt.Equal(want) {
		t.Fatalf("legacy row parsed LastActivity = %v, want %v", first.LastActivityAt, want)
	}
}

// TestSQLiteThreadStore_LegacySecondPrecisionRowUnpadded documents WHY the
// backfill matters: with the legacy row left raw (no migration), the raw
// "...SSZ" string sorts ABOVE any fractional stamp of the same second, so
// the listing order would be wrong. Kept as a shape-level assertion on the
// string comparison itself (not a store call) so it never depends on the
// backfill.
func TestSQLiteThreadStore_LegacySecondPrecisionRowUnpadded(t *testing.T) {
	// With the legacy row left RAW (no migration), the "...SSZ" string
	// sorts ABOVE any fractional stamp of the same second in Go's string
	// comparison ('Z' 0x5A > digits) — the older row reads as newer, the
	// bug. Padded, it is a strict prefix and sorts below, the fix.
	legacy := "2026-03-14T09:26:53Z"
	newer := "2026-03-14T09:26:53.700000000Z"
	padded := "2026-03-14T09:26:53.000000000Z"
	if !(legacy > newer) {
		t.Fatalf("sanity: raw legacy %q should lexically out-sort %q without padding (the bug)", legacy, newer)
	}
	if !(padded < newer) {
		t.Fatalf("sanity: padded legacy %q should sort below %q (the fix)", padded, newer)
	}
}

func threadIDs(threads []*Thread) []string {
	ids := make([]string, 0, len(threads))
	for _, th := range threads {
		ids = append(ids, th.ID)
	}
	return ids
}

func equalIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
