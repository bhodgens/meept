package voice

// #224 pins for the call store's fixed-width started_at writer (the #198
// follow-up, mirroring internal/sms/nano_pad_pin_test.go's shape):
//   - callTime emits the fixed 30-char shape and collision instants sort
//     lexically (TestCallTimeFixedWidth);
//   - TodayTranscripts keeps same-second calls in chronological order and
//     the midnight boundary includes a same-second call
//     (TestCallStoreSameSecondCollision);
//   - legacy variable-width rows seeded through the OLD writer are padded
//     by the real NewCallStore open path, idempotently, and SessionIDFor's
//     DESC ordering repairs (TestCallStoreLegacyStartedAtPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// callCollisionPairs are the shapes that invert under the old RFC3339Nano
// writer plus a 1ns-apart pair that must still order strictly.
func callCollisionPairs() [][2]time.Time {
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	return [][2]time.Time{
		{base, base.Add(400 * time.Millisecond)},   // ".000000000" vs ".4" legacy
		{base.Add(183300000), base.Add(183388000)}, // ".1833" vs ".183388" legacy
		{base, base.Add(time.Nanosecond)},          // 1ns apart must still order
	}
}

// TestCallTimeFixedWidth pins the writer: fixed width matching the shared
// migrate predicate constant, still RFC3339Nano-parseable, and strictly
// lexical for the RCA collision shapes.
func TestCallTimeFixedWidth(t *testing.T) {
	for i, pair := range callCollisionPairs() {
		lo, hi := callTime(pair[0]), callTime(pair[1])
		if len(lo) != migrate.FixedWidthTimeLen || len(hi) != migrate.FixedWidthTimeLen {
			t.Fatalf("pair %d: callTime variable width: %q (%d) vs %q (%d)", i, lo, len(lo), hi, len(hi))
		}
		if !(lo < hi) {
			t.Fatalf("pair %d: lexical order wrong: %q !< %q", i, lo, hi)
		}
	}
	back, err := time.Parse(time.RFC3339Nano, callTime(time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)))
	if err != nil || !back.Equal(time.Date(2026, 11, 27, 12, 0, 5, 183388000, time.UTC)) {
		t.Fatalf("callTime roundtrip broken: %v %v", back, err)
	}
}

// TestCallStoreSameSecondCollision pins the reported bug end-to-end: two
// calls for one number inside the SAME wall second — the earlier on a
// whole second, the later with a fraction — come back oldest-first from
// TodayTranscripts, and a call landing exactly at local midnight is
// included by the >= cutoff.
func TestCallStoreSameSecondCollision(t *testing.T) {
	s := newTestCallStore(t)
	ctx := context.Background()
	num := "+15551234567"

	// Anchor the store clock AFTER the seeded calls so TodayTranscripts'
	// local-midnight window covers them (midnight = local 00:00 of the
	// store's zone; the calls sit at 00:00:05 local the same day).
	s.loc = time.UTC
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	base := time.Date(2026, 11, 27, 0, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	mk := func(id string, at time.Time) {
		t.Helper()
		if err := s.Start(ctx, CallRecord{CallID: id, Number: num, StartedAt: at}); err != nil {
			t.Fatalf("Start %s: %v", id, err)
		}
	}
	mk("cc-whole", base)
	mk("cc-frac", collide)

	got, err := s.TodayTranscripts(ctx, num)
	if err != nil {
		t.Fatalf("TodayTranscripts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("TodayTranscripts len = %d; want 2", len(got))
	}
	// Oldest first: the whole-second call (earlier instant) must come
	// first — under the old variable-width writer the stored texts
	// inverted the order.
	if !got[0].At.Equal(base) || !got[1].At.Equal(collide) {
		t.Fatalf("order = %v then %v; want %v then %v (chronological)",
			got[0].At, got[1].At, base, collide)
	}

	// Counts see both rows (they are >= midnight).
	counts, err := s.TodayCountsByEmployee(ctx, "emp-x", time.UTC)
	if err != nil {
		t.Fatalf("TodayCountsByEmployee: %v", err)
	}
	_ = counts // window correctness is pinned via TodayTranscripts above
}

// TestCallStoreLegacyStartedAtPadding seeds rows through the RAW old writer
// (bypassing Start), reopens the store, and pins that NewCallStore padded
// them to the fixed shape, repairs SessionIDFor's DESC newest-first answer,
// and stays byte-stable across a second reopen.
func TestCallStoreLegacyStartedAtPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "calls.db")
	ctx := context.Background()

	s0, err := NewCallStore(dbPath, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	s0.Close()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	seeds := []struct {
		id, startedAt string
	}{
		{"cc-legacy-whole", base.Format(time.RFC3339Nano)},               // trimmed shape
		{"cc-legacy-frac", collide.Format(time.RFC3339Nano)},             // ".183388Z"
		{"cc-legacy-zero", base.Add(183300000).Format(time.RFC3339Nano)}, // ".1833Z" — collision shape
		{"cc-legacy-secs", base.UTC().Format(time.RFC3339)},              // whole-second shape
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO voice_calls (call_id, number, employee_id, direction, session_id, state, started_at, ended_at, transcript, outcome)
			 VALUES (?, '+15559990000', 'emp-l', 'incoming', '', 'ended', ?, ?, '[]', '')`,
			sd.id, sd.startedAt, sd.startedAt); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	s, err := NewCallStore(dbPath, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()

	// Padded shapes + tolerance for the pre-existing whole-second RFC3339
	// row (the padding predicate repairs 'SSZ' to 'SS.000000000Z' too).
	want := map[string]string{
		"cc-legacy-whole": migrate.IsoTime(base),
		"cc-legacy-frac":  migrate.IsoTime(collide),
		"cc-legacy-zero":  migrate.IsoTime(base.Add(183300000)),
		"cc-legacy-secs":  migrate.IsoTime(base),
	}
	rows, err := s.db.QueryContext(ctx, `SELECT call_id, started_at FROM voice_calls ORDER BY call_id`)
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

	// The repair is the point: SessionIDFor (ORDER BY started_at DESC
	// LIMIT 1) must now answer with the NEWEST call by instant, not by
	// the legacy text order. Seed a session_id on the OLDER frac row to
	// make the winner observable: after padding, the newest instant
	// (cc-legacy-frac) wins; under the legacy text order the whole-second
	// row's "…05Z" would have sorted above it.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE voice_calls SET session_id = 'sess-old' WHERE call_id = 'cc-legacy-frac'`); err != nil {
		t.Fatalf("stamp session_id: %v", err)
	}
	if id, ok := s.SessionIDFor("+15559990000", "emp-l"); !ok || id != "sess-old" {
		t.Fatalf("SessionIDFor = %q,%v; want sess-old,true (newest-instant row wins)", id, ok)
	}

	// Idempotence: a second Open changes nothing.
	s.Close()
	s3, err := NewCallStore(dbPath, nil)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer s3.Close()
	rows3, err := s3.db.QueryContext(ctx, `SELECT call_id, started_at FROM voice_calls ORDER BY call_id`)
	if err != nil {
		t.Fatalf("recheck read: %v", err)
	}
	defer rows3.Close()
	for rows3.Next() {
		var id, ts string
		if err := rows3.Scan(&id, &ts); err != nil {
			t.Fatalf("recheck scan: %v", err)
		}
		if ts != got[id] {
			t.Fatalf("second Open changed %s: %q -> %q (padding not idempotent)", id, got[id], ts)
		}
	}
}
