package session

// Branch 07 test gate (00T-lifecycle-tests.md): portable single-session
// export contract C-G5 / master GC9.
//
// RED intent: (*SQLiteStore).ExportSession (internal/session/store_export.go)
// does not exist yet (compile RED). Assertions encode C-G5 once it lands:
//   format "meept-session-v1", single JSON object:
//   { schema_version: 1, format: "meept-session-v1", exported_at: <IsoTime>,
//     session: {<all Session JSON fields>},
//     messages: [ {<all Message JSON fields incl reasoning, parent_id,
//                  entry_type, timestamp>,
//                  tool_calls: [{tool_call_id, name, arguments, result, seq}]} ],
//     lineage: {parent_session_id, parent_kind, parent_message_id, children_ids} }
//
// NOTE: the lineage parent fields are stamped by session lineage (C-E1,
// branch 05) — the fixture forks the session so the child carries them.

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"
)

type sfLifeExportToolCall struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Result     string `json:"result"`
	Seq        int    `json:"seq"`
}

type sfLifeExportMessage struct {
	ID        int64                  `json:"id"`
	SessionID string                 `json:"session_id"`
	ParentID  *int64                 `json:"parent_id"`
	Role      string                 `json:"role"`
	Content   string                 `json:"content"`
	Reasoning string                 `json:"reasoning"`
	EntryType string                 `json:"entry_type"`
	BranchID  string                 `json:"branch_id"`
	Timestamp string                 `json:"timestamp"`
	ToolCalls []sfLifeExportToolCall `json:"tool_calls"`
}

type sfLifeExportLineage struct {
	ParentSessionID string   `json:"parent_session_id"`
	ParentKind      string   `json:"parent_kind"`
	ParentMessageID int64    `json:"parent_message_id"`
	ChildrenIDs     []string `json:"children_ids"`
}

type sfLifeExportDoc struct {
	SchemaVersion int                   `json:"schema_version"`
	Format        string                `json:"format"`
	ExportedAt    string                `json:"exported_at"`
	Session       map[string]any        `json:"session"`
	Messages      []sfLifeExportMessage `json:"messages"`
	Lineage       sfLifeExportLineage   `json:"lineage"`
}

func sfLifeUnmarshalExport(t *testing.T, raw []byte) sfLifeExportDoc {
	t.Helper()
	var doc sfLifeExportDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal export doc: %v\njson=%s", err, raw)
	}
	return doc
}

type sfLifeExportFixture struct {
	Session    *Session
	ChildID    string
	MessageIDs []int64 // [user, tool_iteration, final]
}

// sfLifeBuildExportFixture seeds a session with reasoning, a tool_iteration
// row + two tool calls, a final assistant row, leaf pointer, and one fork
// child — enough to exercise every C-G5 message field and lineage.
func sfLifeBuildExportFixture(t *testing.T, store *SQLiteStore) sfLifeExportFixture {
	t.Helper()
	sess := sfLifeCreateSession(t, store, "export-fixture")
	base := time.Now().UTC().Add(-time.Minute)
	parentID := func(id int64) *int64 { return &id }

	if err := store.SaveMessages(sess.ID, []Message{{
		Role: "user", Content: "question one", EntryType: "message", BranchID: "main", Timestamp: base,
	}}); err != nil {
		t.Fatalf("SaveMessages(user): %v", err)
	}
	msgs, err := store.GetMessages(sess.ID, 0, 50)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages after user = (%d, %v), want 1, nil", len(msgs), err)
	}
	id0 := msgs[0].ID

	if err := store.SaveMessagesWithToolCalls(sess.ID,
		[]Message{{
			Role:      "assistant",
			Content:   "calling tools",
			Reasoning: "chain-of-thought reasoning",
			EntryType: "tool_iteration",
			BranchID:  "main",
			ParentID:  parentID(id0),
			Timestamp: base.Add(time.Second),
		}},
		map[int][]ToolCall{0: {
			{ToolName: "shell", ToolCallID: "call-1", Arguments: `{"cmd":"ls"}`, Result: "file.txt", Seq: 0},
			{ToolName: "read", ToolCallID: "call-2", Arguments: `{"path":"a.go"}`, Result: "package main", Seq: 1},
		}},
	); err != nil {
		t.Fatalf("SaveMessagesWithToolCalls(tool_iteration): %v", err)
	}
	msgs, err = store.GetMessages(sess.ID, 0, 50)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("GetMessages after tool_iteration = (%d, %v), want 2, nil", len(msgs), err)
	}
	id1 := msgs[1].ID

	if err := store.SaveMessages(sess.ID, []Message{{
		Role:      "assistant",
		Content:   "final answer",
		Reasoning: "final reasoning",
		EntryType: "message",
		BranchID:  "main",
		ParentID:  parentID(id1),
		Timestamp: base.Add(2 * time.Second),
	}}); err != nil {
		t.Fatalf("SaveMessages(final): %v", err)
	}
	msgs, err = store.GetMessages(sess.ID, 0, 50)
	if err != nil || len(msgs) != 3 {
		t.Fatalf("GetMessages after final = (%d, %v), want 3, nil", len(msgs), err)
	}
	id2 := msgs[2].ID
	if err := store.SetLeafMessageID(sess.ID, id2); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}

	child, err := store.ForkSession(sess.ID, id2, "export-child")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	return sfLifeExportFixture{
		Session:    sess,
		ChildID:    child.ID,
		MessageIDs: []int64{id0, id1, id2},
	}
}

// TestGateExportJSONShape pins the top-level meept-session-v1 document shape,
// exact keys, message ordering and error on unknown session.
func TestGateExportJSONShape(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	fx := sfLifeBuildExportFixture(t, store)
	if err := store.SetEndReason(ctx, fx.Session.ID, "cli_close"); err != nil {
		t.Fatalf("SetEndReason: %v", err)
	}

	raw, err := store.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatalf("ExportSession returned invalid JSON: %s", raw)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("unmarshal top-level export: %v", err)
	}
	for _, key := range []string{"schema_version", "format", "exported_at", "session", "messages", "lineage"} {
		if _, ok := top[key]; !ok {
			t.Errorf("export JSON missing top-level key %q; json=%s", key, raw)
		}
	}

	doc := sfLifeUnmarshalExport(t, raw)
	if doc.SchemaVersion != 1 {
		t.Errorf("schema_version = %d, want 1", doc.SchemaVersion)
	}
	if doc.Format != "meept-session-v1" {
		t.Errorf("format = %q, want meept-session-v1", doc.Format)
	}
	if doc.ExportedAt == "" {
		t.Errorf("exported_at missing/empty")
	} else if _, err := time.Parse(time.RFC3339, doc.ExportedAt); err != nil {
		t.Errorf("exported_at %q does not parse as IsoTime/RFC3339: %v", doc.ExportedAt, err)
	}

	// session object: all Session JSON fields (spot-pinned core + end_reason).
	if got, _ := doc.Session["id"].(string); got != fx.Session.ID {
		t.Errorf("session.id = %v, want %q", doc.Session["id"], fx.Session.ID)
	}
	for _, key := range []string{"name", "conversation_id", "created_at", "last_activity"} {
		if v, ok := doc.Session[key]; !ok || v == "" {
			t.Errorf("session object missing/empty %q: %v", key, doc.Session)
		}
	}
	if got, _ := doc.Session["end_reason"].(string); got != "cli_close" {
		t.Errorf("session.end_reason = %v, want cli_close", doc.Session["end_reason"])
	}

	if len(doc.Messages) != 3 {
		t.Fatalf("messages len = %d, want 3", len(doc.Messages))
	}
	for i := 1; i < len(doc.Messages); i++ {
		if doc.Messages[i].ID <= doc.Messages[i-1].ID {
			t.Errorf("messages not ordered by id ascending: %d then %d", doc.Messages[i-1].ID, doc.Messages[i].ID)
		}
	}
	if doc.Messages[0].ID != fx.MessageIDs[0] || doc.Messages[1].ID != fx.MessageIDs[1] || doc.Messages[2].ID != fx.MessageIDs[2] {
		t.Errorf("message ids = [%d %d %d], want %v", doc.Messages[0].ID, doc.Messages[1].ID, doc.Messages[2].ID, fx.MessageIDs)
	}

	// Per-message required keys (generic map so absent keys are detectable).
	var generic struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("unmarshal export messages: %v", err)
	}
	if len(generic.Messages) != 3 {
		t.Fatalf("generic messages len = %d, want 3", len(generic.Messages))
	}
	for i, msgObj := range generic.Messages {
		for _, key := range []string{"id", "session_id", "role", "content", "entry_type", "timestamp"} {
			if _, ok := msgObj[key]; !ok {
				t.Errorf("message[%d] missing key %q; obj=%v", i, key, msgObj)
			}
		}
	}
	for _, i := range []int{1, 2} {
		if _, ok := generic.Messages[i]["reasoning"]; !ok {
			t.Errorf("message[%d] missing reasoning key; obj=%v", i, generic.Messages[i])
		}
		if _, ok := generic.Messages[i]["parent_id"]; !ok {
			t.Errorf("message[%d] missing parent_id key; obj=%v", i, generic.Messages[i])
		}
	}
	if _, ok := generic.Messages[1]["tool_calls"]; !ok {
		t.Errorf("message[1] missing tool_calls key; obj=%v", generic.Messages[1])
	}

	// Message tree links + payload values.
	if doc.Messages[0].ParentID != nil {
		t.Errorf("root message parent_id = %d, want nil", *doc.Messages[0].ParentID)
	}
	if doc.Messages[1].ParentID == nil || *doc.Messages[1].ParentID != fx.MessageIDs[0] {
		t.Errorf("message[1] parent_id = %v, want %d", doc.Messages[1].ParentID, fx.MessageIDs[0])
	}
	if doc.Messages[2].ParentID == nil || *doc.Messages[2].ParentID != fx.MessageIDs[1] {
		t.Errorf("message[2] parent_id = %v, want %d", doc.Messages[2].ParentID, fx.MessageIDs[1])
	}
	if doc.Messages[1].EntryType != "tool_iteration" {
		t.Errorf("message[1] entry_type = %q, want tool_iteration", doc.Messages[1].EntryType)
	}
	for i, m := range doc.Messages {
		if m.SessionID != fx.Session.ID {
			t.Errorf("message[%d] session_id = %q, want %q", i, m.SessionID, fx.Session.ID)
		}
		if _, err := time.Parse(time.RFC3339, m.Timestamp); err != nil {
			t.Errorf("message[%d] timestamp %q does not parse: %v", i, m.Timestamp, err)
		}
	}

	// Export of an unknown session must error.
	if _, err := store.ExportSession(ctx, "session-does-not-exist"); err == nil {
		t.Errorf("ExportSession(missing) = nil error, want error")
	}
}

// TestGateExportIncludesReasoningAndToolCalls pins reasoning, parent tree,
// tool_iteration entry_type and exact tool call args/result/seq round-trip.
func TestGateExportIncludesReasoningAndToolCalls(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	fx := sfLifeBuildExportFixture(t, store)

	raw, err := store.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	doc := sfLifeUnmarshalExport(t, raw)
	if len(doc.Messages) != 3 {
		t.Fatalf("messages len = %d, want 3", len(doc.Messages))
	}

	var toolMsg *sfLifeExportMessage
	for i := range doc.Messages {
		if doc.Messages[i].EntryType == "tool_iteration" {
			toolMsg = &doc.Messages[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatalf("export has no entry_type=tool_iteration message: %+v", doc.Messages)
	}
	if toolMsg.Content != "calling tools" {
		t.Errorf("tool_iteration content = %q, want calling tools", toolMsg.Content)
	}
	if toolMsg.Reasoning != "chain-of-thought reasoning" {
		t.Errorf("tool_iteration reasoning = %q, want chain-of-thought reasoning", toolMsg.Reasoning)
	}
	if toolMsg.ParentID == nil || *toolMsg.ParentID != fx.MessageIDs[0] {
		t.Errorf("tool_iteration parent_id = %v, want %d", toolMsg.ParentID, fx.MessageIDs[0])
	}
	wantCalls := []sfLifeExportToolCall{
		{ToolCallID: "call-1", Name: "shell", Arguments: `{"cmd":"ls"}`, Result: "file.txt", Seq: 0},
		{ToolCallID: "call-2", Name: "read", Arguments: `{"path":"a.go"}`, Result: "package main", Seq: 1},
	}
	if len(toolMsg.ToolCalls) != len(wantCalls) {
		t.Fatalf("tool_calls len = %d, want %d: %+v", len(toolMsg.ToolCalls), len(wantCalls), toolMsg.ToolCalls)
	}
	for i, want := range wantCalls {
		got := toolMsg.ToolCalls[i]
		if got != want {
			t.Errorf("tool_calls[%d] = %+v, want %+v", i, got, want)
		}
	}
	for i := 1; i < len(toolMsg.ToolCalls); i++ {
		if toolMsg.ToolCalls[i].Seq <= toolMsg.ToolCalls[i-1].Seq {
			t.Errorf("tool_calls not ordered by seq ascending: %d then %d", toolMsg.ToolCalls[i-1].Seq, toolMsg.ToolCalls[i].Seq)
		}
	}

	finalMsg := doc.Messages[2]
	if finalMsg.Role != "assistant" || finalMsg.Content != "final answer" {
		t.Errorf("final message = (%q, %q), want (assistant, final answer)", finalMsg.Role, finalMsg.Content)
	}
	if finalMsg.Reasoning != "final reasoning" {
		t.Errorf("final reasoning = %q, want final reasoning", finalMsg.Reasoning)
	}
	if finalMsg.EntryType != "message" {
		t.Errorf("final entry_type = %q, want message", finalMsg.EntryType)
	}
	if finalMsg.ParentID == nil || *finalMsg.ParentID != fx.MessageIDs[1] {
		t.Errorf("final parent_id = %v, want %d", finalMsg.ParentID, fx.MessageIDs[1])
	}
	if len(finalMsg.ToolCalls) != 0 {
		t.Errorf("final tool_calls = %+v, want empty", finalMsg.ToolCalls)
	}
}

// TestGateExportLineage pins the lineage block: empty parent on the root,
// children_ids sorted on the parent, and fork parent fields on the child.
func TestGateExportLineage(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	fx := sfLifeBuildExportFixture(t, store)

	child2, err := store.ForkSession(fx.Session.ID, fx.MessageIDs[2], "export-child-two")
	if err != nil {
		t.Fatalf("ForkSession(second): %v", err)
	}

	srcRaw, err := store.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession(source): %v", err)
	}
	srcDoc := sfLifeUnmarshalExport(t, srcRaw)
	if srcDoc.Lineage.ParentSessionID != "" {
		t.Errorf("source lineage.parent_session_id = %q, want empty", srcDoc.Lineage.ParentSessionID)
	}
	if srcDoc.Lineage.ParentKind != "" {
		t.Errorf("source lineage.parent_kind = %q, want empty", srcDoc.Lineage.ParentKind)
	}
	if srcDoc.Lineage.ParentMessageID != 0 {
		t.Errorf("source lineage.parent_message_id = %d, want 0", srcDoc.Lineage.ParentMessageID)
	}
	wantChildren := []string{fx.ChildID, child2.ID}
	sort.Strings(wantChildren)
	gotChildren := append([]string(nil), srcDoc.Lineage.ChildrenIDs...)
	if len(gotChildren) != len(wantChildren) {
		t.Fatalf("source lineage.children_ids = %v, want %v", gotChildren, wantChildren)
	}
	for i := range wantChildren {
		if gotChildren[i] != wantChildren[i] {
			t.Errorf("source lineage.children_ids[%d] = %q, want %q (sorted)", i, gotChildren[i], wantChildren[i])
		}
	}

	childRaw, err := store.ExportSession(ctx, fx.ChildID)
	if err != nil {
		t.Fatalf("ExportSession(child): %v", err)
	}
	childDoc := sfLifeUnmarshalExport(t, childRaw)
	if childDoc.Lineage.ParentSessionID != fx.Session.ID {
		t.Errorf("child lineage.parent_session_id = %q, want %q", childDoc.Lineage.ParentSessionID, fx.Session.ID)
	}
	if childDoc.Lineage.ParentKind != "fork" {
		t.Errorf("child lineage.parent_kind = %q, want fork", childDoc.Lineage.ParentKind)
	}
	if childDoc.Lineage.ParentMessageID != fx.MessageIDs[2] {
		t.Errorf("child lineage.parent_message_id = %d, want %d", childDoc.Lineage.ParentMessageID, fx.MessageIDs[2])
	}
	if len(childDoc.Lineage.ChildrenIDs) != 0 {
		t.Errorf("child lineage.children_ids = %v, want empty", childDoc.Lineage.ChildrenIDs)
	}
}
