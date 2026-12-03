package gatecapture

// #224 pins for the capture store's fixed-width ts writer (the #198
// follow-up, mirroring internal/sms/nano_pad_pin_test.go's shape):
//   - migrate.IsoTime through the real Record path orders collision
//     instants lexically end-to-end (TestGateCaptureSameSecondCollision);
//   - legacy variable-width rows seeded through the OLD writer are padded
//     by the real openGateDB registry migration (v2), idempotently, and
//     the newest-first list order repairs
//     (TestGateCaptureLegacyTsPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// TestGateCaptureSameSecondCollision pins the reported bug end-to-end: two
// records captured inside the SAME wall second — the earlier on a whole
// second, the later with a fraction — come back newest-first from
// ListRecords, and a Since cutoff at the exact fractional instant includes
// exactly that record.
func TestGateCaptureSameSecondCollision(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gatecapture.db")
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	mk := func(idStr string, at time.Time) {
		t.Helper()
		if err := store.Record(ctx, &CommandGateRecord{
			ID:            idStr,
			TS:            at,
			Chokepoint:    ChokepointDecisionGateDeny,
			Command:       "cmd-" + idStr,
			HumanDecision: DecisionDenied,
		}); err != nil {
			t.Fatalf("Record %s: %v", idStr, err)
		}
	}
	mk("rec-whole", base)
	mk("rec-frac", collide)

	got, err := store.ListRecords(ctx, ListOptions{})
	if err != nil {
		t.Fatalf("ListRecords: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListRecords len = %d; want 2", len(got))
	}
	// Newest first: the fractional (later) instant must come first —
	// under the old variable-width writer the stored texts inverted it.
	if got[0].ID != "rec-frac" || got[1].ID != "rec-whole" {
		t.Fatalf("order = [%s %s]; want [rec-frac rec-whole] (newest-first)", got[0].ID, got[1].ID)
	}

	// Boundary: Since == the exact fractional instant includes exactly it
	// (>= on exact fixed-width text equality).
	win, err := store.ListRecords(ctx, ListOptions{Since: &collide})
	if err != nil {
		t.Fatalf("ListRecords Since: %v", err)
	}
	if len(win) != 1 || win[0].ID != "rec-frac" {
		t.Fatalf("Since window = [%s]; want exactly [rec-frac]", func() string {
			if len(win) == 1 {
				return win[0].ID
			}
			return "?"
		}())
	}
}

// TestGateCaptureLegacyTsPadding seeds rows through the RAW old writer
// (bypassing Record) into a v1-user_version database, reopens via the real
// openGateDB registry, and pins that the v2 migration padded them to the
// fixed shape, repairs the newest-first list order, and stays byte-stable
// across a second reopen.
func TestGateCaptureLegacyTsPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gatecapture.db")
	ctx := context.Background()

	// Build the database at v1 only: run just the baseline DDL by hand so
	// the v2 padding step is genuinely pending.
	raw0, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := raw0.Exec(captureSchemaV1SQL); err != nil {
		t.Fatalf("v1 schema: %v", err)
	}
	raw0.Close()

	raw, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	seeds := []struct {
		id, ts string
	}{
		{"rec-legacy-whole", base.Format(time.RFC3339Nano)},               // trimmed shape
		{"rec-legacy-frac", base.Add(183388000).Format(time.RFC3339Nano)}, // ".183388Z"
		{"rec-legacy-zero", base.Add(183300000).Format(time.RFC3339Nano)}, // ".1833Z" — collision shape
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO command_gate_records (id, ts, chokepoint, command, context_blob, prior_score, prior_confidence, prior_degraded, human_decision, approver)
			 VALUES (?, ?, 'deny_gate', 'c', '{}', 0, 0, 0, 'denied', '')`,
			sd.id, sd.ts); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	store, err := OpenStore(dbPath) // runs the registry incl. the v2 pad
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()

	// Migration recorded + padded shapes.
	applied, err := migrate.Applied(store.db.db)
	if err != nil {
		t.Fatalf("Applied: %v", err)
	}
	if applied != CaptureStoreSchemaVersion {
		t.Fatalf("user_version = %d; want %d", applied, CaptureStoreSchemaVersion)
	}
	want := map[string]string{
		"rec-legacy-whole": migrate.IsoTime(base),
		"rec-legacy-frac":  migrate.IsoTime(base.Add(183388000)),
		"rec-legacy-zero":  migrate.IsoTime(base.Add(183300000)),
	}
	rows, err := store.db.db.QueryContext(ctx,
		`SELECT id, ts FROM command_gate_records ORDER BY id`)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var idStr, ts string
		if err := rows.Scan(&idStr, &ts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[idStr] = ts
	}
	rows.Close()
	for idStr, w := range want {
		if got[idStr] != w {
			t.Errorf("padded %s = %q, want %q", idStr, got[idStr], w)
		}
	}

	// The repair is the point: newest-first order is now by instant.
	list, err := store.ListRecords(ctx, ListOptions{})
	if err != nil {
		t.Fatalf("ListRecords after pad: %v", err)
	}
	if len(list) != 3 || list[0].ID != "rec-legacy-frac" ||
		list[1].ID != "rec-legacy-zero" || list[2].ID != "rec-legacy-whole" {
		t.Fatalf("post-pad order wrong; want [rec-legacy-frac rec-legacy-zero rec-legacy-whole]")
	}

	// Idempotence: a second open changes nothing.
	store.Close()
	store2, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer store2.Close()
	rows2, err := store2.db.db.QueryContext(ctx,
		`SELECT id, ts FROM command_gate_records ORDER BY id`)
	if err != nil {
		t.Fatalf("recheck read: %v", err)
	}
	defer rows2.Close()
	for rows2.Next() {
		var idStr, ts string
		if err := rows2.Scan(&idStr, &ts); err != nil {
			t.Fatalf("recheck scan: %v", err)
		}
		if ts != got[idStr] {
			t.Fatalf("second Open changed %s: %q -> %q (padding not idempotent)", idStr, got[idStr], ts)
		}
	}
}
