package builtin

// #224 pins for the change journal's fixed-width applied_at writer (the
// #198 follow-up, mirroring internal/sms/nano_pad_pin_test.go's shape):
//   - journalTime emits the fixed 30-char shape and collision instants
//     sort lexically (TestJournalTimeFixedWidth);
//   - List keeps same-second entries newest-first end-to-end
//     (TestJournalListSameSecondCollision);
//   - legacy variable-width rows seeded through the OLD writer are padded
//     by the real NewJournal open path, idempotently, and the newest-first
//     order repairs (TestJournalLegacyAppliedAtPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// journalCollisionPairs are the shapes that invert under the old
// RFC3339Nano writer plus a 1ns-apart pair that must still order strictly.
func journalCollisionPairs() [][2]time.Time {
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	return [][2]time.Time{
		{base, base.Add(400 * time.Millisecond)},   // ".000000000" vs ".4" legacy
		{base.Add(183300000), base.Add(183388000)}, // ".1833" vs ".183388" legacy
		{base, base.Add(time.Nanosecond)},          // 1ns apart must still order
	}
}

// TestJournalTimeFixedWidth pins the writer: fixed width matching the
// shared migrate predicate constant, still RFC3339Nano-parseable, strictly
// lexical for the RCA collision shapes.
func TestJournalTimeFixedWidth(t *testing.T) {
	for i, pair := range journalCollisionPairs() {
		lo, hi := journalTime(pair[0]), journalTime(pair[1])
		if len(lo) != migrate.FixedWidthTimeLen || len(hi) != migrate.FixedWidthTimeLen {
			t.Fatalf("pair %d: journalTime variable width: %q (%d) vs %q (%d)", i, lo, len(lo), hi, len(hi))
		}
		if !(lo < hi) {
			t.Fatalf("pair %d: lexical order wrong: %q !< %q", i, lo, hi)
		}
	}
	want := time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)
	back, err := time.Parse(time.RFC3339Nano, journalTime(want))
	if err != nil || !back.Equal(want) {
		t.Fatalf("journalTime roundtrip broken: %v %v", back, err)
	}
}

// TestJournalListSameSecondCollision pins the reported bug end-to-end: two
// entries recorded inside the SAME wall second — the earlier on a whole
// second, the later with a fraction — list newest-first (List's
// ORDER BY applied_at DESC).
func TestJournalListSameSecondCollision(t *testing.T) {
	j, err := NewJournal(JournalConfig{DBPath: filepath.Join(t.TempDir(), "changes.db")}, nil)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	defer j.Close()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	mk := func(id string, at time.Time) {
		t.Helper()
		if err := j.Record(&JournalEntry{
			ID: id, SessionID: "sess-a", FilePath: "/tmp/f-" + id,
			PostSHA: "sha-" + id, AppliedAt: at, ChangeIDs: []string{},
		}); err != nil {
			t.Fatalf("Record %s: %v", id, err)
		}
	}
	mk("je-whole", base)
	mk("je-frac", collide)

	got, err := j.List("sess-a", 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List len = %d; want 2", len(got))
	}
	// Newest first: the fractional (later) instant must come first —
	// under the old variable-width writer the stored texts inverted it.
	if got[0].ID != "je-frac" || got[1].ID != "je-whole" {
		t.Fatalf("order = [%s %s]; want [je-frac je-whole] (newest-first)", got[0].ID, got[1].ID)
	}
}

// TestJournalLegacyAppliedAtPadding seeds rows through the RAW old writer
// (bypassing Record), reopens the journal, and pins that NewJournal padded
// them to the fixed shape, repairs the newest-first order, and stays
// byte-stable across a second reopen.
func TestJournalLegacyAppliedAtPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "changes.db")
	ctx := context.Background()

	j0, err := NewJournal(JournalConfig{DBPath: dbPath}, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	j0.Close()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	seeds := []struct {
		id, appliedAt string
	}{
		{"je-legacy-whole", base.Format(time.RFC3339Nano)},               // trimmed shape
		{"je-legacy-frac", base.Add(183388000).Format(time.RFC3339Nano)}, // ".183388Z"
		{"je-legacy-zero", base.Add(183300000).Format(time.RFC3339Nano)}, // ".1833Z" — collision shape
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO change_journal (id, session_id, file_path, post_sha, applied_at, change_ids)
			 VALUES (?, 'sess-l', '/tmp/x', 'sha', ?, '[]')`,
			sd.id, sd.appliedAt); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	j, err := NewJournal(JournalConfig{DBPath: dbPath}, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer j.Close()

	// Padded shapes.
	want := map[string]string{
		"je-legacy-whole": migrate.IsoTime(base),
		"je-legacy-frac":  migrate.IsoTime(base.Add(183388000)),
		"je-legacy-zero":  migrate.IsoTime(base.Add(183300000)),
	}
	rows, err := j.db.QueryContext(ctx,
		`SELECT id, applied_at FROM change_journal ORDER BY id`)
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

	// The repair is the point: newest-first order is now by instant.
	list, err := j.List("sess-l", 10)
	if err != nil {
		t.Fatalf("List after pad: %v", err)
	}
	if len(list) != 3 || list[0].ID != "je-legacy-frac" ||
		list[1].ID != "je-legacy-zero" || list[2].ID != "je-legacy-whole" {
		t.Fatalf("post-pad order wrong; want [je-legacy-frac je-legacy-zero je-legacy-whole]")
	}

	// Idempotence: a second open changes nothing.
	j.Close()
	j2, err := NewJournal(JournalConfig{DBPath: dbPath}, nil)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer j2.Close()
	rows2, err := j2.db.QueryContext(ctx,
		`SELECT id, applied_at FROM change_journal ORDER BY id`)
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
