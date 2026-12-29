package session

// Branch 07 test gate (00T-lifecycle-tests.md): validated, idempotent session
// import contract C-G6 / master GC9.
//
// RED intent: (*SQLiteStore).ImportSession, ImportResult and the
// sessions.imported_session_id column are planned symbols that do not exist
// yet (compile RED). Assertions encode C-G6 once they land:
//   ImportSession(ctx, data []byte, policy string) (ImportResult{SessionID,
//     Imported, Skipped bool, Reason string}, error)
//   Validation rejects: bad format/schema_version, invalid roles,
//     invalid entry_type, acyclic/in-range parent chain, dense tool_calls seq
//     per message, content present for message rows, duplicate/negative ids.
//   policy "new": mint session id, imported_session_id = source session id,
//     skip + report when imported_session_id already present (idempotent).
//   policy "preserve": keep source session id if free, error if taken.
//   Message ids remapped (parent_id, tool_calls.message_id, leaf_message_id)
//     in one transaction; lineage parent fields preserved verbatim,
//     children_ids ignored (derived).

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
)

func sfLifeMutateExport(t *testing.T, base []byte, mutate func(doc map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(base, &doc); err != nil {
		t.Fatalf("unmarshal base export: %v", err)
	}
	mutate(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal mutated export: %v", err)
	}
	return out
}

func sfLifeDocMessage(t *testing.T, doc map[string]any, idx int) map[string]any {
	t.Helper()
	msgs, ok := doc["messages"].([]any)
	if !ok {
		t.Fatalf("doc messages = %T, want array", doc["messages"])
	}
	if idx >= len(msgs) {
		t.Fatalf("message index %d out of range (len=%d)", idx, len(msgs))
	}
	m, ok := msgs[idx].(map[string]any)
	if !ok {
		t.Fatalf("message[%d] = %T, want object", idx, msgs[idx])
	}
	return m
}

func sfLifeDocToolCall(t *testing.T, msg map[string]any, idx int) map[string]any {
	t.Helper()
	tcs, ok := msg["tool_calls"].([]any)
	if !ok {
		t.Fatalf("tool_calls = %T, want array", msg["tool_calls"])
	}
	if idx >= len(tcs) {
		t.Fatalf("tool_calls index %d out of range (len=%d)", idx, len(tcs))
	}
	tc, ok := tcs[idx].(map[string]any)
	if !ok {
		t.Fatalf("tool_calls[%d] = %T, want object", idx, tcs[idx])
	}
	return tc
}

func sfLifeSessionCount(t *testing.T, store *SQLiteStore) int {
	t.Helper()
	list, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return len(list)
}

// TestGateImportValidation pins that every corrupt-input class in C-G6 is
// rejected with a clear error and leaves the store untouched.
func TestGateImportValidation(t *testing.T) {
	ctx := context.Background()
	storeA := sfLifeNewStore(t)
	defer storeA.Close()
	fx := sfLifeBuildExportFixture(t, storeA)
	base, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession(fixture): %v", err)
	}

	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "malformed json",
			data: []byte(`{"schema_version":1,"format":"meept-session-v1","messages":[`),
		},
		{
			name: "bad format",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				doc["format"] = "meept-session-v0"
			}),
		},
		{
			name: "bad schema version",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				doc["schema_version"] = 2
			}),
		},
		{
			name: "missing format",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				delete(doc, "format")
			}),
		},
		{
			name: "missing messages",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				delete(doc, "messages")
			}),
		},
		{
			name: "messages not array",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				doc["messages"] = "not-an-array"
			}),
		},
		{
			name: "invalid role",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocMessage(t, doc, 0)["role"] = "wizard"
			}),
		},
		{
			name: "invalid entry type",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocMessage(t, doc, 0)["entry_type"] = "totally_unknown_entry"
			}),
		},
		{
			name: "parent id out of range",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocMessage(t, doc, 1)["parent_id"] = 999999
			}),
		},
		{
			name: "negative parent id",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocMessage(t, doc, 1)["parent_id"] = -3
			}),
		},
		{
			name: "negative message id",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocMessage(t, doc, 0)["id"] = -1
			}),
		},
		{
			name: "duplicate message id",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				m0 := sfLifeDocMessage(t, doc, 0)
				m1 := sfLifeDocMessage(t, doc, 1)
				m1["id"] = m0["id"]
			}),
		},
		{
			name: "self parent cycle",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				m0 := sfLifeDocMessage(t, doc, 0)
				m0["parent_id"] = m0["id"]
			}),
		},
		{
			name: "parent cycle",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				m0 := sfLifeDocMessage(t, doc, 0)
				m1 := sfLifeDocMessage(t, doc, 1)
				m0["parent_id"] = m1["id"]
				m1["parent_id"] = m0["id"]
			}),
		},
		{
			name: "tool call seq gap",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocToolCall(t, sfLifeDocMessage(t, doc, 1), 1)["seq"] = 5
			}),
		},
		{
			name: "tool call seq duplicate",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocToolCall(t, sfLifeDocMessage(t, doc, 1), 1)["seq"] = 0
			}),
		},
		{
			name: "empty content for message row",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				sfLifeDocMessage(t, doc, 0)["content"] = ""
			}),
		},
		{
			name: "missing content key",
			data: sfLifeMutateExport(t, base, func(doc map[string]any) {
				delete(sfLifeDocMessage(t, doc, 0), "content")
			}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := sfLifeNewStore(t)
			defer target.Close()

			before := sfLifeSessionCount(t, target)
			res, err := target.ImportSession(ctx, tc.data, "new")
			if err == nil {
				t.Fatalf("ImportSession accepted invalid document (%s)", tc.name)
			}
			if err.Error() == "" {
				t.Errorf("ImportSession error is empty; want a clear validation error")
			}
			if res.Imported {
				t.Errorf("ImportResult.Imported = true on rejected document: %+v", res)
			}
			if after := sfLifeSessionCount(t, target); after != before {
				t.Errorf("sessions count changed on rejected import: before=%d after=%d", before, after)
			}
		})
	}

	t.Run("valid export accepted", func(t *testing.T) {
		target := sfLifeNewStore(t)
		defer target.Close()
		res, err := target.ImportSession(ctx, base, "new")
		if err != nil {
			t.Fatalf("ImportSession(valid): %v", err)
		}
		if !res.Imported || res.Skipped {
			t.Errorf("ImportResult = %+v, want Imported=true Skipped=false", res)
		}
	})
}

// TestGateImportRoundTrip pins export -> import fidelity under id-policy new:
// new session id, imported_session_id = source, message content/reasoning/
// entry_type/parent tree/tool calls preserved, leaf set, and re-export parity.
func TestGateImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	storeA := sfLifeNewStore(t)
	defer storeA.Close()
	fx := sfLifeBuildExportFixture(t, storeA)

	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}
	srcMsgs, err := storeA.GetMessages(fx.Session.ID, 0, 100)
	if err != nil || len(srcMsgs) != 3 {
		t.Fatalf("GetMessages(source) = (%d, %v), want 3, nil", len(srcMsgs), err)
	}
	srcCalls, err := storeA.GetToolCalls(srcMsgs[1].ID)
	if err != nil || len(srcCalls) != 2 {
		t.Fatalf("GetToolCalls(source) = (%d, %v), want 2, nil", len(srcCalls), err)
	}
	sort.Slice(srcCalls, func(i, j int) bool { return srcCalls[i].Seq < srcCalls[j].Seq })

	storeB := sfLifeNewStore(t)
	defer storeB.Close()
	res, err := storeB.ImportSession(ctx, raw, "new")
	if err != nil {
		t.Fatalf("ImportSession(new): %v", err)
	}
	if !res.Imported || res.Skipped {
		t.Errorf("ImportResult = %+v, want Imported=true Skipped=false", res)
	}
	if res.SessionID == "" {
		t.Fatalf("ImportResult.SessionID empty")
	}
	if res.SessionID == fx.Session.ID {
		t.Errorf("id-policy new reused source session id %q; want minted id", res.SessionID)
	}

	imported := storeB.Get(res.SessionID)
	if imported == nil {
		t.Fatalf("Get(imported %s) = nil", res.SessionID)
	}
	if imported.Name != fx.Session.Name {
		t.Errorf("imported Name = %q, want %q", imported.Name, fx.Session.Name)
	}
	if got := sfLifeSQLValue(t, storeB, "SELECT imported_session_id FROM sessions WHERE id = ?", res.SessionID); got != fx.Session.ID {
		t.Errorf("sessions.imported_session_id = %q, want source session id %q", got, fx.Session.ID)
	}

	msgs, err := storeB.GetMessages(res.SessionID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages(imported): %v", err)
	}
	if len(msgs) != len(srcMsgs) {
		t.Fatalf("imported message count = %d, want %d", len(msgs), len(srcMsgs))
	}
	for i := range srcMsgs {
		s, m := srcMsgs[i], msgs[i]
		if m.Role != s.Role {
			t.Errorf("msg[%d] role = %q, want %q", i, m.Role, s.Role)
		}
		if m.Content != s.Content {
			t.Errorf("msg[%d] content = %q, want %q", i, m.Content, s.Content)
		}
		if m.Reasoning != s.Reasoning {
			t.Errorf("msg[%d] reasoning = %q, want %q", i, m.Reasoning, s.Reasoning)
		}
		if m.EntryType != s.EntryType {
			t.Errorf("msg[%d] entry_type = %q, want %q", i, m.EntryType, s.EntryType)
		}
		if m.BranchID != s.BranchID {
			t.Errorf("msg[%d] branch_id = %q, want %q", i, m.BranchID, s.BranchID)
		}
	}

	// Parent tree is remapped to the new ids and preserved in shape.
	if msgs[0].ParentID != nil {
		t.Errorf("imported root parent_id = %d, want nil", *msgs[0].ParentID)
	}
	if msgs[1].ParentID == nil || *msgs[1].ParentID != msgs[0].ID {
		t.Errorf("imported msg[1] parent_id = %v, want %d", msgs[1].ParentID, msgs[0].ID)
	}
	if msgs[2].ParentID == nil || *msgs[2].ParentID != msgs[1].ID {
		t.Errorf("imported msg[2] parent_id = %v, want %d", msgs[2].ParentID, msgs[1].ID)
	}

	gotCalls, err := storeB.GetToolCalls(msgs[1].ID)
	if err != nil {
		t.Fatalf("GetToolCalls(imported): %v", err)
	}
	if len(gotCalls) != len(srcCalls) {
		t.Fatalf("imported tool calls = %d, want %d", len(gotCalls), len(srcCalls))
	}
	sort.Slice(gotCalls, func(i, j int) bool { return gotCalls[i].Seq < gotCalls[j].Seq })
	for i, want := range srcCalls {
		got := gotCalls[i]
		if got.ToolCallID != want.ToolCallID || got.ToolName != want.ToolName ||
			got.Arguments != want.Arguments || got.Result != want.Result || got.Seq != want.Seq {
			t.Errorf("tool call[%d] = {%q %q %q %q %d}, want {%q %q %q %q %d}",
				i, got.ToolCallID, got.ToolName, got.Arguments, got.Result, got.Seq,
				want.ToolCallID, want.ToolName, want.Arguments, want.Result, want.Seq)
		}
	}

	leafID, err := storeB.GetLeafMessageID(res.SessionID)
	if err != nil {
		t.Fatalf("GetLeafMessageID(imported): %v", err)
	}
	if leafID != msgs[2].ID {
		t.Errorf("imported leaf_message_id = %d, want tip %d", leafID, msgs[2].ID)
	}

	// Re-export of the imported session preserves content, reasoning, tree
	// entry types and tool calls.
	raw2, err := storeB.ExportSession(ctx, res.SessionID)
	if err != nil {
		t.Fatalf("ExportSession(re-export): %v", err)
	}
	doc2 := sfLifeUnmarshalExport(t, raw2)
	if len(doc2.Messages) != 3 {
		t.Fatalf("re-exported messages = %d, want 3", len(doc2.Messages))
	}
	if doc2.Messages[1].EntryType != "tool_iteration" || doc2.Messages[1].Reasoning != "chain-of-thought reasoning" {
		t.Errorf("re-exported msg[1] = entry_type %q reasoning %q", doc2.Messages[1].EntryType, doc2.Messages[1].Reasoning)
	}
	if len(doc2.Messages[1].ToolCalls) != 2 {
		t.Errorf("re-exported msg[1] tool_calls = %d, want 2", len(doc2.Messages[1].ToolCalls))
	}
	if doc2.Messages[2].Content != "final answer" || doc2.Messages[2].Reasoning != "final reasoning" {
		t.Errorf("re-exported msg[2] = %q / %q", doc2.Messages[2].Content, doc2.Messages[2].Reasoning)
	}
}

// TestGateImportIdempotentSkip pins the imported_session_id column/index and
// that re-importing the same source session is a reported skip with no
// duplicate rows.
func TestGateImportIdempotentSkip(t *testing.T) {
	ctx := context.Background()
	storeA := sfLifeNewStore(t)
	defer storeA.Close()
	fx := sfLifeBuildExportFixture(t, storeA)
	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	storeB := sfLifeNewStore(t)
	defer storeB.Close()

	cols := sfLifeTableInfo(t, storeB, "sessions")
	col, ok := cols["imported_session_id"]
	if !ok {
		t.Fatalf("RED: sessions has no imported_session_id column (C-G6)")
	}
	if col.notNull != 1 {
		t.Errorf("sessions.imported_session_id NOT NULL = %d, want 1", col.notNull)
	}
	var idxCount int
	if err := storeB.DB().QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND lower(sql) LIKE '%imported_session_id%'").Scan(&idxCount); err != nil {
		t.Fatalf("query imported_session_id indexes: %v", err)
	}
	if idxCount == 0 {
		t.Errorf("no index on sessions.imported_session_id")
	}

	first, err := storeB.ImportSession(ctx, raw, "new")
	if err != nil {
		t.Fatalf("ImportSession(first): %v", err)
	}
	if !first.Imported || first.Skipped {
		t.Fatalf("first ImportResult = %+v, want Imported=true Skipped=false", first)
	}
	countAfterFirst := sfLifeSessionCount(t, storeB)

	second, err := storeB.ImportSession(ctx, raw, "new")
	if err != nil {
		t.Fatalf("ImportSession(second): %v", err)
	}
	if !second.Skipped || second.Imported {
		t.Errorf("second ImportResult = %+v, want Skipped=true Imported=false", second)
	}
	if second.Reason == "" {
		t.Errorf("second ImportResult.Reason empty; want skip report reason")
	}
	if got := sfLifeSessionCount(t, storeB); got != countAfterFirst {
		t.Errorf("session count after idempotent re-import = %d, want %d (no duplicate)", got, countAfterFirst)
	}

	// Divergent content carrying the same source session id is still a skip.
	mutated := sfLifeMutateExport(t, raw, func(doc map[string]any) {
		sfLifeDocMessage(t, doc, 0)["content"] = "mutated after export"
	})
	third, err := storeB.ImportSession(ctx, mutated, "new")
	if err != nil {
		t.Fatalf("ImportSession(mutated same source): %v", err)
	}
	if !third.Skipped || third.Imported {
		t.Errorf("mutated-same-source ImportResult = %+v, want Skipped=true Imported=false", third)
	}
	if got := sfLifeSessionCount(t, storeB); got != countAfterFirst {
		t.Errorf("session count after mutated re-import = %d, want %d", got, countAfterFirst)
	}
	msgs, err := storeB.GetMessages(first.SessionID, 0, 100)
	if err != nil || len(msgs) != 3 {
		t.Fatalf("GetMessages(imported) = (%d, %v), want 3, nil", len(msgs), err)
	}
	if msgs[0].Content != "question one" {
		t.Errorf("imported session content changed by skipped re-import: %q", msgs[0].Content)
	}
}

// TestGateImportPreserveConflict pins id-policy preserve (keeps the source id
// when free) and its conflict error when the id is already taken, plus
// unknown-policy rejection.
func TestGateImportPreserveConflict(t *testing.T) {
	ctx := context.Background()
	storeA := sfLifeNewStore(t)
	defer storeA.Close()
	fx := sfLifeBuildExportFixture(t, storeA)
	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	t.Run("preserve keeps source id when free", func(t *testing.T) {
		storeB := sfLifeNewStore(t)
		defer storeB.Close()
		res, err := storeB.ImportSession(ctx, raw, "preserve")
		if err != nil {
			t.Fatalf("ImportSession(preserve): %v", err)
		}
		if !res.Imported || res.Skipped {
			t.Errorf("ImportResult = %+v, want Imported=true Skipped=false", res)
		}
		if res.SessionID != fx.Session.ID {
			t.Errorf("ImportResult.SessionID = %q, want preserved source id %q", res.SessionID, fx.Session.ID)
		}
		if got := storeB.Get(fx.Session.ID); got == nil {
			t.Fatalf("Get(preserved %s) = nil", fx.Session.ID)
		}
		msgs, err := storeB.GetMessages(fx.Session.ID, 0, 100)
		if err != nil || len(msgs) != 3 {
			t.Errorf("GetMessages(preserved) = (%d, %v), want 3, nil", len(msgs), err)
		}
	})

	t.Run("preserve errors when source id taken", func(t *testing.T) {
		storeC := sfLifeNewStore(t)
		defer storeC.Close()
		if _, err := storeC.Ensure(fx.Session.ID, "squatter"); err != nil {
			t.Fatalf("Ensure(squatter): %v", err)
		}
		res, err := storeC.ImportSession(ctx, raw, "preserve")
		if err == nil {
			t.Fatalf("ImportSession(preserve) with id already taken = nil error, want conflict error")
		}
		if res.Imported {
			t.Errorf("ImportResult.Imported = true on preserve conflict: %+v", res)
		}
		if got := sfLifeSessionCount(t, storeC); got != 1 {
			t.Errorf("session count after preserve conflict = %d, want 1", got)
		}
		if msgs, err := storeC.GetMessages(fx.Session.ID, 0, 100); err != nil || len(msgs) != 0 {
			t.Errorf("squatter session messages = (%d, %v), want 0 (no partial import)", len(msgs), err)
		}
	})

	t.Run("invalid id policy rejected", func(t *testing.T) {
		storeD := sfLifeNewStore(t)
		defer storeD.Close()
		if _, err := storeD.ImportSession(ctx, raw, "bogus"); err == nil {
			t.Errorf("ImportSession(policy=bogus) = nil error, want policy validation error")
		}
		if got := sfLifeSessionCount(t, storeD); got != 0 {
			t.Errorf("session count after invalid policy = %d, want 0", got)
		}
	})
}

// TestGateImportLineage pins C-G6 lineage handling: parent_session_id,
// parent_kind and parent_message_id are preserved verbatim while
// children_ids is ignored (derived).
func TestGateImportLineage(t *testing.T) {
	ctx := context.Background()
	storeA := sfLifeNewStore(t)
	defer storeA.Close()
	fx := sfLifeBuildExportFixture(t, storeA)

	rawChild, err := storeA.ExportSession(ctx, fx.ChildID)
	if err != nil {
		t.Fatalf("ExportSession(child): %v", err)
	}
	// Corrupt children_ids: import must ignore it (children are derived).
	rawChild = sfLifeMutateExport(t, rawChild, func(doc map[string]any) {
		lineage, ok := doc["lineage"].(map[string]any)
		if !ok {
			t.Fatalf("child export lineage = %T, want object", doc["lineage"])
		}
		lineage["children_ids"] = []any{"session-bogus-child"}
	})

	storeB := sfLifeNewStore(t)
	defer storeB.Close()
	res, err := storeB.ImportSession(ctx, rawChild, "new")
	if err != nil {
		t.Fatalf("ImportSession(child export): %v", err)
	}
	if !res.Imported || res.Skipped {
		t.Fatalf("ImportResult = %+v, want Imported=true Skipped=false", res)
	}
	if storeB.Get("session-bogus-child") != nil {
		t.Errorf("import created session-bogus-child from children_ids; children_ids must be ignored")
	}

	var parentID, parentKind string
	var parentMsgID int64
	if err := storeB.DB().QueryRow(
		"SELECT parent_session_id, parent_kind, parent_message_id FROM sessions WHERE id = ?", res.SessionID,
	).Scan(&parentID, &parentKind, &parentMsgID); err != nil {
		t.Fatalf("select imported lineage columns: %v", err)
	}
	if parentID != fx.Session.ID {
		t.Errorf("imported parent_session_id = %q, want %q", parentID, fx.Session.ID)
	}
	if parentKind != "fork" {
		t.Errorf("imported parent_kind = %q, want fork", parentKind)
	}
	if parentMsgID != fx.MessageIDs[2] {
		t.Errorf("imported parent_message_id = %d, want %d", parentMsgID, fx.MessageIDs[2])
	}

	reRaw, err := storeB.ExportSession(ctx, res.SessionID)
	if err != nil {
		t.Fatalf("ExportSession(imported child): %v", err)
	}
	doc := sfLifeUnmarshalExport(t, reRaw)
	if doc.Lineage.ParentSessionID != fx.Session.ID {
		t.Errorf("re-exported lineage.parent_session_id = %q, want %q", doc.Lineage.ParentSessionID, fx.Session.ID)
	}
	if doc.Lineage.ParentKind != "fork" {
		t.Errorf("re-exported lineage.parent_kind = %q, want fork", doc.Lineage.ParentKind)
	}
	if doc.Lineage.ParentMessageID != fx.MessageIDs[2] {
		t.Errorf("re-exported lineage.parent_message_id = %d, want %d", doc.Lineage.ParentMessageID, fx.MessageIDs[2])
	}
	if len(doc.Lineage.ChildrenIDs) != 0 {
		t.Errorf("re-exported lineage.children_ids = %v, want empty (derived)", doc.Lineage.ChildrenIDs)
	}
}

// TestGateImportStampsEndReason proves the C-G1 import writer: an imported
// session with an empty source end_reason is stamped end_reason=import, while
// a non-empty source end_reason is preserved verbatim.
func TestGateImportStampsEndReason(t *testing.T) {
	ctx := context.Background()
	storeA := sfLifeNewStore(t)
	defer storeA.Close()
	fx := sfLifeBuildExportFixture(t, storeA)
	raw, err := storeA.ExportSession(ctx, fx.Session.ID)
	if err != nil {
		t.Fatalf("ExportSession: %v", err)
	}

	// Empty source end_reason -> stamped "import".
	storeB := sfLifeNewStore(t)
	defer storeB.Close()
	res, err := storeB.ImportSession(ctx, raw, ImportPolicyNew)
	if err != nil {
		t.Fatalf("ImportSession(new): %v", err)
	}
	imported := storeB.Get(res.SessionID)
	if imported == nil {
		t.Fatalf("Get(imported %s) = nil", res.SessionID)
	}
	if imported.EndReason != EndReasonImport {
		t.Errorf("imported EndReason = %q, want %q", imported.EndReason, EndReasonImport)
	}
	if got := sfLifeSQLValue(t, storeB, "SELECT end_reason FROM sessions WHERE id = ?", res.SessionID); got != EndReasonImport {
		t.Errorf("sessions.end_reason = %q, want %q", got, EndReasonImport)
	}

	// Non-empty source end_reason is preserved.
	rawKeep := sfLifeMutateExport(t, raw, func(doc map[string]any) {
		sess, ok := doc["session"].(map[string]any)
		if !ok {
			t.Fatalf("doc.session is %T, want object", doc["session"])
		}
		sess["end_reason"] = "cli_close"
	})
	storeC := sfLifeNewStore(t)
	defer storeC.Close()
	res2, err := storeC.ImportSession(ctx, rawKeep, ImportPolicyNew)
	if err != nil {
		t.Fatalf("ImportSession(new, preserved end_reason): %v", err)
	}
	kept := storeC.Get(res2.SessionID)
	if kept == nil {
		t.Fatalf("Get(imported %s) = nil", res2.SessionID)
	}
	if kept.EndReason != "cli_close" {
		t.Errorf("imported EndReason = %q, want source value cli_close preserved", kept.EndReason)
	}
}
