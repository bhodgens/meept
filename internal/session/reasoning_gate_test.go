
package session

// 03-reasoning-training TEST-GATE T1 (master GC3; branch contract C-C1;
// plan leaf 00T-reasoning-training-tests.md).
//
// C-C1: session_messages gains `reasoning TEXT NOT NULL DEFAULT ''`,
// session.Message gains `Reasoning string json:"reasoning,omitempty"`, the
// save paths (SaveMessages / SaveMessagesWithToolCalls) persist it for
// assistant rows, read paths (GetMessages / GetMessagePath /
// session.messages.get wire) return it, fork copies it, and provider-bound
// history stays stripped (llm.StripThinking unchanged; no reasoning key on
// the wire dict / provider JSON).
//
// NOTE: sibling leaf tests (reasoning_store_test.go, reasoning_strip_test.go)
// cover the store internals under their own names; this gate file pins the
// C-C1 contract end-to-end (store + RPC wire + fork + provider strip) with
// gate-prefixed test names so `-run TestGateReasoning` selects it.

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

func newGateReasoningStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.Default())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close store: %v", closeErr)
		}
	})
	return store
}

// TestGateReasoningWireRead pins C-C1 save + read + RPC wire:
// Message.Reasoning round-trips through both save paths, the column exists
// with the NOT NULL DEFAULT ” shape, and session.messages.get emits the
// reasoning field for assistant rows only (omitempty on empty).
func TestGateReasoningWireRead(t *testing.T) {
	store := newGateReasoningStore(t)
	sess, err := store.Create("gate-reasoning-wire")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Column contract: reasoning TEXT NOT NULL DEFAULT ''.
	rows, err := store.DB().Query("PRAGMA table_info(session_messages)")
	if err != nil {
		t.Fatalf("PRAGMA table_info: %v", err)
	}
	type colInfo struct {
		name    string
		notNull int
		dflt    string
	}
	cols := map[string]colInfo{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sqlNullString
		if scanErr := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); scanErr != nil {
			rows.Close()
			t.Fatalf("scan table_info: %v", scanErr)
		}
		cols[name] = colInfo{name: name, notNull: notNull, dflt: dflt.String}
	}
	rows.Close()
	reasoningCol, ok := cols["reasoning"]
	if !ok {
		t.Fatalf("RED: session_messages has no reasoning column (C-C1)")
	}
	if reasoningCol.notNull != 1 {
		t.Errorf("reasoning column NOT NULL = %d, want 1", reasoningCol.notNull)
	}
	if reasoningCol.dflt != "''" && reasoningCol.dflt != "" {
		// SQLite reports the literal default; '' is the expected empty default.
		if strings.Trim(reasoningCol.dflt, "'\"") != "" {
			t.Errorf("reasoning column default = %q, want empty", reasoningCol.dflt)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "what is the plan?", Timestamp: now, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	read, err := store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(read) != 1 {
		t.Fatalf("GetMessages user: %v (n=%d)", err, len(read))
	}
	userID := read[0].ID

	// SaveMessages path persists assistant reasoning.
	if err := store.SaveMessages(sess.ID, []Message{{
		Role:      "assistant",
		Content:   "final answer",
		Reasoning: "step-by-step internal reasoning",
		Timestamp: now.Add(time.Second),
		EntryType: "message",
		BranchID:  "main",
		ParentID:  &userID,
	}}); err != nil {
		t.Fatalf("SaveMessages assistant: %v", err)
	}

	// SaveMessagesWithToolCalls path persists reasoning + tool calls atomically.
	read, _ = store.GetMessages(sess.ID, 0, 10)
	if len(read) != 2 {
		t.Fatalf("GetMessages n=%d, want 2", len(read))
	}
	parent := read[1].ID
	if err := store.SaveMessagesWithToolCalls(sess.ID, []Message{{
		Role:      "assistant",
		Content:   "calling tool",
		Reasoning: "need the directory listing first",
		Timestamp: now.Add(2 * time.Second),
		EntryType: "tool_iteration",
		BranchID:  "main",
		ParentID:  &parent,
	}}, map[int][]ToolCall{
		0: {
			{ToolName: "shell", ToolCallID: "call-1", Arguments: `{"command":"ls"}`, Result: "a.txt", Seq: 0},
		},
	}); err != nil {
		t.Fatalf("SaveMessagesWithToolCalls: %v", err)
	}

	read, err = store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(read) != 3 {
		t.Fatalf("GetMessages after tool calls: %v (n=%d)", err, len(read))
	}
	if read[0].Reasoning != "" {
		t.Errorf("user row Reasoning = %q, want empty", read[0].Reasoning)
	}
	if read[1].Reasoning != "step-by-step internal reasoning" {
		t.Errorf("assistant Reasoning = %q, want %q", read[1].Reasoning, "step-by-step internal reasoning")
	}
	if read[2].Reasoning != "need the directory listing first" {
		t.Errorf("tool-iteration Reasoning = %q, want %q", read[2].Reasoning, "need the directory listing first")
	}

	// Direct column proof: the value landed in session_messages.reasoning.
	var stored string
	if err := store.DB().QueryRow("SELECT reasoning FROM session_messages WHERE id = ?", read[1].ID).Scan(&stored); err != nil {
		t.Fatalf("SELECT reasoning: %v", err)
	}
	if stored != "step-by-step internal reasoning" {
		t.Errorf("SELECT reasoning = %q, want persisted value", stored)
	}

	// RPC wire: session.messages.get returns reasoning on assistant rows,
	// and omitempty keeps it off rows with empty reasoning.
	h := NewHandler(store, nil, slog.Default())
	resp, err := h.handleGetMessages(&models.BusMessage{Payload: []byte(`{"session_id":"` + sess.ID + `"}`)})
	if err != nil {
		t.Fatalf("handleGetMessages: %v", err)
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var decoded struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(decoded.Messages) != 3 {
		t.Fatalf("wire messages = %d, want 3", len(decoded.Messages))
	}
	if _, has := decoded.Messages[0]["reasoning"]; has {
		t.Errorf("user row leaked reasoning key on the wire: %v", decoded.Messages[0])
	}
	if got, _ := decoded.Messages[1]["reasoning"].(string); got != "step-by-step internal reasoning" {
		t.Errorf("wire assistant reasoning = %v, want persisted value; row: %v", decoded.Messages[1]["reasoning"], decoded.Messages[1])
	}
	if got, _ := decoded.Messages[2]["reasoning"].(string); got != "need the directory listing first" {
		t.Errorf("wire tool-iteration reasoning = %v, want persisted value", decoded.Messages[2]["reasoning"])
	}
}

// sqlNullString is a minimal sql.NullString scan target (kept local so the
// gate file does not depend on helper names added by other test files).
type sqlNullString struct {
	String string
	Valid  bool
}

func (n *sqlNullString) Scan(src any) error {
	if src == nil {
		n.String, n.Valid = "", false
		return nil
	}
	switch v := src.(type) {
	case string:
		n.String, n.Valid = v, true
	case []byte:
		n.String, n.Valid = string(v), true
	default:
		n.String, n.Valid = "", true
	}
	return nil
}

// TestGateReasoningForkCopy pins C-C1 fork copy: ForkSession copies each
// row's reasoning onto the fork, and GetMessagePath returns it.
func TestGateReasoningForkCopyPath(t *testing.T) {
	store := newGateReasoningStore(t)
	sess, err := store.Create("gate-reasoning-fork")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "question", Timestamp: now, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	read, err := store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(read) != 1 {
		t.Fatalf("GetMessages: %v (n=%d)", err, len(read))
	}
	parent := read[0].ID
	if err := store.SaveMessages(sess.ID, []Message{{
		Role:      "assistant",
		Content:   "answer",
		Reasoning: "fork-carried reasoning",
		Timestamp: now.Add(time.Second),
		EntryType: "message",
		BranchID:  "main",
		ParentID:  &parent,
	}}); err != nil {
		t.Fatalf("SaveMessages assistant: %v", err)
	}
	read, _ = store.GetMessages(sess.ID, 0, 10)
	leafID := read[1].ID

	fork, err := store.ForkSession(sess.ID, leafID, "forked")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	forked, err := store.GetMessages(fork.ID, 0, 10)
	if err != nil {
		t.Fatalf("GetMessages fork: %v", err)
	}
	if len(forked) != 2 {
		t.Fatalf("fork message count = %d, want 2", len(forked))
	}
	if forked[0].Reasoning != "" {
		t.Errorf("fork user Reasoning = %q, want empty", forked[0].Reasoning)
	}
	if forked[1].Reasoning != "fork-carried reasoning" {
		t.Errorf("RED: fork assistant Reasoning = %q, want %q (ForkSession drops reasoning)", forked[1].Reasoning, "fork-carried reasoning")
	}
	path, err := store.GetMessagePath(fork.ID, forked[1].ID)
	if err != nil {
		t.Fatalf("GetMessagePath fork: %v", err)
	}
	if len(path) != 2 || path[1].Reasoning != "fork-carried reasoning" {
		t.Errorf("fork path Reasoning lost: %+v", path)
	}
}

// TestGateReasoningStrippedFromProvider pins the unchanged provider-history
// rule: the store retains reasoning, but history assembled for the model
// carries no reasoning key and llm.StripThinking still strips inline
// reasoning from assistant content before send.
func TestGateReasoningStrippedFromProvider(t *testing.T) {
	store := newGateReasoningStore(t)
	sess, err := store.Create("gate-reasoning-strip")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.SaveMessages(sess.ID,
		[]Message{{Role: "user", Content: "question", Timestamp: now, EntryType: "message", BranchID: "main"}},
	); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	read, _ := store.GetMessages(sess.ID, 0, 10)
	parent := read[0].ID
	if err := store.SaveMessages(sess.ID, []Message{{
		Role:      "assistant",
		Content:   "<think>inline secret reasoning</think>Visible answer.",
		Reasoning: "stored separate-channel reasoning",
		Timestamp: now.Add(time.Second),
		EntryType: "message",
		BranchID:  "main",
		ParentID:  &parent,
	}}); err != nil {
		t.Fatalf("SaveMessages assistant: %v", err)
	}
	rows, err := store.GetMessages(sess.ID, 0, 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("GetMessages: %v (n=%d)", err, len(rows))
	}
	// Store retains reasoning (C-C1).
	if rows[1].Reasoning != "stored separate-channel reasoning" {
		t.Fatalf("store did not retain reasoning: %q", rows[1].Reasoning)
	}

	// Provider-bound history (AssembleBranch path) never carries reasoning.
	history := AssembleBranchForMessages(store, rows)
	if len(history) != 2 {
		t.Fatalf("AssembleBranchForMessages len = %d, want 2", len(history))
	}
	stripped := make([]llm.ChatMessage, 0, len(history))
	for _, msg := range history {
		if msg.Role == llm.RoleAssistant {
			msg.Content = llm.StripThinking(msg.Content)
			if msg.Content != "Visible answer." {
				t.Errorf("content after StripThinking = %q, want %q", msg.Content, "Visible answer.")
			}
			dict := msg.ToOpenAIDict()
			if _, has := dict["reasoning"]; has {
				t.Errorf("provider wire dict carries reasoning key: %v", dict)
			}
			wire, err := json.Marshal(dict)
			if err != nil {
				t.Fatalf("marshal wire dict: %v", err)
			}
			for _, banned := range []string{"reasoning", "stored separate-channel reasoning", "inline secret reasoning"} {
				if strings.Contains(string(wire), banned) {
					t.Errorf("provider wire dict leaked %q: %s", banned, wire)
				}
			}
		}
		stripped = append(stripped, msg)
	}
	historyJSON, err := json.Marshal(stripped)
	if err != nil {
		t.Fatalf("marshal history: %v", err)
	}
	for _, banned := range []string{"reasoning", "stored separate-channel reasoning"} {
		if strings.Contains(string(historyJSON), banned) {
			t.Errorf("provider-bound history JSON leaked %q: %s", banned, historyJSON)
		}
	}
	if got := llm.StripThinking("<think>r</think>reply"); got != "reply" {
		t.Errorf("llm.StripThinking = %q, want %q", got, "reply")
	}
}
