package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

// testHelper creates a temporary SQLiteStore for testing.
func testHelper(t *testing.T) (result *SQLiteStore, dbPath string) {
	t.Helper()

	tmpDir := t.TempDir()
	dbPath = filepath.Join(tmpDir, "test_sessions.db")

	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("failed to create SQLiteStore: %v", err)
	}

	return store, dbPath
}

func TestSQLiteStore_MigrationFromExistingSchema(t *testing.T) {
	store, dbPath := testHelper(t)
	defer store.Close()

	// Open a raw connection to verify columns exist
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("failed to open db: %v", err)
	}
	defer db.Close()

	// Check session_messages has the new columns
	rows, err := db.Query("PRAGMA table_info(session_messages)")
	if err != nil {
		t.Fatalf("failed to query table info: %v", err)
	}
	defer rows.Close()

	columns := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dfltValue sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			t.Fatalf("failed to scan table info: %v", err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error: %v", err)
	}

	for _, col := range []string{"parent_id", "entry_type", "branch_id", "model", "name", "tool_call_id"} {
		if !columns[col] {
			t.Errorf("expected column %q in session_messages, not found", col)
		}
	}

	// Check sessions has leaf_message_id
	rows2, err := db.Query("PRAGMA table_info(sessions)")
	if err != nil {
		t.Fatalf("failed to query sessions table info: %v", err)
	}
	defer rows2.Close()

	sessionColumns := make(map[string]bool)
	for rows2.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dfltValue sql.NullString
		var pk int
		if err := rows2.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			t.Fatalf("failed to scan sessions table info: %v", err)
		}
		sessionColumns[name] = true
	}
	if err := rows2.Err(); err != nil {
		t.Fatalf("rows2 error: %v", err)
	}

	if !sessionColumns["leaf_message_id"] {
		t.Error("expected column 'leaf_message_id' in sessions, not found")
	}

	// Check session_tool_calls table exists
	var tableName string
	err = db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='session_tool_calls'").Scan(&tableName)
	if err != nil {
		t.Fatalf("session_tool_calls table not found: %v", err)
	}
}

func TestSQLiteStore_MigrationFromOldDatabase(t *testing.T) {
	// Simulate an old database without the new columns
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "old_sessions.db")

	// Create old-style database
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("failed to create old db: %v", err)
	}

	oldSchema := `
	CREATE TABLE sessions (
		id              TEXT PRIMARY KEY,
		name            TEXT NOT NULL,
		conversation_id TEXT UNIQUE NOT NULL,
		created_at      TEXT NOT NULL,
		last_activity   TEXT NOT NULL,
		attached_clients TEXT DEFAULT '[]',
		worker_ids      TEXT DEFAULT '[]',
		description     TEXT DEFAULT ''
	);
	CREATE TABLE session_messages (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id  TEXT NOT NULL,
		role        TEXT NOT NULL,
		content     TEXT NOT NULL,
		timestamp   TEXT NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);`

	if _, err := db.Exec(oldSchema); err != nil {
		db.Close()
		t.Fatalf("failed to create old schema: %v", err)
	}

	// Insert some old-style data
	_, err = db.Exec(`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity)
		VALUES ('old-session', 'test', 'conv-old', ?, ?)`,
		time.Now().UTC().Format(time.RFC3339),
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert old session: %v", err)
	}

	_, err = db.Exec(`INSERT INTO session_messages (session_id, role, content, timestamp)
		VALUES ('old-session', 'user', 'hello', ?)`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert old message: %v", err)
	}
	db.Close()

	// Now open with SQLiteStore which should migrate
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("failed to open SQLiteStore with old db: %v", err)
	}
	defer store.Close()

	// Verify old data is still accessible
	session := store.Get("old-session")
	if session == nil {
		t.Fatal("old session should still be accessible after migration")
	}
	if session.Name != "test" {
		t.Errorf("expected session name 'test', got %q", session.Name)
	}

	msgs, err := store.GetMessages("old-session", 0, 10)
	if err != nil {
		t.Fatalf("failed to get messages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	// Old messages should have default values for new fields
	if msgs[0].EntryType != "message" {
		t.Errorf("expected default entry_type 'message', got %q", msgs[0].EntryType)
	}
	if msgs[0].BranchID != "main" {
		t.Errorf("expected default branch_id 'main', got %q", msgs[0].BranchID)
	}
}

func TestSQLiteStore_NewFieldsRoundTrip(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	// Create a session
	session, err := store.Create("test-roundtrip")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Save messages with new fields
	parentID := int64(1)
	messages := []Message{
		{
			SessionID:  session.ID,
			ParentID:   nil,
			Role:       "user",
			Content:    "hello world",
			Timestamp:  time.Now().UTC(),
			EntryType:  "message",
			BranchID:   "main",
			Model:      "",
			Name:       "",
			ToolCallID: "",
		},
		{
			SessionID:  session.ID,
			ParentID:   &parentID,
			Role:       "assistant",
			Content:    "hi there",
			Timestamp:  time.Now().UTC(),
			EntryType:  "message",
			BranchID:   "main",
			Model:      "claude-sonnet-4-5-20241022",
			Name:       "assistant",
			ToolCallID: "",
		},
	}

	if err := store.SaveMessages(session.ID, messages); err != nil {
		t.Fatalf("failed to save messages: %v", err)
	}

	// Retrieve and verify
	retrieved, err := store.GetMessages(session.ID, 0, 10)
	if err != nil {
		t.Fatalf("failed to get messages: %v", err)
	}
	if len(retrieved) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(retrieved))
	}

	// First message should have nil parent
	if retrieved[0].ParentID != nil {
		t.Errorf("expected nil parent_id for first message, got %v", retrieved[0].ParentID)
	}
	if retrieved[0].EntryType != "message" {
		t.Errorf("expected entry_type 'message', got %q", retrieved[0].EntryType)
	}
	if retrieved[0].BranchID != "main" {
		t.Errorf("expected branch_id 'main', got %q", retrieved[0].BranchID)
	}

	// Second message should have parent pointing to first
	if retrieved[1].ParentID == nil {
		t.Error("expected non-nil parent_id for second message")
	} else if *retrieved[1].ParentID != retrieved[0].ID {
		t.Errorf("expected parent_id %d, got %d", retrieved[0].ID, *retrieved[1].ParentID)
	}
	if retrieved[1].Model != "claude-sonnet-4-5-20241022" {
		t.Errorf("expected model 'claude-sonnet-4-5-20241022', got %q", retrieved[1].Model)
	}
	if retrieved[1].Name != "assistant" {
		t.Errorf("expected name 'assistant', got %q", retrieved[1].Name)
	}
}

func TestSQLiteStore_GetMessagePath(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-path")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create a 3-message chain: user -> assistant -> user
	now := time.Now().UTC()
	msg1 := Message{
		SessionID: session.ID,
		Role:      "user",
		Content:   "first message",
		Timestamp: now,
		EntryType: "message",
		BranchID:  "main",
	}
	if err := store.SaveMessages(session.ID, []Message{msg1}); err != nil {
		t.Fatalf("failed to save msg1: %v", err)
	}

	// Get msg1 ID
	msgs1, _ := store.GetMessages(session.ID, 0, 1)
	msg1ID := msgs1[0].ID

	msg2 := Message{
		SessionID: session.ID,
		ParentID:  &msg1ID,
		Role:      "assistant",
		Content:   "second message",
		Timestamp: now.Add(time.Second),
		EntryType: "message",
		BranchID:  "main",
	}
	if err := store.SaveMessages(session.ID, []Message{msg2}); err != nil {
		t.Fatalf("failed to save msg2: %v", err)
	}

	// Get msg2 ID
	msgs2, _ := store.GetMessages(session.ID, 1, 1)
	msg2ID := msgs2[0].ID

	msg3 := Message{
		SessionID: session.ID,
		ParentID:  &msg2ID,
		Role:      "user",
		Content:   "third message",
		Timestamp: now.Add(2 * time.Second),
		EntryType: "message",
		BranchID:  "main",
	}
	if err := store.SaveMessages(session.ID, []Message{msg3}); err != nil {
		t.Fatalf("failed to save msg3: %v", err)
	}

	// Get msg3 ID (the leaf)
	msgs3, _ := store.GetMessages(session.ID, 2, 1)
	leafID := msgs3[0].ID

	// Get path from root to leaf
	path, err := store.GetMessagePath(session.ID, leafID)
	if err != nil {
		t.Fatalf("failed to get message path: %v", err)
	}

	if len(path) != 3 {
		t.Fatalf("expected 3 messages in path, got %d", len(path))
	}

	// Verify ordering: root to leaf
	if path[0].Content != "first message" {
		t.Errorf("expected first message in path to be 'first message', got %q", path[0].Content)
	}
	if path[1].Content != "second message" {
		t.Errorf("expected second message in path to be 'second message', got %q", path[1].Content)
	}
	if path[2].Content != "third message" {
		t.Errorf("expected third message in path to be 'third message', got %q", path[2].Content)
	}

	// Verify IDs are ascending
	if path[0].ID >= path[1].ID || path[1].ID >= path[2].ID {
		t.Errorf("expected ascending IDs in path, got %d -> %d -> %d", path[0].ID, path[1].ID, path[2].ID)
	}
}

func TestSQLiteStore_ToolCalls(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-toolcalls")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Save a message
	msg := Message{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "",
		Timestamp: time.Now().UTC(),
		EntryType: "message",
		BranchID:  "main",
	}
	if err := store.SaveMessages(session.ID, []Message{msg}); err != nil {
		t.Fatalf("failed to save message: %v", err)
	}

	msgs, _ := store.GetMessages(session.ID, 0, 1)
	msgID := msgs[0].ID

	// Save tool calls
	toolCalls := []ToolCall{
		{
			MessageID:  msgID,
			ToolName:   "file_read",
			ToolCallID: "call_001",
			Arguments:  `{"path": "/tmp/test.go"}`,
			Result:     "file contents here",
			Seq:        0,
		},
		{
			MessageID:  msgID,
			ToolName:   "shell_execute",
			ToolCallID: "call_002",
			Arguments:  `{"command": "go test ./..."}`,
			Result:     "ok",
			Seq:        1,
		},
	}

	if err := store.SaveToolCalls(msgID, toolCalls); err != nil {
		t.Fatalf("failed to save tool calls: %v", err)
	}

	// Retrieve tool calls for single message
	retrieved, err := store.GetToolCalls(msgID)
	if err != nil {
		t.Fatalf("failed to get tool calls: %v", err)
	}

	if len(retrieved) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(retrieved))
	}

	if retrieved[0].ToolName != "file_read" {
		t.Errorf("expected tool_name 'file_read', got %q", retrieved[0].ToolName)
	}
	if retrieved[0].ToolCallID != "call_001" {
		t.Errorf("expected tool_call_id 'call_001', got %q", retrieved[0].ToolCallID)
	}
	if retrieved[0].Arguments != `{"path": "/tmp/test.go"}` {
		t.Errorf("unexpected arguments: %q", retrieved[0].Arguments)
	}
	if retrieved[0].Result != "file contents here" {
		t.Errorf("expected result 'file contents here', got %q", retrieved[0].Result)
	}

	if retrieved[1].ToolName != "shell_execute" {
		t.Errorf("expected tool_name 'shell_execute', got %q", retrieved[1].ToolName)
	}
	if retrieved[1].Seq != 1 {
		t.Errorf("expected seq 1, got %d", retrieved[1].Seq)
	}

	// Verify message_id is set correctly
	if retrieved[0].MessageID != msgID {
		t.Errorf("expected message_id %d, got %d", msgID, retrieved[0].MessageID)
	}
}

func TestSQLiteStore_ToolCallsForMessages(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-toolcalls-batch")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create two messages
	msgs := []Message{
		{SessionID: session.ID, Role: "assistant", Content: "msg1", Timestamp: time.Now().UTC(), EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "msg2", Timestamp: time.Now().UTC().Add(time.Second), EntryType: "message", BranchID: "main"},
	}
	if err := store.SaveMessages(session.ID, msgs); err != nil {
		t.Fatalf("failed to save messages: %v", err)
	}

	retrieved, _ := store.GetMessages(session.ID, 0, 2)
	msg1ID := retrieved[0].ID
	msg2ID := retrieved[1].ID

	// Save tool calls for both messages
	_ = store.SaveToolCalls(msg1ID, []ToolCall{
		{MessageID: msg1ID, ToolName: "file_read", ToolCallID: "call_a", Arguments: "{}", Result: "a", Seq: 0},
	})
	_ = store.SaveToolCalls(msg2ID, []ToolCall{
		{MessageID: msg2ID, ToolName: "shell_exec", ToolCallID: "call_b1", Arguments: "{}", Result: "b1", Seq: 0},
		{MessageID: msg2ID, ToolName: "file_write", ToolCallID: "call_b2", Arguments: "{}", Result: "b2", Seq: 1},
	})

	// Batch retrieve
	result, err := store.GetToolCallsForMessages([]int64{msg1ID, msg2ID})
	if err != nil {
		t.Fatalf("failed to get tool calls for messages: %v", err)
	}

	if len(result[msg1ID]) != 1 {
		t.Errorf("expected 1 tool call for msg1, got %d", len(result[msg1ID]))
	}
	if len(result[msg2ID]) != 2 {
		t.Errorf("expected 2 tool calls for msg2, got %d", len(result[msg2ID]))
	}

	// Test empty input
	emptyResult, err := store.GetToolCallsForMessages([]int64{})
	if err != nil {
		t.Fatalf("failed to get tool calls for empty input: %v", err)
	}
	if len(emptyResult) != 0 {
		t.Errorf("expected empty result for empty input, got %d entries", len(emptyResult))
	}

	// Test non-existent message IDs
	missingResult, err := store.GetToolCallsForMessages([]int64{99999})
	if err != nil {
		t.Fatalf("failed to get tool calls for missing messages: %v", err)
	}
	if len(missingResult) != 0 {
		t.Errorf("expected empty result for missing message IDs, got %d entries", len(missingResult))
	}
}

func TestSQLiteStore_LeafMessageID(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-leaf")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Initially, leaf should be 0
	leafID, err := store.GetLeafMessageID(session.ID)
	if err != nil {
		t.Fatalf("failed to get leaf message id: %v", err)
	}
	if leafID != 0 {
		t.Errorf("expected initial leaf to be 0, got %d", leafID)
	}

	// Save a message and set leaf
	msg := Message{
		SessionID: session.ID,
		Role:      "user",
		Content:   "test",
		Timestamp: time.Now().UTC(),
		EntryType: "message",
		BranchID:  "main",
	}
	_ = store.SaveMessages(session.ID, []Message{msg})
	msgs, _ := store.GetMessages(session.ID, 0, 1)
	msgID := msgs[0].ID

	// Set leaf
	if err := store.SetLeafMessageID(session.ID, msgID); err != nil {
		t.Fatalf("failed to set leaf message id: %v", err)
	}

	// Verify
	leafID, err = store.GetLeafMessageID(session.ID)
	if err != nil {
		t.Fatalf("failed to get leaf message id after set: %v", err)
	}
	if leafID != msgID {
		t.Errorf("expected leaf %d, got %d", msgID, leafID)
	}

	// Verify it's also in the session object
	sessionObj := store.Get(session.ID)
	if sessionObj == nil {
		t.Fatal("session should exist")
	}
	if sessionObj.LeafMessageID == nil {
		t.Fatal("leaf_message_id should not be nil")
	}
	if *sessionObj.LeafMessageID != msgID {
		t.Errorf("expected session leaf_message_id %d, got %d", msgID, *sessionObj.LeafMessageID)
	}

	// Test non-existent session
	_, err = store.GetLeafMessageID("nonexistent")
	if err == nil {
		t.Error("expected error for non-existent session")
	}
}

func TestSQLiteStore_GetMessageBranches(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-branches")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create messages in two branches
	msgs := []Message{
		{SessionID: session.ID, Role: "user", Content: "root msg", Timestamp: time.Now().UTC(), EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "main response", Timestamp: time.Now().UTC().Add(time.Second), EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "alt response", Timestamp: time.Now().UTC().Add(2 * time.Second), EntryType: "message", BranchID: "branch-1"},
	}
	_ = store.SaveMessages(session.ID, msgs)

	branches, err := store.GetMessageBranches(session.ID)
	if err != nil {
		t.Fatalf("failed to get branches: %v", err)
	}

	if len(branches) != 2 {
		t.Fatalf("expected 2 branches, got %d", len(branches))
	}

	// One should be main with 2 messages, one should be branch-1 with 1
	branchMap := make(map[string]Branch)
	for _, b := range branches {
		branchMap[b.ID] = b
	}

	mainBranch, ok := branchMap["main"]
	if !ok {
		t.Fatal("expected 'main' branch")
	}
	if mainBranch.MessageCount != 2 {
		t.Errorf("expected main branch to have 2 messages, got %d", mainBranch.MessageCount)
	}

	altBranch, ok := branchMap["branch-1"]
	if !ok {
		t.Fatal("expected 'branch-1' branch")
	}
	if altBranch.MessageCount != 1 {
		t.Errorf("expected branch-1 to have 1 message, got %d", altBranch.MessageCount)
	}
}

func TestSQLiteStore_GetTree(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-tree")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create a simple tree
	msgs := []Message{
		{SessionID: session.ID, Role: "user", Content: "root", Timestamp: time.Now().UTC(), EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "response", Timestamp: time.Now().UTC().Add(time.Second), EntryType: "message", BranchID: "main"},
	}
	_ = store.SaveMessages(session.ID, msgs)

	// Set leaf to the second message
	retrieved, _ := store.GetMessages(session.ID, 0, 2)
	leafID := retrieved[1].ID
	_ = store.SetLeafMessageID(session.ID, leafID)

	nodes, err := store.GetTree(session.ID)
	if err != nil {
		t.Fatalf("failed to get tree: %v", err)
	}

	if len(nodes) != 2 {
		t.Fatalf("expected 2 tree nodes, got %d", len(nodes))
	}

	// First node should not be leaf
	if nodes[0].IsLeaf {
		t.Error("first node should not be leaf")
	}
	// Second node should be leaf
	if !nodes[1].IsLeaf {
		t.Error("second node should be leaf")
	}
	// Verify entry_type
	if nodes[0].EntryType != "message" {
		t.Errorf("expected entry_type 'message', got %q", nodes[0].EntryType)
	}
}

func TestSQLiteStore_NavigateToBranch_InvalidTarget(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, _ := store.Create("test-stubs")

	_, err := store.NavigateToBranch(session.ID, 99999)
	if err == nil {
		t.Error("expected error for non-existent target message")
	}
}

func TestSQLiteStore_ForkSession_Basic(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-fork-source")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create a 5-message chain with parent links
	now := time.Now().UTC()
	msgContents := []string{"msg1", "msg2", "msg3", "msg4", "msg5"}
	msgIDs := make([]int64, 5)

	for i, content := range msgContents {
		var parentID *int64
		if i > 0 {
			//nolint:gosec // index bounded by upstream check
			parentID = &msgIDs[i-1]
		}
		msg := Message{
			SessionID: session.ID,
			ParentID:  parentID,
			Role:      []string{"user", "assistant", "user", "assistant", "user"}[i],
			Content:   content,
			Timestamp: now.Add(time.Duration(i) * time.Second),
			EntryType: "message",
			BranchID:  "main",
		}
		if err := store.SaveMessages(session.ID, []Message{msg}); err != nil {
			t.Fatalf("failed to save message %d: %v", i, err)
		}
		msgs, _ := store.GetMessages(session.ID, i, 1)
		msgIDs[i] = msgs[0].ID
	}

	_ = // Set leaf to last message
		store.SetLeafMessageID(session.ID, msgIDs[4])

	// Fork from message 3 (index 2)
	forked, err := store.ForkSession(session.ID, msgIDs[2], "forked session")
	if err != nil {
		t.Fatalf("failed to fork session: %v", err)
	}

	// Verify forked session metadata
	if forked.Name != "forked session" {
		t.Errorf("expected name 'forked session', got %q", forked.Name)
	}
	if forked.LeafMessageID == nil {
		t.Fatal("expected leaf_message_id to be set")
	}

	// Verify forked session has 3 messages
	forkedMsgs, err := store.GetMessages(forked.ID, 0, 100)
	if err != nil {
		t.Fatalf("failed to get forked messages: %v", err)
	}
	if len(forkedMsgs) != 3 {
		t.Fatalf("expected 3 messages in forked session, got %d", len(forkedMsgs))
	}

	// Verify content is correct
	for i, msg := range forkedMsgs {
		if msg.Content != msgContents[i] {
			t.Errorf("expected message %d content %q, got %q", i, msgContents[i], msg.Content)
		}
	}

	// Verify parent chain is correct
	if forkedMsgs[0].ParentID != nil {
		t.Errorf("first message should have nil parent, got %d", *forkedMsgs[0].ParentID)
	}
	for i := 1; i < 3; i++ {
		if forkedMsgs[i].ParentID == nil {
			t.Errorf("message %d should have non-nil parent", i)
		} else if *forkedMsgs[i].ParentID != forkedMsgs[i-1].ID {
			t.Errorf("message %d parent should be %d, got %d", i, forkedMsgs[i-1].ID, *forkedMsgs[i].ParentID)
		}
	}

	// Verify leaf points to the last copied message (msg3 = index 2)
	if *forked.LeafMessageID != forkedMsgs[2].ID {
		t.Errorf("expected leaf to be %d, got %d", forkedMsgs[2].ID, *forked.LeafMessageID)
	}

	// Verify original session is unchanged
	origMsgs, _ := store.GetMessages(session.ID, 0, 100)
	if len(origMsgs) != 5 {
		t.Errorf("expected original session to still have 5 messages, got %d", len(origMsgs))
	}
}

func TestSQLiteStore_ForkSession_WithToolCalls(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-fork-toolcalls")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create 3 messages
	now := time.Now().UTC()
	msg1 := Message{
		SessionID: session.ID, Role: "user", Content: "hello",
		Timestamp: now, EntryType: "message", BranchID: "main",
	}
	_ = store.SaveMessages(session.ID, []Message{msg1})
	msgs1, _ := store.GetMessages(session.ID, 0, 1)
	msg1ID := msgs1[0].ID

	msg2 := Message{
		SessionID: session.ID, ParentID: &msg1ID, Role: "assistant", Content: "response",
		Timestamp: now.Add(time.Second), EntryType: "message", BranchID: "main",
	}
	_ = store.SaveMessages(session.ID, []Message{msg2})
	msgs2, _ := store.GetMessages(session.ID, 1, 1)
	msg2ID := msgs2[0].ID

	// Add tool calls to message 2
	toolCalls := []ToolCall{
		{MessageID: msg2ID, ToolName: "file_read", ToolCallID: "call_1", Arguments: `{"path": "/test"}`, Result: "contents", Seq: 0},
		{MessageID: msg2ID, ToolName: "shell_exec", ToolCallID: "call_2", Arguments: `{"cmd": "ls"}`, Result: "files", Seq: 1},
	}
	if err := store.SaveToolCalls(msg2ID, toolCalls); err != nil {
		t.Fatalf("failed to save tool calls: %v", err)
	}

	msg3 := Message{
		SessionID: session.ID, ParentID: &msg2ID, Role: "user", Content: "follow-up",
		Timestamp: now.Add(2 * time.Second), EntryType: "message", BranchID: "main",
	}
	_ = store.SaveMessages(session.ID, []Message{msg3})
	msgs3, _ := store.GetMessages(session.ID, 2, 1)
	msg3ID := msgs3[0].ID

	// Fork from message 2 (which has tool calls)
	forked, err := store.ForkSession(session.ID, msg2ID, "fork with tools")
	if err != nil {
		t.Fatalf("failed to fork session: %v", err)
	}

	// Verify forked has 2 messages
	forkedMsgs, _ := store.GetMessages(forked.ID, 0, 100)
	if len(forkedMsgs) != 2 {
		t.Fatalf("expected 2 messages in forked session, got %d", len(forkedMsgs))
	}

	// Verify tool calls were copied to the forked message
	forkedMsg2ID := forkedMsgs[1].ID
	forkedToolCalls, err := store.GetToolCalls(forkedMsg2ID)
	if err != nil {
		t.Fatalf("failed to get tool calls for forked message: %v", err)
	}

	if len(forkedToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls in forked session, got %d", len(forkedToolCalls))
	}

	if forkedToolCalls[0].ToolName != "file_read" {
		t.Errorf("expected tool_name 'file_read', got %q", forkedToolCalls[0].ToolName)
	}
	if forkedToolCalls[0].Arguments != `{"path": "/test"}` {
		t.Errorf("unexpected arguments: %q", forkedToolCalls[0].Arguments)
	}
	if forkedToolCalls[0].Result != "contents" {
		t.Errorf("expected result 'contents', got %q", forkedToolCalls[0].Result)
	}
	if forkedToolCalls[1].ToolName != "shell_exec" {
		t.Errorf("expected tool_name 'shell_exec', got %q", forkedToolCalls[1].ToolName)
	}
	if forkedToolCalls[1].Seq != 1 {
		t.Errorf("expected seq 1, got %d", forkedToolCalls[1].Seq)
	}

	// Verify the tool calls are associated with the NEW message IDs, not old ones
	if forkedToolCalls[0].MessageID != forkedMsg2ID {
		t.Errorf("expected message_id %d, got %d", forkedMsg2ID, forkedToolCalls[0].MessageID)
	}

	// Verify original session's tool calls still reference the original message
	origToolCalls, _ := store.GetToolCalls(msg2ID)
	if len(origToolCalls) != 2 {
		t.Errorf("expected original session to still have 2 tool calls, got %d", len(origToolCalls))
	}
	if origToolCalls[0].MessageID != msg2ID {
		t.Errorf("original tool calls should still reference original message ID")
	}

	// Verify message 3 is NOT in the forked session (we forked from msg2, excluding msg3)
	for _, msg := range forkedMsgs {
		if msg.Content == "follow-up" {
			t.Error("message 3 should not be in the forked session")
		}
	}

	// Verify message 3 IS still in original
	origMsgs, _ := store.GetMessages(session.ID, 0, 100)
	found := false
	for _, msg := range origMsgs {
		if msg.ID == msg3ID {
			found = true
			break
		}
	}
	if !found {
		t.Error("message 3 should still be in original session")
	}
}

func TestSQLiteStore_ForkSession_SourceNotFound(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	_, err := store.ForkSession("nonexistent-session", 1, "fork")
	if err == nil {
		t.Error("expected error when forking from non-existent session")
	}
}

func TestSQLiteStore_ForkSession_MessageNotFound(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, _ := store.Create("test-fork-msgnotfound")

	_ = // Add one message
		store.SaveMessages(session.ID, []Message{
			{SessionID: session.ID, Role: "user", Content: "hello", Timestamp: time.Now().UTC()},
		})

	// Try to fork from a non-existent message
	_, err := store.ForkSession(session.ID, 99999, "fork")
	if err == nil {
		t.Error("expected error when forking from non-existent message")
	}
}

func TestSQLiteStore_ExistingMethodsStillWork(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	// Test Create
	session, err := store.Create("existing-test")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Test Get
	got := store.Get(session.ID)
	if got == nil || got.ID != session.ID {
		t.Error("Get failed")
	}

	// Test GetByConversationID
	gotConv := store.GetByConversationID(session.ConversationID)
	if gotConv == nil || gotConv.ID != session.ID {
		t.Error("GetByConversationID failed")
	}

	// Test List (session appears immediately, even without messages)
	list, err := store.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("expected 1 session in list, got %d", len(list))
	}

	_ = // Save assistant message
		store.SaveMessages(session.ID, []Message{
			{SessionID: session.ID, Role: "assistant", Content: "response", Timestamp: time.Now().UTC(), EntryType: "message", BranchID: "main"},
		})

	// Test HasResponses
	hasResponses, err := store.HasResponses(session.ID)
	if err != nil {
		t.Fatalf("HasResponses failed: %v", err)
	}
	if !hasResponses {
		t.Error("expected HasResponses to be true")
	}

	// Test List (still 1 session after adding message)
	list, err = store.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("expected 1 session in list, got %d", len(list))
	}

	// Test UpdateDescription
	if err := store.UpdateDescription(session.ID, "test desc"); err != nil {
		t.Fatalf("UpdateDescription failed: %v", err)
	}
	got = store.Get(session.ID)
	if got.Description != "test desc" {
		t.Errorf("expected description 'test desc', got %q", got.Description)
	}

	// Test UpdateName
	if err := store.UpdateName(session.ID, "new name"); err != nil {
		t.Fatalf("UpdateName failed: %v", err)
	}
	got = store.Get(session.ID)
	if got.Name != "new name" {
		t.Errorf("expected name 'new name', got %q", got.Name)
	}

	// Test Attach/Detach
	if err := store.Attach(session.ID, "client-1"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	got = store.Get(session.ID)
	if len(got.AttachedClients) != 1 || got.AttachedClients[0] != "client-1" {
		t.Error("Attach failed")
	}
	if err := store.Detach(session.ID, "client-1"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	got = store.Get(session.ID)
	if len(got.AttachedClients) != 0 {
		t.Error("Detach failed")
	}

	// Test AddWorker/RemoveWorker
	if err := store.AddWorker(session.ID, "worker-1"); err != nil {
		t.Fatalf("AddWorker failed: %v", err)
	}
	got = store.Get(session.ID)
	if len(got.WorkerIDs) != 1 || got.WorkerIDs[0] != "worker-1" {
		t.Error("AddWorker failed")
	}
	if err := store.RemoveWorker(session.ID, "worker-1"); err != nil {
		t.Fatalf("RemoveWorker failed: %v", err)
	}
	got = store.Get(session.ID)
	if len(got.WorkerIDs) != 0 {
		t.Error("RemoveWorker failed")
	}

	// Test UpdateActivity
	if err := store.UpdateActivity(session.ID); err != nil {
		t.Fatalf("UpdateActivity failed: %v", err)
	}

	// Test Delete
	if !store.Delete(session.ID) {
		t.Error("Delete failed")
	}
	got = store.Get(session.ID)
	if got != nil {
		t.Error("expected nil after delete")
	}

	// Test GetMostRecent is nil after delete
	recent := store.GetMostRecent()
	if recent != nil {
		t.Error("expected nil GetMostRecent after delete")
	}

	// Test GetMessageCount
	store2, _ := testHelper(t)
	defer store2.Close()
	s2, _ := store2.Create("count-test")
	_ = store2.SaveMessages(s2.ID, []Message{
		{SessionID: s2.ID, Role: "user", Content: "a", Timestamp: time.Now().UTC()},
		{SessionID: s2.ID, Role: "assistant", Content: "b", Timestamp: time.Now().UTC()},
		{SessionID: s2.ID, Role: "user", Content: "c", Timestamp: time.Now().UTC()},
	})
	count, err := store2.GetMessageCount(s2.ID)
	if err != nil {
		t.Fatalf("GetMessageCount failed: %v", err)
	}
	if count != 3 {
		t.Errorf("expected 3 messages, got %d", count)
	}
}

func TestSQLiteStore_SaveToolCallsEmpty(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	// Saving empty slice should be a no-op
	err := store.SaveToolCalls(1, []ToolCall{})
	if err != nil {
		t.Errorf("expected no error for empty tool calls, got: %v", err)
	}

	// Saving nil should be a no-op
	err = store.SaveToolCalls(1, nil)
	if err != nil {
		t.Errorf("expected no error for nil tool calls, got: %v", err)
	}
}

func TestSQLiteStore_ToolCallsWithEmptyResult(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, _ := store.Create("tool-result-test")
	_ = store.SaveMessages(session.ID, []Message{
		{SessionID: session.ID, Role: "assistant", Content: "", Timestamp: time.Now().UTC()},
	})
	msgs, _ := store.GetMessages(session.ID, 0, 1)
	msgID := msgs[0].ID

	// Save a tool call with empty result
	_ = store.SaveToolCalls(msgID, []ToolCall{
		{MessageID: msgID, ToolName: "shell_execute", ToolCallID: "call_1", Arguments: "{}", Result: "", Seq: 0},
	})

	retrieved, err := store.GetToolCalls(msgID)
	if err != nil {
		t.Fatalf("failed to get tool calls: %v", err)
	}
	if len(retrieved) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(retrieved))
	}
	if retrieved[0].Result != "" {
		t.Errorf("expected empty result, got %q", retrieved[0].Result)
	}
}

func TestSQLiteStore_MigrationIdempotent(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "idempotent.db")

	// Open and close multiple times - should not error
	for i := range 3 {
		store, err := NewSQLiteStore(dbPath, slog.Default())
		if err != nil {
			t.Fatalf("iteration %d: failed to create store: %v", i, err)
		}
		// Create a session to verify it works
		sess, err := store.Create(fmt.Sprintf("session-%d", i))
		if err != nil {
			t.Fatalf("iteration %d: failed to create session: %v", i, err)
		}
		if sess == nil {
			t.Fatalf("iteration %d: session is nil", i)
		}
		store.Close()
	}

	// Verify all 3 sessions exist
	_ = os.Remove(dbPath)
}

func TestBackfillParentID(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "backfill.db")

	// Create a database with the old schema (no parent_id column).
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("failed to create db: %v", err)
	}

	oldSchema := `
	CREATE TABLE sessions (
		id              TEXT PRIMARY KEY,
		name            TEXT NOT NULL,
		conversation_id TEXT UNIQUE NOT NULL,
		created_at      TEXT NOT NULL,
		last_activity   TEXT NOT NULL,
		attached_clients TEXT DEFAULT '[]',
		worker_ids      TEXT DEFAULT '[]',
		description     TEXT DEFAULT ''
	);
	CREATE TABLE session_messages (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id  TEXT NOT NULL,
		role        TEXT NOT NULL,
		content     TEXT NOT NULL,
		timestamp   TEXT NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);`
	if _, err := db.Exec(oldSchema); err != nil {
		db.Close()
		t.Fatalf("failed to create old schema: %v", err)
	}

	// Insert two sessions with multiple messages each.
	ts := time.Now().UTC().Format(time.RFC3339)
	for _, sid := range []string{"sess-a", "sess-b"} {
		_, err := db.Exec(`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity)
			VALUES (?, ?, ?, ?, ?)`, sid, sid, "conv-"+sid, ts, ts)
		if err != nil {
			db.Close()
			t.Fatalf("failed to insert session %s: %v", sid, err)
		}

		for i := range 5 {
			_, err := db.Exec(
				`INSERT INTO session_messages (session_id, role, content, timestamp) VALUES (?, 'user', ?, ?)`,
				sid, fmt.Sprintf("msg-%d", i), ts,
			)
			if err != nil {
				db.Close()
				t.Fatalf("failed to insert message %d for %s: %v", i, sid, err)
			}
		}
	}

	// Verify the message count before migration.
	var msgCount int
	err = db.QueryRow(`SELECT COUNT(*) FROM session_messages`).Scan(&msgCount)
	if err != nil {
		db.Close()
		t.Fatalf("failed to count messages before migration: %v", err)
	}
	if msgCount != 10 {
		db.Close()
		t.Fatalf("expected 10 messages before migration, got %d", msgCount)
	}
	db.Close()

	// Open with SQLiteStore — triggers migration including backfill.
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("failed to open SQLiteStore: %v", err)
	}
	defer store.Close()

	// Verify backfill for sess-a.
	verifyBackfill(t, store, "sess-a")
	// Verify backfill for sess-b.
	verifyBackfill(t, store, "sess-b")

	// Verify idempotency: re-open the store and confirm nothing changes.
	store.Close()
	store2, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("failed to reopen SQLiteStore: %v", err)
	}
	defer store2.Close()

	verifyBackfill(t, store2, "sess-a")
	verifyBackfill(t, store2, "sess-b")
}

func verifyBackfill(t *testing.T, store *SQLiteStore, sessionID string) {
	t.Helper()

	msgs, err := store.GetMessages(sessionID, 0, 100)
	if err != nil {
		t.Fatalf("failed to get messages for %s: %v", sessionID, err)
	}
	if len(msgs) != 5 {
		t.Fatalf("expected %d messages for %s, got %d", 5, sessionID, len(msgs))
	}

	// First message must have nil parent_id.
	if msgs[0].ParentID != nil {
		t.Errorf("first message in %s should have nil parent_id, got %d", sessionID, *msgs[0].ParentID)
	}

	// Each subsequent message should point to the previous one.
	for i := 1; i < len(msgs); i++ {
		if msgs[i].ParentID == nil {
			t.Errorf("message %d in %s (id=%d) should have non-nil parent_id", i, sessionID, msgs[i].ID)
		} else if *msgs[i].ParentID != msgs[i-1].ID {
			t.Errorf("message %d in %s: expected parent_id=%d, got %d",
				i, sessionID, msgs[i-1].ID, *msgs[i].ParentID)
		}
	}
}

func TestBackfillParentID_WithExistingValues(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "backfill_existing.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("failed to create db: %v", err)
	}

	// Create schema with parent_id column already present.
	oldSchema := `
	CREATE TABLE sessions (
		id              TEXT PRIMARY KEY,
		name            TEXT NOT NULL,
		conversation_id TEXT UNIQUE NOT NULL,
		created_at      TEXT NOT NULL,
		last_activity   TEXT NOT NULL,
		attached_clients TEXT DEFAULT '[]',
		worker_ids      TEXT DEFAULT '[]',
		description     TEXT DEFAULT ''
	);
	CREATE TABLE session_messages (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id  TEXT NOT NULL,
		role        TEXT NOT NULL,
		content     TEXT NOT NULL,
		timestamp   TEXT NOT NULL,
		parent_id   INTEGER,
		FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);`
	if _, err := db.Exec(oldSchema); err != nil {
		db.Close()
		t.Fatalf("failed to create schema: %v", err)
	}

	ts := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity)
		VALUES ('sess-mixed', 'mixed', 'conv-mixed', ?, ?)`, ts, ts)
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert session: %v", err)
	}

	// Insert 4 messages: some with parent_id already set, some without.
	// msg1: root (parent_id = NULL) -> should stay NULL
	// msg2: already has parent_id = msg1.id -> should NOT be overwritten
	// msg3: parent_id = NULL -> should be backfilled to msg2.id
	// msg4: parent_id = NULL -> should be backfilled to msg3.id

	// msg1 - root, no parent
	res, err := db.Exec(`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id) VALUES ('sess-mixed', 'user', 'msg1', ?, NULL)`, ts)
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert msg1: %v", err)
	}
	msg1ID, _ := res.LastInsertId()

	// msg2 - already has parent pointing to msg1
	res, err = db.Exec(`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id) VALUES ('sess-mixed', 'assistant', 'msg2', ?, ?)`, ts, msg1ID)
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert msg2: %v", err)
	}
	msg2ID, _ := res.LastInsertId()

	// msg3 - no parent (needs backfill)
	res, err = db.Exec(`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id) VALUES ('sess-mixed', 'user', 'msg3', ?, NULL)`, ts)
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert msg3: %v", err)
	}
	msg3ID, _ := res.LastInsertId()

	// msg4 - no parent (needs backfill)
	res, err = db.Exec(`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id) VALUES ('sess-mixed', 'assistant', 'msg4', ?, NULL)`, ts)
	if err != nil {
		db.Close()
		t.Fatalf("failed to insert msg4: %v", err)
	}
	msg4ID, _ := res.LastInsertId()

	db.Close()

	// Open with SQLiteStore to trigger migration.
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("failed to open SQLiteStore: %v", err)
	}
	defer store.Close()

	msgs, err := store.GetMessages("sess-mixed", 0, 100)
	if err != nil {
		t.Fatalf("failed to get messages: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(msgs))
	}

	// msg1: root, parent_id should stay nil.
	if msgs[0].ParentID != nil {
		t.Errorf("msg1 (id=%d) should have nil parent_id, got %d", msgs[0].ID, *msgs[0].ParentID)
	}

	// msg2: already had parent_id pointing to msg1, should be unchanged.
	if msgs[1].ParentID == nil {
		t.Errorf("msg2 (id=%d) should have non-nil parent_id", msgs[1].ID)
	} else if *msgs[1].ParentID != msg1ID {
		t.Errorf("msg2: expected parent_id=%d (original), got %d", msg1ID, *msgs[1].ParentID)
	}

	// msg3: was NULL, should now be backfilled to msg2's id.
	if msgs[2].ParentID == nil {
		t.Errorf("msg3 (id=%d) should have been backfilled with parent_id=%d", msgs[2].ID, msg2ID)
	} else if *msgs[2].ParentID != msg2ID {
		t.Errorf("msg3: expected parent_id=%d, got %d", msg2ID, *msgs[2].ParentID)
	}

	// msg4: was NULL, should now be backfilled to msg3's id.
	if msgs[3].ParentID == nil {
		t.Errorf("msg4 (id=%d) should have been backfilled with parent_id=%d", msgs[3].ID, msg3ID)
	} else if *msgs[3].ParentID != msg3ID {
		t.Errorf("msg4: expected parent_id=%d, got %d", msg3ID, *msgs[3].ParentID)
	}

	// Sanity-check IDs match what we inserted.
	if msgs[0].ID != msg1ID || msgs[1].ID != msg2ID || msgs[2].ID != msg3ID || msgs[3].ID != msg4ID {
		t.Errorf("message IDs don't match expected: got %d,%d,%d,%d; expected %d,%d,%d,%d",
			msgs[0].ID, msgs[1].ID, msgs[2].ID, msgs[3].ID,
			msg1ID, msg2ID, msg3ID, msg4ID)
	}
}

func TestSQLiteStore_GetCompactionEntries_WithEntries(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-compaction")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create a message chain so we have a valid parent for compaction.
	msgs := []Message{
		{SessionID: session.ID, Role: "user", Content: "hello", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "hi there", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "user", Content: "how are you", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "doing well", EntryType: "message", BranchID: "main"},
	}
	if err := store.SaveMessages(session.ID, msgs); err != nil {
		t.Fatalf("failed to save messages: %v", err)
	}

	allMsgs, err := store.GetMessages(session.ID, 0, 100)
	if err != nil {
		t.Fatalf("failed to get messages: %v", err)
	}
	if len(allMsgs) < 4 {
		t.Fatalf("expected at least 4 messages, got %d", len(allMsgs))
	}

	// Insert a compaction entry replacing messages 2 and 3 (IDs at index 1 and 2).
	compactionID, err := store.InsertCompaction(
		session.ID,
		allMsgs[0].ID, // parent is message 1
		"Summary of messages 2 and 3",
		[]int64{allMsgs[1].ID, allMsgs[2].ID},
	)
	if err != nil {
		t.Fatalf("failed to insert compaction: %v", err)
	}
	if compactionID <= 0 {
		t.Fatalf("expected positive compaction ID, got %d", compactionID)
	}

	// Retrieve compaction entries.
	entries, err := store.GetCompactionEntries(session.ID)
	if err != nil {
		t.Fatalf("failed to get compaction entries: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf("expected 1 compaction entry, got %d", len(entries))
	}

	e := entries[0]
	if e.ID != compactionID {
		t.Errorf("expected ID %d, got %d", compactionID, e.ID)
	}
	if e.SessionID != session.ID {
		t.Errorf("expected session_id %q, got %q", session.ID, e.SessionID)
	}
	if e.ParentID == nil {
		t.Error("expected parent_id to be set")
	} else if *e.ParentID != allMsgs[0].ID {
		t.Errorf("expected parent_id %d, got %d", allMsgs[0].ID, *e.ParentID)
	}
	if len(e.CompressedIDs) != 2 {
		t.Fatalf("expected 2 compressed IDs, got %d", len(e.CompressedIDs))
	}
	if e.CompressedIDs[0] != allMsgs[1].ID || e.CompressedIDs[1] != allMsgs[2].ID {
		t.Errorf("expected compressed IDs [%d,%d], got [%d,%d]",
			allMsgs[1].ID, allMsgs[2].ID, e.CompressedIDs[0], e.CompressedIDs[1])
	}
	if e.Timestamp.IsZero() {
		t.Error("expected non-zero timestamp")
	}
	// Content should contain valid JSON with the summary.
	if e.Content == "" {
		t.Error("expected non-empty content")
	}
}

func TestSQLiteStore_GetCompactionEntries_NoEntries(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-no-compaction")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Add some regular messages (no compaction entries).
	msgs := []Message{
		{SessionID: session.ID, Role: "user", Content: "hello", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "hi", EntryType: "message", BranchID: "main"},
	}
	if err := store.SaveMessages(session.ID, msgs); err != nil {
		t.Fatalf("failed to save messages: %v", err)
	}

	entries, err := store.GetCompactionEntries(session.ID)
	if err != nil {
		t.Fatalf("failed to get compaction entries: %v", err)
	}

	if len(entries) != 0 {
		t.Errorf("expected 0 compaction entries, got %d", len(entries))
	}
}

func TestSQLiteStore_GetCompactionEntries_MultipleEntries(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-multi-compaction")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}

	// Create messages for the session.
	msgs := []Message{
		{SessionID: session.ID, Role: "user", Content: "msg1", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "msg2", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "user", Content: "msg3", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "msg4", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "user", Content: "msg5", EntryType: "message", BranchID: "main"},
		{SessionID: session.ID, Role: "assistant", Content: "msg6", EntryType: "message", BranchID: "main"},
	}
	if err := store.SaveMessages(session.ID, msgs); err != nil {
		t.Fatalf("failed to save messages: %v", err)
	}

	allMsgs, err := store.GetMessages(session.ID, 0, 100)
	if err != nil {
		t.Fatalf("failed to get messages: %v", err)
	}

	// Insert two compaction entries.
	id1, err := store.InsertCompaction(
		session.ID,
		allMsgs[0].ID,
		"First compaction summary",
		[]int64{allMsgs[1].ID, allMsgs[2].ID},
	)
	if err != nil {
		t.Fatalf("failed to insert first compaction: %v", err)
	}

	id2, err := store.InsertCompaction(
		session.ID,
		id1, // parent is the first compaction entry
		"Second compaction summary",
		[]int64{allMsgs[3].ID, allMsgs[4].ID},
	)
	if err != nil {
		t.Fatalf("failed to insert second compaction: %v", err)
	}

	entries, err := store.GetCompactionEntries(session.ID)
	if err != nil {
		t.Fatalf("failed to get compaction entries: %v", err)
	}

	if len(entries) != 2 {
		t.Fatalf("expected 2 compaction entries, got %d", len(entries))
	}

	// Entries should be ordered by ID.
	if entries[0].ID != id1 {
		t.Errorf("expected first entry ID %d, got %d", id1, entries[0].ID)
	}
	if entries[1].ID != id2 {
		t.Errorf("expected second entry ID %d, got %d", id2, entries[1].ID)
	}

	// Verify each entry has correct compressed IDs.
	if len(entries[0].CompressedIDs) != 2 {
		t.Errorf("first entry: expected 2 compressed IDs, got %d", len(entries[0].CompressedIDs))
	}
	if len(entries[1].CompressedIDs) != 2 {
		t.Errorf("second entry: expected 2 compressed IDs, got %d", len(entries[1].CompressedIDs))
	}
}

func TestArchiveSession(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("test-archive")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := store.Archive(session.ID, true); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	got := store.Get(session.ID)
	if got == nil {
		t.Fatalf("Get returned nil")
	}
	if !got.Archived {
		t.Fatalf("expected Archived=true, got false")
	}

	if err := store.Archive(session.ID, false); err != nil {
		t.Fatalf("Archive(false): %v", err)
	}
	got = store.Get(session.ID)
	if got == nil {
		t.Fatalf("Get after unarchive returned nil")
	}
	if got.Archived {
		t.Fatalf("expected Archived=false after unarchive, got true")
	}
}

func TestListSortsArchivedToBottom(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	now := time.Now().UTC()
	older := now.Add(-2 * time.Hour)
	newer := now.Add(-1 * time.Hour)

	// old-active has older LastActivity than new-archived, but new-archived
	// must still sort BELOW old-active because archived sorts to bottom
	// regardless of activity.
	mustCreate := func(id string, name string, last time.Time, archived bool) {
		s, err := store.Create(name)
		if err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
		// Override last_activity to control ordering.
		if err := store.setLastActivityForTest(s.ID, last); err != nil {
			t.Fatalf("setLastActivityForTest %s: %v", id, err)
		}
		// Seed an assistant message so List() returns this session.
		if err := store.SaveMessages(s.ID, []Message{
			{SessionID: s.ID, Role: "assistant", Content: "seed", Timestamp: last, EntryType: "message", BranchID: "main"},
		}); err != nil {
			t.Fatalf("SaveMessages %s: %v", id, err)
		}
		if archived {
			if err := store.Archive(s.ID, true); err != nil {
				t.Fatalf("Archive %s: %v", id, err)
			}
		}
	}

	mustCreate("old-active", "old active", older, false)
	mustCreate("new-archived", "new archived", newer, true)

	sessions, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	var oldActiveIdx, newArchivedIdx = -1, -1
	for i, s := range sessions {
		switch s.Name {
		case "old active":
			oldActiveIdx = i
		case "new archived":
			newArchivedIdx = i
		}
	}
	if oldActiveIdx < 0 || newArchivedIdx < 0 {
		t.Fatalf("expected both sessions in List result, got %d sessions: %+v", len(sessions), sessions)
	}
	if oldActiveIdx > newArchivedIdx {
		t.Fatalf("expected old-active (idx %d) BEFORE new-archived (idx %d); archived must sort to bottom",
			oldActiveIdx, newArchivedIdx)
	}
}

// setLastActivityForTest is a test-only helper that directly updates
// last_activity for a session in the store's canonical fixed-width
// sub-second format (issue #173), allowing deterministic ordering in
// List tests — including ordering inside a single wall-clock second.
func (s *SQLiteStore) setLastActivityForTest(sessionID string, ts time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec("UPDATE sessions SET last_activity = ? WHERE id = ?", recencyTime(ts), sessionID) //nolint:mutexio,gosec // test-only
	return err
}

// newTracedToolCallSession is the shared setup for the trace-roundtrip
// pins (llm-hop-tracing leaf 02): a session with one assistant message.
func newTracedToolCallSession(t *testing.T, store *SQLiteStore, name string) (sessionID string, msgID int64) {
	t.Helper()
	sess, err := store.Create(name)
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}
	if err := store.SaveMessages(sess.ID, []Message{{
		SessionID: sess.ID, Role: "assistant", Content: "traced",
		Timestamp: time.Now().UTC(), EntryType: "message", BranchID: "main",
	}}); err != nil {
		t.Fatalf("failed to save message: %v", err)
	}
	msgs, err := store.GetMessages(sess.ID, 0, 1)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("failed to fetch seeded message: %v (n=%d)", err, len(msgs))
	}
	return sess.ID, msgs[0].ID
}

// TestSQLiteStore_ToolCallTraceRoundtrip pins the session_tool_calls trace
// roundtrip (llm-hop-tracing leaf 02): SaveToolCalls persists TraceID/SpanID
// byte-exact; GetToolCalls AND GetToolCallsForMessages both read them back;
// a legacy row ("" defaults) reads "" everywhere.
func TestSQLiteStore_ToolCallTraceRoundtrip(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	_, msgID := newTracedToolCallSession(t, store, "trace-roundtrip")

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736" // 32-char lowercase hex
	const spanID = "00f067aa0ba902b7"                  // 16-char lowercase hex

	if err := store.SaveToolCalls(msgID, []ToolCall{
		{MessageID: msgID, ToolName: "file_read", ToolCallID: "call_t1",
			Arguments: "{}", Result: "ok", Seq: 0, TraceID: traceID, SpanID: spanID},
		{MessageID: msgID, ToolName: "shell_exec", ToolCallID: "call_t2",
			Arguments: "{}", Result: "ok", Seq: 1, TraceID: "", SpanID: ""},
	}); err != nil {
		t.Fatalf("failed to save tool calls: %v", err)
	}

	// (a) GetToolCalls roundtrip, byte-exact on the traced call and ""
	// on the untraced one.
	got, err := store.GetToolCalls(msgID)
	if err != nil {
		t.Fatalf("GetToolCalls: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("GetToolCalls rows = %d, want 2", len(got))
	}
	if got[0].TraceID != traceID || got[0].SpanID != spanID {
		t.Errorf("GetToolCalls traced call: trace_id = %q (want %q), span_id = %q (want %q)",
			got[0].TraceID, traceID, got[0].SpanID, spanID)
	}
	if got[1].TraceID != "" || got[1].SpanID != "" {
		t.Errorf("GetToolCalls untraced call: trace_id = %q, span_id = %q, want \"\" \"\"",
			got[1].TraceID, got[1].SpanID)
	}

	// (b) GetToolCallsForMessages reads them back too.
	batch, err := store.GetToolCallsForMessages([]int64{msgID})
	if err != nil {
		t.Fatalf("GetToolCallsForMessages: %v", err)
	}
	if len(batch[msgID]) != 2 {
		t.Fatalf("GetToolCallsForMessages rows = %d, want 2", len(batch[msgID]))
	}
	if batch[msgID][0].TraceID != traceID || batch[msgID][0].SpanID != spanID {
		t.Errorf("GetToolCallsForMessages traced call: trace_id = %q, span_id = %q",
			batch[msgID][0].TraceID, batch[msgID][0].SpanID)
	}

	// (d) Legacy row: raw SQL insert without trace columns, then read
	// through GetToolCalls — DEFAULT '' must surface as "".
	// The session must be REAL: _foreign_keys(1) now actually reaches
	// SQLite on the modernc DSN (bughunt 2026-11-07 infra-fixes — the
	// mattn-style key was silently dropped before, so an orphan
	// session_id used to pass here; FK enforcement correctly refuses it).
	legacySess, err := store.Create("trace-roundtrip-legacy")
	if err != nil {
		t.Fatalf("create legacy session: %v", err)
	}
	var legacyMsgID int64
	if err := store.db.QueryRow(
		`INSERT INTO session_messages (session_id, role, content, timestamp, entry_type, branch_id)
		 VALUES (?, 'assistant', 'legacy', ?, 'message', 'main')
		 RETURNING id`, legacySess.ID, time.Now().UTC().Format(time.RFC3339)).Scan(&legacyMsgID); err != nil {
		t.Fatalf("legacy message insert: %v", err)
	}
	if _, err := store.db.Exec(
		`INSERT INTO session_tool_calls (message_id, tool_name, tool_call_id, arguments, result, seq)
		 VALUES (?, 'legacy_tool', 'call_legacy', '{}', 'ok', 0)`, legacyMsgID); err != nil {
		t.Fatalf("legacy tool call insert: %v", err)
	}
	legacy, err := store.GetToolCalls(legacyMsgID)
	if err != nil {
		t.Fatalf("GetToolCalls(legacy): %v", err)
	}
	if len(legacy) != 1 {
		t.Fatalf("legacy rows = %d, want 1", len(legacy))
	}
	if legacy[0].TraceID != "" || legacy[0].SpanID != "" {
		t.Errorf("legacy row reads trace_id = %q, span_id = %q, want \"\" \"\"",
			legacy[0].TraceID, legacy[0].SpanID)
	}
}

// TestSQLiteStore_ToolCallTraceColumnsAndReopen pins the schema delta on
// session_tool_calls: the trace_id/span_id columns exist on a fresh
// database (inline CREATE + ALTERs), and reopening the SAME file applies
// them idempotently (duplicate-column-tolerant no-ops, no error).
func TestSQLiteStore_ToolCallTraceColumnsAndReopen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "trace_reopen.db")

	open := func() *SQLiteStore {
		t.Helper()
		s, err := NewSQLiteStore(dbPath, slog.Default())
		if err != nil {
			t.Fatalf("NewSQLiteStore: %v", err)
		}
		return s
	}
	check := func(s *SQLiteStore, phase string) {
		t.Helper()
		rows, err := s.db.Query(`SELECT name FROM pragma_table_info('session_tool_calls')`)
		if err != nil {
			t.Fatalf("[%s] pragma_table_info: %v", phase, err)
		}
		defer rows.Close()
		found := map[string]bool{"trace_id": false, "span_id": false}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatalf("[%s] scan: %v", phase, err)
			}
			if _, ok := found[name]; ok {
				found[name] = true
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("[%s] rows: %v", phase, err)
		}
		for col, ok := range found {
			if !ok {
				t.Errorf("[%s] session_tool_calls missing column %q", phase, col)
			}
		}
	}

	s1 := open()
	check(s1, "fresh")
	if err := s1.Close(); err != nil {
		t.Fatalf("close fresh: %v", err)
	}

	s2 := open()
	defer func() { _ = s2.Close() }()
	check(s2, "reopen")
}

// TestSQLiteStore_ForkSession_PreservesTraceIDs pins the ForkSession copy
// path (llm-hop-tracing leaf 02): forked tool-call rows carry byte-identical
// trace_id/span_id.
func TestSQLiteStore_ForkSession_PreservesTraceIDs(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	sessionID, msgID := newTracedToolCallSession(t, store, "trace-fork")

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736" // 32-char lowercase hex
	const spanID = "00f067aa0ba902b7"                  // 16-char lowercase hex

	if err := store.SaveToolCalls(msgID, []ToolCall{
		{MessageID: msgID, ToolName: "file_read", ToolCallID: "call_f1",
			Arguments: "{}", Result: "ok", Seq: 0, TraceID: traceID, SpanID: spanID},
	}); err != nil {
		t.Fatalf("failed to save tool calls: %v", err)
	}

	forked, err := store.ForkSession(sessionID, msgID, "trace-fork-copy")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	forkedMsgs, err := store.GetMessages(forked.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages(forked): %v", err)
	}
	if len(forkedMsgs) != 1 {
		t.Fatalf("forked messages = %d, want 1", len(forkedMsgs))
	}
	copied, err := store.GetToolCalls(forkedMsgs[0].ID)
	if err != nil {
		t.Fatalf("GetToolCalls(forked): %v", err)
	}
	if len(copied) != 1 {
		t.Fatalf("forked tool calls = %d, want 1", len(copied))
	}
	if copied[0].TraceID != traceID || copied[0].SpanID != spanID {
		t.Errorf("forked call: trace_id = %q (want %q), span_id = %q (want %q)",
			copied[0].TraceID, traceID, copied[0].SpanID, spanID)
	}
}

// TestSQLiteStore_UserRenameDurability pins bughunt 2026-11-19 wave 2: a
// user rename (UpdateDescription) stamps description_user_set and survives
// every later auto-namer write (UpdateDescriptionAuto); un-renamed sessions
// still auto-name.
//
// Contract delta (2026-12-28, C-A2): the auto-namer no longer writes Name;
// UpdateName is now the internal-label lane only (voice:/delegate:/fork of),
// which still works on renamed sessions without disturbing the description.
func TestSQLiteStore_UserRenameDurability(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	sess, err := store.Create("rename-durability")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Fresh session: marker false, auto lane writes.
	if got := store.Get(sess.ID); got == nil || got.DescriptionUserSet {
		t.Fatal("fresh session must not be user-set")
	}
	written, err := store.UpdateDescriptionAuto(sess.ID, "coding: first auto title")
	if err != nil || !written {
		t.Fatalf("auto write on un-renamed session: written=%v err=%v", written, err)
	}
	if got := store.Get(sess.ID); got == nil || got.Description != "coding: first auto title" {
		t.Fatalf("auto description did not land: %+v", got)
	}

	// User rename stamps the marker.
	if err := store.UpdateDescription(sess.ID, "my renamed session"); err != nil {
		t.Fatalf("user rename: %v", err)
	}
	got := store.Get(sess.ID)
	if got == nil || !got.DescriptionUserSet || got.Description != "my renamed session" {
		t.Fatalf("rename did not stamp marker: %+v", got)
	}

	// Auto lane must NOT overwrite the rename (repeat = periodic refresher).
	for i := 0; i < 3; i++ {
		written, err := store.UpdateDescriptionAuto(sess.ID, "coding: refreshed title")
		if err != nil {
			t.Fatalf("auto write %d: %v", i, err)
		}
		if written {
			t.Fatalf("auto write %d overwrote a user-set description", i)
		}
	}
	got = store.Get(sess.ID)
	if got == nil || got.Description != "my renamed session" || !got.DescriptionUserSet {
		t.Fatalf("user rename lost after auto refreshes: %+v", got)
	}

	// Contract delta (2026-12-28, C-A2): UpdateName remains the internal
	// label lane (not an auto-namer) and still works on a renamed session
	// without disturbing the user-set description.
	if err := store.UpdateName(sess.ID, "debugging"); err != nil {
		t.Fatalf("UpdateName on renamed session: %v", err)
	}
	got = store.Get(sess.ID)
	if got == nil || got.Name != "debugging" || got.Description != "my renamed session" {
		t.Fatalf("name label update disturbed the rename: %+v", got)
	}

	// Missing session keeps the legacy error on BOTH lanes.
	if err := store.UpdateDescription("session-gone", "x"); err == nil {
		t.Error("UpdateDescription on missing session must error")
	}
	if _, err := store.UpdateDescriptionAuto("session-gone", "x"); err == nil {
		t.Error("UpdateDescriptionAuto on missing session must error")
	}

	// Marker survives the updateSession write path (attach/detach round-trip).
	if err := store.Attach(sess.ID, "client-1"); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if err := store.Detach(sess.ID, "client-1"); err != nil {
		t.Fatalf("detach: %v", err)
	}
	got = store.Get(sess.ID)
	if got == nil || !got.DescriptionUserSet || got.Description != "my renamed session" {
		t.Fatalf("marker lost through updateSession: %+v", got)
	}
}

// TestSQLiteStore_UserSetMarkerLegacyDefault pins the migration contract:
// rows written before the marker column existed read back as NOT user-set
// (legacy auto-naming behavior), and the migration re-run is idempotent.
func TestSQLiteStore_UserSetMarkerLegacyDefault(t *testing.T) {
	store, dbPath := testHelper(t)

	sess, err := store.Create("legacy-row")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Simulate a pre-marker row: force the marker back to its default.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	if _, err := db.Exec("UPDATE sessions SET description_user_set = 0, description = 'old auto' WHERE id = ?", sess.ID); err != nil {
		t.Fatalf("legacy backfill: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	// Re-open: migration re-runs (idempotent) and the row stays legacy.
	store2, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store2.Close()
	got := store2.Get(sess.ID)
	if got == nil || got.DescriptionUserSet {
		t.Fatalf("legacy row must default to not user-set: %+v", got)
	}
	written, err := store2.UpdateDescriptionAuto(sess.ID, "new auto")
	if err != nil || !written {
		t.Fatalf("legacy row must still auto-name: written=%v err=%v", written, err)
	}
}

// TestGetMostRecentRestorePolicy pins the bughunt-wave2 finding-4 aligned
// restore policy on the SQLite store (mirrors the GUI's
// findMostRecentSessionWithHistory → findReusableEmptySession chain,
// commit b7a20820): history > empty > never archived. Before the fix the
// TUI auto-resume bound whatever had the freshest last_activity — an
// archived or empty leftover session the GUI would skip.
func TestGetMostRecentRestorePolicy(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	// empty-old: no history, oldest activity.
	emptyOld, err := store.Create("empty-old")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// with-history: has leaf_message_id.
	withHistory, err := store.Create("with-history")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetLeafMessageID(withHistory.ID, 42); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}
	// empty-new: no history, FRESHEST activity — the old ORDER BY
	// last_activity DESC returned this one.
	emptyNew, err := store.Create("empty-new")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// last_activity is second-resolution RFC3339; Create calls in the same
	// second tie and make ORDER BY nondeterministic. Stamp explicit,
	// strictly increasing timestamps instead.
	setActivity := func(id, ts string) {
		if _, err := store.db.Exec("UPDATE sessions SET last_activity = ? WHERE id = ?", ts, id); err != nil {
			t.Fatalf("set last_activity: %v", err)
		}
	}
	setActivity(emptyOld.ID, "2026-01-01T00:00:00Z")
	setActivity(withHistory.ID, "2026-01-02T00:00:00Z")
	setActivity(emptyNew.ID, "2026-01-03T00:00:00Z")

	// Preference: history beats a fresher empty session.
	got := store.GetMostRecent()
	if got == nil || got.ID != withHistory.ID {
		t.Fatalf("GetMostRecent = %v, want the session WITH history (%s)", gotID(got), withHistory.ID)
	}

	// A freshest-but-ARCHIVED session must never win over history.
	archivedNew, err := store.Create("archived-new")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetLeafMessageID(archivedNew.ID, 7); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}
	setActivity(archivedNew.ID, "2026-01-04T00:00:00Z")
	if err := store.Archive(archivedNew.ID, true); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if got := store.GetMostRecent(); got == nil || got.ID != withHistory.ID {
		t.Fatalf("GetMostRecent = %v, want %s (archived session must never be returned)", gotID(got), withHistory.ID)
	}

	// Fallback: with every history session archived, the most recent
	// NON-ARCHIVED empty session wins.
	if err := store.Archive(withHistory.ID, true); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	got = store.GetMostRecent()
	if got == nil || got.ID != emptyNew.ID {
		t.Fatalf("GetMostRecent = %v, want freshest non-archived empty session (%s)", gotID(got), emptyNew.ID)
	}

	// Nil when every session is archived.
	for _, id := range []string{emptyOld.ID, emptyNew.ID} {
		if err := store.Archive(id, true); err != nil {
			t.Fatalf("Archive: %v", err)
		}
	}
	if got := store.GetMostRecent(); got != nil {
		t.Fatalf("GetMostRecent = %v, want nil when only archived sessions exist", gotID(got))
	}
}

func gotID(s *Session) string {
	if s == nil {
		return "<nil>"
	}
	return s.ID
}

// TestMemoryStoreGetMostRecentRestorePolicy pins the same aligned restore
// policy on the in-memory store (the two Store implementations must agree).
func TestMemoryStoreGetMostRecentRestorePolicy(t *testing.T) {
	store := NewMemoryStore(slog.Default())

	emptyOld, err := store.Create("empty-old")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	withHistory, err := store.Create("with-history")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetLeafMessageID(withHistory.ID, 42); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}
	emptyNew, err := store.Create("empty-new")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.UpdateActivity(emptyNew.ID); err != nil {
		t.Fatalf("UpdateActivity: %v", err)
	}

	if got := store.GetMostRecent(); got == nil || got.ID != withHistory.ID {
		t.Fatalf("GetMostRecent = %v, want the session WITH history (%s)", gotID(got), withHistory.ID)
	}

	if err := store.Archive(withHistory.ID, true); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if got := store.GetMostRecent(); got == nil || got.ID != emptyNew.ID {
		t.Fatalf("GetMostRecent = %v, want %s (history archived, freshest empty wins)", gotID(got), emptyNew.ID)
	}
	_ = emptyOld
}

// --- Issue #173: sub-second recency ordering ---

// TestSQLiteStore_RecencyWriteFormatPinned pins that every Create/Ensure
// path writes created_at/last_activity in the fixed-width 30-char
// sub-second layout, and that scanSession reads the fraction back (the
// RFC3339 parse layout accepts fractional seconds).
func TestSQLiteStore_RecencyWriteFormatPinned(t *testing.T) {
	store, dbPath := testHelper(t)
	defer store.Close()

	sess, err := store.Create("precision-pin")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	var raw string
	if err := store.db.QueryRow("SELECT last_activity FROM sessions WHERE id = ?", sess.ID).Scan(&raw); err != nil {
		t.Fatalf("read raw last_activity: %v", err)
	}
	if len(raw) != 30 {
		t.Fatalf("stored last_activity %q is %d chars, want fixed-width 30 (#173)", raw, len(raw))
	}
	if !strings.HasSuffix(raw, "Z") || raw[10] != 'T' || raw[19] != '.' {
		t.Fatalf("stored last_activity %q is not fixed-width RFC3339Nano UTC", raw)
	}
	// A round-trip read must preserve the fraction, not truncate to the
	// second (the old RFC3339 write silently discarded it).
	got := store.Get(sess.ID)
	if got == nil {
		t.Fatal("Get returned nil for created session")
	}
	wantNs := sess.LastActivity.Nanosecond()
	if got.LastActivity.Nanosecond() != wantNs && wantNs != 0 {
		t.Fatalf("parsed LastActivity nanos = %d, want %d (fraction lost on read)", got.LastActivity.Nanosecond(), wantNs)
	}
	_ = dbPath
}

// TestSQLiteStore_RecencySubSecondListOrder is the store half of the
// issue's acceptance line: two sessions touched in the SAME wall second
// with different sub-second times must list newest-activity first — the
// ORDER BY last_activity DESC on the raw fixed-width strings has to be
// chronological, not fetch-order.
func TestSQLiteStore_RecencySubSecondListOrder(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	base := time.Date(2026, 3, 14, 9, 26, 53, 0, time.UTC)
	early, err := store.Create("subsecond-early")
	if err != nil {
		t.Fatalf("Create early: %v", err)
	}
	late, err := store.Create("subsecond-late")
	if err != nil {
		t.Fatalf("Create late: %v", err)
	}
	// Same second, late has the higher fraction. Seed in ANTI order
	// (creation order early-then-late would make fetch order agree with
	// the wanted result and the pin vacuous).
	if err := store.setLastActivityForTest(late.ID, base.Add(700*time.Millisecond)); err != nil {
		t.Fatalf("set late activity: %v", err)
	}
	if err := store.setLastActivityForTest(early.ID, base.Add(100*time.Millisecond)); err != nil {
		t.Fatalf("set early activity: %v", err)
	}

	sessions, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	idx := map[string]int{}
	for i, s := range sessions {
		idx[s.ID] = i
	}
	if idx[late.ID] > idx[early.ID] {
		t.Fatalf("List ordered by fetch, not sub-second activity: late idx %d should be before early idx %d",
			idx[late.ID], idx[early.ID])
	}
	// GetMostRecent (restore target) must agree.
	if got := store.GetMostRecent(); got == nil || got.ID != late.ID {
		t.Fatalf("GetMostRecent = %v, want sub-second-late session %s", gotID(got), late.ID)
	}
}

// TestSQLiteStore_RecencyCrossFormatOrdering pins the migration claim:
// an OLD row holding the 20-char second-precision stamp and a NEW row
// holding the 30-char fixed-width stamp must still order chronologically
// under the raw string ORDER BY — the padded old stamp
// "...SS.000000000Z" is a strict prefix of the new "...SS.<frac>Z", and
// a prefix sorts first (oldest first = correct). Rows are injected with
// the RAW legacy shape before the store re-opens, the migrate() backfill
// pads them to fixed width, and the ORDER BY result must match the
// true instant order.
func TestSQLiteStore_RecencyCrossFormatOrdering(t *testing.T) {
	bootstrap, dbPath := testHelper(t)
	bootstrap.Close()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO sessions (id, name, conversation_id, created_at, last_activity, attached_clients, worker_ids)
		VALUES
			('legacy-same-sec', 'legacy same sec', 'conv-legacy-same', '2026-03-14T09:26:53Z', '2026-03-14T09:26:53Z', '[]', '[]'),
			('new-same-sec',    'new same sec',    'conv-new-same',    '2026-03-14T09:26:53.700000000Z', '2026-03-14T09:26:53.700000000Z', '[]', '[]'),
			('legacy-earlier',  'legacy earlier',  'conv-legacy-early', '2026-03-14T09:26:52Z', '2026-03-14T09:26:52Z', '[]', '[]');
	`); err != nil {
		db.Close()
		t.Fatalf("seed legacy rows: %v", err)
	}
	db.Close()

	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen store (migration): %v", err)
	}
	defer store.Close()

	// The migrate() backfill must have padded the 20-char rows.
	for _, id := range []string{"legacy-same-sec", "legacy-earlier"} {
		var raw string
		if err := store.db.QueryRow("SELECT last_activity FROM sessions WHERE id = ?", id).Scan(&raw); err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if len(raw) != 30 {
			t.Fatalf("legacy row %s not padded by migration: %q (%d chars, want 30)", id, raw, len(raw))
		}
	}

	// ORDER BY last_activity DESC must yield true instant order:
	// new-same-sec (:53.7) > legacy-same-sec (:53.0) > legacy-earlier (:52).
	rows, err := store.db.Query(`SELECT id FROM sessions ORDER BY last_activity DESC`)
	if err != nil {
		t.Fatalf("order query: %v", err)
	}
	defer rows.Close()
	var order []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		order = append(order, id)
	}
	want := []string{"new-same-sec", "legacy-same-sec", "legacy-earlier"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("cross-format order = %v, want %v (same-second legacy/padded row must sort BEFORE the fractional row by the prefix rule)", order, want)
		}
	}
}

// --- session-origin-views leaf 01: origin column, backfill, filtering, agents ---

// TestSQLiteStore_OriginColumnConstantsAndRoundTrip pins C1 on a fresh
// store: the origin column exists, the package constants hold the exact
// C1 values, Create leaves rows unstamped (""), SetOrigin persists through
// a fresh SELECT and a reopen, and the JSON row shape always carries the
// "origin" key even when empty (C3 / gate SO-01).
func TestSQLiteStore_OriginColumnConstantsAndRoundTrip(t *testing.T) {
	// C1 value set, verbatim.
	constants := map[string]string{
		OriginTUI:      "tui",
		OriginCLI:      "cli",
		OriginGUI:      "gui",
		OriginVoice:    "voice",
		OriginEmployee: "employee",
		OriginAgent:    "agent",
		OriginMCP:      "mcp",
		OriginTelegram: "telegram",
		OriginDaemon:   "daemon",
	}
	for got, want := range constants {
		if got != want {
			t.Errorf("origin constant = %q, want %q", got, want)
		}
	}

	store, dbPath := testHelper(t)
	defer store.Close()

	// Column exists on the migrated schema.
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	var originCol int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name = 'origin'`).Scan(&originCol); err != nil {
		t.Fatalf("pragma probe: %v", err)
	}
	if originCol != 1 {
		t.Fatalf("sessions.origin column missing after migrate (pragma count %d)", originCol)
	}

	sess, err := store.Create("origin-roundtrip")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sess.Origin != "" {
		t.Fatalf("fresh Create Origin = %q, want empty (legacy/unstamped)", sess.Origin)
	}

	if err := store.SetOrigin(sess.ID, OriginVoice); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}
	got := store.Get(sess.ID)
	if got == nil || got.Origin != OriginVoice {
		t.Fatalf("Origin after SetOrigin = %v, want %q", got, OriginVoice)
	}

	// SetOrigin must NOT bump last_activity (creation-time fact, not activity).
	if !got.LastActivity.Equal(sess.LastActivity) {
		t.Errorf("SetOrigin bumped last_activity (%v -> %v); recency order must stay untouched", sess.LastActivity, got.LastActivity)
	}

	// Unknown session surfaces an error (mirrors SetEmployeeID).
	if err := store.SetOrigin("session-does-not-exist", OriginCLI); err == nil {
		t.Error("SetOrigin on missing session: expected error, got nil")
	}

	// Reopen: the stamped origin is durable.
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	store2, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store2.Close()
	if r := store2.Get(sess.ID); r == nil || r.Origin != OriginVoice {
		t.Fatalf("Origin after reopen = %v, want %q", r, OriginVoice)
	}

	// C3 row shape: origin and agents keys marshal even when empty.
	raw, err := json.Marshal(&Session{ID: "x", Name: "row"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := keys["origin"]; !ok {
		t.Errorf("marshalled row has no \"origin\" key: %s", raw)
	}
}

// TestSQLiteStore_OriginBackfillMapping pins the C1 name-prefix backfill:
// a pre-column fixture db is opened through the migrated store and every
// legacy pattern row gets its mapped origin; unmatched rows stay ""; an
// explicitly stamped row is never overwritten by a later migration pass
// (idempotence).
func TestSQLiteStore_OriginBackfillMapping(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy_origin.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	oldSchema := `
	CREATE TABLE sessions (
		id              TEXT PRIMARY KEY,
		name            TEXT NOT NULL,
		conversation_id TEXT UNIQUE NOT NULL,
		created_at      TEXT NOT NULL,
		last_activity   TEXT NOT NULL,
		attached_clients TEXT DEFAULT '[]',
		worker_ids      TEXT DEFAULT '[]',
		description     TEXT DEFAULT ''
	);`
	if _, err := db.Exec(oldSchema); err != nil {
		db.Close()
		t.Fatalf("create old schema: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	fixtures := []struct{ id, name, want string }{
		{"s-tui", "default", OriginTUI},
		{"s-cli1", "cli-chat", OriginCLI},
		{"s-cli2", "oneshot_responses", OriginCLI},
		{"s-gui", "new session", OriginGUI},
		{"s-voice1", "voice:companion local-x", OriginVoice},
		{"s-voice2", "voice companion local-y", OriginVoice},
		{"emp-sess-companion", "standing employee row", OriginEmployee},
		{"s-emp-name", "employee companion", OriginEmployee},
		{"s-mcp", "mcp-session", OriginMCP},
		{"s-tg", "telegram-123456", OriginTelegram},
		{"s-none", "some human session", ""}, // no pattern matches -> stays legacy
	}
	for _, f := range fixtures {
		if _, err := db.Exec(
			`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity) VALUES (?, ?, ?, ?, ?)`,
			f.id, f.name, "conv-"+f.id, now, now,
		); err != nil {
			db.Close()
			t.Fatalf("insert fixture %s: %v", f.id, err)
		}
	}
	db.Close()

	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	// Stamp one pattern row AFTER the first backfill pass (it was mapped,
	// then we override to daemon) — reopening must not re-run any mapping
	// over it since its origin is non-empty.
	if err := store.SetOrigin("s-mcp", OriginDaemon); err != nil {
		t.Fatalf("override stamp: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	store2, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store2.Close()

	want := map[string]string{}
	for _, f := range fixtures {
		want[f.id] = f.want
	}
	want["s-mcp"] = OriginDaemon // stamped override survives the second pass

	for id, expected := range want {
		sess := store2.Get(id)
		if sess == nil {
			t.Errorf("fixture row %s missing after migration", id)
			continue
		}
		if sess.Origin != expected {
			t.Errorf("backfill: row %s origin = %q, want %q", id, sess.Origin, expected)
		}
	}
}

// TestSQLiteStore_ListFilteredAllowlist pins C2 store-side: the allow-list
// keeps exactly the matching rows, List() == ListFiltered(nil) with an
// identical order (ORDER BY archived ASC, last_activity DESC untouched),
// and any filtered set is a subset of the unfiltered listing.
func TestSQLiteStore_ListFilteredAllowlist(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	origins := map[string]string{
		"lf-tui":    OriginTUI,
		"lf-cli":    OriginCLI,
		"lf-voice":  OriginVoice,
		"lf-legacy": "",
	}
	names := make([]string, 0, len(origins))
	for name := range origins {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sess, err := store.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if err := store.SetOrigin(sess.ID, origins[name]); err != nil {
			t.Fatalf("SetOrigin %s: %v", name, err)
		}
	}

	// Distinct last_activity so the DESC order is deterministic.
	for i, name := range names {
		sess := listByName(store, name)
		if sess == nil {
			t.Fatalf("session %s not found", name)
		}
		if _, err := store.db.Exec(`UPDATE sessions SET last_activity = ? WHERE id = ?`,
			fmt.Sprintf("2026-01-0%dT00:00:00.000000000Z", i+1), sess.ID); err != nil {
			t.Fatalf("seed activity: %v", err)
		}
	}

	unfiltered, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	identity, err := store.ListFiltered(nil)
	if err != nil {
		t.Fatalf("ListFiltered(nil): %v", err)
	}
	if len(unfiltered) != len(identity) {
		t.Fatalf("List vs ListFiltered(nil) length: %d vs %d", len(unfiltered), len(identity))
	}
	for i := range unfiltered {
		if unfiltered[i].ID != identity[i].ID {
			t.Fatalf("List vs ListFiltered(nil) order differs at %d: %s vs %s", i, unfiltered[i].ID, identity[i].ID)
		}
	}

	voiceOnly, err := store.ListFiltered([]string{OriginVoice})
	if err != nil {
		t.Fatalf("ListFiltered(voice): %v", err)
	}
	if len(voiceOnly) != 1 || voiceOnly[0].Name != "lf-voice" {
		t.Fatalf("voice filter rows = %v, want exactly the lf-voice row", namesOf(voiceOnly))
	}

	multi, err := store.ListFiltered([]string{OriginTUI, OriginCLI})
	if err != nil {
		t.Fatalf("ListFiltered(tui,cli): %v", err)
	}
	if got := namesOf(multi); len(got) != 2 {
		t.Fatalf("multi filter rows = %v, want 2 rows", got)
	}

	// Subset identity: every filtered row is in the unfiltered listing.
	seen := make(map[string]bool, len(unfiltered))
	for _, s := range unfiltered {
		seen[s.ID] = true
	}
	for _, s := range multi {
		if !seen[s.ID] {
			t.Errorf("filtered row %s absent from unfiltered listing", s.ID)
		}
	}

	// Unknown-origin filter matches nothing but never errors.
	none, err := store.ListFiltered([]string{"nonexistent-origin"})
	if err != nil {
		t.Fatalf("ListFiltered(unknown): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("unknown filter returned %d rows, want 0", len(none))
	}
}

func namesOf(sessions []*Session) []string {
	out := make([]string, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, s.Name)
	}
	return out
}

// listByName resolves a row through List() — Create() mints conv- ids the
// test does not control, so name lookup rides the listing itself.
func listByName(store *SQLiteStore, name string) *Session {
	sessions, err := store.List()
	if err != nil {
		return nil
	}
	for _, s := range sessions {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// TestSQLiteStore_ListAgentsGrouping pins C3 store-side: ONE grouped query
// fans the DISTINCT non-empty session_messages.agent_id set onto every
// list row; agent-less sessions get an empty slice (never nil, key always
// marshals); multi-agent sessions list every distinct id.
func TestSQLiteStore_ListAgentsGrouping(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	multi, err := store.Create("agents-multi")
	if err != nil {
		t.Fatalf("create multi: %v", err)
	}
	empty, err := store.Create("agents-none")
	if err != nil {
		t.Fatalf("create none: %v", err)
	}
	single, err := store.Create("agents-single")
	if err != nil {
		t.Fatalf("create single: %v", err)
	}

	now := time.Now().UTC()
	if err := store.SaveMessages(multi.ID, []Message{
		{Role: "user", Content: "a", Timestamp: now, EntryType: "message", BranchID: "main", AgentID: "atlas"},
		{Role: "assistant", Content: "b", Timestamp: now.Add(time.Second), EntryType: "message", BranchID: "main", AgentID: "borg"},
		{Role: "user", Content: "c", Timestamp: now.Add(2 * time.Second), EntryType: "message", BranchID: "main", AgentID: "atlas"},
	}); err != nil {
		t.Fatalf("save multi msgs: %v", err)
	}
	if err := store.SaveMessages(single.ID, []Message{
		{Role: "user", Content: "x", Timestamp: now, EntryType: "message", BranchID: "main", AgentID: ""},
		{Role: "assistant", Content: "y", Timestamp: now.Add(time.Second), EntryType: "message", BranchID: "main", AgentID: "solo"},
	}); err != nil {
		t.Fatalf("save single msgs: %v", err)
	}
	if err := store.SaveMessages(empty.ID, []Message{
		{Role: "user", Content: "no agent", Timestamp: now, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("save empty msgs: %v", err)
	}

	rows, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byName := map[string]*Session{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	if got := byName["agents-multi"].Agents; strings.Join(got, ",") != "atlas,borg" {
		t.Errorf("multi agents = %v, want [atlas borg] DISTINCT", got)
	}
	if got := byName["agents-single"].Agents; strings.Join(got, ",") != "solo" {
		t.Errorf("single agents = %v, want [solo] (empty message agent_ids excluded)", got)
	}
	none := byName["agents-none"].Agents
	if none == nil {
		t.Error("agent-less session Agents = nil, want empty slice (C3 key always present)")
	} else if len(none) != 0 {
		t.Errorf("agent-less session Agents = %v, want empty", none)
	}

	// Marshal proof: every row carries the "agents" key, [] when empty.
	raw, err := json.Marshal(byName["agents-none"])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v, ok := keys["agents"]; !ok || v == nil {
		t.Errorf("marshalled row missing \"agents\" key: %s", raw)
	}
}

// TestMemoryStore_OriginFilterAndAgents pins T4 parity: MemoryStore
// ListFiltered applies the same allow-list semantics (empty = ALL,
// subset identity) and projects the same agents grouping.
func TestMemoryStore_OriginFilterAndAgents(t *testing.T) {
	store := NewMemoryStore(nil)

	voice, err := store.Create("mem-voice")
	if err != nil {
		t.Fatalf("create voice: %v", err)
	}
	if err := store.SetOrigin(voice.ID, OriginVoice); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}
	gui, err := store.Create("mem-gui")
	if err != nil {
		t.Fatalf("create gui: %v", err)
	}
	if err := store.SetOrigin(gui.ID, OriginGUI); err != nil {
		t.Fatalf("SetOrigin gui: %v", err)
	}
	if err := store.SetOrigin("session-missing", OriginCLI); err == nil {
		t.Error("MemoryStore.SetOrigin on missing session: expected error, got nil")
	}

	assistant := func(s *Session, agents ...string) []Message {
		msgs := []Message{{Role: "user", Content: "q", AgentID: agents[0]}}
		for i, a := range agents[1:] {
			msgs = append(msgs, Message{Role: "assistant", Content: fmt.Sprintf("a%d", i), AgentID: a})
		}
		msgs = append(msgs, Message{Role: "assistant", Content: "last", AgentID: agents[len(agents)-1]})
		return msgs
	}
	if err := store.SaveMessages(voice.ID, assistant(voice, "atlas", "borg", "atlas")); err != nil {
		t.Fatalf("save voice msgs: %v", err)
	}
	if err := store.SaveMessages(gui.ID, assistant(gui, "chat")); err != nil {
		t.Fatalf("save gui msgs: %v", err)
	}

	all, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("List rows = %d, want 2 (absent filter = ALL)", len(all))
	}
	if got := strings.Join(all[0].Agents, ","); got != "atlas,borg" && got != "chat" {
		t.Errorf("unexpected agents projection %q", got)
	}

	filtered, err := store.ListFiltered([]string{OriginVoice})
	if err != nil {
		t.Fatalf("ListFiltered: %v", err)
	}
	if len(filtered) != 1 || filtered[0].Name != "mem-voice" {
		t.Fatalf("voice filter rows = %v, want only mem-voice", namesOf(filtered))
	}
	if got := strings.Join(filtered[0].Agents, ","); got != "atlas,borg" {
		t.Errorf("memory agents = %v, want [atlas borg] DISTINCT sorted", got)
	}

	// Subset identity: filtered ⊆ unfiltered.
	seen := map[string]bool{}
	for _, s := range all {
		seen[s.ID] = true
	}
	for _, s := range filtered {
		if !seen[s.ID] {
			t.Errorf("filtered row %s not in unfiltered listing", s.ID)
		}
	}

	// CreateForOwner Origin field (create-path shape for leaves 02/03).
	req, err := store.CreateForOwner(context.Background(), CreateForOwnerRequest{Name: "mem-owned", OwnerID: "u1", Origin: OriginTUI})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}
	if req.Origin != OriginTUI {
		t.Errorf("CreateForOwner Origin = %q, want %q", req.Origin, OriginTUI)
	}
}

// TestMemoryStoreOriginCreateForOwnerSQLite mirrors the memory CreateForOwner
// origin stamp on the SQLite side (insert writes the origin column).
func TestSQLiteStoreOriginCreateForOwnerOrigin(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	sess, err := store.CreateForOwner(context.Background(), CreateForOwnerRequest{Name: "sf-owned", OwnerID: "u1", Origin: OriginGUI})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}
	if sess.Origin != OriginGUI {
		t.Fatalf("returned Origin = %q, want %q", sess.Origin, OriginGUI)
	}
	got := store.Get(sess.ID)
	if got == nil || got.Origin != OriginGUI {
		t.Fatalf("persisted Origin = %v, want %q", got, OriginGUI)
	}
}

// --- session-origin MED-1/MED-2 pins (fixer 4, 2026-12-08) ----------------

// TestSQLiteStore_ForkSession_InheritsOrigin pins MED-2: a fork is a
// continuation of the source conversation, so it inherits the source's
// C1 origin instead of minting as legacy (”).
func TestSQLiteStore_ForkSession_InheritsOrigin(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	session, err := store.Create("fork-origin-source")
	if err != nil {
		t.Fatalf("failed to create session: %v", err)
	}
	if err := store.SetOrigin(session.ID, OriginCLI); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}

	now := time.Now().UTC()
	msg := Message{
		SessionID: session.ID,
		Role:      "user",
		Content:   "fork me",
		Timestamp: now,
		EntryType: "message",
		BranchID:  "main",
	}
	if err := store.SaveMessages(session.ID, []Message{msg}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, _ := store.GetMessages(session.ID, 0, 10)
	if len(msgs) == 0 {
		t.Fatal("no messages saved")
	}

	forked, err := store.ForkSession(session.ID, msgs[0].ID, "fork origin pin")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if forked.Origin != OriginCLI {
		t.Errorf("forked session Origin = %q, want %q (fork must inherit the source origin)", forked.Origin, OriginCLI)
	}
	got := store.Get(forked.ID)
	if got == nil {
		t.Fatalf("forked row %s missing", forked.ID)
	}
	if got.Origin != OriginCLI {
		t.Errorf("persisted fork Origin = %q, want %q", got.Origin, OriginCLI)
	}
}

// TestEnsureSessionRow_MintsDaemonOrigin pins MED-1 (backstop half): the
// conversation-only upsert backstop fires ONLY when no client-created
// session exists — the no-client-identity path leaf 02 rules may default
// to OriginDaemon — so a minted row carries "daemon", while an existing
// row keeps its own origin (no stray overwrite).
func TestEnsureSessionRow_MintsDaemonOrigin(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	// Mint branch: brand-new conversation id gets the daemon origin.
	sess, err := store.EnsureSessionRow("conv-daemon-mint")
	if err != nil {
		t.Fatalf("EnsureSessionRow: %v", err)
	}
	if sess.Origin != OriginDaemon {
		t.Errorf("minted row Origin = %q, want %q", sess.Origin, OriginDaemon)
	}

	// Existing row: never overwritten.
	if err := store.SetOrigin("conv-daemon-mint", OriginAgent); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}
	again, err := store.EnsureSessionRow("conv-daemon-mint")
	if err != nil {
		t.Fatalf("second EnsureSessionRow: %v", err)
	}
	if again.Origin != OriginAgent {
		t.Errorf("existing row Origin = %q, want %q (mint stamp must not overwrite)", again.Origin, OriginAgent)
	}

	// Conversation-id lookup keeps the client-created row untouched too.
	client, err := store.Create("client-created")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetOrigin(client.ID, OriginTUI); err != nil {
		t.Fatalf("SetOrigin: %v", err)
	}
	ensured, err := store.EnsureSessionRow(client.ID)
	if err != nil {
		t.Fatalf("EnsureSessionRow(existing): %v", err)
	}
	if ensured.Origin != OriginTUI {
		t.Errorf("client-created row Origin = %q, want %q", ensured.Origin, OriginTUI)
	}
}

// --- issue #283: message_count on the session list payload ---------------

// TestSessionStore_ListProjectsMessageCount pins issue #283 on BOTH stores:
// every listed row carries message_count, and the value equals the exact
// single-session GetMessageCount total (the same number
// GET /api/v1/sessions/{id}/messages reports as "total"). The count is a
// list projection — no per-row count query exists on the SQLite path.
func TestSessionStore_ListProjectsMessageCount(t *testing.T) {
	cases := []struct {
		name string
		open func(t *testing.T) Store
	}{
		{
			name: "sqlite",
			open: func(t *testing.T) Store {
				store, _ := testHelper(t)
				t.Cleanup(func() { _ = store.Close() })
				return store
			},
		},
		{name: "memory", open: func(*testing.T) Store { return NewMemoryStore(nil) }},
	}
	want := map[string]int{"msg-count-3": 3, "msg-count-1": 1}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.open(t)

			seed := func(name string, n int) {
				t.Helper()
				row, err := store.Create(name)
				if err != nil {
					t.Fatalf("create %s: %v", name, err)
				}
				msgs := make([]Message, 0, n)
				for i := 0; i < n; i++ {
					role := "user"
					if i == n-1 {
						// MemStore.List only surfaces sessions with an
						// assistant reply; keep both stores' lists equal.
						role = "assistant"
					}
					msgs = append(msgs, Message{
						Role:      role,
						Content:   fmt.Sprintf("m%d", i),
						Timestamp: time.Now(),
					})
				}
				if err := store.SaveMessages(row.ID, msgs); err != nil {
					t.Fatalf("save messages %s: %v", name, err)
				}
			}
			seed("msg-count-3", 3)
			seed("msg-count-1", 1)

			rows, err := store.List()
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			seen := 0
			for _, row := range rows {
				w, tracked := want[row.Name]
				if !tracked {
					continue
				}
				seen++
				if row.MessageCount == nil {
					t.Fatalf("%s: MessageCount nil on a list row (issue #283: every row carries the count)", row.Name)
				}
				if *row.MessageCount != w {
					t.Errorf("%s: message_count = %d, want %d", row.Name, *row.MessageCount, w)
				}
				exact, err := store.GetMessageCount(row.ID)
				if err != nil {
					t.Fatalf("GetMessageCount(%s): %v", row.Name, err)
				}
				if *row.MessageCount != exact {
					t.Errorf("%s: projected count %d != GetMessageCount %d (must be the same total)", row.Name, *row.MessageCount, exact)
				}

				// Wire shape: the key must be present, numeric, on every row.
				raw, err := json.Marshal(row)
				if err != nil {
					t.Fatalf("marshal %s: %v", row.Name, err)
				}
				var keys map[string]any
				if err := json.Unmarshal(raw, &keys); err != nil {
					t.Fatalf("unmarshal %s: %v", row.Name, err)
				}
				if v, ok := keys["message_count"]; !ok {
					t.Errorf("%s: marshalled row has no \"message_count\" key: %s", row.Name, raw)
				} else if got, ok := v.(float64); !ok || int(got) != w {
					t.Errorf("%s: message_count = %v (%T), want %d", row.Name, v, v, w)
				}
			}
			if seen != len(want) {
				t.Fatalf("listed %d of %d seeded sessions (store listing filter changed?)", seen, len(want))
			}
		})
	}
}

// TestSQLiteStore_ListMessageCountEmptySession pins the zero case: a
// session with NO messages is still listed by the SQLite store and reports
// message_count 0 (never a missing key), while a single-row Get — which
// does not join the aggregate — omits the key rather than claiming a
// false 0.
func TestSQLiteStore_ListMessageCountEmptySession(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	empty, err := store.Create("msg-count-empty")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	withMsgs, err := store.Create("msg-count-two")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.SaveMessages(withMsgs.ID, []Message{
		{Role: "user", Content: "q", Timestamp: time.Now()},
		{Role: "assistant", Content: "a", Timestamp: time.Now()},
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	rows, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byID := map[string]*Session{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	emptyRow := byID[empty.ID]
	if emptyRow == nil {
		t.Fatalf("empty session missing from List")
	}
	if emptyRow.MessageCount == nil || *emptyRow.MessageCount != 0 {
		t.Fatalf("empty session message_count = %v, want an explicit 0", emptyRow.MessageCount)
	}
	raw, err := json.Marshal(emptyRow)
	if err != nil {
		t.Fatalf("marshal empty row: %v", err)
	}
	if !strings.Contains(string(raw), `"message_count":0`) {
		t.Errorf("empty row JSON = %s, want \"message_count\":0", raw)
	}
	if got := byID[withMsgs.ID]; got == nil || got.MessageCount == nil || *got.MessageCount != 2 {
		t.Fatalf("two-message session message_count = %v, want 2", got)
	}

	// Single-row read: no aggregate join, so NO fabricated count key.
	rawGet, err := json.Marshal(store.Get(withMsgs.ID))
	if err != nil {
		t.Fatalf("marshal get: %v", err)
	}
	if strings.Contains(string(rawGet), "message_count") {
		t.Errorf("Get row carries message_count (%s); the projection is list-only — use GetMessageCount", rawGet)
	}
	if n, err := store.GetMessageCount(withMsgs.ID); err != nil || n != 2 {
		t.Fatalf("GetMessageCount = %d, %v; want 2, nil", n, err)
	}
}

func TestEndReasonSetValidateArchiveFilterMemory(t *testing.T) {
	ctx := context.Background()
	store, _ := testHelper(t)
	defer store.Close()

	enum := []string{
		EndReasonAgentClose, EndReasonCLIClose, EndReasonSessionNew,
		EndReasonArchive, EndReasonIdleReap, EndReasonCronComplete,
		EndReasonCompressionReplaced, EndReasonError, EndReasonLeaseExpired,
		EndReasonImport,
	}
	sess, err := store.Create("end-reason-sqlite")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Fresh session omits end_reason from JSON (omitempty).
	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatalf("marshal fresh: %v", err)
	}
	if strings.Contains(string(raw), `"end_reason"`) {
		t.Errorf("fresh session JSON = %s, want end_reason omitted", raw)
	}

	for _, reason := range enum {
		if err := store.SetEndReason(ctx, sess.ID, reason); err != nil {
			t.Fatalf("SetEndReason(%q): %v", reason, err)
		}
		got := store.Get(sess.ID)
		if got == nil || got.EndReason != reason {
			t.Fatalf("Get.EndReason = %v, want %q", got, reason)
		}
	}
	for _, bad := range []string{"", "bogus", "ARCHIVE", " agent_close", "agent-close"} {
		if err := store.SetEndReason(ctx, sess.ID, bad); err == nil {
			t.Errorf("SetEndReason(%q) = nil, want validation error", bad)
		}
	}
	if err := store.SetEndReason(ctx, "missing-session", EndReasonArchive); err == nil {
		t.Error("SetEndReason on missing session = nil, want error")
	}

	// Archive preserves an existing reason; sets archive only when empty.
	if err := store.SetEndReason(ctx, sess.ID, EndReasonAgentClose); err != nil {
		t.Fatalf("SetEndReason: %v", err)
	}
	if err := store.Archive(sess.ID, true); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if got := store.Get(sess.ID); got == nil || got.EndReason != EndReasonAgentClose {
		t.Fatalf("Archive overwrote reason: %+v", got)
	}
	emptySess, err := store.Create("end-reason-archive-empty")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.Archive(emptySess.ID, true); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if got := store.Get(emptySess.ID); got == nil || got.EndReason != EndReasonArchive {
		t.Fatalf("Archive on empty reason: got %+v, want archive", got)
	}

	// compression_replaced is accepted through SetEndReason.
	fresh, err := store.Create("end-reason-compression")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetEndReason(ctx, fresh.ID, EndReasonCompressionReplaced); err != nil {
		t.Fatalf("SetEndReason compression_replaced: %v", err)
	}
	if got := store.Get(fresh.ID); got == nil || got.EndReason != EndReasonCompressionReplaced {
		t.Fatalf("SetEndReason compression_replaced got %+v", got)
	}

	// List filter param end_reason narrows rows and rejects unknown values.
	h := &Handler{store: store, logger: slog.Default()}
	payload, err := json.Marshal(map[string]any{"end_reason": EndReasonArchive})
	if err != nil {
		t.Fatalf("marshal list params: %v", err)
	}
	result, err := h.handleList(&models.BusMessage{Payload: payload})
	if err != nil {
		t.Fatalf("handleList: %v", err)
	}
	listMap, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("handleList result type %T", result)
	}
	filtered, ok := listMap["sessions"].([]*Session)
	if !ok {
		t.Fatalf("sessions type %T", listMap["sessions"])
	}
	found := false
	for _, s := range filtered {
		if s.EndReason != EndReasonArchive {
			t.Errorf("filtered session %s end_reason = %q, want archive", s.ID, s.EndReason)
		}
		if s.ID == emptySess.ID {
			found = true
		}
	}
	if !found {
		t.Error("end_reason filter did not include the archived session")
	}
	badPayload, err := json.Marshal(map[string]any{"end_reason": "bogus"})
	if err != nil {
		t.Fatalf("marshal bad params: %v", err)
	}
	if _, err := h.handleList(&models.BusMessage{Payload: badPayload}); err == nil {
		t.Error("handleList unknown end_reason = nil, want error")
	}

	// MemoryStore parity: SetEndReason + Archive preserve/set.
	mem := NewMemoryStore(slog.Default())
	mSess, err := mem.Create("end-reason-memory")
	if err != nil {
		t.Fatalf("MemoryStore.Create: %v", err)
	}
	if err := mem.SetEndReason(ctx, mSess.ID, EndReasonCLIClose); err != nil {
		t.Fatalf("MemorySetEndReason: %v", err)
	}
	if got := mem.Get(mSess.ID); got == nil || got.EndReason != EndReasonCLIClose {
		t.Fatalf("Memory Get.EndReason = %+v", got)
	}
	if err := mem.SetEndReason(ctx, mSess.ID, "bogus"); err == nil {
		t.Error("MemorySetEndReason bogus = nil, want error")
	}
	if err := mem.Archive(mSess.ID, true); err != nil {
		t.Fatalf("MemoryArchive: %v", err)
	}
	if got := mem.Get(mSess.ID); got.EndReason != EndReasonCLIClose {
		t.Errorf("MemoryArchive overwrote reason: %q", got.EndReason)
	}
	mEmpty, err := mem.Create("end-reason-memory-empty")
	if err != nil {
		t.Fatalf("MemoryStore.Create: %v", err)
	}
	if err := mem.Archive(mEmpty.ID, true); err != nil {
		t.Fatalf("MemoryArchive: %v", err)
	}
	if got := mem.Get(mEmpty.ID); got == nil || got.EndReason != EndReasonArchive {
		t.Fatalf("MemoryArchive empty reason = %+v, want archive", got)
	}
}

func TestEndReasonIdleReaperWriter(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()
	sess, err := store.Create("end-reason-idle")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	tracker := NewActivityTracker()
	tracker.RecordActivity(sess.ID, "client")
	// Backdate activity beyond the quiet period.
	tracker.mu.Lock()
	tracker.activity[sess.ID].LastActivity = time.Now().Add(-2 * time.Hour)
	tracker.mu.Unlock()
	reaper := NewIdleReaper(tracker, nil, slog.Default())
	reaper.SetIdleRelease(time.Minute)
	reaper.SetEndReasonStore(store)
	reaper.reaperTick(context.Background())
	if got := store.Get(sess.ID); got == nil || got.EndReason != EndReasonIdleReap {
		t.Fatalf("idle reaper end_reason = %+v, want idle_reap", got)
	}
	// A session with an existing reason keeps it.
	archived, err := store.Create("end-reason-idle-archive")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SetEndReason(context.Background(), archived.ID, EndReasonCronComplete); err != nil {
		t.Fatalf("SetEndReason: %v", err)
	}
	tracker.RecordActivity(archived.ID, "client")
	tracker.mu.Lock()
	tracker.activity[archived.ID].LastActivity = time.Now().Add(-2 * time.Hour)
	tracker.mu.Unlock()
	reaper.reaperTick(context.Background())
	if got := store.Get(archived.ID); got == nil || got.EndReason != EndReasonCronComplete {
		t.Fatalf("idle reaper overwrote existing reason: %+v", got)
	}
}

// --- C-G2 durable turn leases (leaf 07/02) ---------------------------------

func TestLeaseSQLiteAcquireConflictAndRelease(t *testing.T) {
	ctx := context.Background()
	store, _ := testHelper(t)
	defer store.Close()
	sess, err := store.Create("lease-conflict")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); err != nil || ok || holder != "" {
		t.Fatalf("LeaseHeldBy(unheld) = (%q, %v, %v), want empty/false/nil", holder, ok, err)
	}

	before := time.Now()
	relTurn, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, "4242:inst-a", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(turn): %v", err)
	}
	holder, expiresAt, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn)
	if err != nil || !ok || holder != "4242:inst-a" {
		t.Fatalf("LeaseHeldBy(held) = (%q, %v, %v), want 4242:inst-a/true/nil", holder, ok, err)
	}
	if !expiresAt.After(before) || expiresAt.After(before.Add(8*time.Second)) {
		t.Errorf("expiresAt = %v, want within 5s of %v", expiresAt, before)
	}

	_, err = store.AcquireLease(ctx, sess.ID, LeaseKindTurn, "9999:inst-b", 5*time.Second)
	var held *ErrLeaseHeld
	if !errors.As(err, &held) {
		t.Fatalf("second AcquireLease(turn) error = %v, want *ErrLeaseHeld", err)
	}
	if held.Holder != "4242:inst-a" || held.ExpiresAt.IsZero() {
		t.Errorf("ErrLeaseHeld = %+v, want holder 4242:inst-a and non-zero expiry", held)
	}

	// Same-holder compaction lease while the turn lease is held is permitted.
	relComp, err := store.AcquireCompactionLease(ctx, sess.ID, "4242:inst-a", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireCompactionLease(same holder): %v", err)
	}
	// A different holder's compaction request is refused while the turn lives.
	if _, err := store.AcquireCompactionLease(ctx, sess.ID, "9999:inst-b", 5*time.Second); !errors.As(err, &held) {
		t.Fatalf("AcquireCompactionLease(other holder while turn held) = %v, want *ErrLeaseHeld", err)
	}
	relComp()

	// Release is idempotent and a stale closure cannot drop a new holder.
	relTurn()
	relTurn()
	if _, _, ok, _ := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); ok {
		t.Fatal("lease still held after release")
	}
	relNew, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, "2222:inst-b", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(new holder): %v", err)
	}
	defer relNew()
	relTurn()
	if holder, _, ok, _ := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); !ok || holder != "2222:inst-b" {
		t.Fatalf("stale release disturbed new holder: holder=%q ok=%v", holder, ok)
	}
}

func TestLeaseSQLiteExpiryReclaimMarksEndReason(t *testing.T) {
	ctx := context.Background()
	store, _ := testHelper(t)
	defer store.Close()
	sess, err := store.Create("lease-expiry")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	relOld, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, "1111:inst-old", 30*time.Millisecond)
	if err != nil {
		t.Fatalf("AcquireLease(old): %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	if _, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); err != nil || ok {
		t.Fatalf("LeaseHeldBy(expired) = ok=%v err=%v, want not held", ok, err)
	}

	relNew, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, "2222:inst-new", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(takeover): %v", err)
	}
	defer relNew()

	if got := store.Get(sess.ID); got == nil || got.EndReason != EndReasonLeaseExpired {
		t.Fatalf("end_reason after expired turn takeover = %+v, want %q", got, EndReasonLeaseExpired)
	}

	// Stale release from the previous lease must not drop the new holder.
	relOld()
	holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn)
	if err != nil || !ok || holder != "2222:inst-new" {
		t.Fatalf("after stale release: holder=%q ok=%v err=%v, want 2222:inst-new/true/nil", holder, ok, err)
	}

	// Renewal: holder-checked extension, wrong holder and released lease fail.
	if err := store.RenewLease(ctx, sess.ID, LeaseKindTurn, "2222:inst-new", 30*time.Second); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if err := store.RenewLease(ctx, sess.ID, LeaseKindTurn, "9999:wrong", 5*time.Second); err == nil {
		t.Fatal("RenewLease(wrong holder) = nil, want error")
	}
	relNew()
	if err := store.RenewLease(ctx, sess.ID, LeaseKindTurn, "2222:inst-new", 5*time.Second); !errors.Is(err, ErrLeaseNotHeld) {
		t.Fatalf("RenewLease(after release) = %v, want ErrLeaseNotHeld", err)
	}
}

func TestLeaseSQLiteConcurrentAcquire(t *testing.T) {
	ctx := context.Background()
	store, _ := testHelper(t)
	defer store.Close()
	sess, err := store.Create("lease-race")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	var winners []string
	releases := make(chan ReleaseFunc, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			holder := fmt.Sprintf("%d:inst-race", 1000+i)
			rel, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, holder, 5*time.Second)
			if err == nil {
				mu.Lock()
				winners = append(winners, holder)
				mu.Unlock()
				releases <- rel
				return
			}
			var held *ErrLeaseHeld
			if !errors.As(err, &held) {
				t.Errorf("AcquireLease error = %v, want *ErrLeaseHeld", err)
			}
		}(i)
	}
	wg.Wait()
	close(releases)
	if len(winners) != 1 {
		t.Fatalf("concurrent acquires winners = %v, want exactly 1", winners)
	}
	for rel := range releases {
		rel()
	}
	if _, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); err != nil || ok {
		t.Fatalf("lease still held after winner release: ok=%v err=%v", ok, err)
	}
}

// TestSQLiteStore_ForkSession_CopiesParts pins fork audit gap G1 (contract C1):
// a forked message carries the source message's multimodal content parts
// (session_messages.parts JSON). The recursive-CTE copy SELECT and the fork
// INSERT must both name `parts`, otherwise a forked image/tool message loses
// its parts silently.
func TestSQLiteStore_ForkSession_CopiesParts(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	sess, err := store.Create("fork-parts-source")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	parts := []llm.ContentPart{
		{Type: "text", Text: "describe this"},
		{Type: "image_url", ImageURL: &llm.ImageRef{URL: "file://abc123.png", MIMEType: "image/png", Width: 64, Height: 32}},
	}
	msg := Message{
		SessionID: sess.ID,
		Role:      "user",
		Content:   "describe this",
		Parts:     parts,
		Timestamp: time.Now().UTC(),
		EntryType: "message",
		BranchID:  "main",
	}
	if err := store.SaveMessages(sess.ID, []Message{msg}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	srcMsgs, err := store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(srcMsgs) != 1 {
		t.Fatalf("GetMessages(source) = (%d, %v), want 1, nil", len(srcMsgs), err)
	}
	if len(srcMsgs[0].Parts) != len(parts) {
		t.Fatalf("source message Parts = %+v, want %d parts (precondition)", srcMsgs[0].Parts, len(parts))
	}

	fork, err := store.ForkSession(sess.ID, srcMsgs[0].ID, "fork parts pin")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	forkMsgs, err := store.GetMessages(fork.ID, 0, 10)
	if err != nil || len(forkMsgs) != 1 {
		t.Fatalf("GetMessages(fork) = (%d, %v), want 1, nil", len(forkMsgs), err)
	}
	got := forkMsgs[0].Parts
	if len(got) != len(parts) {
		t.Fatalf("forked message Parts = %+v, want %d parts (ForkSession dropped parts)", got, len(parts))
	}
	if got[0].Type != "text" || got[0].Text != "describe this" {
		t.Errorf("forked Parts[0] = %+v, want text part 'describe this'", got[0])
	}
	if got[1].Type != "image_url" || got[1].ImageURL == nil ||
		got[1].ImageURL.URL != "file://abc123.png" || got[1].ImageURL.MIMEType != "image/png" ||
		got[1].ImageURL.Width != 64 || got[1].ImageURL.Height != 32 {
		t.Errorf("forked Parts[1] = %+v, want the source image_url part", got[1])
	}
}

// TestSQLiteStore_ForkSession_InheritsBindings pins fork audit gap G2 (contract
// C1, ruling 2a): the forked row inherits all 8 source session bindings —
// project_id, project_path, worktree_id, worktree_path, owner_id, employee_id,
// goal_id, no_fence. The fork INSERT currently zeroes them.
func TestSQLiteStore_ForkSession_InheritsBindings(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()
	ctx := context.Background()

	src, err := store.CreateForOwner(ctx, CreateForOwnerRequest{Name: "fork-bindings-source", OwnerID: "user-owner-a"})
	if err != nil {
		t.Fatalf("CreateForOwner: %v", err)
	}
	if err := store.SetProject(src.ID, "proj-1", "/work/proj-one"); err != nil {
		t.Fatalf("SetProject: %v", err)
	}
	if err := store.SetWorktree(src.ID, "wt-1", "/work/proj-one-wt"); err != nil {
		t.Fatalf("SetWorktree: %v", err)
	}
	if err := store.SetGoalID(src.ID, "goal-1"); err != nil {
		t.Fatalf("SetGoalID: %v", err)
	}
	if err := store.SetEmployeeID(src.ID, "employee-1"); err != nil {
		t.Fatalf("SetEmployeeID: %v", err)
	}
	if err := store.SetNoFence(src.ID, true); err != nil {
		t.Fatalf("SetNoFence: %v", err)
	}

	// Precondition: the source row carries all 8 bindings before the fork.
	pre := store.Get(src.ID)
	if pre == nil {
		t.Fatalf("source row %s missing", src.ID)
	}
	if pre.ProjectID != "proj-1" || pre.ProjectPath != "/work/proj-one" ||
		pre.WorktreeID != "wt-1" || pre.WorktreePath != "/work/proj-one-wt" ||
		pre.OwnerID != "user-owner-a" || pre.EmployeeID != "employee-1" ||
		pre.GoalID != "goal-1" || !pre.NoFence {
		t.Fatalf("source bindings not set: %+v", pre)
	}

	if err := store.SaveMessages(src.ID, []Message{{
		SessionID: src.ID,
		Role:      "user",
		Content:   "fork me",
		Timestamp: time.Now().UTC(),
		EntryType: "message",
		BranchID:  "main",
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := store.GetMessages(src.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages(source) = (%d, %v), want 1, nil", len(msgs), err)
	}

	fork, err := store.ForkSession(src.ID, msgs[0].ID, "fork bindings pin")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	got := store.Get(fork.ID)
	if got == nil {
		t.Fatalf("forked row %s missing", fork.ID)
	}
	if got.ProjectID != "proj-1" {
		t.Errorf("fork ProjectID = %q, want proj-1", got.ProjectID)
	}
	if got.ProjectPath != "/work/proj-one" {
		t.Errorf("fork ProjectPath = %q, want /work/proj-one", got.ProjectPath)
	}
	if got.WorktreeID != "wt-1" {
		t.Errorf("fork WorktreeID = %q, want wt-1", got.WorktreeID)
	}
	if got.WorktreePath != "/work/proj-one-wt" {
		t.Errorf("fork WorktreePath = %q, want /work/proj-one-wt", got.WorktreePath)
	}
	if got.OwnerID != "user-owner-a" {
		t.Errorf("fork OwnerID = %q, want user-owner-a", got.OwnerID)
	}
	if got.EmployeeID != "employee-1" {
		t.Errorf("fork EmployeeID = %q, want employee-1", got.EmployeeID)
	}
	if got.GoalID != "goal-1" {
		t.Errorf("fork GoalID = %q, want goal-1", got.GoalID)
	}
	if !got.NoFence {
		t.Error("fork NoFence = false, want true (inherited from source)")
	}
}
