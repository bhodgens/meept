//go:build e2e

// Shared read-only SQLite helper for the context-engineering gate suite
// (tasksdb.go / llm-hop-tracing read pattern).
package contextengineering

import (
	"database/sql"
	"os"
	"testing"
)

// ceOpenReadOnlyDB opens path read-only (WAL + busy timeout), failing the
// test only when the file EXISTS and cannot be opened.
func ceOpenReadOnlyDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("metrics db %s missing: %v", path, err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&mode=ro")
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}
