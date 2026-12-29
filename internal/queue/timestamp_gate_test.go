package queue

// Branch 01 test gate (00T-timestamp-name-tests.md), row F5 / leaf 02:
// cross-store timestamp comparisons must be chronological (parse-based)
// across mixed precisions/representations, never lexical string compares.
//
// RED intent:
//   - TestGateTimeQueueClaimChronological fails today because
//     ClaimNextForAgent / ClaimNextByID compare due_at / next_retry_at with
//     a lexically-compared RFC3339 `now` string: a future offset-bearing
//     (and same-second sub-second) timestamp sorts <= now and is claimed
//     early.
//   - TestGateTimeQueueReclaimChronological pins the parse-based reclaim
//     contract on ResetStaleClaimsAtStartup across mixed vocabularies.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

func gateInsertPendingJob(t *testing.T, store *Store, id string) {
	t.Helper()
	if err := store.Insert(&Job{
		ID: id, Type: JobTypeOneOff, State: StatePending, Priority: PriorityNormal,
	}); err != nil {
		t.Fatalf("insert job %s: %v", id, err)
	}
}

// TestGateTimeQueueClaimChronological pins that the claim predicate uses
// chronological compare across mixed timestamp representations: a pending
// job whose next_retry_at / due_at is in the FUTURE must not be claimable.
func TestGateTimeQueueClaimChronological(t *testing.T) {
	t.Run("next_retry_at_offset_bearing_future", func(t *testing.T) {
		store := newTestStore(t, "")
		gateInsertPendingJob(t, store, "gate-retry-offset")

		// 30 minutes in the future, written in UTC-5: the wall-clock string
		// is 5 hours EARLIER than the UTC instant, so a lexical compare
		// against a UTC `now` string classifies it as already due.
		future := time.Now().UTC().Add(30 * time.Minute).In(time.FixedZone("gate-minus5", -5*3600))
		if _, err := store.db.Exec(
			`UPDATE jobs SET next_retry_at = ? WHERE id = ?`,
			future.Format(time.RFC3339), "gate-retry-offset",
		); err != nil {
			t.Fatalf("seed next_retry_at: %v", err)
		}

		if _, err := store.ClaimNext("worker-gate", nil); !errors.Is(err, ErrNoJobAvailable) {
			t.Fatalf("future offset-bearing next_retry_at claimed early (lexical string compare): err=%v", err)
		}
	})

	t.Run("due_at_offset_bearing_future", func(t *testing.T) {
		store := newTestStore(t, "")
		future := time.Now().UTC().Add(30 * time.Minute).In(time.FixedZone("gate-minus5", -5*3600))
		if err := store.Insert(&Job{
			ID: "gate-due-offset", Type: JobTypeOneOff, State: StatePending,
			Priority: PriorityNormal, DueAt: &future,
		}); err != nil {
			t.Fatalf("insert job: %v", err)
		}

		if _, err := store.ClaimNext("worker-gate", nil); !errors.Is(err, ErrNoJobAvailable) {
			t.Fatalf("future offset-bearing due_at claimed early (lexical string compare): err=%v", err)
		}
	})

	t.Run("next_retry_at_subsecond_future", func(t *testing.T) {
		store := newTestStore(t, "")
		gateInsertPendingJob(t, store, "gate-retry-subsec")

		// Sub-second future written in UTC-5: the wall-clock string is hours
		// earlier than the UTC instant AND carries a fractional second, so
		// both a second-precision lexical compare and a sub-second one
		// classify it as already due.
		future := time.Now().UTC().Add(30 * time.Minute).In(time.FixedZone("gate-minus5", -5*3600)).
			Add(123456789 * time.Nanosecond)
		if _, err := store.db.Exec(
			`UPDATE jobs SET next_retry_at = ? WHERE id = ?`,
			future.Format(time.RFC3339Nano), "gate-retry-subsec",
		); err != nil {
			t.Fatalf("seed next_retry_at: %v", err)
		}

		if _, err := store.ClaimNext("worker-gate", nil); !errors.Is(err, ErrNoJobAvailable) {
			t.Fatalf("future sub-second next_retry_at claimed early (lexical string compare): err=%v", err)
		}
	})
}

// TestGateTimeQueueReclaimChronological pins parse-based reclaim ordering on
// ResetStaleClaimsAtStartup: with an explicit cutoff, sub-second fixed-width
// stamps, legacy second-precision stamps, and offset-bearing stamps must be
// classified by their parsed instant (stale strictly before cutoff).
func TestGateTimeQueueReclaimChronological(t *testing.T) {
	store := newTestStore(t, "")
	seed := func(id, updatedAt string) {
		t.Helper()
		gateInsertPendingJob(t, store, id)
		if _, err := store.db.Exec(
			`UPDATE jobs SET state = 'claimed', claimed_by = 'w', updated_at = ? WHERE id = ?`,
			updatedAt, id,
		); err != nil {
			t.Fatalf("seed claimed %s: %v", id, err)
		}
	}

	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	staleFrac := migrate.IsoTime(cutoff.Add(-500 * time.Millisecond))
	staleLegacy := cutoff.Add(-2 * time.Second).Format(time.RFC3339)
	// Instant is 1h AFTER cutoff, but the UTC-5 wall-clock string sorts
	// before the UTC cutoff — parse-based compare must keep it.
	freshOffset := cutoff.Add(1 * time.Hour).In(time.FixedZone("gate-minus5", -5*3600)).Format(time.RFC3339)
	freshFrac := migrate.IsoTime(cutoff.Add(500 * time.Millisecond))

	seed("stale-frac", staleFrac)
	seed("stale-legacy", staleLegacy)
	seed("fresh-offset", freshOffset)
	seed("fresh-frac", freshFrac)

	reset, err := store.ResetStaleClaimsAtStartup(context.Background(), cutoff)
	if err != nil {
		t.Fatalf("ResetStaleClaimsAtStartup: %v", err)
	}
	if reset != 2 {
		t.Errorf("ResetStaleClaimsAtStartup reset %d jobs, want 2", reset)
	}

	wantState := map[string]JobState{
		"stale-frac":   StatePending,
		"stale-legacy": StatePending,
		"fresh-offset": StateClaimed,
		"fresh-frac":   StateClaimed,
	}
	for id, want := range wantState {
		job, err := store.GetByID(id)
		if err != nil {
			t.Fatalf("GetByID(%s): %v", id, err)
		}
		if job.State != want {
			t.Errorf("job %s state = %q, want %q", id, job.State, want)
		}
	}
}
