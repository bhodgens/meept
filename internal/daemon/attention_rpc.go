package daemon

// attention_rpc.go registers the attention.list RPC (overwatch-tab leaf
// 02, contract OW-C2 operator-question feed). Pattern:
// registerProjectMissionsRPC — a wiring helper called from the daemon's
// RPC-registration block that closes over live component handles and
// delegates to rpc.RegisterAttentionRPC. Every handle is nil-guarded:
// an unwired source degrades its kind (the kind is simply absent from
// the feed), never a boot failure.
//
// The two LIVE sources ride injected closures:
//   - gate_approval enumerates parked approval gates from the gate
//     checkpoint parker's persistence (parks.db, ParkKindGate rows,
//     owner gate per C-K1) via SQLiteParkStore.LoadOwned +
//     agent.DecodeGatePark. LIMITATION (documented, not stubbed): with
//     parking.queue_backend=true the parker writes queue rows instead
//     of the sqlite store, so the enumeration sees an empty store and
//     the kind degrades to absent (queue-backend parity is a follow-up;
//     the sqlite posture is the daemon default).
//   - budget reads the live llm.Budget per-task cost snapshot
//     (NON-DURABLE in-memory map — staleness stated in each item's why
//     text). cap 0 (budget disabled / no per-task cost limit) => kind
//     absent.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/rpc"
)

// registerAttentionRPC registers attention.list on the RPC server over
// the live plan/task/park-store/budget handles. Nil server -> no-op.
func registerAttentionRPC(c *Components, server *rpc.Server, planStore *plan.SQLiteStore, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}

	deps := rpc.AttentionDeps{}
	if c != nil {
		if c.EmployeeManager != nil {
			mgr := c.EmployeeManager
			// Same goal projection as project.missions / goal.graph
			// (goal_graph_rpc.go) — only the objective/state are read.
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
		}
		if c.ParkStore != nil {
			parkStore := c.ParkStore
			deps.ListParkedGates = func(ctx context.Context) ([]rpc.ParkedGate, error) {
				// LoadOwned (C-K1 owner scope) is the only exported
				// gate-row reader; gate parks schedule at the far-future
				// gateParkHorizon so none are ever time-expired here.
				// now must be a REAL clock: passing the zero time made
				// every gate row "expired" and silently pruned it from
				// the store (side effect of Load), disabling the kind
				// forever.
				recs, _, err := parkStore.LoadOwned(ctx, agent.ParkKindGate, agent.ParkOwnerGate, time.Now().UTC())
				if err != nil {
					return nil, err
				}
				gates := make([]rpc.ParkedGate, 0, len(recs))
				for _, rec := range recs {
					data, _, err := agent.DecodeGatePark(rec)
					if err != nil {
						// Undecodable rows are the parker's problem
						// (it drops them at re-arm); skip, never sink.
						logger.Debug("attention feed: undecodable gate park row skipped", "error", err)
						continue
					}
					gates = append(gates, rpc.ParkedGate{
						GateKind:    data.GateKind,
						GateID:      data.GateID,
						RequestedAt: data.RequestedAt,
					})
				}
				return gates, nil
			}
		}
		if c.TaskStore != nil {
			ts := c.TaskStore
			deps.TasksDB = func() *sql.DB { return ts.DB() }
		}
		// Budget tracker handle: the components' LLM client owns it
		// (daemon.go wires BudgetStatusSnapshotGetter the same way);
		// guard the nil client.
		if c.LLMClient != nil {
			if budget := c.LLMClient.Budget(); budget != nil {
				deps.TaskCosts = func(ctx context.Context) (map[string]float64, float64) {
					return budget.TaskCostSnapshot(ctx)
				}
			}
		}
	}
	if planStore != nil {
		ps := planStore
		deps.PlansDB = func() *sql.DB { return ps.DB() }
	}

	rpc.RegisterAttentionRPC(server, deps)
	logger.Info("attention.list RPC handler registered")
}

// compile-time pin: the snapshot seam's shape (added here rather than
// relying on inference at the closure above).
var _ func(context.Context) (map[string]float64, float64) = (&llm.Budget{}).TaskCostSnapshot
