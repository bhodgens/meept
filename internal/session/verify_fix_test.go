package session

// Focused unit tests for the C-F2 safe repair engine (verify_fix.go).
// Each test seeds faults directly into a temp SQLite store and asserts the
// safe repair set repairs + reports counts, while report-only classes stay
// byte-identical.

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

func newVerifyFixTestStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("close store: %v", cerr)
		}
	})
	return store
}

func verifyFixSeedMsg(t *testing.T, store *SQLiteStore, sessionID string, parentID any, content string) int64 {
	t.Helper()
	res, err := store.DB().Exec(
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, 'assistant', ?, '2026-12-28T10:00:00Z', ?, 'message', 'main')`,
		sessionID, content, parentID)
	if err != nil {
		t.Fatalf("seed message: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("seed message id: %v", err)
	}
	return id
}

func verifyFixSeedNoFK(t *testing.T, store *SQLiteStore, sessionID string, parentID any, content string) int64 {
	t.Helper()
	ctx := context.Background()
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("acquire conn: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("fk off: %v", err)
	}
	res, err := conn.ExecContext(ctx,
		`INSERT INTO session_messages (session_id, role, content, timestamp, parent_id, entry_type, branch_id)
		 VALUES (?, 'assistant', ?, '2026-12-28T10:00:00Z', ?, 'message', 'main')`,
		sessionID, content, parentID)
	if _, onErr := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); onErr != nil {
		t.Fatalf("fk on: %v", onErr)
	}
	if err != nil {
		t.Fatalf("seed message no fk: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("seed message id: %v", err)
	}
	return id
}

func verifyFixCleanSession(t *testing.T, store *SQLiteStore, name string) (string, int64) {
	t.Helper()
	sess, err := store.Create(name)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	m1 := verifyFixSeedMsg(t, store, sess.ID, nil, "hello")
	m2 := verifyFixSeedMsg(t, store, sess.ID, m1, "hi")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, m2, sess.ID); err != nil {
		t.Fatalf("set leaf: %v", err)
	}
	return sess.ID, m2
}

func verifyFixInt64(t *testing.T, store *SQLiteStore, q string, args ...any) int64 {
	t.Helper()
	var v sql.NullInt64
	if err := store.DB().QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("query %q: %v", q, err)
	}
	return v.Int64
}

func TestVerifyFixSafeSet(t *testing.T) {
	store := newVerifyFixTestStore(t)
	sessID, m2 := verifyFixCleanSession(t, store, "fix-safe")

	// TREE_PARENT_MISSING on a new tip m3.
	m3 := verifyFixSeedNoFK(t, store, sessID, int64(987654321), "broken parent")
	// LEAF_DANGLING.
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("set dangling leaf: %v", err)
	}
	// SCHEMA_VERSION_RANGE behind.
	if _, err := store.DB().Exec(`UPDATE sessions SET schema_version = 0 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("set schema_version 0: %v", err)
	}
	// ORPHAN_PROJECTION + ORPHAN_DESCRIPTOR.
	if _, err := store.DB().Exec(
		`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES ('ghost-proj', 'k', 1, 0, '{}')`,
	); err != nil {
		t.Fatalf("seed orphan projection: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO child_descriptors (child_id, parent_session_id, session_id, agent_id, state, descriptor_json, created_at, updated_at)
		 VALUES ('ghost-child', 'ghost-parent', 'ghost-sess', '', 'pending', '{}', '2026-12-28T10:00:00Z', '2026-12-28T10:00:00Z')`,
	); err != nil {
		t.Fatalf("seed orphan descriptor: %v", err)
	}

	repaired, report, err := VerifyAndFix(context.Background(), store, VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyAndFix: %v", err)
	}
	if report.Errors != 0 {
		t.Errorf("post-fix errors = %d, want 0 (findings: %+v)", report.Errors, report.Findings)
	}
	for _, code := range []string{
		codeTreeParentMissing, codeLeafDangling, codeOrphanProjection,
		codeOrphanDescriptor, codeSchemaVersionRange,
	} {
		if repaired[code] < 1 {
			t.Errorf("repaired[%s] = %d, want >= 1 (map: %v)", code, repaired[code], repaired)
		}
	}

	if got := verifyFixInt64(t, store, `SELECT parent_id FROM session_messages WHERE id = ?`, m3); got != m2 {
		t.Errorf("m3.parent_id = %d, want %d", got, m2)
	}
	if got := verifyFixInt64(t, store, `SELECT leaf_message_id FROM sessions WHERE id = ?`, sessID); got != m3 {
		t.Errorf("leaf = %d, want tip %d", got, m3)
	}
	if got := verifyFixInt64(t, store, `SELECT schema_version FROM sessions WHERE id = ?`, sessID); got != SessionFormatVersion {
		t.Errorf("schema_version = %d, want %d", got, SessionFormatVersion)
	}
	if n := verifyFixInt64(t, store, `SELECT COUNT(*) FROM session_projection_cache WHERE session_id = 'ghost-proj'`); n != 0 {
		t.Errorf("orphan projection rows = %d, want 0", n)
	}
	if n := verifyFixInt64(t, store, `SELECT COUNT(*) FROM child_descriptors WHERE child_id = 'ghost-child'`); n != 0 {
		t.Errorf("orphan descriptor rows = %d, want 0", n)
	}
}

func TestVerifyFixReportOnlyUntouched(t *testing.T) {
	store := newVerifyFixTestStore(t)

	// Session A: 2-message cycle.
	sessA, err := store.Create("fix-cycle")
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	a1 := verifyFixSeedMsg(t, store, sessA.ID, nil, "a1")
	a2 := verifyFixSeedMsg(t, store, sessA.ID, a1, "a2")
	if _, err := store.DB().Exec(`UPDATE session_messages SET parent_id = ? WHERE id = ?`, a2, a1); err != nil {
		t.Fatalf("close cycle: %v", err)
	}
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, a2, sessA.ID); err != nil {
		t.Fatalf("set leaf A: %v", err)
	}

	// Session B: parent points into session A.
	sessB, err := store.Create("fix-cross")
	if err != nil {
		t.Fatalf("create B: %v", err)
	}
	b1 := verifyFixSeedMsg(t, store, sessB.ID, a1, "b1")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, b1, sessB.ID); err != nil {
		t.Fatalf("set leaf B: %v", err)
	}

	repaired, report, err := VerifyAndFix(context.Background(), store, VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyAndFix: %v", err)
	}
	if report.Errors < 2 {
		t.Errorf("post-fix errors = %d, want >= 2 (cycle + cross-session)", report.Errors)
	}
	if repaired[codeTreeCycle] != 0 || repaired[codeTreeParentCrossSession] != 0 {
		t.Errorf("report-only codes repaired: %v", repaired)
	}
	if len(repaired) != 0 {
		t.Errorf("repaired map = %v, want empty (no safe faults seeded)", repaired)
	}
	if got := verifyFixInt64(t, store, `SELECT parent_id FROM session_messages WHERE id = ?`, a1); got != a2 {
		t.Errorf("cycle a1.parent_id = %d, want unchanged %d", got, a2)
	}
	if got := verifyFixInt64(t, store, `SELECT parent_id FROM session_messages WHERE id = ?`, a2); got != a1 {
		t.Errorf("cycle a2.parent_id = %d, want unchanged %d", got, a1)
	}
	if got := verifyFixInt64(t, store, `SELECT parent_id FROM session_messages WHERE id = ?`, b1); got != a1 {
		t.Errorf("cross b1.parent_id = %d, want unchanged %d", got, a1)
	}
	if got := verifyFixInt64(t, store, `SELECT leaf_message_id FROM sessions WHERE id = ?`, sessA.ID); got != a2 {
		t.Errorf("leaf A = %d, want unchanged %d", got, a2)
	}
}

func TestVerifyFixFTSAndLeafCrossSession(t *testing.T) {
	store := newVerifyFixTestStore(t)
	sessID, _ := verifyFixCleanSession(t, store, "fix-fts")
	otherID, _ := verifyFixCleanSession(t, store, "fix-fts-other")

	// Remove the porter row for message 1 -> FTS_MISSING_ROW.
	if _, err := store.DB().Exec(`DELETE FROM session_messages_fts WHERE CAST(message_id AS INTEGER) = 1`); err != nil {
		t.Fatalf("delete porter fts row: %v", err)
	}
	// Insert orphan rows in both mirrors -> FTS_ORPHAN_ROW.
	if _, err := store.DB().Exec(
		`INSERT INTO session_messages_fts(message_id, session_id, role, content) VALUES (999999, 'ghost-fts', 'user', 'orphan')`,
	); err != nil {
		t.Fatalf("insert orphan porter row: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO session_messages_fts_trigram(rowid, content) VALUES (888888, 'orphan trigram')`,
	); err != nil {
		t.Fatalf("insert orphan trigram row: %v", err)
	}
	// LEAF_CROSS_SESSION: leaf points at the other session's message 1.
	otherMsg := verifyFixSeedMsg(t, store, otherID, nil, "other")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, otherMsg, sessID); err != nil {
		t.Fatalf("set cross-session leaf: %v", err)
	}

	repaired, report, err := VerifyAndFix(context.Background(), store, VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyAndFix: %v", err)
	}
	if repaired[codeFTSMissingRow] < 1 {
		t.Errorf("repaired[%s] = %d, want >= 1 (%v)", codeFTSMissingRow, repaired[codeFTSMissingRow], repaired)
	}
	if repaired[codeFTSOrphanRow] < 2 {
		t.Errorf("repaired[%s] = %d, want >= 2 (%v)", codeFTSOrphanRow, repaired[codeFTSOrphanRow], repaired)
	}
	if repaired[codeLeafCrossSession] < 1 {
		t.Errorf("repaired[%s] = %d, want >= 1 (%v)", codeLeafCrossSession, repaired[codeLeafCrossSession], repaired)
	}
	if report.Errors != 0 {
		t.Errorf("post-fix errors = %d, want 0 (findings: %+v)", report.Errors, report.Findings)
	}
	for _, f := range report.Findings {
		if f.Code == codeFTSMissingRow || f.Code == codeFTSOrphanRow {
			t.Errorf("post-fix FTS finding remains: %+v", f)
		}
	}
	// Missing porter row reindexed for message 1.
	if n := verifyFixInt64(t, store, `SELECT COUNT(*) FROM session_messages_fts WHERE CAST(message_id AS INTEGER) = 1`); n != 1 {
		t.Errorf("porter row for message 1 = %d, want 1", n)
	}
	// Orphan rows gone from both mirrors.
	if n := verifyFixInt64(t, store, `SELECT COUNT(*) FROM session_messages_fts WHERE CAST(message_id AS INTEGER) = 999999`); n != 0 {
		t.Errorf("orphan porter row remains: %d", n)
	}
	if n := verifyFixInt64(t, store, `SELECT COUNT(*) FROM session_messages_fts_trigram WHERE rowid = 888888`); n != 0 {
		t.Errorf("orphan trigram row remains: %d", n)
	}
}

func TestVerifyFixScopeDoesNotTouchOtherSessions(t *testing.T) {
	store := newVerifyFixTestStore(t)
	cleanID, _ := verifyFixCleanSession(t, store, "fix-scope-clean")
	faultID, _ := verifyFixCleanSession(t, store, "fix-scope-fault")
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, faultID); err != nil {
		t.Fatalf("seed dangling leaf: %v", err)
	}

	// Scoped to the clean session: nothing repaired, fault untouched.
	repaired, _, err := VerifyAndFix(context.Background(), store, VerifyOptions{SessionID: cleanID, IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyAndFix scoped clean: %v", err)
	}
	if len(repaired) != 0 {
		t.Errorf("scoped clean repaired = %v, want empty", repaired)
	}
	if got := verifyFixInt64(t, store, `SELECT leaf_message_id FROM sessions WHERE id = ?`, faultID); got != 987654321 {
		t.Errorf("faulted session leaf = %d, want untouched 987654321", got)
	}

	// Scoped to the faulty session: repaired.
	repaired, report, err := VerifyAndFix(context.Background(), store, VerifyOptions{SessionID: faultID, IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyAndFix scoped fault: %v", err)
	}
	if repaired[codeLeafDangling] < 1 {
		t.Errorf("scoped fault repaired[%s] = %d, want >= 1", codeLeafDangling, repaired[codeLeafDangling])
	}
	if report.Errors != 0 {
		t.Errorf("scoped fault post-fix errors = %d, want 0", report.Errors)
	}
}

func TestVerifyFixRPCHandlerShape(t *testing.T) {
	store := newVerifyFixTestStore(t)
	sessID, _ := verifyFixCleanSession(t, store, "rpc-shape")
	quiet := slog.New(slog.DiscardHandler)
	mb := bus.New(nil, quiet)
	t.Cleanup(mb.Close)
	h := NewHandler(store, mb, quiet)

	// Clean store, no params.
	res, err := h.handleVerify(&models.BusMessage{Payload: []byte(`{}`)})
	if err != nil {
		t.Fatalf("handleVerify clean: %v", err)
	}
	rep, ok := res.(*VerifyReport)
	if !ok {
		t.Fatalf("handleVerify returned %T, want *VerifyReport", res)
	}
	if rep.Sessions != 1 || rep.Messages != 2 || rep.Errors != 0 || len(rep.Findings) != 0 {
		t.Errorf("clean report = %+v, want 1 session / 2 messages / no findings", rep)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal report map: %v", err)
	}
	for _, key := range []string{"findings", "sessions", "messages", "errors", "warnings"} {
		if _, ok := m[key]; !ok {
			t.Errorf("VerifyReport JSON missing key %q: %s", key, raw)
		}
	}

	// Faulted session with include_warnings toggle.
	if _, err := store.DB().Exec(`UPDATE sessions SET leaf_message_id = 987654321 WHERE id = ?`, sessID); err != nil {
		t.Fatalf("seed dangling leaf: %v", err)
	}
	if _, err := store.DB().Exec(
		`INSERT INTO session_projection_cache (session_id, key, ver, seq, val) VALUES ('ghost-rpc', 'k', 1, 0, '{}')`,
	); err != nil {
		t.Fatalf("seed orphan projection: %v", err)
	}
	params, err := json.Marshal(map[string]any{"session_id": sessID, "include_warnings": true})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	resWarn, err := h.handleVerify(&models.BusMessage{Payload: params})
	if err != nil {
		t.Fatalf("handleVerify with warnings: %v", err)
	}
	repWarn := resWarn.(*VerifyReport)
	hasLeaf, hasProj := false, false
	for _, f := range repWarn.Findings {
		if f.Code == codeLeafDangling && f.SessionID == sessID {
			hasLeaf = true
		}
		if f.Code == codeOrphanProjection {
			hasProj = true
		}
	}
	if !hasLeaf || !hasProj {
		t.Errorf("include_warnings=true findings = %+v, want LEAF_DANGLING + ORPHAN_PROJECTION", repWarn.Findings)
	}

	noWarnParams, err := json.Marshal(map[string]any{"session_id": sessID, "include_warnings": false})
	if err != nil {
		t.Fatalf("marshal no-warn params: %v", err)
	}
	resNoWarn, err := h.handleVerify(&models.BusMessage{Payload: noWarnParams})
	if err != nil {
		t.Fatalf("handleVerify without warnings: %v", err)
	}
	repNoWarn := resNoWarn.(*VerifyReport)
	for _, f := range repNoWarn.Findings {
		if f.Code == codeOrphanProjection {
			t.Errorf("include_warnings=false leaked ORPHAN_PROJECTION: %+v", repNoWarn.Findings)
		}
	}
	if repNoWarn.Errors < 1 {
		t.Errorf("include_warnings=false errors = %d, want >= 1", repNoWarn.Errors)
	}

	// MemoryStore (no SQL handle) returns an explicit error, never an empty report.
	mem := NewMemoryStore(quiet)
	memHandler := NewHandler(mem, mb, quiet)
	if _, err := memHandler.handleVerify(&models.BusMessage{Payload: []byte(`{}`)}); err == nil {
		t.Errorf("handleVerify on MemoryStore = nil error, want unsupported-store error")
	}
}

func TestVerifyFixCleanStoreNoWrites(t *testing.T) {
	store := newVerifyFixTestStore(t)
	verifyFixCleanSession(t, store, "fix-clean")

	repaired, report, err := VerifyAndFix(context.Background(), store, VerifyOptions{IncludeWarnings: true})
	if err != nil {
		t.Fatalf("VerifyAndFix: %v", err)
	}
	if len(repaired) != 0 {
		t.Errorf("clean store repaired = %v, want empty", repaired)
	}
	if report.Errors != 0 || report.Warnings != 0 || len(report.Findings) != 0 {
		t.Errorf("clean store report = %+v, want zero findings", report)
	}
}
