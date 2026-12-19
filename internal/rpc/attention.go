package rpc

// attention.go — the operator-question feed (overwatch-tab contract
// OW-C2, plan tree 20261218-overwatch-tab leaf 02): RPC attention.list
// with params {"project_id": "..."} ("" = all) returning
//
//	{"items": [ <OW-C2 item>, ... ]}
//
// Every item is synthesized from EXISTING state — no new tables, no new
// columns, no LLM call for the question/why text (plain sentences
// assembled from the source record fields). Five pinned sources:
//
//	1. task_approval  <- tasks WHERE state='awaiting_approval';
//	   resolve -> task.approve (reject option -> task.reject, params
//	   match internal/rpc/task_approval.go handler shapes).
//	2. reopen         <- steps in state 'rejected' with no successful
//	   revision (internal/task/step.go AreAllCompleted /
//	   PromoteReadySteps rule); resolve -> goal.reopen (foundation C4
//	   params {goal_id, task_id, reason}).
//	3. blocked        <- pending tasks with a pending step whose dep is
//	   terminally unsatisfied (failed, or rejected w/o successful
//	   revision) — read-only item, resolve null; option B names
//	   task.cancel (registered via the task bus proxy).
//	4. gate_approval  <- parked human-approval gates (internal/gate
//	   Type "approval" parks through the gate checkpoint parker,
//	   ParkKindGate / owner gate); enumerated from the park store via
//	   the injected seam; resolve -> agents.goals.approve_gate.
//	5. budget         <- live per-task cost vs the configured per-task
//	   cost cap from the in-memory Budget tracker (llm.
//	   TaskCostSnapshot). NON-DURABLE SOURCE (documented): taskCosts is
//	   in-memory only — it resets on daemon restart and
//	   CleanupStaleEntries evicts quiet entries; staleness is stated
//	   in the item's why text. resolve -> task.cancel (the stop option;
//	   "continue" clears only by raising the cap = out of scope).
//
// ONE COUNT PATH (master.md + leaf 01 handoff): the durable task-store
// half of the feed is openAttentionItems below; countOpenAttentionItems
// (project.missions asks) is its len() projection, so asks == the
// attention[] items for a goal by construction, and project.missions
// result.attention and attention.list are fed by the SAME assembly.
// attention.list additionally folds the two LIVE sources (gate/budget)
// which are not task-store rows and therefore never counted in asks —
// project.missions carries the task-store half only, so the
// asks == len(attention-for-goal) invariant holds on that payload.
//
// LAYERING: same rule as project_missions.go — the goal halves arrive
// through the injected GetGoal seam; the park-store and budget reads
// arrive as closures the daemon wiring fills (internal/rpc keeps its
// imports at project/task/plan/metrics level).

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/task"
)

// Attention kinds (frozen OW-C2 enum).
const (
	AttentionKindGateApproval = "gate_approval"
	AttentionKindTaskApproval = "task_approval"
	AttentionKindBudget       = "budget"
	AttentionKindReopen       = "reopen"
	AttentionKindBlocked      = "blocked"
)

// AttentionOption is one answer choice (frozen key/label pair shape).
// Resolve is the leaf-07 option-level wiring (additive, omitted when the
// option has no backend rpc): where an option names an action a registered
// RPC serves — today only task_approval's reject -> task.reject — the pane
// can dispatch THAT option instead of leaving it disabled. The item-level
// resolve stays verbatim for backward shape tolerance.
type AttentionOption struct {
	Key     string            `json:"key"`
	Label   string            `json:"label"`
	Resolve *AttentionResolve `json:"resolve,omitempty"`
}

// AttentionRecommendation is the derived best option (nullable).
type AttentionRecommendation struct {
	Key       string `json:"key"`
	Rationale string `json:"rationale"`
}

// AttentionEvidence references a source record (kind gate|bench|journal|
// verdict). The sources carry ids, not bench/journal rows: verdict refs
// name the rejected step (its review verdict is the ask), gate refs name
// the parked goal, and the budget ask references its task ledger scope.
type AttentionEvidence struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// AttentionResolve is the passthrough envelope the client executes
// verbatim (leaf 06): an already-registered RPC + its params.
type AttentionResolve struct {
	RPC    string         `json:"rpc"`
	Params map[string]any `json:"params"`
}

// AttentionItem is one OW-C2 feed element. Keys are frozen verbatim;
// every key is always emitted (options/evidence arrays never null;
// recommendation/resolve may be null; step_id/task_id empty strings when
// the subject carries no such link — the Dart model parses them as
// strings).
type AttentionItem struct {
	ID             string                   `json:"id"`
	Kind           string                   `json:"kind"`
	ProjectID      string                   `json:"project_id"`
	GoalID         string                   `json:"goal_id"`
	PlanID         string                   `json:"plan_id"`
	TaskID         string                   `json:"task_id"`
	StepID         string                   `json:"step_id"`
	Question       string                   `json:"question"`
	Why            string                   `json:"why"`
	Options        []AttentionOption        `json:"options"`
	Recommendation *AttentionRecommendation `json:"recommendation"`
	Evidence       []AttentionEvidence      `json:"evidence"`
	CreatedAt      string                   `json:"created_at"`
	AgeSecs        int64                    `json:"age_secs"`
	Resolve        *AttentionResolve        `json:"resolve"`
}

// ParkedGate is one parked approval-gate row (gate_park.go parker,
// ParkKindGate): kind "goal"/"plan", the gate id (goal/plan id), and
// when the gate was raised. The daemon fills the seam over the park
// store; rpc stays park-type-agnostic besides this struct.
type ParkedGate struct {
	GateKind    string
	GateID      string
	RequestedAt time.Time
}

// AttentionDeps wires the feed's sources. TasksDB/PlansDB are the same
// handles project.missions uses; the goal/park/budget seams are injected
// closures (nil degrades its kind to absent, never an error).
type AttentionDeps struct {
	// TasksDB / PlansDB are the store handles (task.Store.DB() /
	// plan.SQLiteStore.DB()). TasksDB nil => the call answers a clear
	// error; PlansDB nil => no project attribution ("" buckets).
	TasksDB func() *sql.DB
	PlansDB func() *sql.DB
	// GetGoal resolves a goal id to the frozen C3 goal block (same seam
	// as ProjectMissionsDeps.GetGoal): used for the goal subject text
	// on gate_approval items. (nil, nil) = no such goal.
	GetGoal func(ctx context.Context, goalID string) (*GoalGraphNode, error)
	// ListParkedGates enumerates parked approval gates (goal-kind rows
	// produce gate_approval items; other kinds are ignored — plan
	// approval parks already surface as awaiting_approval tasks).
	// nil => kind absent from the feed.
	ListParkedGates func(ctx context.Context) ([]ParkedGate, error)
	// TaskCosts returns the live per-task USD cost map + configured
	// per-task cost cap (0 = no cap => kind absent). NON-DURABLE: the
	// in-memory Budget snapshot, staleness stated in the item why text.
	// nil => kind absent.
	TaskCosts func(ctx context.Context) (costs map[string]float64, perTaskCostCap float64)
}

// AttentionHandler serves attention.list over the same OW-C1 join used
// for scoping (project.missions' collectGoals), so a scoped call sees
// exactly that project's goals' asks.
type AttentionHandler struct {
	deps     AttentionDeps
	joinDeps ProjectMissionsDeps
}

// NewAttentionHandler builds the handler from the injected seams.
func NewAttentionHandler(deps AttentionDeps) *AttentionHandler {
	joinDeps := ProjectMissionsDeps{
		PlansDB: deps.PlansDB,
		TasksDB: deps.TasksDB,
	}
	return &AttentionHandler{deps: deps, joinDeps: joinDeps}
}

// RegisterAttentionMethods registers attention.list on server. Nil-safe.
func (h *AttentionHandler) RegisterAttentionMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("attention.list", h.handleAttentionList)
}

// RegisterAttentionRPC is the daemon-side registration seam (mirrors
// RegisterProjectMissionsRPC).
func RegisterAttentionRPC(server *Server, deps AttentionDeps) {
	if server == nil {
		return
	}
	NewAttentionHandler(deps).RegisterAttentionMethods(server)
}

// handleAttentionList answers attention.list {"project_id": "..."}
// ("" = all projects).
func (h *AttentionHandler) handleAttentionList(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		ProjectID string `json:"project_id"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, fmt.Errorf("attention.list: bad params: %w", err)
		}
	}
	tasksDB := dbOrNil(h.deps.TasksDB)
	if tasksDB == nil {
		return nil, fmt.Errorf("attention.list: task store not configured")
	}

	items := []AttentionItem{}

	// Goal set + project attribution: the OW-C1 join (plans.project_id
	// -> plans.goal_id + plans.task_id -> tasks.goal_id). All-scope
	// sees every plan-reachable goal; a scoped call only its own.
	goalOrder, goalProject := h.scopeGoals(ctx, params.ProjectID)

	// plan_id attribution: first plan per goal (cheap one pass; the
	// gate pins plan_id presence, the join already orders plans by
	// created_at). task->goal map serves the budget source too.
	planByGoal, taskGoal, err := h.readLinkMaps(ctx, tasksDB, goalProject)
	if err != nil {
		return nil, err
	}

	for _, goalID := range goalOrder {
		goalItems, err := openAttentionItems(ctx, tasksDB, goalID, goalProject[goalID], planByGoal[goalID])
		if err != nil {
			return nil, err
		}
		items = append(items, goalItems...)
	}

	// Source 4 — gate_approval (live park-store state, not a task-store
	// row: never counted in project.missions asks, see the header).
	if h.deps.ListParkedGates != nil {
		parked, err := h.deps.ListParkedGates(ctx)
		if err != nil {
			return nil, fmt.Errorf("attention.list: parked gates: %w", err)
		}
		for _, g := range parked {
			if g.GateKind != "goal" {
				continue
			}
			proj, inScope := goalProject[g.GateID]
			if !inScope {
				// Parked goal the join never reached: Unassigned in
				// the all-scope call, excluded from a scoped call.
				if params.ProjectID != "" {
					continue
				}
				proj = ""
			}
			if params.ProjectID != "" && proj != params.ProjectID {
				continue
			}
			item := AttentionItem{
				ID:        attentionID(AttentionKindGateApproval, g.GateID),
				Kind:      AttentionKindGateApproval,
				ProjectID: proj,
				GoalID:    g.GateID,
				Question:  fmt.Sprintf("Approve the parked approval gate for goal %s?", g.GateID),
				Why:       "The goal loop parked its turn on a human-approval gate (internal/gate approval type: the gate never shells out; only an operator releases it).",
				Options: []AttentionOption{
					{Key: "A", Label: "approve the gate"},
					// No paired reject RPC exists for parked gates
					// (agents.goals.approve_gate is the only drain
					// route), so B is a documented no-op-with-
					// reason: the goal stays parked.
					{Key: "B", Label: "decline (no server-side gate reject; the goal stays parked)"},
				},
				Evidence:  []AttentionEvidence{{Kind: "gate", Ref: g.GateID}},
				CreatedAt: formatAttentionTime(g.RequestedAt),
				AgeSecs:   attentionAgeSecs(g.RequestedAt),
				Resolve:   &AttentionResolve{RPC: "agents.goals.approve_gate", Params: map[string]any{"goal_id": g.GateID}},
			}
			if h.deps.GetGoal != nil {
				if goal, err := h.deps.GetGoal(ctx, g.GateID); err == nil && goal != nil && goal.Objective != "" {
					item.Question = fmt.Sprintf("Approve the parked approval gate for goal %q?", goal.Objective)
					item.Why = fmt.Sprintf("Goal %s (%s) parked its turn on a human-approval gate; approval releases it, and an approval gate never shells out.", g.GateID, goal.State)
				}
			}
			items = append(items, item)
		}
	}

	// Source 5 — budget (live in-memory state, NON-DURABLE: resets on
	// daemon restart, stale entries evicted — stated in the why text).
	if h.deps.TaskCosts != nil {
		costs, perTaskCap := h.deps.TaskCosts(ctx)
		if perTaskCap > 0 {
			for _, goalID := range goalOrder {
				for taskID, cost := range costs {
					if taskGoal[taskID] != goalID || cost < perTaskCap {
						continue
					}
					items = append(items, AttentionItem{
						ID:        attentionID(AttentionKindBudget, taskID),
						Kind:      AttentionKindBudget,
						ProjectID: goalProject[goalID],
						GoalID:    goalID,
						PlanID:    planByGoal[goalID],
						TaskID:    taskID,
						Question:  fmt.Sprintf("Task %s is over its cost cap — keep it running?", taskID),
						Why:       fmt.Sprintf("Live in-memory budget snapshot: $%.4f spent vs the $%.4f per-task cap. The snapshot is advisory — it resets on daemon restart and evicts idle tasks — so treat it as pressure, not a ledger. Continuing only clears the ask by raising the cap (out of scope here).", cost, perTaskCap),
						Options: []AttentionOption{
							{Key: "A", Label: "continue"},
							{Key: "B", Label: "stop task"},
						},
						Recommendation: &AttentionRecommendation{Key: "B", Rationale: "the task already crossed its configured cost cap"},
						// Evidence: the ask has no persisted record id
						// (in-memory source); the task ledger scope
						// is the ref.
						Evidence:  []AttentionEvidence{{Kind: "journal", Ref: taskID}},
						CreatedAt: formatAttentionTime(time.Now().UTC()),
						AgeSecs:   0,
						Resolve:   &AttentionResolve{RPC: "task.cancel", Params: map[string]any{"task_id": taskID}},
					})
				}
			}
		}
	}

	return map[string]any{"items": items}, nil
}

// scopeGoals runs the OW-C1 join for the feed's goal set: goal ids in
// first-seen order with their project attribution ("" = Unassigned).
// plansDB missing => the feed runs unscoped over every task-store goal.
func (h *AttentionHandler) scopeGoals(ctx context.Context, projectID string) ([]string, map[string]string) {
	plansDB := dbOrNil(h.deps.PlansDB)
	if plansDB == nil {
		// No plan store: fall back to every goal the task table knows,
		// all attributed to the "" bucket (scoping degrades, the feed
		// stays answerable).
		goals := []string{}
		proj := map[string]string{}
		if tasksDB := dbOrNil(h.deps.TasksDB); tasksDB != nil {
			rows, err := tasksDB.QueryContext(ctx, `SELECT DISTINCT goal_id FROM tasks WHERE goal_id IS NOT NULL AND goal_id <> '' ORDER BY goal_id`)
			if err == nil {
				defer rows.Close()
				for rows.Next() {
					var gid string
					if err := rows.Scan(&gid); err == nil {
						if _, seen := proj[gid]; !seen {
							goals = append(goals, gid)
							proj[gid] = ""
						}
					}
				}
			}
		}
		return goals, proj
	}
	missions := NewProjectMissionsHandler(h.joinDeps)
	order, proj, err := missions.collectGoals(ctx, plansDB, projectID)
	if err != nil {
		return []string{}, map[string]string{}
	}
	return order, proj
}

// readLinkMaps does one cheap pass for the feed's attribution: first
// plan id per goal (plans ordered by created_at, same posture as the
// OW-C1 join) and the task->goal map (budget source needs goal
// attribution for ids that only exist in the live cost snapshot).
func (h *AttentionHandler) readLinkMaps(ctx context.Context, tasksDB *sql.DB, goalProject map[string]string) (map[string]string, map[string]string, error) {
	planByGoal := map[string]string{}
	if plansDB := dbOrNil(h.deps.PlansDB); plansDB != nil {
		rows, err := plansDB.QueryContext(ctx, `SELECT goal_id, id FROM plans WHERE goal_id IS NOT NULL AND goal_id <> '' ORDER BY created_at ASC, id ASC`)
		if err != nil {
			return nil, nil, fmt.Errorf("attention.list: plan links: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var goalID, planID sql.NullString
			if err := rows.Scan(&goalID, &planID); err != nil {
				return nil, nil, fmt.Errorf("attention.list: scan plan link: %w", err)
			}
			if goalID.String != "" && planID.String != "" {
				if _, seen := planByGoal[goalID.String]; !seen {
					planByGoal[goalID.String] = planID.String
				}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, nil, fmt.Errorf("attention.list: plan link rows: %w", err)
		}
		rows.Close()
	}

	taskGoal := map[string]string{}
	trows, err := tasksDB.QueryContext(ctx, `SELECT id, goal_id FROM tasks`)
	if err != nil {
		return nil, nil, fmt.Errorf("attention.list: task goal map: %w", err)
	}
	defer trows.Close()
	for trows.Next() {
		var taskID string
		var goalID sql.NullString
		if err := trows.Scan(&taskID, &goalID); err != nil {
			return nil, nil, fmt.Errorf("attention.list: scan task goal map: %w", err)
		}
		taskGoal[taskID] = goalID.String
	}
	if err := trows.Err(); err != nil {
		return nil, nil, fmt.Errorf("attention.list: task goal map rows: %w", err)
	}
	return planByGoal, taskGoal, nil
}

// openAttentionItems is THE assembly (leaf 01 handoff "one count path"):
// the three durable task-store attention sources for one goal, returned
// as items. countOpenAttentionItems (project.missions asks) is its len()
// projection and project.missions result.attention is fed from the same
// call, so asks == len(attention-for-goal) by construction. Source
// rules, over existing rows only (no new tables/columns):
//
//   - task_approval: tasks WHERE state='awaiting_approval' (task.go:20)
//   - reopen:        steps in state 'rejected' with no successful
//     revision (the same resolution rule as internal/task/step.go's
//     AreAllCompleted / PromoteReadySteps: a successfully-terminal
//     revision step naming the original as its LAST depends_on entry
//     resolves the rejection)
//   - blocked:       tasks in state 'pending' with a pending step whose
//     dependency is terminally unsatisfied (failed, or rejected without
//     a successful revision)
func openAttentionItems(ctx context.Context, tasksDB *sql.DB, goalID, projectID, planID string) ([]AttentionItem, error) {
	trows, err := tasksDB.QueryContext(ctx,
		`SELECT id, name, state, updated_at FROM tasks WHERE goal_id = ?`, goalID)
	if err != nil {
		return nil, fmt.Errorf("attention: tasks for %s: %w", goalID, err)
	}
	defer trows.Close()
	type taskInfo struct {
		name   string
		state  string
		updtAt string
	}
	tasks := map[string]taskInfo{}
	taskOrder := []string{}
	for trows.Next() {
		var (
			id, state string
			name      sql.NullString
			updtAt    sql.NullString
		)
		if err := trows.Scan(&id, &name, &state, &updtAt); err != nil {
			return nil, fmt.Errorf("attention: scan task: %w", err)
		}
		if _, seen := tasks[id]; !seen {
			taskOrder = append(taskOrder, id)
		}
		tasks[id] = taskInfo{name: name.String, state: state, updtAt: updtAt.String}
	}
	if err := trows.Err(); err != nil {
		return nil, fmt.Errorf("attention: task rows: %w", err)
	}
	trows.Close()

	srows, err := tasksDB.QueryContext(ctx,
		`SELECT s.task_id, s.id, s.state, s.depends_on, s.review_reason, s.updated_at
		 FROM task_steps s JOIN tasks t ON t.id = s.task_id
		 WHERE t.goal_id = ?
		 ORDER BY s.task_id ASC, s.sequence ASC`, goalID)
	if err != nil {
		return nil, fmt.Errorf("attention: steps for %s: %w", goalID, err)
	}
	defer srows.Close()
	type stepInfo struct {
		taskID       string
		state        string
		dependsOn    []string
		reviewReason string
		updtAt       string
	}
	steps := map[string]stepInfo{}
	stepOrder := []string{}
	for srows.Next() {
		var (
			stepID    string
			st        stepInfo
			dependsOn sql.NullString
			reason    sql.NullString
			updtAt    sql.NullString
		)
		if err := srows.Scan(&st.taskID, &stepID, &st.state, &dependsOn, &reason, &updtAt); err != nil {
			return nil, fmt.Errorf("attention: scan step: %w", err)
		}
		st.reviewReason = reason.String
		st.updtAt = updtAt.String
		if dependsOn.Valid && dependsOn.String != "" {
			if err := json.Unmarshal([]byte(dependsOn.String), &st.dependsOn); err != nil {
				return nil, fmt.Errorf("attention: step depends_on: %w", err)
			}
		}
		if _, seen := steps[stepID]; !seen {
			stepOrder = append(stepOrder, stepID)
		}
		steps[stepID] = st
	}
	if err := srows.Err(); err != nil {
		return nil, fmt.Errorf("attention: step rows: %w", err)
	}
	srows.Close()

	// Rejections resolved by a successful revision (step.go rule; same
	// inference as goal_graph's readSteps revision_of).
	resolvedRejected := map[string]bool{}
	for _, sid := range stepOrder {
		s := steps[sid]
		if task.StepState(s.state).IsSuccessfullyTerminal() &&
			task.IsRevisionStep(sid) && len(s.dependsOn) > 0 {
			resolvedRejected[s.dependsOn[len(s.dependsOn)-1]] = true
		}
	}

	items := []AttentionItem{}

	// Source 1 — task_approval.
	for _, tid := range taskOrder {
		t := tasks[tid]
		if t.state != string(task.StateAwaitingApproval) {
			continue
		}
		subject := t.name
		if subject == "" {
			subject = tid
		}
		createdAt := parseAttentionTime(t.updtAt)
		items = append(items, AttentionItem{
			ID:        attentionID(AttentionKindTaskApproval, tid),
			Kind:      AttentionKindTaskApproval,
			ProjectID: projectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    tid,
			Question:  fmt.Sprintf("Approve the plan for task %q?", subject),
			Why:       fmt.Sprintf("Task %s is parked in state awaiting_approval; it executes only after an approval, and stays parked otherwise.", tid),
			Options: []AttentionOption{
				{Key: "A", Label: "approve"},
				{
					Key:   "B",
					Label: "reject",
					// Leaf-07 option-level wiring: task.reject IS a
					// registered rpc (task_approval.go), so the
					// paired B option dispatches it instead of
					// rendering disabled; the item-level resolve
					// stays task.approve (backward shape).
					Resolve: &AttentionResolve{
						RPC:    "task.reject",
						Params: map[string]any{"task_id": tid},
					},
				},
			},
			Evidence:  []AttentionEvidence{},
			CreatedAt: formatAttentionTime(createdAt),
			AgeSecs:   attentionAgeSecs(createdAt),
			// resolve names the approve action (the params load
			// into task.approve's request shape); option B is
			// task.reject with {task_id, reason}.
			Resolve: &AttentionResolve{RPC: "task.approve", Params: map[string]any{"task_id": tid}},
		})
	}

	// Source 2 — reopen (unresolved rejected steps).
	for _, sid := range stepOrder {
		s := steps[sid]
		if s.state != string(task.StepRejected) || resolvedRejected[sid] {
			continue
		}
		createdAt := parseAttentionTime(s.updtAt)
		why := fmt.Sprintf("Step %s was rejected and no successful revision has replaced it, so its task cannot complete without a rework.", sid)
		if s.reviewReason != "" {
			why = fmt.Sprintf("Step %s was rejected (%s) and no successful revision has replaced it.", sid, s.reviewReason)
		}
		items = append(items, AttentionItem{
			ID:        attentionID(AttentionKindReopen, sid),
			Kind:      AttentionKindReopen,
			ProjectID: projectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    s.taskID,
			StepID:    sid,
			Question:  fmt.Sprintf("Reopen task %s to revise rejected step %s?", s.taskID, sid),
			Why:       why,
			Options: []AttentionOption{
				{Key: "A", Label: "reopen for revision"},
				{Key: "B", Label: "leave closed"},
			},
			Recommendation: &AttentionRecommendation{Key: "A", Rationale: "an unresolved rejection blocks the task's completion — accepting reopens it with one revision step carrying the reviewer reason"},
			Evidence:       []AttentionEvidence{{Kind: "verdict", Ref: sid}},
			CreatedAt:      formatAttentionTime(createdAt),
			AgeSecs:        attentionAgeSecs(createdAt),
			// Foundation C4 shape: goal.reopen requires
			// {goal_id, task_id, reason}; the reason is the
			// rejection feedback, verbatim when stored.
			Resolve: &AttentionResolve{RPC: "goal.reopen", Params: map[string]any{
				"goal_id": goalID,
				"task_id": s.taskID,
				"reason":  attentionReopenReason(s.reviewReason, sid),
			}},
		})
	}

	// Source 3 — blocked (pending tasks with terminally-unsatisfied deps).
	blockedTask := map[string]bool{}
	for _, sid := range stepOrder {
		s := steps[sid]
		if s.state != string(task.StepPending) {
			continue
		}
		t, ok := tasks[s.taskID]
		if !ok || t.state != string(task.StatePending) || blockedTask[s.taskID] {
			continue
		}
		var blocker string
		for _, dep := range s.dependsOn {
			ds, known := steps[dep]
			if !known {
				continue
			}
			dState := task.StepState(ds.state)
			if dState == task.StepFailed ||
				(dState == task.StepRejected && !resolvedRejected[dep]) {
				blockedTask[s.taskID] = true
				blocker = dep
				break
			}
		}
		if !blockedTask[s.taskID] {
			continue
		}
		subject := t.name
		if subject == "" {
			subject = s.taskID
		}
		createdAt := parseAttentionTime(t.updtAt)
		items = append(items, AttentionItem{
			ID:        attentionID(AttentionKindBlocked, s.taskID),
			Kind:      AttentionKindBlocked,
			ProjectID: projectID,
			GoalID:    goalID,
			PlanID:    planID,
			TaskID:    s.taskID,
			Question:  fmt.Sprintf("Task %q is blocked on a dead dependency — acknowledge or cancel it?", subject),
			Why:       fmt.Sprintf("Task %s is pending but step %s depends on %s, which failed terminally and no revision resolves it; nothing will promote this task.", s.taskID, sid, blocker),
			Options: []AttentionOption{
				{Key: "A", Label: "acknowledge"},
				{Key: "B", Label: "cancel task"},
			},
			// Read-only item (OW-C2): acknowledge is client-local
			// and cancel rides option B's task.cancel name; no
			// single server action to pin, so resolve is null.
			Resolve:   nil,
			Evidence:  []AttentionEvidence{{Kind: "verdict", Ref: blocker}},
			CreatedAt: formatAttentionTime(createdAt),
			AgeSecs:   attentionAgeSecs(createdAt),
		})
	}
	return items, nil
}

func attentionID(kind, subjectID string) string {
	return "att:" + kind + ":" + subjectID
}

// attentionReopenReason keeps goal.reopen's required reason non-empty
// (the handler refuses a blank one): the stored rejection feedback when
// present, else a deterministic stand-in naming the step.
func attentionReopenReason(reviewReason, stepID string) string {
	if reviewReason != "" {
		return reviewReason
	}
	return "attention feed: rejected step " + stepID + " has no successful revision"
}

// parseAttentionTime reads a stored RFC3339 timestamp; unparseable/empty
// values degrade to the zero time (age falls back to 0, created_at to
// the raw string via formatAttentionTime's zero check).
func parseAttentionTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	return time.Time{}
}

func formatAttentionTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func attentionAgeSecs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	age := int64(time.Now().UTC().Sub(t.UTC()).Seconds())
	if age < 0 {
		return 0
	}
	return age
}

// dbOrNil resolves an injected DB getter.
func dbOrNil(get func() *sql.DB) *sql.DB {
	if get == nil {
		return nil
	}
	return get()
}
