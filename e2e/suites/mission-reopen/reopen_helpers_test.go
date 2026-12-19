//go:build e2e

// Shared DB helpers for the mission-reopen T-G3 gate suite. The suite file
// was split leaf-wise (orchestrator-sanctioned, zero assertion changes):
// leaf 06 reopen pins -> reopen_gate_test.go (tag e2e); leaf 07
// verifier/goal.reopen pins -> verifier_gate_test.go (tag e2e; the
// mission_reopen_pending token lifted when leaf 07 landed). openRW is used
// by both halves, so it lives here, compiled whenever the e2e tag is on.
package mission_reopen

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// openRW opens tasks.db read-write with the daemon's WAL + busy timeout DSN
// (internal/task/store.go) so the test seeds rows while the daemon serves.
func openRW(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("mission-reopen: open %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatalf("mission-reopen: ping %s: %v", path, err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
