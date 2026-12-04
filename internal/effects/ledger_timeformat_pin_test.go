package effects

// D-01 ordering pins (bughunt 2026-12-04 scope D): effects_ledger.claimed_at
// is ordered LEXICALLY (ReconcilePending ORDER BY claimed_at ASC), so the
// variable-width RFC3339Nano writers made same-second claims reconcile out
// of chronological order ('Z' 0x5A sorts above any fraction digit).
//
// Red proof: with the fixed-width writer reverted to
// time.Now().UTC().Format(time.RFC3339Nano) AND the open-time padding
// backfill removed from NewSQLiteLedger, TestReconcilePending_MixedWidthOrdering
// fails (narrow-fraction row wins the ORDER BY over the earlier wide row);
// both halves must be reverted together — the padding backfill alone also
// greens the pin by rewriting the stored shapes, which is why the
// stored-shape pin (TestClaimStampFixedWidth) keeps the writer honest
// independently of the backfill.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mixedFractionStamps are one wall second split across the two legacy writer
// widths: 0.5s serialized NARROW (the RFC3339Nano writer trimmed the
// trailing zeros) and 0.55s serialized WIDE (fraction digits present). The
// legacy writer TRIMMED trailing zeros, so the same instant could be stored
// ".5Z" by one write and ".500000000Z" by another; at the first differing
// character the narrow shape's terminating 'Z' (0x5A) sorts above any
// fraction digit — unpadded, the narrow 0.5s row sorts AFTER the wide 0.55s
// row, so the lexical ORDER BY reconciles out of chronological order.
// Padded to the fixed width, the chronological order holds. These are
// exactly the mixed shapes the pre-fix writers could store.
var (
	mixedFractionNarrow = "2026-03-04T05:06:07.5Z"
	mixedFractionWide   = "2026-03-04T05:06:07.550000000Z"
)

// seedLegacyClaim inserts a claim row with a FORCED claimed_at value,
// bypassing the (now fixed-width) writer — this is the legacy-row simulator
// the ordering pin needs regardless of writer shape.
func seedLegacyClaim(t *testing.T, l *SQLiteLedger, key string, stamp string) {
	t.Helper()
	//nolint:gosec // table/col are compile-time store constants
	_, err := l.db.Exec(`
INSERT INTO effects_ledger (
    key, state, task_id, step_id, session_id, tool,
    provider_idempotent, claimed_at, payload,
    claimant_agent_id, claimant_session_id, claimant_set
) VALUES (?, 'claimed', 'task-ord', 'step-ord', 'sess-ord', 'probe',
          0, ?, NULL, 'agent-ord', 'sess-ord', 1)`, key, stamp)
	if err != nil {
		t.Fatalf("seed legacy claim %s: %v", key, err)
	}
}

// TestReconcilePending_MixedWidthOrdering pins the class-1 fix: a
// narrow-fraction row (0.5s) and a wide-fraction row (0.55s) from the SAME
// wall second must reconcile chronologically (0.5s before 0.55s), not
// lexically. Before the IsoTime writer + padding backfill landed, this pin
// FAILED: the unpadded narrow row sorted after the wide row.
func TestReconcilePending_MixedWidthOrdering(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "effects.db")
	l, err := NewSQLiteLedger(dbPath, testLogger())
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}

	// Seed the mixed-width corpus directly (a pre-fix database), then
	// reopen — the fixed-width reader's open-time padding is part of the
	// fix under test; a legacy database upgraded by the new code goes
	// through exactly this path.
	seedLegacyClaim(t, l, "probe.wide", mixedFractionWide)
	seedLegacyClaim(t, l, "probe.narrow", mixedFractionNarrow)
	if err := l.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	l2, err := NewSQLiteLedger(dbPath, testLogger())
	if err != nil {
		t.Fatalf("reopen ledger: %v", err)
	}
	defer l2.Close()

	pending, err := l2.ReconcilePending(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("reconcile returned %d rows, want 2", len(pending))
	}
	if pending[0].Key != "probe.narrow" || pending[1].Key != "probe.wide" {
		t.Fatalf("ordering inverted: got [%s, %s], want [probe.narrow (0.5s), probe.wide (0.55s)]",
			pending[0].Key, pending[1].Key)
	}
}

// TestClaimStampFixedWidth proves the WRITER (not just the backfill) emits
// the fixed 30-char IsoTime shape: a fresh claim's stored claimed_at must
// be padded to 9 fraction digits. Disabling the fixed-width writer (back to
// raw RFC3339Nano) makes this pin fail on most wall-clock samples — and
// makes the ordering pin above fail on the mixed-width corpus it simulates.
func TestClaimStampFixedWidth(t *testing.T) {
	l, err := NewSQLiteLedger(filepath.Join(t.TempDir(), "effects.db"), testLogger())
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()

	key := EffectKey("backup.stamp_probe", "sess-stamp", "step-stamp")
	if _, _, err := l.Claim(context.Background(), key, EffectMeta{
		Tool: "backup.stamp_probe", SessionID: "sess-stamp",
	}, testWho()); err != nil {
		t.Fatalf("claim: %v", err)
	}

	var stored string
	if err := l.db.QueryRow(`SELECT claimed_at FROM effects_ledger WHERE key = ?`, key).
		Scan(&stored); err != nil {
		t.Fatalf("read claimed_at: %v", err)
	}
	if len(stored) != 30 {
		t.Fatalf("fresh claim stored claimed_at %q (%d chars), want the fixed 30-char IsoTime shape", stored, len(stored))
	}
	if !strings.HasSuffix(stored, "Z") || stored[19] != '.' {
		t.Fatalf("fresh claim stored claimed_at %q, want 9 fraction digits + Z", stored)
	}
	if _, err := time.Parse(time.RFC3339Nano, stored); err != nil {
		t.Fatalf("stored claimed_at %q must stay RFC3339Nano-parseable for tolerant readers: %v", stored, err)
	}
}

// TestNewSQLiteLedgerPadsLegacyRows pins the open-time backfill semantics:
// legacy variable-width and whole-second rows are padded to 30 chars
// preserving the instant, and an already-padded row is untouched.
func TestNewSQLiteLedgerPadsLegacyRows(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "effects.db")

	l, err := NewSQLiteLedger(dbPath, testLogger())
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	// Seed legacy shapes directly (simulating a pre-fix database), then
	// reopen — the padding runs at open.
	seedLegacyClaim(t, l, "probe.legacy.nano", "2026-03-04T05:06:07.5Z")
	seedLegacyClaim(t, l, "probe.legacy.sec", "2026-03-04T05:06:07Z")
	//nolint:gosec // compile-time constants
	if _, err := l.db.Exec(`
INSERT INTO effects_ledger (
    key, state, claimed_at, executed_at, completed_at,
    claimant_agent_id, claimant_session_id, claimant_set
) VALUES ('probe.already.padded', 'completed', '2026-03-04T05:06:07.123456789Z',
          '2026-03-04T05:06:08.123456789Z', '2026-03-04T05:06:09.123456789Z',
          'agent-ord', 'sess-ord', 1)`); err != nil {
		t.Fatalf("seed padded row: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	l2, err := NewSQLiteLedger(dbPath, testLogger())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer l2.Close()

	for _, tc := range []struct{ key, want string }{
		{"probe.legacy.nano", "2026-03-04T05:06:07.500000000Z"},
		{"probe.legacy.sec", "2026-03-04T05:06:07.000000000Z"},
		{"probe.already.padded", "2026-03-04T05:06:07.123456789Z"},
	} {
		var got string
		if err := l2.db.QueryRow(`SELECT claimed_at FROM effects_ledger WHERE key = ?`, tc.key).
			Scan(&got); err != nil {
			t.Fatalf("read %s: %v", tc.key, err)
		}
		if got != tc.want {
			t.Errorf("claimed_at(%s) = %q, want %q (idempotent padding preserves the instant)", tc.key, got, tc.want)
		}
	}
}

// TestParseEffectStampBothShapes pins reader tolerance: both the padded
// fixed-width shape and every legacy variable-width shape parse, and parse
// to the same instant.
func TestParseEffectStampBothShapes(t *testing.T) {
	want := time.Date(2026, 3, 4, 5, 6, 7, int(500*time.Millisecond), time.UTC)
	for _, shape := range []string{
		"2026-03-04T05:06:07.5Z",         // legacy trimmed Nano
		"2026-03-04T05:06:07.500Z",       // legacy 3-digit
		"2026-03-04T05:06:07.500000000Z", // fixed-width IsoTime
	} {
		got, err := parseEffectStamp(shape)
		if err != nil {
			t.Errorf("parseEffectStamp(%q): %v", shape, err)
			continue
		}
		if !got.Equal(want) {
			t.Errorf("parseEffectStamp(%q) = %v, want %v", shape, got, want)
		}
	}
	if _, err := parseEffectStamp("not-a-timestamp"); err == nil {
		t.Error("parseEffectStamp(malformed) must error")
	}
}
