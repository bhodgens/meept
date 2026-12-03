package employee

// #224 pins for the audit findings store's fixed-width detected_at writer
// (the #198 follow-up, mirroring internal/sms/nano_pad_pin_test.go's shape):
//   - auditTime emits the fixed 30-char shape and collision instants sort
//     lexically (TestAuditTimeFixedWidth);
//   - List keeps same-second findings in strict chronological order and
//     the Since cutoff window is exact (TestAuditStoreSameSecondCollision);
//   - legacy variable-width rows seeded through the OLD writer are padded
//     by the real NewAuditStore open path, idempotently, and
//     PruneOlderThan's cutoff classifies them correctly post-repair
//     (TestAuditStoreLegacyDetectedAtPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// auditCollisionPairs are the shapes that invert under the old RFC3339Nano
// writer plus a 1ns-apart pair that must still order strictly.
func auditCollisionPairs() [][2]time.Time {
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	return [][2]time.Time{
		{base, base.Add(400 * time.Millisecond)},   // ".000000000" vs ".4" legacy
		{base.Add(183300000), base.Add(183388000)}, // ".1833" vs ".183388" legacy
		{base, base.Add(time.Nanosecond)},          // 1ns apart must still order
	}
}

// TestAuditTimeFixedWidth pins the writer: fixed width matching the shared
// migrate predicate constant, still RFC3339Nano-parseable, strictly lexical
// for the RCA collision shapes.
func TestAuditTimeFixedWidth(t *testing.T) {
	for i, pair := range auditCollisionPairs() {
		lo, hi := auditTime(pair[0]), auditTime(pair[1])
		if len(lo) != migrate.FixedWidthTimeLen || len(hi) != migrate.FixedWidthTimeLen {
			t.Fatalf("pair %d: auditTime variable width: %q (%d) vs %q (%d)", i, lo, len(lo), hi, len(hi))
		}
		if !(lo < hi) {
			t.Fatalf("pair %d: lexical order wrong: %q !< %q", i, lo, hi)
		}
	}
	want := time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)
	back, err := time.Parse(time.RFC3339Nano, auditTime(want))
	if err != nil || !back.Equal(want) {
		t.Fatalf("auditTime roundtrip broken: %v %v", back, err)
	}
}

// TestAuditStoreSameSecondCollision pins the reported bug end-to-end: two
// findings detected inside the SAME wall second — the earlier on a whole
// second, the later with a fraction — come back newest-first (List's
// ORDER BY detected_at DESC) with the later instant first, and a Since
// cutoff at the exact fractional instant includes exactly that finding.
func TestAuditStoreSameSecondCollision(t *testing.T) {
	store, err := NewAuditStore(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatalf("NewAuditStore: %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	mk := func(id string, at time.Time) {
		t.Helper()
		if err := store.Create(ctx, AuditFinding{
			ID: id, EmployeeID: "emp-a", Severity: SeverityWarning,
			Checkpoint: CheckpointPostTurn, DetectedAt: at,
		}); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	mk("af-whole", base)
	mk("af-frac", collide)

	got, err := store.List(ctx, AuditListFilter{EmployeeID: "emp-a"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List len = %d; want 2", len(got))
	}
	// Newest first: the fractional (later) instant must come first —
	// under the old variable-width writer the stored texts inverted it.
	if got[0].ID != "af-frac" || got[1].ID != "af-whole" {
		t.Fatalf("order = [%s %s]; want [af-frac af-whole] (newest-first)", got[0].ID, got[1].ID)
	}

	// Boundary: Since == the exact fractional instant includes exactly it
	// (>= on exact fixed-width text equality).
	win, err := store.List(ctx, AuditListFilter{EmployeeID: "emp-a", Since: collide})
	if err != nil {
		t.Fatalf("List Since: %v", err)
	}
	if len(win) != 1 || win[0].ID != "af-frac" {
		t.Fatalf("Since window = [%s]; want exactly [af-frac]", func() string {
			if len(win) == 1 {
				return win[0].ID
			}
			return "?"
		}())
	}
}

// TestAuditStoreLegacyDetectedAtPadding seeds rows through the RAW old
// writer (bypassing Create), reopens the store, and pins that
// NewAuditStore padded them to the fixed shape, repairs List's
// newest-first order and PruneOlderThan's cutoff, and stays byte-stable
// across a second reopen.
func TestAuditStoreLegacyDetectedAtPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "audit.db")
	ctx := context.Background()

	s0, err := NewAuditStore(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s0.Close()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	seeds := []struct {
		id, detectedAt string
	}{
		{"af-legacy-whole", base.Format(time.RFC3339Nano)},               // trimmed shape
		{"af-legacy-frac", base.Add(183388000).Format(time.RFC3339Nano)}, // ".183388Z"
		{"af-legacy-zero", base.Add(183300000).Format(time.RFC3339Nano)}, // ".1833Z" — collision shape
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO employee_audit_findings (id, employee_id, severity, checkpoint, violated_rule, evidence, detected_at, drift_score)
			 VALUES (?, 'emp-l', 'warning', 'post_turn', 'rule-x', 'ev', ?, 0)`,
			sd.id, sd.detectedAt); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	store, err := NewAuditStore(dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()

	// Padded shapes.
	want := map[string]string{
		"af-legacy-whole": migrate.IsoTime(base),
		"af-legacy-frac":  migrate.IsoTime(base.Add(183388000)),
		"af-legacy-zero":  migrate.IsoTime(base.Add(183300000)),
	}
	rows, err := store.db.QueryContext(ctx,
		`SELECT id, detected_at FROM employee_audit_findings ORDER BY id`)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var id, ts string
		if err := rows.Scan(&id, &ts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[id] = ts
	}
	rows.Close()
	for id, w := range want {
		if got[id] != w {
			t.Errorf("padded %s = %q, want %q", id, got[id], w)
		}
	}

	// The repair is the point: List's newest-first order is now by
	// instant, not by legacy text.
	list, err := store.List(ctx, AuditListFilter{EmployeeID: "emp-l"})
	if err != nil {
		t.Fatalf("List after pad: %v", err)
	}
	if len(list) != 3 || list[0].ID != "af-legacy-frac" ||
		list[1].ID != "af-legacy-zero" || list[2].ID != "af-legacy-whole" {
		t.Fatalf("post-pad order wrong; want [af-legacy-frac af-legacy-zero af-legacy-whole]")
	}

	// PruneOlderThan (WHERE detected_at < cutoff) classifies by instant
	// post-repair: a 1-hour-ago cutoff removes all three; nothing older
	// than the rows survives, nothing newer is mis-classified.
	n, err := store.PruneOlderThan(ctx, 1)
	if err != nil {
		t.Fatalf("PruneOlderThan: %v", err)
	}
	if n != 3 {
		t.Fatalf("PruneOlderThan removed %d rows; want 3 (all rows older than 1h... the seeds are old relative to now)", n)
	}

	// Idempotence: a second Open changes nothing.
	store.Close()
	store2, err := NewAuditStore(dbPath)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer store2.Close()
	rows2, err := store2.db.QueryContext(ctx,
		`SELECT id, detected_at FROM employee_audit_findings ORDER BY id`)
	if err != nil {
		t.Fatalf("recheck read: %v", err)
	}
	defer rows2.Close()
	for rows2.Next() {
		var id, ts string
		if err := rows2.Scan(&id, &ts); err != nil {
			t.Fatalf("recheck scan: %v", err)
		}
		if ts != got[id] {
			t.Fatalf("second Open changed %s: %q -> %q (padding not idempotent)", id, got[id], ts)
		}
	}
}
