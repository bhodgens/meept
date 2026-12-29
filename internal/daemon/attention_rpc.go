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
//     checkpoint parker's persistence (ParkKindGate rows, owner gate per
//     C-K1) and is BACKEND-PARITY safe (#262): the enumeration reads the
//     sqlite park store (SQLiteParkStore.LoadOwned + agent.DecodeGatePark)
//     AND, when [parking] queue_backend is on, the C-A2 QueueParkBackend
//     (parked_turn jobs rows) — the backend REPLACES the store path
//     (internal/agent/park_backend.go), so a queue-mode daemon holds its
//     gate rows in jobs, not parks.db, and a store-only read answered an
//     empty feed (the #262 bug). Both shapes are enumerated and merged,
//     deduped on the C5 gate identity (gate_kind|gate_id) with the
//     queue-backend row winning (it is the live path while the flag is
//     on; a store row under the same identity is a stale pre-flip row).
//     Flag off => the backend handle is nil and the store path is the
//     only read, byte-identically.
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

// sessionScopeSource resolves the sessionScopeLister capability from the
// active session store, falling back to the underlying hot store when the
// archive facade is installed (session-fidelity C-H3).
func (c *Components) sessionScopeSource() (sessionScopeLister, bool) {
	if c == nil {
		return nil, false
	}
	if lister, ok := c.SessionStore.(sessionScopeLister); ok {
		return lister, true
	}
	if lister, ok := c.SessionHotStore.(sessionScopeLister); ok {
		return lister, true
	}
	return nil, false
}

// dropGateByID removes the gate with the given (gateKind, gateID) identity
// from the accumulated list (#262 merge step: when a queue-backend row
// carries the same C5 identity as a stale store row, the store copy is
// spliced out before the live row is appended, so the feed never shows one
// gate twice). O(n) over an already-small list; order-preserving.
func dropGateByID(gates []rpc.ParkedGate, gateKind, gateID string) []rpc.ParkedGate {
	out := gates[:0]
	for _, g := range gates {
		if g.GateKind == gateKind && g.GateID == gateID {
			continue
		}
		out = append(out, g)
	}
	return out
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
		// #262 backend parity: when parking.queue_backend is on, the
		// gate parker's persistence rides the C-A2 QueueParkBackend
		// (parked_turn jobs rows) and the sqlite store stays empty —
		// a store-only enumeration made gate_approval invisible. The
		// queue backend (when the flag + a persistent queue are live)
		// is captured at registration and enumerated BESIDE the store;
		// the C-A1 seam is replace-not-mirror, so under the flag only
		// the jobs rows are live and the merge dedup keeps identity
		// (gate_kind|gate_id) unique across both shapes.
		queueBackend := c.parkQueueBackend(agent.ParkKindGate, agent.ParkOwnerGate)
		if c.ParkStore != nil || queueBackend != nil {
			parkStore := c.ParkStore
			deps.ListParkedGates = func(ctx context.Context) ([]rpc.ParkedGate, error) {
				gates := make([]rpc.ParkedGate, 0, 8)
				seen := make(map[string]struct{})
				if parkStore != nil {
					// ReadOwned (the #261 pure read behind LoadOwned)
					// is the exported gate-row reader; gate parks
					// schedule at the far-future gateParkHorizon so
					// none are ever time-expired here. An attention
					// feed is a READ: it must never mutate the park
					// store (the old LoadOwned-with-real-clock
					// posture still deleted rows whose resume time
					// had legitimately passed — pruning belongs to
					// the gate parker's own re-arm sweep, never a
					// feed).
					recs, _, err := parkStore.ReadOwned(ctx, agent.ParkKindGate, agent.ParkOwnerGate)
					if err != nil {
						return nil, err
					}
					for _, rec := range recs {
						data, _, err := agent.DecodeGatePark(rec)
						if err != nil {
							// Undecodable rows are the parker's
							// problem (it drops them at re-arm);
							// skip, never sink.
							logger.Debug("attention feed: undecodable gate park row skipped", "error", err)
							continue
						}
						key := data.GateKind + "|" + data.GateID
						if _, dup := seen[key]; dup {
							continue
						}
						seen[key] = struct{}{}
						gates = append(gates, rpc.ParkedGate{
							GateKind:    data.GateKind,
							GateID:      data.GateID,
							RequestedAt: data.RequestedAt,
						})
					}
				}
				if queueBackend != nil {
					// Queue-mode gate rows (C-A2): parked_turn jobs
					// rows under the park:gate owner. LoadOwnedKeyed
					// is the same read the parker's re-arm uses —
					// pure here (a non-expired gate row is returned,
					// never deleted; gate rows schedule at the
					// far-future horizon so the expired branch never
					// fires on live rows). The backend is the LIVE
					// path under the flag, so its row wins the dedup
					// against a stale same-identity store row.
					recs, _, err := queueBackend.LoadOwnedKeyed(ctx, agent.ParkKindGate, agent.ParkOwnerGate, time.Now().UTC())
					if err != nil {
						return nil, err
					}
					for _, rec := range recs {
						data, _, err := agent.DecodeGatePark(rec)
						if err != nil {
							logger.Debug("attention feed: undecodable queue gate park row skipped", "error", err)
							continue
						}
						key := data.GateKind + "|" + data.GateID
						delete(seen, key) // queue row overrides a stale store row
						gates = dropGateByID(gates, data.GateKind, data.GateID)
						gates = append(gates, rpc.ParkedGate{
							GateKind:    data.GateKind,
							GateID:      data.GateID,
							RequestedAt: data.RequestedAt,
						})
					}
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
		// #290 per-goal budget-cap trip: the cap read rides the goal
		// store's DB (the employee_goals.budget_cap_usd column), the
		// spend read rides ONE aggregate GROUP BY over the metrics
		// ledger (budget_trip_rpc.go). Either store nil => that seam
		// stays nil => the budget_cap kind is absent (never a boot
		// failure). The metrics handle resolves through the components
		// field (the same handle registerGoalGraphRPC falls back to;
		// registerAttentionRPC takes no metrics param).
		var goalDB *sql.DB
		if c.EmployeeGoalStore != nil {
			goalDB = c.EmployeeGoalStore.DB()
		}
		if seam := goalBudgetCapsReader(goalDB); seam != nil {
			deps.GoalBudgetCaps = seam
		}
		if c.MetricsStore != nil {
			if seam := goalSpendReader(c.MetricsStore.DB()); seam != nil {
				deps.GoalSpend = seam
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
		// tool_confirm source (#304): aggregate parked-call read over
		// the confirm sink the daemon wired (components.ConfirmPending).
		if c.ConfirmPending != nil {
			confReg := c.ConfirmPending
			deps.ListPendingToolCalls = func(_ context.Context, sessionIDs []string) ([]rpc.AttentionPendingToolCall, error) {
				rows := confReg.GetBySessions(sessionIDs)
				parked := make([]rpc.AttentionPendingToolCall, 0, len(rows))
				for _, row := range rows {
					parked = append(parked, rpc.AttentionPendingToolCall{
						ID:        row.ID,
						SessionID: row.SessionID,
						AgentID:   row.AgentID,
						ToolName:  row.ToolName,
						Action:    row.Action,
						Risk:      row.Risk,
						ArgsJSON:  agent.ParkedArgsJSON(row.Args),
						CreatedAt: row.CreatedAt,
					})
				}
				return parked, nil
			}
		}
		// changes source: session->project/goal attribution, one bulk read.
		// Capability lookup: the store itself when it implements
		// sessionScopeLister, else the hot store behind the archive facade
		// (ArchivedStore wraps the hot store without declaring the method).
		if c.SessionStore != nil {
			scopes, ok := c.sessionScopeSource()
			if ok {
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

// The `changes` source asserts the narrow sessionScopeLister capability at
// runtime over c.SessionStore with a fallback to the hot store
// (c.SessionHotStore) because the archive.ArchivedStore facade wraps the hot
// store without exposing ListProjectScopes itself. Concrete *SQLiteStore /
// *MemoryStore pins were replaced by that capability lookup
// (session-fidelity C-H3): no concrete store type assertion remains on the
// daemon components path.
