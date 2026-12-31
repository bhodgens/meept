package plan

import (
	"context"
	"time"
)

// PlanStore persists plan metadata, phases, sessions, and signoffs.
type PlanStore interface {
	// Plan CRUD
	CreatePlan(ctx context.Context, p *Plan) error
	GetPlan(ctx context.Context, id string) (*Plan, error)
	UpdatePlan(ctx context.Context, p *Plan) error
	DeletePlan(ctx context.Context, id string) error
	ListPlans(ctx context.Context, projectID string, limit int) ([]*Plan, error)
	ListPlansBySession(ctx context.Context, sessionID string) ([]*Plan, error)
	ListPlansByState(ctx context.Context, state PlanState, limit int) ([]*Plan, error)
	SetPlanState(ctx context.Context, id string, state PlanState) error

	// ClaimPlanSynthesis atomically claims a plan for task expansion: it moves
	// the plan into StateSynthesizing and stamps a lease, but only if the plan
	// is still claimable and no live lease is outstanding. Returns true only for
	// the caller that won the claim. This is what makes Synthesize safe to
	// retry — without it a crash between CreateTask and the task_id write left
	// the plan indistinguishable from a never-expanded one, and the
	// auto-approver re-expanded it forever (bughunt 2026-10-08: 797 plans ->
	// 20.7M orphan tasks at ~14k/s).
	ClaimPlanSynthesis(ctx context.Context, id string, lease time.Duration) (bool, error)

	// ReleasePlanSynthesis returns a claimed plan to StateDraft after a failed
	// expansion and increments its attempt counter.
	ReleasePlanSynthesis(ctx context.Context, id string) error

	// ParkPlanSynthesis moves an over-retry plan to StateFailed so the pump
	// cannot spin on it.
	ParkPlanSynthesis(ctx context.Context, id string) error

	// UpdatePlanStateConditional atomically transitions a plan from
	// fromState to toState. Returns true if the transition succeeded
	// (i.e., exactly one row was affected), false if the plan was not
	// in the expected state (another caller won the race).
	UpdatePlanStateConditional(ctx context.Context, id string, fromState, toState PlanState) (bool, error)

	// UpdatePlanStateWhere atomically transitions a plan to toState when its
	// current state is one of from (C-P1: the single guarded-transition
	// seam, every manager transition migrates onto it). Returns true only
	// if exactly one row was affected. Zero rows — missing plan or state
	// outside the from-set — is a lost race and returns (false, nil), never
	// an error; the state predicate is part of the UPDATE, not a prior read.
	UpdatePlanStateWhere(ctx context.Context, id string, from []PlanState, to PlanState) (bool, error)

	// Phase operations
	CreatePhase(ctx context.Context, p *PlanPhase) error
	GetPhases(ctx context.Context, planID string) ([]*PlanPhase, error)
	UpdatePhase(ctx context.Context, p *PlanPhase) error
	SetPhaseState(ctx context.Context, id string, state PhaseState) error
	IncrementPhaseProgress(ctx context.Context, phaseID string, field string, delta int) error

	// Session linking
	LinkSession(ctx context.Context, planID, sessionID string) error
	UnlinkSession(ctx context.Context, planID, sessionID string) error
	GetPlansForSession(ctx context.Context, sessionID string) ([]*Plan, error)

	// Signoff operations
	CreateSignoff(ctx context.Context, s *PlanSignoff) error
	GetSignoffs(ctx context.Context, planID string) ([]*PlanSignoff, error)
	GetRevisionCount(ctx context.Context, planID string) (int, error)

	// Counts
	CountPlansBySessionAndState(ctx context.Context, sessionID string) (map[PlanState]int, error)
}

// WorktreeBindingStore is the OPTIONAL store capability behind the
// plan->worktree binding writes (Contract D follow-up). It is deliberately
// not part of PlanStore: stores that do not implement it (test doubles,
// alternative backends) stay valid PlanStores and the manager falls back to
// its guarded read-modify-write.
//
// Every method is a SINGLE guarded UPDATE statement, so the write is atomic
// against concurrent frontier dispatch: the guard rides the WHERE clause,
// never a prior read. Bind returns true only for the writer whose statement
// changed the row (first acquisition wins, and a loser can tell that it
// lost instead of silently overwriting the winner).
type WorktreeBindingStore interface {
	// BindPlanWorktreeIfUnbound sets worktree_path/worktree_branch only when
	// the row's current worktree_path is empty/NULL.
	BindPlanWorktreeIfUnbound(ctx context.Context, planID, path, branch string, updatedAt time.Time) (bool, error)
	// ClearPlanWorktreeByID drops the binding on one plan row.
	ClearPlanWorktreeByID(ctx context.Context, planID string, updatedAt time.Time) (bool, error)
	// ClearPlanWorktreeByPath drops the binding whose recorded
	// worktree_path equals path — the shape a removal path that knows only
	// the directory (meept worktree prune) can call.
	ClearPlanWorktreeByPath(ctx context.Context, path string, updatedAt time.Time) (bool, error)
}

// SynthesisReclaimer is the OPTIONAL store capability behind stranded-synthesis
// recovery. It is deliberately not part of PlanStore: a store that does not
// support lease reclaim (test doubles, alternative backends) stays a valid
// PlanStore, and the manager skips recovery for it instead of failing to
// compile. The daemon's SQLite store implements it.
type SynthesisReclaimer interface {
	// ReclaimExpiredSynthesis returns a plan claimed into StateSynthesizing
	// with an EXPIRED lease back to StateApproved, clearing the lease, so the
	// normal approval -> synthesis path can re-drive it. Returns true only for
	// the caller that won the compare-and-set. A LIVE lease must never be
	// stomped: the lease predicate is part of the update, not a prior read.
	ReclaimExpiredSynthesis(ctx context.Context, id string) (bool, error)
}
