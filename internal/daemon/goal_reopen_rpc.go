package daemon

// goal_reopen_rpc.go registers the goal.reopen RPC (mission-control-
// foundation leaf 07, contract C4 task half): the seam closes over the live
// task Registry (internal/rpc imports internal/task directly — goal_graph.go
// precedent) and reuses the leaf-04 goal renderer/audit lane for the C3
// echo. Pattern: registerGoalControlRPC — nil-safe wiring called from
// daemon New before the listeners serve; an unwired task registry leaves the
// method registered but answering a clean "not configured" RPC error.

import (
	"context"
	"log/slog"

	"github.com/bhodgens/meept/internal/rpc"
)

// registerGoalReopenRPC registers goal.reopen on the RPC server.
func registerGoalReopenRPC(c *Components, server *rpc.Server, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	deps := rpc.GoalReopenDeps{}
	if c != nil {
		deps.Tasks = c.TaskRegistry
		if c.EmployeeGoalStore != nil {
			store := c.EmployeeGoalStore
			deps.GoalJSON = func(ctx context.Context, goalID string) (map[string]any, error) {
				return goalWireJSON(ctx, store, goalID)
			}
			deps.AuditEmployeeID = func(ctx context.Context, goalID string) string {
				if g, err := store.Get(ctx, goalID); err == nil && g != nil {
					return g.EmployeeID
				}
				return ""
			}
		}
		// Audit lane: the shared hash-chain store, same handle the
		// control/group lanes ride (single pool over tool_audit_chain.db).
		if c.ToolGateAudit != nil {
			deps.Audit = c.ToolGateAudit
		}
	}

	rpc.RegisterGoalReopenRPC(server, deps)
	logger.Info("goal.reopen RPC handler registered", "task_registry", deps.Tasks != nil)
}
