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
//
// The session-scoped `changes` source (issue #287) rides two closures over
// handles the daemon already owns:
//   - ListSessionScopes asserts the narrow ListProjectScopes capability on
//     the session store (concrete on both stores; deliberately NOT a
//     session.Store interface method, which would break every embedding fake)
//     so a change's session resolves to its project/goal binding in ONE read.
//   - ListPendingChanges wraps PendingChangesRegistry.GetBySessions — the
//     aggregate read: one pass over the registry for the whole session set,
//     never one changes.list per session.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/session"
)

// sessionScopeLister is the optional capability the `changes` source needs
// from the session store: one bulk session->project/goal read. Declared here
// (not on session.Store) because that interface is wide and test fakes embed
// it — an added method would be a nil-call trap for every fake.
type sessionScopeLister interface {
	ListProjectScopes(projectID string) ([]session.ProjectScope, error)
}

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
		// changes source: aggregate pending-change read over the registry
		// the file-write/file-edit tools stage into.
		if c.PendingChanges != nil {
			registry := c.PendingChanges
			deps.ListPendingChanges = func(_ context.Context, sessionIDs []string) ([]rpc.AttentionPendingChange, error) {
				staged := registry.GetBySessions(sessionIDs)
				changes := make([]rpc.AttentionPendingChange, 0, len(staged))
				for _, ch := range staged {
					changes = append(changes, rpc.AttentionPendingChange{
						ID:        ch.ID,
						SessionID: ch.SessionID,
						FilePath:  ch.FilePath,
						Diff:      ch.Diff,
						CreatedAt: ch.CreatedAt,
					})
				}
				return changes, nil
			}
		}
		// changes source: session->project/goal attribution, one bulk read.
		if c.SessionStore != nil {
			if scopes, ok := c.SessionStore.(sessionScopeLister); ok {
				deps.ListSessionScopes = func(_ context.Context, projectID string) ([]rpc.AttentionSessionScope, error) {
					rows, err := scopes.ListProjectScopes(projectID)
					if err != nil {
						return nil, err
					}
					out := make([]rpc.AttentionSessionScope, 0, len(rows))
					for _, sc := range rows {
						out = append(out, rpc.AttentionSessionScope{
							SessionID: sc.SessionID,
							ProjectID: sc.ProjectID,
							GoalID:    sc.GoalID,
						})
					}
					return out, nil
				}
			} else {
				// Degradation is documented, never silent: without the
				// capability the kind is absent from the feed.
				logger.Warn("attention feed: session store lacks ListProjectScopes; changes kind disabled",
					"store", fmt.Sprintf("%T", c.SessionStore))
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

// compile-time pins: BOTH session stores must satisfy the attribution
// capability the `changes` source needs, or the kind silently disappears
// from the feed (the daemon holds a session.Store interface, so only these
// assertions prove the concrete types still implement it).
var (
	_ sessionScopeLister = (*session.SQLiteStore)(nil)
	_ sessionScopeLister = (*session.MemoryStore)(nil)
)
