package queue

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"
)

// Issue #305 regression pin: the turn-journal rehydrate's internal reset
// must be a TARGETED single-job reset (Store.ResetToPending), never the
// boot sweep with a now cutoff. The sweep with cutoff=time.Now() matched
// every claimed/processing row in the store — including rows claimed by
// OTHER LIVE cluster nodes whose lease (timeout_at) is still in the
// future (cluster-reclaim scenario 03: a 60s lease stolen with 59s left).
// This pin guards the replacement: ResetToPending touches ONLY the named
// job, leaving every other claim — live or expired — to its own owner
// (ReclaimIfStale / ReclaimRemoteStale honor timeout_at; the boot sweep
// at daemon.go owns pre-restart recovery).
func TestResetToPendingTouchesOnlyNamedJob(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store, err := NewStore(filepath.Join(t.TempDir(), "queue.db"), logger)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()

	seedRemoteClaim := func(id string) {
		t.Helper()
		now := time.Now().UTC()
		_, err := store.DB().Exec(`INSERT INTO jobs (id, type, priority, state, payload, required_caps,
				max_retries, created_at, updated_at, claimed_by, claimed_by_node, claim_token, timeout_at, last_heartbeat_at)
			VALUES (?, 'one_off', 2, 'claimed', '{}', '[]', 3, ?, ?, 'w', 'node-remote', 'tok', ?, ?)`,
			id, now.Format(time.RFC3339), now.Format(time.RFC3339),
			now.Add(60*time.Second).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
		if err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	seedRemoteClaim("reclaim-target")
	seedRemoteClaim("reclaim-bystander")

	// The old rehydrate shape — a cutoff sweep at "now" — would reset BOTH
	// rows (the bystander's lease has 60s left; this is the #305 leak).
	// The rehydrate path must use the targeted reset instead.
	if err := store.ResetToPending(ctx, "reclaim-target"); err != nil {
		t.Fatalf("ResetToPending: %v", err)
	}

	var target, bystander string
	if err := store.DB().QueryRow(`SELECT state FROM jobs WHERE id='reclaim-target'`).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if err := store.DB().QueryRow(`SELECT state FROM jobs WHERE id='reclaim-bystander'`).Scan(&bystander); err != nil {
		t.Fatal(err)
	}
	if target != "pending" {
		t.Fatalf("target state = %q, want pending (the requeued job must be claimable again)", target)
	}
	if bystander != "claimed" {
		t.Fatalf("bystander state = %q, want claimed (a live remote claim must survive a targeted requeue — issue #305)", bystander)
	}
}
