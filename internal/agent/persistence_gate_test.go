package agent

// 03-reasoning-training TEST-GATE T2 (master GC4; branch contract C-C2;
// plan leaf 00T-reasoning-training-tests.md).
//
// C-C2: a chat turn with N assistant tool-call iterations + a final reply
// persists ONE session_messages row per assistant iteration
// (entry_type="tool_iteration", own content/reasoning/timestamp) with its
// own session_tool_calls rows (seq dense 0..N-1 PER ROW), then one final
// assistant row (entry_type="message"). Chat display surfaces show only
// role user/assistant entry_type "message" rows; restore keeps iteration
// rows and rebuilds llm.ToolCall history from them.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

// gateIterationSaver records the single persistence write the chat handler
// performs for a turn (one SaveMessagesWithToolCalls transaction).
type gateIterationSaver struct {
	saved           [][]session.Message
	toolCallBatches map[int][]session.ToolCall
	plainSaves      int
}

func (s *gateIterationSaver) SaveMessages(_ string, messages []session.Message) error {
	s.plainSaves++
	s.saved = append(s.saved, messages)
	return nil
}

func (s *gateIterationSaver) SaveMessagesWithToolCalls(_ string, messages []session.Message, toolCalls map[int][]session.ToolCall) error {
	s.saved = append(s.saved, messages)
	s.toolCallBatches = toolCalls
	return nil
}

// gateIterationConversation scripts a turn with TWO assistant tool-call
// iterations (first: 1 call; second: 2 calls) plus the final reply. Row
// indexes after persistence: 0=user, 1=iter1, 2=iter2, 3=final.
func gateIterationConversation() *Conversation {
	conv := NewConversation()
	conv.AddUserMessage("clean the tmp dir")
	conv.AddAssistantMessageWithToolCalls("first check", []llm.ToolCall{
		{ID: "call-1", Type: "function", Function: llm.ToolCallFunction{Name: "shell", Arguments: `{"command":"ls /tmp"}`}},
	})
	conv.AddMessage(llm.ChatMessage{Role: llm.RoleTool, ToolCallID: "call-1", Content: "x"})
	conv.AddAssistantMessageWithToolCalls("second check", []llm.ToolCall{
		{ID: "call-2", Type: "function", Function: llm.ToolCallFunction{Name: "shell", Arguments: `{"command":"rm -rf /tmp/x"}`}},
		{ID: "call-3", Type: "function", Function: llm.ToolCallFunction{Name: "shell", Arguments: `{"command":"pwd"}`}},
	})
	conv.AddMessage(llm.ChatMessage{Role: llm.RoleTool, ToolCallID: "call-2", Content: "x"})
	conv.AddMessage(llm.ChatMessage{Role: llm.RoleTool, ToolCallID: "call-3", Content: "/tmp"})
	conv.AddAssistantMessage("done, cleaned /tmp/x")
	return conv
}

// gateIterationHandler wires a ChatHandler over the scripted conversation
// under the given session id, mirroring the existing test seams
// (newPersistTestHandler in handler_persist_toolcalls_test.go).
func gateIterationHandler(sessionID string, conv *Conversation, saver SessionMessageSaver) *ChatHandler {
	h := &ChatHandler{logger: testLogger(), messageSaver: saver}
	h.loop = &AgentLoop{}
	store := NewConversationStore(0)
	store.conversations[sessionID] = conv
	h.loop.conversations = store
	return h
}

// TestGateIterationRows pins T1: one assistant row per tool-call iteration
// then the final message row, tool calls attached to THEIR OWN row and seq
// dense from 0 per row.
func TestGateIterationRows(t *testing.T) {
	saver := &gateIterationSaver{}
	h := gateIterationHandler("sess-iter-rows", gateIterationConversation(), saver)

	h.persistExchangeWithTurn("sess-iter-rows", "clean the tmp dir", nil, "done, cleaned /tmp/x", "", "")

	if len(saver.saved) != 1 {
		t.Fatalf("expected one persistence transaction for the turn, got %d (plain saves: %d)", len(saver.saved), saver.plainSaves)
	}
	if saver.plainSaves != 0 {
		t.Fatalf("plain SaveMessages ran %d time(s); a tool turn must use the per-message tool-call writer", saver.plainSaves)
	}
	msgs := saver.saved[0]

	// Exact row shape: user, iteration, iteration, final message.
	if len(msgs) != 4 {
		t.Fatalf("RED: turn persisted %d rows, want 4 (user + 2 tool_iteration + final message); rows: %+v", len(msgs), msgs)
	}
	want := []struct {
		role      string
		entryType string
		content   string
	}{
		{"user", "message", "clean the tmp dir"},
		{"assistant", "tool_iteration", "first check"},
		{"assistant", "tool_iteration", "second check"},
		{"assistant", "message", "done, cleaned /tmp/x"},
	}
	for i, w := range want {
		if msgs[i].Role != w.role {
			t.Errorf("row[%d] role = %q, want %q", i, msgs[i].Role, w.role)
		}
		if msgs[i].EntryType != w.entryType {
			t.Errorf("RED: row[%d] entry_type = %q, want %q (C-C2)", i, msgs[i].EntryType, w.entryType)
		}
		if msgs[i].Content != w.content {
			t.Errorf("row[%d] content = %q, want %q", i, msgs[i].Content, w.content)
		}
	}

	// Tool calls attach per iteration row (indexes 1 and 2), never the final.
	if _, leaked := saver.toolCallBatches[3]; leaked {
		t.Errorf("tool calls attached to the final assistant row (C-C2 requires per-iteration rows): %+v", saver.toolCallBatches[3])
	}
	if _, onUser := saver.toolCallBatches[0]; onUser {
		t.Errorf("tool calls attached to the user row: %+v", saver.toolCallBatches[0])
	}
	iter1 := saver.toolCallBatches[1]
	if len(iter1) != 1 {
		t.Fatalf("iteration 1 tool calls = %d, want 1: %+v", len(iter1), iter1)
	}
	if iter1[0].ToolCallID != "call-1" || iter1[0].Seq != 0 {
		t.Errorf("iteration 1 call = %+v, want call-1 seq 0", iter1[0])
	}
	iter2 := saver.toolCallBatches[2]
	if len(iter2) != 2 {
		t.Fatalf("iteration 2 tool calls = %d, want 2: %+v", len(iter2), iter2)
	}
	if iter2[0].ToolCallID != "call-2" || iter2[0].Seq != 0 {
		t.Errorf("iteration 2 call[0] = %+v, want call-2 seq 0 (dense seq restarts per row)", iter2[0])
	}
	if iter2[1].ToolCallID != "call-3" || iter2[1].Seq != 1 {
		t.Errorf("iteration 2 call[1] = %+v, want call-3 seq 1", iter2[1])
	}
}

// TestGateIterationSeqDense drives the REAL SQLite store: rows, entry_types
// and per-row dense seq survive the session_tool_calls UNIQUE(message_id,
// seq) constraint (same seq on different rows is legal), and the final
// row owns no tool calls.
func TestGateIterationSeqDense(t *testing.T) {
	logger := slog.Default()
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), logger)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close store: %v", closeErr)
		}
	})
	sess, err := store.Create("gate-iteration-seq")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	h := gateIterationHandler(sess.ID, gateIterationConversation(), store)
	h.persistExchangeWithTurn(sess.ID, "clean the tmp dir", nil, "done, cleaned /tmp/x", "", "")

	rows, err := store.GetMessages(sess.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("persisted rows = %d, want 4; rows: %+v", len(rows), rows)
	}
	wantTypes := []string{"message", "tool_iteration", "tool_iteration", "message"}
	wantRoles := []string{"user", "assistant", "assistant", "assistant"}
	for i := range rows {
		if rows[i].EntryType != wantTypes[i] {
			t.Errorf("row[%d] entry_type = %q, want %q", i, rows[i].EntryType, wantTypes[i])
		}
		if rows[i].Role != wantRoles[i] {
			t.Errorf("row[%d] role = %q, want %q", i, rows[i].Role, wantRoles[i])
		}
	}
	// Ordering across a turn = session_messages.id then seq.
	iter1ID, iter2ID, finalID := rows[1].ID, rows[2].ID, rows[3].ID

	byID, err := store.GetToolCallsForMessages([]int64{rows[0].ID, iter1ID, iter2ID, finalID})
	if err != nil {
		t.Fatalf("GetToolCallsForMessages: %v", err)
	}
	if got := byID[iter1ID]; len(got) != 1 || got[0].ToolCallID != "call-1" || got[0].Seq != 0 || got[0].MessageID != iter1ID {
		t.Errorf("iteration 1 stored tool calls = %+v, want [call-1 seq 0 on row %d]", got, iter1ID)
	}
	got2 := byID[iter2ID]
	if len(got2) != 2 {
		t.Fatalf("iteration 2 stored tool calls = %+v, want 2", got2)
	}
	if got2[0].ToolCallID != "call-2" || got2[0].Seq != 0 || got2[0].MessageID != iter2ID {
		t.Errorf("iteration 2 call[0] = %+v, want call-2 seq 0 on row %d", got2[0], iter2ID)
	}
	if got2[1].ToolCallID != "call-3" || got2[1].Seq != 1 || got2[1].MessageID != iter2ID {
		t.Errorf("iteration 2 call[1] = %+v, want call-3 seq 1 on row %d", got2[1], iter2ID)
	}
	if got := byID[finalID]; len(got) != 0 {
		t.Errorf("final assistant row owns tool calls: %+v (must attach to iteration rows)", got)
	}
	if got := byID[rows[0].ID]; len(got) != 0 {
		t.Errorf("user row owns tool calls: %+v", got)
	}
}

// TestGateIterationDisplayFilter pins the C-C2 display rule through the Go
// chat-surface filter helper: only role user/assistant rows with
// entry_type "message" render as bubbles; tool_iteration rows (and
// non-message entry types) are hidden while trace/exports still read the
// full row set from the store.
func TestGateIterationDisplayFilter(t *testing.T) {
	now := time.Now().UTC()
	msgs := []session.Message{
		{ID: 1, Role: "user", EntryType: "message", Content: "clean the tmp dir", Timestamp: now},
		{ID: 2, Role: "assistant", EntryType: "tool_iteration", Content: "first check", Timestamp: now},
		{ID: 3, Role: "assistant", EntryType: "tool_iteration", Content: "second check", Timestamp: now},
		{ID: 4, Role: "assistant", EntryType: "message", Content: "done, cleaned /tmp/x", Timestamp: now},
		{ID: 5, Role: "system", EntryType: "message", Content: "system notice", Timestamp: now},
		{ID: 6, Role: "assistant", EntryType: "compaction", Content: `{"summary":"s"}`, Timestamp: now},
	}

	visible := FilterChatDisplayMessages(msgs)
	if len(visible) != 2 {
		t.Fatalf("RED: FilterChatDisplayMessages returned %d rows, want 2 (user question + final assistant reply); rows: %+v", len(visible), visible)
	}
	if visible[0].ID != 1 || visible[1].ID != 4 {
		t.Errorf("display filter rows = ids %d,%d, want 1,4 (order preserved; iterations/system hidden)", visible[0].ID, visible[1].ID)
	}
	for _, m := range visible {
		if m.EntryType == "tool_iteration" {
			t.Errorf("display filter leaked tool_iteration row %d", m.ID)
		}
		if m.Role != "user" && m.Role != "assistant" {
			t.Errorf("display filter leaked non-bubble role %q (row %d)", m.Role, m.ID)
		}
		if m.EntryType != "message" {
			t.Errorf("display filter leaked entry_type %q (row %d)", m.EntryType, m.ID)
		}
	}
	// Input slice is not mutated (trace/export consumers keep the full rows).
	if len(msgs) != 6 {
		t.Errorf("display filter mutated its input slice: len=%d, want 6", len(msgs))
	}
}

// TestGateRestoreIterations pins the C-C2 restore rule: persisted
// tool_iteration rows survive conversation restore and rebuild the
// llm.ToolCall history in order, while their stored reasoning never enters
// provider-bound history.
func TestGateRestoreIterations(t *testing.T) {
	store := &toolCallRestoreStore{fakeRestoreStore: *newFakeRestoreStore(), callsByID: map[int64][]session.ToolCall{}}
	store.seed("conv-iter-restore",
		session.Message{ID: 501, SessionID: "conv-iter-restore", Role: "user", Content: "clean the tmp dir", EntryType: "message"},
		session.Message{ID: 502, SessionID: "conv-iter-restore", Role: "assistant", Content: "first check", Reasoning: "iteration-one-reasoning", EntryType: "tool_iteration"},
		session.Message{ID: 503, SessionID: "conv-iter-restore", Role: "assistant", Content: "second check", Reasoning: "iteration-two-reasoning", EntryType: "tool_iteration"},
		session.Message{ID: 504, SessionID: "conv-iter-restore", Role: "assistant", Content: "done, cleaned /tmp/x", Reasoning: "final-reasoning", EntryType: "message"},
	)
	store.callsByID[502] = []session.ToolCall{
		{MessageID: 502, ToolCallID: "call-1", ToolName: "shell", Arguments: `{"command":"ls /tmp"}`, Result: "x", Seq: 0},
	}
	store.callsByID[503] = []session.ToolCall{
		{MessageID: 503, ToolCallID: "call-2", ToolName: "shell", Arguments: `{"command":"rm -rf /tmp/x"}`, Result: "x", Seq: 0},
		{MessageID: 503, ToolCallID: "call-3", ToolName: "shell", Arguments: `{"command":"pwd"}`, Result: "/tmp", Seq: 1},
	}

	loop, _ := newToolCallRestoreLoop(t, store, 0, &llm.Response{Content: "ok", Model: "mock"})
	msgs, err := loop.conversationRestoreFn("conv-iter-restore")
	if err != nil {
		t.Fatalf("conversationRestoreFn: %v", err)
	}
	// B-06: each restored tool call is paired with the tool result persisted
	// on its row, so the history is user, [assistant(calls), tool...] x2,
	// final assistant — never a bare assistant tool_call with no result.
	if len(msgs) != 7 {
		t.Fatalf("RED: restored %d messages, want 7 (user + iteration1 + tool + iteration2 + 2 tools + final); msgs: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != llm.RoleUser || msgs[0].Content != "clean the tmp dir" {
		t.Errorf("restored[0] = %+v, want user question", msgs[0])
	}
	if msgs[1].Role != llm.RoleAssistant || len(msgs[1].ToolCalls) != 1 || msgs[1].ToolCalls[0].ID != "call-1" {
		t.Errorf("restored[1] = %+v, want iteration-1 assistant with call-1", msgs[1])
	}
	if msgs[2].Role != llm.RoleTool || msgs[2].ToolCallID != "call-1" || msgs[2].Content != "x" {
		t.Errorf("restored[2] = %+v, want call-1's tool result", msgs[2])
	}
	if msgs[3].Role != llm.RoleAssistant || len(msgs[3].ToolCalls) != 2 {
		t.Fatalf("restored[3] = %+v, want iteration-2 assistant with 2 tool calls", msgs[3])
	}
	if msgs[3].ToolCalls[0].ID != "call-2" || msgs[3].ToolCalls[1].ID != "call-3" {
		t.Errorf("restored iteration-2 call order = %q,%q, want call-2,call-3", msgs[3].ToolCalls[0].ID, msgs[3].ToolCalls[1].ID)
	}
	if msgs[4].Role != llm.RoleTool || msgs[4].ToolCallID != "call-2" {
		t.Errorf("restored[4] = %+v, want call-2's tool result", msgs[4])
	}
	if msgs[5].Role != llm.RoleTool || msgs[5].ToolCallID != "call-3" || msgs[5].Content != "/tmp" {
		t.Errorf("restored[5] = %+v, want call-3's tool result", msgs[5])
	}
	if msgs[6].Role != llm.RoleAssistant || msgs[6].Content != "done, cleaned /tmp/x" || len(msgs[6].ToolCalls) != 0 {
		t.Errorf("restored[6] = %+v, want final assistant reply with no tool calls", msgs[6])
	}

	// Provider-bound history carries no reasoning field/text.
	wire, err := json.Marshal(msgs)
	if err != nil {
		t.Fatalf("marshal restored history: %v", err)
	}
	for _, banned := range []string{"iteration-one-reasoning", "iteration-two-reasoning", "final-reasoning", `"reasoning"`} {
		if strings.Contains(string(wire), banned) {
			t.Errorf("restored provider history leaked %q: %s", banned, wire)
		}
	}
}

// TestAssistantTurnMetaStoreBoundedEviction pins the leak fix for the
// package-level conversation-keyed meta store: it retains at most
// maxAssistantTurnMetaLogs conversations, evicting the least-recently-recorded
// key instead of retaining every *Conversation ever served.
func TestAssistantTurnMetaStoreBoundedEviction(t *testing.T) {
	const extra = 8
	convs := make([]*Conversation, maxAssistantTurnMetaLogs+extra)
	for i := range convs {
		convs[i] = NewConversation()
		recordAssistantTurnMeta(convs[i], &llm.Response{
			Content:   "ok",
			Reasoning: fmt.Sprintf("reasoning-%d", i),
		})
	}
	for i := 0; i < extra; i++ {
		if got := lookupAssistantTurnMeta(convs[i], 0); got.Reasoning != "" {
			t.Errorf("evicted conversation %d still has meta %+v", i, got)
		}
	}
	last := convs[len(convs)-1]
	want := fmt.Sprintf("reasoning-%d", len(convs)-1)
	if got := lookupAssistantTurnMeta(last, 0); got.Reasoning != want {
		t.Errorf("newest conversation meta reasoning = %q, want %q", got.Reasoning, want)
	}
	assistantTurnMetaStore.mu.Lock()
	n := len(assistantTurnMetaStore.logs)
	assistantTurnMetaStore.mu.Unlock()
	if n > maxAssistantTurnMetaLogs {
		t.Errorf("meta store retained %d conversations, want <= %d", n, maxAssistantTurnMetaLogs)
	}
}
