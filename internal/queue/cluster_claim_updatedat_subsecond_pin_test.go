package queue

// Issue #259a (bughunt B-2): the clustered claim path must stamp updated_at
// SUB-SECOND, same contract as ClaimNextForAgent (see
// TestClaimStampsUpdatedAtSubSecond in startup_reclaim_259a_test.go).
//
// ClaimNextClustered used to stamp updated_at with second-precision
// time.RFC3339, which truncates down to the wall-second. A clustered claim
// written by THIS run inside the boot's wall-second then parsed strictly
// BEFORE the startup sweep's startTime cutoff, so ResetStaleClaimsAtStartup
// reset this run's own in-flight claim.
//
// Red proof: with the writer reverted to the RFC3339 stamp, this pin fails
// on the second-precision assertion (stamp parses to a whole second, 20-char
// shape instead of migrate.FixedWidthTimeLen).

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// TestClaimNextClusteredStampsUpdatedAtSubSecond pins the clustered writer
// leg: the claim UPDATE stamps updated_at with sub-second precision
// (fixed-width IsoTime), so a clustered claim's age is resolvable inside a
// single wall-clock second.
func TestClaimNextClusteredStampsUpdatedAtSubSecond(t *testing.T) {
	store := newTestStore(t, "")
	job := mustNewJob(t, JobTypeOneOff, map[string]string{"prompt": "b2"})
	if err := store.Insert(job); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	claimed, err := store.ClaimNextClustered("worker-b2", "node-b2", nil, "", 2*time.Minute)
	if err != nil {
		t.Fatalf("ClaimNextClustered: %v", err)
	}
	if claimed.ID != job.ID {
		t.Fatalf("claimed %s, want %s", claimed.ID, job.ID)
	}

	var raw string
	if err := store.db.QueryRow(`SELECT updated_at FROM jobs WHERE id = ?`, job.ID).Scan(&raw); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	stamp, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("claimed updated_at %q does not parse: %v", raw, err)
	}
	if stamp.Nanosecond() == 0 && len(raw) == len("2006-01-02T15:04:05Z") {
		t.Errorf("clustered claimed updated_at %q is second-precision; want a sub-second IsoTime stamp (issue #259a: the same-second startup sweep resets this run's own claim)", raw)
	}
	if len(raw) != migrate.FixedWidthTimeLen {
		t.Errorf("clustered claimed updated_at %q is not the fixed-width %d-char shape (lexical-sort hazard, A3-12)", raw, migrate.FixedWidthTimeLen)
	}
}
