package metrics

// Branch 01 test gate (00T-timestamp-name-tests.md), row F5 / leaf 02:
// metrics event/metric stamps use the canonical UTC RFC3339 seconds form
// (GC1: task/plan/queue/metrics event stamps -> RFC3339 seconds UTC) and
// retention compares classify rows chronologically (parse-consistent) across
// mixed timestamp layouts.
//
// RED intent:
//   - TestGateTimeMetricsLiveLayout fails today because metrics_live rows
//     are written in the space-separated SQLite DATETIME layout
//     ("2006-01-02 15:04:05") and events likewise, instead of RFC3339 UTC.
//   - TestGateTimeMetricsRetentionCompare fails today because retention
//     deletes compare TEXT lexically against datetime('now', '-N days'):
//     an expired RFC3339 row on the cutoff's calendar day ("...T..." > "... ...")
//     survives the purge.
//   - TestGateTimeMetricsLiveRetentionCompare fails for the same reason on
//     the 24h metrics_live purge.

import (
	"path/filepath"
	"testing"
	"time"
)

func newGateTimeMetricsStore(t *testing.T, retentionDays int) *Store {
	t.Helper()
	store, err := NewStore(&StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics_gate.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
		RetentionDays: retentionDays,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return store
}

func gateAssertRFC3339UTCSeconds(t *testing.T, name, got string, before, after time.Time) {
	t.Helper()
	if len(got) != 20 || got[10] != 'T' || got[19] != 'Z' {
		t.Errorf("%s = %q (%d chars), want 20-char RFC3339 seconds UTC (YYYY-MM-DDTHH:MM:SSZ)", name, got, len(got))
		return
	}
	parsed, err := time.Parse(time.RFC3339, got)
	if err != nil {
		t.Errorf("%s = %q not RFC3339-parseable: %v", name, got, err)
		return
	}
	if parsed.UTC().Format(time.RFC3339) != got {
		t.Errorf("%s = %q, want canonical %q", name, got, parsed.UTC().Format(time.RFC3339))
	}
	if parsed.Before(before.Add(-2*time.Second)) || parsed.After(after.Add(2*time.Second)) {
		t.Errorf("%s = %v, want within [%v, %v] (current write)", name, parsed, before, after)
	}
}

// TestGateTimeMetricsLiveLayout pins that both metrics write surfaces emit
// the canonical RFC3339 seconds UTC layout: metrics_live (flush) and events
// (RecordEvent).
func TestGateTimeMetricsLiveLayout(t *testing.T) {
	store := newGateTimeMetricsStore(t, 0)
	before := time.Now().UTC()

	store.Record("gate.metric", 1.0, map[string]string{"k": "v"})
	store.RecordEvent("gate.event", "info", "gate layout", nil)
	after := time.Now().UTC()

	var liveTS string
	// CAST(... AS TEXT): a DATETIME-declared column is decoded by the
	// modernc driver into time.Time and re-formatted when scanned into a
	// string; CAST pins the assertion to the RAW stored layout.
	if err := store.db.QueryRow(
		`SELECT CAST(timestamp AS TEXT) FROM metrics_live WHERE metric_name = 'gate.metric' ORDER BY id DESC LIMIT 1`,
	).Scan(&liveTS); err != nil {
		t.Fatalf("read metrics_live.timestamp: %v", err)
	}
	gateAssertRFC3339UTCSeconds(t, "metrics_live.timestamp", liveTS, before, after)

	var eventTS string
	if err := store.db.QueryRow(
		`SELECT CAST(timestamp AS TEXT) FROM events WHERE event_type = 'gate.event' ORDER BY id DESC LIMIT 1`,
	).Scan(&eventTS); err != nil {
		t.Fatalf("read events.timestamp: %v", err)
	}
	gateAssertRFC3339UTCSeconds(t, "events.timestamp", eventTS, before, after)
}

// TestGateTimeMetricsRetentionCompare pins that the 30-day audit-table
// retention purge classifies mixed-layout rows by parsed instant: an expired
// RFC3339 row on the cutoff's calendar day must be deleted, a fresh
// sub-second RFC3339 row and a fresh legacy space-layout row must survive,
// and a legacy space-layout expired row must be deleted.
func TestGateTimeMetricsRetentionCompare(t *testing.T) {
	store := newGateTimeMetricsStore(t, 30)
	now := time.Now().UTC()

	cutoffDay := now.AddDate(0, 0, -30).Format("2006-01-02")
	// Expired: earlier today on the cutoff's calendar day. Lexical compare
	// against the space-format cutoff misclassifies this as still-fresh
	// because 'T' (0x54) > ' ' (0x20).
	expiredSameDay := cutoffDay + "T00:00:00Z"
	freshSubSecond := now.Add(-time.Hour).Truncate(time.Second).Add(123456789 * time.Nanosecond).Format(time.RFC3339Nano)
	freshLegacySpace := now.Add(-2 * time.Hour).UTC().Format("2006-01-02 15:04:05")
	expiredLegacySpace := now.AddDate(0, 0, -40).UTC().Format("2006-01-02 15:04:05")

	fixtures := []struct {
		marker string
		ts     string
	}{
		{"expired-same-day", expiredSameDay},
		{"fresh-subsecond", freshSubSecond},
		{"fresh-legacy-space", freshLegacySpace},
		{"expired-legacy-space", expiredLegacySpace},
	}
	for _, f := range fixtures {
		if _, err := store.db.Exec(
			`INSERT INTO events (timestamp, event_type, severity, message) VALUES (?, 'gate-retention', 'info', ?)`,
			f.ts, f.marker,
		); err != nil {
			t.Fatalf("insert event %s: %v", f.marker, err)
		}
	}

	store.RunMaintenanceSweepForTest()

	rows, err := store.db.Query(`SELECT message FROM events WHERE event_type = 'gate-retention'`)
	if err != nil {
		t.Fatalf("read events after sweep: %v", err)
	}
	defer rows.Close()
	remaining := map[string]bool{}
	for rows.Next() {
		var msg string
		if err := rows.Scan(&msg); err != nil {
			t.Fatalf("scan event: %v", err)
		}
		remaining[msg] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	wantKept := map[string]bool{"fresh-subsecond": true, "fresh-legacy-space": true}
	for _, f := range fixtures {
		_, kept := remaining[f.marker]
		want := wantKept[f.marker]
		if kept != want {
			t.Errorf("event %s (ts=%q) retained=%v after retention sweep, want %v", f.marker, f.ts, kept, want)
		}
	}
}

// TestGateTimeMetricsLiveRetentionCompare pins the 24h metrics_live purge:
// an expired RFC3339 row on the cutoff's calendar day must be deleted, and a
// fresh sub-second RFC3339 row must survive.
func TestGateTimeMetricsLiveRetentionCompare(t *testing.T) {
	store := newGateTimeMetricsStore(t, 0)
	now := time.Now().UTC()

	cutoffDay := now.AddDate(0, 0, -1).Format("2006-01-02")
	expiredSameDay := cutoffDay + "T00:00:00Z"
	freshSubSecond := now.Add(-time.Hour).Truncate(time.Second).Add(250 * time.Millisecond).Format(time.RFC3339Nano)

	if _, err := store.db.Exec(
		`INSERT INTO metrics_live (timestamp, metric_name, value) VALUES
			(?, 'gate.live.expired', 1),
			(?, 'gate.live.fresh', 2)`,
		expiredSameDay, freshSubSecond,
	); err != nil {
		t.Fatalf("insert metrics_live rows: %v", err)
	}

	store.RunMaintenanceSweepForTest()

	for _, tc := range []struct {
		name string
		want int
	}{
		{"gate.live.expired", 0},
		{"gate.live.fresh", 1},
	} {
		var n int
		if err := store.db.QueryRow(`SELECT COUNT(*) FROM metrics_live WHERE metric_name = ?`, tc.name).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", tc.name, err)
		}
		if n != tc.want {
			t.Errorf("metrics_live rows for %s after sweep = %d, want %d", tc.name, n, tc.want)
		}
	}
}
