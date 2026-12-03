package sms

// #198 pins for the RFC3339Nano writer-class fix in the SMS store:
// (1) StampTime emits the fixed 30-char shape and 1ns apart instants stay
// 1ns apart as TEXT (the #196 TestIsoTimeLexicalSort bar);
// (2) RecentEvents keeps a same-second collision in chronological order and
// the cutoff boundary includes the exact-instant event (the shape that
// silently dropped/misordered events pre-fix);
// (3) legacy variable-width rows seeded through the OLD writer are repaired
// by the real Open path, idempotently, and a second Open keeps the rows
// byte-stable. Mirrors internal/memory/episodic_test.go's seeding style.

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// TestStampTimeFixedWidth pins the writer: fixed width matching the shared
// migrate predicate constant, still RFC3339Nano-parseable, and strictly
// lexical for the RCA collision shapes (whole-second vs fraction, trailing-
// zero fraction vs longer fraction).
func TestStampTimeFixedWidth(t *testing.T) {
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	pairs := [][2]time.Time{
		{base, base.Add(400 * time.Millisecond)},   // ".000000000" vs ".4" legacy: inverted as Nano text
		{base.Add(183300000), base.Add(183388000)}, // ".1833" vs ".183388" legacy: inverted as Nano text
		{base, base.Add(time.Nanosecond)},          // 1ns apart must still order
	}
	for i, pair := range pairs {
		lo, hi := StampTime(pair[0]), StampTime(pair[1])
		if len(lo) != 30 || len(hi) != 30 {
			t.Fatalf("pair %d: StampTime variable width: %q (%d) vs %q (%d)", i, lo, len(lo), hi, len(hi))
		}
		if !(lo < hi) {
			t.Fatalf("pair %d: lexical order wrong: %q !< %q", i, lo, hi)
		}
		// Non-vacuity: the legacy RFC3339Nano writer sorts these WRONG.
		if pair[0].Format(time.RFC3339Nano) >= pair[1].Format(time.RFC3339Nano) {
			continue // pair does not exercise the old bug; width/order pins above still apply
		}
		t.Logf("pair %d reproduces the legacy inversion: %q >= %q as old Nano text", i,
			pair[0].Format(time.RFC3339Nano), pair[1].Format(time.RFC3339Nano))
	}
	if back, err := time.Parse(time.RFC3339Nano, StampTime(base)); err != nil || !back.Equal(base) {
		t.Fatalf("StampTime roundtrip broken: %v %v", back, err)
	}
}

// TestRecentEventsSameSecondCollision pins the reported bug end-to-end: two
// events from one sender inside the SAME wall second — the earlier one on a
// whole second, the later one with a fraction — must come back newest-first,
// and a cutoff at the exact fractional instant must include it.
func TestRecentEventsSameSecondCollision(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	src := phone("0088")
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	if _, err := s.AppendEvent(ctx, eventAt("evt-whole", src, base)); err != nil {
		t.Fatalf("AppendEvent whole: %v", err)
	}
	if _, err := s.AppendEvent(ctx, eventAt("evt-frac", src, collide)); err != nil {
		t.Fatalf("AppendEvent frac: %v", err)
	}

	got, err := s.RecentEvents(ctx, src, base.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("RecentEvents: %v", err)
	}
	if len(got) != 2 || got[0].EventID != "evt-frac" || got[1].EventID != "evt-whole" {
		ids := make([]string, len(got))
		for i, e := range got {
			ids[i] = e.EventID
		}
		t.Fatalf("order = %v; want newest-first [evt-frac evt-whole] (RFC3339Nano text would put the whole-second row first)", ids)
	}

	// Boundary: cutoff == the stored fractional instant must INCLUDE it
	// (>= on exact fixed-width text equality).
	win, err := s.RecentEvents(ctx, src, collide, 10)
	if err != nil {
		t.Fatalf("RecentEvents boundary: %v", err)
	}
	if len(win) != 1 || win[0].EventID != "evt-frac" {
		t.Fatalf("boundary window = %+v; want exactly [evt-frac]", win)
	}
}

// TestLegacyProviderTsPadding seeds rows through the RAW old writer (bypassing
// AppendEvent), reopens the store, and pins that Open padded them to the
// fixed shape, repairs the lexical order, and is idempotent across a second
// reopen.
func TestLegacyProviderTsPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pad.db")
	ctx := context.Background()
	src := phone("0077")
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	collide := base.Add(183388000)

	s, err := Open(dbPath, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Seed legacy shapes straight into the file with the OLD writer.
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	seeds := []struct {
		id, stamp string
	}{
		{"evt-legacy-whole", base.Format(time.RFC3339Nano)},               // 20 chars, no fraction
		{"evt-legacy-trim", collide.Format(time.RFC3339Nano)},             // ".183388Z" (matches old trim shape)
		{"evt-legacy-zero", base.Add(183300000).Format(time.RFC3339Nano)}, // ".1833Z" — the collision shape
		{"evt-empty", ""}, // sentinel: predicate must skip
	}
	for _, sd := range seeds {
		if _, err := raw.ExecContext(ctx,
			`INSERT INTO sms_events_raw (event_id, event, direction, src, provider_ts, received_at)
			 VALUES (?, 'message.received', 'inbound', ?, ?, ?)`,
			sd.id, src, sd.stamp, sd.stamp); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if _, err := raw.ExecContext(ctx,
		`INSERT INTO sms_message_state (provider_message_id, dst, status, err, updated_at, event_id)
		 VALUES ('msg-legacy', ?, 'delivered', '', ?, 'evt-legacy-zero')`,
		src, base.Add(183300000).Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	s2, err := Open(dbPath, nil)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}

	// Padded shapes + sentinel untouched.
	rows, err := s2.db.QueryContext(ctx,
		`SELECT event_id, provider_ts FROM sms_events_raw ORDER BY event_id`)
	if err != nil {
		t.Fatalf("raw read: %v", err)
	}
	want := map[string]string{
		"evt-empty":        "",
		"evt-legacy-trim":  StampTime(collide),
		"evt-legacy-whole": StampTime(base),
		"evt-legacy-zero":  StampTime(base.Add(183300000)),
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
	var stateTS string
	if err := s2.db.QueryRowContext(ctx,
		`SELECT updated_at FROM sms_message_state WHERE provider_message_id = 'msg-legacy'`).
		Scan(&stateTS); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if stateTS != StampTime(base.Add(183300000)) {
		t.Errorf("padded state updated_at = %q, want %q", stateTS, StampTime(base.Add(183300000)))
	}

	// The repair is the point: post-padding, RecentEvents orders the
	// previously-invertible rows chronologically newest-first.
	got2, err := s2.RecentEvents(ctx, src, base, 10)
	if err != nil {
		t.Fatalf("RecentEvents after pad: %v", err)
	}
	if len(got2) != 3 || got2[0].EventID != "evt-legacy-trim" ||
		got2[1].EventID != "evt-legacy-zero" || got2[2].EventID != "evt-legacy-whole" {
		ids := make([]string, len(got2))
		for i, e := range got2 {
			ids[i] = e.EventID
		}
		t.Fatalf("post-pad order = %v; want [evt-legacy-trim evt-legacy-zero evt-legacy-whole]", ids)
	}
	s2.Close()

	// Idempotence: a second Open changes nothing.
	s3, err := Open(dbPath, nil)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer s3.Close()
	rows3, err := s3.db.QueryContext(ctx,
		`SELECT event_id, provider_ts FROM sms_events_raw ORDER BY event_id`)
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

// TestUpsertStateFixedWidthCollisionApplies pins the monotonic guard on
// padded rows: the newer fractional DLR must apply even though the raw old
// strings compared "older". (Complements dlr_order_pin_test.go, which pins
// the parsed-instant compare for caller-supplied stamps.)
func TestUpsertStateFixedWidthCollisionApplies(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	id := "dlr-fixedwidth"
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)

	if applied, err := s.UpsertState(ctx, State{
		ProviderMessageID: id, UpdatedAt: StampTime(base), Status: "delivered", EventID: "e1",
	}); err != nil || !applied {
		t.Fatalf("first upsert: applied=%v err=%v", applied, err)
	}
	if applied, err := s.UpsertState(ctx, State{
		ProviderMessageID: id, UpdatedAt: StampTime(base.Add(500 * time.Millisecond)), Status: "failed", EventID: "e2",
	}); err != nil || !applied {
		t.Fatalf("fractional upsert must apply: applied=%v err=%v", applied, err)
	}
	if applied, err := s.UpsertState(ctx, State{
		ProviderMessageID: id, UpdatedAt: StampTime(base.Add(100 * time.Millisecond)), Status: "queued", EventID: "e3",
	}); err != nil || applied {
		t.Fatalf("older fractional upsert must be rejected: applied=%v err=%v", applied, err)
	}
}
