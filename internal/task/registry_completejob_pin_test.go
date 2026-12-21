package task

// M-3 (bughunt 2026-11-14 round 2) pin: Registry.CompleteJob's auto-complete
// must only fire through a LEGAL taskTransitions edge. Previously it called
// raw SetState(StateCompleted) from ANY state, so a pending/planning/
// awaiting_approval task with all its jobs externally marked done was
// "completed" without ever executing.

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/pkg/models"
)

// TestCompleteJobPendingDoesNotComplete pins M-3: CompleteJob on a task
// still in pending does NOT complete it, even when the job counters are
// full.
func TestCompleteJobPendingDoesNotComplete(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "m3 pin", "never executed")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// One job, completed via CompleteJob -> counters full, state pending.
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State == StateCompleted {
		t.Fatal("pending task auto-completed via CompleteJob — the transition guard must refuse the illegal pending->completed edge (M-3)")
	}
	if got.State != StatePending {
		t.Fatalf("state = %s, want pending (illegal edge must leave the state untouched)", got.State)
	}
	if got.CompletedJobs != 1 || got.TotalJobs != 1 {
		t.Fatalf("job counters = %d/%d, want 1/1 — bookkeeping must still land", got.CompletedJobs, got.TotalJobs)
	}
}

// TestCompleteJobLegalAutoCompleteFromExecuting pins the positive direction:
// from executing (a legal source for completed), the auto-complete still
// fires.
func TestCompleteJobLegalAutoCompleteFromExecuting(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "m3 legal pin", "executing task")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// pending -> executing is legal.
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateCompleted {
		t.Fatalf("state = %s, want completed — legal executing->completed auto-complete must fire", got.State)
	}
}

// TestCompleteJobStrictFalseRestoresCountOnly pins leaf 02 T2 (HI-1 D3
// rollback flag, plan 20261218-review-hardening): with
// SetCompletionStrict(false) the pre-HI-1 count-only rule is restored
// byte-identically — a legal executing->completed auto-complete fires on
// counter parity ALONE, even though the task has a terminal, evidence-less
// step row that strict=true would block. The mirror negative (strict
// default blocks the same fixture) is pinned by the G-INT gate
// TestStrictCompletion_CountOnly; together the pair pins both sides of the
// agent.completion_strict boundary at the registry seam.
func TestCompleteJobStrictFalseRestoresCountOnly(t *testing.T) {
	reg := newTestRegistry(t)
	// Rollback flag: operator set agent.completion_strict=false.
	reg.SetCompletionStrict(false)
	ctx := context.Background()

	created, err := reg.Create(ctx, "hi1 d3 rollback pin", "strict=false restores count-only")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	// Terminal step with ZERO evidence rows: under strict=true this is
	// exactly the self-report that blocks the transition; under
	// strict=false the gate must not consult evidence at all.
	step := NewTaskStep(created.ID, "self-reported complete", 0)
	step.State = StepCompleted
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.CompletedJobs != 1 || got.TotalJobs != 1 {
		t.Fatalf("job counters = %d/%d, want 1/1", got.CompletedJobs, got.TotalJobs)
	}
	if got.State != StateCompleted {
		t.Fatalf("state = %s, want completed — completion_strict=false must restore the legacy count-only auto-complete exactly (pre-HI-1 behavior, owner ruling 2026-12-18 rollback flag)", got.State)
	}
}

// TestCompleteJobStrictLegacyJobsOnlyCompletes pins the leaf 02 legacy
// fallback (plan 20261218-review-hardening D3): under the strict DEFAULT
// (no SetCompletionStrict call), a jobs-only task with NO step rows keeps
// today's count rule — counter parity alone completes it (with the
// registry's slog.Info audit marker), so non-step workloads do not
// deadlock. The review checklist's "jobs-only legacy path cannot silently
// complete under strict without the Info marker" is this case: the
// transition is intentional and marked, not silent.
func TestCompleteJobStrictLegacyJobsOnlyCompletes(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "hi1 d3 legacy pin", "no step rows at all")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != StateCompleted {
		t.Fatalf("state = %s, want completed — the legacy jobs-only fallback (zero step rows) must auto-complete on the count rule under strict, with the Info marker (leaf 02 documented fallback)", got.State)
	}
}

// TestCompleteJobStrictEvidenceSatisfiedCompletes pins the positive side of
// the D3 predicate: under strict, a terminal step that DOES carry a
// meaningful Evidence row satisfies AllStepsHaveTerminalEvidence and the
// legal auto-complete fires. Without this pin, an over-blocking predicate
// (everything blocked) would pass the negative gate test.
func TestCompleteJobStrictEvidenceSatisfiedCompletes(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "hi1 d3 positive pin", "terminal step with evidence")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	step := NewTaskStep(created.ID, "verified complete", 0)
	step.State = StepCompleted
	step.Evidence = []models.Evidence{{
		Type:    models.EvidenceFileHash,
		Subject: "internal/task/registry.go",
		Value:   "sha256:pin",
		Source:  "gate-test",
	}}
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.AllStepsHaveTerminalEvidence() {
		t.Fatal("AllStepsHaveTerminalEvidence() = false for a terminal step with a meaningful evidence row — predicate over-blocks (helper or evidence persistence drift)")
	}
	if got.State != StateCompleted {
		t.Fatalf("state = %s, want completed — strict auto-complete must fire once every terminal step carries evidence (D3 allow side)", got.State)
	}
}

// TestCompleteJobStrictParksAtAwaitingApproval pins issue #293(b): a
// strict-blocked auto-complete PARKS the task at awaiting_approval through
// the legal executing->awaiting_approval edge instead of leaving it in its
// current state. Leaving it untouched is what let the Ralph loop re-read
// "evidence insufficient" and fail the turn after three attempts; the park
// is the honest outcome and the state the attention feed's task_approval
// source reads.
func TestCompleteJobStrictParksAtAwaitingApproval(t *testing.T) {
	reg := newTestRegistry(t)
	ctx := context.Background()

	created, err := reg.Create(ctx, "hi1 d3 park pin", "strict block parks the task")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := reg.UpdateState(ctx, created.ID, StateExecuting); err != nil {
		t.Fatalf("UpdateState(executing): %v", err)
	}
	// Terminal step with ZERO evidence rows: the D3 predicate blocks.
	step := NewTaskStep(created.ID, "self-reported complete", 0)
	step.State = StepCompleted
	if err := reg.StepStore().Create(step); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	if err := reg.IncrementJobCount(ctx, created.ID); err != nil {
		t.Fatalf("IncrementJobCount: %v", err)
	}
	if err := reg.CompleteJob(ctx, created.ID); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	got, err := reg.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State == StateCompleted {
		t.Fatalf("state = completed, want awaiting_approval — a strict-blocked auto-complete must never complete")
	}
	if got.State != StateAwaitingApproval {
		t.Fatalf("state = %s, want awaiting_approval — issue #293(b): the strict gate PARKS the task (executing->awaiting_approval edge) instead of leaving it in its current state", got.State)
	}
	if got.CompletedJobs != 1 || got.TotalJobs != 1 {
		t.Fatalf("job counters = %d/%d, want 1/1 — bookkeeping still lands with the park", got.CompletedJobs, got.TotalJobs)
	}
}

// TestValidTaskState pins the enum validator used by the tool boundary.
func TestValidTaskState(t *testing.T) {
	for _, s := range []TaskState{StatePending, StatePlanning, StateAwaitingApproval, StateExecuting, StateTesting, StateCompleted, StateFailed, StateRejected, StateCancelled} {
		if !ValidTaskState(s) {
			t.Errorf("ValidTaskState(%s) = false, want true", s)
		}
	}
	for _, s := range []TaskState{"", "bogus", "PENDING", "done"} {
		if ValidTaskState(s) {
			t.Errorf("ValidTaskState(%q) = true, want false", s)
		}
	}
}
