package agent

// #224 pins for the parked-turn store's fixed-width resume_at writer
// (the #198 follow-up, mirroring internal/sms/nano_pad_pin_test.go's shape):
//   - formatParkTime emits the fixed 30-char migrate.IsoTime shape and
//     the RCA collision instants sort lexically (TestParkTimeFixedWidth);
//   - load()'s ORDER BY resume_at ASC keeps same-second parks in
//     chronological order end-to-end (TestParkLoadSameSecondCollision);
//   - legacy variable-width rows seeded through the OLD writer are
//     padded by the real NewSQLiteParkStore open path, idempotently,
//     and order chronologically after the repair
//     (TestParkStoreLegacyResumeAtPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/migrate"
)

// parkCollisionPairs are the shapes that invert under the old
// RFC3339Nano writer (whole-second vs fraction, trailing-zero-trimmed
// fraction vs longer fraction) plus a 1ns-apart pair that must still
// order strictly.
func parkCollisionPairs() [][2]time.Time {
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	return [][2]time.Time{
		{base, base.Add(400 * time.Millisecond)},   // ".000000000" vs ".4" legacy
		{base.Add(183300000), base.Add(183388000)}, // ".1833" vs ".183388" legacy
		{base, base.Add(time.Nanosecond)},          // 1ns apart must still order
	}
}

// TestParkTimeFixedWidth pins the writer to the shared fixed-width shape.
func TestParkTimeFixedWidth(t *testing.T) {
	for i, pair := range parkCollisionPairs() {
		lo, hi := formatParkTime(pair[0]), formatParkTime(pair[1])
		if len(lo) != migrate.FixedWidthTimeLen || len(hi) != migrate.FixedWidthTimeLen {
			t.Fatalf("pair %d: formatParkTime variable width: %q (%d) vs %q (%d)",
				i, lo, len(lo), hi, len(hi))
		}
		if !(lo < hi) {
			t.Fatalf("pair %d: lexical order wrong: %q !< %q", i, lo, hi)
		}
		// Non-vacuity: the legacy RFC3339Nano writer sorts these WRONG
		// (or at least not strictly right). Log the reproduction; the
		// width/order pins above are the assertion.
		if pair[0].UTC().Format(time.RFC3339Nano) < pair[1].UTC().Format(time.RFC3339Nano) &&
			pair[0].UTC().Format(time.RFC3339Nano) != pair[1].UTC().Format(time.RFC3339Nano) {
			t.Logf("pair %d: legacy Nano text %q vs %q (collision pairs above reproduce the inversion)",
				i, pair[0].UTC().Format(time.RFC3339Nano), pair[1].UTC().Format(time.RFC3339Nano))
		}
	}
	back, err := time.Parse(time.RFC3339Nano, formatParkTime(time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)))
	if err != nil || back.Equal(time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)) == false {
		t.Fatalf("formatParkTime roundtrip broken: %v %v", back, err)
	}
}

// TestParkLoadSameSecondCollision pins the reported bug end-to-end: two
// chat parks inside the SAME wall second — the earlier on a whole second,
// the later with a fraction — must come back from Load oldest-resume-first
// (the re-arm order). Under the old writer the whole-second row ("...05Z")
// sorted AFTER the fractional row ("...05.183388Z" — wait, reversed: 'Z'
// 0x5A > '.' 0x2E puts the whole-second string LAST on ASC? No: ASC puts
// ".183..." before "Z"; the whole-second trimmed text "...05Z" sorts ABOVE
// "...05.18..." so the LATER instant could read as earlier). Fixed width
// makes the lexical order the chronological order, deterministically.
func TestParkLoadSameSecondCollision(t *testing.T) {
	store := newTestParkStore(t)
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	far := base.Add(time.Hour) // keeps both collision rows unexpired at Load time

	if err := store.Save(ctx, ParkKindChat, "park-whole", ParkedTurnRecord{
		SessionID: "s-collide-a", Class: llm.FailureQuota,
		ResumeAt: far, TurnPayload: []byte(`{"v":"whole"}`),
	}); err != nil {
		t.Fatalf("save whole: %v", err)
	}
	if err := store.Save(ctx, ParkKindChat, "park-frac", ParkedTurnRecord{
		SessionID: "s-collide-b", Class: llm.FailureQuota,
		ResumeAt: far.Add(183388000), TurnPayload: []byte(`{"v":"frac"}`),
	}); err != nil {
		t.Fatalf("save frac: %v", err)
	}

	// Load with now BEFORE both resume times: both survive, ordered by
	// resume_at ASC.
	now := base.Add(-time.Minute)
	recs, keys, err := store.Load(ctx, ParkKindChat, now)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(recs) != 2 || len(keys) != 2 {
		t.Fatalf("Load = %d records; want 2", len(recs))
	}
	if keys[0] != "park-whole" || keys[1] != "park-frac" {
		t.Fatalf("re-arm order = %v; want [park-whole park-frac] (chronological)", keys)
	}

	// Deterministic across a re-read (no instability inside one second).
	_, keys2, _ := store.Load(ctx, ParkKindChat, now)
	if len(keys2) != 2 || keys2[0] != keys[0] || keys2[1] != keys[1] {
		t.Fatalf("order not deterministic: %v vs %v", keys2, keys)
	}
}

// TestParkStoreLegacyResumeAtPadding seeds rows through the RAW old writer
// (bypassing Save), reopens the store, and pins that NewSQLiteParkStore
// padded them to the fixed shape, orders the previously-invertible pair
// chronologically, and stays byte-stable across a second reopen.
func TestParkStoreLegacyResumeAtPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "parks.db")
	ctx := context.Background()

	s, err := NewSQLiteParkStore(dbPath, newParkStoreTestLogger())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Seed legacy shapes straight into the file with the OLD writer.
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	far := base.Add(time.Hour)
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	seeds := []struct {
		key, resumeAt string
	}{
		{"legacy-whole", far.Format(time.RFC3339Nano)}, // trimmed ".0..Z" shape
		{"legacy-frac", far.Add(183388000).Format(time.RFC3339Nano)},
		{"legacy-zero", far.Add(183300000).Format(time.RFC3339Nano)}, // the collision shape
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO parked_turns (kind, park_key, session_id, class, resume_at, attempt, max_attempts, turn_payload, created_at, owner)
			 VALUES ('chat', ?, 's-legacy', 'quota', ?, 0, 3, '{}', ?, 'quota-watcher')`,
			sd.key, sd.resumeAt, formatParkTimeLegacy(base)); err != nil {
			t.Fatalf("seed %s: %v", sd.key, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	s2, err := NewSQLiteParkStore(dbPath, newParkStoreTestLogger())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = s2.Close() }()

	// Padded shapes.
	got := map[string]string{}
	rows, err := s2.db.Query(`SELECT park_key, resume_at FROM parked_turns ORDER BY park_key`)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	for rows.Next() {
		var k, ts string
		if err := rows.Scan(&k, &ts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[k] = ts
	}
	rows.Close()
	want := map[string]string{
		"legacy-whole": migrate.IsoTime(far),
		"legacy-frac":  migrate.IsoTime(far.Add(183388000)),
		"legacy-zero":  migrate.IsoTime(far.Add(183300000)),
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("padded %s = %q, want %q", k, got[k], w)
		}
	}

	// The repair is the point: post-padding, Load orders the previously
	// invertible rows chronologically (oldest resume first).
	recs, keys, err := s2.Load(ctx, ParkKindChat, base.Add(-time.Minute))
	if err != nil {
		t.Fatalf("Load after pad: %v", err)
	}
	if len(keys) != 3 || keys[0] != "legacy-whole" || keys[1] != "legacy-zero" || keys[2] != "legacy-frac" {
		t.Fatalf("post-pad re-arm order = %v; want [legacy-whole legacy-zero legacy-frac]", keys)
	}
	if len(recs) != 3 {
		t.Fatalf("post-pad records = %d; want 3", len(recs))
	}

	// Idempotence: snapshot and reopen again — nothing changes.
	s2.Close()
	s3, err := NewSQLiteParkStore(dbPath, newParkStoreTestLogger())
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer func() { _ = s3.Close() }()
	rows3, err := s3.db.Query(`SELECT park_key, resume_at FROM parked_turns ORDER BY park_key`)
	if err != nil {
		t.Fatalf("recheck read: %v", err)
	}
	defer rows3.Close()
	for rows3.Next() {
		var k, ts string
		if err := rows3.Scan(&k, &ts); err != nil {
			t.Fatalf("recheck scan: %v", err)
		}
		if ts != got[k] {
			t.Fatalf("second Open changed %s: %q -> %q (padding not idempotent)", k, got[k], ts)
		}
	}
}

// formatParkTimeLegacy is the PRE-#224 writer, kept only by this test file
// to seed realistic legacy rows.
func formatParkTimeLegacy(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
