//go:build e2e && harden_routing_pending

// TestHardClaim_OpaqueAndWildcard is the G-RTS F11 pin for HI-5 (leaf 13):
// queue.hard_claims=true partitions claim visibility. Today a claim with an
// EMPTY agentID (the generic worker pool — internal/worker/pool.go starts
// every worker with "") has NO agent filter and claims ANY pending job,
// including jobs pinned to a specific agent (finding M). Hard mode: an
// empty-agentID claimant gets ONLY wildcard jobs (AgentID==""); a named
// claimant keeps its own-pinned + wildcard visibility; wildcard jobs stay
// open to all. hard_claims=false must pin today's soft behavior exactly
// (regression safety, leaf-13 checklist).
//
// RED form: compile-RED on the shipped seam (config.QueueConfig.HardClaims
// + queue.Store.SetHardClaims — the in-process switch the claim SQL reads,
// foundation-gate style); once shipped, the Case-B assertion is the
// behavior RED that drove the fix.
package harden_routing

import (
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/queue"
)

func newHardClaimStore(t *testing.T) *queue.Store {
	t.Helper()
	st, err := queue.NewStore(filepath.Join(t.TempDir(), "jobs.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("queue.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func insertAgentJob(t *testing.T, st *queue.Store, id, agentID string) {
	t.Helper()
	job, err := queue.NewJob(queue.JobTypeOneOff, map[string]any{"probe": id})
	if err != nil {
		t.Fatalf("new job %s: %v", id, err)
	}
	job.ID = id
	job.AgentID = agentID
	if err := st.Insert(job); err != nil {
		t.Fatalf("insert job %s: %v", id, err)
	}
}

func TestHardClaim_OpaqueAndWildcard(t *testing.T) {
	// config seam (compile-RED until leaf 13).
	var cfg config.QueueConfig
	cfg.HardClaims = true
	if !cfg.HardClaims {
		t.Fatalf("config.QueueConfig.HardClaims did not round-trip")
	}

	// Case A — hard mode, NAMED claimant: sees wildcard + own-pinned only
	// (today's named-claim filter stays) and wildcard jobs remain open to all.
	a := newHardClaimStore(t)
	a.SetHardClaims(true)
	insertAgentJob(t, a, "a-pin-a", "agent-a")
	insertAgentJob(t, a, "a-wild", "")
	claimed, err := a.ClaimNextForAgent("worker-b", nil, "agent-b")
	if err != nil {
		t.Fatalf("hard/named: agent-b first claim: %v", err)
	}
	if claimed.ID != "a-wild" {
		t.Errorf("hard/named: agent-b claimed %q, want the wildcard %q", claimed.ID, "a-wild")
	}
	if _, err := a.ClaimNextForAgent("worker-b2", nil, "agent-b"); !errors.Is(err, queue.ErrNoJobAvailable) {
		t.Errorf("hard/named: agent-b second claim err = %v, want ErrNoJobAvailable (agent-a's pinned job invisible to B)", err)
	}
	mine, err := a.ClaimNextForAgent("worker-a", nil, "agent-a")
	if err != nil {
		t.Fatalf("hard/named: agent-a claim: %v", err)
	}
	if mine.ID != "a-pin-a" {
		t.Errorf("hard/named: agent-a claimed %q, want its own pinned job %q", mine.ID, "a-pin-a")
	}

	// Case B — hard mode, GENERIC (empty agentID) claimant: wildcard jobs
	// ONLY. THIS is today's hole: an empty-agent worker currently sweeps up
	// agent-pinned jobs; hard mode must leave them pending. (behavior-RED
	// once the seam compiles)
	b := newHardClaimStore(t)
	b.SetHardClaims(true)
	insertAgentJob(t, b, "b-pin-a", "agent-a")
	if _, err := b.ClaimNextForAgent("worker-pool", nil, ""); !errors.Is(err, queue.ErrNoJobAvailable) {
		t.Errorf("hard/generic: empty-agentID claim on a pinned-only backlog err = %v, want ErrNoJobAvailable (finding M: pinned jobs invisible to pool workers in hard mode)", err)
	}
	insertAgentJob(t, b, "b-wild", "")
	got, err := b.ClaimNextForAgent("worker-pool", nil, "")
	if err != nil {
		t.Fatalf("hard/generic: wildcard claim: %v", err)
	}
	if got.ID != "b-wild" {
		t.Errorf("hard/generic: claimed %q, want the wildcard %q", got.ID, "b-wild")
	}

	// Case C — soft mode (default): today's behavior pinned exactly — the
	// empty-agentID pool worker MAY claim agent-pinned jobs.
	c := newHardClaimStore(t)
	c.SetHardClaims(false)
	insertAgentJob(t, c, "c-pin-a", "agent-a")
	softGot, err := c.ClaimNextForAgent("worker-pool", nil, "")
	if err != nil {
		t.Fatalf("soft/generic: claim: %v", err)
	}
	if softGot.ID != "c-pin-a" {
		t.Errorf("soft/generic: claimed %q, want agent-a's pinned job %q (soft mode = today: any worker runs any job)", softGot.ID, "c-pin-a")
	}
}
