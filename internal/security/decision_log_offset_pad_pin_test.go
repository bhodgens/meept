package security

// D-05 pins (bughunt 2026-12-04 scope D): the decision_log pad predicate
// claimed only Z-suffixed legacy rows; offset-bearing rows (e.g. the
// pre-e8f9c7453 PurgeOldEntries writer that formatted time.Now() without
// .UTC()) were silently skipped — never padded, and their local-time
// digits mis-window against every Z-shaped cutoff by the full offset (a
// 17:00Z instant stored as "10:00:00-07:00" sorts below a
// "17:00:00.000Z" cutoff and drops out of QueryHistory Since windows).
//
// The predicate now claims offset rows and the pad REWRITES them to UTC
// (SQLite strftime 'utc' = true instant conversion) + the same .mmm pad,
// so the whole table lands on the single UTC .mmm vocabulary the DDL
// DEFAULT writer and the cutoffs render. Idempotency preserved: converted
// rows are Z-suffixed .mmm and never match again.
//
// Red proof: reverting the pad WHERE/CASE to the pre-D-05 shape fails
// TestDecisionLogOffsetRowsPaddedAndWindowed (the offset row stays
// unpadded and drops out of the window).

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// TestDecisionLogOffsetRowsPaddedAndWindowed seeds offset-bearing legacy
// rows (the pre-e8f9c7453 PurgeOldEntries shape), reopens through the real
// NewEngine initialize path, and pins that the pad rewrote them to their
// true UTC instants in the .mmm shape — so a Since cutoff at 17:00Z now
// includes the row whose local digits read 10:00:00-07:00.
func TestDecisionLogOffsetRowsPaddedAndWindowed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "security.db")
	ctx := context.Background()

	// Build the schema through the real engine, then seed the legacy
	// offset shapes by hand.
	engine, err := NewEngine(dbPath, &config.SecurityConfig{}, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	db := engine.db.DB
	seeds := map[string]string{
		"leg-offset-neg":  "2026-06-01T10:00:00-07:00",   // = 17:00:00Z
		"leg-offset-pos":  "2026-06-01T14:30:00+05:30",   // = 09:00:00Z
		"leg-offset-frac": "2026-06-01T10:00:00.5-07:00", // = 17:00:00.5Z
	}
	for action, stamp := range seeds {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO decision_log (timestamp, action, risk_level, decision) VALUES (?, ?, 2, 'deny')`, stamp, action); err != nil {
			t.Fatalf("seed %s: %v", action, err)
		}
	}
	engine.Close()

	// Reopen: initialize() runs the padding backfill.
	engine2, err := NewEngine(dbPath, &config.SecurityConfig{}, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer engine2.Close()
	db2 := engine2.db.DB

	want := map[string]string{
		"leg-offset-neg":  "2026-06-01T17:00:00.000Z",
		"leg-offset-pos":  "2026-06-01T09:00:00.000Z",
		"leg-offset-frac": "2026-06-01T17:00:00.500Z",
	}
	rows, err := db2.QueryContext(ctx,
		`SELECT action, timestamp FROM decision_log WHERE action LIKE 'leg-%' ORDER BY action`)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var action, ts string
		if err := rows.Scan(&action, &ts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[action] = ts
	}
	rows.Close()
	for action, w := range want {
		if got[action] != w {
			t.Errorf("padded %s = %q, want %q (UTC-converted .mmm)", action, got[action], w)
		}
	}

	// The repair is the point: a Since cutoff at the -07:00 row's true
	// instant (17:00Z) must now include it — pre-fix the row's local
	// digits sorted BELOW the cutoff and it dropped out of the window.
	since := time.Date(2026, 6, 1, 17, 0, 0, 0, time.UTC)
	entries, err := NewAuditLog(engine2.db).QueryHistory(QueryFilters{Since: &since})
	if err != nil {
		t.Fatalf("QueryHistory: %v", err)
	}
	foundNeg, foundFrac := false, false
	for _, e := range entries {
		if e.Action == "leg-offset-neg" {
			foundNeg = true
		}
		if e.Action == "leg-offset-frac" {
			foundFrac = true
		}
	}
	if !foundNeg || !foundFrac {
		t.Fatalf("Since window missed the offset rows (neg=%v frac=%v); entries=%d — they still mis-window",
			foundNeg, foundFrac, len(entries))
	}

	// Idempotence: reopen again — nothing changes.
	engine2.Close()
	engine3, err := NewEngine(dbPath, &config.SecurityConfig{}, nil)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer engine3.Close()
	rows2, err := engine3.db.DB.QueryContext(ctx,
		`SELECT action, timestamp FROM decision_log WHERE action LIKE 'leg-%' ORDER BY action`)
	if err != nil {
		t.Fatalf("recheck read: %v", err)
	}
	defer rows2.Close()
	for rows2.Next() {
		var action, ts string
		if err := rows2.Scan(&action, &ts); err != nil {
			t.Fatalf("recheck scan: %v", err)
		}
		if ts != got[action] {
			t.Fatalf("second Open changed %s: %q -> %q (padding not idempotent)", action, got[action], ts)
		}
	}
}

// TestDecisionLogPadLeavesMalformed pins the guard rails: malformed and
// non-T shapes stay untouched (the GLOB offset arm must not claim
// arbitrary text), and already-canonical DDL rows never match.
func TestDecisionLogPadLeavesMalformed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "security.db")
	ctx := context.Background()

	engine, err := NewEngine(dbPath, &config.SecurityConfig{}, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	malformed := []string{"not-a-timestamp", "2026-06-01 05:06:07-07:00", "2026-06-01T05:06:07.000Z"}
	for i, ts := range malformed {
		if _, err := engine.db.DB.ExecContext(ctx,
			`INSERT INTO decision_log (timestamp, action, risk_level, decision) VALUES (?, ?, 2, 'deny')`, ts, "mal"+string(rune('a'+i))); err != nil {
			t.Fatalf("seed %q: %v", ts, err)
		}
	}
	engine.Close()

	engine2, err := NewEngine(dbPath, &config.SecurityConfig{}, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer engine2.Close()
	for _, ts := range malformed {
		var n int
		if err := engine2.db.DB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM decision_log WHERE timestamp = ?`, ts).Scan(&n); err != nil {
			t.Fatalf("count %q: %v", ts, err)
		}
		if n != 1 {
			t.Fatalf("timestamp %q was rewritten; malformed/canonical rows must stay untouched", ts)
		}
	}
}
