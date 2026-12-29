package archive_test

// Branch 08 test gate (00T-aging-tests.md, F9a) - archive format,
// eligibility, rollover copy/verify/delete, ledger, dry-run.
//
// RED intent: internal/session/archive does not exist yet; these tests
// exercise the planned exported API of contract C-H1 / master GC10 so the
// package fails compile-RED until leaf 01 lands. TESTS ONLY - no production
// code lives here.
//
// Ledger schema (GC10):
//
//	CREATE TABLE session_rollover_ledger (
//	  session_id TEXT PRIMARY KEY, archive_file TEXT NOT NULL, state TEXT NOT NULL,
//	  message_id_map_json TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
//
// archive_meta keys: embedding_dim, format_version, created_at, source.

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

const sfAgingDay = 24 * time.Hour

func sfAgingLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// sfAgingFixture is one isolated hot sessions.db + archive dir + Manager.
type sfAgingFixture struct {
	t          *testing.T
	Hot        *session.SQLiteStore
	Dir        string
	ArchiveDir string
	Mgr        *archive.Manager
}

func sfAgingNewFixture(t *testing.T) *sfAgingFixture {
	t.Helper()
	dir := t.TempDir()
	archiveDir := filepath.Join(dir, "archive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	hot, err := session.NewSQLiteStore(filepath.Join(dir, "sessions.db"), sfAgingLogger())
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() { _ = hot.Close() })
	mgr, err := archive.NewManager(hot, archiveDir)
	if err != nil {
		t.Fatalf("archive.NewManager: %v", err)
	}
	return &sfAgingFixture{t: t, Hot: hot, Dir: dir, ArchiveDir: archiveDir, Mgr: mgr}
}

// seed creates a session, saves alternating user/assistant messages, optionally
// soft-archives it, and stamps created_at/last_activity to lastActivity.
func (f *sfAgingFixture) seed(name string, archived bool, lastActivity time.Time, contents ...string) string {
	f.t.Helper()
	sess, err := f.Hot.Create(name)
	if err != nil {
		f.t.Fatalf("Create(%s): %v", name, err)
	}
	if len(contents) > 0 {
		msgs := make([]session.Message, 0, len(contents))
		for i, c := range contents {
			role := "user"
			if i%2 == 1 {
				role = "assistant"
			}
			msgs = append(msgs, session.Message{Role: role, Content: c})
		}
		if err := f.Hot.SaveMessages(sess.ID, msgs); err != nil {
			f.t.Fatalf("SaveMessages(%s): %v", name, err)
		}
	}
	if archived {
		if err := f.Hot.Archive(sess.ID, true); err != nil {
			f.t.Fatalf("Archive(%s): %v", name, err)
		}
	}
	sfAgingSetTimestamps(f.t, f.Hot, sess.ID, lastActivity)
	return sess.ID
}

// seedExtra adds a session with an arbitrary message count but no old stamp,
// used to keep the hot store non-empty across rollovers.
func (f *sfAgingFixture) rollAll() *archive.RolloverReport {
	f.t.Helper()
	rep, err := f.Mgr.Rollover(context.Background(), archive.RolloverOptions{})
	if err != nil {
		f.t.Fatalf("Rollover: %v", err)
	}
	return rep
}

func sfAgingSetTimestamps(t *testing.T, hot *session.SQLiteStore, id string, at time.Time) {
	t.Helper()
	iso := migrate.IsoTime(at.UTC())
	if _, err := hot.DB().Exec(`UPDATE sessions SET created_at = ?, last_activity = ? WHERE id = ?`, iso, iso, id); err != nil {
		t.Fatalf("stamp session %s: %v", id, err)
	}
}

func sfAgingMessages(t *testing.T, hot *session.SQLiteStore, id string) []session.Message {
	t.Helper()
	msgs, err := hot.GetMessages(id, 0, 1000)
	if err != nil {
		t.Fatalf("GetMessages(%s): %v", id, err)
	}
	return msgs
}

func sfAgingContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// sfAgingArchiveFile resolves a RolloverReport.Archives key (filename or
// path) to the on-disk archive file.
func (f *sfAgingFixture) archiveFile(key string) string {
	f.t.Helper()
	cands := []string{
		key,
		filepath.Join(f.ArchiveDir, key),
		filepath.Join(f.Dir, key),
		filepath.Join(f.ArchiveDir, filepath.Base(key)),
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	f.t.Fatalf("archive file %q not found under %s", key, f.ArchiveDir)
	return ""
}

func sfAgingArchiveFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil {
		t.Fatalf("glob archive dir: %v", err)
	}
	sort.Strings(matches)
	return matches
}

// sfAgingOpenRO opens an archive file read-only, the same posture the facade
// uses for readers.
func sfAgingOpenRO(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open archive %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func sfAgingCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

// sfAgingTableSet lists user tables (virtual tables + shadow tables included,
// sqlite internals excluded).
func sfAgingTableSet(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate tables: %v", err)
	}
	return out
}

// sfAgingColumnSet returns the column-name set of table via PRAGMA
// table_info (table is always a test-controlled literal).
func sfAgingColumnSet(t *testing.T, db *sql.DB, table string) map[string]bool {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var (
			cid        int
			name       string
			ctype      string
			notNull    int
			dflt       sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &primaryKey); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(%s): %v", table, err)
	}
	return out
}

func sfAgingArchiveMeta(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT key, value FROM archive_meta`)
	if err != nil {
		t.Fatalf("query archive_meta: %v", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatalf("scan archive_meta: %v", err)
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate archive_meta: %v", err)
	}
	return out
}

type sfAgingLedgerEntry struct {
	ArchiveFile string
	State       string
	MapJSON     string
	Found       bool
}

func sfAgingLedger(t *testing.T, db *sql.DB, sessionID string) sfAgingLedgerEntry {
	t.Helper()
	var e sfAgingLedgerEntry
	err := db.QueryRow(
		`SELECT archive_file, state, message_id_map_json FROM session_rollover_ledger WHERE session_id = ?`,
		sessionID,
	).Scan(&e.ArchiveFile, &e.State, &e.MapJSON)
	if err == nil {
		e.Found = true
		return e
	}
	if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table") {
		return e
	}
	t.Fatalf("ledger query for %s: %v", sessionID, err)
	return e
}

func sfAgingSetLedgerState(t *testing.T, db *sql.DB, sessionID, state string) {
	t.Helper()
	res, err := db.Exec(
		`UPDATE session_rollover_ledger SET state = ?, updated_at = ? WHERE session_id = ?`,
		state, migrate.IsoTime(time.Now().UTC()), sessionID,
	)
	if err != nil {
		t.Fatalf("set ledger state %s->%s: %v", sessionID, state, err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("set ledger state %s->%s affected %d rows, want 1", sessionID, state, n)
	}
}

// --- F9a: MigrateDB export helper -----------------------------------------

func TestGateAgingMigrateDBHelper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fresh.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	if err := session.MigrateDB(db, 768); err != nil {
		t.Fatalf("session.MigrateDB: %v", err)
	}
	tables := sfAgingTableSet(t, db)
	for _, want := range []string{
		"sessions",
		"session_messages",
		"session_tool_calls",
		"session_messages_fts",
		"session_message_vectors",
		"session_threads",
		"designation_history",
		"session_projection_cache",
		"session_message_edges",
	} {
		if !tables[want] {
			t.Errorf("session.MigrateDB did not create table %q", want)
		}
	}
	// Idempotent: second call on an already-migrated DB must succeed.
	if err := session.MigrateDB(db, 768); err != nil {
		t.Fatalf("session.MigrateDB (second run): %v", err)
	}
}

// --- F9a: archive schema parity + archive_meta ------------------------------

func TestGateAgingArchiveSchemaMatches(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)
	id := f.seed("schema-old", true, old, "hello archive schema")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("Rollover report rolled=%v, want %s", rep.Rolled, id)
	}
	if len(rep.Archives) != 1 {
		t.Fatalf("Rollover report archives=%v, want exactly 1 archive file", rep.Archives)
	}
	var path string
	for key, n := range rep.Archives {
		if n != 1 {
			t.Errorf("report.Archives[%s] = %d, want 1", key, n)
		}
		path = f.archiveFile(key)
	}
	wantBase := "sessions-" + old.Format("200601") + ".db"
	if got := filepath.Base(path); got != wantBase {
		t.Errorf("archive file base = %q, want month bucket %q (last_activity UTC month)", got, wantBase)
	}

	adb := sfAgingOpenRO(t, path)

	var integrity string
	if err := adb.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		t.Fatalf("integrity_check: %v", err)
	}
	if integrity != "ok" {
		t.Errorf("archive PRAGMA integrity_check = %q, want ok", integrity)
	}

	meta := sfAgingArchiveMeta(t, adb)
	for _, key := range []string{"embedding_dim", "format_version", "created_at", "source"} {
		if strings.TrimSpace(meta[key]) == "" {
			t.Errorf("archive_meta missing/empty key %q (got %v)", key, meta)
		}
	}
	dim, err := strconv.Atoi(meta["embedding_dim"])
	if err != nil {
		t.Errorf("archive_meta embedding_dim = %q, want integer", meta["embedding_dim"])
	} else if dim != 768 {
		t.Errorf("archive_meta embedding_dim = %d, want hot default 768", dim)
	}

	// Schema parity: archive is created by the same migrate() DDL.
	hdb := f.Hot.DB()
	hotTables := sfAgingTableSet(t, hdb)
	archTables := sfAgingTableSet(t, adb)
	if !archTables["archive_meta"] {
		t.Errorf("archive missing archive_meta table (tables: %v)", sfAgingSortedKeys(archTables))
	}
	skip := map[string]bool{"archive_meta": true, "session_rollover_ledger": true}
	for name := range hotTables {
		if skip[name] {
			continue
		}
		if !archTables[name] {
			t.Errorf("archive missing hot table %q", name)
		}
	}
	for _, name := range []string{
		"sessions",
		"session_messages",
		"session_tool_calls",
		"session_messages_fts",
		"session_message_vectors",
		"session_threads",
		"designation_history",
		"session_projection_cache",
		"session_message_edges",
	} {
		hc := sfAgingColumnSet(t, hdb, name)
		ac := sfAgingColumnSet(t, adb, name)
		if len(ac) == 0 {
			t.Errorf("archive missing table %q", name)
			continue
		}
		if len(hc) != len(ac) {
			t.Errorf("table %q column count hot=%d archive=%d", name, len(hc), len(ac))
		}
		for col := range hc {
			if !ac[col] {
				t.Errorf("table %q archive missing column %q (hot columns %v, archive %v)", name, col, sfAgingSortedKeys(hc), sfAgingSortedKeys(ac))
			}
		}
		for col := range ac {
			if !hc[col] {
				t.Errorf("table %q archive has extra column %q not in hot", name, col)
			}
		}
	}
}

func sfAgingSortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// --- F9a: eligibility rules -------------------------------------------------

func TestGateAgingEligibilityRules(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// Eligible: archived and older than grace_days (45d default).
	oldArchived := f.seed("old-archived", true, now.Add(-60*sfAgingDay), "a")
	// Eligible: non-archived but older than cold_grace_days (365d default).
	oldOpenCold := f.seed("old-open-cold", false, now.Add(-400*sfAgingDay), "b")

	// Excluded fixtures.
	recentArchived := f.seed("recent-archived", true, now.Add(-10*sfAgingDay), "c")
	midOpen := f.seed("mid-open", false, now.Add(-60*sfAgingDay), "d") // past grace, under cold ceiling
	currentMonth := f.seed("current-month", true, now, "e")

	attached := f.seed("attached-old", true, now.Add(-90*sfAgingDay), "f")
	if err := f.Hot.Attach(attached, "client-a"); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	foreground := f.seed("foreground-old", true, now.Add(-90*sfAgingDay), "g")
	if err := f.Hot.SetForeground(foreground, true); err != nil {
		t.Fatalf("SetForeground: %v", err)
	}

	withChild := f.seed("with-child-old", true, now.Add(-90*sfAgingDay), "h")
	if err := f.Hot.SaveChildDescriptor(ctx, session.ChildDescriptorRecord{
		ChildID:         "child-desc-1",
		ParentSessionID: withChild,
		SessionID:       withChild,
		State:           "idle",
		DescriptorJSON:  []byte(`{}`),
		CreatedAt:       now.Add(-time.Hour),
		UpdatedAt:       now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("SaveChildDescriptor: %v", err)
	}

	got, err := f.Mgr.Eligible(ctx, archive.RolloverOptions{})
	if err != nil {
		t.Fatalf("Eligible: %v", err)
	}
	sort.Strings(got)
	want := []string{oldArchived, oldOpenCold}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Eligible() = %v, want %v", got, want)
	}
	for _, exclude := range []string{recentArchived, midOpen, currentMonth, attached, foreground, withChild} {
		if sfAgingContains(got, exclude) {
			t.Errorf("Eligible() includes excluded session %s (got %v)", exclude, got)
		}
	}

	// Explicit SessionIDs narrows to the named candidates only.
	one, err := f.Mgr.Eligible(ctx, archive.RolloverOptions{SessionIDs: []string{oldOpenCold}})
	if err != nil {
		t.Fatalf("Eligible(SessionIDs): %v", err)
	}
	if len(one) != 1 || one[0] != oldOpenCold {
		t.Errorf("Eligible(SessionIDs=[%s]) = %v, want [%s]", oldOpenCold, one, oldOpenCold)
	}
	none, err := f.Mgr.Eligible(ctx, archive.RolloverOptions{SessionIDs: []string{recentArchived}})
	if err != nil {
		t.Fatalf("Eligible(SessionIDs ineligible): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("Eligible(SessionIDs=[ineligible %s]) = %v, want empty", recentArchived, none)
	}
}

// --- F9a: rollover moves the whole aggregate --------------------------------

func TestGateAgingRolloverMovesAggregate(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-120 * sfAgingDay)

	id := f.seed("aggregate-old", true, old, "alpha message", "beta reply", "gamma followup")
	msgs := sfAgingMessages(t, f.Hot, id)
	if len(msgs) != 3 {
		t.Fatalf("seeded messages = %d, want 3", len(msgs))
	}

	// Tool call on the assistant message.
	if err := f.Hot.SaveToolCalls(msgs[1].ID, []session.ToolCall{{
		ToolName:   "shell",
		ToolCallID: "call_1",
		Arguments:  `{"cmd":"ls"}`,
		Result:     "ok",
		Seq:        1,
	}}); err != nil {
		t.Fatalf("SaveToolCalls: %v", err)
	}
	// Leaf message.
	if err := f.Hot.SetLeafMessageID(id, msgs[2].ID); err != nil {
		t.Fatalf("SetLeafMessageID: %v", err)
	}
	// Vector on the first message.
	emb := make([]float32, 768)
	emb[0] = 1
	if err := f.Hot.StoreEmbedding(ctx, msgs[0].ID, emb); err != nil {
		t.Fatalf("StoreEmbedding: %v", err)
	}
	// Dependency edges.
	if err := f.Hot.SetMessageEdges(id, []session.MessageEdge{{FromIdx: 0, ToIdx: 1}, {FromIdx: 1, ToIdx: 2}}); err != nil {
		t.Fatalf("SetMessageEdges: %v", err)
	}
	// Thread.
	ts := session.NewSQLiteThreadStore(f.Hot.DB(), id, func() *session.Session { return f.Hot.Get(id) })
	if err := ts.CreateThread(ctx, &session.Thread{
		ID:             "thread-old-1",
		SessionID:      id,
		TopicLabel:     "work",
		ConversationID: "conv-thread-old-1",
		CreatedAt:      old,
		LastActivityAt: old,
		IsActive:       true,
	}); err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	// Designation transition (records designation_history).
	if err := f.Hot.UpdateDesignation(id, session.DesignationWaitingHuman, "needs review", "high"); err != nil {
		t.Fatalf("UpdateDesignation: %v", err)
	}

	// Recent session must stay in hot.
	recent := f.seed("recent-hot", false, now, "recent content")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, id) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, id)
	}
	if sfAgingContains(rep.Rolled, recent) {
		t.Errorf("Rollover rolled recent session %s: %v", recent, rep.Rolled)
	}
	if rep.Bytes <= 0 {
		t.Errorf("Rollover report Bytes = %d, want > 0", rep.Bytes)
	}
	if len(rep.Archives) != 1 {
		t.Fatalf("Rollover archives = %v, want 1", rep.Archives)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}
	if got, want := filepath.Base(path), "sessions-"+old.UTC().Format("200601")+".db"; got != want {
		t.Errorf("archive base = %q, want %q", got, want)
	}

	// Hot: the aggregate is gone.
	if s := f.Hot.Get(id); s != nil {
		t.Errorf("hot sessions row still present after rollover: %+v", s)
	}
	for _, table := range []string{
		"session_messages",
		"session_messages_fts",
		"session_threads",
		"designation_history",
		"session_message_edges",
		"session_projection_cache",
	} {
		if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM "+table+" WHERE session_id = ?", id); n != 0 {
			t.Errorf("hot %s still has %d rows for rolled session", table, n)
		}
	}
	if n := sfAgingCount(t, f.Hot.DB(), `SELECT COUNT(*) FROM session_tool_calls WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`, id); n != 0 {
		t.Errorf("hot session_tool_calls still has %d rows for rolled session", n)
	}
	if n := sfAgingCount(t, f.Hot.DB(), `SELECT COUNT(*) FROM session_message_vectors WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`, id); n != 0 {
		t.Errorf("hot session_message_vectors still has %d rows for rolled session", n)
	}

	// Hot: the recent session is untouched.
	if s := f.Hot.Get(recent); s == nil {
		t.Errorf("recent hot session disappeared")
	}
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", recent); n != 1 {
		t.Errorf("recent session messages = %d, want 1", n)
	}

	// Ledger: state=done with archive_file named.
	led := sfAgingLedger(t, f.Hot.DB(), id)
	if !led.Found {
		t.Fatalf("ledger row for %s missing after rollover", id)
	}
	if led.State != "done" {
		t.Errorf("ledger state = %q, want done", led.State)
	}
	if filepath.Base(led.ArchiveFile) != filepath.Base(path) {
		t.Errorf("ledger archive_file = %q, want %q", led.ArchiveFile, filepath.Base(path))
	}

	// Archive: full aggregate present, ids preserved (whole-session move).
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", id); n != 1 {
		t.Errorf("archive sessions rows = %d, want 1", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", id); n != 3 {
		t.Errorf("archive session_messages = %d, want 3", n)
	}
	if n := sfAgingCount(t, adb, `SELECT COUNT(*) FROM session_tool_calls WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`, id); n != 1 {
		t.Errorf("archive session_tool_calls = %d, want 1", n)
	}
	if n := sfAgingCount(t, adb, `SELECT COUNT(*) FROM session_message_vectors WHERE message_id IN (SELECT id FROM session_messages WHERE session_id = ?)`, id); n != 1 {
		t.Errorf("archive session_message_vectors = %d, want 1", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_messages_fts WHERE session_id = ?", id); n != 3 {
		t.Errorf("archive session_messages_fts = %d, want 3", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_threads WHERE session_id = ?", id); n != 1 {
		t.Errorf("archive session_threads = %d, want 1", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM designation_history WHERE session_id = ?", id); n < 1 {
		t.Errorf("archive designation_history = %d, want >= 1", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_message_edges WHERE session_id = ?", id); n != 2 {
		t.Errorf("archive session_message_edges = %d, want 2", n)
	}

	// Archive: leaf message id preserved.
	var leaf sql.NullInt64
	if err := adb.QueryRow("SELECT leaf_message_id FROM sessions WHERE id = ?", id).Scan(&leaf); err != nil {
		t.Fatalf("archive leaf_message_id: %v", err)
	}
	if !leaf.Valid || leaf.Int64 != msgs[2].ID {
		t.Errorf("archive leaf_message_id = %v, want %d", leaf, msgs[2].ID)
	}

	// Archive: message ids and contents are identical to the hot originals.
	arows, err := adb.Query("SELECT id, role, content FROM session_messages WHERE session_id = ? ORDER BY id", id)
	if err != nil {
		t.Fatalf("archive messages query: %v", err)
	}
	defer arows.Close()
	idx := 0
	for arows.Next() {
		var mid int64
		var role, content string
		if err := arows.Scan(&mid, &role, &content); err != nil {
			t.Fatalf("scan archive message: %v", err)
		}
		if idx >= len(msgs) {
			t.Fatalf("archive has more messages than hot originals")
		}
		if mid != msgs[idx].ID || role != msgs[idx].Role || content != msgs[idx].Content {
			t.Errorf("archive message[%d] = (%d,%q,%q), want (%d,%q,%q)", idx, mid, role, content, msgs[idx].ID, msgs[idx].Role, msgs[idx].Content)
		}
		idx++
	}
	if err := arows.Err(); err != nil {
		t.Fatalf("iterate archive messages: %v", err)
	}
	if idx != len(msgs) {
		t.Errorf("archive message count = %d, want %d", idx, len(msgs))
	}
}

// --- F9a: explicit SessionIDs rollover only the named session ----------------

func TestGateAgingRolloverExplicitIDs(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	chosen := f.seed("explicit-chosen", true, old, "chosen content")
	other := f.seed("explicit-other", true, old, "other content")

	rep, err := f.Mgr.Rollover(ctx, archive.RolloverOptions{SessionIDs: []string{chosen}})
	if err != nil {
		t.Fatalf("Rollover(SessionIDs): %v", err)
	}
	if !sfAgingContains(rep.Rolled, chosen) {
		t.Errorf("Rollover(SessionIDs) rolled=%v, want %s", rep.Rolled, chosen)
	}
	if sfAgingContains(rep.Rolled, other) {
		t.Errorf("Rollover(SessionIDs=[%s]) also rolled unrequested %s", chosen, other)
	}
	if f.Hot.Get(chosen) != nil {
		t.Errorf("chosen session still in hot after rollover")
	}
	if f.Hot.Get(other) == nil {
		t.Errorf("unrequested eligible session was removed from hot")
	}
}

// --- F9a: dry-run mutates nothing -------------------------------------------

func TestGateAgingRolloverDryRun(t *testing.T) {
	f := sfAgingNewFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	id := f.seed("dry-old", true, old, "dry run content")

	rep, err := f.Mgr.Rollover(ctx, archive.RolloverOptions{DryRun: true})
	if err != nil {
		t.Fatalf("Rollover(DryRun): %v", err)
	}
	if !sfAgingContains(rep.Rolled, id) {
		t.Errorf("dry-run rolled=%v, want %s", rep.Rolled, id)
	}

	// Hot untouched.
	if s := f.Hot.Get(id); s == nil {
		t.Errorf("dry-run deleted the hot session row")
	}
	if n := sfAgingCount(t, f.Hot.DB(), "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", id); n != 1 {
		t.Errorf("dry-run changed hot message count: %d, want 1", n)
	}
	// No ledger write.
	if led := sfAgingLedger(t, f.Hot.DB(), id); led.Found {
		t.Errorf("dry-run wrote ledger row: %+v", led)
	}
	// No archive file created.
	if files := sfAgingArchiveFiles(t, f.ArchiveDir); len(files) != 0 {
		t.Errorf("dry-run created archive files: %v", files)
	}

	// A real run then moves it, and VacuumHot succeeds.
	rep2 := f.rollAll()
	if !sfAgingContains(rep2.Rolled, id) {
		t.Errorf("real Rollover rolled=%v, want %s", rep2.Rolled, id)
	}
	if f.Hot.Get(id) != nil {
		t.Errorf("real Rollover left the session in hot")
	}
	if err := f.Mgr.VacuumHot(ctx); err != nil {
		t.Fatalf("VacuumHot: %v", err)
	}
}
