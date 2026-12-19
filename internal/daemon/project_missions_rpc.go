package daemon

// project_missions_rpc.go registers the project.missions RPC
// (overwatch-tab leaf 01, contract OW-C1 join endpoint). Pattern:
// registerGoalGraphRPC — a wiring helper called from the daemon's
// RPC-registration block that closes over live component handles and
// delegates to rpc.RegisterProjectMissionsRPC. Every handle is
// nil-guarded: an unwired store degrades its section, never a boot failure.
//
// The goal halves ride the same employee-manager closures as goal.graph
// (internal/rpc cannot import internal/employee — cycle rule); the
// all-scope Unassigned bucket additionally needs every known goal id, so
// ListGoalIDs iterates employees via the manager's existing ListEmployees
// + ListGoals seam (no per-goal store-wide list is exported).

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

// registerProjectMissionsRPC registers project.missions on the RPC server
// over the live project/plan/task/metrics handles. Nil server -> no-op.
func registerProjectMissionsRPC(c *Components, server *rpc.Server, planStore *plan.SQLiteStore, metricsStore *metrics.Store, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	deps := rpc.ProjectMissionsDeps{}
	if c != nil {
		if c.EmployeeManager != nil {
			mgr := c.EmployeeManager
			// Same goal projection as goal.graph (goal_graph_rpc.go).
			deps.GetGoal = func(ctx context.Context, goalID string) (*rpc.GoalGraphNode, error) {
				g, err := mgr.GetGoal(ctx, goalID)
				if err != nil {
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
			// Goal-store enumeration seam for the all-scope Unassigned
			// bucket: the manager only exposes per-employee ListGoals,
			// so iterate employees (bounded by the roster size).
			deps.ListGoalIDs = func(ctx context.Context) ([]string, error) {
				emps, err := mgr.ListEmployees(ctx, "")
				if err != nil {
					return nil, err
				}
				var ids []string
				for _, e := range emps {
					goals, err := mgr.ListGoals(ctx, e.ID)
					if err != nil {
						// A single employee's goal-store error must not
						// sink the whole enumeration; skip and continue.
						continue
					}
					for _, g := range goals {
						ids = append(ids, g.ID)
					}
				}
				return ids, nil
			}
		}
		if c.ProjectManager != nil {
			deps.Projects = c.ProjectManager
		}
		if c.TaskStore != nil {
			ts := c.TaskStore
			deps.TasksDB = func() *sql.DB { return ts.DB() }
		}
	}
	if metricsStore != nil {
		deps.Metrics = metricsStore
	} else if c != nil && c.MetricsStore != nil {
		deps.Metrics = c.MetricsStore
	}
	if planStore != nil {
		ps := planStore
		deps.PlansDB = func() *sql.DB { return ps.DB() }
	}

	rpc.RegisterProjectMissionsRPC(server, deps)
	logger.Info("project.missions RPC handler registered")
}
