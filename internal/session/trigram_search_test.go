package session

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// Focused non-gate coverage for the FTS5 trigram index (session-fidelity
// C-G3). The branch gate lives in trigram_gate_test.go behind sf_gate_pending.

func trigramTestNewStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	return store
}

func trigramTestRowIDs(t *testing.T, store *SQLiteStore) []int64 {
	t.Helper()
	rows, err := store.DB().Query("SELECT rowid FROM session_messages_fts_trigram ORDER BY rowid")
	if err != nil {
		t.Fatalf("query trigram rowids: %v", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan trigram rowid: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate trigram rowids: %v", err)
	}
	return ids
}

func TestTrigramSyncFocused(t *testing.T) {
	store := trigramTestNewStore(t)
	defer store.Close()

	sess, err := store.Create("trigram sync")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	const contentA = "identifier sessionMessagesFTS lives here"
	const contentB = "uniquedeletedword hello there"
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: contentA, EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: contentB, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("GetMessages = (%d, %v), want 2, nil", len(msgs), err)
	}
	wantIDs := []int64{msgs[0].ID, msgs[1].ID}

	got := trigramTestRowIDs(t, store)
	if len(got) != 2 || got[0] != wantIDs[0] || got[1] != wantIDs[1] {
		t.Fatalf("trigram rowids = %v, want %v", got, wantIDs)
	}

	const updated = "replacement midword ZZZToken777"
	if _, err := store.DB().Exec("UPDATE session_messages SET content = ? WHERE id = ?", updated, wantIDs[0]); err != nil {
		t.Fatalf("update session_messages: %v", err)
	}
	got = trigramTestRowIDs(t, store)
	if len(got) != 2 || got[0] != wantIDs[0] || got[1] != wantIDs[1] {
		t.Fatalf("trigram rowids after update = %v, want %v (no duplicates)", got, wantIDs)
	}

	if _, err := store.DB().Exec("DELETE FROM session_messages WHERE id = ?", wantIDs[1]); err != nil {
		t.Fatalf("delete session_messages: %v", err)
	}
	got = trigramTestRowIDs(t, store)
	if len(got) != 1 || got[0] != wantIDs[0] {
		t.Fatalf("trigram rowids after delete = %v, want [%d]", got, wantIDs[0])
	}
}

func TestTrigramBackfillFocused(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	sess, err := store.Create("trigram backfill")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	const contentA = "legacy backfillableNeedleAlpha row"
	const contentB = "legacy backfillableNeedleBeta row"
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: contentA, EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: contentB, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("GetMessages = (%d, %v), want 2, nil", len(msgs), err)
	}
	wantIDs := []int64{msgs[0].ID, msgs[1].ID}

	if _, err := store.DB().Exec("DELETE FROM session_messages_fts_trigram"); err != nil {
		t.Fatalf("wipe trigram table: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got := trigramTestRowIDs(t, reopened)
	if len(got) != 2 || got[0] != wantIDs[0] || got[1] != wantIDs[1] {
		t.Fatalf("trigram rowids after reopen = %v, want %v", got, wantIDs)
	}

	hits, err := reopened.SearchMessagesSubstring(context.Background(), "fillableNe", 10, sess.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("substring hits after backfill = %d, want 2", len(hits))
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("close reopened: %v", err)
	}

	again, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen third time: %v", err)
	}
	defer again.Close()
	got = trigramTestRowIDs(t, again)
	if len(got) != 2 || got[0] != wantIDs[0] || got[1] != wantIDs[1] {
		t.Fatalf("trigram rowids after second reopen = %v, want %v (idempotent)", got, wantIDs)
	}
}

func TestTrigramSubstringSearchFocused(t *testing.T) {
	store := trigramTestNewStore(t)
	defer store.Close()
	ctx := context.Background()

	sessA, err := store.Create("trigram search a")
	if err != nil {
		t.Fatalf("Create A: %v", err)
	}
	if err := store.SaveMessages(sessA.ID, []Message{
		{Role: "user", Content: "prefix sessionMessagesFTS suffix", EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: "中文会话保真度测试完成", EntryType: "message", BranchID: "main"},
		{Role: "user", Content: "alpha beta gamma", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages A: %v", err)
	}
	msgsA, err := store.GetMessages(sessA.ID, 0, 10)
	if err != nil || len(msgsA) != 3 {
		t.Fatalf("GetMessages A = (%d, %v), want 3, nil", len(msgsA), err)
	}

	sessB, err := store.Create("trigram search b")
	if err != nil {
		t.Fatalf("Create B: %v", err)
	}
	if err := store.SaveMessages(sessB.ID, []Message{
		{Role: "user", Content: "other sessionMessagesFTS copy", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages B: %v", err)
	}

	hits, err := store.SearchMessagesSubstring(ctx, "ssionMess", 10, sessA.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(mid-word): %v", err)
	}
	if len(hits) != 1 || hits[0].MessageID != msgsA[0].ID || hits[0].SessionID != sessA.ID || hits[0].Role != "user" {
		t.Fatalf("mid-word hits = %+v, want single hit for message %d in %s", hits, msgsA[0].ID, sessA.ID)
	}
	// 2026-12-28 orchestrator arbitration (issue #493 item 2): the original
	// needle "ssageMes" was not a true substring of "sessionMessagesFTS" and
	// only matched via the removed trigram-OR near-match fallback; replaced
	// with "ssionMess" (true substring) above.
	// Regression pin: a near-match query whose trigrams mostly overlap but
	// which is NOT a substring must now return zero hits (no fuzzy fallback).
	if near, err := store.SearchMessagesSubstring(ctx, "ssionMessageFTS", 10, sessA.ID); err != nil {
		t.Fatalf("SearchMessagesSubstring(near-match): %v", err)
	} else if len(near) != 0 {
		t.Errorf("near-match hits = %+v, want 0 (substring-only contract)", near)
	}
	if !strings.Contains(hits[0].Content, "sessionMessagesFTS") {
		t.Errorf("hit content = %q, want sessionMessagesFTS", hits[0].Content)
	}
	if hits[0].Relevance < 0 || hits[0].Relevance > 1 {
		t.Errorf("hit relevance = %v, want normalized 0..1", hits[0].Relevance)
	}

	cjkHits, err := store.SearchMessagesSubstring(ctx, "保真度", 10, sessA.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(CJK): %v", err)
	}
	if len(cjkHits) != 1 || cjkHits[0].MessageID != msgsA[1].ID {
		t.Fatalf("CJK hits = %+v, want single hit for message %d", cjkHits, msgsA[1].ID)
	}

	for _, q := range []string{"ss", "", "zzzzzzz"} {
		got, err := store.SearchMessagesSubstring(ctx, q, 10, sessA.ID)
		if err != nil {
			t.Errorf("SearchMessagesSubstring(%q) err = %v, want nil", q, err)
		}
		if len(got) != 0 {
			t.Errorf("SearchMessagesSubstring(%q) hits = %d, want 0", q, len(got))
		}
	}

	// Empty sessionID searches all sessions.
	all, err := store.SearchMessagesSubstring(ctx, "sessionMessagesFTS", 10, "")
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(global): %v", err)
	}
	if len(all) != 2 {
		t.Errorf("global hits = %d, want 2", len(all))
	}

	sessC, err := store.Create("trigram search c")
	if err != nil {
		t.Fatalf("Create C: %v", err)
	}
	if err := store.SaveMessages(sessC.ID, []Message{
		{Role: "user", Content: "repeatneedletoken one", EntryType: "message", BranchID: "main"},
		{Role: "user", Content: "repeatneedletoken two", EntryType: "message", BranchID: "main"},
		{Role: "user", Content: "repeatneedletoken three", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages C: %v", err)
	}
	limited, err := store.SearchMessagesSubstring(ctx, "needletoke", 2, sessC.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(limit): %v", err)
	}
	if len(limited) != 2 {
		t.Errorf("limit=2 hits = %d, want 2", len(limited))
	}
}
