package rpc

// goal_reopen.go — the C4 task-reopen half of the mission-control-foundation
// goal API (leaf 07, plans/20261218-mission-control-foundation/
// 07-goal-reopen-rpc-verifier.md): RPC goal.reopen — reopen a COMPLETED task
// under a goal back to executing, spawning exactly one revision step that
// carries the reviewer reason verbatim, audited via the leaf-06 task-level
// task_state_transitions row (drained by Registry.Update).
//
// LAYERING: internal/task is importable from internal/rpc (goal_graph.go
// precedent — no cycle); only internal/employee must stay behind injected
// closures, so the goal echo rides the same GoalJSON seam shape as the
// leaf-04 control handler, and the task half rides the concrete
// *task.Registry handle directly (RegisterGoalGraphRPC passes concrete
// stores the same way).
//
// C3 JSON (frozen control envelope + the leaf's extra task_id param):
//
//	params: {"goal_id": "...", "task_id": "...", "reason": "..."} // reason required
//	result: {"ok": true, "goal": <GoalJSON>}                      // error on illegal state
//
// Illegal states (every non-completed task; C4: completed -> executing is
// the ONLY reopen out-edge) fail with the wrapped task.ErrNotReopenable and
// write NOTHING: the in-memory flip is discarded before Registry.Update
// persists it, and the revision step is only created after Reopen succeeds.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/task"
)

// GoalReopenDeps holds the injected seams for goal.reopen. Every field is
// optional: an unwired seam answers with a clean "not configured" RPC error
// (the leaf-04 posture — the method stays registered so clients never see
// method-not-found on a partially-wired daemon).
type GoalReopenDeps struct {
	// Tasks is the live task registry (load, audited Update, StepStore).
	Tasks *task.Registry
	// GoalJSON renders the persisted goal's wire object (same renderer as
	// GoalControlDeps.GoalJSON). May be nil; the result then echoes the
	// goal id only.
	GoalJSON func(ctx context.Context, goalID string) (map[string]any, error)
	// Audit is the optional hash-chain audit sink (nil = slog only).
	Audit GoalAuditor
	// AuditEmployeeID resolves a goal's owning employee id for the audit
	// record (best-effort — empty is acceptable, goal_id rides in payload).
	AuditEmployeeID func(ctx context.Context, goalID string) string
}

// GoalReopenHandler serves goal.reopen.
type GoalReopenHandler struct {
	deps   GoalReopenDeps
	logger *slog.Logger
	// auditEmit is the resolved Emit func (nil when deps.Audit is nil),
	// hoisted at construction so the handler body never type-asserts —
	// same shape as GoalControlHandler.
	auditEmit func(ctx context.Context, goalID, taskID, reason string, err error)
}

// NewGoalReopenHandler builds the handler from the injected seams.
func NewGoalReopenHandler(deps GoalReopenDeps) *GoalReopenHandler {
	h := &GoalReopenHandler{deps: deps, logger: slog.Default()}
	if deps.Audit != nil {
		sink := deps.Audit
		h.auditEmit = func(ctx context.Context, goalID, taskID, reason string, err error) {
			var empID string
			if deps.AuditEmployeeID != nil {
				empID = deps.AuditEmployeeID(ctx, goalID)
			}
			rec := auditlog.Record{
				Type:       "goal_control_action",
				EmployeeID: empID,
				At:         time.Now().UTC(),
				Payload: map[string]any{
					"action":  "reopen",
					"goal_id": goalID,
					"task_id": taskID,
					"reason":  reason,
					"applied": err == nil,
					"caller":  describeGoalCaller(ctx),
				},
			}
			if e := emitGoalAudit(ctx, sink, rec); e != nil {
				// Best-effort, mirroring the control handler: the durable
				// outcome already happened; a failed audit append is
				// logged and never mutates the RPC answer.
				h.logger.Warn("goal reopen: audit append failed", "error", e, "goal_id", goalID, "task_id", taskID)
			}
		}
	}
	return h
}

// RegisterGoalReopenMethods registers goal.reopen on server. Nil-safe.
func (h *GoalReopenHandler) RegisterGoalReopenMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("goal.reopen", h.handleReopen)
}

// RegisterGoalReopenRPC is the daemon-side registration seam (mirrors
// RegisterGoalGraphRPC).
func RegisterGoalReopenRPC(server *Server, deps GoalReopenDeps) {
	if server == nil {
		return
	}
	NewGoalReopenHandler(deps).RegisterGoalReopenMethods(server)
}

// goalReopenRequest is the C3 reopen params object (control envelope +
// task_id).
type goalReopenRequest struct {
	GoalID string `json:"goal_id"`
	TaskID string `json:"task_id"`
	Reason string `json:"reason"`
}

// handleReopen answers goal.reopen.
func (h *GoalReopenHandler) handleReopen(ctx context.Context, raw json.RawMessage) (any, error) {
	var req goalReopenRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("invalid params: goal.reopen: %w", err)
		}
	}
	if strings.TrimSpace(req.GoalID) == "" {
		return nil, fmt.Errorf("invalid params: goal.reopen: goal_id is required")
	}
	if strings.TrimSpace(req.TaskID) == "" {
		return nil, fmt.Errorf("invalid params: goal.reopen: task_id is required")
	}
	// C3: "reason required on cancel/reopen" — the reason is the reviewer
	// feedback the revision step carries verbatim; an empty one makes the
	// reopen unauditable in-band.
	if strings.TrimSpace(req.Reason) == "" {
		return nil, fmt.Errorf("invalid params: goal.reopen: reason is required")
	}
	if h == nil || h.deps.Tasks == nil {
		return nil, fmt.Errorf("%w: goal.reopen", ErrGoalControlNotConfigured)
	}

	err := h.reopen(ctx, req.GoalID, req.TaskID, req.Reason)
	h.emitAudit(ctx, req.GoalID, req.TaskID, req.Reason, err)
	if err != nil {
		h.logger.InfoContext(ctx, "goal reopen rejected",
			"goal_id", req.GoalID, "task_id", req.TaskID, "error", err)
		return nil, fmt.Errorf("goal.reopen: %w", err)
	}
	h.logger.InfoContext(ctx, "goal reopen applied",
		"goal_id", req.GoalID, "task_id", req.TaskID, "reason", req.Reason)

	goalObj, rerr := h.renderGoal(ctx, req.GoalID)
	if rerr != nil {
		// The reopen is durable; only its echo failed — report honestly
		// (the leaf-04 renderGoal posture).
		return nil, fmt.Errorf("goal.reopen: reopen applied but goal re-read failed: %w", rerr)
	}
	return map[string]any{"ok": true, "goal": goalObj}, nil
}

// reopen performs the durable work: load -> goal binding check -> pick the
// revision target -> Task.Reopen -> create ONE revision step -> audited
// Update. Order is deliberate (gate T2: an illegal state creates NO step):
// every rejection happens before the first write, and the in-memory Reopen
// flip is only made durable by the Update at the end — an early return
// after a failed step Create still writes no state change.
//
// RETRY SAFETY (#307): the step Create and the Registry.Update land on two
// unsynchronized writes — StepStore.Create executes its INSERT directly and
// Registry.Update rewrites the task row through its own paths (no *sql.Tx
// seam spans both; the task DB and the step table share one file but no
// shared transaction object). A crash between the two persists an orphaned
// pending revision step on a task still marked completed, and a naive retry
// would stack a SECOND revision on top. So before creating a new revision,
// reopen looks for a pending revision step ALREADY chained onto the target
// (a pending step of the same task whose DependsOn names the target — the
// exact shape CreateRevision builds) and REUSES it, so the durable outcome
// of a partially-applied retry is identical to a clean first call. Client
// retries stay safe across process restarts, which no local transaction
// could guarantee anyway.
func (h *GoalReopenHandler) reopen(ctx context.Context, goalID, taskID, reason string) error {
	reg := h.deps.Tasks
	t, err := reg.Get(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task %s: %w", taskID, err)
	}
	if t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	// The RPC is goal-scoped: the task must actually sit under the named
	// goal. Rebinding here would be a different write path (SetGoalID).
	if t.GoalID != goalID {
		return fmt.Errorf("task %s belongs to goal %q, not %q",
			taskID, t.GoalID, goalID)
	}

	// Revision target (leaf 07 decision, recorded in the report): the
	// LAST terminal step of the task (highest sequence, terminal state).
	// A task-level reopen has no natural step to revise; the last terminal
	// step is the work the reviewer was rejecting, and CreateRevision
	// DependsOn it, so the revision only becomes promotable behind it —
	// the same chain shape the review-rejection path builds.
	steps, err := reg.StepStore().ListByTaskID(taskID)
	if err != nil {
		return fmt.Errorf("list steps for %s: %w", taskID, err)
	}
	target := lastTerminalStep(steps)
	if target == nil {
		return fmt.Errorf("task %s has no terminal step to revise (completed task with no terminal step is not reopenable via goal.reopen)", taskID)
	}

	// C4 completed-only edge (leaf 06). ErrNotReopenable on every other
	// state; nothing durable has been touched yet.
	if err := t.Reopen(reason); err != nil {
		return err
	}

	// One revision step, reason verbatim as the reviewer feedback.
	// revisionContext is empty: the description already carries
	// "[REVISION] <desc>\n\nFeedback: <reason>" (CreateRevisionWithContext
	// shape, internal/task/step.go). DependsOn is NOT left empty despite
	// the leaf sketch — CreateRevision chains the revision onto the
	// original step (and the F7 gate pins DependsOn naming the original),
	// which is what keeps the promotion path sane.
	//
	// #307 retry safety: if the crash-recovery shape is already present —
	// a pending revision of THIS target chained via DependsOn — reuse it
	// instead of creating a second one. The in-memory flip below is still
	// applied on this Task copy and persisted by the trailing Update.
	revision := findPendingRevisionStep(steps, target.ID)
	if revision == nil {
		revision = task.CreateRevisionWithContext(target, reason, "")
		if err := reg.StepStore().Create(revision); err != nil {
			return fmt.Errorf("create revision step for %s: %w", taskID, err)
		}
	}

	// Durable flip + the task-level completed -> executing audit row
	// (Registry.Update drains the pending audit note via
	// RecordTaskTransition — the leaf-06 audited write path).
	if err := reg.Update(ctx, t); err != nil {
		return fmt.Errorf("persist reopened task %s: %w", taskID, err)
	}

	// Mirror the review-rejection path (review_manager.go): the new step
	// is a job, so the task's total counter grows — atomic increment
	// (A-08), deliberately AFTER Update, whose full-row write persists
	// the pre-reopen counter snapshot.
	if err := reg.Store().IncrementTotalJobs(taskID); err != nil {
		// Counter drift is logged, not fatal: the reopen itself landed.
		h.logger.Warn("goal reopen: failed to bump total_jobs for revision step",
			"task_id", taskID, "error", err)
	}
	return nil
}

// lastTerminalStep returns the highest-sequence terminal step (completed/
// approved/failed/skipped/rejected), or nil when none exists.
func lastTerminalStep(steps []*task.TaskStep) *task.TaskStep {
	var best *task.TaskStep
	for _, s := range steps {
		if s == nil || !s.State.IsTerminal() {
			continue
		}
		if best == nil || s.Sequence > best.Sequence {
			best = s
		}
	}
	return best
}

// findPendingRevisionStep reports the FIRST pending step of the task that
// is already chained onto wantTargetID via DependsOn — the exact shape
// CreateRevision builds for a revision of that target (#307 crash
// recovery): a pending step whose DependsOn names the target is the
// orphaned revision a previous, partially-applied reopen left behind, and
// it must be reused rather than stacked on top of. Detection is keyed on
// the durable DependsOn link, NOT the volatile "[REVISION]" description
// prefix: users legitimately edit step descriptions, and a stale prefix
// would veto a legal revision of an edited step — but the DependsOn chain
// the promotion path relies on is structural.
func findPendingRevisionStep(steps []*task.TaskStep, wantTargetID string) *task.TaskStep {
	for _, s := range steps {
		if s == nil || s.State != task.StepPending {
			continue
		}
		for _, dep := range s.DependsOn {
			if dep == wantTargetID {
				return s
			}
		}
	}
	return nil
}

// emitAudit runs the audit lane when configured.
func (h *GoalReopenHandler) emitAudit(ctx context.Context, goalID, taskID, reason string, err error) {
	if h.auditEmit != nil {
		h.auditEmit(ctx, goalID, taskID, reason, err)
	}
}

// renderGoal loads the C3 "goal" object via the injected renderer, with the
// same degradation posture as GoalControlHandler.renderGoal: a nil renderer
// or a failed read degrades toward the minimal echo, never to an error on
// its own path (the reopen already decided the outcome).
func (h *GoalReopenHandler) renderGoal(ctx context.Context, goalID string) (map[string]any, error) {
	if h.deps.GoalJSON == nil {
		return map[string]any{"id": goalID, "state": ""}, nil
	}
	obj, err := h.deps.GoalJSON(ctx, goalID)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		obj = map[string]any{}
	}
	if _, ok := obj["id"]; !ok {
		obj["id"] = goalID
	}
	return obj, nil
}
