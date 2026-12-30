package session

// Test gate 03-threads-backend-removal/00T (C6: thread subsystem removal).
//
// These gates assert the REMOVED end-state so they fail RED against the
// pre-removal tree and turn GREEN once the thread removal leaves land:
//   - migrate() must DROP a pre-existing session_threads table (not merely
//     stop creating it);
//   - Session must carry no "threads" / "active_thread_id" JSON keys.
//
// Compile-safe both before and after removal: no direct references to the
// removed Session fields or Thread API (reflection only).

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

// TestMigrateDropsSessionThreads seeds a database that already carries the
// legacy session_threads table, re-runs store migrate (NewSQLiteStore), and
// asserts the table is gone afterward.
func TestMigrateDropsSessionThreads(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	store, dbPath := testHelper(t)

	_, err := store.db.Exec(`
		CREATE TABLE IF NOT EXISTS session_threads (
			id              TEXT PRIMARY KEY,
			session_id      TEXT NOT NULL,
			topic_label     TEXT NOT NULL DEFAULT 'general',
			conversation_id TEXT NOT NULL,
			created_at      TEXT NOT NULL,
			last_activity   TEXT NOT NULL,
			summary         TEXT DEFAULT '',
			is_active       INTEGER DEFAULT 0,
			UNIQUE(session_id, topic_label)
		);
	`)
	if err != nil {
		store.Close()
		t.Fatalf("seed session_threads table: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close seeded store: %v", err)
	}

	reopened, err := NewSQLiteStore(dbPath, quiet)
	if err != nil {
		t.Fatalf("reopen store (migrate): %v", err)
	}
	defer reopened.Close()

	var name string
	err = reopened.db.QueryRow(
		`SELECT name FROM sqlite_master WHERE type='table' AND name='session_threads'`,
	).Scan(&name)
	if err == nil {
		t.Fatalf("session_threads table still exists after migrate (got %q): thread backend must be dropped", name)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("query sqlite_master for session_threads: %v", err)
	}
}

// TestSessionJSONNoThreadFields asserts the Session JSON wire shape carries
// no "threads" or "active_thread_id" keys, and that no Session struct field
// (by Go name or json tag) survives.
func TestSessionJSONNoThreadFields(t *testing.T) {
	sess := &Session{ID: "session-threads-gate", Name: "threads-gate"}

	// Populate the legacy fields through reflection when they still exist so
	// omitempty cannot hide them from the JSON assertion. Type-agnostic (no
	// direct *Thread reference) so this gate compiles both before and after
	// the fields are removed.
	rv := reflect.ValueOf(sess).Elem()
	if f := rv.FieldByName("Threads"); f.IsValid() && f.CanSet() && f.Kind() == reflect.Map {
		f.Set(reflect.MakeMap(f.Type()))
	}
	if f := rv.FieldByName("ActiveThreadID"); f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
		f.SetString("thread-gate")
	}

	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatalf("marshal Session: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal Session JSON: %v", err)
	}
	for _, key := range []string{"threads", "active_thread_id"} {
		if _, present := doc[key]; present {
			t.Errorf("Session JSON still carries %q: thread fields must be removed", key)
		}
	}

	rt := reflect.TypeOf(Session{})
	for _, fieldName := range []string{"Threads", "ActiveThreadID"} {
		if _, present := rt.FieldByName(fieldName); present {
			t.Errorf("Session still has Go field %q: thread state must be removed", fieldName)
		}
	}
	for i := 0; i < rt.NumField(); i++ {
		tag := rt.Field(i).Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name == "threads" || name == "active_thread_id" {
			t.Errorf("Session field %q still has json tag %q", rt.Field(i).Name, name)
		}
	}
}
