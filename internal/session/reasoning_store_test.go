package session

import (
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// TestGateReasoningPersist pins C-C1/T1: the additive reasoning column
// exists (fresh + legacy migration), SaveMessages and
// SaveMessagesWithToolCalls persist Message.Reasoning, and the read paths
// GetMessages / GetMessagePath return it.
func TestGateReasoningPersist(t *testing.T) {
	store, dbPath := testHelper(t)
	defer store.Close()

	sess, err := store.Create("reasoning-persist")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// SaveMessages: assistant reasoning round-trips; empty stays empty.
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "what is 2+2?", Timestamp: now, EntryType: "message"},
	}); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	userRows, err := store.GetMessages(sess.ID, 0, 100)
	if err != nil || len(userRows) != 1 {
		t.Fatalf("GetMessages user: %v (len %d)", err, len(userRows))
	}
	userID := userRows[0].ID
	if err := store.SaveMessages(sess.ID, []Message{
		{
			Role:      "assistant",
			Content:   "4",
			Reasoning: "2+2=4; checking the remainder",
			Timestamp: now.Add(time.Second),
			ParentID:  &userID,
			EntryType: "message",
		},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	got, err := store.GetMessages(sess.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("GetMessages len = %d, want 2", len(got))
	}
	if got[0].Reasoning != "" {
		t.Errorf("user Reasoning = %q, want empty", got[0].Reasoning)
	}
	if got[1].Reasoning != "2+2=4; checking the remainder" {
		t.Errorf("assistant Reasoning = %q, want %q", got[1].Reasoning, "2+2=4; checking the remainder")
	}

	// SaveMessagesWithToolCalls: reasoning persists on the same transaction
	// as the tool calls. Chain ParentID so GetMessagePath walks all rows.
	parentID := got[1].ID
	tcMsg := []Message{{
		Role:      "assistant",
		Content:   "calling tool",
		Reasoning: "need to read the file first",
		Timestamp: now.Add(2 * time.Second),
		ParentID:  &parentID,
		EntryType: "message",
	}}
	tcs := map[int][]ToolCall{
		0: {{ToolName: "read_file", ToolCallID: "call-1", Arguments: `{"path":"a"}`, Result: "ok", Seq: 0}},
	}
	if err := store.SaveMessagesWithToolCalls(sess.ID, tcMsg, tcs); err != nil {
		t.Fatalf("SaveMessagesWithToolCalls: %v", err)
	}
	got, err = store.GetMessages(sess.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages after tool calls: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("GetMessages len = %d, want 3", len(got))
	}
	if got[2].Reasoning != "need to read the file first" {
		t.Errorf("tool-call row Reasoning = %q, want %q", got[2].Reasoning, "need to read the file first")
	}

	// GetMessagePath returns reasoning for every row on the path.
	path, err := store.GetMessagePath(sess.ID, got[2].ID)
	if err != nil {
		t.Fatalf("GetMessagePath: %v", err)
	}
	if len(path) != 3 {
		t.Fatalf("GetMessagePath len = %d, want 3", len(path))
	}
	if path[1].Reasoning != "2+2=4; checking the remainder" {
		t.Errorf("path assistant Reasoning = %q", path[1].Reasoning)
	}
	if path[2].Reasoning != "need to read the file first" {
		t.Errorf("path tool-call Reasoning = %q", path[2].Reasoning)
	}

	// Column shape: present, NOT NULL, default ''.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	defer db.Close()
	rows, err := db.Query("PRAGMA table_info(session_messages)")
	if err != nil {
		t.Fatalf("PRAGMA table_info: %v", err)
	}
	defer rows.Close()
	var found bool
	for rows.Next() {
		var cid, notNull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		if name == "reasoning" {
			found = true
			if notNull != 1 {
				t.Errorf("reasoning NOT NULL = %d, want 1", notNull)
			}
			if dflt.String != "''" && dflt.String != "" {
				t.Errorf("reasoning default = %q, want ''", dflt.String)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows.Err: %v", err)
	}
	if !found {
		t.Fatal("session_messages.reasoning column missing on fresh store")
	}
}

// TestGateReasoningLegacyMigration pins that the reasoning column is added
// additively to a pre-column database and that re-opening is idempotent.
func TestGateReasoningLegacyMigration(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "legacy.db")

	// Build a legacy database whose session_messages lacks the reasoning
	// column, with one pre-existing row.
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	if _, err := raw.Exec(`
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			conversation_id TEXT UNIQUE NOT NULL,
			created_at TEXT NOT NULL,
			last_activity TEXT NOT NULL
		);
		CREATE TABLE session_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			timestamp TEXT NOT NULL
		);
		INSERT INTO sessions (id, name, conversation_id, created_at, last_activity)
		VALUES ('legacy-sess', 'legacy', 'conv-legacy', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
		INSERT INTO session_messages (session_id, role, content, timestamp)
		VALUES ('legacy-sess', 'assistant', 'old reply', '2026-01-01T00:00:01Z');
	`); err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore on legacy db: %v", err)
	}
	defer store.Close()

	got, err := store.GetMessages("legacy-sess", 0, 100)
	if err != nil {
		t.Fatalf("GetMessages legacy row: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("GetMessages len = %d, want 1", len(got))
	}
	if got[0].Reasoning != "" {
		t.Errorf("legacy row Reasoning = %q, want empty default", got[0].Reasoning)
	}

	// New writes on the migrated db persist reasoning.
	if err := store.SaveMessages("legacy-sess", []Message{{
		Role:      "assistant",
		Content:   "new reply",
		Reasoning: "legacy-db reasoning",
		Timestamp: time.Now().UTC(),
	}}); err != nil {
		t.Fatalf("SaveMessages on migrated db: %v", err)
	}
	got, err = store.GetMessages("legacy-sess", 0, 100)
	if err != nil {
		t.Fatalf("GetMessages after write: %v", err)
	}
	if len(got) != 2 || got[1].Reasoning != "legacy-db reasoning" {
		t.Fatalf("migrated write Reasoning = %q (len %d), want %q", got[len(got)-1].Reasoning, len(got), "legacy-db reasoning")
	}

	// Re-open: migration must be idempotent.
	store2, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("re-open migrated db: %v", err)
	}
	defer store2.Close()
	got, err = store2.GetMessages("legacy-sess", 0, 100)
	if err != nil {
		t.Fatalf("GetMessages after re-open: %v", err)
	}
	if len(got) != 2 || got[1].Reasoning != "legacy-db reasoning" {
		t.Errorf("re-open lost reasoning: %+v", got)
	}
}

// TestGateReasoningForkCopy pins C-C1/T1 fork copy: ForkSession copies
// reasoning for every message row in the ancestor path (including
// compaction entries), and the fork's read paths return it.
func TestGateReasoningForkCopy(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	sess, err := store.Create("reasoning-fork-src")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	ids := make([]int64, 0, 3)

	// Row 0: user.
	if err := store.SaveMessages(sess.ID, []Message{{
		Role: "user", Content: "question", Timestamp: now, EntryType: "message",
	}}); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	got, err := store.GetMessages(sess.ID, 0, 100)
	if err != nil || len(got) != 1 {
		t.Fatalf("GetMessages after user: %v (len %d)", err, len(got))
	}
	ids = append(ids, got[0].ID)

	// Row 1: compaction entry carrying reasoning (must be copied too).
	parent0 := ids[0]
	if err := store.SaveMessages(sess.ID, []Message{{
		Role: "system", Content: `{"summary":"s","compressed_ids":[]}`,
		Reasoning: "compaction reasoning", Timestamp: now.Add(time.Second),
		ParentID: &parent0, EntryType: "compaction",
	}}); err != nil {
		t.Fatalf("SaveMessages compaction: %v", err)
	}
	got, _ = store.GetMessages(sess.ID, 0, 100)
	ids = append(ids, got[1].ID)

	// Row 2: assistant with reasoning.
	parent1 := ids[1]
	if err := store.SaveMessages(sess.ID, []Message{{
		Role: "assistant", Content: "answer", Reasoning: "fork me reasoning",
		Timestamp: now.Add(2 * time.Second), ParentID: &parent1, EntryType: "message",
	}}); err != nil {
		t.Fatalf("SaveMessages assistant: %v", err)
	}
	got, _ = store.GetMessages(sess.ID, 0, 100)
	ids = append(ids, got[2].ID)

	fork, err := store.ForkSession(sess.ID, ids[2], "forked")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}

	forkMsgs, err := store.GetMessages(fork.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages on fork: %v", err)
	}
	if len(forkMsgs) != 3 {
		t.Fatalf("fork message count = %d, want 3", len(forkMsgs))
	}
	if forkMsgs[1].Reasoning != "compaction reasoning" {
		t.Errorf("fork compaction Reasoning = %q", forkMsgs[1].Reasoning)
	}
	if forkMsgs[2].Reasoning != "fork me reasoning" {
		t.Errorf("fork assistant Reasoning = %q, want %q", forkMsgs[2].Reasoning, "fork me reasoning")
	}

	forkPath, err := store.GetMessagePath(fork.ID, forkMsgs[2].ID)
	if err != nil {
		t.Fatalf("GetMessagePath on fork: %v", err)
	}
	if len(forkPath) != 3 || forkPath[2].Reasoning != "fork me reasoning" {
		t.Errorf("fork path reasoning lost: %+v", forkPath)
	}
}
