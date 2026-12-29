package archive_test

// Branch 08 test gate (00T-aging-tests.md, F9b) - crash recovery in both
// directions. Crash states are simulated by mutating the hot ledger row and
// re-creating the half-applied hot state directly (no sleeps, no fault
// injection hooks).
//
// RED intent: Manager.Recover does not exist yet (compile RED).

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// TestGateAgingRecoverCommittingRollover pins the crash window after the
// archive copy committed and the ledger is 'committing' but the hot rows were
// never deleted: Recover deletes the hot rows once, flips the ledger to done,
// leaves the archive intact, and a second Recover is a no-op.
func TestGateAgingRecoverCommittingRollover(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	id := f.seed("crash-commit", true, old, "committed but not deleted")
	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, id)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	// Simulate the crash: archive copy exists, ledger still 'committing',
	// and the hot session + message rows are still present.
	sfAgingSetLedgerState(t, f.Hot.DB(), id, "committing")
	if _, err := f.Hot.DB().Exec(
		`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity) VALUES (?, ?, ?, ?, ?)`,
		id, "crash-commit", "conv-"+id, migrate.IsoTime(old), migrate.IsoTime(old),
	); err != nil {
		t.Fatalf("re-insert hot session row: %v", err)
	}
	if _, err := f.Hot.DB().Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp) VALUES (?, ?, ?, ?)`,
		id, "user", "committed but not deleted", old.UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("re-insert hot message row: %v", err)
	}
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", id); n != 1 {
		t.Fatalf("setup hot message count = %d, want 1", n)
	}

	rr, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if !sfAgingContains(rr.CompletedRollovers, id) {
		t.Errorf("Recover CompletedRollovers=%v, want %s", rr.CompletedRollovers, id)
	}
	if s := f.Hot.Get(id); s != nil {
		t.Errorf("Recover left the hot session row present: %+v", s)
	}
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", id); n != 0 {
		t.Errorf("Recover left %d hot message rows for %s, want 0", n, id)
	}
	led := sfAgingLedger(t, f.Hot.DB(), id)
	if !led.Found || led.State != "done" {
		t.Errorf("after Recover ledger = %+v, want state done", led)
	}

	// Archive untouched.
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", id); n != 1 {
		t.Errorf("archive sessions rows after recover = %d, want 1", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", id); n != 1 {
		t.Errorf("archive session_messages after recover = %d, want 1", n)
	}

	// Idempotent: second Recover completes nothing and changes nothing.
	rr2, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover (second): %v", err)
	}
	if len(rr2.CompletedRollovers) != 0 {
		t.Errorf("second Recover CompletedRollovers=%v, want empty", rr2.CompletedRollovers)
	}
	if s := f.Hot.Get(id); s != nil {
		t.Errorf("second Recover re-created hot session row")
	}
	if led2 := sfAgingLedger(t, f.Hot.DB(), id); !led2.Found || led2.State != "done" {
		t.Errorf("second Recover ledger = %+v, want state done", led2)
	}
}

// TestGateAgingRecoverThawing pins the interrupted-thaw crash window: the hot
// copies already exist under remapped message ids, the ledger is 'thawing'
// with the id map, and the archive rows were never deleted. Recover completes
// the pending archive delete and removes the ledger row exactly once.
//
// Ledger map encoding pinned here: JSON object of decimal archive message id
// -> decimal hot message id (Go map[int64]int64 encoding).
func TestGateAgingRecoverThawing(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	id := f.seed("crash-thaw", true, old, "thaw alpha content", "thaw beta content")
	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, id)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	adb := sfAgingOpenRO(t, path)

	// Read the archive aggregate to rebuild the half-applied hot state.
	var name, convID, createdAt, lastActivity string
	var leafOld sql.NullInt64
	if err := adb.QueryRow(
		`SELECT name, conversation_id, created_at, last_activity, leaf_message_id FROM sessions WHERE id = ?`, id,
	).Scan(&name, &convID, &createdAt, &lastActivity, &leafOld); err != nil {
		t.Fatalf("read archive session row: %v", err)
	}
	type archMsg struct {
		id       int64
		parentID sql.NullInt64
		role     string
		content  string
		ts       string
	}
	mrows, err := adb.Query(
		`SELECT id, parent_id, role, content, timestamp FROM session_messages WHERE session_id = ? ORDER BY id`, id,
	)
	if err != nil {
		t.Fatalf("read archive messages: %v", err)
	}
	var oldMsgs []archMsg
	for mrows.Next() {
		var m archMsg
		if err := mrows.Scan(&m.id, &m.parentID, &m.role, &m.content, &m.ts); err != nil {
			t.Fatalf("scan archive message: %v", err)
		}
		oldMsgs = append(oldMsgs, m)
	}
	if err := mrows.Err(); err != nil {
		t.Fatalf("iterate archive messages: %v", err)
	}
	mrows.Close()
	if len(oldMsgs) != 2 {
		t.Fatalf("setup archive messages = %d, want 2", len(oldMsgs))
	}

	// Rebuild the hot copies with NEW (remapped) message ids, as a thaw that
	// crashed after its hot transaction committed would leave them.
	if _, err := f.Hot.DB().Exec(
		`INSERT INTO sessions (id, name, conversation_id, created_at, last_activity) VALUES (?, ?, ?, ?, ?)`,
		id, name, convID, createdAt, lastActivity,
	); err != nil {
		t.Fatalf("insert hot session row: %v", err)
	}
	idMap := map[int64]int64{}
	newIDs := make([]int64, len(oldMsgs))
	for i, m := range oldMsgs {
		var parent any
		if m.parentID.Valid {
			parent = idMap[m.parentID.Int64]
		}
		res, err := f.Hot.DB().Exec(
			`INSERT INTO session_messages (session_id, parent_id, role, content, timestamp) VALUES (?, ?, ?, ?, ?)`,
			id, parent, m.role, m.content, m.ts,
		)
		if err != nil {
			t.Fatalf("insert hot message %d: %v", i, err)
		}
		newID, err := res.LastInsertId()
		if err != nil {
			t.Fatalf("last insert id: %v", err)
		}
		idMap[m.id] = newID
		newIDs[i] = newID
	}
	if idMap[oldMsgs[0].id] == oldMsgs[0].id {
		t.Fatalf("setup produced no id remap: %v", idMap)
	}
	if _, err := f.Hot.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, newIDs[len(newIDs)-1], id); err != nil {
		t.Fatalf("set hot leaf_message_id: %v", err)
	}

	mapJSON, err := json.Marshal(idMap)
	if err != nil {
		t.Fatalf("marshal id map: %v", err)
	}
	nowISO := migrate.IsoTime(time.Now().UTC())
	if _, err := f.Hot.DB().Exec(
		`INSERT OR REPLACE INTO session_rollover_ledger
		   (session_id, archive_file, state, message_id_map_json, created_at, updated_at)
		 VALUES (?, ?, 'thawing', ?, ?, ?)`,
		id, filepath.Base(path), string(mapJSON), nowISO, nowISO,
	); err != nil {
		t.Fatalf("insert thawing ledger row: %v", err)
	}

	rr, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if !sfAgingContains(rr.CompletedThaws, id) {
		t.Errorf("Recover CompletedThaws=%v, want %s", rr.CompletedThaws, id)
	}

	// Ledger row deleted on thaw completion.
	if led := sfAgingLedger(t, f.Hot.DB(), id); led.Found {
		t.Errorf("ledger row still present after thaw recovery: %+v", led)
	}
	// Archive rows gone.
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", id); n != 0 {
		t.Errorf("archive sessions rows after thaw recovery = %d, want 0", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", id); n != 0 {
		t.Errorf("archive session_messages after thaw recovery = %d, want 0", n)
	}
	// Hot copy intact, content preserved and not duplicated.
	if s := f.Hot.Get(id); s == nil {
		t.Errorf("hot session row missing after thaw recovery")
	}
	hotMsgs := sfAgingMessages(t, f.Hot, id)
	if len(hotMsgs) != 2 {
		t.Fatalf("hot messages after thaw recovery = %d, want 2", len(hotMsgs))
	}
	if hotMsgs[0].Content != "thaw alpha content" || hotMsgs[1].Content != "thaw beta content" {
		t.Errorf("hot contents after thaw recovery = %q, %q", hotMsgs[0].Content, hotMsgs[1].Content)
	}
	if leaf, err := f.Hot.GetLeafMessageID(id); err != nil {
		t.Errorf("GetLeafMessageID: %v", err)
	} else if leaf != hotMsgs[1].ID {
		t.Errorf("hot leaf_message_id = %d, want %d", leaf, hotMsgs[1].ID)
	}

	// Idempotent second Recover.
	rr2, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover (second): %v", err)
	}
	if len(rr2.CompletedThaws) != 0 {
		t.Errorf("second Recover CompletedThaws=%v, want empty", rr2.CompletedThaws)
	}
	if got := sfAgingMessages(t, f.Hot, id); len(got) != 2 {
		t.Errorf("second Recover duplicated hot messages: %d, want 2", len(got))
	}
}

// TestGateAgingRecoverOrphanArchiveSession pins Q2: an archive-resident
// session with NO ledger row is reported as an orphan and left untouched.
func TestGateAgingRecoverOrphanArchiveSession(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	id := f.seed("orphan-session", true, old, "orphan content")
	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, id)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	// Drop the ledger row: archive-resident session with no ledger entry.
	if _, err := f.Hot.DB().Exec(`DELETE FROM session_rollover_ledger WHERE session_id = ?`, id); err != nil {
		t.Fatalf("delete ledger row: %v", err)
	}

	rr, err := f.Mgr.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if !sfAgingContains(rr.OrphanArchiveSessions, id) {
		t.Errorf("Recover OrphanArchiveSessions=%v, want %s", rr.OrphanArchiveSessions, id)
	}
	// Orphan left untouched: still in archive, still absent from hot.
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", id); n != 1 {
		t.Errorf("orphan archive sessions rows = %d, want 1 (must not auto-delete)", n)
	}
	if s := f.Hot.Get(id); s != nil {
		t.Errorf("Recover wrongly thawed/moved orphan session into hot")
	}
}
