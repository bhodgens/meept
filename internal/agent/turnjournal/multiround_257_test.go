package turnjournal

// Issue #257: the journal's run maps 1:1 to a TURN (task), not a step-job
// round. The writer's contract is unchanged — OnRunStart stays once-per-
// writer-instance and OnRunClose idempotent — but the CALL contract moved:
// the single close row lands at task terminalization, so a multi-round
// turn carries run_started(x1), step rows for every round, and at most one
// run_closed. These tests pin the DATA shape the new contract produces and
// the OpenRuns queries the boot rehydrate consumes (the K2 checkpoint gap:
// a round-keyed close made a multi-round turn invisible to OpenRuns after
// its first close row, so a crash mid-job-2 lost the checkpoint).

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// newSQLiteTestJournal opens a real SQLite journal for row-shape tests.
func newSQLiteTestJournal(t *testing.T) *SQLiteJournal {
	t.Helper()
	j, err := NewSQLiteJournal(filepath.Join(t.TempDir(), "turnjournal.db"), nil)
	if err != nil {
		t.Fatalf("open journal: %v", err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

// TestOpenRunsMultiRoundCrashBeforeClose pins the fixed contract's crash
// shape: run_started, step rows from BOTH rounds, a run_closed row ON the
// turn, and step_started of the second round with no second close (the
// job-1-close + mid-job-2 crash shape that previously vanished from
// OpenRuns). Under the turn-terminal contract this shape NO LONGER occurs
// for a live turn — but rows written by a pre-#257 daemon still exist on
// disk, and OpenRuns must keep excluding a turn that carries ANY close row
// (GROUP BY newest payload semantics unchanged). The post-#257 live shape
// is pinned by TestOpenRunsMultiRoundTurnTerminalContract below.
func TestOpenRunsMultiRoundCrashBeforeClose(t *testing.T) {
	j := newSQLiteTestJournal(t)
	ctx := context.Background()
	w := NewJournalWriter(j, nil)

	// Round 1: start, execute, complete — then the (old-contract) close.
	w.OnRunStart(ctx, "task-multi", "sess-1", []byte(`{"round":1}`))
	w.OnStepStart(ctx, "task-multi", "sess-1", "step-a", 0)
	w.OnStepComplete(ctx, "task-multi", "sess-1", "step-a", 0, []byte(`{"r":"a"}`))
	w.OnRunClose(ctx, "task-multi")

	// Round 2 starts and the daemon is killed before any close: the row
	// set above IS the K2 snapshot.
	w.OnStepStart(ctx, "task-multi", "sess-1", "step-b", 1)

	runs, err := j.OpenRuns(ctx)
	if err != nil {
		t.Fatalf("OpenRuns: %v", err)
	}
	// The turn carries a run_closed row, so it is NOT open — this is the
	// documented pre-#257 loss, pinned here as the reason the close moved:
	// rehydrate cannot resume a turn it cannot see.
	if len(runs) != 0 {
		t.Fatalf("OpenRuns with a close row on the turn = %v, want none (a close row removes the turn from the open set)", runs)
	}
}

// TestOpenRunsMultiRoundTurnTerminalContract pins the post-#257 live
// shape: a multi-round turn journals ONE run_started (writer dedup), step
// rows across both rounds, and NO close until the task terminalizes — so
// a crash between the rounds leaves the run OPEN and resumable.
func TestOpenRunsMultiRoundTurnTerminalContract(t *testing.T) {
	j := newSQLiteTestJournal(t)
	ctx := context.Background()
	w := NewJournalWriter(j, nil)

	// Round 1 completes (no close — the close is turn-terminal now).
	w.OnRunStart(ctx, "task-live", "sess-1", []byte(`{"round":1}`))
	w.OnStepStart(ctx, "task-live", "sess-1", "step-a", 0)
	w.OnStepComplete(ctx, "task-live", "sess-1", "step-a", 0, []byte(`{"r":"a"}`))
	// Round 2 starts, then the crash.
	w.OnStepStart(ctx, "task-live", "sess-1", "step-b", 1)

	runs, err := j.OpenRuns(ctx)
	if err != nil {
		t.Fatalf("OpenRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("OpenRuns = %+v, want exactly the open multi-round turn (issue #257: the run must survive its completed first round)", runs)
	}
	if runs[0].TurnID != "task-live" {
		t.Fatalf("open turn = %s, want task-live", runs[0].TurnID)
	}
	// The run_started payload is preserved (newest-wins GROUP BY unchanged).
	if string(runs[0].TurnPayload) != `{"round":1}` {
		t.Fatalf("open run payload = %q, want the run_started blob", runs[0].TurnPayload)
	}

	// Terminal close: the turn leaves the open set and enters the prunable
	// set — the only close row the turn ever gets.
	w.OnRunClose(ctx, "task-live")
	runs, err = j.OpenRuns(ctx)
	if err != nil {
		t.Fatalf("OpenRuns after close: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("OpenRuns after the turn-terminal close = %v, want none", runs)
	}
	var closed int
	if err := j.DBHandle().QueryRow(
		`SELECT COUNT(*) FROM turn_journal WHERE turn_id='task-live' AND kind='run_closed'`).Scan(&closed); err != nil {
		t.Fatal(err)
	}
	if closed != 1 {
		t.Fatalf("run_closed rows = %d, want exactly 1 for the whole turn", closed)
	}
}

// TestOpenRunsToleratesDuplicateStartedRows: across restarts a turn can
// re-append run_started (the writer's dedup is per-instance); OpenRuns
// groups by turn and yields the newest payload — unchanged under #257.
func TestOpenRunsToleratesDuplicateStartedRows(t *testing.T) {
	j := newSQLiteTestJournal(t)
	ctx := context.Background()

	// Two writer instances = two dedup domains (a restart shape).
	w1 := NewJournalWriter(j, nil)
	w2 := NewJournalWriter(j, nil)

	w1.OnRunStart(ctx, "task-dup", "sess-1", []byte(`{"round":1}`))
	w1.OnStepComplete(ctx, "task-dup", "sess-1", "step-a", 0, []byte(`{"r":"a"}`))
	time.Sleep(2 * time.Millisecond) // newest-wins needs a monotonic created_at
	w2.OnRunStart(ctx, "task-dup", "sess-1", []byte(`{"round":2}`))

	runs, err := j.OpenRuns(ctx)
	if err != nil {
		t.Fatalf("OpenRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("OpenRuns = %+v, want exactly one entry for the turn (duplicates group by turn_id)", runs)
	}
	if string(runs[0].TurnPayload) != `{"round":2}` {
		t.Fatalf("payload = %q, want the NEWEST run_started blob", runs[0].TurnPayload)
	}
}
