package daemon

// goal_graph_rpc.go registers the goal.graph RPC (mission-control-foundation
// leaf 05, contract C3 join endpoint). Pattern: registerIntakeStatusRPC —
// a wiring helper called from New's RPC-registration block that closes over
// live component handles and delegates to rpc.RegisterGoalGraphRPC. Every
// handle is nil-guarded: an unwired store degrades its section to empty
// (the handler's posture), never a boot failure and never a nil-deref.
//
// The goal half goes through a closure because internal/rpc cannot import
// internal/employee (employee imports rpc — cycle rule in rpc/registry.go);
// the projection onto the frozen C3 goal keys happens here, reading the
// employee Goal's enum strings verbatim (state/health .String(); objective =
// Mandate; autonomy_tier from the owning employee's constitution, best-
// effort degrading to the tier-1 name when the employee row is gone).

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/rpc"
)

// registerGoalGraphRPC registers goal.graph on the RPC server over the
// live plan/task/metrics store handles. Nil server -> no-op.
func registerGoalGraphRPC(c *Components, server *rpc.Server, planStore *plan.SQLiteStore, metricsStore *metrics.Store, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	deps := rpc.GoalGraphDeps{}
	if c != nil {
		if c.EmployeeManager != nil {
			mgr := c.EmployeeManager
			deps.GetGoal = func(ctx context.Context, goalID string) (*rpc.GoalGraphNode, error) {
				g, err := mgr.GetGoal(ctx, goalID)
				if err != nil {
					// ErrGoalNotFound is the store's "no such goal"
					// signal; the handler turns (nil, nil) into the
					// typed not-found error naming the id (gate T4).
					if errors.Is(err, employee.ErrGoalNotFound) {
						return nil, nil
					}
					return nil, err
				}
				if g == nil {
					return nil, nil
				}
				return goalGraphNodeFromEmployeeGoal(ctx, mgr, g), nil
			}
		}
		if c.TaskStore != nil {
			ts := c.TaskStore
			deps.TasksDB = func() *sql.DB { return ts.DB() }
		}
	}
	// The metrics handle: prefer the caller's (the daemon's local store
	// covers both the token-cache-opened and open-here paths); fall back
	// to the components field so alternative wiring sites still resolve.
	if metricsStore != nil {
		deps.Metrics = metricsStore
	} else if c != nil && c.MetricsStore != nil {
		deps.Metrics = c.MetricsStore
	}
	if planStore != nil {
		ps := planStore
		deps.PlansDB = func() *sql.DB { return ps.DB() }
	}

	rpc.RegisterGoalGraphRPC(server, deps)
	logger.Info("goal.graph RPC handler registered")
}

// goalGraphNodeFromEmployeeGoal projects an employee.Goal onto the frozen
// C3 goal keys.
func goalGraphNodeFromEmployeeGoal(ctx context.Context, mgr *employee.Manager, g *employee.Goal) *rpc.GoalGraphNode {
	node := &rpc.GoalGraphNode{
		ID:            g.ID,
		EmployeeID:    g.EmployeeID,
		State:         g.State.String(),
		Objective:     g.Mandate,
		Health:        g.Health.String(),
		MaxRounds:     g.MaxRounds,
		RoundsStarted: g.RoundsStarted,
		BudgetCapUSD:  g.BudgetCapUSD,
	}
	// Autonomy tier lives on the owning employee's constitution. Read
	// fresh per call (employee rows can be amended); a missing/unreadable
	// employee degrades to the canonical tier-1 name — the C3 field must
	// be present, never invented from nothing else.
	tier := employee.Tier1Reactive
	if emp, err := mgr.GetEmployee(ctx, g.EmployeeID); err == nil && emp != nil {
		tier = emp.Constitution.AutonomyTier
	}
	node.AutonomyTier = tier.String()
	return node
}
