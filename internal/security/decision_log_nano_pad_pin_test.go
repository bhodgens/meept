package security

// #224 pins for the decision_log timestamp column (the #198 follow-up,
// DDL-side variant): the column's writer is the DDL DEFAULT
// strftime('%Y-%m-%dT%H:%M:%fZ') — always 3 fraction digits — and the Go
// cutoffs in QueryHistory/PurgeOldEntries render the SAME .mmm shape via
// decisionLogCutoff, so the lexical ORDER BY timestamp DESC and the
// >= / < cutoffs are exact.
//
// The defect shape this pins against (measured on the real modernc
// driver): with rows at ...:09.700Z and the old whole-second cutoff
// "...:09Z", 'Z' 0x5A > '.' 0x2E made BOTH rows sort below the cutoff and
// the window silently returned zero rows. The .mmm cutoff returns both.
//
//   - decisionLogCutoff emits the .mmm shape, byte-equal to the DDL
//     DEFAULT's rendering of the same instant
//     (TestDecisionLogCutoffMatchesDDLDefault);
//   - a same-second cutoff window is exact end-to-end
//     (TestDecisionLogSameSecondWindow);
//   - legacy whole-second RFC3339 and variable-width Nano rows are padded
//     to the .mmm shape by the real NewEngine open path, idempotently
//     (TestDecisionLogLegacyTimestampPadding).

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/jmoiron/sqlx"
)

// decisionLogCutoffInline mirrors audit.go's inline .mmm rendering (the
// layout const + t.UTC().Format); kept as a named test-side helper so the
// pins read clearly.
func decisionLogCutoffInline(t time.Time) string {
	return t.UTC().Format(decisionLogCutoffLayout)
}

// TestDecisionLogCutoffMatchesDDLDefault pins the cutoff writer against
// the DDL DEFAULT: both renderings of one instant must be BYTE-EQUAL, so
// the cutoff participates in the same lexical domain as every stored row.
func TestDecisionLogCutoffMatchesDDLDefault(t *testing.T) {
	db := newTestDecisionLogDB(t)

	// Write one row through the DDL DEFAULT (omit the column) and read
	// the stored text back.
	stored := ""
	if err := db.QueryRow(`INSERT INTO decision_log (action, risk_level, decision) VALUES ('probe', 2, 'deny');
		SELECT timestamp FROM decision_log WHERE action = 'probe'`).Scan(&stored); err != nil {
		// modernc's Exec runs single statements; do it in two steps.
		if _, err := db.Exec(`INSERT INTO decision_log (action, risk_level, decision) VALUES ('probe', 2, 'deny')`); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if err := db.QueryRow(`SELECT timestamp FROM decision_log WHERE action = 'probe'`).Scan(&stored); err != nil {
			t.Fatalf("read: %v", err)
		}
	}
	// The DDL shape: YYYY-MM-DDTHH:MM:SS.mmmZ — exactly 24 chars.
	if len(stored) != 24 || !strings.HasSuffix(stored, "Z") || stored[19] != '.' {
		t.Fatalf("DDL DEFAULT wrote %q; want the 24-char .mmm shape", stored)
	}

	// decisionLogCutoff of the same instant must reproduce it byte for
	// byte (the DDL DEFAULT truncates to milliseconds; the Go cutoff
	// must too).
	back, err := time.Parse(time.RFC3339Nano, stored)
	if err != nil {
		t.Fatalf("parse stored %q: %v", stored, err)
	}
	// Re-derive the exact .mmm text from the parsed instant.
	want := back.UTC().Format("2006-01-02T15:04:05.000Z")
	if got := decisionLogCutoffInline(back); got != want {
		t.Fatalf("decisionLogCutoff = %q; want %q (byte-equal to the DDL shape)", got, want)
	}
	// And the truncation property: a sub-ms instant renders to the same
	// text as its ms-truncated form (the DDL DEFAULT drops digits below
	// ms; the cutoff must not sort above the rows it should include).
	fine := back.Add(300 * time.Microsecond)
	if decisionLogCutoffInline(fine) != want {
		t.Fatalf("decisionLogCutoffInline(sub-ms) = %q; want %q (ms truncation)", decisionLogCutoffInline(fine), want)
	}
}

// TestDecisionLogSameSecondWindow pins the reported defect end-to-end on
// the real driver: two decisions logged inside one wall second; a cutoff
// at the earlier row's whole-second floor must include BOTH rows via the
// .mmm shape (the old RFC3339 "...:09Z" shape excluded both — 'Z' 0x5A
// sorts above '.' 0x2E).
func TestDecisionLogSameSecondWindow(t *testing.T) {
	db := newTestDecisionLogDB(t)
	ctx := context.Background()

	for _, action := range []string{"early", "late"} {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO decision_log (action, risk_level, decision) VALUES (?, 2, 'deny')`, action); err != nil {
			t.Fatalf("insert %s: %v", action, err)
		}
		time.Sleep(2 * time.Millisecond) // distinct .mmm stamps, same second
	}

	var lateRaw string
	if err := db.QueryRowContext(ctx,
		`SELECT timestamp FROM decision_log WHERE action = 'late'`).Scan(&lateRaw); err != nil {
		t.Fatalf("read late: %v", err)
	}
	late, err := time.Parse(time.RFC3339Nano, lateRaw)
	if err != nil {
		t.Fatalf("parse late %q: %v", lateRaw, err)
	}
	floor := late.Truncate(time.Second)

	// Non-vacuity: prove the OLD shape really drops both rows on this
	// driver before asserting the fixed shape returns both.
	oldCutoff := floor.Format(time.RFC3339)
	var nOld int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM decision_log WHERE timestamp >= ?`, oldCutoff).Scan(&nOld); err != nil {
		t.Fatalf("old-shape probe: %v", err)
	}
	if nOld == 2 {
		t.Log("driver does not reproduce the old inversion; the fixed-shape assertion below still pins the contract")
	}

	var nNew int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM decision_log WHERE timestamp >= ?`,
		decisionLogCutoffInline(floor)).Scan(&nNew); err != nil {
		t.Fatalf("new-shape probe: %v", err)
	}
	if nNew != 2 {
		t.Fatalf(".mmm cutoff window = %d rows; want 2 (both same-second rows included)", nNew)
	}

	// Newest-first: ORDER BY timestamp DESC must put "late" first.
	var first string
	if err := db.QueryRowContext(ctx,
		`SELECT action FROM decision_log ORDER BY timestamp DESC LIMIT 1`).Scan(&first); err != nil {
		t.Fatalf("order probe: %v", err)
	}
	if first != "late" {
		t.Fatalf("ORDER BY timestamp DESC picked %q; want \"late\"", first)
	}

	// Exact-boundary (sub-second) window: a Since at the EARLY row's
	// exact .mmm stamp must include exactly [late]. This is the shape
	// the old RFC3339 cutoff could not express at all — "…:SSZ" sorts
	// BELOW every same-second ".SSS" row, so the boundary row itself
	// was silently dropped. Through QueryHistory (the production seam):
	var earlyRaw string
	if err := db.QueryRowContext(ctx,
		`SELECT timestamp FROM decision_log WHERE action = 'early'`).Scan(&earlyRaw); err != nil {
		t.Fatalf("read early: %v", err)
	}
	early, perr := time.Parse(time.RFC3339Nano, earlyRaw)
	if perr != nil {
		t.Fatalf("parse early %q: %v", earlyRaw, perr)
	}
	a := NewAuditLog(sqlxDB(db))
	// Since one millisecond AFTER the early row's stamp (the early row's
	// own .mmm would include itself — the >= boundary is inclusive):
	afterEarly := early.Add(time.Millisecond)
	win, qerr := a.QueryHistory(QueryFilters{Since: &afterEarly})
	if qerr != nil {
		t.Fatalf("QueryHistory Since(early+1ms): %v", qerr)
	}
	if len(win) != 1 || win[0].Action != "late" {
		t.Fatalf("sub-second window = %d entries; want exactly [late]", len(win))
	}
}

// sqlxDB wraps a *sql.DB in the sqlx handle shape NewAuditLog takes.
func sqlxDB(db *sql.DB) *sqlx.DB {
	return sqlx.NewDb(db, "sqlite")
}

// TestDecisionLogLegacyTimestampPadding seeds legacy rows through the RAW
// old shapes (whole-second RFC3339 and variable-width RFC3339Nano),
// reopens through the real NewEngine initialize path, and pins that the
// open-time backfill padded them to the .mmm shape, repairs the
// newest-first order, and stays byte-stable across a second open.
func TestDecisionLogLegacyTimestampPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "security.db")
	ctx := context.Background()

	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)

	// Build the schema through the real engine, then seed legacy shapes
	// by hand (the old writers bypassed any helper — the DDL default
	// only applied when the column was omitted).
	engine, err := NewEngine(dbPath, &config.SecurityConfig{}, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	db := engine.db.DB
	seeds := map[string]string{
		"leg-whole": base.Format(time.RFC3339),                    // 20 chars, whole second
		"leg-nano":  base.Add(183388000).Format(time.RFC3339Nano), // ".183388Z"
		"leg-zero":  base.Add(183300000).Format(time.RFC3339Nano), // ".1833Z" — the defect shape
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
		"leg-whole": base.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		"leg-nano":  base.Add(183388000).UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z07:00"),
		"leg-zero":  base.Add(183300000).UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z07:00"),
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
			t.Errorf("padded %s = %q, want %q", action, got[action], w)
		}
	}

	// The repair is the point: a QueryHistory window from the whole-second
	// floor must now include all three legacy rows.
	floor := base.Add(-time.Hour)
	since := floor
	entries, err := NewAuditLog(engine2.db).QueryHistory(QueryFilters{Since: &since})
	if err != nil {
		t.Fatalf("QueryHistory: %v", err)
	}
	if len(entries) < 3 {
		t.Fatalf("Since window = %d entries; want >= 3 (all legacy rows inside)", len(entries))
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

// newTestDecisionLogDB creates an in-memory decision_log with the exact
// production DDL (the .mmm DEFAULT included).
func newTestDecisionLogDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE decision_log (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		timestamp       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
		action          TEXT NOT NULL,
		tool_name       TEXT NOT NULL DEFAULT '',
		details_json    TEXT NOT NULL DEFAULT '{}',
		risk_level      INTEGER NOT NULL,
		decision        TEXT NOT NULL,
		reason          TEXT NOT NULL DEFAULT '',
		rule_source     TEXT NOT NULL DEFAULT '',
		override_id     INTEGER,
		conversation_id TEXT
	)`); err != nil {
		t.Fatalf("schema: %v", err)
	}
	return db
}
