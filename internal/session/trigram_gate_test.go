package session

// Branch 07 test gate (00T-lifecycle-tests.md): FTS5 trigram substring index
// contract C-G3 / master GC9.
//
// RED intent: session_messages_fts_trigram, its triggers, and
// (*SQLiteStore).SearchMessagesSubstring are planned symbols/objects that do
// not exist yet (compile RED). Assertions encode C-G3 once they land:
//   CREATE VIRTUAL TABLE IF NOT EXISTS session_messages_fts_trigram
//     USING fts5(content, tokenize='trigram');
//   Triggers mirror session_messages INSERT/UPDATE/DELETE (rowid = session_messages.id).
//   Backfill on open for missing rows.
//   SearchMessagesSubstring(ctx, query string, limit int, sessionID string)
//     ([]MessageSearchHit, error) — same hit shape as SearchMessages.

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func sfLifeTrigramRowIDs(t *testing.T, store *SQLiteStore) []int64 {
	t.Helper()
	rows, err := store.DB().Query("SELECT rowid FROM session_messages_fts_trigram ORDER BY rowid")
	if err != nil {
		t.Fatalf("query trigram rowids: %v", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan trigram rowid: %v", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate trigram rowids: %v", err)
	}
	return out
}

func sfLifeTrigramContents(t *testing.T, store *SQLiteStore) []string {
	t.Helper()
	rows, err := store.DB().Query("SELECT content FROM session_messages_fts_trigram ORDER BY rowid")
	if err != nil {
		t.Fatalf("query trigram contents: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			t.Fatalf("scan trigram content: %v", err)
		}
		out = append(out, content)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate trigram contents: %v", err)
	}
	return out
}

func sfLifeMessageIDs(t *testing.T, store *SQLiteStore, sessionID string) []int64 {
	t.Helper()
	rows, err := store.DB().Query("SELECT id FROM session_messages WHERE session_id = ? ORDER BY id", sessionID)
	if err != nil {
		t.Fatalf("query message ids: %v", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan message id: %v", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate message ids: %v", err)
	}
	return out
}

func sfLifeInt64sEqual(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestGateTrigramSync pins the trigram table schema plus INSERT/UPDATE/DELETE
// trigger synchronization with session_messages (rowid = session_messages.id).
func TestGateTrigramSync(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()

	// Table exists and is an FTS5 trigram virtual table.
	var sqlText string
	err := store.DB().QueryRow("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'session_messages_fts_trigram'").Scan(&sqlText)
	if err != nil {
		t.Fatalf("RED: session_messages_fts_trigram table missing (C-G3): %v", err)
	}
	lowerSQL := strings.ToLower(sqlText)
	if !strings.Contains(lowerSQL, "fts5") {
		t.Errorf("session_messages_fts_trigram DDL not fts5: %s", sqlText)
	}
	if !strings.Contains(lowerSQL, "trigram") {
		t.Errorf("session_messages_fts_trigram DDL does not use the trigram tokenizer: %s", sqlText)
	}

	// Three mirror triggers (INSERT / UPDATE / DELETE) reference the table.
	var trigCount int
	if err := store.DB().QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND lower(sql) LIKE '%session_messages_fts_trigram%'").Scan(&trigCount); err != nil {
		t.Fatalf("count trigram triggers: %v", err)
	}
	if trigCount < 3 {
		t.Errorf("trigram sync triggers = %d, want >= 3 (INSERT/UPDATE/DELETE)", trigCount)
	}

	sess := sfLifeCreateSession(t, store, "trigram-sync")
	const content1 = "identifier sessionMessagesFTS lives here"
	const content2 = "uniquedeletedword hello there"
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: content1, EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: content2, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	ids := sfLifeMessageIDs(t, store, sess.ID)
	if len(ids) != 2 {
		t.Fatalf("message ids = %v, want 2 messages", ids)
	}

	// INSERT trigger: rowids equal session_messages.id, contents mirrored.
	if got := sfLifeTrigramRowIDs(t, store); !sfLifeInt64sEqual(got, ids) {
		t.Errorf("trigram rowids after insert = %v, want %v (rowid = session_messages.id)", got, ids)
	}
	contents := sfLifeTrigramContents(t, store)
	if len(contents) != 2 || contents[0] != content1 || contents[1] != content2 {
		t.Errorf("trigram contents after insert = %q, want [%q %q]", contents, content1, content2)
	}

	// UPDATE trigger: content refreshed, no duplicate row.
	const updated = "replacement midword ZZZToken777"
	if _, err := store.DB().Exec("UPDATE session_messages SET content = ? WHERE id = ?", updated, ids[0]); err != nil {
		t.Fatalf("raw UPDATE session_messages: %v", err)
	}
	if got := sfLifeTrigramRowIDs(t, store); !sfLifeInt64sEqual(got, ids) {
		t.Errorf("trigram rowids after update = %v, want %v (no duplicates)", got, ids)
	}
	contents = sfLifeTrigramContents(t, store)
	if len(contents) != 2 || contents[0] != updated || contents[1] != content2 {
		t.Errorf("trigram contents after update = %q, want [%q %q]", contents, updated, content2)
	}

	// DELETE trigger: row removed.
	if _, err := store.DB().Exec("DELETE FROM session_messages WHERE id = ?", ids[1]); err != nil {
		t.Fatalf("raw DELETE session_messages: %v", err)
	}
	if got := sfLifeTrigramRowIDs(t, store); !sfLifeInt64sEqual(got, []int64{ids[0]}) {
		t.Errorf("trigram rowids after delete = %v, want %v", got, []int64{ids[0]})
	}
	contents = sfLifeTrigramContents(t, store)
	if len(contents) != 1 || contents[0] != updated {
		t.Errorf("trigram contents after delete = %q, want [%q]", contents, updated)
	}
}

// TestGateTrigramBackfill pins the open-time backfill for rows that predate
// the trigram triggers, and idempotency across re-opens.
func TestGateTrigramBackfill(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	sess := sfLifeCreateSession(t, store, "trigram-backfill")
	const contentA = "legacy backfillableNeedleAlpha row"
	const contentB = "legacy backfillableNeedleBeta row"
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: contentA, EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: contentB, EntryType: "message", BranchID: "main"},
	}); err != nil {
		store.Close()
		t.Fatalf("SaveMessages: %v", err)
	}
	ids := sfLifeMessageIDs(t, store, sess.ID)
	if len(ids) != 2 {
		store.Close()
		t.Fatalf("message ids = %v, want 2 messages", ids)
	}

	// Simulate rows that predate the trigram index: wipe the mirror while
	// leaving session_messages intact, then close.
	if _, err := store.DB().Exec("DELETE FROM session_messages_fts_trigram"); err != nil {
		store.Close()
		t.Fatalf("wipe trigram table: %v", err)
	}
	if got := sfLifeTrigramRowIDs(t, store); len(got) != 0 {
		store.Close()
		t.Fatalf("trigram rows after wipe = %v, want 0", got)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	// Re-open: migrate() backfills the missing trigram rows.
	reopened := sfLifeNewStoreAt(t, dbPath)
	if got := sfLifeTrigramRowIDs(t, reopened); !sfLifeInt64sEqual(got, ids) {
		t.Fatalf("trigram rowids after reopen backfill = %v, want %v", got, ids)
	}
	contents := sfLifeTrigramContents(t, reopened)
	if len(contents) != 2 || contents[0] != contentA || contents[1] != contentB {
		t.Errorf("trigram contents after backfill = %q, want [%q %q]", contents, contentA, contentB)
	}
	hits, err := reopened.SearchMessagesSubstring(context.Background(), "fillableNe", 10, sess.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring after backfill: %v", err)
	}
	if len(hits) != 2 {
		t.Errorf("substring hits after backfill = %d, want 2", len(hits))
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("close reopened store: %v", err)
	}

	// Third open: backfill is idempotent — no duplicate rows.
	again := sfLifeNewStoreAt(t, dbPath)
	defer again.Close()
	if got := sfLifeTrigramRowIDs(t, again); !sfLifeInt64sEqual(got, ids) {
		t.Errorf("trigram rowids after second reopen = %v, want %v (backfill not idempotent)", got, ids)
	}
}

// TestGateTrigramSubstringSearch pins mid-word/CJK substring matching through
// SearchMessagesSubstring, the session filter, limit handling and short-query
// safety.
func TestGateTrigramSubstringSearch(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()

	sessA := sfLifeCreateSession(t, store, "trigram-search-a")
	if err := store.SaveMessages(sessA.ID, []Message{
		{Role: "user", Content: "prefix sessionMessagesFTS suffix", EntryType: "message", BranchID: "main"},
		{Role: "assistant", Content: "中文会话保真度测试完成", EntryType: "message", BranchID: "main"},
		{Role: "user", Content: "alpha beta gamma", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages(sessA): %v", err)
	}
	msgsA, err := store.GetMessages(sessA.ID, 0, 10)
	if err != nil || len(msgsA) != 3 {
		t.Fatalf("GetMessages(sessA) = (%d msgs, %v), want 3, nil", len(msgsA), err)
	}

	sessB := sfLifeCreateSession(t, store, "trigram-search-b")
	if err := store.SaveMessages(sessB.ID, []Message{
		{Role: "user", Content: "other sessionMessagesFTS copy", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages(sessB): %v", err)
	}

	// Mid-word ASCII identifier substring, scoped to sessA.
	// 2026-12-28 orchestrator arbitration (issue #493 item 2): the original
	// fixture needle "ssageMes" is NOT a substring of "sessionMessagesFTS"
	// (it skips the 'i' in "session"); this assertion only passed because
	// the trigram-OR fuzzy fallback was live. The needle is now a true
	// substring with the same hit count and message/session/role ids.
	hits, err := store.SearchMessagesSubstring(ctx, "ssionMess", 10, sessA.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(ssionMess): %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("SearchMessagesSubstring(ssionMess) hits = %d, want 1 (scoped to sessA)", len(hits))
	}
	h := hits[0]
	if h.MessageID != msgsA[0].ID {
		t.Errorf("hit MessageID = %d, want %d", h.MessageID, msgsA[0].ID)
	}
	if h.SessionID != sessA.ID {
		t.Errorf("hit SessionID = %q, want %q", h.SessionID, sessA.ID)
	}
	if h.Role != "user" {
		t.Errorf("hit Role = %q, want user", h.Role)
	}
	if !strings.Contains(h.Content, "sessionMessagesFTS") {
		t.Errorf("hit Content = %q, want content containing sessionMessagesFTS", h.Content)
	}
	if h.Relevance < 0 || h.Relevance > 1 {
		t.Errorf("hit Relevance = %v, want normalized 0..1", h.Relevance)
	}

	// CJK substring (3 runes).
	cjkHits, err := store.SearchMessagesSubstring(ctx, "保真度", 10, sessA.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(CJK): %v", err)
	}
	if len(cjkHits) != 1 {
		t.Fatalf("SearchMessagesSubstring(CJK) hits = %d, want 1", len(cjkHits))
	}
	if cjkHits[0].MessageID != msgsA[1].ID {
		t.Errorf("CJK hit MessageID = %d, want %d", cjkHits[0].MessageID, msgsA[1].ID)
	}

	// Short (<3 char) query: no error, no hits (trigram behaves empty).
	if short, err := store.SearchMessagesSubstring(ctx, "ss", 10, sessA.ID); err != nil {
		t.Errorf("SearchMessagesSubstring(short) err = %v, want nil", err)
	} else if len(short) != 0 {
		t.Errorf("SearchMessagesSubstring(short) hits = %d, want 0", len(short))
	}

	// Empty query: no error, no hits.
	if empty, err := store.SearchMessagesSubstring(ctx, "", 10, sessA.ID); err != nil {
		t.Errorf("SearchMessagesSubstring(empty) err = %v, want nil", err)
	} else if len(empty) != 0 {
		t.Errorf("SearchMessagesSubstring(empty) hits = %d, want 0", len(empty))
	}

	// No-match query: no error, no hits.
	if none, err := store.SearchMessagesSubstring(ctx, "zzzzzzz", 10, sessA.ID); err != nil {
		t.Errorf("SearchMessagesSubstring(no-match) err = %v, want nil", err)
	} else if len(none) != 0 {
		t.Errorf("SearchMessagesSubstring(no-match) hits = %d, want 0", len(none))
	}

	// Limit is honored.
	sessC := sfLifeCreateSession(t, store, "trigram-search-c")
	if err := store.SaveMessages(sessC.ID, []Message{
		{Role: "user", Content: "repeatneedletoken one", EntryType: "message", BranchID: "main"},
		{Role: "user", Content: "repeatneedletoken two", EntryType: "message", BranchID: "main"},
		{Role: "user", Content: "repeatneedletoken three", EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages(sessC): %v", err)
	}
	limited, err := store.SearchMessagesSubstring(ctx, "needletoke", 2, sessC.ID)
	if err != nil {
		t.Fatalf("SearchMessagesSubstring(limit): %v", err)
	}
	if len(limited) != 2 {
		t.Errorf("SearchMessagesSubstring(limit=2) hits = %d, want 2", len(limited))
	}
}
