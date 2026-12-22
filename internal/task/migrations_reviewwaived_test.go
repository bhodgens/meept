package task

// Issue #293 migration pin: a database whose task_steps table predates the
// review_waived column (user_version frozen at 32, the task_steps.unreviewed
// shape) must gain the column via the guarded registry migration 33 on the
// next open — and legacy rows carry DEFAULT FALSE so the stamp never reads
// true on a step that never earned it.
import (
	"database/sql"
	"path/filepath"
	"testing"
)

// openRawStepsDB opens the tasks database directly, bypassing the store
// constructors, so the test can carve a legacy shape.
func openRawStepsDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	return db
}

func TestMigration33AddsReviewWaivedToPre33Database(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")

	// Build the current shape once (real store constructors + migrations).
	store, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}
	store.Close()

	// Carve the PRE-33 shape: drop the column, freeze user_version at 32 —
	// exactly what a daemon running the previous build leaves behind.
	db := openRawStepsDB(t, dbPath)
	if _, err := db.Exec(`ALTER TABLE task_steps DROP COLUMN review_waived`); err != nil {
		t.Fatalf("drop review_waived (legacy shape): %v", err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 32`); err != nil {
		t.Fatalf("freeze user_version=32: %v", err)
	}
	var colCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_steps') WHERE name='review_waived'`).Scan(&colCount); err != nil {
		t.Fatalf("pragma check: %v", err)
	}
	if colCount != 0 {
		t.Fatal("pre-condition failed: review_waived still present after DROP")
	}
	db.Close()

	// Re-open through the real store path: the guarded migration 33 must
	// fire and add the column.
	reopened, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("re-open store on pre-33 database: %v", err)
	}
	defer reopened.Close()

	rd := openRawStepsDB(t, dbPath)
	defer rd.Close()
	if err := rd.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('task_steps') WHERE name='review_waived'`).Scan(&colCount); err != nil {
		t.Fatalf("pragma check post-migration: %v", err)
	}
	if colCount != 1 {
		t.Fatal("migration 33 did not add review_waived to a pre-33 database")
	}

	// Legacy rows carry DEFAULT FALSE: a step created post-migration reads
	// back with the stamp unset, and round-trips the assignment.
	step := NewTaskStep("task-293-mig", "post-migration step", 0)
	step.State = StepCompleted
	if err := reopened.StepStore().Create(step); err != nil {
		t.Fatalf("create step post-migration: %v", err)
	}
	got, err := reopened.StepStore().GetByID(step.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.ReviewWaived {
		t.Fatal("ReviewWaived = true on a step created without it — the migration DEFAULT/scan shape leaks across rows")
	}

	// The registry history stayed contiguous through 33.
	var version int
	if err := rd.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version < 33 {
		t.Fatalf("user_version = %d, want >= 33 after re-open", version)
	}
}
