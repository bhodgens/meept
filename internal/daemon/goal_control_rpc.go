package daemon

// goal_control_rpc.go registers the C3 goal control RPC surface (mission-
// control-foundation leaf 04): goal.pause / goal.resume / goal.cancel on the
// rpc.GoalControlHandler, with the seams bound to the live employee
// GoalStore. Pattern: registerIntakeStatusRPC (a nil-safe wiring helper
// called from daemon New before the listeners serve).
//
// The seam closes over Components.EmployeeGoalStore and drives the fenced
// write (GoalStore.UpdateWithTransition, allowHumanBypass=false): the
// goalTransitions table is the single authority for legal edges, so
// goal.resume NEVER legalizes blocked -> active (that stays the human-gated
// goal_update path) and retired stays terminal. Illegal edges return
// employee.ErrGoalTransition and touch nothing — the rpc handler surfaces
// it as the C3 error result.
//
// Reason durability (leaf T3): the control reason is persisted in the
// goal row's blocked_reason_json column (code "operator_pause" /
// "operator_cancel") and echoed via slog.Info on the handler's applied/
// rejected lines; resume clears the operator-stamped reason again. A CAS
// revision conflict (the GoalLoop driver raced this write) reloads and
// retries the edge against the fresh snapshot, bounded.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/rpc"
)

// goalControlCASRetries bounds reload-and-retry attempts when the CAS
// revision predicate loses a race against a concurrent goal writer.
const goalControlCASRetries = 3

// registerGoalControlRPC registers goal.pause/resume/cancel on the RPC
// server. Nil-safe: no server -> no-op; no goal store -> the methods are
// still registered and answer a clean "not configured" RPC error (the
// intake.status disabled-envelope posture — clients never see
// method-not-found on a booted daemon once this leaf lands).
func registerGoalControlRPC(c *Components, server *rpc.Server, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	var store *employee.GoalStore
	if c != nil {
		store = c.EmployeeGoalStore
	}

	deps := rpc.GoalControlDeps{}
	if store != nil {
		deps.Pause = func(ctx context.Context, goalID, reason string) error {
			return applyGoalControl(ctx, store, goalID, employee.GoalPaused, "operator_pause", reason)
		}
		deps.Resume = func(ctx context.Context, goalID, reason string) error {
			return applyGoalControl(ctx, store, goalID, employee.GoalActive, "", "")
		}
		deps.Cancel = func(ctx context.Context, goalID, reason string) error {
			return applyGoalControl(ctx, store, goalID, employee.GoalRetired, "operator_cancel", reason)
		}
		deps.GoalJSON = func(ctx context.Context, goalID string) (map[string]any, error) {
			return goalWireJSON(ctx, store, goalID)
		}
		deps.AuditEmployeeID = func(ctx context.Context, goalID string) string {
			if g, err := store.Get(ctx, goalID); err == nil && g != nil {
				return g.EmployeeID
			}
			return ""
		}
		// Audit lane: the shared hash-chain store (bughunt D3 posture —
		// ONE pool over tool_audit_chain.db, same handle the groups lane
		// rides). A degraded/nil store degrades auditing, never the gate.
		if c != nil && c.ToolGateAudit != nil {
			deps.Audit = c.ToolGateAudit
		}
	}

	// Issue #292 budget-continue seams: the live budget snapshot + cap
	// setter ride the LLM client's Budget handle; the resume edge is the
	// C-P3 human-gated unblock (blocked -> active via UpdateWithTransition
	// allowHumanBypass=true — the same authority Manager.UpdateGoal holds,
	// which is exactly the operator path this RPC renders). Every seam is
	// nil-guarded at the handler; a nil budget here degrades
	// goal.budget_continue to a clean refusal, never a boot failure.
	if c != nil && c.LLMClient != nil {
		if budget := c.LLMClient.Budget(); budget != nil {
			deps.CostSnapshot = func(ctx context.Context, taskID string) (float64, float64) {
				costs, perTaskCap := budget.TaskCostSnapshot(ctx)
				return perTaskCap, costs[taskID]
			}
			deps.SetCostCap = func(ctx context.Context, newCap float64) float64 {
				return budget.SetTaskCostCap(ctx, newCap)
			}
		}
	}
	if store != nil && c != nil {
		deps.ResumeBudgetStopped = func(ctx context.Context, goalID string) error {
			return resumeBudgetStoppedGoal(ctx, store, goalID)
		}
	}

	handler := rpc.NewGoalControlHandler(deps)
	handler.RegisterGoalControlMethods(server)
	logger.Info("goal control RPC handlers registered", "goal_store", store != nil)
}

// applyGoalControl performs one fenced control transition against the
// fresh load: set the target state, stamp (or clear) the operator reason,
// write via UpdateWithTransition. On a lost CAS race it reloads and retries
// — the edge is re-validated against the FRESH state each time, so a
// concurrent writer that already retired/blocked the goal still lands the
// legal-or-reject decision on current truth. An illegal edge fails with
// employee.ErrGoalTransition and writes nothing (goal.go fence).
func applyGoalControl(ctx context.Context, store *employee.GoalStore, goalID string,
	target employee.GoalState, reasonCode, reasonMsg string,
) error {
	var lastErr error
	for attempt := 0; attempt < goalControlCASRetries; attempt++ {
		g, err := store.Get(ctx, goalID)
		if err != nil {
			if errors.Is(err, employee.ErrGoalNotFound) {
				return fmt.Errorf("goal %s: %w", goalID, employee.ErrGoalNotFound)
			}
			return fmt.Errorf("goal control: load goal: %w", err)
		}
		if reasonCode != "" {
			g.BlockedReason = &employee.BlockedReason{Code: reasonCode, Message: reasonMsg}
		} else {
			// resume: drop the operator pause/cancel stamp (and any stale
			// operator field) the control path wrote; the durable block
			// reason for a GOALLOOP block belongs to the blocked phase
			// this goal is not in (blocked -> resume is fence-rejected).
			if g.BlockedReason != nil &&
				(g.BlockedReason.Code == "operator_pause" || g.BlockedReason.Code == "operator_cancel") {
				g.BlockedReason = nil
			}
		}
		g.State = target
		err = store.UpdateWithTransition(ctx, g, false)
		if err == nil {
			return nil
		}
		if errors.Is(err, employee.ErrGoalRevisionConflict) {
			lastErr = err
			continue
		}
		if errors.Is(err, employee.ErrGoalTransition) {
			// Definitive fence rejection — retrying cannot change the
			// verdict (the same fresh load decides the same edge).
			return err
		}
		return fmt.Errorf("goal control: %w", err)
	}
	return fmt.Errorf("goal control: goal %s: concurrent updates persisted after %d CAS retries: %w", goalID, goalControlCASRetries, lastErr)
}

// goalWireJSON renders the persisted goal in the agents.goals.get wire
// shape (the same Goal JSON tags the existing endpoint emits) so the C3
// "goal" field stays representation-consistent across the goal surfaces.
func goalWireJSON(ctx context.Context, store *employee.GoalStore, goalID string) (map[string]any, error) {
	g, err := store.Get(ctx, goalID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, fmt.Errorf("goal control: marshal goal: %w", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("goal control: decode goal: %w", err)
	}
	return obj, nil
}

// resumeBudgetStoppedGoal resumes a budget-stopped goal (issue #292
// resume path): the C-P3 human-gated unblock edge (blocked -> active via
// UpdateWithTransition allowHumanBypass=true, the same authority
// Manager.UpdateGoal holds — the operator path this RPC renders). It
// re-arms the goal so the round driver continues it, clears an
// operator_pause stamp, and returns a user-language refusal for every
// non-resumable shape — a retired goal is terminal (the fence rejects),
// an unknown goal is not found, an active goal needs no resume (the
// refusal says so; a cap raise alone already unblocked its next check).
// CAS revision conflicts reload-and-retry like applyGoalControl.
func resumeBudgetStoppedGoal(ctx context.Context, store *employee.GoalStore, goalID string) error {
	var lastErr error
	for attempt := 0; attempt < goalControlCASRetries; attempt++ {
		g, err := store.Get(ctx, goalID)
		if err != nil {
			if errors.Is(err, employee.ErrGoalNotFound) {
				return fmt.Errorf("goal %s does not exist", goalID)
			}
			return fmt.Errorf("load goal: %w", err)
		}
		switch g.State {
		case employee.GoalActive:
			// Not stopped (or already resumed): the cap raise is the
			// operator's action; resuming a running goal is a no-op
			// dressed as success — refuse so the answer stays honest.
			return fmt.Errorf("goal %s is already active — no resume needed; the raised cap takes effect on its next budget check", goalID)
		case employee.GoalRetired:
			return fmt.Errorf("goal %s is retired and cannot resume — create a new goal instead", goalID)
		case employee.GoalPaused:
			// Operator-paused goals stay paused: the pause was a human
			// decision separate from the budget trip; resuming it here
			// would silently override that. The refusal says which
			// surface owns the resume.
			return fmt.Errorf("goal %s is paused by an operator — resume it through goal.resume, not the budget continue", goalID)
		case employee.GoalBlocked:
			// The budget-stopped shape: clear any stale operator-stamped
			// reason (none should exist on a round-limit block), run the
			// human-gated unblock edge, and re-arm continuation. The
			// BlockedReason field is lock-guarded (the store's writer
			// reads it through autonomySnapshot) — mutate under the
			// exported Lock/Unlock pair; Activate() takes mu itself, so
			// it must NOT be called while the explicit lock is held.
			g.Lock()
			g.BlockedReason = nil
			g.State = employee.GoalActive
			g.Unlock()
			g.Activate()
			if err := store.UpdateWithTransition(ctx, g, true); err != nil {
				if errors.Is(err, employee.ErrGoalRevisionConflict) {
					lastErr = err
					continue
				}
				if errors.Is(err, employee.ErrGoalTransition) {
					return fmt.Errorf("goal %s cannot resume from state %s", goalID, g.State.String())
				}
				return fmt.Errorf("resume goal: %w", err)
			}
			return nil
		default:
			return fmt.Errorf("goal %s is in state %s and cannot resume", goalID, g.State.String())
		}
	}
	return fmt.Errorf("goal %s: concurrent updates persisted after %d CAS retries: %w", goalID, goalControlCASRetries, lastErr)
}
