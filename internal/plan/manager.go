package plan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/kanban"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// TaskCreator abstracts task creation, decoupling PlanManager from task.Store.
// Implemented by task.Registry or a daemon-provided adapter.
type TaskCreator interface {
	CreateTask(ctx context.Context, name, description string) (*task.Task, error)
	CreateTaskStep(ctx context.Context, taskID, description string, sequence int) (*task.TaskStep, error)
	UpdateTaskStep(ctx context.Context, step *task.TaskStep) error
	LinkSession(ctx context.Context, taskID, sessionID string) error
	// SetTaskJobCount sets the TotalJobs counter on the task so that
	// auto-completion (CompletedJobs == TotalJobs) works correctly.
	SetTaskJobCount(ctx context.Context, taskID string, count int) error
	// ScheduleSteps promotes ready steps and publishes the
	// orchestrator.schedule event so the tactical planner can enqueue jobs.
	ScheduleSteps(ctx context.Context, taskID string) error
}

// TaskGoalSetter is the optional seam a TaskCreator implements when the
// backing task store can persist a task's owning goal (goal-completion C3).
// Synthesize stamps the plan's GoalID onto every task it creates through it;
// a creator without the seam keeps working (goal-less tasks stay legacy-legal)
// (bughunt 2026-10-14: plans carried goal_id, synthesized tasks did not).
type TaskGoalSetter interface {
	SetGoalID(ctx context.Context, taskID, goalID string) error
}

// TaskInheritanceSetter is the optional seam a TaskCreator implements when
// the backing task store can persist the task→task dependency edge
// (Task.InheritedFrom, issue #272). Synthesize stamps EVERY phase child task
// it creates with the parent task's ID, so the dep-cascade blocked producer
// (agent blockPendingDependents) can find and park still-pending dependents
// when the parent fails or is rejected. A creator without the seam keeps
// working: the child is created without the edge and stays invisible to the
// cascade (legacy-legal).
type TaskInheritanceSetter interface {
	SetInheritedFrom(ctx context.Context, taskID, parentTaskID string) error
}

// TaskCanceller is the optional seam a TaskCreator implements when the
// backing task store can cancel a task (leaf 06 T2, audit F8). CancelPlan's
// cascade reaches the plan's parent task and every live child task through
// it — the EXISTING task-cancel machinery (interrupt trigger, terminal
// state write, task.ev.task.cancelled notification), not a new event
// surface. A creator without the seam keeps working: the phase cascade
// still runs and the task-cancel step is skipped with a debug log.
type TaskCanceller interface {
	CancelTask(ctx context.Context, taskID, reason string) error
}

// PlanManager orchestrates plan lifecycle: creation, approval, synthesis
// into tasks, progress tracking, and confirmation.
type PlanManager struct {
	store        PlanStore
	bus          *bus.MessageBus
	config       config.PlansConfig
	taskCreator  TaskCreator
	logger       *slog.Logger
	phaseTaskMap map[string]string // taskID -> phaseID, populated during Synthesize
	taskPlanMap  map[string]string // taskID -> planID, populated during Synthesize

	// execMu guards planExecResumer (issue #177 owner ruling B). It sits
	// under its OWN mutex, not m.mu: m.mu is held across Synthesize/
	// EnsureTaskPlan map writes whose chains reach publishPlanState, and
	// the resumer call site must never hold a lock across its I/O
	// (mutexio). The setter runs at daemon wiring time; reads happen on
	// approve goroutines.
	execMu sync.RWMutex
	// planExecResumer is the daemon-wired execution half for a quick-plan
	// tagged contract released by an OPERATOR approve: given the approved
	// plan id it must mint the strategic task (the dispatcher's
	// createTask), bind it with AdoptTask (row -> executing), and hand the
	// task to the orchestrator pipeline. Set via SetPlanExecutionResumer
	// (nil-guarded setter; the daemon is the only wiring site). nil = no
	// resumer: the tagged row STAYS approved (never zero-phase-completed)
	// so a later re-drive or manual adopt can still run the brief —
	// honest degradation, the same posture family as C-5/D5.
	planExecResumer func(ctx context.Context, planID string) error

	// kanbanEvents is the opt-in gate (plan leaf 02/04) for the typed
	// kanban.event.plan.state StateEvent publishers on the plan state
	// machine's transition paths. Default false = no publish at all =
	// byte-identical behavior. Set via SetKanbanEventPublishing (the
	// queue's and registry's 02/03 setter pattern). It sits under its OWN
	// kanbanMu, NOT m.mu: m.mu is held across Synthesize/EnsureTaskPlan
	// map writes whose call chains reach publishPlanState, and Go's
	// RWMutex is non-reentrant — sharing it would self-deadlock (the
	// selflock analyzer's exact shape). kanbanMu guards only the bool.
	kanbanMu     sync.RWMutex
	kanbanEvents bool

	mu sync.RWMutex // protects phaseTaskMap and taskPlanMap
}

// synthesisLeaseDuration is how long a synthesis claim stays live. A crash
// mid-expansion leaves the claim behind; the lease bounds how long that plan is
// stranded before it can be re-claimed. Generous relative to a synthesis pass
// (a handful of task writes), short enough that a restart recovers promptly.
const synthesisLeaseDuration = 5 * time.Minute

// MaxSynthesisAttempts bounds how many times one plan may be expanded before it
// is parked in StateFailed. Without it a plan that fails synthesis for a
// persistent reason (a malformed plan.md, an unwritable worktree) is re-entered
// on every auto-approve pass forever — the same unbounded loop, one plan at a
// time (bughunt 2026-10-08).
const MaxSynthesisAttempts = 3

// NewPlanManager creates a new PlanManager.
func NewPlanManager(store PlanStore, bus *bus.MessageBus, cfg config.PlansConfig, taskCreator TaskCreator, logger *slog.Logger) *PlanManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &PlanManager{
		store:        store,
		bus:          bus,
		config:       cfg,
		taskCreator:  taskCreator,
		logger:       logger.With("component", "plan-manager"),
		phaseTaskMap: make(map[string]string),
		taskPlanMap:  make(map[string]string),
	}
}

// ---------------------------------------------------------------------------
// Lifecycle methods
// ---------------------------------------------------------------------------

// GetPlan returns the plan with the given ID from the store.
func (m *PlanManager) GetPlan(ctx context.Context, planID string) (*Plan, error) {
	return m.store.GetPlan(ctx, planID)
}

// SetPlanGoal stamps the owning goal onto a stored plan row
// (goal-completion leaf 02, C6 storage half). It satisfies the employee
// package's PlanGoalSetter contract via the daemon's planCreatorAdapter, so
// GoalLoop.Plan persists Plan.GoalID right after CreatePlan returns. Errors
// surface to the caller (the GoalLoop logs them as non-fatal).
func (m *PlanManager) SetPlanGoal(ctx context.Context, planID, goalID string) error {
	// Targeted column write (T4 re-read seam): a full-row UpdatePlan from
	// a pre-transition snapshot could rewrite a task_id stamped
	// concurrently by Synthesize/AdoptTask back to empty (session-fidelity
	// 04/03 rollup fix — plans.task_id must stay populated once bound).
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.GoalID = goalID
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return fmt.Errorf("set plan goal: %w", err)
	}
	return nil
}

// SetPlanPrompt persists the candidate goal prompt onto a stored plan row
// (issue #148 resume-prompt-loss). The GoalLoop creates the plan through
// the daemon's PlanCreator adapter, which cannot carry the prompt in its
// fixed signature; this targeted column write is the persistence seam. A
// resumed ApproveAndExecute (PlanRef{ID} only) rehydrates the EXACT prompt
// through the plan-brief lookup, so the execution user message matches a
// same-process approve. Failures are returned for the caller to log; the
// plan row keeps whatever prompt it had.
func (m *PlanManager) SetPlanPrompt(ctx context.Context, planID, prompt string) error {
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.Prompt = prompt
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return fmt.Errorf("set plan prompt: %w", err)
	}
	return nil
}

// SetPlanTurnID persists the originating chat.submit turn id onto a stored
// plan row (issue #172). The approval_requested quick-plan park acks the
// turn BEFORE any task exists; the deferred approve-resume execution reads
// it back so the resumed task carries the task→turn identity and the
// terminal relay reaches the ORIGINAL turn. Empty turnID is a no-op.
func (m *PlanManager) SetPlanTurnID(ctx context.Context, planID, turnID string) error {
	if turnID == "" {
		return nil
	}
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.TurnID = turnID
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return fmt.Errorf("set plan turn id: %w", err)
	}
	return nil
}

// SetPlanResultTopic persists the round's result-topic stamp onto a stored
// plan row (routing-funnel C1). GoalLoop copies the stamp onto the PlanRef
// at construction and writes it here when a store exists. Resume and
// ApproveAndExecute load it back. An empty stored value means
// employee.result; this writer does not invent bot.result.
func (m *PlanManager) SetPlanResultTopic(ctx context.Context, planID, topic string) error {
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.ResultTopic = topic
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return fmt.Errorf("set plan result topic: %w", err)
	}
	return nil
}

// SetPlanWorktree binds the plan to the isolated `git worktree` it acquired
// when a phase was provisioned (Contract D, the orchestrator's startPhase
// provisioner seam). path is the provisioned directory; branch is the ACTUAL
// state of that worktree as the provisioner read it — the branch it is on
// (normally the named phase branch meept/phase/<task>/<phase>, which makes the
// plan's work check-out-able and mergeable), else the explicit detached marker
// plan.DetachedWorktreeRef("<sha>") for a legacy row or a genuinely detached
// pre-existing worktree. It is never the project repo's HEAD branch and never
// "HEAD".
//
// A multi-phase plan keeps its FIRST acquisition as the plan-level binding:
// later phase worktrees are phase-scoped and never overwrite it. That
// "first acquisition wins" rule is enforced by a CONDITIONAL column update
// (WorktreeBindingStore.BindPlanWorktreeIfUnbound): concurrent frontier
// dispatch cannot lose an update, and the loser learns it lost instead of
// silently overwriting the winner.
//
// won reports which caller bound the row (false for a no-op call, a lost
// race, or a store that cannot report — best-effort by contract: the caller
// logs a failed write and continues, because a binding write must never fail
// a phase start.
func (m *PlanManager) SetPlanWorktree(ctx context.Context, planID, path, branch string) (won bool, err error) {
	if planID == "" || path == "" {
		return false, nil
	}
	if binder, ok := m.store.(WorktreeBindingStore); ok {
		won, err = binder.BindPlanWorktreeIfUnbound(ctx, planID, path, branch, time.Now().UTC())
		if err != nil {
			return false, fmt.Errorf("set plan worktree: %w", err)
		}
		return won, nil
	}
	// Fallback for stores without the atomic capability (test doubles): a
	// guarded read-modify-write. Correct within one process, racily across
	// processes — the production store implements WorktreeBindingStore.
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		if p.WorktreePath != "" {
			return // first acquisition wins
		}
		p.WorktreePath = path
		p.WorktreeBranch = branch
		p.UpdatedAt = time.Now().UTC()
		won = true
	}); err != nil {
		return false, fmt.Errorf("set plan worktree: %w", err)
	}
	return won, nil
}

// RecordWorktreeByTask resolves the plan bound to taskID and records the
// worktree binding on it, reporting whether this call won the bind. An
// unbound task (no Synthesize/RegisterTaskPlan edge) is a silent no-op:
// non-plan tasks never provision a plan worktree, and a race that drops the
// mapping must not turn into a phase failure.
func (m *PlanManager) RecordWorktreeByTask(ctx context.Context, taskID, path, branch string) (bool, error) {
	m.mu.RLock()
	planID := m.taskPlanMap[taskID]
	m.mu.RUnlock()
	if planID == "" {
		return false, nil
	}
	return m.SetPlanWorktree(ctx, planID, path, branch)
}

// ClearPlanWorktree drops the plan's worktree/branch binding. Call it when the
// bound worktree is actually removed, so the GUI stops advertising a branch
// for a worktree that no longer exists — and so the NULL guard in
// SetPlanWorktree lets a later provisioning re-bind. Won=false means there
// was nothing to clear (or the plan row is gone).
func (m *PlanManager) ClearPlanWorktree(ctx context.Context, planID string) (bool, error) {
	if planID == "" {
		return false, nil
	}
	if binder, ok := m.store.(WorktreeBindingStore); ok {
		won, err := binder.ClearPlanWorktreeByID(ctx, planID, time.Now().UTC())
		if err != nil {
			return false, fmt.Errorf("clear plan worktree: %w", err)
		}
		return won, nil
	}
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.WorktreePath = ""
		p.WorktreeBranch = ""
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return false, fmt.Errorf("clear plan worktree: %w", err)
	}
	return true, nil
}

// ClearWorktreeByTask is ClearPlanWorktree keyed by the task a removal path
// holds. An unbound task is a silent no-op.
func (m *PlanManager) ClearWorktreeByTask(ctx context.Context, taskID string) (bool, error) {
	m.mu.RLock()
	planID := m.taskPlanMap[taskID]
	m.mu.RUnlock()
	if planID == "" {
		return false, nil
	}
	return m.ClearPlanWorktree(ctx, planID)
}

// ClearPlanWorktreeByPath drops the binding whose recorded worktree path is
// path. This is the seam for removal paths that know only the directory they
// deleted (meept worktree prune calls it after `git worktree remove`): the
// plan id is not knowable from a directory name, so the path IS the key.
// Both the literal path and its symlink-resolved form are tried, because git
// reports resolved paths (macOS /var vs /private/var) while the provisioner
// records the configured root. Won=false means no plan was bound to it.
func (m *PlanManager) ClearPlanWorktreeByPath(ctx context.Context, path string) (bool, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return false, nil
	}
	binder, ok := m.store.(WorktreeBindingStore)
	if !ok {
		return false, nil
	}
	candidates := []string{path}
	if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
		candidates = append(candidates, real)
	}
	for _, candidate := range candidates {
		won, err := binder.ClearPlanWorktreeByPath(ctx, candidate, time.Now().UTC())
		if err != nil {
			return false, fmt.Errorf("clear plan worktree by path: %w", err)
		}
		if won {
			return true, nil
		}
	}
	return false, nil
}

// GetPlansForSession returns the plans linked to a session (read-through
// to the store). Used by the dispatcher's quickplan Session execution
// context block (quickplan-mode leaf 02).
func (m *PlanManager) GetPlansForSession(ctx context.Context, sessionID string) ([]*Plan, error) {
	return m.store.GetPlansForSession(ctx, sessionID)
}

// HasOpenPlanWithTitle reports whether a plan with the exact title exists in
// an OPEN approval-or-execution state (pending_approval, approved,
// synthesizing, executing). Machine proposers (the skill evolver) use it to
// avoid re-creating the same proposal every cycle while an earlier one is
// still waiting at the human gate or mid-flight — the unbounded-duplicate
// bug that produced 639 pending + 922 executing copies of ~36 proposals
// (observed live 2026-10-22). Draft/planning are deliberately NOT checked:
// those are transient pre-submit states, and legacy draft piles must not
// block a fresh proposal forever.
func (m *PlanManager) HasOpenPlanWithTitle(ctx context.Context, title string) (bool, error) {
	for _, state := range []PlanState{StatePendingApproval, StateApproved, StateSynthesizing, StateExecuting} {
		plans, err := m.store.ListPlansByState(ctx, state, 1000)
		if err != nil {
			return false, fmt.Errorf("scan %s plans: %w", state, err)
		}
		for _, p := range plans {
			if p.Title == title {
				return true, nil
			}
		}
	}
	return false, nil
}

// CountPlansByState returns how many plans are in the given state (capped at
// limit). Used by machine proposers to enforce a pending-queue ceiling.
func (m *PlanManager) CountPlansByState(ctx context.Context, state PlanState, limit int) (int, error) {
	plans, err := m.store.ListPlansByState(ctx, state, limit)
	if err != nil {
		return 0, fmt.Errorf("count %s plans: %w", state, err)
	}
	return len(plans), nil
}

// ListApprovedPlans returns the plans currently in StateApproved (capped at
// 1000 rows, the same bound CountPlansByState's callers use). Read-only:
// the employee approved-plan resume sweep consumes the IDs to reconcile
// approved-but-unexecuted plans (stranded-approval fix); it never mutates
// plan state.
func (m *PlanManager) ListApprovedPlans(ctx context.Context) ([]*Plan, error) {
	plans, err := m.store.ListPlansByState(ctx, StateApproved, 1000)
	if err != nil {
		return nil, fmt.Errorf("list approved plans: %w", err)
	}
	return plans, nil
}

// ListPlansInStates returns the plans in any of the given states, each
// state capped at 1000 rows (the same bound ListApprovedPlans uses).
// Order follows the argument order, and within a state the store's
// updated_at DESC order. Read-only. The n8n promotion wiring needs the
// whole approved FAMILY (approved, synthesizing, executing, completed,
// confirmed): with a TaskCreator wired, ApprovePlan does not rest at
// approved — Synthesize races the plan through to completed within
// seconds of the plan.approved event (live finding 2026-12-27), so a
// state=="approved"-only listing finds zero real candidates.
func (m *PlanManager) ListPlansInStates(ctx context.Context, states ...PlanState) ([]*Plan, error) {
	var out []*Plan
	for _, state := range states {
		plans, err := m.store.ListPlansByState(ctx, state, 1000)
		if err != nil {
			return nil, fmt.Errorf("list %s plans: %w", state, err)
		}
		out = append(out, plans...)
	}
	return out, nil
}

// stampTaskInheritance carries the task→task dependency edge onto a
// synthesized phase child through the optional TaskInheritanceSetter seam
// (issue #272 producer wiring). Best-effort: a creator without the seam or a
// failed stamp logs a Warn and leaves the child un-edge'd (legacy-legal —
// the child just never participates in the dep-cascade).
func (m *PlanManager) stampTaskInheritance(ctx context.Context, taskID, parentTaskID string) {
	if parentTaskID == "" {
		return
	}
	setter, ok := m.taskCreator.(TaskInheritanceSetter)
	if !ok {
		return
	}
	if err := setter.SetInheritedFrom(ctx, taskID, parentTaskID); err != nil {
		m.logger.Warn("failed to stamp parent task edge onto phase child",
			"task_id", taskID, "parent_task_id", parentTaskID, "error", err)
	}
}

// stampTaskGoal carries a plan's goal onto a synthesized task through the
// optional TaskGoalSetter seam. Best-effort: a creator without the seam or a
// failed stamp logs a Warn and leaves the task goal-less (legacy-legal).
func (m *PlanManager) stampTaskGoal(ctx context.Context, taskID, goalID string) {
	if goalID == "" {
		return
	}
	setter, ok := m.taskCreator.(TaskGoalSetter)
	if !ok {
		return
	}
	if err := setter.SetGoalID(ctx, taskID, goalID); err != nil {
		m.logger.Warn("failed to stamp plan goal onto task",
			"task_id", taskID, "goal_id", goalID, "error", err)
	}
}

// maxStrandedRecoverScan bounds how many stranded-synthesis plans one
// recovery pass will consider (SQLite LIMIT). Stranded rows are rare and
// small; this cap prevents a pathological table from stalling startup.
const maxStrandedRecoverScan = 100

// RecoverStrandedSynthesis is the DRIVER for the synthesis lease (bughunt
// M10). It returns plans left in StateSynthesizing with an EXPIRED synthesis
// lease back to StateApproved, so the normal approval -> synthesis path can
// re-drive them. Without this driver, StateSynthesizing is a terminal sink: a
// crash (or a cancelled ctx) between ClaimPlanSynthesis and the UpdatePlan
// that records task_id stranded the plan forever — the lease made the row
// re-claimable but nothing ever claimed it. Only EXPIRED leases are reclaimed:
// the reclaim is a compare-and-set (the lease predicate is part of its UPDATE),
// so a concurrent expander that re-claimed the row wins and this loses — the
// safe verdict, a live lease is never stomped.
//
// A store that does not expose the SynthesisReclaimer capability is skipped
// silently (test doubles, alternative backends stay valid PlanStores).
func (m *PlanManager) RecoverStrandedSynthesis(ctx context.Context) (int, error) {
	reclaimer, ok := m.store.(SynthesisReclaimer)
	if !ok {
		return 0, nil
	}
	plans, err := m.store.ListPlansByState(ctx, StateSynthesizing, maxStrandedRecoverScan)
	if err != nil {
		return 0, fmt.Errorf("plan: list stranded synthesis: %w", err)
	}
	recovered := 0
	for _, p := range plans {
		won, err := reclaimer.ReclaimExpiredSynthesis(ctx, p.ID)
		if err != nil {
			return recovered, fmt.Errorf("plan: reclaim stranded synthesis %s: %w", p.ID, err)
		}
		if won {
			recovered++
			// CAS won: synthesizing -> approved is committed (plan leaf 02/04).
			m.publishPlanState(p.ID, StateSynthesizing, StateApproved, kanban.EventReasonReclaim)
		}
	}
	return recovered, nil
}

// defaultSynthesisReclaimInterval bounds how often the periodic synthesis
// reclaimer scans (plan-remediation C-P2, audit M-8/M-9). Generous relative to
// a synthesis pass (a handful of task writes) so the scan itself is noise.
const defaultSynthesisReclaimInterval = 5 * time.Minute

// synthesisReclaimCounts is the tally of one reclaimer pass, returned by
// runSynthesisReclaimPass so callers (and the Info log) can see what moved.
type synthesisReclaimCounts struct {
	reclaimed int // expired-lease synthesizing rows flipped back to approved
	redriven  int // Synthesize calls the pass issued (reclaim + approved scan)
	failed    int // Synthesize calls that returned an error
	skipped   int // approved rows left alone (C-5 adopt-failure guard)
}

// runSynthesisReclaimPass performs ONE full reclaimer pass (C-P2): (a) the
// expired-lease reclaim — the RecoverStrandedSynthesis body, composed rather
// than forked so startup callers keep their count semantics — and (b) the
// MISSING EDGE the audit called M-9: every reclaimed plan, plus every
// approved-with-no-live-task plan found by the same scan, is RE-DRIVEN through
// Synthesize. Before this, reclaim-to-approved was still a dead end:
// ClaimPlanSynthesis is only called inside Synthesize, and Synthesize was only
// ever reached from ApprovePlan.
//
// Concurrency stays safe without extra locking: the claim CAS (single-winner
// on the row) is re-checked inside Synthesize, so a concurrent expander or a
// duplicate pass simply loses and skips. The attempt bound is NOT reimplemented
// here — Synthesize's existing deferred release/park enforces
// MaxSynthesisAttempts from the persisted attempts column, so a re-driven plan
// that keeps failing ends parked in StateFailed, never spun forever.
func (m *PlanManager) runSynthesisReclaimPass(ctx context.Context) (synthesisReclaimCounts, error) {
	var counts synthesisReclaimCounts
	reclaimer, ok := m.store.(SynthesisReclaimer)
	if !ok {
		return counts, nil
	}

	// (a) Reclaim expired leases: flips synthesizing -> approved, clearing the
	// lease. Same bounds and error shape as RecoverStrandedSynthesis.
	plans, err := m.store.ListPlansByState(ctx, StateSynthesizing, maxStrandedRecoverScan)
	if err != nil {
		return counts, fmt.Errorf("plan: list stranded synthesis: %w", err)
	}
	seen := make(map[string]bool, len(plans))
	candidates := make([]string, 0, len(plans))
	for _, p := range plans {
		won, err := reclaimer.ReclaimExpiredSynthesis(ctx, p.ID)
		if err != nil {
			return counts, fmt.Errorf("plan: reclaim stranded synthesis %s: %w", p.ID, err)
		}
		if won {
			counts.reclaimed++
			seen[p.ID] = true
			candidates = append(candidates, p.ID)
			// CAS won: synthesizing -> approved is committed (plan leaf 02/04).
			m.publishPlanState(p.ID, StateSynthesizing, StateApproved, kanban.EventReasonReclaim)
		}
	}

	// (b) Re-drive. Without a task creator there is nothing to expand into,
	// so the reclaim above still ran but the pass issues zero Synthesize calls.
	if m.taskCreator != nil {
		// The approved-with-no-live-task residue: an approved row with no
		// task_id never reaches Synthesize on its own (ApprovePlan only fires
		// from submit/approve paths), so the reclaimer is its only revisit.
		// Plans reclaimed in step (a) land here too — deduped via `seen`.
		approved, err := m.store.ListPlansByState(ctx, StateApproved, maxStrandedRecoverScan)
		if err != nil {
			return counts, fmt.Errorf("plan: list approved for re-drive: %w", err)
		}
		for _, p := range approved {
			if p.TaskID != "" || seen[p.ID] {
				continue
			}
			// Ruling B (issue #177) + bughunt 2026-11-27 M1: a
			// quick-plan-tagged approved row is driven by the APPROVE
			// RESUMER (createTask + AdoptTask), never by Synthesize —
			// re-driving a zero-phase brief hits the completion guard
			// and marks the contract done while its execution never
			// ran (the M11 lie). M1 closes the dead-end the audit
			// found: the resumer is fire-once from ApprovePlan, so an
			// approved-and-unbound tagged row stranded by a resumer
			// failure (createTask error, nil registry/bus) sat forever.
			// The reclaimer now re-invokes the resumer idempotently (it
			// returns nil for an already-bound row). A row stamped with
			// an adopt failure is the C-5 degraded shape — the task is
			// already live unlinked — and stays skipped. A rig without
			// a wired resumer keeps the honest approved-unbound wait.
			if p.Kind == QuickPlanKind {
				if carriesAdoptFailure(p) {
					counts.skipped++
					continue
				}
				m.execMu.RLock()
				resumer := m.planExecResumer
				m.execMu.RUnlock()
				if resumer == nil {
					counts.skipped++
					continue
				}
				seen[p.ID] = true
				counts.redriven++
				m.logger.Info("plan reclaimer: re-invoking quick_plan execution resumer for an approved unbound contract",
					"plan_id", p.ID)
				if err := resumer(ctx, p.ID); err != nil {
					counts.failed++
					m.logger.Warn("plan reclaimer: quick_plan resumer re-drive failed",
						"plan_id", p.ID, "error", err)
				}
				continue
			}
			// C-5 (D5): a quick_plan row whose binding failed twice
			// stays approved UNBOUND on purpose — the real task is
			// already running unlinked. Re-driving Synthesize here
			// would hit the zero-phase completion guard and mark the
			// brief complete while its execution is live (the M11
			// lie). An ordinary synthesis error is NOT this shape and
			// still re-drives.
			if carriesAdoptFailure(p) {
				counts.skipped++
				continue
			}
			seen[p.ID] = true
			candidates = append(candidates, p.ID)
		}
		for _, id := range candidates {
			counts.redriven++
			if err := m.Synthesize(ctx, id); err != nil {
				counts.failed++
				m.logger.Warn("plan synthesis reclaimer: re-drive failed",
					"plan_id", id, "error", err)
			}
		}
	}

	return counts, nil
}

// StartSynthesisReclaimer launches the PERIODIC synthesis recovery loop
// (plan-remediation C-P2, audit M-8/M-9): the startup-only
// RecoverStrandedSynthesis wiring caught abandonment only at daemon boot, so a
// plan abandoned mid-run (cancelled ctx, panic in the expander) sat claimed
// until the next restart — and even then, reclaim-to-approved had no re-driver.
// This closes both halves: one immediate pass (preserving the startup
// invocation), then a pass every `interval` on ctx; the goroutine exits when
// ctx is cancelled. interval <= 0 selects defaultSynthesisReclaimInterval (5m).
// Nil-safe on a nil manager so daemon wiring can call it unconditionally.
func (m *PlanManager) StartSynthesisReclaimer(ctx context.Context, interval time.Duration) {
	if m == nil {
		return
	}
	if interval <= 0 {
		interval = defaultSynthesisReclaimInterval
	}
	runPass := func() {
		counts, err := m.runSynthesisReclaimPass(ctx)
		if err != nil {
			m.logger.Warn("plan synthesis reclaimer pass failed", "error", err)
		}
		if counts.reclaimed > 0 || counts.redriven > 0 {
			m.logger.Info("plan synthesis reclaimer pass",
				"reclaimed", counts.reclaimed,
				"redriven", counts.redriven,
				"failed", counts.failed)
		}
	}
	go func() {
		// Immediate startup pass: this replaces the old boot-time
		// RecoverStrandedSynthesis call, and the periodic loop keeps the
		// reclaim idiom for mid-run abandonment.
		runPass()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runPass()
			}
		}
	}()
}

// reservePlanFilePath atomically reserves an unused plan file path for slug,
// creating an empty placeholder with O_CREATE|O_EXCL so exactly one concurrent
// caller can win each candidate name (bughunt M1).
//
// A stat-then-write loop is NOT atomic: two callers both observe "missing" and
// both proceed to the same name. O_EXCL makes the create itself the test, so the
// loser simply advances to the next suffix.
func reservePlanFilePath(dir, slug string, logger *slog.Logger) (string, error) {
	// The plan directory may not exist yet on a fresh workspace. The previous
	// stat-then-write shape never needed it to (os.Stat on a missing path simply
	// reported "not exist"), so creating it here keeps that contract.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create plan dir %s: %w", dir, err)
	}
	for n := 1; ; n++ {
		name := slug + ".md"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.md", slug, n)
		}
		candidate := filepath.Join(dir, name)
		f, err := os.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			// Reserved. Close immediately; the caller writes the real content.
			if cerr := f.Close(); cerr != nil {
				return "", fmt.Errorf("close plan file placeholder %s: %w", candidate, cerr)
			}
			if n > 1 {
				logger.Info("plan file name collision; disambiguating", "file", candidate)
			}
			return candidate, nil
		}
		if !os.IsExist(err) {
			return "", fmt.Errorf("reserve plan file %s: %w", candidate, err)
		}
		// EEXIST: this candidate is taken, try the next suffix.
	}
}

// CreatePlan creates a new plan, stores it, writes the initial plan.md, and
// publishes a plan.created event.
func (m *PlanManager) CreatePlan(ctx context.Context, title, description, projectID, projectPath, sessionID string) (*Plan, error) {
	return m.CreatePlanWithGoal(ctx, title, description, projectID, projectPath, sessionID, "")
}

// CreatePlanWithGoal is CreatePlan with the owning goal id stamped on the
// plan BEFORE the store write (goal-completion leaf 03, SHARED-CONVENTIONS
// C6): the chat path resolves the session's goal via the dispatcher's
// GoalAnchorStore and persists the linkage atomically with creation instead
// of a follow-up SetPlanGoal update. An empty goalID is legacy-legal
// (chat with no resolvable employee keeps working).
func (m *PlanManager) CreatePlanWithGoal(ctx context.Context, title, description, projectID, projectPath, sessionID, goalID string) (*Plan, error) {
	dir := m.resolvePlanDir(projectPath)

	// Never clobber an existing plan file. slugify(title) can collide with a
	// plan from an earlier run (a common title like "plan the refactor" recurs
	// across sessions); WritePlanMarkdown overwrites unconditionally, which used
	// to silently re-stamp the old plan's plan_id/created meta while the store
	// held two plans pointing at one file. Disambiguate with a -2, -3, ...
	// suffix instead (mirrors the repo plan_id seq).
	//
	// The name is RESERVED with an atomic O_CREATE|O_EXCL create (bughunt M1), not
	// chosen with stat-then-write: two concurrent CreatePlan calls with the same
	// title both saw the base name missing and both picked "-2", so both wrote to
	// the same path — the exact clobber this guard exists to prevent, just at a
	// narrower window. The reserve-then-write loop lets exactly one caller win
	// each candidate; the loser advances to the next suffix. The placeholder file
	// is immediately closed and later overwritten by WritePlanMarkdown, so the
	// window in which an empty file is visible is a single write long.
	filePath, err := reservePlanFilePath(dir, slugify(title), m.logger)
	if err != nil {
		return nil, err
	}
	// The reserve created a real placeholder file. Every failure AFTER this
	// point must remove it, or the slug is consumed forever (the next plan of
	// the same title silently becomes -2) and an empty .md accumulates per
	// failure (bughunt LOW). Best-effort: the store row is the source of
	// truth, the placeholder is only the lease on the name.
	defer func() {
		if err != nil {
			_ = os.Remove(filePath)
		}
	}()

	plan := NewPlan(title, description, projectID, filePath, sessionID)
	plan.GoalID = goalID

	if err := m.store.CreatePlan(ctx, plan); err != nil {
		err = fmt.Errorf("create plan: %w", err)
		return nil, err
	}

	if sessionID != "" {
		if err := m.store.LinkSession(ctx, plan.ID, sessionID); err != nil {
			m.logger.Warn("failed to link session", "plan_id", plan.ID, "error", err)
		}
	}

	// Write initial plan.md with empty phases.
	if err := WritePlanMarkdown(filePath, plan, nil); err != nil {
		m.logger.Warn("failed to write initial plan markdown", "path", filePath, "error", err)
	}

	// Transition from planning -> draft.
	plan.State = StateDraft
	plan.UpdatedAt = time.Now().UTC()
	if err := m.store.SetPlanState(ctx, plan.ID, StateDraft); err != nil {
		err = fmt.Errorf("set plan state to draft: %w", err)
		return nil, err
	}
	// The create-path write is the plan machine's first edge (planning ->
	// draft, the one SetPlanState the table comments allow alongside the
	// lease primitives). Publish AFTER the write committed (plan leaf 02/04).
	m.publishPlanState(plan.ID, StatePlanning, StateDraft, kanban.EventReasonCreate)

	m.publishEvent("plan.created", map[string]any{
		"plan_id":    plan.ID,
		"title":      plan.Title,
		"project_id": plan.ProjectID,
	})

	m.logger.Info("plan created", "plan_id", plan.ID, "title", title)
	return plan, nil
}

// SubmitPlan transitions a plan from draft to pending_approval (or auto-approves).
//
// R2-5 (regression-review 2026-11-11): a plan sitting in PLANNING (the
// RevisePlan rework state) is accepted here via the guarded table's
// planning->draft edge — CompletePlanningRevision's transition is fired
// FIRST, so the revised plan re-enters the normal draft lifecycle instead of
// stranding in planning (SubmitPlan was draft-only and no production caller
// ever invoked CompletePlanningRevision). A non-planning plan keeps the
// byte-identical draft->pending_approval CAS. Without retention pruning
// touching planning rows promptly, the pre-fix behavior left every revised
// plan permanently unsubmitable.
func (m *PlanManager) SubmitPlan(ctx context.Context, planID string) error {
	// Planning-strand rescue: a revised plan reaches submit through the
	// ONE legal planning->draft writer. No-op (table-refused, CAS-guarded)
	// for every other state, so draft/pending_approval/... rows are
	// untouched and a concurrent racer that moved the row loses cleanly.
	// A missing row is surfaced by the draft CAS below, not silenced here.
	if err := m.CompletePlanningRevision(ctx, planID); err != nil && !errors.Is(err, ErrPlanNotFound) {
		m.logger.Debug("submit: plan not in planning — normal submit path", "plan_id", planID)
	}
	// Table-driven CAS (C-P4): draft -> pending_approval, with the from-set
	// pinned to draft — the pre-migration guard's exact accepted set.
	if err := m.transitionFrom(ctx, planID, []PlanState{StateDraft}, StatePendingApproval, kanban.EventReasonSubmit); err != nil {
		return err
	}
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}

	phases, err := m.store.GetPhases(ctx, planID)
	if err != nil {
		m.logger.Warn("failed to get phases for submit event", "plan_id", planID, "error", err)
	}
	totalSteps := 0
	for _, ph := range phases {
		totalSteps += ph.TotalSteps
	}
	m.publishEvent("plan.submitting", map[string]any{
		"plan_id":     planID,
		"title":       plan.Title,
		"phase_count": len(phases),
		"step_count":  totalSteps,
		// session_id scopes the chat notification: an empty value marks a
		// machine-originated (evolver sink) plan that belongs to NO chat
		// and must never render inside a user's conversation.
		"session_id": plan.SourceSession,
	})

	// Auto-approve if approval is not required.
	if !m.config.Approval.RequireApproval {
		m.logger.Info("auto-approving plan", "plan_id", planID)
		// Use empty session/by for auto-approval.
		if err := m.ApprovePlan(ctx, planID, "", "system"); err != nil {
			return fmt.Errorf("auto-approve plan: %w", err)
		}
	}

	m.logger.Info("plan submitted", "plan_id", planID)
	return nil
}

// ApprovePlan approves a pending plan, records the signoff, and triggers synthesis.
// The guard is the table-driven CAS (C-P4): pending_approval -> approved only.
// The from-set stays pinned to pending_approval — the table's
// synthesizing->approved row exists for the reclaimer's stranded-lease path,
// and a normal approve must never fire it (that would stomp a live expander).
//
// Issue #177 owner ruling B: a QUICK-PLAN-TAGGED row (Plan.Kind ==
// QuickPlanKind, no bound task) never runs the Synthesize tail. Its brief
// carries zero phases by construction, so Synthesize's zero-phase guard
// would complete the contract instantly WITHOUT executing it — the M11 lie
// at approve time. The tagged row instead routes to the execution resumer
// (daemon-wired createTask + AdoptTask + orchestrator dispatch, the SAME
// lane as the dispatcher's auto-approve branch). No resumer wired => the
// row stays approved unbound (never completed): honest degradation, and the
// synthesis reclaimer is kind-guarded so it can never silently expand it.
func (m *PlanManager) ApprovePlan(ctx context.Context, planID, sessionID, by string) error {
	if err := m.transitionFrom(ctx, planID, []PlanState{StatePendingApproval}, StateApproved, kanban.EventReasonApprove); err != nil {
		return err
	}

	signoff := NewPlanSignoff(planID, "", sessionID, by, "approved", "")
	if err := m.store.CreateSignoff(ctx, signoff); err != nil {
		return fmt.Errorf("create signoff: %w", err)
	}

	// T4 targeted update: stamp the approval columns on the CURRENT row
	// (re-read), not on a pre-transition copy — the state move is already
	// committed by the CAS above.
	now := time.Now().UTC()
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.ApprovedAt = &now
		p.ApprovedBy = by
		p.UpdatedAt = now
	}); err != nil {
		return err
	}

	m.publishEvent("plan.approved", map[string]any{
		"plan_id": planID,
		"by":      by,
	})

	m.logger.Info("plan approved", "plan_id", planID, "by", by)

	// Ruling B branch (checked AFTER the approval commits so a racer's
	// state is read fresh): a tagged, task-less quick_plan contract routes
	// to execution, never to the zero-phase completion trap.
	if fresh, err := m.store.GetPlan(ctx, planID); err == nil && fresh.Kind == QuickPlanKind && fresh.TaskID == "" {
		m.resumeQuickPlanExecution(ctx, fresh)
		return nil
	}

	// Synthesis is best-effort once approval is committed. A failure here must
	// not fail the operator approve RPC or roll back the CAS, signoff, or
	// approval columns — only those earlier errors stay fatal.
	// runSynthesisReclaimPass re-drives approved plans that have no live task.
	//
	// Per-goal outcome (issue #148): a sibling create — several goals' plans
	// approved one after another — must never be aborted by this plan's
	// expansion failure, so the call still returns nil. The failure rides on
	// the plan row itself (synthesis_error column) instead of the return
	// value: operators and the resume sweep see WHICH plan failed and why,
	// and a successful re-drive clears it.
	if err := m.Synthesize(ctx, planID); err != nil {
		m.logger.Error("synthesize plan after approval failed",
			"plan_id", planID, "error", err)
		if markErr := m.updatePlanColumns(ctx, planID, func(p *Plan) {
			p.SynthesisError = err.Error()
			p.UpdatedAt = time.Now().UTC()
		}); markErr != nil {
			m.logger.Warn("failed to record synthesis error on plan row",
				"plan_id", planID, "error", markErr)
		}
		return nil
	}

	return nil
}

// RejectPlan rejects a pending plan.
func (m *PlanManager) RejectPlan(ctx context.Context, planID, sessionID, by, reason string) error {
	// Table-driven CAS first (C-P4): pending_approval -> cancelled. The
	// signoff is written only when this caller WINS the transition, so a
	// losing racer leaves no duplicate audit row behind.
	if err := m.transitionFrom(ctx, planID, []PlanState{StatePendingApproval}, StateCancelled, kanban.EventReasonReject); err != nil {
		return err
	}
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}

	signoff := NewPlanSignoff(planID, "", sessionID, by, "rejected", reason)
	if err := m.store.CreateSignoff(ctx, signoff); err != nil {
		return fmt.Errorf("create signoff: %w", err)
	}

	m.publishEvent("plan.rejected", map[string]any{
		"plan_id": planID,
		"title":   plan.Title,
		"by":      by,
		"reason":  reason,
		// Prefer the plan's owning session; fall back to the acting
		// session so the notification scopes to a chat when possible.
		"session_id": firstNonEmpty(plan.SourceSession, sessionID),
	})

	m.logger.Info("plan rejected", "plan_id", planID, "by", by)
	return nil
}

// RevisePlan requests revision of a plan, sending it back to planning state.
// The from-set is the table's edges into planning — pending_approval,
// cancelled, draft, and FAILED (audit F7: the failed->planning row lands in
// planTransitions, so a failed plan is revisable; leaf 06's
// TestRevisePlanAcceptsFailed tests exactly that row).
func (m *PlanManager) RevisePlan(ctx context.Context, planID, sessionID, feedback string) error {
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}

	// Check revision count.
	if m.config.Approval.MaxRevisions > 0 {
		revCount, err := m.store.GetRevisionCount(ctx, planID)
		if err != nil {
			return fmt.Errorf("get revision count: %w", err)
		}
		if revCount >= m.config.Approval.MaxRevisions {
			return fmt.Errorf("plan %s has reached max revisions (%d)", planID, m.config.Approval.MaxRevisions)
		}
	}

	// Table-driven CAS second, from-set pinned to the revise command's
	// accepted states (leaf doc: pending_approval, cancelled, failed). The
	// table's draft->planning row serves the rework path, not this command.
	// The CAS pins the observed state, so a racer that moved the row
	// between the read above and this write loses.
	if err := m.transitionFrom(ctx, planID,
		[]PlanState{StatePendingApproval, StateCancelled, StateFailed}, StatePlanning, kanban.EventReasonRevise); err != nil {
		return err
	}

	signoff := NewPlanSignoff(planID, "", sessionID, "", "revision_requested", feedback)
	if err := m.store.CreateSignoff(ctx, signoff); err != nil {
		return fmt.Errorf("create signoff: %w", err)
	}

	// T4 targeted update: revision_count/updated_at on the CURRENT row.
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.RevisionCount++
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return err
	}
	plan.RevisionCount++

	m.publishEvent("plan.revised", map[string]any{
		"plan_id":        planID,
		"revision_count": plan.RevisionCount,
		"feedback":       feedback,
	})

	m.logger.Info("plan revised", "plan_id", planID, "revision_count", plan.RevisionCount)
	return nil
}

// CompletePlanningRevision returns a revised plan from planning to draft
// (bughunt 2026-11-10 B3): RevisePlan legally moves plans INTO planning, but
// the frozen table previously had NO edges out of it, so every revised plan
// stranded forever — SubmitPlan requires draft, ApprovePlan requires
// pending_approval, and PruneStalePlans declined to touch planning rows. The
// revision writer (the plan-compiler / revision rework path) calls this once
// the revised content is written back, handing the plan to the normal draft
// lifecycle (SubmitPlan -> ApprovePlan -> ...). The table's planning->draft
// row is the only legal writer; anything else is refused by the guarded CAS.
func (m *PlanManager) CompletePlanningRevision(ctx context.Context, planID string) error {
	if err := m.transitionFrom(ctx, planID, []PlanState{StatePlanning}, StateDraft, kanban.EventReasonRevisionDone); err != nil {
		return err
	}
	m.publishEvent("plan.revision_completed", map[string]any{
		"plan_id": planID,
	})
	m.logger.Info("plan revision completed, returned to draft", "plan_id", planID)
	return nil
}

// ConfirmPlan confirms a completed plan after review.
func (m *PlanManager) ConfirmPlan(ctx context.Context, planID, sessionID, by string) error {
	// Table-driven CAS FIRST (C-P4): completed/failed/cancelled -> confirmed.
	// The signoff and the confirmation columns are written only when this
	// caller WINS, so a racer (e.g. a concurrent CancelPlan) neither clobbers
	// the row nor leaves a duplicate audit trail. The old shape — read,
	// guard, signoff, full-row UpdatePlan from the stale copy — lost both:
	// last-writer-wins on the state AND stomped the live
	// task_id/synthesis_lease_until columns of the pre-transition copy (T4).
	if err := m.transition(ctx, planID, StateConfirmed, kanban.EventReasonConfirm); err != nil {
		return err
	}
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}

	signoff := NewPlanSignoff(planID, "", sessionID, by, "confirmed", "")
	if err := m.store.CreateSignoff(ctx, signoff); err != nil {
		return fmt.Errorf("create signoff: %w", err)
	}

	// T4 targeted update: confirmation columns on the CURRENT row (re-read),
	// which already carries the winner's state and any lease/task columns.
	now := time.Now().UTC()
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.ConfirmedAt = &now
		p.ConfirmedBy = by
		p.UpdatedAt = now
	}); err != nil {
		return err
	}

	// Cascade the confirmation onto the plan's phases (leaf 02 T3, audit
	// M-6): PhaseConfirmed had zero writers, so phase rows kept their
	// pre-confirm state forever. Every phase that has RESOLVED — completed
	// or failed — moves to PhaseConfirmed; pending/in_progress phases are
	// left alone (they never resolved, so signing off the plan's outcome
	// does not retroactively confirm their work). Best-effort per phase with
	// no new bus event and unchanged payload shapes (the phase_state intake
	// mirror is fail-soft and only tracks live transitions; plan.confirmed
	// remains the plan-level truth for the confirmation).
	phases, phaseErr := m.store.GetPhases(ctx, planID)
	if phaseErr != nil {
		m.logger.Warn("failed to get phases for plan.md update", "plan_id", planID, "error", phaseErr)
	} else {
		cascaded := 0
		for _, ph := range phases {
			if ph.State != PhaseCompleted && ph.State != PhaseFailed {
				continue
			}
			if err := m.store.SetPhaseState(ctx, ph.ID, PhaseConfirmed); err != nil {
				m.logger.Warn("failed to cascade phase confirmed", "plan_id", planID, "phase_id", ph.ID, "error", err)
				continue
			}
			ph.State = PhaseConfirmed
			cascaded++
		}
		if cascaded > 0 {
			// Re-read so the plan.md tail below renders the confirmed phase
			// states instead of the pre-cascade snapshot.
			if refreshed, rErr := m.store.GetPhases(ctx, planID); rErr == nil {
				phases = refreshed
			}
		}
	}

	// Update plan.md to reflect confirmed state.
	if err := UpdatePlanStatus(plan.FilePath, StateConfirmed, phasesToValues(phases)); err != nil {
		m.logger.Warn("failed to update plan.md on confirm", "plan_id", planID, "error", err)
	}

	m.publishEvent("plan.confirmed", map[string]any{
		"plan_id": planID,
		"title":   plan.Title,
		"by":      by,
		// Prefer the plan's owning session; fall back to the acting
		// session so the notification scopes to a chat when possible.
		"session_id": firstNonEmpty(plan.SourceSession, sessionID),
	})

	m.logger.Info("plan confirmed", "plan_id", planID, "by", by)
	return nil
}

// CancelPlan cancels a plan for the given reason.
func (m *PlanManager) CancelPlan(ctx context.Context, planID, reason string) error {
	// Table-driven CAS (C-P4): cancelled's from-set (draft, pending_approval,
	// approved, synthesizing, executing) is exactly the old non-terminal
	// guard's accepted set minus completed/planning — the audited table has
	// no edge into cancelled from those states (see planTransitions; delta
	// noted in the leaf report).
	if err := m.transition(ctx, planID, StateCancelled, kanban.EventReasonCancel); err != nil {
		return err
	}

	// F8 cascade (leaf 06 T2): a cancelled plan must not orphan its phases
	// or leave live child tasks running. Read the phase rows BEFORE the
	// transition bookkeeping below so the cascade sees the synthesis-time
	// child task ids even for a plan whose maps were never restored.
	phases, phErr := m.store.GetPhases(ctx, planID)
	if phErr != nil {
		// Best-effort parity with the sibling lifecycle writes: the plan
		// row is already cancelled; a phase read failure is logged, not
		// a cancel failure (the operator's stop intent already committed).
		m.logger.Warn("cancel cascade: failed to read phases", "plan_id", planID, "error", phErr)
		phases = nil
	}

	// Phase rollback: pending/in_progress phases reset to 'pending' per the
	// leaf's Q2 rule (cancelled plan -> phases back to pending, NOT failed —
	// a revise->re-run loop restarts them; the cancel itself is not a phase
	// failure). Completed/confirmed/failed phases are terminal records of
	// what already happened and stay untouched.
	for _, ph := range phases {
		if ph.State == PhasePending || ph.State == PhaseInProgress {
			if err := m.store.SetPhaseState(ctx, ph.ID, PhasePending); err != nil {
				m.logger.Warn("cancel cascade: failed to reset phase", "plan_id", planID, "phase_id", ph.ID, "error", err)
			}
		}
	}

	// Task cancellation through the existing task-cancel machinery: the
	// plan's parent task plus every child task bound to a phase. The seam
	// is optional (TaskCanceller); a creator without it (unit tests,
	// legacy adapters) skips this step rather than failing the cancel.
	if canceller, ok := m.taskCreator.(TaskCanceller); ok && m.taskCreator != nil {
		cancelTask := func(taskID string) {
			if taskID == "" {
				return
			}
			if cerr := canceller.CancelTask(ctx, taskID, "plan cancelled: "+reason); cerr != nil {
				m.logger.Warn("cancel cascade: task cancel failed", "plan_id", planID, "task_id", taskID, "error", cerr)
			}
		}
		// Parent task: from the durable plan row first, then the in-memory
		// map (Synthesize records both; a pre-restore manager may only
		// have the map).
		if p, gerr := m.store.GetPlan(ctx, planID); gerr == nil && p != nil {
			cancelTask(p.TaskID)
			m.mu.RLock()
			parentMapped := m.taskPlanMap[p.TaskID] == p.ID
			m.mu.RUnlock()
			if p.TaskID == "" && !parentMapped {
				// Nothing durable to cancel; child tasks below still ride
				// their phase rows' task_id.
				m.logger.Debug("cancel cascade: plan has no parent task", "plan_id", planID)
			}
		}
		for _, ph := range phases {
			if ph.TaskID != "" {
				cancelTask(ph.TaskID)
			}
		}
	} else if m.taskCreator != nil {
		m.logger.Debug("cancel cascade: taskCreator lacks TaskCanceller seam; phases-only cancel", "plan_id", planID)
	}

	m.publishEvent("plan.cancelled", map[string]any{
		"plan_id": planID,
		"reason":  reason,
	})

	m.logger.Info("plan cancelled", "plan_id", planID, "reason", reason)
	return nil
}

// PruneStalePlans applies age-based retention to THIS manager's store (the
// evolver sink points it at the dedicated plans-evolver store, so it only
// ever touches machine-originated plans). For every plan whose UpdatedAt is
// older than retentionDays:
//   - draft / cancelled / failed rows are DELETED (row + its markdown file);
//   - a stale pending_approval / planning / approved plan is CANCELLED first
//     (never silently dropped) so a human queue drains instead of aging
//     forever, then left for the next cycle's delete once terminal.
//
// Executing / synthesizing / completed / confirmed plans are never touched:
// executing is live work, and completed/confirmed are the audit record of
// applied changes. Returns counts of deleted and cancelled plans. A
// retentionDays <= 0 disables the sweep (0,0,nil). Best-effort per plan: one
// plan's error is logged and does not abort the sweep.
//
// Rationale (evolver decision brief 2026-10-22, item 4): the evolver sink
// grew to 12,477 plans / 50 MB because nothing ever aged out a draft or a
// proposal nobody reviewed. Creation-time caps bound the pending queue but
// not the accumulated draft/cancelled history; this is the retention half.
func (m *PlanManager) PruneStalePlans(ctx context.Context, retentionDays int) (deleted, cancelled int, err error) {
	if m == nil || retentionDays <= 0 {
		return 0, 0, nil
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays)

	// Enumerate the states retention may act on. ListPlansByState is bounded
	// by limit; pass a generous cap so a large backlog drains in one cycle
	// (each pass is a cheap indexed scan). Terminal drafts/cancelled/failed
	// are deleted; stale open states are cancelled.
	deletable := []PlanState{StateDraft, StateCancelled, StateFailed}
	cancellable := []PlanState{StatePendingApproval, StateApproved, StatePlanning}

	// Stale planning rows are cancellable since B3 (bughunt 2026-11-10):
	// the transition table now carries planning -> cancelled exactly so
	// retention can prune the backlog of revised plans that were never
	// returned to draft. The old behavior — count-and-warn, no action —
	// existed only because the frozen table had no edge to fire.

	for _, state := range cancellable {
		plans, lerr := m.store.ListPlansByState(ctx, state, 10000)
		if lerr != nil {
			m.logger.Warn("retention: list plans failed", "state", state, "error", lerr)
			err = lerr
			continue
		}
		for _, p := range plans {
			if p == nil || p.UpdatedAt.After(cutoff) {
				continue
			}
			if cerr := m.CancelPlan(ctx, p.ID, fmt.Sprintf("retention: pending over %d days", retentionDays)); cerr != nil {
				m.logger.Warn("retention: cancel stale plan failed", "plan_id", p.ID, "error", cerr)
				err = cerr
				continue
			}
			cancelled++
		}
	}

	for _, state := range deletable {
		plans, lerr := m.store.ListPlansByState(ctx, state, 10000)
		if lerr != nil {
			m.logger.Warn("retention: list plans failed", "state", state, "error", lerr)
			err = lerr
			continue
		}
		for _, p := range plans {
			if p == nil || p.UpdatedAt.After(cutoff) {
				continue
			}
			// Remove the markdown file first (best-effort: a missing or
			// already-gone file is not a delete failure), then the row.
			if p.FilePath != "" {
				if rmErr := os.Remove(p.FilePath); rmErr != nil && !os.IsNotExist(rmErr) {
					m.logger.Warn("retention: remove plan file failed", "plan_id", p.ID, "path", p.FilePath, "error", rmErr)
				}
			}
			if derr := m.store.DeletePlan(ctx, p.ID); derr != nil {
				m.logger.Warn("retention: delete stale plan failed", "plan_id", p.ID, "error", derr)
				err = derr
				continue
			}
			deleted++
		}
	}

	if deleted > 0 || cancelled > 0 {
		m.logger.Info("retention pruned stale plans",
			"deleted", deleted, "cancelled", cancelled, "retention_days", retentionDays)
	}
	return deleted, cancelled, err
}

// synthesisReleaseTarget is the optional store seam that restores a failed
// expansion to a caller-chosen state. ReleasePlanSynthesis always writes
// draft; an approved plan must come back to approved so the approval stands
// and runSynthesisReclaimPass can re-drive it. A store without the seam
// keeps the draft release.
type synthesisReleaseTarget interface {
	ReleasePlanSynthesisTo(ctx context.Context, id string, restore PlanState) error
}

func releaseSynthesisTo(store PlanStore, ctx context.Context, id string, restore PlanState) error {
	if rel, ok := store.(synthesisReleaseTarget); ok {
		return rel.ReleasePlanSynthesisTo(ctx, id, restore)
	}
	return store.ReleasePlanSynthesis(ctx, id)
}

// TaskLookup is the OPTIONAL read seam behind the stalled-executing sweep:
// the manager needs "is the parent task terminal?" but the task store lives
// outside its PlanStore. The daemon's taskCreatorAdapter satisfies it via
// registry.Get; a creator without the seam simply leaves the missing-task
// arm disabled (the sweep still covers plans with no task_id).
type TaskLookup interface {
	GetTask(ctx context.Context, taskID string) (*task.Task, error)
}

// ---------------------------------------------------------------------------
// Stalled-executing sweep (leaf 10, 20261121 interactive-usability)
// ---------------------------------------------------------------------------

// SweepStalledExecuting fails executing plans whose work has demonstrably
// stopped: the parent task is MISSING (never recorded or lost to a
// mid-expansion crash) or terminal-FAILED, and the plan's UpdatedAt sits
// beyond the `window`. Each swept plan transitions executing -> failed
// through the guarded CAS and publishes plan.failed {plan_id, session_id,
// reason} on the existing critical topic — the same payload contract as
// failPlan, so client surfaces (leaf 03 rendering) light up without a new
// event. A COMPLETED parent is left alone: OnTaskCompleted owns honest
// completion, and this sweep must never complete a plan it did not verify
// phase-by-phase.
//
// window <= 0 disables the sweep entirely (0, nil) — the config knob is
// plans.stalled_executing_sweep, default 6h, and an explicit zero is the
// documented off switch. Best-effort per plan: one plan's error is logged
// and does not abort the sweep. Returns the number of plans swept.
func (m *PlanManager) SweepStalledExecuting(ctx context.Context, window time.Duration) (int, error) {
	if m == nil || window <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().Add(-window)
	plans, err := m.store.ListPlansByState(ctx, StateExecuting, 10000)
	if err != nil {
		return 0, fmt.Errorf("plan: list executing for stalled sweep: %w", err)
	}
	lookup, _ := m.taskCreator.(TaskLookup)
	swept := 0
	for _, p := range plans {
		if p == nil || p.UpdatedAt.After(cutoff) {
			continue
		}
		stalled, reason := m.stalledExecutingReason(ctx, p, lookup)
		if !stalled {
			continue
		}
		if err := m.transition(ctx, p.ID, StateFailed, kanban.EventReasonFail); err != nil {
			m.logger.Warn("stalled-executing sweep: transition failed",
				"plan_id", p.ID, "error", err)
			continue
		}
		swept++
		m.logger.Info("stalled-executing sweep failed plan",
			"plan_id", p.ID, "task_id", p.TaskID, "reason", reason)
		// Stamp plan.md with the failed outcome, exactly like canonical
		// failPlan:1835. Without this the status file still says
		// "executing" while the store row and the bus event say "failed",
		// so any reader of plan.md sees a lie. Best-effort: a missing or
		// unwritable plan file must not abort the sweep or undo the
		// transition already committed above (audit L8).
		phases, phaseErr := m.store.GetPhases(ctx, p.ID)
		if phaseErr != nil {
			m.logger.Warn("stalled-executing sweep: failed to get phases for plan.md update",
				"plan_id", p.ID, "error", phaseErr)
		}
		if updateErr := UpdatePlanStatus(p.FilePath, StateFailed, phasesToValues(phases)); updateErr != nil {
			m.logger.Warn("stalled-executing sweep: failed to update plan.md on failure",
				"plan_id", p.ID, "file_path", p.FilePath, "error", updateErr)
		}
		// Render keys for the TUI/GUI failure cards (bughunt 2026-11-24
		// M7). Counts come from the phases fetched above for plan.md:
		// the ListPlansByState row does not carry the Phases slice, so
		// p.Phases/p.TotalSteps() would always be 0 here.
		sweepSteps := 0
		for _, ph := range phases {
			if ph != nil {
				sweepSteps += ph.TotalSteps
			}
		}
		m.publishEvent("plan.failed", map[string]any{
			"plan_id":     p.ID,
			"session_id":  p.SourceSession,
			"reason":      reason,
			"title":       p.Title,
			"phase_count": len(phases),
			"step_count":  sweepSteps,
		})
	}
	return swept, nil
}

// stalledExecutingReason decides whether one executing plan is stalled and
// returns the actionable reason for its plan.failed payload.
func (m *PlanManager) stalledExecutingReason(ctx context.Context, p *Plan, lookup TaskLookup) (bool, string) {
	if p.TaskID == "" {
		// The parent task was never recorded: the mid-expansion crash
		// shape. Nothing can advance this plan.
		return true, "plan stalled in executing: no synthesized task recorded"
	}
	if lookup == nil {
		// No read seam: cannot verify the task; leave the plan alone.
		return false, ""
	}
	tk, err := lookup.GetTask(ctx, p.TaskID)
	if err != nil {
		// Distinguish a genuinely missing parent from a transient store
		// error (locked db, I/O blip). Only ErrTaskNotFound proves the
		// parent is gone; any other error leaves the plan alone so a
		// healthy executing plan is not failed by a passing fault.
		if !errors.Is(err, task.ErrTaskNotFound) {
			m.logger.Warn("stalled-executing sweep: parent task lookup failed; leaving plan alone",
				"plan_id", p.ID, "task_id", p.TaskID, "error", err)
			return false, ""
		}
		return true, fmt.Sprintf("plan stalled in executing: parent task %s is missing", p.TaskID)
	}
	if tk == nil {
		return true, fmt.Sprintf("plan stalled in executing: parent task %s is missing", p.TaskID)
	}
	// Bughunt 2026-11-27 M1: a quick_plan contract whose parent task sat in
	// `pending` past the window is stalled. The strategic planner task on
	// this lane IS scheduled (unlike the never-scheduled synthesis parent
	// below), so pending forever means the orchestrator.plan dispatch was
	// lost (the resumer's publish-failure shape) and nothing will ever
	// advance it. The phase consult below cannot see this shape: a
	// quick_plan contract carries zero phases, so totalSteps stays 0 and
	// the all-terminal bail fires first.
	if p.Kind == QuickPlanKind && tk.State == task.StatePending {
		return true, fmt.Sprintf("plan stalled in executing: quick_plan parent task %s stuck in pending past the stall window", p.TaskID)
	}
	if tk.State == task.StateFailed {
		return true, fmt.Sprintf("plan stalled in executing: parent task %s already failed", p.TaskID)
	}
	// A completed parent is OnTaskCompleted's business; a failed parent is
	// handled above. Every other live state (pending/planning/executing) is
	// normally still moving — BUT the synthesized parent is NEVER scheduled
	// (Synthesize creates it with taskCreator.CreateTask and no
	// ScheduleSteps), so it sits at `pending` forever while the plan's own
	// phases record the real progress. BUGHUNT 2026-11-24 H4: the sweep
	// only caught missing/failed parents and missed its own target shape —
	// "all children terminal, OnTaskCompleted lost". When the parent is
	// live, consult the PLAN's phase records: if every phase has all its
	// steps terminal (completed or failed, no zero-step phases), nothing
	// can advance this plan and it is stalled.
	if tk.State != task.StateFailed {
		phases, phaseErr := m.store.GetPhases(ctx, p.ID)
		if phaseErr != nil {
			m.logger.Warn("stalled-executing sweep: phase lookup failed; leaving plan alone",
				"plan_id", p.ID, "error", phaseErr)
			return false, ""
		}
		allTerminal, totalSteps := true, 0
		for _, ph := range phases {
			if ph == nil {
				continue
			}
			totalSteps += ph.TotalSteps
			if ph.CompletedSteps+ph.FailedSteps < ph.TotalSteps {
				allTerminal = false
				break
			}
		}
		// A zero-step plan has no phase record of progress; leave it to
		// the zero-phase guard / reclaimer, not the stall sweep.
		if totalSteps > 0 && allTerminal {
			return true, fmt.Sprintf("plan stalled in executing: all %d steps terminal but the parent task %s never finalized (%s state)", totalSteps, p.TaskID, tk.State)
		}
	}
	return false, ""
}

// ---------------------------------------------------------------------------
// Synthesis
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Quick-plan adoption (plan-contract tree 20261125-plan-contract-quickplan,
// leaf 01, master C-1; decisions D1/D2; closes bughunt 2026-11-24 M11)
// ---------------------------------------------------------------------------

// SubmitForApproval moves a draft plan to pending_approval for HUMAN
// sign-off, skipping the require_approval-config auto-approve tail that
// SubmitPlan would fire. This is the C-3 true posture: the intent (the user
// explicitly asked to approve before execution) gates the park, not the
// config. Idempotent for crash re-drive: an already-parked or already-
// approved row returns nil; any other state is refused with
// ErrPlanNotModifiable so a completed/cancelled row can never be re-parked.
//
// The kind argument stamps the PARKING LANE onto the row's Plan.Kind
// column (issue #177 owner ruling B): the quick_plan dispatcher passes
// QuickPlanKind so a later operator plan.approve can branch the parked
// brief into execution instead of Synthesize's zero-phase completion
// guard; every other parker passes "" (the legacy, non-quick-plan shape).
// The stamp rides the same targeted-column write that already carries the
// park, so a pre-column database never sees it and a stamped park cannot
// half-park (state CAS committed, stamp lost).
func (m *PlanManager) SubmitForApproval(ctx context.Context, planID string, kind string) error {
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("submit for approval: %w", err)
	}
	switch plan.State {
	case StatePendingApproval, StateApproved:
		// Already past the draft gate (re-drive after a mid-sequence
		// crash). A re-park carrying a lane kind still stamps it: the
		// quick_plan crash re-drive may reach this branch with the
		// column write of the first park lost between the CAS and the
		// stamp, and approve's branch depends on the marker surviving.
		if kind != "" && plan.Kind != kind {
			if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
				p.Kind = kind
				p.UpdatedAt = time.Now().UTC()
			}); err != nil {
				return err
			}
		}
		return nil
	case StateDraft, StatePlanning:
		// Planning rows re-enter draft via the same rescue SubmitPlan uses.
		if err := m.CompletePlanningRevision(ctx, planID); err != nil && !errors.Is(err, ErrPlanNotFound) {
			m.logger.Debug("submit-for-approval: plan not in planning — normal submit path", "plan_id", planID)
		}
		if err := m.transitionFrom(ctx, planID, []PlanState{StateDraft}, StatePendingApproval, kanban.EventReasonSubmit); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: plan %s is in state %s, SubmitForApproval needs draft", ErrPlanNotModifiable, planID, plan.State)
	}

	// Park-time lane stamp (ruling B): only rows parked BY THE QUICKPLAN
	// LANE carry the marker, and only a non-empty kind writes. Plain
	// parks (kind "") leave the column at its committed value untouched
	// — no UPDATE at all on the legacy path, so non-quick-plan parks stay
	// byte-identical to the pre-ruling shape.
	if kind != "" {
		if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
			p.Kind = kind
			p.UpdatedAt = time.Now().UTC()
		}); err != nil {
			return err
		}
	}

	phases, err := m.store.GetPhases(ctx, planID)
	if err != nil {
		m.logger.Warn("failed to get phases for submit event", "plan_id", planID, "error", err)
	}
	totalSteps := 0
	for _, ph := range phases {
		totalSteps += ph.TotalSteps
	}
	m.publishEvent("plan.submitting", map[string]any{
		"plan_id":     planID,
		"title":       plan.Title,
		"phase_count": len(phases),
		"step_count":  totalSteps,
		"session_id":  plan.SourceSession,
	})
	m.logger.Info("plan submitted for approval", "plan_id", planID)
	return nil
}

// SubmitAndApproveNoSynthesis is the quick_plan submit posture: draft ->
// pending_approval -> approved (CAS chain identical to SubmitPlan's
// auto-approve tail) with the approval signoff recorded by="system", but
// WITHOUT invoking Synthesize. The quick_plan decomposition lives in the
// strategic planner task, not in the plan machine — and Synthesize on a
// zero-phase draft completes the plan instantly, the exact M11 zombie/lie
// trap. The caller follows with AdoptTask to bind the already-running task.
//
// Concurrency contract: every step is the existing CAS writer (a concurrent
// TUI approve/reject loses or wins exactly one edge cleanly, never both);
// no synthesis lease is taken because no expansion runs here. A mid-sequence
// failure leaves the row at the last committed state for a re-drive, and the
// method is idempotent against that re-drive: an already-approved row
// returns nil. Any other starting state (executing, completed, cancelled)
// is refused with ErrPlanNotModifiable.
func (m *PlanManager) SubmitAndApproveNoSynthesis(ctx context.Context, planID string) error {
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("submit and approve: %w", err)
	}
	switch plan.State {
	case StateApproved:
		return nil // crash re-drive: the approve half already committed
	case StateDraft, StatePlanning:
		// The quick_plan auto-approve lane stamps its own park (ruling B
		// posture symmetry: every row this method mints is a quick-plan
		// contract, tagged or not).
		if err := m.SubmitForApproval(ctx, planID, QuickPlanKind); err != nil {
			return err
		}
	case StatePendingApproval:
		// Parked by the plain SubmitPlan path; approve straight through.
	default:
		return fmt.Errorf("%w: plan %s is in state %s, SubmitAndApproveNoSynthesis needs draft/pending_approval", ErrPlanNotModifiable, planID, plan.State)
	}
	return m.approveNoSynthesis(ctx, planID, "", "system")
}

// approveNoSynthesis is ApprovePlan's committed-approval sequence with the
// best-effort Synthesize call withheld. ApprovePlan is the thin wrapper that
// adds synthesis; both share the exact same CAS/signoff/columns/event body
// so an operator approve and the system quick-plan approve stay byte-
// equivalent up to the expansion trigger.
func (m *PlanManager) approveNoSynthesis(ctx context.Context, planID, sessionID, by string) error {
	if err := m.transitionFrom(ctx, planID, []PlanState{StatePendingApproval}, StateApproved, kanban.EventReasonApprove); err != nil {
		return err
	}

	signoff := NewPlanSignoff(planID, "", sessionID, by, "approved", "")
	if err := m.store.CreateSignoff(ctx, signoff); err != nil {
		return fmt.Errorf("create signoff: %w", err)
	}

	// T4 targeted update (same seam ApprovePlan uses): stamp the approval
	// columns on the CURRENT row, re-read after the CAS won.
	now := time.Now().UTC()
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.ApprovedAt = &now
		p.ApprovedBy = by
		p.UpdatedAt = now
	}); err != nil {
		return err
	}

	m.publishEvent("plan.approved", map[string]any{
		"plan_id": planID,
		"by":      by,
	})
	m.logger.Info("plan approved", "plan_id", planID, "by", by)
	return nil
}

// SetPlanExecutionResumer wires the daemon-side execution half for
// operator-approved quick-plan contracts (issue #177 ruling B). Nil-guarded
// per the setter convention: a nil argument leaves the previous resumer
// untouched and never panics; an unwired manager degrades to "stays
// approved, never completed" (ApprovePlan's tagged branch). The resumer
// runs on its OWN bounded goroutine (see resumeQuickPlanExecution), so the
// approve RPC replies as soon as the approval commits.
func (m *PlanManager) SetPlanExecutionResumer(fn func(ctx context.Context, planID string) error) {
	m.execMu.Lock()
	defer m.execMu.Unlock()
	if fn != nil {
		m.planExecResumer = fn
	}
}

// ApprovePlanForExecution is the ruling-B approve primitive: the exact
// ApprovePlan CAS/signoff/columns/event sequence (via approveNoSynthesis)
// with NO Synthesize tail and NO resumer dispatch — the caller owns the
// execution half (the daemon resumer calls createTask + AdoptTask after
// it). An already-approved row returns nil (crash re-drive); any other
// state is refused by approveNoSynthesis's transition CAS. ApprovePlan's
// tagged branch is this same sequence followed by the resumer dispatch;
// the method exists so an execution-driving caller never re-enters
// ApprovePlan through the resumer.
func (m *PlanManager) ApprovePlanForExecution(ctx context.Context, planID, by, sessionID string) error {
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("approve for execution: %w", err)
	}
	switch plan.State {
	case StateApproved, StateExecuting:
		return nil // re-drive: the approve half (or an adopt) already committed
	case StatePendingApproval:
		// straight through
	default:
		return fmt.Errorf("%w: plan %s is in state %s, ApprovePlanForExecution needs pending_approval/approved", ErrPlanNotModifiable, planID, plan.State)
	}
	return m.approveNoSynthesis(ctx, planID, sessionID, by)
}

// resumeQuickPlanExecution runs the ruling-B execution half for an
// approved, unbound, quick-plan-tagged row (called from ApprovePlan's
// tagged branch, after the approval committed). Posture mirrors the
// Synthesize tail's best-effort contract: the approve RPC never fails and
// the CAS/signoff/columns never roll back because of the execution half.
//
//   - Resumer wired: invoke it (createTask + AdoptTask + orchestrator
//     dispatch happen there). A failure is logged; the row stays approved
//     and unbound, re-drivable.
//   - No resumer: the row STAYS approved. Synthesize is never called —
//     that is the ruling (its zero-phase guard is the bug). The reclaimer
//     kind-skip keeps the row out of every silent expansion path, so the
//     brief waits honestly for an execution driver instead of lying about
//     completion.
func (m *PlanManager) resumeQuickPlanExecution(ctx context.Context, p *Plan) {
	m.execMu.RLock()
	resumer := m.planExecResumer
	m.execMu.RUnlock()
	if resumer == nil {
		m.logger.Info("quick_plan contract approved without an execution resumer: row stays approved unbound (ruling B — never zero-phase-completed)",
			"plan_id", p.ID)
		return
	}
	// Detach from the approve RPC's context (the operator may disconnect as
	// soon as the approve replies) but bound the resumer so a wedged task
	// store cannot leak a goroutine forever.
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	go func() {
		defer cancel()
		if err := resumer(gctx, p.ID); err != nil {
			m.logger.Error("quick_plan approve execution resumer failed; row stays approved for re-drive",
				"plan_id", p.ID, "error", err)
		}
	}()
}

// ErrTaskAlreadyBound reports that the plan already carries a DIFFERENT
// task; the adopter's task must not replace it.
var ErrTaskAlreadyBound = errors.New("plan already bound to a different task")

// AdoptFailurePrefix marks a SynthesisError written by MarkAdoptFailure
// (plan-contract tree 20261125-plan-contract-quickplan, master C-5 / parent
// ruling D5): the quick_plan dispatcher retried AdoptTask once and the
// second attempt also failed, so the contract row stays APPROVED and
// UNBOUND carrying this error text while the real task runs unlinked.
// The distinction that matters to the synthesis reclaimer: an ordinary
// SynthesisError means "expansion failed, re-drive it"; an
// adopt-prefixed one means "the plan machine already approved this brief —
// the only unbound-approved shape it must NOT touch, because re-driving
// Synthesize on a zero-phase quick_plan row would complete the brief while
// its task is still executing (the M11 lie)".
const AdoptFailurePrefix = "adopt task failed:"

// MarkAdoptFailure records a failed quick_plan task binding on the plan row
// (C-5/D5). The row keeps its committed state (approved) and every other
// column — updatePlanColumns is the T4 targeted-write seam, State is out of
// bounds by design — only SynthesisError/UpdatedAt move. Best-effort by
// contract: the dispatcher logs the write failure but the TURN proceeds
// regardless; the dispatched task is live, the contract row is degraded,
// not the turn.
func (m *PlanManager) MarkAdoptFailure(ctx context.Context, planID string, adoptErr error) error {
	if planID == "" {
		return errors.New("plan: MarkAdoptFailure requires a plan id")
	}
	if adoptErr == nil {
		return nil
	}
	msg := fmt.Sprintf("%s %s", AdoptFailurePrefix, adoptErr.Error())
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.SynthesisError = msg
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return fmt.Errorf("plan: mark adopt failure %s: %w", planID, err)
	}
	m.logger.Warn("quick_plan contract degraded: task binding failed twice",
		"plan_id", planID, "error", adoptErr)
	return nil
}

// carriesAdoptFailure reports whether an approved row is a degraded
// quick_plan contract the reclaimer must leave alone (C-5).
func carriesAdoptFailure(p *Plan) bool {
	return p != nil && strings.HasPrefix(p.SynthesisError, AdoptFailurePrefix)
}

// AdoptTask binds an externally-created task (the strategic planner's
// quick_plan task) to an approved plan as its PRIMARY task and moves the
// row approved -> synthesizing -> executing. This is the X2 linkage: the
// decomposition already happened in the task, so the plan machine adopts it
// instead of re-expanding it. The in-memory taskPlanMap entry is populated
// so OnTaskCompleted rolls the plan up from its bound task (D2), and the
// durable plan.TaskID column lets RestoreMappings rebuild that entry after
// a restart.
//
// No zero-phase Synthesize run happens here — that would complete the
// brief instantly (M11). No child phase tasks are created either: the
// adopted task IS the execution.
//
// Concurrency contract (simpler than Synthesize's lease by design — keep it
// that way): the exclusive bind is the store's ClaimPlanSynthesis CAS
// (moves the row to synthesizing ONLY while task_id IS NULL and the lease
// is free), so two concurrent adopters race on one UPDATE and exactly one
// wins; the loser is told via ErrTaskAlreadyBound/ErrPlanNotModifiable,
// never through a silent double-bind. The task_id + state + lease-clear
// land in ONE updatePlanColumns statement, mirroring Synthesize's success
// write, so there is no window where the row is claimed but unbound. Map
// inserts take m.mu (the same lock OnTaskCompleted reads under) and happen
// only after the durable write commits.
func (m *PlanManager) AdoptTask(ctx context.Context, planID, taskID string) error {
	if planID == "" || taskID == "" {
		return fmt.Errorf("%w: adopt requires plan id and task id", ErrPlanNotModifiable)
	}

	// Pre-check for the non-racing paths BEFORE touching the claim:
	// idempotent re-adopt (same task, row already executing) returns nil;
	// a foreign bound task or a not-yet-approved row is refused without
	// spending a claim attempt.
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("adopt task: %w", err)
	}
	if plan.TaskID == taskID {
		return nil // re-drive after a mid-sequence crash: already adopted
	}
	if plan.TaskID != "" {
		return fmt.Errorf("%w: plan %s bound to %s, refusing %s", ErrTaskAlreadyBound, planID, plan.TaskID, taskID)
	}
	if plan.State != StateApproved {
		return fmt.Errorf("%w: plan %s is in state %s, AdoptTask needs an approved unbound plan", ErrPlanNotModifiable, planID, plan.State)
	}

	// Exclusive bind: the claim CAS refuses a plan that already carries a
	// task_id (or a live lease), so this is the "task_id empty -> set" gate.
	claimed, err := m.store.ClaimPlanSynthesis(ctx, planID, synthesisLeaseDuration)
	if err != nil {
		return fmt.Errorf("claim plan for adoption: %w", err)
	}
	if !claimed {
		// A concurrent adopter won the row (or a stale lease is mid-
		// reclaim). Surface the outcome honestly, never a double-bind.
		fresh, gerr := m.store.GetPlan(ctx, planID)
		if gerr == nil && fresh.TaskID == taskID {
			return nil
		}
		if gerr == nil && fresh.TaskID != "" {
			return fmt.Errorf("%w: plan %s bound to %s, refusing %s", ErrTaskAlreadyBound, planID, fresh.TaskID, taskID)
		}
		return fmt.Errorf("%w: plan %s lost the adoption claim (state %s)", ErrPlanNotModifiable, planID, fresh.StateLabel())
	}
	m.publishPlanState(planID, plan.State, StateSynthesizing, kanban.EventReasonSynthesize)

	// The row is synthesizing with OUR lease. Commit task_id + executing +
	// lease discharge in one statement (Synthesize's success shape), then
	// publish, then register the rollup mapping.
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.TaskID = taskID
		p.State = StateExecuting
		p.SynthesisLeaseUntil = nil
		p.SynthesisError = ""
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		// Release back to approved so the reclaimer/dispatcher can re-drive.
		if rerr := releaseSynthesisTo(m.store, ctx, planID, StateApproved); rerr != nil {
			m.logger.Error("failed to release adoption claim after bind failure", "plan_id", planID, "error", rerr)
		}
		return fmt.Errorf("bind adopted task: %w", err)
	}
	m.publishPlanState(planID, StateSynthesizing, StateExecuting, kanban.EventReasonExecuting)
	m.publishEvent("plan.executing", map[string]any{
		"plan_id":    planID,
		"title":      plan.Title,
		"task_id":    taskID,
		"session_id": plan.SourceSession,
	})

	// Rollup mapping (D2): OnTaskCompleted(taskID) finds the plan and, as
	// the PARENT task (no phaseTaskMap entry), completes it through
	// completePlan's honest phase check.
	m.mu.Lock()
	m.taskPlanMap[taskID] = planID
	m.mu.Unlock()

	m.logger.Info("plan adopted its task",
		"plan_id", planID,
		"task_id", taskID,
		"state", StateExecuting,
	)
	return nil
}

// StateLabel renders the plan's state for error text, tolerating a nil
// receiver-free read failure path (fresh may be nil when GetPlan errored).
func (p *Plan) StateLabel() string {
	if p == nil {
		return "<unknown>"
	}
	return string(p.State)
}

// Synthesize creates the task hierarchy from the plan: a parent task with child
// tasks for each phase, and TaskSteps for each parsed step within a phase.
// This method is idempotent: if the plan already has a TaskID, it returns nil
// without re-creating tasks.
func (m *PlanManager) Synthesize(ctx context.Context, planID string) (retErr error) {
	if m.taskCreator == nil {
		return fmt.Errorf("synthesize plan %s: no task creator configured", planID)
	}

	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}

	// Idempotency guard: if the plan already has a TaskID, synthesis was
	// already performed (e.g., by a concurrent ApprovePlan or a restart).
	if plan.TaskID != "" {
		m.logger.Info("synthesize: plan already has task, skipping",
			"plan_id", planID, "task_id", plan.TaskID)
		return nil
	}

	// Ruling B (issue #177): a quick-plan-tagged row NEVER runs the
	// synthesis tail. Its decomposition lives in the strategic planner
	// task the approve resumer adopts (SubmitAndApproveNoSynthesis's
	// contract, extended to the operator approve path); Synthesize here
	// would hit the zero-phase guard below and COMPLETE the brief without
	// executing it — the exact lie the ruling forbids. Every caller
	// (ApprovePlan's non-tagged tail, the reclaimer's kind-skip) keeps the
	// tagged row out of this method; the guard is the last line.
	if plan.Kind == QuickPlanKind {
		m.logger.Info("synthesize: quick_plan-tagged contract refuses synthesis (ruling B: approve resumer owns execution)",
			"plan_id", planID)
		return nil
	}

	// CLAIM before creating anything (bughunt 2026-10-08). The TaskID guard
	// above is correct but unreachable after a mid-expansion failure: this
	// function creates the parent task ~20 lines BEFORE it records task_id, so
	// any error in between (a failed CreateTaskStep, the depends_on resolution,
	// a daemon restart) returned with the task created and task_id never
	// written — leaving the plan at draft+empty-task_id, indistinguishable from
	// a plan that had never been expanded. With plan approval auto-granted, the
	// next SubmitPlan re-fired the state CAS and re-expanded, forever:
	// 797 draft plans produced 20.7M orphan tasks at ~14k/s.
	//
	// Claiming first makes "expanded but died" a VISIBLE state instead of an
	// invisible one. The lease means a live claim blocks a concurrent expander,
	// while an expired one (the daemon died) is re-claimable so a single dead
	// claim cannot strand a plan forever.
	claimed, err := m.store.ClaimPlanSynthesis(ctx, planID, synthesisLeaseDuration)
	if err != nil {
		return fmt.Errorf("claim plan for synthesis: %w", err)
	}
	if !claimed {
		// Someone else holds the claim, or the plan is not claimable. Either
		// way there is nothing to do — crucially, NOT an error, because the
		// loser of a race must not bubble up into the caller that then retries.
		m.logger.Info("synthesize: plan already claimed or not claimable, skipping",
			"plan_id", planID, "state", plan.State)
		return nil
	}
	// Claim won: the row moved to synthesizing (or refreshed its lease on a
	// stale synthesizing row, where from==to publishes nothing).
	m.publishPlanState(planID, plan.State, StateSynthesizing, kanban.EventReasonSynthesize)

	// Past this point the plan is OURS and carries a lease. Every failure path
	// must release or park it, or the plan would stay claimed forever.
	// plan.State is the pre-claim snapshot: an approved row must come back to
	// approved, not draft, or the approval is undone and runSynthesisReclaimPass
	// never sees the no-task residue.
	release := func(park bool) {
		var relErr error
		to := StateDraft
		reason := kanban.EventReasonRelease
		if park {
			relErr = m.store.ParkPlanSynthesis(ctx, planID)
			to = StateFailed
			reason = kanban.EventReasonPark
		} else if plan.State == StateApproved {
			relErr = releaseSynthesisTo(m.store, ctx, planID, StateApproved)
			to = StateApproved
		} else {
			relErr = m.store.ReleasePlanSynthesis(ctx, planID)
		}
		if relErr != nil {
			m.logger.Error("failed to release synthesis claim", "plan_id", planID, "error", relErr)
			return
		}
		// Lease discharged: the row left synthesizing. Publish AFTER the
		// store write succeeded (plan leaf 02/04).
		m.publishPlanState(planID, StateSynthesizing, to, reason)
	}

	// Bound the retries: a plan that cannot be expanded is parked (terminal)
	// rather than re-entered on every auto-approve pass.
	defer func() {
		if fresh, gerr := m.store.GetPlan(ctx, planID); gerr == nil &&
			fresh.TaskID == "" && fresh.State == StateSynthesizing {
			// attempts counts this pass PLUS everything before it. ReleasePlanSynthesis
			// is what persists the increment, so the value must be read BEFORE the
			// decision — reading it after (or relying on the row) sees a stale 0 and
			// the plan never reaches the park threshold (bughunt 2026-10-08: the bound
			// has to actually bound).
			attempts := fresh.SynthesisAttempts + 1
			if attempts >= MaxSynthesisAttempts {
				m.logger.Warn("plan synthesis exceeded max attempts; parking",
					"plan_id", planID, "attempts", attempts)
				release(true)
				// C6 (gate T8): the parked plan is terminal-failed --
				// publish plan.failed so client surfaces learn the
				// expansion failed (the error used to live only in
				// synthesis_error + the log).
				reason := fresh.SynthesisError
				if reason == "" && retErr != nil {
					reason = retErr.Error()
				}
				if reason == "" {
					reason = fmt.Sprintf("plan synthesis failed after %d attempts", attempts)
				}
				m.publishEvent("plan.failed", map[string]any{
					"plan_id":    planID,
					"session_id": fresh.SourceSession,
					"reason":     reason,
					// Render keys for the TUI/GUI failure cards (bughunt
					// 2026-11-24 M7). fresh is synthesizing: phases carry
					// no counts yet, so both are 0 by design.
					"title":       fresh.Title,
					"phase_count": len(fresh.Phases),
					"step_count":  fresh.TotalSteps(),
				})
			} else {
				release(false)
			}
		}
	}()

	phases, err := m.store.GetPhases(ctx, planID)
	if err != nil {
		return fmt.Errorf("get phases: %w", err)
	}

	// Parse the plan.md file for step details.
	var parsed *ParsedPlan
	if plan.FilePath != "" {
		parsed, err = ParsePlan(plan.FilePath)
		if err != nil {
			m.logger.Warn("failed to parse plan.md for synthesis, using phases only", "error", err)
		}
	}

	// Build parsed phase lookup by sequence.
	parsedPhases := make(map[int]ParsedPhase)
	if parsed != nil {
		for _, pp := range parsed.Phases {
			parsedPhases[pp.Sequence] = pp
		}
	}

	// If no phases in store, create them from parsed plan.
	if len(phases) == 0 && parsed != nil {
		for _, pp := range parsed.Phases {
			phase := NewPlanPhase(planID, pp.Name, pp.Sequence, len(pp.Steps))
			if err := m.store.CreatePhase(ctx, phase); err != nil {
				return fmt.Errorf("create phase %s: %w", pp.Name, err)
			}
			phases = append(phases, phase)
		}
	}

	// Zero-phase guard (leaf 10, 20261121 interactive-usability): a plan
	// with NO phases is not expandable work. The evolver approval bridge
	// has already applied the document by the time a machine-origin plan
	// reaches synthesis, so executing is a lie and a synthesized parent
	// task can never complete — the exact orphan-executing-plan pileup the
	// evolver sink accumulated (12k+ stuck rows). Complete the plan
	// honestly instead: release the claim, mark completed, stamp the
	// markdown, publish plan.completed. No task is created.
	if len(phases) == 0 {
		m.logger.Info("plan has zero phases; completing without task synthesis",
			"plan_id", planID, "state", plan.State)
		// Discharge the claim, then re-claim through the normal CAS so the
		// row sits in synthesizing with OUR lease — the exact precondition
		// the lease-discharging completion write below expects. (The
		// claim is re-win-able: the row's pre-claim state is draft or
		// approved, both claimable. Losing the re-claim means a concurrent
		// pass owns the row; that pass now runs the same zero-phase
		// guard, so skipping is correct.)
		if plan.State == StateApproved {
			if err := releaseSynthesisTo(m.store, ctx, planID, StateApproved); err != nil {
				return fmt.Errorf("release zero-phase synthesis claim: %w", err)
			}
		} else if err := m.store.ReleasePlanSynthesis(ctx, planID); err != nil {
			return fmt.Errorf("release zero-phase synthesis claim: %w", err)
		}
		claimed, cerr := m.store.ClaimPlanSynthesis(ctx, planID, synthesisLeaseDuration)
		if cerr != nil {
			return fmt.Errorf("re-claim zero-phase plan: %w", cerr)
		}
		if !claimed {
			m.logger.Info("zero-phase completion lost the re-claim; skipping",
				"plan_id", planID)
			return nil
		}
		// The row is in synthesizing with OUR lease. Complete it with the
		// same lease-discharge shape as a successful expansion
		// (updatePlanColumns clears the lease in the same statement).
		if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
			p.State = StateCompleted
			p.SynthesisLeaseUntil = nil
			p.SynthesisError = ""
			p.UpdatedAt = time.Now().UTC()
		}); err != nil {
			return fmt.Errorf("complete zero-phase plan: %w", err)
		}
		// Publish the committed transition (plan leaf 02/04).
		m.publishPlanState(planID, StateSynthesizing, StateCompleted, kanban.EventReasonComplete)
		if plan.FilePath != "" {
			if err := UpdatePlanStatus(plan.FilePath, StateCompleted, nil); err != nil {
				m.logger.Warn("failed to update plan.md on zero-phase completion",
					"plan_id", planID, "error", err)
			}
		}
		m.publishEvent("plan.completed", map[string]any{
			"plan_id":     planID,
			"title":       plan.Title,
			"phase_count": 0,
			"step_count":  0,
			"session_id":  plan.SourceSession,
		})
		return nil
	}

	// Create parent task.
	parentTask, err := m.taskCreator.CreateTask(ctx, plan.Title, plan.Description)
	if err != nil {
		return fmt.Errorf("create parent task: %w", err)
	}

	// Carry the plan's goal onto the parent task (goal-completion C3, via
	// the optional TaskGoalSetter seam). Best-effort with a Warn: a creator
	// without the seam (or a failed stamp) leaves a goal-less task, which
	// stays legacy-legal (bughunt 2026-10-14).
	m.stampTaskGoal(ctx, parentTask.ID, plan.GoalID)

	// Link the plan's source session to the parent task.
	if plan.SourceSession != "" {
		if err := m.taskCreator.LinkSession(ctx, parentTask.ID, plan.SourceSession); err != nil {
			m.logger.Warn("failed to link session to parent task", "error", err)
		}
	}

	// Store the parent TaskID on the plan via the T4 re-read seam
	// (bughunt 2026-11-10 B5): the local `plan` snapshot was taken BEFORE
	// the (possibly slow) task-creation calls, so a full-row UpdatePlan
	// from it reverts columns stamped concurrently — SetPlanGoal's goal_id,
	// RevisePlan's revision_count. updatePlanColumns re-reads the CURRENT
	// row and mutates only the synthesis-owned columns.
	// The claim is discharged by this write: the lease column is cleared in the
	// SAME statement that records task_id, so there is no window in which a
	// successful expansion still looks claimed.
	taskID := parentTask.ID
	newState := StateExecuting
	if err := m.updatePlanColumns(ctx, planID, func(p *Plan) {
		p.TaskID = taskID
		p.State = newState
		p.SynthesisLeaseUntil = nil
		// Expansion succeeded: clear any recorded synthesis failure
		// (issue #148 per-goal outcome) — the row is no longer failed.
		p.SynthesisError = ""
		p.UpdatedAt = time.Now().UTC()
	}); err != nil {
		return fmt.Errorf("update plan with task ID: %w", err)
	}
	// Expansion succeeded: synthesizing -> executing is committed. Publish
	// AFTER the write (plan leaf 02/04); the legacy plan.executing event
	// below stays untouched.
	m.publishPlanState(planID, StateSynthesizing, newState, kanban.EventReasonExecuting)
	// Keep the in-memory copy usable for the tail writes below without
	// letting it back onto the persistence path.
	plan.TaskID = taskID
	plan.State = newState
	plan.SynthesisLeaseUntil = nil

	// Track parent task -> plan mapping for OnTaskCompleted.
	m.mu.Lock()
	m.taskPlanMap[parentTask.ID] = planID
	m.mu.Unlock()

	// Create child tasks for each phase and steps within them.
	for _, phase := range phases {
		phaseLabel := fmt.Sprintf("Phase %d: %s", phase.Sequence, phase.Name)
		childTask, err := m.taskCreator.CreateTask(ctx, phaseLabel, fmt.Sprintf("Plan %s - %s", plan.Title, phaseLabel))
		if err != nil {
			return fmt.Errorf("create child task for phase %s: %w", phase.Name, err)
		}

		// Track mapping: childTask.ID -> phase.ID, childTask.ID -> plan.ID
		m.mu.Lock()
		m.phaseTaskMap[childTask.ID] = phase.ID
		m.taskPlanMap[childTask.ID] = planID
		m.mu.Unlock()

		// Carry the plan's goal onto the phase child task (same C3 seam).
		m.stampTaskGoal(ctx, childTask.ID, plan.GoalID)

		// Stamp the task→task dependency edge (issue #272 producer wiring):
		// the phase child blocks on the parent task's outcome, so when the
		// parent fails or is rejected the dep-cascade can park this child
		// at blocked instead of leaving it pending forever.
		m.stampTaskInheritance(ctx, childTask.ID, parentTask.ID)

		// Persist the child task ID on the phase for recovery after restart.
		phase.TaskID = childTask.ID
		if err := m.store.UpdatePhase(ctx, phase); err != nil {
			m.logger.Warn("failed to persist phase task ID", "phase_id", phase.ID, "error", err)
		}

		// Create TaskSteps from parsed step details.
		pp, hasParsed := parsedPhases[phase.Sequence]
		if hasParsed {
			// First pass: create all steps and collect (stepNumber -> stepID) mapping.
			stepIDByNumber := make(map[int]string)
			createdSteps := make(map[int]*task.TaskStep) // stepNumber -> created step
			for seq, step := range pp.Steps {
				ts, err := m.taskCreator.CreateTaskStep(ctx, childTask.ID, step.Description, seq+1)
				if err != nil {
					return fmt.Errorf("create task step %d for phase %s: %w", step.Number, phase.Name, err)
				}
				stepIDByNumber[step.Number] = ts.ID
				createdSteps[step.Number] = ts
			}
			// Second pass: resolve depends_on step numbers to step IDs and update.
			for _, step := range pp.Steps {
				if len(step.DependsOn) == 0 {
					continue
				}
				ts := createdSteps[step.Number]
				var depIDs []string
				for _, num := range step.DependsOn {
					if depID, ok := stepIDByNumber[num]; ok {
						depIDs = append(depIDs, depID)
					} else {
						m.logger.Warn("plan step depends_on references unknown step number, skipping",
							"step_id", ts.ID, "dep_number", num)
					}
				}
				ts.DependsOn = depIDs
				if err := m.taskCreator.UpdateTaskStep(ctx, ts); err != nil {
					return fmt.Errorf("update dependencies for step %d in phase %s: %w", step.Number, phase.Name, err)
				}
			}
		} else {
			// No parsed steps; create a single placeholder step.
			_, err := m.taskCreator.CreateTaskStep(ctx, childTask.ID, phaseLabel, 1)
			if err != nil {
				return fmt.Errorf("create placeholder step for phase %s: %w", phase.Name, err)
			}
		}

		// Mark phase in progress.
		if err := m.store.SetPhaseState(ctx, phase.ID, PhaseInProgress); err != nil {
			m.logger.Warn("failed to set phase state to in_progress", "phase_id", phase.ID, "error", err)
		}
		m.publishEvent("plan.phase_state", map[string]any{
			"plan_id":  planID,
			"phase_id": phase.ID,
			"state":    string(PhaseInProgress),
		})

		// Set TotalJobs on the child task and schedule its steps.
		stepCount := len(pp.Steps)
		if !hasParsed {
			stepCount = 1 // placeholder step
		}
		if err := m.taskCreator.SetTaskJobCount(ctx, childTask.ID, stepCount); err != nil {
			m.logger.Warn("failed to set task job count", "task_id", childTask.ID, "error", err)
		}
		if err := m.taskCreator.ScheduleSteps(ctx, childTask.ID); err != nil {
			m.logger.Warn("failed to schedule steps for phase task", "task_id", childTask.ID, "error", err)
		}
	}

	// Update plan.md to reflect executing state.
	if err := UpdatePlanStatus(plan.FilePath, StateExecuting, phasesToValues(phases)); err != nil {
		m.logger.Warn("failed to update plan.md on synthesize", "error", err)
	}

	m.publishEvent("plan.executing", map[string]any{
		"plan_id":     planID,
		"task_id":     parentTask.ID,
		"phase_count": len(phases),
	})

	m.logger.Info("plan synthesized", "plan_id", planID, "task_id", parentTask.ID, "phases", len(phases))
	return nil
}

// ---------------------------------------------------------------------------
// Progress tracking
// ---------------------------------------------------------------------------

// OnStepFailed is the step-failure counterpart of OnStepCompleted (leaf 02
// T1, audit M-6): it records the failure through the EXISTING
// IncrementPhaseProgress accounting (failed_steps — no parallel counter) and
// flips the phase to PhaseFailed once the failure count makes the phase
// unrecoverable: failed_steps >= total_steps. The writer only ever fires for
// phases in in_progress — a phase that already reached a terminal phase state
// (completed/failed/confirmed) is never rewritten by a late failure event.
//
// Failure accounting for a still-recoverable phase (failed_steps <
// total_steps) is recorded without a state change, mirroring OnStepCompleted:
// a partial failure does not kill the phase while steps remain.
func (m *PlanManager) OnStepFailed(ctx context.Context, taskID, stepID string) error {
	m.mu.RLock()
	phaseID, ok := m.phaseTaskMap[taskID]
	if !ok {
		m.mu.RUnlock()
		// Not a plan-tracked task; ignore silently (parity with OnStepCompleted).
		return nil
	}
	planID := m.taskPlanMap[taskID]
	m.mu.RUnlock()

	if err := m.store.IncrementPhaseProgress(ctx, phaseID, "failed_steps", 1); err != nil {
		return fmt.Errorf("increment phase progress: %w", err)
	}

	phases, err := m.store.GetPhases(ctx, planID)
	if err != nil {
		// Phase-failure detection is advisory; the failed_steps increment
		// above already succeeded, so don't fail the executor callback.
		return nil //nolint:nilerr // non-fatal: progress was recorded above
	}

	for _, phase := range phases {
		if phase.ID != phaseID || phase.State != PhaseInProgress {
			continue
		}
		if phase.TotalSteps > 0 && phase.FailedSteps >= phase.TotalSteps {
			if err := m.store.SetPhaseState(ctx, phaseID, PhaseFailed); err != nil {
				m.logger.Warn("failed to set phase failed", "phase_id", phaseID, "error", err)
			}
			m.publishEvent("plan.phase_state", map[string]any{
				"plan_id":  planID,
				"phase_id": phaseID,
				"state":    string(PhaseFailed),
			})
			break
		}
	}

	return nil
}

// OnStepCompleted is called when a task step completes. It updates the
// corresponding phase progress.
func (m *PlanManager) OnStepCompleted(ctx context.Context, taskID, stepID string) error {
	m.mu.RLock()
	phaseID, ok := m.phaseTaskMap[taskID]
	if !ok {
		m.mu.RUnlock()
		// Not a plan-tracked task; ignore silently.
		return nil
	}
	planID := m.taskPlanMap[taskID]
	m.mu.RUnlock()

	if err := m.store.IncrementPhaseProgress(ctx, phaseID, "completed_steps", 1); err != nil {
		return fmt.Errorf("increment phase progress: %w", err)
	}

	// planID was looked up under the lock above to scope the phase query.

	// Check if the phase is now complete.
	phases, err := m.store.GetPhases(ctx, planID)
	if err != nil {
		// Phase-completion detection is advisory; the step increment above
		// already succeeded, so don't fail the completion callback.
		return nil //nolint:nilerr // non-fatal: progress was recorded above
	}

	for _, phase := range phases {
		if phase.ID == phaseID && phase.CompletedSteps >= phase.TotalSteps && phase.TotalSteps > 0 {
			if err := m.store.SetPhaseState(ctx, phaseID, PhaseCompleted); err != nil {
				m.logger.Warn("failed to set phase completed", "phase_id", phaseID, "error", err)
			}
			m.publishEvent("plan.phase_state", map[string]any{
				"plan_id":  planID,
				"phase_id": phaseID,
				"state":    string(PhaseCompleted),
			})
			break
		}
	}

	return nil
}

// OnTaskCompleted is called when a task completes. If the task maps to a phase,
// it updates the phase state — honoring the completion STATUS (bughunt
// 2026-11-10 B1): the tactical scheduler publishes task.completed with
// status "completed" OR "failed" (internal/agent/tactical.go honest-completion
// payload, a94995c8 lineage), so a failed completion must land in PhaseFailed,
// never overwrite an existing PhaseFailed back to PhaseCompleted, and never
// silently pass review. If the task is the plan's parent task, it marks the
// plan completed. The status parameter defaults unknown/"completed"-shaped
// payloads to genuine success (legacy callers that have no status carry one);
// any other value (notably "failed") is treated as a failed completion.
func (m *PlanManager) OnTaskCompleted(ctx context.Context, taskID, status string) error {
	m.mu.RLock()
	phaseID, isPhase := m.phaseTaskMap[taskID]
	planID, hasPlan := m.taskPlanMap[taskID]
	m.mu.RUnlock()

	failed := status == "failed"
	if isPhase {
		// Child task (phase) completed. A failed completion records the
		// failure honestly: increment the phase's failed_steps accounting
		// and flip the phase to PhaseFailed — but never overwrite a
		// terminal PhaseFailed already written by OnStepFailed. Only a
		// genuinely-successful completion writes PhaseCompleted.
		if failed {
			phases, gerr := m.store.GetPhases(ctx, planID)
			if gerr != nil {
				m.logger.Warn("failed to get phases for failed completion", "phase_id", phaseID, "error", gerr)
			} else {
				for _, ph := range phases {
					if ph.ID != phaseID {
						continue
					}
					// Terminal PhaseFailed already recorded: a duplicate
					// failure event must not stomp the honest record.
					if ph.State == PhaseFailed {
						break
					}
					if ierr := m.store.IncrementPhaseProgress(ctx, phaseID, "failed_steps", 1); ierr != nil {
						m.logger.Warn("failed to record failed completion", "phase_id", phaseID, "error", ierr)
					}
					if serr := m.store.SetPhaseState(ctx, phaseID, PhaseFailed); serr != nil {
						m.logger.Warn("failed to set phase failed", "phase_id", phaseID, "error", serr)
					}
					break
				}
			}
			// The failure tail below is identical to the success tail
			// (all-phases-terminal eval -> completePlan's honest check),
			// so fall through to it with the failure state persisted.
		} else {
			// Success path: only write PhaseCompleted when the phase has
			// not already resolved terminal-failed — a success event
			// arriving after OnStepFailed recorded honest failure must
			// not resurrect the phase (same false-success B1 forbids).
			phases, gerr := m.store.GetPhases(ctx, planID)
			alreadyFailed := false
			if gerr == nil {
				for _, ph := range phases {
					if ph.ID == phaseID && ph.State == PhaseFailed {
						alreadyFailed = true
						break
					}
				}
			}
			if alreadyFailed {
				m.logger.Warn("success completion arrived for an already-failed phase; preserving PhaseFailed",
					"phase_id", phaseID)
			} else if err := m.store.SetPhaseState(ctx, phaseID, PhaseCompleted); err != nil {
				m.logger.Warn("failed to set phase completed", "phase_id", phaseID, "error", err)
			}
		}
		finalState := PhaseCompleted
		if failed {
			finalState = PhaseFailed
		}

		// The dead phase-completion bus event publish was REMOVED here
		// (audit F9, leaf 06 T3): zero subscribers across the whole bus
		// surface (verified against docs/generated/bus-topology.json before
		// deletion). The live consumer of phase completion is
		// plan.phase_state below — the intake projection rides it. A dead
		// publish only inflated the topology's orphan set.
		if hasPlan {
			m.publishEvent("plan.phase_state", map[string]any{
				"plan_id":  planID,
				"phase_id": phaseID,
				"state":    string(finalState),
			})
		}

		// Check if all phases of the plan have resolved. Leaf 02 T2 (audit
		// M-6 / plan F1): a FAILED phase counts as terminal — the check is
		// "all phases terminal", not "all completed". completePlan then does
		// the honest evaluation: any failed phase sends the plan to
		// StateFailed instead of silently completing it.
		allPhases, err := m.store.GetPhases(ctx, planID)
		if err != nil {
			m.logger.Warn("failed to get phases for completion check", "plan_id", planID, "error", err)
			return nil
		}
		allTerminal := len(allPhases) > 0
		for _, ph := range allPhases {
			if ph.State != PhaseCompleted && ph.State != PhaseFailed {
				allTerminal = false
				break
			}
		}
		if allTerminal {
			return m.completePlan(ctx, planID)
		}
		return nil
	}

	// Check if this is the plan's parent task via taskPlanMap.
	if !hasPlan {
		return nil
	}

	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan for completion: %w", err)
	}

	// Only transition if the plan is in executing state.
	if plan.State != StateExecuting {
		return nil
	}

	// Bughunt 2026-11-27 H1: a FAILED parent-task completion must roll the
	// plan to failed, not completed. This tail is the ONLY rollup path for a
	// zero-phase adopted quick_plan contract (no phases exist, so
	// completePlan's PhaseFailed scan would never fire) — consult `failed`
	// here exactly like the isPhase branch above. The tactical scheduler
	// publishes task.completed{status:"failed"} with the step error as
	// result and plan/handler passes the status through.
	if failed {
		return m.failPlan(ctx, planID)
	}

	return m.completePlan(ctx, planID)
}

// completePlan transitions a plan to completed, updates plan.md, and
// publishes the plan.completed event. It is called either when the parent
// task completes or when all phase child tasks have completed.
//
// Leaf 02 T2 (audit M-6 / plan F1) makes the evaluation honest first: a plan
// with ANY failed phase fails instead of completing — an errored step must
// never pass review silently. The phase read below serves both the failure
// check and the plan.md / event tail (one read, pre-transition: phase rows
// and plan rows are separate writes).
func (m *PlanManager) completePlan(ctx context.Context, planID string) error {
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan for completion: %w", err)
	}

	if plan.State != StateExecuting {
		return nil
	}

	phases, phaseErr := m.store.GetPhases(ctx, plan.ID)
	if phaseErr != nil {
		m.logger.Warn("failed to get phases for plan.md update", "plan_id", plan.ID, "error", phaseErr)
	} else {
		for _, ph := range phases {
			if ph.State == PhaseFailed {
				return m.failPlan(ctx, plan.ID)
			}
		}
	}

	// Table-driven CAS (C-P4): executing -> completed. The CAS pins the
	// observed state, so a concurrent CancelPlan that moved the row first
	// makes this a lost race: the completion must NOT clobber the cancel,
	// and the event/markdown below must not fire for a plan nobody completed.
	if err := m.transition(ctx, planID, StateCompleted, kanban.EventReasonComplete); err != nil {
		return err
	}

	// Update plan.md.
	if err := UpdatePlanStatus(plan.FilePath, StateCompleted, phasesToValues(phases)); err != nil {
		m.logger.Warn("failed to update plan.md on completion", "error", err)
	}

	totalSteps := 0
	for _, ph := range phases {
		totalSteps += ph.TotalSteps
	}
	m.publishEvent("plan.completed", map[string]any{
		"plan_id":     plan.ID,
		"title":       plan.Title,
		"phase_count": len(phases),
		"step_count":  totalSteps,
		"session_id":  plan.SourceSession,
	})

	m.logger.Info("plan completed", "plan_id", plan.ID)
	return nil
}

// failPlan transitions a plan whose phases all resolved with at least one
// PhaseFailed to StateFailed, and stamps the outcome into plan.md. It is the
// failure sibling of completePlan (leaf 02 T2, audit M-6 / plan F1). Since
// bughunt 2026-11-27 H1 it is also the rollup for a FAILED zero-phase
// quick_plan contract (regression RG-12a, 2026-11-27): no phase rows exist
// there, so the phase-less default previously announced "at least one phase
// failed" about phases that do not exist. The default reason is now
// "bound task failed"; the guarded CAS +
// (executing -> failed, no PhaseFailed phase required). The transition
// rides the table's executing -> failed edge through the same
// guarded CAS as every other lifecycle move (C-P4), so a concurrent
// CancelPlan still wins with exactly one winner. C6 (01-safety gate T8):
// the transition publishes plan.failed {plan_id, session_id, reason} --
// the phase_state failure edges alone never told the plan's owning
// session the PLAN failed.
func (m *PlanManager) failPlan(ctx context.Context, planID string) error {
	plan, err := m.store.GetPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("get plan for failure: %w", err)
	}

	if plan.State != StateExecuting {
		return nil
	}

	if err := m.transition(ctx, planID, StateFailed, kanban.EventReasonFail); err != nil {
		return err
	}

	// Update plan.md with the failed outcome (best-effort, parity with
	// completePlan's markdown tail).
	phases, phaseErr := m.store.GetPhases(ctx, plan.ID)
	if phaseErr != nil {
		m.logger.Warn("failed to get phases for plan.md update", "plan_id", plan.ID, "error", phaseErr)
	}
	if err := UpdatePlanStatus(plan.FilePath, StateFailed, phasesToValues(phases)); err != nil {
		m.logger.Warn("failed to update plan.md on failure", "error", err)
	}

	// RG-12a (2026-11-27 regression wave): the H1 quickplan rollup lands
	// here with ZERO phase rows, so the phase-named default misdescribed
	// the shape ("at least one phase failed" about phases that do not
	// exist). Branch the reason on the actual shape.
	defaultReason := "plan failed: bound task failed"
	if len(phases) > 0 {
		defaultReason = "plan failed: at least one phase failed"
	}
	m.logger.Info("plan failed", "plan_id", plan.ID, "reason", defaultReason)

	// C6: one plan.failed per failed plan, session-scoped, with an
	// actionable reason naming the failed phase(s).
	reason := defaultReason
	for _, ph := range phases {
		if ph != nil && ph.State == PhaseFailed {
			reason = fmt.Sprintf("plan failed: phase %q failed", ph.Name)
			break
		}
	}
	// Render keys for the TUI/GUI failure cards (bughunt 2026-11-24
	// M7): the card renders "Plan: <id> / document proposal - no
	// executable steps" without them, even for a failed multi-phase
	// plan. Counts come from the FETCHED phases (the GetPlan row does
	// not carry the Phases slice), summing per-phase step counts.
	totalSteps := 0
	for _, ph := range phases {
		if ph != nil {
			totalSteps += ph.TotalSteps
		}
	}
	m.publishEvent("plan.failed", map[string]any{
		"plan_id":     plan.ID,
		"session_id":  plan.SourceSession,
		"reason":      reason,
		"title":       plan.Title,
		"phase_count": len(phases),
		"step_count":  totalSteps,
	})
	return nil
}

// GetPhases returns the phases for a plan, ordered by sequence (read-through
// to the store). The intake projection subscriber (leaf 06) uses it to
// rebuild the phase tree from a plan.executing bus event.
func (m *PlanManager) GetPhases(ctx context.Context, planID string) ([]*PlanPhase, error) {
	return m.store.GetPhases(ctx, planID)
}

// GetPhasesByTask returns the phases for the plan associated with the given
// taskID. If the task is not plan-tracked, returns nil without error.
// The phases are returned ordered by sequence (as stored).
func (m *PlanManager) GetPhasesByTask(ctx context.Context, taskID string) ([]*PlanPhase, error) {
	m.mu.RLock()
	planID, ok := m.taskPlanMap[taskID]
	m.mu.RUnlock()
	if !ok {
		return nil, nil
	}
	phases, err := m.store.GetPhases(ctx, planID)
	if err != nil {
		return nil, fmt.Errorf("get phases for plan %s: %w", planID, err)
	}
	return phases, nil
}

// RegisterTaskPlan records a taskID -> planID mapping. This is used by tests
// and by the Synthesize flow to link child tasks to their parent plan.
func (m *PlanManager) RegisterTaskPlan(taskID, planID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.taskPlanMap[taskID] = planID
}

// EnsureTaskPlan returns the plan already registered for taskID, or creates
// a minimal container plan (plan-compiler leaf 04): the seal path persists
// phase declarations through CreatePhase, which requires a parent plan row.
// Idempotent per task. The returned plan carries the compiled title.
//
// The check-and-create runs under ONE write lock: an earlier version took a
// read lock, checked, unlocked, then created + registered — two concurrent
// seals for the same task could both miss and create duplicate container
// plans (the first orphaned). CreatePlan does not touch m.mu (its store and
// bus calls are lock-free), so the write lock safely spans the whole
// check-create-register sequence.
func (m *PlanManager) EnsureTaskPlan(ctx context.Context, taskID, title string) (*Plan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if planID, ok := m.taskPlanMap[taskID]; ok {
		p, err := m.store.GetPlan(ctx, planID)
		if err == nil && p != nil {
			return p, nil
		}
		// Registered plan vanished from the store (test store reset):
		// fall through and create a fresh container.
		delete(m.taskPlanMap, taskID)
	}
	created, err := m.CreatePlan(ctx, title, "", "", "", "")
	if err != nil {
		return nil, fmt.Errorf("create seal container plan: %w", err)
	}
	m.taskPlanMap[taskID] = created.ID
	return created, nil
}

// RestoreMappings rebuilds phaseTaskMap and taskPlanMap from the persistent
// store. This should be called on daemon startup to recover plan-task
// associations for executing plans that survived a restart.
func (m *PlanManager) RestoreMappings(ctx context.Context) error {
	// F12 gap (leaf 06 T4): a crash between Synthesize's task writes and
	// the executing transition strands the plan in synthesizing with durable
	// child task ids on the phase rows — restoring only executing plans
	// left those mappings missing until the reclaimer moved the plan
	// forward. Cover both task-bearing in-flight states.
	// BUGHUNT 2026-11-24 H5: the per-state cap of 100 silently dropped the
	// oldest executing plans (updated_at freezes at synthesis, so the SAME
	// 100 won every restart and the rest never completed). The scan now
	// uses the production-scan bound (10000, matching PruneStalePlans and
	// the stalled sweep) and WARNs if the page comes back full, which
	// means plans beyond it still lost their mappings.
	plans, err := m.store.ListPlansByState(ctx, StateExecuting, 10000)
	if err != nil {
		return fmt.Errorf("list executing plans for mapping restore: %w", err)
	}
	if len(plans) == 10000 {
		m.logger.Warn("restore-mappings: executing-plan page full; plans beyond 10000 lost their mappings", "count", len(plans))
	}
	synthPlans, err := m.store.ListPlansByState(ctx, StateSynthesizing, 10000)
	if err != nil {
		return fmt.Errorf("list synthesizing plans for mapping restore: %w", err)
	}
	if len(synthPlans) == 10000 {
		m.logger.Warn("restore-mappings: synthesizing-plan page full; plans beyond 10000 lost their mappings", "count", len(synthPlans))
	}
	plans = append(plans, synthPlans...)

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, plan := range plans {
		// Restore parent task -> plan mapping.
		if plan.TaskID != "" {
			m.taskPlanMap[plan.TaskID] = plan.ID
		}

		// Restore child task -> phase + plan mappings.
		phases, err := m.store.GetPhases(ctx, plan.ID)
		if err != nil {
			m.logger.Warn("failed to get phases for mapping restore", "plan_id", plan.ID, "error", err)
			continue
		}
		for _, phase := range phases {
			if phase.TaskID != "" {
				m.phaseTaskMap[phase.TaskID] = phase.ID
				m.taskPlanMap[phase.TaskID] = plan.ID
			}
		}
	}

	m.logger.Info("restored plan-task mappings",
		"plans", len(plans),
		"phase_mappings", len(m.phaseTaskMap),
		"plan_mappings", len(m.taskPlanMap))
	return nil
}

// CreatePhase persists a phase record to the underlying store. This is the
// public entry point for callers (e.g., the orchestrator's planPhaseSink)
// that need to persist phase declarations produced by the planner.
func (m *PlanManager) CreatePhase(ctx context.Context, phase *PlanPhase) error {
	if phase == nil {
		return nil
	}
	return m.store.CreatePhase(ctx, phase)
}

// ---------------------------------------------------------------------------
// Plan creation threshold
// ---------------------------------------------------------------------------

// ShouldCreatePlan determines whether a plan should be created based on config
// mode, step count, intent, and complexity keywords.
func (m *PlanManager) ShouldCreatePlan(intent string, stepCount int) bool {
	switch m.config.Mode {
	case "off":
		return false
	case "always":
		return true
	case "threshold":
		// Check always-plan intents.
		for _, ai := range m.config.Threshold.AlwaysPlanIntents {
			if strings.EqualFold(intent, ai) {
				return true
			}
		}
		// Check step count threshold.
		if m.config.Threshold.MinSteps > 0 && stepCount >= m.config.Threshold.MinSteps {
			return true
		}
		// Check complexity keywords.
		lower := strings.ToLower(intent)
		for _, kw := range m.config.Threshold.ComplexityKeywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// resolvePlanDir returns the directory where plan files should be stored.
func (m *PlanManager) resolvePlanDir(projectPath string) string {
	if m.config.Storage.ExternalPath != "" {
		expanded := os.ExpandEnv(m.config.Storage.ExternalPath)
		return expanded
	}
	defaultPath := m.config.Storage.DefaultPath
	if defaultPath == "" {
		defaultPath = "docs/plans"
	}
	if filepath.IsAbs(defaultPath) {
		return defaultPath
	}
	// An empty project path must not resolve relative to the process CWD.
	// Employee goal-loop plans and EnsureTaskPlan pass "". That used to
	// write docs/plans/*.md into the git repo whenever a test or daemon
	// was started there.
	if projectPath == "" {
		return filepath.Join(config.MeeptHome(), "plans")
	}
	return filepath.Join(projectPath, defaultPath)
}

// firstNonEmpty returns the first non-empty string, or "" when all are empty.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// SetKanbanEventPublishing arms the opt-in gate (plan leaf 02/04) for the
// typed kanban.event.plan.state StateEvent publishers on the plan state
// machine's transition paths. Default false: the manager behaves
// byte-identically to pre-kanban builds — no StateEvent is ever constructed
// or published, and the legacy plan.* events are untouched. The daemon
// wiring (leaf 07/01) turns it on; tests drive both sides through this
// setter (same mutex-guarded setter pattern as PersistentQueue's).
func (m *PlanManager) SetKanbanEventPublishing(enabled bool) {
	m.kanbanMu.Lock()
	defer m.kanbanMu.Unlock()
	m.kanbanEvents = enabled
}

// publishPlanState emits a plan-machine StateEvent on
// kanban.event.plan.state when (and only when) the opt-in gate is armed.
// Called from the successful transition paths AFTER the guarded CAS or
// store write confirmed the change; refused transitions and lost races
// never reach it. The gate bit is read under kanbanMu (its OWN lock —
// m.mu is held across some publish call chains, and Go's RWMutex is
// non-reentrant), then the publish runs outside any lock (mutexio). It
// never touches the legacy publishEvent surface: plan.executing /
// plan.phase_state stay byte-identical (intake depends on them).
func (m *PlanManager) publishPlanState(planID string, from, to PlanState, reason string) {
	if m == nil || from == "" || to == "" || from == to {
		return
	}
	m.kanbanMu.RLock()
	enabled := m.kanbanEvents
	m.kanbanMu.RUnlock()
	if !enabled {
		return
	}
	kanban.PublishPlanState(m.bus, kanban.StateEvent{
		Kind:   kanban.EventKindPlan,
		ID:     planID,
		From:   string(from),
		To:     string(to),
		Reason: reason,
	})
}

// publishEvent creates a BusMessage and publishes it to the message bus.
func (m *PlanManager) publishEvent(eventType string, payload map[string]any) {
	if m.bus == nil {
		return
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "plan-manager", payload)
	if err != nil {
		m.logger.Warn("failed to create bus message", "event", eventType, "error", err)
		return
	}

	// C6 (01-safety/03): per-plan-once terminal events must never be
	// silently dropped on a full subscriber buffer - route them through
	// the bounded blocking publish (5s wait, Error-logged on timeout).
	// Progress chatter stays non-blocking drop-oldest.
	var delivered int
	if bus.IsCriticalTopic(eventType) {
		delivered = m.bus.PublishBlocking(eventType, msg)
	} else {
		delivered = m.bus.Publish(eventType, msg)
	}
	m.logger.Debug("published event", "event", eventType, "delivered", delivered)
}

// phasesToValues converts a slice of phase pointers to a slice of values.
func phasesToValues(phases []*PlanPhase) []PlanPhase {
	if phases == nil {
		return nil
	}
	vals := make([]PlanPhase, len(phases))
	for i, p := range phases {
		vals[i] = *p
	}
	return vals
}

// slugify converts a title into a filesystem-safe slug.
var nonAlphaNum = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(title string) string {
	s := strings.ToLower(title)
	s = nonAlphaNum.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	// The + quantifier in nonAlphaNum already collapses consecutive
	// non-alphanumeric runs into a single dash, so no -- collapse loop needed.
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}
