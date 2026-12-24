package turnjournal

// Issue #312: pins for the one-time pre-#257 stale-close migration.
// Every scenario is built through the REAL production store constructor
// (NewSQLiteJournal + the store's own Append/CloseRun writes, exactly the
// row shapes a pre-#257 daemon produced), then re-opened through
// NewSQLiteJournal so the migration is exercised on the boot path, not
// against a hand-rolled fixture table.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// legacyBase is the migration epoch for test timestamps (Unix nanos are
// absolute; any fixed past instant works as long as ordering is strict).
var legacyBase = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// legacyJournal writes a pre-#257 row set through the production store
// API and rewinds user_version to 0 (a pre-migration database never
// carried a version). Returns the db path; the store is closed.
func legacyJournal(t *testing.T, writes func(t *testing.T, j *SQLiteJournal)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "turnjournal.db")
	j, err := NewSQLiteJournal(path, nil)
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	writes(t, j)
	// Rewind to the pre-#312 state so the reopen runs the migration,
	// exactly like the first boot of a daemon newer than the database.
	if _, err := j.DBHandle().Exec(`PRAGMA user_version = 0`); err != nil {
		t.Fatalf("rewind user_version: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("close journal: %v", err)
	}
	return path
}

// appendStep appends a step row with an explicit timestamp offset.
func appendStep(t *testing.T, j *SQLiteJournal, turnID, stepID string, idx int, kind RecordKind, off time.Duration, payload []byte) {
	t.Helper()
	err := j.Append(context.Background(), Record{
		TurnID:        turnID,
		SessionID:     "sess-312",
		StepID:        stepID,
		StepIndex:     idx,
		Kind:          kind,
		ResultPayload: payload,
		Timestamp:     legacyBase.Add(off),
	})
	if err != nil {
		t.Fatalf("append %s/%s: %v", turnID, kind, err)
	}
}

// closeAt writes a run_closed row at an explicit timestamp (the pre-#257
// per-round close lands mid-turn; store.CloseRun stamps time.Now and
// cannot be placed between legacy rows, so the migration test uses the
// same INSERT the store performs with a controlled created_at).
func closeAt(t *testing.T, j *SQLiteJournal, turnID string, off time.Duration) {
	t.Helper()
	_, err := j.DBHandle().Exec(`
		INSERT INTO turn_journal (turn_id, session_id, step_id, step_index, kind, result_payload, created_at)
		VALUES (?, '', '', 0, 'run_closed', NULL, ?)`,
		turnID, legacyBase.Add(off).UnixNano())
	if err != nil {
		t.Fatalf("close row %s: %v", turnID, err)
	}
}

func countKind(t *testing.T, j *SQLiteJournal, turnID, kind string) int {
	t.Helper()
	var n int
	if err := j.DBHandle().QueryRow(
		`SELECT COUNT(*) FROM turn_journal WHERE turn_id=? AND kind=?`, turnID, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// dumpRows renders every turn_journal row in append order — the
// idempotency/byte-shape oracle for the row set.
func dumpRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT id, turn_id, session_id, step_id, step_index, kind,
		COALESCE(CAST(result_payload AS TEXT), ''), created_at FROM turn_journal ORDER BY id`)
	if err != nil {
		t.Fatalf("dump: %v", err)
	}
	defer rows.Close()
	out := ""
	for rows.Next() {
		var (
			id, idx   int64
			turnID    string
			sessID    string
			stepID    string
			kind      string
			payload   string
			createdAt int64
		)
		if err := rows.Scan(&id, &turnID, &sessID, &stepID, &idx, &kind, &payload, &createdAt); err != nil {
			t.Fatalf("dump scan: %v", err)
		}
		out += fmt.Sprintf("%d|%s|%s|%s|%d|%s|%s|%d\n", id, turnID, sessID, stepID, idx, kind, payload, createdAt)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("dump rows: %v", err)
	}
	return out
}

// openStore is pin scaffolding: reopen the production store (migration
// runs inside) and register the close.
func openStore(t *testing.T, path string) *SQLiteJournal {
	t.Helper()
	j, err := NewSQLiteJournal(path, nil)
	if err != nil {
		t.Fatalf("reopen journal: %v", err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

// ---------------------------------------------------------------------------
// Pin 1: migration on a synthetic pre-257 journal makes a crashed
// multi-round turn resumable via OpenRuns.
// ---------------------------------------------------------------------------

func TestMigration312_CrashedMultiRoundTurnBecomesResumable(t *testing.T) {
	path := legacyJournal(t, func(t *testing.T, j *SQLiteJournal) {
		// Round 1: start, complete step-a, per-round close (old contract).
		appendStep(t, j, "t312-crash", "", 0, KindRunStarted, 0, []byte(`{"round":1}`))
		appendStep(t, j, "t312-crash", "step-a", 0, KindStepStarted, 1*time.Second, nil)
		appendStep(t, j, "t312-crash", "step-a", 0, KindStepCompleted, 2*time.Second, []byte(`{"r":"a"}`))
		closeAt(t, j, "t312-crash", 3*time.Second)
		// Round 2 starts; the daemon is killed before any terminal close.
		appendStep(t, j, "t312-crash", "step-b", 1, KindStepStarted, 4*time.Second, nil)
	})

	j := openStore(t, path)
	// The stale per-round close is gone...
	if n := countKind(t, j, "t312-crash", "run_closed"); n != 0 {
		t.Fatalf("run_closed rows after migration = %d, want 0 (stale per-round close must be deleted)", n)
	}
	// ...and the crashed turn is visible to boot rehydrate again.
	runs, err := j.OpenRuns(context.Background())
	if err != nil {
		t.Fatalf("OpenRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].TurnID != "t312-crash" {
		t.Fatalf("OpenRuns = %+v, want exactly the migrated crashed turn", runs)
	}
	if string(runs[0].TurnPayload) != `{"round":1}` {
		t.Fatalf("payload = %q, want the run_started blob preserved", runs[0].TurnPayload)
	}
	// The step checkpoint survived: step-a's result is still replayable.
	done, err := j.CompletedSteps(context.Background(), "t312-crash")
	if err != nil {
		t.Fatalf("CompletedSteps: %v", err)
	}
	if string(done["step-a"]) != `{"r":"a"}` {
		t.Fatalf("step-a payload = %q, want the journaled result (migration deletes closes only)", done["step-a"])
	}
}

// ---------------------------------------------------------------------------
// Pin 2: terminalized turns' close rows are NOT removed.
// ---------------------------------------------------------------------------

func TestMigration312_TerminalCloseRowsSurvive(t *testing.T) {
	path := legacyJournal(t, func(t *testing.T, j *SQLiteJournal) {
		// (a) Legacy COMPLETED multi-round: per-round close1, round-2
		// steps, terminal close2 with no later activity.
		appendStep(t, j, "t312-term", "", 0, KindRunStarted, 0, []byte(`{"round":1}`))
		appendStep(t, j, "t312-term", "step-a", 0, KindStepCompleted, 1*time.Second, []byte(`{"r":"a"}`))
		closeAt(t, j, "t312-term", 2*time.Second)
		appendStep(t, j, "t312-term", "step-b", 1, KindStepCompleted, 3*time.Second, []byte(`{"r":"b"}`))
		closeAt(t, j, "t312-term", 4*time.Second)
		// (b) Legacy single-round completed turn: one close, one step —
		// the >= 2 distinct job rounds guard must leave it alone.
		appendStep(t, j, "t312-single", "", 0, KindRunStarted, 0, []byte(`{"round":1}`))
		appendStep(t, j, "t312-single", "step-a", 0, KindStepCompleted, 1*time.Second, []byte(`{"r":"a"}`))
		closeAt(t, j, "t312-single", 2*time.Second)
		// (c) Single distinct step_id with LATER activity (a retried step
		// after the close): clause 1 matches but the >= 2 distinct rounds
		// guard must — per the issue's fix shape — leave this close alone.
		appendStep(t, j, "t312-retry", "", 0, KindRunStarted, 0, []byte(`{"round":1}`))
		appendStep(t, j, "t312-retry", "step-a", 0, KindStepCompleted, 1*time.Second, []byte(`{"r":"a"}`))
		closeAt(t, j, "t312-retry", 2*time.Second)
		appendStep(t, j, "t312-retry", "step-a", 0, KindStepStarted, 3*time.Second, nil)
	})

	j := openStore(t, path)
	// Multi-round terminalized turn: stale close1 deleted, terminal
	// close2 survives; the turn STAYS excluded from OpenRuns.
	if n := countKind(t, j, "t312-term", "run_closed"); n != 1 {
		t.Fatalf("t312-term run_closed rows = %d, want exactly 1 (the terminal close survives, the stale round close is deleted)", n)
	}
	// (b) single-round turn untouched by the >= 2-round guard.
	if n := countKind(t, j, "t312-single", "run_closed"); n != 1 {
		t.Fatalf("t312-single run_closed rows = %d, want 1 (single-round turns are not the multi-round legacy shape)", n)
	}
	// (c) later activity BUT only one distinct step_id: the >= 2 distinct
	// job rounds guard keeps the close.
	if n := countKind(t, j, "t312-retry", "run_closed"); n != 1 {
		t.Fatalf("t312-retry run_closed rows = %d, want 1 (>= 2 distinct rounds guard)", n)
	}
	runs, err := j.OpenRuns(context.Background())
	if err != nil {
		t.Fatalf("OpenRuns: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("OpenRuns = %+v, want none (terminalized turns stay closed)", runs)
	}
}

// ---------------------------------------------------------------------------
// Pin 3: the migration is idempotent — a second run changes zero rows.
// ---------------------------------------------------------------------------

func TestMigration312_IdempotentSecondRun(t *testing.T) {
	path := legacyJournal(t, func(t *testing.T, j *SQLiteJournal) {
		// Both shapes at once: one stale-crash turn, one terminal turn.
		appendStep(t, j, "t312-crash", "", 0, KindRunStarted, 0, []byte(`{"round":1}`))
		appendStep(t, j, "t312-crash", "step-a", 0, KindStepCompleted, 1*time.Second, []byte(`{"r":"a"}`))
		closeAt(t, j, "t312-crash", 2*time.Second)
		appendStep(t, j, "t312-crash", "step-b", 1, KindStepStarted, 3*time.Second, nil)

		appendStep(t, j, "t312-term", "", 0, KindRunStarted, 0, []byte(`{"round":1}`))
		appendStep(t, j, "t312-term", "step-a", 0, KindStepCompleted, 1*time.Second, []byte(`{"r":"a"}`))
		closeAt(t, j, "t312-term", 2*time.Second)
		appendStep(t, j, "t312-term", "step-b", 1, KindStepCompleted, 3*time.Second, []byte(`{"r":"b"}`))
		closeAt(t, j, "t312-term", 4*time.Second)
	})

	first := openStore(t, path)
	want := dumpRows(t, first.DBHandle())
	first.Close()

	for i := 0; i < 2; i++ {
		again := openStore(t, path)
		if got := dumpRows(t, again.DBHandle()); got != want {
			t.Fatalf("migration re-run %d changed rows:\nfirst:\n%s\nnow:\n%s", i+1, want, got)
		}
		var v int
		if err := again.DBHandle().QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v != journalSchemaVersion {
			t.Fatalf("user_version = %d, want %d", v, journalSchemaVersion)
		}
		again.Close()
	}
}

// ---------------------------------------------------------------------------
// Pin 4: new-shape (post-#257) journals are byte-unchanged across the
// migration-aware re-open.
// ---------------------------------------------------------------------------

func TestMigration312_NewShapeJournalByteUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turnjournal.db")
	j, err := NewSQLiteJournal(path, nil)
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	// The exact live shape the turn-terminal contract produces: one
	// run_started, steps across two rounds, ONE terminal close last.
	w := NewJournalWriter(j, nil)
	ctx := context.Background()
	w.OnRunStart(ctx, "t-new", "sess-1", []byte(`{"round":1}`))
	w.OnStepStart(ctx, "t-new", "sess-1", "step-a", 0)
	w.OnStepComplete(ctx, "t-new", "sess-1", "step-a", 0, []byte(`{"r":"a"}`))
	w.OnStepStart(ctx, "t-new", "sess-1", "step-b", 1)
	w.OnStepComplete(ctx, "t-new", "sess-1", "step-b", 1, []byte(`{"r":"b"}`))
	w.OnRunClose(ctx, "t-new")
	// Rewind the version so the reopen's migration executes the DELETE
	// statement against these new-shape rows, rather than only tripping
	// the version gate.
	if _, err := j.DBHandle().Exec(`PRAGMA user_version = 0`); err != nil {
		t.Fatalf("rewind user_version: %v", err)
	}
	before := dumpRows(t, j.DBHandle())
	if err := j.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// Reopen: the migration's DELETE executes against these rows. The
	// row set (ids, payloads, timestamps) must be byte-identical — a
	// terminal close is the turn's LAST row, so rule 1 never matches it.
	re := openStore(t, path)
	if got := dumpRows(t, re.DBHandle()); got != before {
		t.Fatalf("new-shape rows changed across forced migration:\nbefore:\n%s\nafter:\n%s", before, got)
	}
	// The reopen went through the migration (constructor wiring is live):
	// the version was stamped, proving the DELETE actually executed.
	var v int
	if err := re.DBHandle().QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != journalSchemaVersion {
		t.Fatalf("user_version after reopen = %d, want %d (the constructor must run the migration)", v, journalSchemaVersion)
	}
	var n int
	if err := re.DBHandle().QueryRow(`SELECT COUNT(*) FROM turn_journal WHERE turn_id='t-new'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("new-shape rows after migration = %d, want all 6 untouched", n)
	}
	re.Close()

	// And a fully migrated database is NOT WRITTEN AT ALL on subsequent
	// opens: the version gate short-circuits before any statement, so
	// the file bytes stay identical across a clean reopen.
	fileBefore, err := sha256File(path)
	if err != nil {
		t.Fatalf("hash before: %v", err)
	}
	re2 := openStore(t, path)
	re2.Close()
	fileAfter, err := sha256File(path)
	if err != nil {
		t.Fatalf("hash after: %v", err)
	}
	if fileBefore != fileAfter {
		t.Fatalf("migrated journal file bytes changed across reopen: %s -> %s", fileBefore, fileAfter)
	}
}

func sha256File(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}
