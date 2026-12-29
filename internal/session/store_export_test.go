package session

// Focused tests for the C-G5 meept-session-v1 export (leaf 07/05). These
// exercise the untagged code path; the branch gate file
// (meept_export_gate_test.go) pins the same contract under sf_gate_pending.

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

func expTestStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close store: %v", cerr)
		}
	})
	return store
}

type expTestFixture struct {
	Session    *Session
	ChildID    string
	MessageIDs []int64
}

func expTestBuildFixture(t *testing.T, store *SQLiteStore) expTestFixture {
	t.Helper()
	sess, err := store.Create("export-fixture")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	base := time.Now().UTC().Add(-time.Minute)
	parentID := func(id int64) *int64 { return &id }

	if err := store.SaveMessages(sess.ID, []Message{{
		Role: "user", Content: "question one", EntryType: "message", BranchID: "main", Timestamp: base,
	}}); err != nil {
		t.Fatalf("SaveMessages(user): %v", err)
	}
	msgs, err := store.GetMessages(sess.ID, 0, 50)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages user = %d, %v", len(msgs), err)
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
		t.Fatalf("SaveMessagesWithToolCalls: %v", err)
	}
	msgs, err = store.GetMessages(sess.ID, 0, 50)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("GetMessages iter = %d, %v", len(msgs), err)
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
		t.Fatalf("GetMessages final = %d, %v", len(msgs), err)
	}
	id2 := msgs[2].ID
	if err := store.SetLeafMessageID(sess.ID, id2); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}

	child, err := store.ForkSession(sess.ID, id2, "export-child")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	return expTestFixture{Session: sess, ChildID: child.ID, MessageIDs: []int64{id0, id1, id2}}
}

func TestExportSessionJSONShape(t *testing.T) {
	store := expTestStore(t)
	ctx := context.Background()
	fx := expTestBuildFixture(t, store)
	if err := store.SetEndReason(ctx, fx.Session.ID, "cli_close"); err != nil {
		t.Fatalf("SetEndReason: %v", err)
	}

	raw, err := store.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatalf("invalid JSON: %s", raw)
	}

	var doc ExportDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if doc.SchemaVersion != ExportSchemaVersion {
		t.Errorf("schema_version = %d, want %d", doc.SchemaVersion, ExportSchemaVersion)
	}
	if doc.Format != ExportFormat {
		t.Errorf("format = %q, want %q", doc.Format, ExportFormat)
	}
	if _, err := time.Parse(time.RFC3339, doc.ExportedAt); err != nil {
		t.Errorf("exported_at %q not RFC3339: %v", doc.ExportedAt, err)
	}
	if doc.Session == nil || doc.Session.ID != fx.Session.ID {
		t.Fatalf("session = %+v, want id %s", doc.Session, fx.Session.ID)
	}
	if doc.Session.EndReason != "cli_close" {
		t.Errorf("session.end_reason = %q, want cli_close", doc.Session.EndReason)
	}

	if len(doc.Messages) != 3 {
		t.Fatalf("messages len = %d, want 3", len(doc.Messages))
	}
	for i := 1; i < len(doc.Messages); i++ {
		if doc.Messages[i].ID <= doc.Messages[i-1].ID {
			t.Errorf("messages not ordered by id ascending")
		}
	}
	if doc.Messages[1].EntryType != "tool_iteration" {
		t.Errorf("message[1].entry_type = %q", doc.Messages[1].EntryType)
	}
	if doc.Messages[1].Reasoning != "chain-of-thought reasoning" {
		t.Errorf("message[1].reasoning = %q", doc.Messages[1].Reasoning)
	}
	if doc.Messages[1].ParentID == nil || *doc.Messages[1].ParentID != fx.MessageIDs[0] {
		t.Errorf("message[1].parent_id = %v", doc.Messages[1].ParentID)
	}
	if doc.Messages[0].ParentID != nil {
		t.Errorf("message[0].parent_id = %v, want nil", *doc.Messages[0].ParentID)
	}
	if len(doc.Messages[1].ToolCalls) != 2 {
		t.Fatalf("tool_calls len = %d, want 2", len(doc.Messages[1].ToolCalls))
	}
	want := []ExportToolCall{
		{ToolCallID: "call-1", Name: "shell", Arguments: `{"cmd":"ls"}`, Result: "file.txt", Seq: 0},
		{ToolCallID: "call-2", Name: "read", Arguments: `{"path":"a.go"}`, Result: "package main", Seq: 1},
	}
	for i, w := range want {
		if doc.Messages[1].ToolCalls[i] != w {
			t.Errorf("tool_calls[%d] = %+v, want %+v", i, doc.Messages[1].ToolCalls[i], w)
		}
	}
	if len(doc.Messages[2].ToolCalls) != 0 {
		t.Errorf("final tool_calls = %+v, want empty", doc.Messages[2].ToolCalls)
	}

	// Raw keys: tool_calls always present ([] for none), reasoning present.
	var generic struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("unmarshal generic: %v", err)
	}
	for i, msg := range generic.Messages {
		for _, key := range []string{
			"id", "session_id", "parent_id", "role", "content", "entry_type",
			"branch_id", "timestamp", "reasoning", "tool_calls",
		} {
			if _, ok := msg[key]; !ok {
				t.Errorf("message[%d] missing key %q", i, key)
			}
		}
	}

	if _, err := store.ExportSession(ctx, "session-does-not-exist"); err == nil {
		t.Errorf("ExportSession(missing) = nil error, want error")
	}
	if _, err := store.ExportSession(ctx, ""); err == nil {
		t.Errorf("ExportSession(empty) = nil error, want error")
	}
}

func TestExportSessionLineage(t *testing.T) {
	store := expTestStore(t)
	ctx := context.Background()
	fx := expTestBuildFixture(t, store)

	child2, err := store.ForkSession(fx.Session.ID, fx.MessageIDs[2], "export-child-two")
	if err != nil {
		t.Fatalf("ForkSession(second): %v", err)
	}

	srcRaw, err := store.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession(source): %v", err)
	}
	var src ExportDocument
	if err := json.Unmarshal(srcRaw, &src); err != nil {
		t.Fatalf("unmarshal source: %v", err)
	}
	if src.Lineage.ParentSessionID != "" || src.Lineage.ParentKind != "" || src.Lineage.ParentMessageID != 0 {
		t.Errorf("source lineage parent fields not empty: %+v", src.Lineage)
	}
	wantChildren := []string{fx.ChildID, child2.ID}
	sort.Strings(wantChildren)
	if len(src.Lineage.ChildrenIDs) != 2 || src.Lineage.ChildrenIDs[0] != wantChildren[0] || src.Lineage.ChildrenIDs[1] != wantChildren[1] {
		t.Errorf("source children_ids = %v, want %v", src.Lineage.ChildrenIDs, wantChildren)
	}

	childRaw, err := store.ExportSession(ctx, fx.ChildID)
	if err != nil {
		t.Fatalf("ExportSession(child): %v", err)
	}
	var child ExportDocument
	if err := json.Unmarshal(childRaw, &child); err != nil {
		t.Fatalf("unmarshal child: %v", err)
	}
	if child.Lineage.ParentSessionID != fx.Session.ID || child.Lineage.ParentKind != ParentKindFork {
		t.Errorf("child lineage = %+v", child.Lineage)
	}
	if child.Lineage.ParentMessageID != fx.MessageIDs[2] {
		t.Errorf("child parent_message_id = %d, want %d", child.Lineage.ParentMessageID, fx.MessageIDs[2])
	}
	if len(child.Lineage.ChildrenIDs) != 0 {
		t.Errorf("child children_ids = %v, want empty", child.Lineage.ChildrenIDs)
	}

	// Empty children marshal as [] not null.
	var rawGeneric map[string]json.RawMessage
	if err := json.Unmarshal(childRaw, &rawGeneric); err != nil {
		t.Fatalf("unmarshal raw: %v", err)
	}
	var lineage map[string]json.RawMessage
	if err := json.Unmarshal(rawGeneric["lineage"], &lineage); err != nil {
		t.Fatalf("unmarshal lineage: %v", err)
	}
	if string(lineage["children_ids"]) != "[]" {
		t.Errorf("children_ids raw = %s, want []", lineage["children_ids"])
	}
}

func TestExportSessionEmptySession(t *testing.T) {
	store := expTestStore(t)
	ctx := context.Background()
	sess, err := store.Create("empty-export")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	raw, err := store.ExportSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	var rawGeneric map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawGeneric); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(rawGeneric["messages"]) != "[]" {
		t.Errorf("empty session messages = %s, want []", rawGeneric["messages"])
	}
}
