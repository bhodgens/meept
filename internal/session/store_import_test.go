package session

// Focused tests for the C-G6 validated, idempotent session import
// (leaf 07/06). These exercise the untagged code path; the branch gate file
// (import_gate_test.go) pins the same contract under sf_gate_pending.

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func impTestStore(t *testing.T) *SQLiteStore {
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

type impTestFixture struct {
	Session    *Session
	ChildID    string
	MessageIDs []int64
}

func impTestBuildFixture(t *testing.T, store *SQLiteStore) impTestFixture {
	t.Helper()
	sess, err := store.Create("import-fixture")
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
		t.Fatalf("GetMessages after user = (%d, %v), want 1, nil", len(msgs), err)
	}
	id0 := msgs[0].ID

	if err := store.SaveMessagesWithToolCalls(sess.ID,
		[]Message{{
			Role: "assistant", Content: "calling tools", Reasoning: "chain-of-thought reasoning",
			EntryType: "tool_iteration", BranchID: "main", ParentID: parentID(id0),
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
		t.Fatalf("GetMessages after tool_iteration = (%d, %v), want 2, nil", len(msgs), err)
	}
	id1 := msgs[1].ID

	if err := store.SaveMessages(sess.ID, []Message{{
		Role: "assistant", Content: "final answer", Reasoning: "final reasoning",
		EntryType: "message", BranchID: "main", ParentID: parentID(id1),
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
	child, err := store.ForkSession(sess.ID, id2, "import-child")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	return impTestFixture{Session: sess, ChildID: child.ID, MessageIDs: []int64{id0, id1, id2}}
}

func TestImportSessionRoundTrip(t *testing.T) {
	ctx := context.Background()
	storeA := impTestStore(t)
	fx := impTestBuildFixture(t, storeA)
	if err := storeA.SetEndReason(ctx, fx.Session.ID, EndReasonCLIClose); err != nil {
		t.Fatalf("SetEndReason: %v", err)
	}
	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	srcMsgs, err := storeA.GetMessages(fx.Session.ID, 0, 100)
	if err != nil || len(srcMsgs) != 3 {
		t.Fatalf("GetMessages(source) = (%d, %v)", len(srcMsgs), err)
	}
	srcCalls, err := storeA.GetToolCalls(srcMsgs[1].ID)
	if err != nil || len(srcCalls) != 2 {
		t.Fatalf("GetToolCalls(source) = (%d, %v)", len(srcCalls), err)
	}
	sort.Slice(srcCalls, func(i, j int) bool { return srcCalls[i].Seq < srcCalls[j].Seq })

	storeB := impTestStore(t)
	res, err := storeB.ImportSession(ctx, raw, ImportPolicyNew)
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	if !res.Imported || res.Skipped || res.SessionID == "" {
		t.Fatalf("ImportResult = %+v, want imported with new session id", res)
	}
	if res.SessionID == fx.Session.ID {
		t.Errorf("policy new reused source session id %q", res.SessionID)
	}

	imported := storeB.Get(res.SessionID)
	if imported == nil {
		t.Fatalf("Get(imported) = nil")
	}
	if imported.Name != fx.Session.Name {
		t.Errorf("imported name = %q, want %q", imported.Name, fx.Session.Name)
	}
	if imported.EndReason != EndReasonCLIClose {
		t.Errorf("imported end_reason = %q, want %q", imported.EndReason, EndReasonCLIClose)
	}
	var importedSource string
	if err := storeB.DB().QueryRow(`SELECT imported_session_id FROM sessions WHERE id = ?`, res.SessionID).Scan(&importedSource); err != nil {
		t.Fatalf("select imported_session_id: %v", err)
	}
	if importedSource != fx.Session.ID {
		t.Errorf("imported_session_id = %q, want %q", importedSource, fx.Session.ID)
	}

	msgs, err := storeB.GetMessages(res.SessionID, 0, 100)
	if err != nil || len(msgs) != len(srcMsgs) {
		t.Fatalf("GetMessages(imported) = (%d, %v), want %d", len(msgs), err, len(srcMsgs))
	}
	for i := range srcMsgs {
		s, m := srcMsgs[i], msgs[i]
		if m.Role != s.Role || m.Content != s.Content || m.Reasoning != s.Reasoning ||
			m.EntryType != s.EntryType || m.BranchID != s.BranchID {
			t.Errorf("msg[%d] = {role %q content %q reasoning %q type %q branch %q}, want {%q %q %q %q %q}",
				i, m.Role, m.Content, m.Reasoning, m.EntryType, m.BranchID,
				s.Role, s.Content, s.Reasoning, s.EntryType, s.BranchID)
		}
	}
	if msgs[0].ParentID != nil || msgs[1].ParentID == nil || *msgs[1].ParentID != msgs[0].ID ||
		msgs[2].ParentID == nil || *msgs[2].ParentID != msgs[1].ID {
		t.Errorf("imported parent tree not remapped: %v %v %v", msgs[0].ParentID, msgs[1].ParentID, msgs[2].ParentID)
	}
	gotCalls, err := storeB.GetToolCalls(msgs[1].ID)
	if err != nil || len(gotCalls) != len(srcCalls) {
		t.Fatalf("GetToolCalls(imported) = (%d, %v), want %d", len(gotCalls), err, len(srcCalls))
	}
	sort.Slice(gotCalls, func(i, j int) bool { return gotCalls[i].Seq < gotCalls[j].Seq })
	for i, want := range srcCalls {
		got := gotCalls[i]
		if got.ToolCallID != want.ToolCallID || got.ToolName != want.ToolName ||
			got.Arguments != want.Arguments || got.Result != want.Result || got.Seq != want.Seq {
			t.Errorf("tool call[%d] = %+v, want %+v", i, got, want)
		}
	}
	leafID, err := storeB.GetLeafMessageID(res.SessionID)
	if err != nil || leafID != msgs[2].ID {
		t.Errorf("GetLeafMessageID(imported) = (%d, %v), want tip %d", leafID, err, msgs[2].ID)
	}

	// Re-export of the imported session preserves the message surface.
	raw2, err := storeB.ExportSession(ctx, res.SessionID)
	if err != nil {
		t.Fatalf("ExportSession(re-export): %v", err)
	}
	var doc2 ExportDocument
	if err := json.Unmarshal(raw2, &doc2); err != nil {
		t.Fatalf("unmarshal re-export: %v", err)
	}
	if len(doc2.Messages) != 3 {
		t.Fatalf("re-exported messages = %d, want 3", len(doc2.Messages))
	}
	if doc2.Messages[1].EntryType != "tool_iteration" || doc2.Messages[1].Reasoning != "chain-of-thought reasoning" {
		t.Errorf("re-exported msg[1] = type %q reasoning %q", doc2.Messages[1].EntryType, doc2.Messages[1].Reasoning)
	}
	if len(doc2.Messages[1].ToolCalls) != 2 {
		t.Errorf("re-exported msg[1] tool_calls = %d, want 2", len(doc2.Messages[1].ToolCalls))
	}
	if doc2.Messages[2].Content != "final answer" || doc2.Messages[2].Reasoning != "final reasoning" {
		t.Errorf("re-exported msg[2] = %q / %q", doc2.Messages[2].Content, doc2.Messages[2].Reasoning)
	}
	if doc2.Lineage.ParentSessionID != "" || doc2.Lineage.ParentKind != "" {
		t.Errorf("re-exported lineage of root = %+v, want empty parent", doc2.Lineage)
	}
}

func TestImportSessionIdempotentSkip(t *testing.T) {
	ctx := context.Background()
	storeA := impTestStore(t)
	fx := impTestBuildFixture(t, storeA)
	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	storeB := impTestStore(t)
	first, err := storeB.ImportSession(ctx, raw, ImportPolicyNew)
	if err != nil || !first.Imported || first.Skipped {
		t.Fatalf("first ImportSession = (%+v, %v), want imported", first, err)
	}
	list1, err := storeB.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	second, err := storeB.ImportSession(ctx, raw, ImportPolicyNew)
	if err != nil {
		t.Fatalf("second ImportSession: %v", err)
	}
	if !second.Skipped || second.Imported || second.Reason == "" {
		t.Errorf("second ImportResult = %+v, want Skipped=true Reason non-empty", second)
	}
	if second.SessionID != first.SessionID {
		t.Errorf("skip SessionID = %q, want existing %q", second.SessionID, first.SessionID)
	}
	list2, err := storeB.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list2) != len(list1) {
		t.Errorf("session count after skip = %d, want %d", len(list2), len(list1))
	}

	// Divergent content from the same source session is still a skip.
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	msgs, ok := doc["messages"].([]any)
	if !ok || len(msgs) == 0 {
		t.Fatalf("export messages = %T", doc["messages"])
	}
	m0, ok := msgs[0].(map[string]any)
	if !ok {
		t.Fatalf("messages[0] = %T", msgs[0])
	}
	m0["content"] = "mutated after export"
	mutated, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal mutated: %v", err)
	}
	third, err := storeB.ImportSession(ctx, mutated, ImportPolicyNew)
	if err != nil {
		t.Fatalf("mutated ImportSession: %v", err)
	}
	if !third.Skipped || third.Imported {
		t.Errorf("mutated-same-source ImportResult = %+v, want skipped", third)
	}
	still, err := storeB.GetMessages(first.SessionID, 0, 10)
	if err != nil || len(still) != 3 || still[0].Content != "question one" {
		t.Errorf("imported session mutated by skipped re-import: (%d, %v)", len(still), err)
	}
}

func TestImportSessionPreservePolicy(t *testing.T) {
	ctx := context.Background()
	storeA := impTestStore(t)
	fx := impTestBuildFixture(t, storeA)
	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	storeB := impTestStore(t)
	res, err := storeB.ImportSession(ctx, raw, ImportPolicyPreserve)
	if err != nil || !res.Imported || res.Skipped {
		t.Fatalf("preserve import = (%+v, %v), want imported", res, err)
	}
	if res.SessionID != fx.Session.ID {
		t.Errorf("preserve SessionID = %q, want source id %q", res.SessionID, fx.Session.ID)
	}
	if msgs, err := storeB.GetMessages(fx.Session.ID, 0, 100); err != nil || len(msgs) != 3 {
		t.Errorf("GetMessages(preserved) = (%d, %v), want 3", len(msgs), err)
	}

	storeC := impTestStore(t)
	if _, err := storeC.Ensure(fx.Session.ID, "squatter"); err != nil {
		t.Fatalf("Ensure(squatter): %v", err)
	}
	conflict, err := storeC.ImportSession(ctx, raw, ImportPolicyPreserve)
	if err == nil {
		t.Fatalf("preserve import over taken id = nil error, want conflict")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("preserve conflict error = %v, want clear already-exists message", err)
	}
	if conflict.Imported {
		t.Errorf("conflict ImportResult.Imported = true: %+v", conflict)
	}
	if msgs, err := storeC.GetMessages(fx.Session.ID, 0, 10); err != nil || len(msgs) != 0 {
		t.Errorf("squatter messages after conflict = (%d, %v), want 0", len(msgs), err)
	}

	storeD := impTestStore(t)
	if _, err := storeD.ImportSession(ctx, raw, "bogus"); err == nil {
		t.Errorf("policy bogus = nil error, want validation error")
	}
	if list, err := storeD.List(); err != nil || len(list) != 0 {
		t.Errorf("store after invalid policy = (%d, %v), want empty", len(list), err)
	}
}

func TestImportSessionLineagePreserved(t *testing.T) {
	ctx := context.Background()
	storeA := impTestStore(t)
	fx := impTestBuildFixture(t, storeA)
	rawChild, err := storeA.ExportSession(ctx, fx.ChildID)
	if err != nil {
		t.Fatalf("ExportSession(child): %v", err)
	}

	// Corrupt children_ids: import must ignore it (children are derived).
	var doc map[string]any
	if err := json.Unmarshal(rawChild, &doc); err != nil {
		t.Fatalf("unmarshal child export: %v", err)
	}
	lineage, ok := doc["lineage"].(map[string]any)
	if !ok {
		t.Fatalf("child lineage = %T", doc["lineage"])
	}
	lineage["children_ids"] = []any{"session-bogus-child"}
	rawChild, err = json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal mutated child: %v", err)
	}

	storeB := impTestStore(t)
	res, err := storeB.ImportSession(ctx, rawChild, ImportPolicyNew)
	if err != nil || !res.Imported {
		t.Fatalf("ImportSession(child) = (%+v, %v)", res, err)
	}
	if storeB.Get("session-bogus-child") != nil {
		t.Errorf("children_ids was materialized as a session row")
	}
	var parentID, parentKind string
	var parentMsgID int64
	if err := storeB.DB().QueryRow(
		`SELECT parent_session_id, parent_kind, parent_message_id FROM sessions WHERE id = ?`, res.SessionID,
	).Scan(&parentID, &parentKind, &parentMsgID); err != nil {
		t.Fatalf("select imported lineage: %v", err)
	}
	if parentID != fx.Session.ID || parentKind != ParentKindFork || parentMsgID != fx.MessageIDs[2] {
		t.Errorf("imported lineage = (%q, %q, %d), want (%q, %q, %d)",
			parentID, parentKind, parentMsgID, fx.Session.ID, ParentKindFork, fx.MessageIDs[2])
	}
	reRaw, err := storeB.ExportSession(ctx, res.SessionID)
	if err != nil {
		t.Fatalf("ExportSession(imported child): %v", err)
	}
	var reDoc ExportDocument
	if err := json.Unmarshal(reRaw, &reDoc); err != nil {
		t.Fatalf("unmarshal re-export: %v", err)
	}
	if reDoc.Lineage.ParentSessionID != fx.Session.ID || reDoc.Lineage.ParentKind != ParentKindFork ||
		reDoc.Lineage.ParentMessageID != fx.MessageIDs[2] {
		t.Errorf("re-exported lineage = %+v, want parent %q fork msg %d", reDoc.Lineage, fx.Session.ID, fx.MessageIDs[2])
	}
	if len(reDoc.Lineage.ChildrenIDs) != 0 {
		t.Errorf("re-exported children_ids = %v, want empty", reDoc.Lineage.ChildrenIDs)
	}
}

func TestImportSessionRejectsInvalidDocuments(t *testing.T) {
	ctx := context.Background()
	storeA := impTestStore(t)
	fx := impTestBuildFixture(t, storeA)
	base, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	mutate := func(fn func(doc map[string]any)) []byte {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal(base, &doc); err != nil {
			t.Fatalf("unmarshal base: %v", err)
		}
		fn(doc)
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("marshal mutated: %v", err)
		}
		return out
	}
	docMessage := func(doc map[string]any, idx int) map[string]any {
		t.Helper()
		msgs, ok := doc["messages"].([]any)
		if !ok || idx >= len(msgs) {
			t.Fatalf("messages[%d] unavailable: %T len=%d", idx, doc["messages"], len(msgs))
		}
		m, ok := msgs[idx].(map[string]any)
		if !ok {
			t.Fatalf("messages[%d] = %T", idx, msgs[idx])
		}
		return m
	}
	docToolCall := func(msg map[string]any, idx int) map[string]any {
		t.Helper()
		tcs, ok := msg["tool_calls"].([]any)
		if !ok || idx >= len(tcs) {
			t.Fatalf("tool_calls[%d] unavailable: %T", idx, msg["tool_calls"])
		}
		tc, ok := tcs[idx].(map[string]any)
		if !ok {
			t.Fatalf("tool_calls[%d] = %T", idx, tcs[idx])
		}
		return tc
	}

	cases := []struct {
		name string
		data []byte
		want string // substring of the expected error
	}{
		{"malformed json", []byte(`{"format":"meept-session-v1"`), "parse JSON"},
		{"empty", nil, "empty document"},
		{"bad format", mutate(func(d map[string]any) { d["format"] = "other" }), "format"},
		{"bad schema version", mutate(func(d map[string]any) { d["schema_version"] = 2 }), "schema_version"},
		{"missing messages", mutate(func(d map[string]any) { delete(d, "messages") }), "messages"},
		{"messages not array", mutate(func(d map[string]any) { d["messages"] = "x" }), "messages"},
		{"invalid role", mutate(func(d map[string]any) { docMessage(d, 0)["role"] = "wizard" }), "role"},
		{"invalid entry type", mutate(func(d map[string]any) { docMessage(d, 0)["entry_type"] = "nope" }), "entry_type"},
		{"parent out of range", mutate(func(d map[string]any) { docMessage(d, 1)["parent_id"] = 999999 }), "parent_id"},
		{"negative parent", mutate(func(d map[string]any) { docMessage(d, 1)["parent_id"] = -2 }), "negative"},
		{"negative message id", mutate(func(d map[string]any) { docMessage(d, 0)["id"] = -1 }), "negative"},
		{"duplicate message id", mutate(func(d map[string]any) {
			docMessage(d, 1)["id"] = docMessage(d, 0)["id"]
		}), "duplicate"},
		{"self parent", mutate(func(d map[string]any) {
			m := docMessage(d, 0)
			m["parent_id"] = m["id"]
		}), "own parent"},
		{"parent cycle", mutate(func(d map[string]any) {
			m0, m1 := docMessage(d, 0), docMessage(d, 1)
			m0["parent_id"] = m1["id"]
			m1["parent_id"] = m0["id"]
		}), "cycle"},
		{"tool seq gap", mutate(func(d map[string]any) {
			docToolCall(docMessage(d, 1), 1)["seq"] = 5
		}), "seq"},
		{"tool seq duplicate", mutate(func(d map[string]any) {
			docToolCall(docMessage(d, 1), 1)["seq"] = 0
		}), "seq"},
		{"empty content for message row", mutate(func(d map[string]any) {
			docMessage(d, 0)["content"] = ""
		}), "content"},
		{"missing content key", mutate(func(d map[string]any) {
			delete(docMessage(d, 0), "content")
		}), "content"},
		{"leaf out of range", mutate(func(d map[string]any) {
			sess, ok := d["session"].(map[string]any)
			if !ok {
				t.Fatalf("session = %T", d["session"])
			}
			sess["leaf_message_id"] = 424242
		}), "leaf_message_id"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := impTestStore(t)
			res, err := target.ImportSession(ctx, tc.data, ImportPolicyNew)
			if err == nil {
				t.Fatalf("ImportSession accepted invalid document (%s)", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to mention %q", err.Error(), tc.want)
			}
			if res.Imported || res.Skipped {
				t.Errorf("ImportResult = %+v, want zero-value on rejection", res)
			}
			if list, lerr := target.List(); lerr != nil || len(list) != 0 {
				t.Errorf("store after rejected import = (%d, %v), want empty", len(list), lerr)
			}
		})
	}
}

func TestImportSessionTxRollbackOnInsertFailure(t *testing.T) {
	ctx := context.Background()
	src := impTestStore(t)
	fx := impTestBuildFixture(t, src)
	raw, err := src.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	// Inject a mid-import failure on the second message row: the session
	// row and the first message row are inserted in the tx before it, so a
	// rollback must leave no partial session behind.
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	msgs, ok := doc["messages"].([]any)
	if !ok || len(msgs) < 2 {
		t.Fatalf("messages = %T len=%d", doc["messages"], len(msgs))
	}
	m1, ok := msgs[1].(map[string]any)
	if !ok {
		t.Fatalf("messages[1] = %T", msgs[1])
	}
	m1["content"] = "boom"
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal mutated: %v", err)
	}

	target := impTestStore(t)
	if _, err := target.DB().Exec(`CREATE TRIGGER import_fail BEFORE INSERT ON session_messages
		WHEN NEW.content = 'boom' BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	res, err := target.ImportSession(ctx, raw, ImportPolicyNew)
	if err == nil {
		t.Fatalf("ImportSession with injected insert failure = nil error, want error")
	}
	if res.Imported {
		t.Errorf("ImportResult.Imported = true on failed import: %+v", res)
	}
	if list, lerr := target.List(); lerr != nil || len(list) != 0 {
		t.Errorf("partial session left behind after rollback: (%d, %v)", len(list), lerr)
	}
}

func TestImportSessionEmptySession(t *testing.T) {
	ctx := context.Background()
	storeA := impTestStore(t)
	sess, err := storeA.Create("empty-import")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	raw, err := storeA.ExportSession(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	storeB := impTestStore(t)
	res, err := storeB.ImportSession(ctx, raw, ImportPolicyNew)
	if err != nil || !res.Imported {
		t.Fatalf("ImportSession(empty) = (%+v, %v), want imported", res, err)
	}
	msgs, err := storeB.GetMessages(res.SessionID, 0, 10)
	if err != nil || len(msgs) != 0 {
		t.Errorf("empty import messages = (%d, %v), want 0", len(msgs), err)
	}
	got := storeB.Get(res.SessionID)
	if got == nil || got.Name != "empty-import" {
		t.Errorf("imported empty session = %+v", got)
	}
}
