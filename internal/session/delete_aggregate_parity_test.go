package session

// Pins for delta-audit finding M-4 (2026-12-28 scope A), verified at
// f0ffb751a:
//
//  1. SQLiteStore.Delete removed only the sessions row. session_messages (and
//     its FTS mirrors / tool calls / threads) cascade, but
//     session_message_vectors (vec0, no FK), session_projection_cache,
//     session_message_edges, designation_history and session_turn_leases
//     survived a deleted session forever — while the archive rollover path
//     (archive.deleteAggregateTx) deletes exactly those families. The pin
//     drives the public Delete and requires the two delete paths to agree,
//     with a second session as the positive control (its rows must survive).
//
//  2. The KNN query applied k to the vector table BEFORE the join, so orphan
//     vectors consumed result slots and silently shrank semantic recall. The
//     pin seeds orphan vectors (ids with no message row) closer to the query
//     than any real message and requires the search to still fill its limit
//     with real rows.

import (
	"context"
	"testing"
)

func sideTableCount(t *testing.T, store *SQLiteStore, query string, args ...any) int {
	t.Helper()
	var n int
	if err := store.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

func TestSQLiteDeleteClearsNonCascadingSideTables(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()

	victim, err := store.Create("delete-aggregate-victim")
	if err != nil {
		t.Fatalf("Create(victim): %v", err)
	}
	control, err := store.Create("delete-aggregate-control")
	if err != nil {
		t.Fatalf("Create(control): %v", err)
	}
	if err := store.SaveMessages(victim.ID, []Message{{Role: "user", Content: "victim content"}}); err != nil {
		t.Fatalf("SaveMessages(victim): %v", err)
	}
	if err := store.SaveMessages(control.ID, []Message{{Role: "user", Content: "control content"}}); err != nil {
		t.Fatalf("SaveMessages(control): %v", err)
	}

	// Seed every non-cascading side-table family for BOTH sessions, so the
	// assertion pair proves the delete is targeted (control survives) and not
	// merely "the tables emptied".
	seed := func(sessionID string) {
		t.Helper()
		// session_message_edges is lazily created by the store's write path.
		if err := store.ensureMessageEdgesTable(); err != nil {
			t.Fatalf("ensureMessageEdgesTable: %v", err)
		}
		if _, err := store.db.Exec(
			`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES (?, 'k', 1, 1, 'v')`,
			sessionID); err != nil {
			t.Fatalf("seed projection cache (%s): %v", sessionID, err)
		}
		if _, err := store.db.Exec(
			`INSERT INTO session_message_edges (session_id, from_idx, to_idx) VALUES (?, 0, 1)`,
			sessionID); err != nil {
			t.Fatalf("seed edges (%s): %v", sessionID, err)
		}
		if _, err := store.db.Exec(
			`INSERT INTO designation_history (session_id, from_status, to_status, reason, timestamp) VALUES (?, '', 'active', 'seed', '2026-12-01T00:00:00.000Z')`,
			sessionID); err != nil {
			t.Fatalf("seed designation history (%s): %v", sessionID, err)
		}
		if _, err := store.db.Exec(
			`INSERT INTO session_turn_leases (session_id, kind, holder, acquired_at, expires_at) VALUES (?, 'turn', 'holder', 1, 2)`,
			sessionID); err != nil {
			t.Fatalf("seed lease (%s): %v", sessionID, err)
		}
		if tableExistsProbe(t, store, "session_message_vectors") {
			msgs, err := store.GetMessages(sessionID, 0, 10)
			if err != nil || len(msgs) == 0 {
				t.Fatalf("GetMessages(%s) for vector seed = (%v, %v)", sessionID, msgs, err)
			}
			emb := make([]float32, 768)
			emb[0] = 0.5
			if err := store.StoreEmbedding(ctx, msgs[0].ID, emb); err != nil {
				t.Fatalf("StoreEmbedding(%s): %v", sessionID, err)
			}
		}
	}
	seed(victim.ID)
	seed(control.ID)

	if !store.Delete(victim.ID) {
		t.Fatalf("Delete(%s) = false, want true", victim.ID)
	}

	families := []string{
		`SELECT COUNT(*) FROM session_projection_cache WHERE session_id = ?`,
		`SELECT COUNT(*) FROM session_message_edges WHERE session_id = ?`,
		`SELECT COUNT(*) FROM designation_history WHERE session_id = ?`,
		`SELECT COUNT(*) FROM session_turn_leases WHERE session_id = ?`,
		`SELECT COUNT(*) FROM session_messages WHERE session_id = ?`,
		`SELECT COUNT(*) FROM sessions WHERE id = ?`,
	}
	for _, q := range families {
		if n := sideTableCount(t, store, q, victim.ID); n != 0 {
			t.Errorf("%s left %d victim rows after Delete, want 0", q, n)
		}
		if n := sideTableCount(t, store, q, control.ID); n == 0 {
			t.Errorf("%s has 0 control rows after deleting ANOTHER session — positive control broken", q)
		}
	}
	if tableExistsProbe(t, store, "session_message_vectors") {
		if n := sideTableCount(t, store,
			`SELECT COUNT(*) FROM session_message_vectors WHERE message_id NOT IN (SELECT id FROM session_messages)`); n != 0 {
			t.Errorf("session_message_vectors left %d orphan vectors after Delete, want 0 (rollover deleteAggregateTx clears them)", n)
		}
	}
}

// tableExistsProbe reports whether a side table exists (vec0 may be absent on
// sqlite builds without the extension).
func tableExistsProbe(t *testing.T, store *SQLiteStore, table string) bool {
	t.Helper()
	var name string
	err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
	return err == nil && name == table
}

func TestSearchMessagesSemantic_FiltersOrphansBeforeLimit(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	ctx := context.Background()
	if !tableExistsProbe(t, store, "session_message_vectors") {
		t.Skip("sqlite-vec not available")
	}

	const realCount = 4
	realIDs := make(map[int64]bool, realCount)
	queryEmb := make([]float32, 768)
	queryEmb[0] = 1

	for i := 0; i < realCount; i++ {
		sess, err := store.Create("semantic-orphan-real")
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := store.SaveMessages(sess.ID, []Message{{Role: "user", Content: "real content"}}); err != nil {
			t.Fatalf("SaveMessages: %v", err)
		}
		msgs, err := store.GetMessages(sess.ID, 0, 5)
		if err != nil || len(msgs) != 1 {
			t.Fatalf("GetMessages = (%v, %v)", msgs, err)
		}
		emb := make([]float32, 768)
		// Slightly further than the orphans (distance > 0) so orphans rank first.
		emb[0] = 0.9
		emb[1] = float32(i+1) * 0.01
		if err := store.StoreEmbedding(ctx, msgs[0].ID, emb); err != nil {
			t.Fatalf("StoreEmbedding: %v", err)
		}
		realIDs[msgs[0].ID] = true
	}

	// Orphan vectors: no session_messages row carries these ids (the pre-fix
	// Delete leaked exactly this shape). They are the NEAREST neighbours, so
	// with k == limit they consume every result slot.
	orphanEmb := serializeVec0Embedding(queryEmb)
	for i := 0; i < 8; i++ {
		if _, err := store.db.Exec(
			`INSERT INTO session_message_vectors(message_id, embedding) VALUES (?, ?)`,
			900000+i, orphanEmb); err != nil {
			t.Fatalf("insert orphan vector: %v", err)
		}
	}

	results, err := store.SearchMessagesSemantic(ctx, queryEmb, 3)
	if err != nil {
		t.Fatalf("SearchMessagesSemantic: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("SearchMessagesSemantic(limit=3) returned %d real results, want 3 (orphan vectors consumed the k window)", len(results))
	}
	for _, r := range results {
		if !realIDs[r.MessageID] {
			t.Errorf("result MessageID=%d is not a live message (orphan leaked into results)", r.MessageID)
		}
	}
}
