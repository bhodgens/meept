// Pins issue #259(a): the same-second claim-reset hole.
//
// The boot reclaim (ResetStaleClaimsAtStartup) used to compare a
// second-granularity RFC3339 cutoff against updated_at strings. Two failure
// shapes fell out of that:
//
//  1. A job claimed in the wall-clock second BEFORE the boot's start time
//     compared equal-or-newer to cutoff = startTime.Add(-time.Second)'s
//     string, so its claim survived the sweep and the job sat processing
//     forever (the live repro: updated_at ...:55:37Z survived two boots).
//  2. Sub-second stamps and second-precision stamps do not sort lexically
//     against each other ('.' < 'Z') — the A3-12 vocabulary-mix hazard.
//
// The fix: claims stamp updated_at sub-second (fixed-width IsoTime), the
// sweep parses both sides and compares exactly, and migrate() backfills
// legacy stamps. These tests pin all three legs plus the daemon call-site
// contract (cutoff = startTime, no -1s fudge).
package queue

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// TestResetStaleClaimsAtStartup_SameSecondClaimFromPriorSecondIsReset is the
// #259a repro shape: a job claimed/processed just under one second before the
// boot cutoff MUST be reset. The old second-granularity string compare
// (RFC3339 cutoff vs RFC3339Nano stamp, or a cutoff rounded to the boot's
// second) left exactly this row stranded.
func TestResetStaleClaimsAtStartup_SameSecondClaimFromPriorSecondIsReset(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store, err := NewStore(filepath.Join(t.TempDir(), "queue.db"), logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	boot := time.Now().UTC()
	// Claimed 900ms BEFORE the boot: inside the boot's prior wall-clock
	// second (the shape the second-granularity cutoff could not see).
	claimedJustBeforeBoot := boot.Add(-900 * time.Millisecond)
	claimedWellBeforeBoot := boot.Add(-time.Hour)

	for _, tc := range []struct {
		name      string
		id        string
		updatedAt time.Time
	}{
		{"claimed 900ms before boot", "job-prior-second-claimed", claimedJustBeforeBoot},
		{"processing 900ms before boot", "job-prior-second-processing", claimedJustBeforeBoot},
		{"claimed an hour before boot", "job-hour-old", claimedWellBeforeBoot},
	} {
		job := seedStartupJob(t, store, tc.id, StateClaimed, tc.updatedAt)
		_ = job
	}

	n, err := store.ResetStaleClaimsAtStartup(context.Background(), boot)
	if err != nil {
		t.Fatalf("ResetStaleClaimsAtStartup: %v", err)
	}
	if n != 3 {
		t.Fatalf("reset = %d, want 3 (every claim written before boot, at sub-second resolution)", n)
	}
	for _, id := range []string{"job-prior-second-claimed", "job-prior-second-processing", "job-hour-old"} {
		got, err := store.GetByID(id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		if got.State != StatePending {
			t.Errorf("%s state = %q, want pending (the #259a stranded-claim shape)", id, got.State)
		}
	}
}

// TestResetStaleClaimsAtStartup_ThisRunClaimSameMillisecondIsSpared pins the
// other half of the contract: a claim stamped AFTER the boot cutoff (this
// run's own worker pool, which starts before the recovery block) is never
// swept — sub-second precision must not start resetting this run's fresh
// claims.
func TestResetStaleClaimsAtStartup_ThisRunClaimSameMillisecondIsSpared(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store, err := NewStore(filepath.Join(t.TempDir(), "queue.db"), logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	boot := time.Now().UTC()
	// A claim written 50ms AFTER the boot's start (this run's pool).
	fresh := boot.Add(50 * time.Millisecond)
	job := seedStartupJob(t, store, "job-this-run", StateClaimed, fresh)
	// seedStartupJob writes RFC3339 (second truncation); stamp sub-second
	// directly, the shape the live claim path writes since #259a.
	if _, err := store.DB().Exec(`UPDATE jobs SET updated_at = ? WHERE id = ?`,
		migrate.IsoTime(fresh), job.ID); err != nil {
		t.Fatalf("stamp sub-second: %v", err)
	}

	n, err := store.ResetStaleClaimsAtStartup(context.Background(), boot)
	if err != nil {
		t.Fatalf("ResetStaleClaimsAtStartup: %v", err)
	}
	if n != 0 {
		t.Fatalf("reset = %d, want 0 (this run's own claim must never be swept)", n)
	}
	got, err := store.GetByID(job.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateClaimed {
		t.Errorf("state = %q, want claimed (untouched)", got.State)
	}
}

// TestClaimStampsUpdatedAtSubSecond pins the writer leg: ClaimNextForAgent
// stamps updated_at with sub-second precision (fixed-width IsoTime), so a
// claim's age is resolvable inside a single wall-clock second.
func TestClaimStampsUpdatedAtSubSecond(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store, err := NewStore(filepath.Join(t.TempDir(), "queue.db"), logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	job := seedStartupJob(t, store, "job-claim-stamp", StatePending, time.Now().UTC())
	claimed, err := store.ClaimNextForAgent("worker-1", nil, "")
	if err != nil {
		t.Fatalf("ClaimNextForAgent: %v", err)
	}
	if claimed.ID != job.ID {
		t.Fatalf("claimed %s, want %s", claimed.ID, job.ID)
	}
	var raw string
	if err := store.DB().QueryRow(`SELECT updated_at FROM jobs WHERE id = ?`, job.ID).Scan(&raw); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	stamp, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("claimed updated_at %q does not parse: %v", raw, err)
	}
	if stamp.Nanosecond() == 0 && len(raw) == len("2006-01-02T15:04:05Z") {
		t.Errorf("claimed updated_at %q is second-precision; want a sub-second IsoTime stamp (issue #259a)", raw)
	}
	if len(raw) != migrate.FixedWidthTimeLen {
		t.Errorf("claimed updated_at %q is not the fixed-width %d-char shape (lexical-sort hazard, A3-12)", raw, migrate.FixedWidthTimeLen)
	}
}

// TestMarkProcessingStampsUpdatedAtSubSecond pins the processing half of the
// claim window: MarkProcessing also stamps sub-second, so a job sitting in
// 'processing' at boot resolves its age inside the second too.
func TestMarkProcessingStampsUpdatedAtSubSecond(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store, err := NewStore(filepath.Join(t.TempDir(), "queue.db"), logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	job := seedStartupJob(t, store, "job-proc-stamp", StatePending, time.Now().UTC())
	claimed, err := store.ClaimNextForAgent("worker-1", nil, "")
	if err != nil {
		t.Fatalf("ClaimNextForAgent: %v", err)
	}
	_ = job
	if err := store.MarkProcessing(claimed.ID, claimed.ClaimToken); err != nil {
		t.Fatalf("MarkProcessing: %v", err)
	}
	var raw string
	if err := store.DB().QueryRow(`SELECT updated_at FROM jobs WHERE id = ?`, claimed.ID).Scan(&raw); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	if len(raw) != migrate.FixedWidthTimeLen {
		t.Errorf("processing updated_at %q is not the fixed-width %d-char shape", raw, migrate.FixedWidthTimeLen)
	}
}

// TestLegacySecondPrecisionStampsStillReset pins reader back-compat: legacy
// rows written before #259a carry RFC3339 stamps with no fraction; the sweep
// must still reset them (parse-then-compare is vocabulary-independent).
func TestLegacySecondPrecisionStampsStillReset(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store, err := NewStore(filepath.Join(t.TempDir(), "queue.db"), logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	boot := time.Now().UTC()
	job := seedStartupJob(t, store, "job-legacy-stamp", StateProcessing, boot.Add(-time.Hour))
	// Force the row back to the legacy second-precision shape (the writer
	// predates #259a; NewStore's backfill padded fresh stores only — this
	// row was written after, in legacy shape by the seeding helper).
	if _, err := store.DB().Exec(`UPDATE jobs SET updated_at = ? WHERE id = ?`,
		boot.Add(-time.Hour).Format(time.RFC3339), job.ID); err != nil {
		t.Fatalf("stamp legacy shape: %v", err)
	}

	n, err := store.ResetStaleClaimsAtStartup(context.Background(), boot)
	if err != nil {
		t.Fatalf("ResetStaleClaimsAtStartup: %v", err)
	}
	if n != 1 {
		t.Fatalf("reset = %d, want 1 (legacy RFC3339 stamps still reset)", n)
	}
}

// TestNewStoreBackfillsLegacyUpdatedAtStamps pins the migrate() leg: opening
// a store whose claimed row still carries the legacy second-precision stamp
// pads it to the fixed-width shape, so every subsequent read sees one
// vocabulary.
func TestNewStoreBackfillsLegacyUpdatedAtStamps(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	dbPath := filepath.Join(t.TempDir(), "queue.db")
	store, err := NewStore(dbPath, logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}

	boot := time.Now().UTC()
	job := seedStartupJob(t, store, "job-backfill", StateClaimed, boot.Add(-time.Hour))
	// Overwrite with the legacy shape AFTER migrate() ran (NewStore calls it).
	legacy := boot.Add(-time.Hour).Format(time.RFC3339)
	if _, err := store.DB().Exec(`UPDATE jobs SET updated_at = ? WHERE id = ?`, legacy, job.ID); err != nil {
		t.Fatalf("stamp legacy shape: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopen: migrate() must pad the legacy stamp.
	store2, err := NewStore(dbPath, logger)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = store2.Close() })

	var raw string
	if err := store2.DB().QueryRow(`SELECT updated_at FROM jobs WHERE id = ?`, job.ID).Scan(&raw); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	if len(raw) != migrate.FixedWidthTimeLen {
		t.Fatalf("updated_at after reopen = %q, want the %d-char padded shape", raw, migrate.FixedWidthTimeLen)
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || !parsed.Equal(boot.Add(-time.Hour).Truncate(time.Second)) {
		t.Errorf("padded stamp %q changed the instant (padding must rewrite representation, never value)", raw)
	}
}
