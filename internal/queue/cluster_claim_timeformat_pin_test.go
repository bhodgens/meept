package queue

// D-06 pins (bughunt 2026-12-04 scope D): the cluster claim path writes
// timeout_at with the fixed 30-char migrate.IsoTime shape — the SAME
// vocabulary as the RFC3339 siblings in the same UPDATE — and the lease
// consumers keep working on every vocabulary parseLeaseStamp accepts
// (legacy Nano, whole-second RFC3339, and the new fixed shape).
//
// Red proof: reverting the writer to time.RFC3339Nano fails
// TestClusterClaimTimeoutAtFixedWidth (stored width drops below 30 on
// wall-clock samples with trimmed zeros).

import (
	"strings"
	"testing"
	"time"
)

// TestClusterClaimTimeoutAtFixedWidth proves the claim + heartbeat writers
// stamp timeout_at in the fixed 30-char IsoTime shape, and that the stored
// value still parses through parseLeaseStamp to a lease expiry ~claimTimeout
// in the future (consumers unchanged).
func TestClusterClaimTimeoutAtFixedWidth(t *testing.T) {
	store := newTestStore(t, "")
	job := mustNewJob(t, JobTypeOneOff, map[string]string{"prompt": "d06"})
	if err := store.Insert(job); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	const timeout = 2 * time.Minute
	claimed, err := store.ClaimNextClustered("worker-d06", "node-d06", nil, "", timeout)
	if err != nil {
		t.Fatalf("ClaimNextClustered: %v", err)
	}

	var stored string
	if err := store.db.QueryRow(`SELECT timeout_at FROM jobs WHERE id = ?`, claimed.ID).Scan(&stored); err != nil {
		t.Fatalf("read timeout_at: %v", err)
	}
	if len(stored) != 30 || stored[19] != '.' || !strings.HasSuffix(stored, "Z") {
		t.Fatalf("claim stored timeout_at %q (%d chars), want the fixed 30-char IsoTime shape", stored, len(stored))
	}
	expiry, ok := parseLeaseStamp(stored)
	if !ok {
		t.Fatalf("stored timeout_at %q unparseable by parseLeaseStamp", stored)
	}
	if until := time.Until(expiry); until <= 0 || until > 2*timeout {
		t.Fatalf("parsed expiry %v not a fresh ~%v lease: %v", expiry, timeout, until)
	}

	if ok, err := store.HeartbeatClaim(t.Context(), "node-d06", claimed.ID, timeout); err != nil || !ok {
		t.Fatalf("HeartbeatClaim: ok=%v err=%v", ok, err)
	}
	var hb string
	if err := store.db.QueryRow(`SELECT timeout_at FROM jobs WHERE id = ?`, claimed.ID).Scan(&hb); err != nil {
		t.Fatalf("read heartbeat timeout_at: %v", err)
	}
	if len(hb) != 30 || hb[19] != '.' || !strings.HasSuffix(hb, "Z") {
		t.Fatalf("heartbeat stored timeout_at %q (%d chars), want the fixed 30-char IsoTime shape", hb, len(hb))
	}
	if hb == stored {
		t.Fatalf("heartbeat did not extend timeout_at: %q unchanged", hb)
	}
	if _, ok := parseLeaseStamp(hb); !ok {
		t.Fatalf("heartbeat timeout_at %q unparseable by parseLeaseStamp", hb)
	}
}

// TestParseLeaseStampAcceptsFixedShape pins the consumer contract the
// unification relies on: the fixed-width shape parses through
// parseLeaseStamp alongside every legacy vocabulary.
func TestParseLeaseStampAcceptsFixedShape(t *testing.T) {
	want := time.Date(2026, 12, 4, 5, 6, 7, 550000000, time.UTC)
	for _, shape := range []string{
		"2026-12-04T05:06:07.550000000Z", // fixed-width IsoTime (new writers)
		"2026-12-04T05:06:07.550000Z",    // legacy Nano 6-digit
		"2026-12-04T05:06:07.55Z",        // legacy Nano 2-digit
	} {
		got, ok := parseLeaseStamp(shape)
		if !ok {
			t.Errorf("parseLeaseStamp(%q): not accepted", shape)
			continue
		}
		if !got.Equal(want) {
			t.Errorf("parseLeaseStamp(%q) = %v, want %v", shape, got, want)
		}
	}
	// Legacy whole-second vocabulary parses too (its own instant).
	whole, ok := parseLeaseStamp("2026-12-04T05:06:07Z")
	if !ok {
		t.Error("parseLeaseStamp(whole-second): not accepted")
	} else if got, w := whole, time.Date(2026, 12, 4, 5, 6, 7, 0, time.UTC); !got.Equal(w) {
		t.Errorf("parseLeaseStamp(whole-second) = %v, want %v", got, w)
	}
	if _, ok := parseLeaseStamp("garbage"); ok {
		t.Error("parseLeaseStamp(garbage) must fail (fail-closed reclaim contract)")
	}
}
