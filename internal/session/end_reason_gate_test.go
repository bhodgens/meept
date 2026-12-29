package session

// Branch 07 test gate (00T-lifecycle-tests.md): end_reason taxonomy
// contract C-G1 / master GC9.
//
// RED intent: Session.EndReason, (*SQLiteStore).SetEndReason and the
// sessions.end_reason column are planned symbols that do not exist yet
// (compile RED). Assertions encode C-G1 once they land:
//   sessions.end_reason TEXT NOT NULL DEFAULT ''
//   enum: agent_close|cli_close|session_new|archive|idle_reap|cron_complete|
//         compression_replaced|error|lease_expired|import
//
// Also hosts the shared sfLife* store helpers used by the sibling branch-07
// gate files (all package-level identifiers are sfLife-prefixed to avoid
// collisions with the other in-package gate tests).

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

var sfLifeEndReasonEnum = []string{
	"agent_close",
	"cli_close",
	"session_new",
	"archive",
	"idle_reap",
	"cron_complete",
	"compression_replaced",
	"error",
	"lease_expired",
	"import",
}

func sfLifeNewStore(t *testing.T) *SQLiteStore {
	t.Helper()
	return sfLifeNewStoreAt(t, filepath.Join(t.TempDir(), "sessions.db"))
}

func sfLifeNewStoreAt(t *testing.T, dbPath string) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(dbPath, slog.Default())
	if err != nil {
		t.Fatalf("NewSQLiteStore(%s): %v", dbPath, err)
	}
	return store
}

func sfLifeCreateSession(t *testing.T, store *SQLiteStore, name string) *Session {
	t.Helper()
	sess, err := store.Create(name)
	if err != nil {
		t.Fatalf("Create(%q): %v", name, err)
	}
	return sess
}

type sfLifeTableCol struct {
	name    string
	typ     string
	notNull int
	dflt    string
	pk      int
}

func sfLifeTableInfo(t *testing.T, store *SQLiteStore, table string) map[string]sfLifeTableCol {
	t.Helper()
	rows, err := store.DB().Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	cols := map[string]sfLifeTableCol{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		cols[name] = sfLifeTableCol{name: name, typ: typ, notNull: notNull, dflt: dflt.String, pk: pk}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(%s): %v", table, err)
	}
	return cols
}

func sfLifeSQLValue(t *testing.T, store *SQLiteStore, query string, args ...any) string {
	t.Helper()
	var out sql.NullString
	if err := store.DB().QueryRow(query, args...).Scan(&out); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return out.String
}

// TestGateEndReasonColumnAndMigration pins the additive schema contract:
// sessions.end_reason TEXT NOT NULL DEFAULT ” on fresh databases and added
// with the empty default on legacy databases opened through migrate().
func TestGateEndReasonColumnAndMigration(t *testing.T) {
	t.Run("fresh store column shape", func(t *testing.T) {
		store := sfLifeNewStore(t)
		defer store.Close()

		cols := sfLifeTableInfo(t, store, "sessions")
		col, ok := cols["end_reason"]
		if !ok {
			t.Fatalf("RED: sessions has no end_reason column (C-G1)")
		}
		if !strings.Contains(strings.ToUpper(col.typ), "TEXT") {
			t.Errorf("end_reason type = %q, want TEXT", col.typ)
		}
		if col.notNull != 1 {
			t.Errorf("end_reason NOT NULL = %d, want 1", col.notNull)
		}
		if got := strings.Trim(col.dflt, "'\""); got != "" && col.dflt != "" {
			t.Errorf("end_reason default = %q, want empty string", col.dflt)
		}
	})

	t.Run("legacy database migration", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "sessions.db")
		raw, err := openRawSQLite(dbPath)
		if err != nil {
			t.Fatalf("open raw: %v", err)
		}
		const legacySchema = `
CREATE TABLE sessions (
	id              TEXT PRIMARY KEY,
	name            TEXT NOT NULL,
	conversation_id TEXT UNIQUE NOT NULL,
	created_at      TEXT NOT NULL,
	last_activity   TEXT NOT NULL,
	attached_clients TEXT DEFAULT '[]',
	worker_ids      TEXT DEFAULT '[]'
);
INSERT INTO sessions (id, name, conversation_id, created_at, last_activity)
VALUES ('session-legacy', 'legacy', 'conv-legacy', '2025-01-01T00:00:00Z', '2025-01-01T00:00:00Z');`
		if _, err := raw.Exec(legacySchema); err != nil {
			raw.Close()
			t.Fatalf("seed legacy schema: %v", err)
		}
		if err := raw.Close(); err != nil {
			t.Fatalf("close raw: %v", err)
		}

		store := sfLifeNewStoreAt(t, dbPath)
		defer store.Close()

		cols := sfLifeTableInfo(t, store, "sessions")
		if _, ok := cols["end_reason"]; !ok {
			t.Fatalf("RED: migrate() did not add sessions.end_reason (C-G1)")
		}
		if got := sfLifeSQLValue(t, store, "SELECT end_reason FROM sessions WHERE id = ?", "session-legacy"); got != "" {
			t.Errorf("legacy row end_reason = %q, want empty default", got)
		}
		if err := store.SetEndReason(context.Background(), "session-legacy", "archive"); err != nil {
			t.Fatalf("SetEndReason(legacy row): %v", err)
		}
		if got := sfLifeSQLValue(t, store, "SELECT end_reason FROM sessions WHERE id = ?", "session-legacy"); got != "archive" {
			t.Errorf("legacy row end_reason after SetEndReason = %q, want archive", got)
		}
	})
}

// TestGateEndReasonSetAndValidate pins the enum validation of SetEndReason
// and that every enum value persists to sessions.end_reason.
func TestGateEndReasonSetAndValidate(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	sess := sfLifeCreateSession(t, store, "end-reason-set")

	for _, reason := range sfLifeEndReasonEnum {
		if err := store.SetEndReason(ctx, sess.ID, reason); err != nil {
			t.Errorf("SetEndReason(%q) = %v, want nil", reason, err)
			continue
		}
		got := store.Get(sess.ID)
		if got == nil {
			t.Fatalf("Get(%s) = nil after SetEndReason(%q)", sess.ID, reason)
		}
		if got.EndReason != reason {
			t.Errorf("Session.EndReason = %q after SetEndReason(%q), want %q", got.EndReason, reason, reason)
		}
		if dbVal := sfLifeSQLValue(t, store, "SELECT end_reason FROM sessions WHERE id = ?", sess.ID); dbVal != reason {
			t.Errorf("sessions.end_reason = %q after SetEndReason(%q), want %q", dbVal, reason, reason)
		}
	}

	lastValid := sfLifeEndReasonEnum[len(sfLifeEndReasonEnum)-1]
	for _, bad := range []string{"bogus", "ARCHIVE", " agent_close", "agent_close ", "agent-close", "unknown_reason"} {
		if err := store.SetEndReason(ctx, sess.ID, bad); err == nil {
			t.Errorf("SetEndReason(%q) = nil, want enum validation error", bad)
		}
	}
	if got := store.Get(sess.ID); got == nil || got.EndReason != lastValid {
		t.Errorf("invalid SetEndReason calls mutated stored end_reason: got %+v, want %q", got, lastValid)
	}
}

// TestGateEndReasonJSON pins the Session wire field: end_reason omitted when
// empty (omitempty), present with the stored value otherwise.
func TestGateEndReasonJSON(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	sess := sfLifeCreateSession(t, store, "end-reason-json")

	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatalf("marshal fresh session: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal fresh session: %v", err)
	}
	if v, ok := doc["end_reason"]; ok && v != "" {
		t.Errorf("fresh session end_reason = %v, want omitted or empty", v)
	}

	if err := store.SetEndReason(ctx, sess.ID, "cli_close"); err != nil {
		t.Fatalf("SetEndReason: %v", err)
	}
	got := store.Get(sess.ID)
	if got == nil {
		t.Fatalf("Get(%s) = nil", sess.ID)
	}
	raw, err = json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal closed session: %v", err)
	}
	doc = nil
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal closed session: %v", err)
	}
	v, ok := doc["end_reason"]
	if !ok {
		t.Fatalf("session JSON missing end_reason key after SetEndReason; json=%s", raw)
	}
	if v != "cli_close" {
		t.Errorf("session JSON end_reason = %v, want cli_close", v)
	}
}

// TestGateEndReasonArchiveWriter pins the Archive() close-path writer: it
// records end_reason=archive and never overwrites a reason already set by
// another close path (leaf 01 note).
func TestGateEndReasonArchiveWriter(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()

	t.Run("archive writes archive when empty", func(t *testing.T) {
		sess := sfLifeCreateSession(t, store, "archive-writer-empty")
		if err := store.Archive(sess.ID, true); err != nil {
			t.Fatalf("Archive(true): %v", err)
		}
		got := store.Get(sess.ID)
		if got == nil {
			t.Fatalf("Get(%s) = nil", sess.ID)
		}
		if got.EndReason != "archive" {
			t.Errorf("EndReason after Archive(true) = %q, want archive", got.EndReason)
		}
		if dbVal := sfLifeSQLValue(t, store, "SELECT end_reason FROM sessions WHERE id = ?", sess.ID); dbVal != "archive" {
			t.Errorf("sessions.end_reason after Archive(true) = %q, want archive", dbVal)
		}
	})

	t.Run("archive preserves existing reason", func(t *testing.T) {
		sess := sfLifeCreateSession(t, store, "archive-writer-preserve")
		if err := store.SetEndReason(ctx, sess.ID, "agent_close"); err != nil {
			t.Fatalf("SetEndReason: %v", err)
		}
		if err := store.Archive(sess.ID, true); err != nil {
			t.Fatalf("Archive(true): %v", err)
		}
		got := store.Get(sess.ID)
		if got == nil {
			t.Fatalf("Get(%s) = nil", sess.ID)
		}
		if got.EndReason != "agent_close" {
			t.Errorf("EndReason after Archive(true) = %q, want existing agent_close preserved", got.EndReason)
		}
	})
}
