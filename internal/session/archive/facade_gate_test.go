package archive_test

// Branch 08 test gate (00T-aging-tests.md, F9c + F9d) - ArchivedStore
// facade: read dispatch, ErrArchivedReadOnly, auto-thaw toggle, Thaw with
// message-id remap, search fan-out opt-in, and list union.
//
// RED intent: ArchivedStore does not exist yet (compile RED).
//
// Pinned constructor shape (leaf 02 contract "Options{AutoThaw bool;
// SearchArchives bool}"):
//
//	func NewArchivedStore(hot *session.SQLiteStore, mgr *Manager, opts Options) (*ArchivedStore, error)
//
// ListWithArchives takes archive.SessionFilter (C-H2 same-package signature).

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

// Compile-time assertion: the facade IS a session.Store (C-H2).
var _ session.Store = (*archive.ArchivedStore)(nil)

func sfAgingFacade(f *sfAgingFixture, opts archive.Options) *archive.ArchivedStore {
	f.t.Helper()
	fs, err := archive.NewArchivedStore(f.Hot, f.Mgr, opts)
	if err != nil {
		f.t.Fatalf("archive.NewArchivedStore: %v", err)
	}
	f.t.Cleanup(func() { _ = fs.Close() })
	return fs
}

// --- F9c: facade read dispatch ----------------------------------------------

func TestGateAgingFacadeReadsArchive(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	archivedID := f.seed("facade-old", true, old, "archive readable content")
	hotID := f.seed("facade-hot", false, now, "hot content")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	// Metadata Get returns the archived session WITHOUT thawing.
	got := fs.Get(archivedID)
	if got == nil {
		t.Fatalf("facade.Get(%s) = nil, want archive metadata", archivedID)
	}
	if got.ID != archivedID || got.Name != "facade-old" {
		t.Errorf("facade.Get(%s) = {%s, %q}, want {%s, %q}", archivedID, got.ID, got.Name, archivedID, "facade-old")
	}
	if led := sfAgingLedger(t, f.Hot.DB(), archivedID); !led.Found || led.State != "done" {
		t.Errorf("Get thawed the archived session: ledger=%+v", led)
	}
	if f.Hot.Get(archivedID) != nil {
		t.Errorf("Get copied the archived session back into hot")
	}
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", archivedID); n != 1 {
		t.Errorf("archive session rows after metadata Get = %d, want 1", n)
	}

	// Message read with auto_thaw=false refuses with ErrArchivedReadOnly.
	if _, err := fs.GetMessages(archivedID, 0, 50); !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("GetMessages(archived, auto_thaw=false) err = %v, want ErrArchivedReadOnly", err)
	}

	// Hot session delegation works unchanged.
	if h := fs.Get(hotID); h == nil || h.ID != hotID {
		t.Errorf("facade.Get(hot %s) = %+v, want hot session", hotID, h)
	}
	hotMsgs, err := fs.GetMessages(hotID, 0, 50)
	if err != nil {
		t.Fatalf("facade.GetMessages(hot): %v", err)
	}
	if len(hotMsgs) != 1 || hotMsgs[0].Content != "hot content" {
		t.Errorf("facade.GetMessages(hot) = %+v, want 1 message %q", hotMsgs, "hot content")
	}

	// DB() returns the hot handle for the projection-cache consumer.
	if db := fs.DB(); db == nil {
		t.Errorf("facade.DB() = nil, want hot *sql.DB")
	} else if err := db.Ping(); err != nil {
		t.Errorf("facade.DB().Ping() = %v", err)
	}
}

// --- F9c: writes against archived ids are rejected --------------------------

func TestGateAgingFacadeWriteReadOnly(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	id := f.seed("write-ro", true, old, "read only archive")
	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, id)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: true})

	cases := []struct {
		name string
		err  error
	}{
		{"UpdateActivity", fs.UpdateActivity(id)},
		{"UpdateName", fs.UpdateName(id, "renamed")},
		{"UpdateDescription", fs.UpdateDescription(id, "nope")},
		{"SetForeground", fs.SetForeground(id, true)},
		{"SaveMessages", fs.SaveMessages(id, []session.Message{{Role: "user", Content: "nope"}})},
		{"Archive", fs.Archive(id, true)},
		{"SetLeafMessageID", fs.SetLeafMessageID(id, 0)},
		{"UpdateDesignation", fs.UpdateDesignation(id, session.DesignationWaitingHuman, "nope", "high")},
	}
	for _, tc := range cases {
		if tc.err == nil {
			t.Errorf("%s on archived id returned nil, want ErrArchivedReadOnly", tc.name)
			continue
		}
		if !errors.Is(tc.err, archive.ErrArchivedReadOnly) {
			t.Errorf("%s on archived id err = %v, want ErrArchivedReadOnly", tc.name, tc.err)
		}
	}

	// No write leaked to hot or the archive.
	if s := f.Hot.Get(id); s != nil {
		t.Errorf("rejected write created a hot row for archived session: %+v", s)
	}
	if led := sfAgingLedger(t, f.Hot.DB(), id); !led.Found || led.State != "done" {
		t.Errorf("rejected write mutated ledger: %+v", led)
	}
	adb := sfAgingOpenRO(t, path)
	var name string
	if err := adb.QueryRow("SELECT name FROM sessions WHERE id = ?", id).Scan(&name); err != nil {
		t.Fatalf("read archive session name: %v", err)
	}
	if name != "write-ro" {
		t.Errorf("archive session name = %q after rejected writes, want %q", name, "write-ro")
	}
}

// --- F9c: auto-thaw toggle ---------------------------------------------------

func TestGateAgingAutoThawToggle(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	archivedFalse := f.seed("autothaw-false", true, old, "stays archived alpha", "stays archived beta")
	archivedTrue := f.seed("autothaw-true", true, old, "thaws on read alpha", "thaws on read beta")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, archivedFalse) || !sfAgingContains(rep.Rolled, archivedTrue) {
		t.Fatalf("setup Rollover rolled=%v, want both %s and %s", rep.Rolled, archivedFalse, archivedTrue)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	// auto_thaw=false: message read refuses and nothing moves.
	fsOff := sfAgingFacade(f, archive.Options{AutoThaw: false})
	if _, err := fsOff.GetMessages(archivedFalse, 0, 50); !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("auto_thaw=false GetMessages err = %v, want ErrArchivedReadOnly", err)
	}
	if f.Hot.Get(archivedFalse) != nil {
		t.Errorf("auto_thaw=false GetMessages thawed the session into hot")
	}
	if led := sfAgingLedger(t, f.Hot.DB(), archivedFalse); !led.Found || led.State != "done" {
		t.Errorf("auto_thaw=false GetMessages mutated ledger: %+v", led)
	}

	// auto_thaw=true: message read thaws then returns the original content.
	fsOn := sfAgingFacade(f, archive.Options{AutoThaw: true})
	msgs, err := fsOn.GetMessages(archivedTrue, 0, 50)
	if err != nil {
		t.Fatalf("auto_thaw=true GetMessages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("auto_thaw=true GetMessages returned %d messages, want 2", len(msgs))
	}
	if msgs[0].Content != "thaws on read alpha" || msgs[1].Content != "thaws on read beta" {
		t.Errorf("auto_thaw=true GetMessages contents = %q, %q", msgs[0].Content, msgs[1].Content)
	}
	if f.Hot.Get(archivedTrue) == nil {
		t.Errorf("auto_thaw=true GetMessages did not move session back into hot")
	}
	if led := sfAgingLedger(t, f.Hot.DB(), archivedTrue); led.Found {
		t.Errorf("auto_thaw completion left a ledger row behind: %+v", led)
	}
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", archivedTrue); n != 0 {
		t.Errorf("archive still has thawed session row (count=%d)", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", archivedTrue); n != 0 {
		t.Errorf("archive still has %d rows of thawed session messages", n)
	}
	// The un-thawed session is still in the same archive file.
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", archivedFalse); n != 1 {
		t.Errorf("archive lost the non-thawed session (count=%d)", n)
	}
}

// --- F9c: Thaw remaps message ids across tree/tool_calls/vectors/FTS --------

func TestGateAgingThawRemapsMessageIDs(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-180 * sfAgingDay)
	const token = "remapzephyr"

	id := f.seed("remap-old", true, old, "first message", "second tool reply", "third leaf message")
	msgs := sfAgingMessages(t, f.Hot, id)
	if len(msgs) != 3 {
		t.Fatalf("seeded messages = %d, want 3", len(msgs))
	}
	origIDs := []int64{msgs[0].ID, msgs[1].ID, msgs[2].ID}

	// Token in the first message (triggers refresh session_messages_fts).
	if _, err := f.Hot.DB().Exec(`UPDATE session_messages SET content = ? WHERE id = ?`, "first message "+token, msgs[0].ID); err != nil {
		t.Fatalf("update first message content: %v", err)
	}
	// Parent chain m1 <- m2 <- m3.
	if _, err := f.Hot.DB().Exec(`UPDATE session_messages SET parent_id = ? WHERE id = ?`, msgs[0].ID, msgs[1].ID); err != nil {
		t.Fatalf("set parent of m2: %v", err)
	}
	if _, err := f.Hot.DB().Exec(`UPDATE session_messages SET parent_id = ? WHERE id = ?`, msgs[1].ID, msgs[2].ID); err != nil {
		t.Fatalf("set parent of m3: %v", err)
	}
	if err := f.Hot.SetLeafMessageID(id, msgs[2].ID); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}
	if err := f.Hot.SaveToolCalls(msgs[1].ID, []session.ToolCall{{
		ToolName:   "read_file",
		ToolCallID: "call_remap_1",
		Arguments:  `{"path":"x.go"}`,
		Result:     "package x",
		Seq:        1,
	}}); err != nil {
		t.Fatalf("SaveToolCalls: %v", err)
	}
	emb := make([]float32, 768)
	emb[3] = 1
	if err := f.Hot.StoreEmbedding(ctx, msgs[0].ID, emb); err != nil {
		t.Fatalf("StoreEmbedding: %v", err)
	}

	// Create a fillersession AFTER the archived one so the hot message-id
	// sequence (AUTOINCREMENT) is guaranteed to be past the archived ids.
	_ = f.seed("hot-filler", false, now, "f1", "f2", "f3")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, id)
	}
	for key := range rep.Archives {
		_ = f.archiveFile(key)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})
	if err := fs.Thaw(ctx, id); err != nil {
		t.Fatalf("Thaw(%s): %v", id, err)
	}
	// Idempotent.
	if err := fs.Thaw(ctx, id); err != nil {
		t.Fatalf("second Thaw(%s) must be a no-op, got: %v", id, err)
	}

	// Hot now holds the session with remapped ids and intact content/tree.
	newMsgs, err := fs.GetMessages(id, 0, 50)
	if err != nil {
		t.Fatalf("GetMessages after Thaw: %v", err)
	}
	if len(newMsgs) != 3 {
		t.Fatalf("messages after Thaw = %d, want 3", len(newMsgs))
	}
	wantContent := []string{"first message " + token, "second tool reply", "third leaf message"}
	for i := range newMsgs {
		if newMsgs[i].Content != wantContent[i] {
			t.Errorf("message[%d] content = %q, want %q", i, newMsgs[i].Content, wantContent[i])
		}
		if newMsgs[i].ID == origIDs[i] {
			t.Errorf("message[%d] id was not remapped (still %d)", i, newMsgs[i].ID)
		}
	}
	if !(newMsgs[0].ID < newMsgs[1].ID && newMsgs[1].ID < newMsgs[2].ID) {
		t.Errorf("remapped ids not strictly ascending: %d, %d, %d", newMsgs[0].ID, newMsgs[1].ID, newMsgs[2].ID)
	}
	if newMsgs[1].ParentID == nil || *newMsgs[1].ParentID != newMsgs[0].ID {
		t.Errorf("message[1].parent_id = %v, want %d", newMsgs[1].ParentID, newMsgs[0].ID)
	}
	if newMsgs[2].ParentID == nil || *newMsgs[2].ParentID != newMsgs[1].ID {
		t.Errorf("message[2].parent_id = %v, want %d", newMsgs[2].ParentID, newMsgs[1].ID)
	}
	leaf, err := fs.GetLeafMessageID(id)
	if err != nil {
		t.Fatalf("GetLeafMessageID after Thaw: %v", err)
	}
	if leaf != newMsgs[2].ID {
		t.Errorf("leaf_message_id = %d, want remapped leaf %d", leaf, newMsgs[2].ID)
	}

	// Tool calls remapped onto the new message id.
	tcs, err := fs.GetToolCalls(newMsgs[1].ID)
	if err != nil {
		t.Fatalf("GetToolCalls(new msg): %v", err)
	}
	if len(tcs) != 1 || tcs[0].ToolName != "read_file" || tcs[0].Arguments != `{"path":"x.go"}` {
		t.Errorf("remapped tool calls = %+v, want 1 read_file call", tcs)
	}
	if oldTcs, err := fs.GetToolCalls(origIDs[1]); err != nil || len(oldTcs) != 0 {
		t.Errorf("old message id %d still has tool calls: %+v (err=%v)", origIDs[1], oldTcs, err)
	}
	byMsg, err := fs.GetToolCallsForMessages([]int64{newMsgs[1].ID})
	if err != nil {
		t.Fatalf("GetToolCallsForMessages: %v", err)
	}
	if len(byMsg[newMsgs[1].ID]) != 1 {
		t.Errorf("GetToolCallsForMessages(new) = %+v, want 1 call", byMsg)
	}

	// Vectors remapped onto the new message id.
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM session_message_vectors WHERE message_id = ?", newMsgs[0].ID); n != 1 {
		t.Errorf("hot vector rows for new message id = %d, want 1", n)
	}
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM session_message_vectors WHERE message_id = ?", origIDs[0]); n != 0 {
		t.Errorf("hot vector rows for old message id = %d, want 0", n)
	}

	// FTS rowid remapped: hot search finds the token under the new message id.
	hits, err := f.Hot.SearchMessages(ctx, token, 10)
	if err != nil {
		t.Fatalf("SearchMessages after Thaw: %v", err)
	}
	found := false
	for _, h := range hits {
		if h.SessionID == id && h.MessageID == newMsgs[0].ID {
			found = true
		}
		if h.SessionID == id && h.MessageID == origIDs[0] {
			t.Errorf("FTS still indexes old message id %d", origIDs[0])
		}
	}
	if !found {
		t.Errorf("FTS search %q missing remapped hit (session=%s msg=%d); hits=%+v", token, id, newMsgs[0].ID, hits)
	}

	// Ledger row deleted on thaw completion.
	if led := sfAgingLedger(t, f.Hot.DB(), id); led.Found {
		t.Errorf("ledger row present after Thaw: %+v", led)
	}
	// Archive rows deleted.
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM sessions WHERE id = ?", id); n != 1 {
		t.Errorf("hot sessions rows = %d, want 1", n)
	}
}

// --- F9d: search fan-out opt-in ---------------------------------------------

func sfAgingSearchFixture(t *testing.T) (*sfAgingFixture, string, string, string) {
	t.Helper()
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	archived := f.seed("search-archived", true, old, "zephyrgate archived hit")
	hot := f.seed("search-hot", false, now, "zephyrgate hot hit")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, archived) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, archived)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}
	return f, archived, hot, path
}

func TestGateAgingSearchHotOnlyDefault(t *testing.T) {
	f, archived, hot, path := sfAgingSearchFixture(t)
	ctx := context.Background()

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false, SearchArchives: false})

	hits, err := fs.SearchMessagesWithArchives(ctx, "zephyrgate", 20, "")
	if err != nil {
		t.Fatalf("SearchMessagesWithArchives: %v", err)
	}
	if len(hits) == 0 {
		t.Fatalf("SearchMessagesWithArchives returned no hits; want hot hit for %s", hot)
	}
	for _, h := range hits {
		if h.SessionID == archived {
			t.Errorf("default search included archived session %s: %+v", archived, h)
		}
		if h.SessionID != hot {
			t.Errorf("default search returned unexpected session %s", h.SessionID)
		}
	}

	// Plain Store.SearchMessages is hot delegation -> hot-only too.
	plain, err := fs.SearchMessages(ctx, "zephyrgate", 20)
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	for _, h := range plain {
		if h.SessionID == archived {
			t.Errorf("Store.SearchMessages included archived session %s", archived)
		}
	}

	// Session-scoped search for the archived id returns nothing while fan-out
	// is off.
	scoped, err := fs.SearchMessagesWithArchives(ctx, "zephyrgate", 20, archived)
	if err != nil {
		t.Fatalf("SearchMessagesWithArchives(archived scope): %v", err)
	}
	if len(scoped) != 0 {
		t.Errorf("default archive-scoped search returned %d hits, want 0: %+v", len(scoped), scoped)
	}

	// Search did not thaw or mutate the archive.
	if led := sfAgingLedger(t, f.Hot.DB(), archived); !led.Found || led.State != "done" {
		t.Errorf("default search mutated ledger: %+v", led)
	}
	if f.Hot.Get(archived) != nil {
		t.Errorf("default search thawed the archived session")
	}
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", archived); n != 1 {
		t.Errorf("archive session rows after default search = %d, want 1", n)
	}
}

func TestGateAgingSearchIncludeArchives(t *testing.T) {
	f, archived, hot, path := sfAgingSearchFixture(t)
	ctx := context.Background()

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false, SearchArchives: true})

	hits, err := fs.SearchMessagesWithArchives(ctx, "zephyrgate", 20, "")
	if err != nil {
		t.Fatalf("SearchMessagesWithArchives: %v", err)
	}
	seen := map[string]bool{}
	for _, h := range hits {
		seen[h.SessionID] = true
		if h.SessionID == archived && h.Content == "" {
			t.Errorf("archive hit has empty content: %+v", h)
		}
	}
	if !seen[hot] {
		t.Errorf("include-archives search missing hot hit for %s (hits=%+v)", hot, hits)
	}
	if !seen[archived] {
		t.Errorf("include-archives search missing archive hit for %s (hits=%+v)", archived, hits)
	}

	// Substring fan-out also reaches archives.
	subHits, err := fs.SearchMessagesSubstringWithArchives(ctx, "ephyrga", 20, "")
	if err != nil {
		t.Fatalf("SearchMessagesSubstringWithArchives: %v", err)
	}
	subSeen := map[string]bool{}
	for _, h := range subHits {
		subSeen[h.SessionID] = true
	}
	if !subSeen[archived] {
		t.Errorf("substring include-archives search missing archive hit for %s (hits=%+v)", archived, subHits)
	}

	// Limit is honored across the fan-out.
	limited, err := fs.SearchMessagesWithArchives(ctx, "zephyrgate", 1, "")
	if err != nil {
		t.Fatalf("SearchMessagesWithArchives(limit=1): %v", err)
	}
	if len(limited) > 1 {
		t.Errorf("limit=1 returned %d hits", len(limited))
	}

	// Search never thaws or writes the archive.
	if led := sfAgingLedger(t, f.Hot.DB(), archived); !led.Found || led.State != "done" {
		t.Errorf("include-archives search mutated ledger: %+v", led)
	}
	if f.Hot.Get(archived) != nil {
		t.Errorf("include-archives search thawed the archived session")
	}
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", archived); n != 1 {
		t.Errorf("archive session rows after fan-out search = %d, want 1", n)
	}
}

// --- F9d: list union order ---------------------------------------------------

func TestGateAgingListWithArchivesOrder(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()

	hotRecent := f.seed("hot-recent", false, now.Add(-1*sfAgingDay), "hr")
	hotMid := f.seed("hot-mid", false, now.Add(-5*sfAgingDay), "hm")
	archOld := f.seed("arch-old", true, now.Add(-120*sfAgingDay), "ao")
	coldOld := f.seed("cold-old", false, now.Add(-500*sfAgingDay), "co")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, archOld) || !sfAgingContains(rep.Rolled, coldOld) {
		t.Fatalf("setup Rollover rolled=%v, want %s and %s", rep.Rolled, archOld, coldOld)
	}
	if sfAgingContains(rep.Rolled, hotRecent) || sfAgingContains(rep.Rolled, hotMid) {
		t.Fatalf("setup Rollover rolled recent hot sessions: %v", rep.Rolled)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	// Plain List stays hot-only (never includes archives).
	hotList, err := fs.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(hotList) != 2 {
		t.Errorf("List() returned %d sessions, want 2 hot-only", len(hotList))
	}
	for _, s := range hotList {
		if s.ID == archOld || s.ID == coldOld {
			t.Errorf("List() included archived session %s (%+v)", s.ID, s)
		}
	}

	all, err := fs.ListWithArchives(ctx, archive.SessionFilter{})
	if err != nil {
		t.Fatalf("ListWithArchives: %v", err)
	}
	if len(all) != 4 {
		ids := make([]string, 0, len(all))
		for _, s := range all {
			ids = append(ids, s.ID)
		}
		t.Fatalf("ListWithArchives returned %d sessions (%v), want 4", len(all), ids)
	}

	// Sort contract: archived ASC, last_activity DESC.
	wantOrder := []string{hotRecent, hotMid, coldOld, archOld}
	for i, want := range wantOrder {
		if all[i].ID != want {
			got := make([]string, 0, len(all))
			for _, s := range all {
				got = append(got, fmt.Sprintf("%s(archived=%v,%s)", s.ID, s.Archived, s.LastActivity.UTC().Format(time.RFC3339)))
			}
			t.Fatalf("ListWithArchives order = %v, want %v (position %d)", got, wantOrder, i)
		}
	}
	if all[2].Archived {
		t.Errorf("coldOld archived flag = true, want false (moved while non-archived)")
	}
	if !all[3].Archived {
		t.Errorf("archOld archived flag = false, want true")
	}
	// Metadata from the archive still carries the session's timestamps.
	if all[2].LastActivity.IsZero() {
		t.Errorf("coldOld last_activity is zero in union metadata")
	}
	if !all[1].LastActivity.Before(all[0].LastActivity) {
		t.Errorf("hotMid last_activity %v not before hotRecent %v", all[1].LastActivity, all[0].LastActivity)
	}

	// List union never thaws.
	if led := sfAgingLedger(t, f.Hot.DB(), archOld); !led.Found || led.State != "done" {
		t.Errorf("ListWithArchives mutated ledger for %s: %+v", archOld, led)
	}
	if f.Hot.Get(archOld) != nil {
		t.Errorf("ListWithArchives thawed %s into hot", archOld)
	}
}
