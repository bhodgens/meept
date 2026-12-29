package session

// Branch 05 test gate (00T-lineage-tests.md): session lineage contract C-E1.
//
// RED intent: the sessions parent columns (parent_session_id / parent_kind /
// parent_message_id), the Session JSON fields, the child_descriptors.session_id
// column, and (*SQLiteStore).SetParent / GetChildren / GetAncestors (new file
// store_lineage.go) do not exist yet. These tests fail RED on compile until
// leaf 01-session-parent-schema lands; the assertions encode the exact C-E1
// shape and the backfill contract.
//
// Features covered: F6a (parent columns, fork/delegate stamping, descriptor
// join, fork-name backfill), F6b store half (GetAncestors cycle-safe,
// GetChildren returns both kinds).

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// sfLineageOpenStore opens a SQLiteStore at an explicit path (reopen helper
// for backfill assertions lives beside it).
func sfLineageOpenStore(t *testing.T, path string) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("sfLineage: open store at %s: %v", path, err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("sfLineage: close store: %v", cerr)
		}
	})
	return store
}

func sfLineageStore(t *testing.T) *SQLiteStore {
	t.Helper()
	return sfLineageOpenStore(t, filepath.Join(t.TempDir(), "sessions.db"))
}

type sfLineageCol struct {
	name    string
	typ     string
	notNull int
	dflt    string
}

func sfLineageCols(t *testing.T, store *SQLiteStore, table string) map[string]sfLineageCol {
	t.Helper()
	rows, err := store.DB().Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatalf("sfLineage: PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	cols := map[string]sfLineageCol{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("sfLineage: scan table_info(%s): %v", table, err)
		}
		cols[name] = sfLineageCol{name: name, typ: typ, notNull: notNull, dflt: dflt.String}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("sfLineage: iterate table_info(%s): %v", table, err)
	}
	return cols
}

func sfLineageDefaultEmpty(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	return strings.Trim(s, "'\"") == ""
}

func sfLineageRequireCol(t *testing.T, cols map[string]sfLineageCol, table, name string) sfLineageCol {
	t.Helper()
	col, ok := cols[name]
	if !ok {
		t.Fatalf("RED: %s has no column %q (C-E1)", table, name)
	}
	return col
}

// TestGateLineageSchemaColumns pins C-E1 DDL: sessions parent columns with the
// exact NOT NULL DEFAULT shapes, the parent index, and child_descriptors.session_id.
func TestGateLineageSchemaColumns(t *testing.T) {
	store := sfLineageStore(t)

	scols := sfLineageCols(t, store, "sessions")
	parentID := sfLineageRequireCol(t, scols, "sessions", "parent_session_id")
	if !strings.EqualFold(parentID.typ, "TEXT") {
		t.Errorf("sessions.parent_session_id type = %q, want TEXT", parentID.typ)
	}
	if parentID.notNull != 1 {
		t.Errorf("sessions.parent_session_id NOT NULL = %d, want 1", parentID.notNull)
	}
	if !sfLineageDefaultEmpty(parentID.dflt) {
		t.Errorf("sessions.parent_session_id default = %q, want empty string", parentID.dflt)
	}

	parentKind := sfLineageRequireCol(t, scols, "sessions", "parent_kind")
	if !strings.EqualFold(parentKind.typ, "TEXT") {
		t.Errorf("sessions.parent_kind type = %q, want TEXT", parentKind.typ)
	}
	if parentKind.notNull != 1 {
		t.Errorf("sessions.parent_kind NOT NULL = %d, want 1", parentKind.notNull)
	}
	if !sfLineageDefaultEmpty(parentKind.dflt) {
		t.Errorf("sessions.parent_kind default = %q, want empty string", parentKind.dflt)
	}

	parentMsg := sfLineageRequireCol(t, scols, "sessions", "parent_message_id")
	if !strings.EqualFold(parentMsg.typ, "INTEGER") {
		t.Errorf("sessions.parent_message_id type = %q, want INTEGER", parentMsg.typ)
	}
	if parentMsg.notNull != 1 {
		t.Errorf("sessions.parent_message_id NOT NULL = %d, want 1", parentMsg.notNull)
	}
	if strings.TrimSpace(parentMsg.dflt) != "0" {
		t.Errorf("sessions.parent_message_id default = %q, want 0", parentMsg.dflt)
	}

	// Index on parent_session_id in the same migration block.
	var ddl sql.NullString
	err := store.DB().QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_sessions_parent_session'`,
	).Scan(&ddl)
	if err != nil || !ddl.Valid {
		t.Fatalf("RED: index idx_sessions_parent_session missing (C-E1): %v", err)
	}
	if !strings.Contains(ddl.String, "parent_session_id") {
		t.Errorf("idx_sessions_parent_session DDL = %q, want parent_session_id column", ddl.String)
	}

	ccols := sfLineageCols(t, store, "child_descriptors")
	descSess := sfLineageRequireCol(t, ccols, "child_descriptors", "session_id")
	if !strings.EqualFold(descSess.typ, "TEXT") {
		t.Errorf("child_descriptors.session_id type = %q, want TEXT", descSess.typ)
	}
	if descSess.notNull != 1 {
		t.Errorf("child_descriptors.session_id NOT NULL = %d, want 1", descSess.notNull)
	}
	if !sfLineageDefaultEmpty(descSess.dflt) {
		t.Errorf("child_descriptors.session_id default = %q, want empty string", descSess.dflt)
	}
}

// TestGateLineageSessionJSONFields pins C-E2 Session wire keys: parent fields
// are additive omitempty JSON keys on session.Session.
func TestGateLineageSessionJSONFields(t *testing.T) {
	sess := Session{
		ID:              "session-wire01",
		Name:            "wire",
		ParentSessionID: "session-parent01",
		ParentKind:      "fork",
		ParentMessageID: 42,
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatalf("json.Marshal(Session): %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("json.Unmarshal(Session): %v", err)
	}
	if m["parent_session_id"] != "session-parent01" {
		t.Errorf("json parent_session_id = %v, want session-parent01 (keys: %v)", m["parent_session_id"], m)
	}
	if m["parent_kind"] != "fork" {
		t.Errorf("json parent_kind = %v, want fork", m["parent_kind"])
	}
	if got, _ := m["parent_message_id"].(float64); got != 42 {
		t.Errorf("json parent_message_id = %v, want 42", m["parent_message_id"])
	}

	// omitempty: a session with no parent emits none of the keys.
	empty, err := json.Marshal(Session{ID: "session-wire02", Name: "plain"})
	if err != nil {
		t.Fatalf("json.Marshal(empty parent): %v", err)
	}
	for _, key := range []string{"parent_session_id", "parent_kind", "parent_message_id"} {
		if strings.Contains(string(empty), `"`+key+`"`) {
			t.Errorf("empty-parent session emitted %q: %s", key, empty)
		}
	}
}

// TestGateLineageSetParentAndQueries pins SetParent + GetChildren +
// GetAncestors on a chain S -> F -> G, and that GetChildren returns BOTH
// fork and delegate children.
func TestGateLineageSetParentAndQueries(t *testing.T) {
	store := sfLineageStore(t)
	ctx := context.Background()

	root, err := store.Create("lineage-root")
	if err != nil {
		t.Fatalf("Create root: %v", err)
	}
	fork, err := store.Create("lineage-fork")
	if err != nil {
		t.Fatalf("Create fork: %v", err)
	}
	grand, err := store.Create("lineage-grand")
	if err != nil {
		t.Fatalf("Create grand: %v", err)
	}
	deleg, err := store.Create("lineage-delegate")
	if err != nil {
		t.Fatalf("Create delegate: %v", err)
	}

	if err := store.SetParent(ctx, fork.ID, root.ID, "fork", 7); err != nil {
		t.Fatalf("SetParent(fork): %v", err)
	}
	if err := store.SetParent(ctx, grand.ID, fork.ID, "continuation", 0); err != nil {
		t.Fatalf("SetParent(grand): %v", err)
	}
	if err := store.SetParent(ctx, deleg.ID, root.ID, "delegate", 0); err != nil {
		t.Fatalf("SetParent(delegate): %v", err)
	}

	got := store.Get(fork.ID)
	if got == nil {
		t.Fatal("Get(fork) = nil")
	}
	if got.ParentSessionID != root.ID {
		t.Errorf("fork.ParentSessionID = %q, want %q", got.ParentSessionID, root.ID)
	}
	if got.ParentKind != "fork" {
		t.Errorf("fork.ParentKind = %q, want fork", got.ParentKind)
	}
	if got.ParentMessageID != 7 {
		t.Errorf("fork.ParentMessageID = %d, want 7", got.ParentMessageID)
	}

	// Ancestors walk parent_session_id: grand ancestors = {fork, root}.
	anc, err := store.GetAncestors(ctx, grand.ID)
	if err != nil {
		t.Fatalf("GetAncestors(grand): %v", err)
	}
	if len(anc) != 2 {
		t.Fatalf("GetAncestors(grand) = %d entries, want 2: %+v", len(anc), anc)
	}
	seen := map[string]bool{}
	for _, a := range anc {
		seen[a.ID] = true
	}
	if !seen[fork.ID] || !seen[root.ID] {
		t.Errorf("GetAncestors(grand) ids = %v, want both %s and %s", seen, fork.ID, root.ID)
	}

	ancFork, err := store.GetAncestors(ctx, fork.ID)
	if err != nil {
		t.Fatalf("GetAncestors(fork): %v", err)
	}
	if len(ancFork) != 1 || ancFork[0].ID != root.ID {
		t.Errorf("GetAncestors(fork) = %+v, want [%s]", ancFork, root.ID)
	}

	ancRoot, err := store.GetAncestors(ctx, root.ID)
	if err != nil {
		t.Fatalf("GetAncestors(root): %v", err)
	}
	if len(ancRoot) != 0 {
		t.Errorf("GetAncestors(root) = %d entries, want 0", len(ancRoot))
	}

	// Children: root has a fork child AND a delegate child.
	kids, err := store.GetChildren(ctx, root.ID)
	if err != nil {
		t.Fatalf("GetChildren(root): %v", err)
	}
	kidIDs := map[string]string{}
	for _, k := range kids {
		kidIDs[k.ID] = k.ParentKind
	}
	if len(kids) != 2 {
		t.Fatalf("GetChildren(root) = %d entries, want 2 (fork + delegate): %+v", len(kids), kids)
	}
	if kidIDs[fork.ID] != "fork" {
		t.Errorf("GetChildren(root) fork child kind = %q, want fork (ids %v)", kidIDs[fork.ID], kidIDs)
	}
	if kidIDs[deleg.ID] != "delegate" {
		t.Errorf("GetChildren(root) delegate child kind = %q, want delegate (ids %v)", kidIDs[deleg.ID], kidIDs)
	}

	emptyKids, err := store.GetChildren(ctx, grand.ID)
	if err != nil {
		t.Fatalf("GetChildren(grand): %v", err)
	}
	if len(emptyKids) != 0 {
		t.Errorf("GetChildren(grand) = %d entries, want 0", len(emptyKids))
	}
}

// TestGateLineageCycleSafe pins the cycle guard: a malformed parent cycle must
// terminate (never hang) and report an error per leaf-01 notes (depth cap /
// cycle error).
func TestGateLineageCycleSafe(t *testing.T) {
	store := sfLineageStore(t)
	ctx := context.Background()

	a, err := store.Create("cycle-a")
	if err != nil {
		t.Fatalf("Create a: %v", err)
	}
	b, err := store.Create("cycle-b")
	if err != nil {
		t.Fatalf("Create b: %v", err)
	}
	c, err := store.Create("cycle-c")
	if err != nil {
		t.Fatalf("Create c: %v", err)
	}
	if err := store.SetParent(ctx, b.ID, a.ID, "fork", 0); err != nil {
		t.Fatalf("SetParent(b): %v", err)
	}
	if err := store.SetParent(ctx, c.ID, b.ID, "fork", 0); err != nil {
		t.Fatalf("SetParent(c): %v", err)
	}
	// Force the malformed cycle a -> c with a raw write (an implementation may
	// reject cycles in SetParent itself).
	if _, err := store.DB().Exec(`UPDATE sessions SET parent_session_id = ? WHERE id = ?`, c.ID, a.ID); err != nil {
		t.Fatalf("force cycle: %v", err)
	}

	type result struct {
		anc []Session
		err error
	}
	done := make(chan result, 1)
	go func() {
		anc, gerr := store.GetAncestors(ctx, a.ID)
		done <- result{anc: anc, err: gerr}
	}()

	select {
	case res := <-done:
		if res.err == nil {
			t.Errorf("RED: GetAncestors on a parent cycle returned %d entries with nil error; want a cycle/depth error", len(res.anc))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RED: GetAncestors hung on a parent cycle (not cycle-safe)")
	}
}

// TestGateLineageForkStampsParent pins C-E1 fork writer: ForkSession stamps
// (sourceID, "fork", sourceLeafMessageID) on the forked row.
func TestGateLineageForkStampsParent(t *testing.T) {
	store := sfLineageStore(t)
	source, err := store.Create("fork-source")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.SaveMessages(source.ID, []Message{
		{Role: "user", Content: "question", Timestamp: now, EntryType: "message", BranchID: "main"},
	}); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	read, err := store.GetMessages(source.ID, 0, 10)
	if err != nil || len(read) != 1 {
		t.Fatalf("GetMessages: %v (n=%d)", err, len(read))
	}
	parentMsg := read[0].ID
	if err := store.SaveMessages(source.ID, []Message{{
		Role:      "assistant",
		Content:   "answer",
		Timestamp: now.Add(time.Second),
		EntryType: "message",
		BranchID:  "main",
		ParentID:  &parentMsg,
	}}); err != nil {
		t.Fatalf("SaveMessages assistant: %v", err)
	}
	read, _ = store.GetMessages(source.ID, 0, 10)
	leafID := read[len(read)-1].ID

	fork, err := store.ForkSession(source.ID, leafID, "")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if fork.ParentSessionID != source.ID {
		t.Errorf("RED: fork.ParentSessionID = %q, want source %q", fork.ParentSessionID, source.ID)
	}
	if fork.ParentKind != "fork" {
		t.Errorf("RED: fork.ParentKind = %q, want fork", fork.ParentKind)
	}
	if fork.ParentMessageID != leafID {
		t.Errorf("RED: fork.ParentMessageID = %d, want source leaf %d", fork.ParentMessageID, leafID)
	}

	reloaded := store.Get(fork.ID)
	if reloaded == nil {
		t.Fatalf("Get(fork %s) = nil", fork.ID)
	}
	if reloaded.ParentSessionID != source.ID || reloaded.ParentKind != "fork" || reloaded.ParentMessageID != leafID {
		t.Errorf("persisted fork row = (%q, %q, %d), want (%q, fork, %d)",
			reloaded.ParentSessionID, reloaded.ParentKind, reloaded.ParentMessageID, source.ID, leafID)
	}

	// GetChildren(source) surfaces the fork.
	kids, err := store.GetChildren(context.Background(), source.ID)
	if err != nil {
		t.Fatalf("GetChildren(source): %v", err)
	}
	found := false
	for _, k := range kids {
		if k.ID == fork.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("GetChildren(source) missing fork %s: %+v", fork.ID, kids)
	}
}

// TestGateLineageChildDescriptorJoin pins the C-E1 child_descriptors.session_id
// durable join: the record carries SessionID and joins to the child session
// row stamped with parent + kind delegate.
func TestGateLineageChildDescriptorJoin(t *testing.T) {
	store := sfLineageStore(t)
	ctx := context.Background()

	parent, err := store.Create("desc-parent")
	if err != nil {
		t.Fatalf("Create parent: %v", err)
	}
	child, err := store.Create("delegate-child")
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	if err := store.SetParent(ctx, child.ID, parent.ID, "delegate", 0); err != nil {
		t.Fatalf("SetParent(child): %v", err)
	}

	rec := ChildDescriptorRecord{
		ChildID:         "delegate-abc",
		ParentSessionID: parent.ID,
		SessionID:       child.ID,
		AgentID:         "probe",
		State:           "running",
		DescriptorJSON:  []byte(`{"version":1,"mode":"spawn"}`),
		CreatedAt:       time.Now().UTC(),
	}
	if err := store.SaveChildDescriptor(ctx, rec); err != nil {
		t.Fatalf("SaveChildDescriptor: %v", err)
	}
	stored, err := store.GetChildDescriptor(ctx, rec.ChildID)
	if err != nil {
		t.Fatalf("GetChildDescriptor: %v", err)
	}
	if stored.SessionID != child.ID {
		t.Errorf("RED: child descriptor SessionID = %q, want child session %q", stored.SessionID, child.ID)
	}

	// The durable join resolves to the child session row, whose lineage links
	// back to the parent.
	joined := store.Get(stored.SessionID)
	if joined == nil {
		t.Fatalf("store.Get(descriptor.SessionID=%q) = nil (durable join broken)", stored.SessionID)
	}
	if joined.ParentSessionID != parent.ID || joined.ParentKind != "delegate" {
		t.Errorf("joined child row parent = (%q, %q), want (%q, delegate)",
			joined.ParentSessionID, joined.ParentKind, parent.ID)
	}
}

// TestGateLineageBackfillForkLinks pins the fork-name backfill: legacy rows
// named "fork of <name>" resolve to the unique session named <name>; ambiguous
// names are skipped and counted/untouched; re-running is a no-op.
func TestGateLineageBackfillForkLinks(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sessions.db")
	quiet := slog.New(slog.DiscardHandler)

	store, err := NewSQLiteStore(dbPath, quiet)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	root, err := store.Create("base")
	if err != nil {
		t.Fatalf("Create base: %v", err)
	}
	if _, err := store.Create("dup"); err != nil {
		t.Fatalf("Create dup 1: %v", err)
	}
	if _, err := store.Create("dup"); err != nil {
		t.Fatalf("Create dup 2: %v", err)
	}

	ts := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	seedLegacy := func(id, name, conv string) {
		t.Helper()
		if _, err := store.DB().Exec(
			`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity) VALUES (?, ?, ?, ?, ?)`,
			id, name, conv, ts, ts,
		); err != nil {
			t.Fatalf("seed legacy %s: %v", id, err)
		}
	}
	seedLegacy("session-legacyfork01", "fork of base", "conv-legacyfork01")
	seedLegacy("session-legacyambig1", "fork of dup", "conv-legacyambig1")
	seedLegacy("session-legacyambig2", "fork of dup", "conv-legacyambig2")
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	// Reopen triggers migrate() -> backfill.
	reopened, err := NewSQLiteStore(dbPath, quiet)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	check := func(s *SQLiteStore, label string) {
		t.Helper()
		forkRow := s.Get("session-legacyfork01")
		if forkRow == nil {
			t.Fatalf("%s: legacy fork row missing", label)
		}
		if forkRow.ParentSessionID != root.ID {
			t.Errorf("RED: %s backfill fork parent = %q, want %q", label, forkRow.ParentSessionID, root.ID)
		}
		if forkRow.ParentKind != "fork" {
			t.Errorf("%s backfill fork kind = %q, want fork", label, forkRow.ParentKind)
		}
		for _, amb := range []string{"session-legacyambig1", "session-legacyambig2"} {
			row := s.Get(amb)
			if row == nil {
				t.Fatalf("%s: ambiguous row %s missing", label, amb)
			}
			if row.ParentSessionID != "" {
				t.Errorf("%s ambiguous row %s got parent %q, want empty (ambiguous must be skipped)",
					label, amb, row.ParentSessionID)
			}
		}
		kids, gerr := s.GetChildren(context.Background(), root.ID)
		if gerr != nil {
			t.Fatalf("%s GetChildren(root): %v", label, gerr)
		}
		found := false
		for _, k := range kids {
			if k.ID == "session-legacyfork01" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: GetChildren(root) missing backfilled fork (kids %v)", label, fmt.Sprint(kids))
		}
	}
	check(reopened, "first-open")
	if err := reopened.Close(); err != nil {
		t.Fatalf("close reopened: %v", err)
	}

	// Idempotent: a second reopen keeps the same result.
	again, err := NewSQLiteStore(dbPath, quiet)
	if err != nil {
		t.Fatalf("reopen store again: %v", err)
	}
	t.Cleanup(func() { _ = again.Close() })
	check(again, "second-open")
}

// TestGateLineageGetChildrenUnionsChildDescriptors proves GetChildren unions
// children joinable only through child_descriptors.session_id (a durable
// delegate descriptor whose parent_session_id names the parent) on both
// stores, deduplicating rows that also carry a direct parent_session_id.
func TestGateLineageGetChildrenUnionsChildDescriptors(t *testing.T) {
	ctx := context.Background()

	// SQLiteStore.
	store := sfLineageStore(t)
	parent, err := store.Create("union-parent")
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	direct, err := store.Create("union-direct")
	if err != nil {
		t.Fatalf("Create(direct): %v", err)
	}
	joined, err := store.Create("union-joined")
	if err != nil {
		t.Fatalf("Create(joined): %v", err)
	}
	if err := store.SetParent(ctx, direct.ID, parent.ID, ParentKindFork, 0); err != nil {
		t.Fatalf("SetParent(direct): %v", err)
	}
	for _, rec := range []ChildDescriptorRecord{
		{ChildID: "delegate-union-direct", ParentSessionID: parent.ID, SessionID: direct.ID,
			AgentID: "probe", State: "completed",
			DescriptorJSON: []byte(`{"version":1,"mode":"spawn"}`), CreatedAt: time.Now().UTC()},
		{ChildID: "delegate-union-joined", ParentSessionID: parent.ID, SessionID: joined.ID,
			AgentID: "probe", State: "running",
			DescriptorJSON: []byte(`{"version":1,"mode":"spawn"}`), CreatedAt: time.Now().UTC()},
	} {
		if err := store.SaveChildDescriptor(ctx, rec); err != nil {
			t.Fatalf("SaveChildDescriptor(%s): %v", rec.ChildID, err)
		}
	}
	kids, err := store.GetChildren(ctx, parent.ID)
	if err != nil {
		t.Fatalf("GetChildren(parent): %v", err)
	}
	if len(kids) != 2 {
		t.Fatalf("SQLite GetChildren(parent) = %d entries, want 2 (deduped direct + descriptor join): %+v", len(kids), kids)
	}
	seen := map[string]int{}
	for _, k := range kids {
		seen[k.ID]++
	}
	if seen[direct.ID] != 1 || seen[joined.ID] != 1 {
		t.Errorf("SQLite GetChildren ids = %v, want %s and %s exactly once each", seen, direct.ID, joined.ID)
	}

	// MemoryStore twin.
	mem := NewMemoryStore(nil)
	mParent, err := mem.Create("union-parent")
	if err != nil {
		t.Fatalf("mem.Create(parent): %v", err)
	}
	mDirect, err := mem.Create("union-direct")
	if err != nil {
		t.Fatalf("mem.Create(direct): %v", err)
	}
	mJoined, err := mem.Create("union-joined")
	if err != nil {
		t.Fatalf("mem.Create(joined): %v", err)
	}
	if err := mem.SetParent(ctx, mDirect.ID, mParent.ID, ParentKindFork, 0); err != nil {
		t.Fatalf("mem.SetParent(direct): %v", err)
	}
	for _, rec := range []ChildDescriptorRecord{
		{ChildID: "delegate-mem-direct", ParentSessionID: mParent.ID, SessionID: mDirect.ID,
			AgentID: "probe", State: "completed",
			DescriptorJSON: []byte(`{"version":1,"mode":"spawn"}`), CreatedAt: time.Now().UTC()},
		{ChildID: "delegate-mem-joined", ParentSessionID: mParent.ID, SessionID: mJoined.ID,
			AgentID: "probe", State: "running",
			DescriptorJSON: []byte(`{"version":1,"mode":"spawn"}`), CreatedAt: time.Now().UTC()},
	} {
		if err := mem.SaveChildDescriptor(ctx, rec); err != nil {
			t.Fatalf("mem.SaveChildDescriptor(%s): %v", rec.ChildID, err)
		}
	}
	mKids, err := mem.GetChildren(ctx, mParent.ID)
	if err != nil {
		t.Fatalf("mem.GetChildren(parent): %v", err)
	}
	if len(mKids) != 2 {
		t.Fatalf("Memory GetChildren(parent) = %d entries, want 2 (deduped direct + descriptor join): %+v", len(mKids), mKids)
	}
	mSeen := map[string]int{}
	for _, k := range mKids {
		mSeen[k.ID]++
	}
	if mSeen[mDirect.ID] != 1 || mSeen[mJoined.ID] != 1 {
		t.Errorf("Memory GetChildren ids = %v, want %s and %s exactly once each", mSeen, mDirect.ID, mJoined.ID)
	}
}

// TestMemoryStoreForkCopiesFidelityFields proves the MemoryStore fork copies
// the v2 message fidelity fields (reasoning, parts, metadata, agent_id) the
// SQLite fork persists, instead of dropping them to zero values.
func TestMemoryStoreForkCopiesFidelityFields(t *testing.T) {
	store := NewMemoryStore(nil)
	src, err := store.Create("fork-fidelity-src")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	ts := time.Now().UTC().Truncate(time.Second)
	if err := store.SaveMessages(src.ID, []Message{{
		Role:      "assistant",
		Content:   "answer",
		Reasoning: "chain-of-thought",
		Parts:     []llm.ContentPart{{Type: "text", Text: "answer"}},
		Metadata:  map[string]string{"marker": "1"},
		AgentID:   "agent-7",
		Model:     "m1",
		EntryType: "message",
		BranchID:  "main",
		Timestamp: ts,
	}}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}
	msgs, err := store.GetMessages(src.ID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("GetMessages = (%d, %v), want 1, nil", len(msgs), err)
	}
	fork, err := store.ForkSession(src.ID, msgs[0].ID, "")
	if err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	forked, err := store.GetMessages(fork.ID, 0, 10)
	if err != nil || len(forked) != 1 {
		t.Fatalf("GetMessages(fork) = (%d, %v), want 1, nil", len(forked), err)
	}
	got := forked[0]
	if got.Reasoning != "chain-of-thought" {
		t.Errorf("forked Reasoning = %q, want chain-of-thought", got.Reasoning)
	}
	if len(got.Parts) != 1 || got.Parts[0].Text != "answer" {
		t.Errorf("forked Parts = %+v, want one text part 'answer'", got.Parts)
	}
	if got.Metadata["marker"] != "1" {
		t.Errorf("forked Metadata = %v, want marker=1", got.Metadata)
	}
	if got.AgentID != "agent-7" {
		t.Errorf("forked AgentID = %q, want agent-7", got.AgentID)
	}
}

// TestMemoryStoreSaveMessagesBumpsLastActivityMax proves SaveMessages parity
// with SQLiteStore (GC1/C-A1): LastActivity becomes max(existing, newest
// message timestamp), an older message never moves it backward, zero
// timestamps are ignored, and created/activity stamps are UTC.
func TestMemoryStoreSaveMessagesBumpsLastActivityMax(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(nil)
	sess, err := store.CreateSession(ctx, CreateParams{Name: "recency", CreateConversationID: true})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	stored := store.Get(sess.ID)
	if stored == nil {
		t.Fatalf("Get(%s) = nil", sess.ID)
	}
	if got := stored.CreatedAt.Location(); got != time.UTC {
		t.Errorf("CreatedAt location = %v, want UTC", got)
	}
	if got := stored.LastActivity.Location(); got != time.UTC {
		t.Errorf("LastActivity location = %v, want UTC", got)
	}

	base := stored.LastActivity
	newer := base.Add(time.Hour)
	if err := store.SaveMessages(sess.ID, []Message{{Role: "assistant", Content: "new", Timestamp: newer}}); err != nil {
		t.Fatalf("SaveMessages(newer): %v", err)
	}
	if got := store.Get(sess.ID).LastActivity; !got.Equal(newer.UTC()) {
		t.Errorf("LastActivity after newer message = %v, want %v", got, newer.UTC())
	}

	if err := store.SaveMessages(sess.ID, []Message{{Role: "user", Content: "old", Timestamp: base.Add(-time.Hour)}}); err != nil {
		t.Fatalf("SaveMessages(older): %v", err)
	}
	if got := store.Get(sess.ID).LastActivity; !got.Equal(newer.UTC()) {
		t.Errorf("LastActivity after older message = %v, want preserved %v", got, newer.UTC())
	}

	if err := store.SaveMessages(sess.ID, []Message{{Role: "user", Content: "no timestamp"}}); err != nil {
		t.Fatalf("SaveMessages(zero timestamp): %v", err)
	}
	if got := store.Get(sess.ID).LastActivity; !got.Equal(newer.UTC()) {
		t.Errorf("LastActivity after zero-timestamp message = %v, want preserved %v", got, newer.UTC())
	}
}
