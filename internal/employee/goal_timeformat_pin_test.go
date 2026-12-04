package employee

// D-03 pins (bughunt 2026-12-04 scope D): employee_goals.created_at feeds
// three lexical ORDER BY consumers (selectByEmployee / selectActiveAll /
// selectActiveByEmployee), but the pre-fix writer stamped whole-second
// time.RFC3339 — two goals created inside one wall second wrote IDENTICAL
// strings and the ordering fell back to fetch order (the #173 tie class),
// despite the #224 "no lexical consumer" justification.
//
// The writer now emits the fixed-width goalTime shape (migrate.IsoTimeLayout,
// 30 chars) and GoalStore.migrate pads legacy rows at open.
//
// Red proof: reverting the writer to g.CreatedAt.Format(time.RFC3339) AND
// disabling the backfill fails TestGoalCreatedAtOrderingTieFree (tie →
// fetch order) and TestGoalCreatedAtFixedWidth (20-char stamps).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// goalPinStore returns a fresh GoalStore (temp-file db) with a seeded
// bot_definitions row so employee_id FK references resolve — the same
// fixture shape testGoalStore uses (that helper lives in goal_test.go's
// compilation unit; the seed SQL is duplicated here rather than shared
// to keep this pin file self-contained).
func goalPinStore(t *testing.T, dbPath string) *GoalStore {
	t.Helper()
	store, err := NewGoalStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewGoalStore: %v", err)
	}
	if _, err := store.db.Exec(`
CREATE TABLE IF NOT EXISTS bot_definitions (
    id TEXT PRIMARY KEY,
    data TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);`); err != nil {
		t.Fatalf("create bot_definitions stub: %v", err)
	}
	if _, err := store.db.Exec(
		`INSERT OR IGNORE INTO bot_definitions (id, data, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		"bot-test-1", "{}", "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z",
	); err != nil {
		t.Fatalf("seed bot_definitions: %v", err)
	}
	return store
}

// TestGoalCreatedAtOrderingTieFree pins the D-03 fix on a legacy-shaped
// database: seed two whole-second created_at rows (identical strings) whose
// INSERT order contradicts their true instants (inserted newest-first), then
// reopen — the padding backfill rewrites them to distinct fixed-width
// stamps and ListActive orders CHRONOLOGICALLY (earlier instant first),
// not by fetch order.
func TestGoalCreatedAtOrderingTieFree(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "goals.db")

	s := goalPinStore(t, dbPath)
	g1 := &Goal{EmployeeID: "bot-test-1", Title: "first", Mandate: "m", State: GoalActive,
		Source: SourceImplicit, Health: GoalUnknown, CreatedAt: time.Date(2026, 6, 1, 5, 6, 7, 100000000, time.UTC)}
	g2 := &Goal{EmployeeID: "bot-test-1", Title: "second", Mandate: "m", State: GoalActive,
		Source: SourceImplicit, Health: GoalUnknown, CreatedAt: time.Date(2026, 6, 1, 5, 6, 7, 900000000, time.UTC)}
	if err := s.Create(context.Background(), g1); err != nil {
		t.Fatalf("create g1: %v", err)
	}
	if err := s.Create(context.Background(), g2); err != nil {
		t.Fatalf("create g2: %v", err)
	}
	// Simulate the legacy database: overwrite both stamps with their
	// whole-second renderings (what the pre-fix writer stored).
	legacy := "2026-06-01T05:06:07Z"
	for _, id := range []string{g1.ID, g2.ID} {
		if _, err := s.db.Exec(`UPDATE employee_goals SET created_at = ? WHERE id = ?`, legacy, id); err != nil {
			t.Fatalf("seed legacy stamp: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopen: migrate() pads the legacy rows to distinct fixed-width stamps.
	s2 := goalPinStore(t, dbPath)
	defer s2.Close()

	goals, err := s2.ListActive(context.Background(), "bot-test-1")
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	if len(goals) != 2 {
		t.Fatalf("ListActive returned %d goals, want 2", len(goals))
	}
	if goals[0].ID != g1.ID || goals[1].ID != g2.ID {
		t.Fatalf("ordering fell back to fetch order: got [%s, %s], want chronological [%s (0.1s), %s (0.9s)]",
			goals[0].ID, goals[1].ID, g1.ID, g2.ID)
	}

	var stored string
	if err := s2.db.QueryRow(`SELECT created_at FROM employee_goals WHERE id = ?`, g1.ID).Scan(&stored); err != nil {
		t.Fatalf("read created_at: %v", err)
	}
	if len(stored) != 30 || stored[19] != '.' || !strings.HasSuffix(stored, "Z") {
		t.Fatalf("padded created_at = %q (%d chars), want the fixed 30-char shape", stored, len(stored))
	}
}

// TestGoalCreatedAtWriterFixedWidth proves the writer (not just the
// backfill) emits the fixed 30-char shape.
func TestGoalCreatedAtWriterFixedWidth(t *testing.T) {
	s := goalPinStore(t, filepath.Join(t.TempDir(), "goals.db"))
	defer s.Close()

	g := &Goal{EmployeeID: "bot-test-1", Title: "t", Mandate: "m", State: GoalActive,
		Source: SourceImplicit, Health: GoalUnknown,
		CreatedAt: time.Date(2026, 6, 1, 5, 6, 7, 123456789, time.UTC)}
	if err := s.Create(context.Background(), g); err != nil {
		t.Fatalf("create: %v", err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT created_at FROM employee_goals WHERE id = ?`, g.ID).Scan(&stored); err != nil {
		t.Fatalf("read: %v", err)
	}
	if stored != "2026-06-01T05:06:07.123456789Z" {
		t.Fatalf("stored created_at = %q, want the exact fixed-width rendering", stored)
	}
	// Round-trip through the tolerant reader.
	got, err := s.Get(context.Background(), g.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.CreatedAt.Equal(g.CreatedAt) {
		t.Fatalf("round-trip created_at = %v, want %v", got.CreatedAt, g.CreatedAt)
	}
}

// TestParseGoalTimeBothShapes pins reader tolerance across every shape the
// table can hold.
func TestParseGoalTimeBothShapes(t *testing.T) {
	want := time.Date(2026, 6, 1, 5, 6, 7, 123456789, time.UTC)
	for _, shape := range []string{
		"2026-06-01T05:06:07.123456789Z", // fixed-width goalTime
	} {
		got, err := parseGoalTime(shape)
		if err != nil {
			t.Errorf("parseGoalTime(%q): %v", shape, err)
			continue
		}
		if !got.Equal(want) {
			t.Errorf("parseGoalTime(%q) = %v, want %v", shape, got, want)
		}
	}
	// Legacy shapes parse to their own instants (tolerant transition read).
	for _, tc := range []struct {
		shape string
		want  time.Time
	}{
		{"2026-06-01T05:06:07Z", time.Date(2026, 6, 1, 5, 6, 7, 0, time.UTC)},                // legacy whole-second RFC3339
		{"2026-06-01T05:06:07.123456Z", time.Date(2026, 6, 1, 5, 6, 7, 123456000, time.UTC)}, // legacy Nano 6-digit
	} {
		got, err := parseGoalTime(tc.shape)
		if err != nil {
			t.Errorf("parseGoalTime(%q): %v", tc.shape, err)
			continue
		}
		if !got.Equal(tc.want) {
			t.Errorf("parseGoalTime(%q) = %v, want %v", tc.shape, got, tc.want)
		}
	}
	if _, err := parseGoalTime("garbage"); err == nil {
		t.Error("parseGoalTime(garbage) must error")
	}
}
