package task

// Issue #252: task_state_transitions gains a nullable task_id column so
// TASK-LEVEL audit rows (reopen writes, the upcoming #253 transition write)
// key task_id and leave step_id NULL, instead of riding the step_id slot
// with the FK task_steps(id) unenforced. Step-level rows keep step_id set
// and task_id NULL.
import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// openRawTransitionDB opens the tasks database directly, bypassing the store
// constructors, so the test can carve a legacy shape or inspect raw rows.
func openRawTransitionDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	return db
}

// countTransitionsWithTaskID counts rows carrying the task_id slot. The
// column is declared DEFAULT ” (migration 34), so step-level rows written
// without an explicit task_id carry ” — only a NON-EMPTY task_id counts as
// task-keyed.
func countTransitionsWithTaskID(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM task_state_transitions WHERE task_id IS NOT NULL AND task_id <> ''`).Scan(&n); err != nil {
		t.Fatalf("count task_id rows: %v", err)
	}
	return n
}

// countTransitionsWithStepID counts rows carrying the step_id slot.
func countTransitionsWithStepID(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM task_state_transitions WHERE step_id IS NOT NULL`).Scan(&n); err != nil {
		t.Fatalf("count step_id rows: %v", err)
	}
	return n
}

// TestReopenWritesTaskKeyedTransitionRow pins the task-level writer shape:
// the reopen audit row carries task_id set and step_id NULL.
func TestReopenWritesTaskKeyedTransitionRow(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	reg, err := NewRegistry(dbPath, nil, nil)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	ctx := context.Background()
	task, err := reg.Create(ctx, "reopen-audit-252", "desc")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Drive the task through a legal edge chain to completed so reopen is
	// a legal edge (completed -> executing is the ONLY completed out-edge):
	// pending -> executing -> completed.
	if err := reg.UpdateState(ctx, task.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState to executing: %v", err)
	}
	if err := reg.UpdateState(ctx, task.ID, StateCompleted); err != nil {
		t.Fatalf("UpdateState to completed: %v", err)
	}

	got, err := reg.Get(ctx, task.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if err := got.Reopen("issue-252 audit check"); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if err := reg.Update(ctx, got); err != nil {
		t.Fatalf("Update (audited reopen persist): %v", err)
	}

	db := openRawTransitionDB(t, dbPath)
	defer db.Close()

	taskRows := countTransitionsWithTaskID(t, db)
	if taskRows != 1 {
		t.Fatalf("task-keyed rows = %d, want 1 (reopen audit row must carry task_id)", taskRows)
	}
	stepRows := countTransitionsWithStepID(t, db)
	if stepRows != 0 {
		t.Fatalf("step_id-bearing rows = %d, want 0 (task-level rows must stop riding step_id)", stepRows)
	}

	var gotTaskID string
	var gotStepID sql.NullString
	var fromS, toS, reason string
	err = db.QueryRow(`SELECT task_id, step_id, from_state, to_state, reason
		FROM task_state_transitions WHERE task_id = ?`, task.ID).
		Scan(&gotTaskID, &gotStepID, &fromS, &toS, &reason)
	if err != nil {
		t.Fatalf("scan reopen audit row: %v", err)
	}
	if gotTaskID != task.ID {
		t.Errorf("task_id = %q, want %q", gotTaskID, task.ID)
	}
	if gotStepID.Valid {
		t.Errorf("step_id = %q on a task-level row, want NULL", gotStepID.String)
	}
	if fromS != string(StateCompleted) || toS != string(StateExecuting) {
		t.Errorf("from/to = %s/%s, want completed/executing", fromS, toS)
	}
	if reason != "issue-252 audit check" {
		t.Errorf("reason = %q, want %q", reason, "issue-252 audit check")
	}
}

// TestStepTransitionRowUnchanged pins the step-level writer: a SetState
// transition still writes step_id and leaves task_id NULL.
func TestStepTransitionRowUnchanged(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	step := NewTaskStep("task-252-step", "step-level transition pin", 0)
	if err := store.StepStore().Create(step); err != nil {
		t.Fatalf("Create step: %v", err)
	}
	if err := store.StepStore().SetStateWithReason(step.ID, StepCompleted, "issue-252 step pin"); err != nil {
		t.Fatalf("SetStateWithReason: %v", err)
	}

	db := openRawTransitionDB(t, dbPath)
	defer db.Close()

	stepRows := countTransitionsWithStepID(t, db)
	if stepRows != 1 {
		t.Fatalf("step-keyed rows = %d, want 1", stepRows)
	}
	taskRows := countTransitionsWithTaskID(t, db)
	if taskRows != 0 {
		t.Fatalf("task_id-bearing rows = %d, want 0 on a step-level transition", taskRows)
	}
}

// TestMigration34AddsTaskIDToPre34Database copies the migration-33 pin: a
// database whose task_state_transitions predates task_id (user_version
// frozen at 33) must gain the column via guarded registry migration 34 on
// the next open — AND the backfill must rescue the mis-keyed rows (task id
// riding step_id, joinable to nothing) while leaving genuine step rows
// untouched.
func TestMigration34AddsTaskIDToPre34Database(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")

	// Build the current shape once (real store constructors + migrations).
	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}
	store.Close()

	// Carve the PRE-34 shape: drop the column, freeze user_version at 33 —
	// exactly what a daemon running the previous build leaves behind.
	db := openRawTransitionDB(t, dbPath)
	if _, err := db.Exec(`DROP INDEX IF EXISTS idx_task_state_transitions_task_id`); err != nil {
		t.Fatalf("drop task_id index (legacy shape): %v", err)
	}
	if _, err := db.Exec(`ALTER TABLE task_state_transitions DROP COLUMN task_id`); err != nil {
		t.Fatalf("drop task_id (legacy shape): %v", err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 33`); err != nil {
		t.Fatalf("freeze user_version=33: %v", err)
	}
	var colCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_state_transitions') WHERE name='task_id'`).Scan(&colCount); err != nil {
		t.Fatalf("pragma check: %v", err)
	}
	if colCount != 0 {
		t.Fatal("pre-condition failed: task_id still present after DROP")
	}

	// Seed the two legacy row shapes the backfill must distinguish:
	// (1) a mis-keyed task row — step_id carries a TASK id that joins to
	// no real step; (2) a genuine step row — step_id joins task_steps.id.
	const taskID = "task-legacy-252"
	if _, err := db.Exec(`INSERT INTO task_state_transitions
		(step_id, from_state, to_state, reason, timestamp)
		VALUES (?, 'completed', 'executing', 'legacy reopen ride', '2026-12-22T00:00:00Z')`, taskID); err != nil {
		t.Fatalf("seed mis-keyed task row: %v", err)
	}
	step := NewTaskStep("task-legacy-252", "legacy genuine step", 0)
	if _, err := db.Exec(`INSERT INTO task_steps
		(id, task_id, description, sequence, state, created_at, updated_at)
		VALUES (?, ?, ?, 0, 'completed', '2026-12-22T00:00:00Z', '2026-12-22T00:00:00Z')`,
		step.ID, "task-legacy-252", "legacy genuine step"); err != nil {
		t.Fatalf("seed legacy step: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO task_state_transitions
		(step_id, from_state, to_state, reason, timestamp)
		VALUES (?, 'pending', 'completed', 'legacy step transition', '2026-12-22T00:00:01Z')`, step.ID); err != nil {
		t.Fatalf("seed genuine step row: %v", err)
	}
	db.Close()

	// Re-open through the real store path: the guarded migration 34 must
	// fire, add the column, and run the NOT EXISTS backfill.
	reopened, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("re-open store on pre-34 database: %v", err)
	}
	defer reopened.Close()

	rd := openRawTransitionDB(t, dbPath)
	defer rd.Close()
	if err := rd.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_state_transitions') WHERE name='task_id'`).Scan(&colCount); err != nil {
		t.Fatalf("pragma check post-migration: %v", err)
	}
	if colCount != 1 {
		t.Fatal("migration 34 did not add task_id to a pre-34 database")
	}

	// Backfill: the mis-keyed task row was rescued — task_id now carries
	// the task id copied off step_id.
	var rescuedTaskID string
	if err := rd.QueryRow(`SELECT task_id FROM task_state_transitions
		WHERE reason = 'legacy reopen ride'`).Scan(&rescuedTaskID); err != nil {
		t.Fatalf("scan rescued row: %v", err)
	}
	if rescuedTaskID != taskID {
		t.Fatalf("backfill rescued task_id = %q, want %q", rescuedTaskID, taskID)
	}

	// Backfill: the genuine step row was NOT rescued — task_id stays ''
	// and step_id still keys the real step.
	var stepTaskID string
	var stepID string
	if err := rd.QueryRow(`SELECT task_id, step_id FROM task_state_transitions
		WHERE reason = 'legacy step transition'`).Scan(&stepTaskID, &stepID); err != nil {
		t.Fatalf("scan untouched step row: %v", err)
	}
	if stepTaskID != "" {
		t.Fatalf("genuine step row task_id = %q, want '' (backfill must skip joinable rows)", stepTaskID)
	}
	if stepID != step.ID {
		t.Fatalf("genuine step row step_id = %q, want %q (backfill must not touch step_id)", stepID, step.ID)
	}

	// The registry history stayed contiguous through 34.
	var version int
	if err := rd.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version < 34 {
		t.Fatalf("user_version = %d, want >= 34 after re-open", version)
	}
}
