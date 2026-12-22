package daemon

import (
	"strings"
	"testing"
)

// Issue #305 structural pin: the turn-journal rehydrate's claimed/processing
// requeue must be a TARGETED single-job reset (pq.Store().ResetToPending),
// never the boot sweep with a now cutoff — that sweep matched every claimed
// row in a cluster-shared store, stealing live remote leases (a 60s lease
// was stolen with 59s left and run to completion by another node).
func TestRehydrateResetIsTargetedNotSweep(t *testing.T) {
	src, err := readDaemonRunSource(t)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(src, "pq.ResetStaleClaimsAtStartup(ctx, time.Now())") {
		t.Fatal("rehydrate still contains the sweep shape ResetStaleClaimsAtStartup(ctx, time.Now()) — it sweeps live remote claims (issue #305); use pq.Store().ResetToPending(ctx, job.ID)")
	}
	if !strings.Contains(src, "pq.Store().ResetToPending(ctx, job.ID)") {
		t.Fatal("rehydrate claimed/processing case lost its targeted reset (pq.Store().ResetToPending(ctx, job.ID))")
	}
}
