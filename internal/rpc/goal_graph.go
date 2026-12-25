package rpc

// goal_graph.go — the mission-control join endpoint (contract C3, plan
// tree 20261218-mission-control-foundation leaf 05): RPC goal.graph with
// params {"goal_id": "..."} returning
//
//	{"goal": {...}, "plans": [...], "tasks": [...], "rollup": {...},
//	 "verdicts": [...]}
//
// with the key names frozen verbatim by master.md C3 (consumer contract for
// the future Mission Control client view). Read-only; empty arrays, never
// null, for missing children.
//
// LAYERING: internal/rpc may NOT import internal/employee (employee imports
// rpc — see registry.go), so the goal half arrives through the injected
// GetGoal seam the daemon wiring fills (the roster.go pattern). plan/task/
// metrics are importable directly; the plan + task sections are bounded
// single-SQL reads over the store handles' DBs (goal_id columns exist on
// plans and tasks; neither store exposes a goal-scoped list API yet).

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/task"
)

// ---------------------------------------------------------------------------
// Frozen C3 response shape
// ---------------------------------------------------------------------------

// GoalGraphResponse is the complete goal.graph result (C3 top-level keys:
// goal / plans / tasks / rollup / verdicts — exactly, nothing else).
type GoalGraphResponse struct {
	Goal     *GoalGraphNode     `json:"goal"`
	Plans    []GoalGraphPlan    `json:"plans"`
	Tasks    []GoalGraphTask    `json:"tasks"`
	Rollup   GoalGraphRollup    `json:"rollup"`
	Verdicts []GoalGraphVerdict `json:"verdicts"`
}

// GoalGraphNode is the C3 goal block: the employee Goal projected onto the
// frozen keys. objective maps from the Goal's stable Mandate; state/health
// are the existing enum strings verbatim.
type GoalGraphNode struct {
	ID            string `json:"id"`
	EmployeeID    string `json:"employee_id"`
	State         string `json:"state"`
	Objective     string `json:"objective"`
	AutonomyTier  string `json:"autonomy_tier"`
	Health        string `json:"health"`
	MaxRounds     int    `json:"max_rounds"`
	RoundsStarted int    `json:"rounds_started"`
	// BudgetCapUSD is the goal's optional USD cost cap (issue #290;
	// 0 = no cap, key omitted via omitempty so legacy consumers parsing
	// the frozen key set keep parsing).
	BudgetCapUSD float64 `json:"budget_cap_usd,omitempty"`
}

// GoalGraphPlan is one plan row with its compiled phases (C3:
// id/title/state/phases[{name,state,depends_on}]).
type GoalGraphPlan struct {
	ID     string           `json:"id"`
	Title  string           `json:"title"`
	State  string           `json:"state"`
	Phases []GoalGraphPhase `json:"phases"`
}

// GoalGraphPhase is one plan phase. plan_phases carries no dependency
// column, so the join expresses the compiled phase ORDER via depends_on:
// each phase depends on its immediate predecessor (the first phase gets an
// empty array).
type GoalGraphPhase struct {
	Name      string   `json:"name"`
	State     string   `json:"state"`
	DependsOn []string `json:"depends_on"`
}

// GoalGraphTask is one task row with its steps and the progress block.
// progress is derived from the loaded steps (completed = state
// completed|approved, total = step count) so it always agrees with the
// steps[] the same call returns.
type GoalGraphTask struct {
	ID            string            `json:"id"`
	State         string            `json:"state"`
	AssignedAgent string            `json:"assigned_agent"`
	GoalID        string            `json:"goal_id"`
	Progress      GoalGraphProgress `json:"progress"`
	Steps         []GoalGraphStep   `json:"steps"`
}

// GoalGraphProgress is the frozen C3 progress block.
type GoalGraphProgress struct {
	Completed int `json:"completed"`
	Total     int `json:"total"`
}

// GoalGraphStep is one step row. depends_on is the persisted JSON list
// (empty array, never null, when absent). revision_of is INFERRED, not
// persisted: CreateRevision names a revision step "step-<task>-rev-<n>-<x>"
// and appends the original step id as the LAST DependsOn entry, so a step
// matching task.IsRevisionStep reports that last dependency as its
// revision_of; every other step reports "".
type GoalGraphStep struct {
	ID         string   `json:"id"`
	State      string   `json:"state"`
	DependsOn  []string `json:"depends_on"`
	RevisionOf string   `json:"revision_of"`
}

// GoalGraphRollup is the C3 rollup block (folded C2 CostByGoal entries;
// NOTE the C3 key is tokens_recv, C2's is tokens_received — the fold
// renames at this boundary). PerTask/PerPlan are the issue-#291
// breakdown fold (additive, omitempty): per-task USD sums over the
// goal's llm_calls, and the same calls regrouped by the task's owning
// plan (plans.task_id). Absent on daemons without attributed rows —
// the summary fields stay byte-compatible for consumers that ignore
// the new keys.
type GoalGraphRollup struct {
	CostUSD    float64 `json:"cost_usd"`
	TokensSent int64   `json:"tokens_sent"`
	TokensRecv int64   `json:"tokens_recv"`
	Calls      int64   `json:"calls"`
	Errors     int64   `json:"errors"`
	// PerTask maps task id -> USD cost of that task's calls within the
	// goal (the same rows the summary folds). Only tasks with >=1 call
	// appear.
	PerTask map[string]float64 `json:"per_task,omitempty"`
	// PerPlan maps plan id -> USD cost of the calls attributed to tasks
	// that plan owns (plans.task_id -> llm_calls.task_id). A call whose
	// task no plan references stays out of per_plan (it is still counted
	// in the summary and in per_task).
	PerPlan map[string]float64 `json:"per_plan,omitempty"`
	// BudgetCapUSD is the goal's per-goal USD cost cap (issue #290, the
	// COST pane's cap line). Carried on the rollup so spent/cap render
	// from ONE response: cost_usd is spent, budget_cap_usd is the cap.
	// 0 = no cap (key omitted via omitempty — byte-compatible).
	BudgetCapUSD float64 `json:"budget_cap_usd,omitempty"`
}

// GoalGraphVerdict is one model_review_verdicts row keyed by subject id.
// verdict carries the row's category (the existing review-verdict
// vocabulary); created_at is the stored RFC3339 timestamp.
type GoalGraphVerdict struct {
	SubjectID    string `json:"subject_id"`
	Verdict      string `json:"verdict"`
	JudgeModelID string `json:"judge_model_id"`
	CreatedAt    string `json:"created_at"`
}

// ---------------------------------------------------------------------------
// Handler + injected sources
// ---------------------------------------------------------------------------

// GoalGraphDeps wires the join's sources. Every field is optional: a nil
// source degrades its section (empty arrays / zero rollup) rather than
// failing the call — except GetGoal, whose absence means the goal half is
// unanswerable and the handler returns a clear error.
type GoalGraphDeps struct {
	// GetGoal resolves a goal id to the C3 goal block. (nil, nil) means
	// "no such goal" (the handler turns that into the typed not-found
	// error naming the id).
	GetGoal func(ctx context.Context, goalID string) (*GoalGraphNode, error)
	// PlansDB / TasksDB are the store handles for the goal_id joins
	// (plan.SQLiteStore.DB() / task.Store.DB()).
	PlansDB func() *sql.DB
	TasksDB func() *sql.DB
	// Metrics supplies the C2 CostByGoal fold and the verdict rows.
	Metrics *metrics.Store
}

// GoalGraphHandler serves goal.graph from the injected sources.
type GoalGraphHandler struct {
	deps GoalGraphDeps
}

// NewGoalGraphHandler builds the handler.
func NewGoalGraphHandler(deps GoalGraphDeps) *GoalGraphHandler {
	return &GoalGraphHandler{deps: deps}
}

// RegisterGoalGraphMethods registers goal.graph on server. Nil-safe.
func (h *GoalGraphHandler) RegisterGoalGraphMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("goal.graph", h.handleGoalGraph)
}

// RegisterGoalGraphRPC is the daemon-side registration seam (mirrors
// RegisterRosterRPC).
func RegisterGoalGraphRPC(server *Server, deps GoalGraphDeps) {
	if server == nil {
		return
	}
	NewGoalGraphHandler(deps).RegisterGoalGraphMethods(server)
}

// handleGoalGraph answers goal.graph {"goal_id": "..."}.
func (h *GoalGraphHandler) handleGoalGraph(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		GoalID string `json:"goal_id"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, fmt.Errorf("goal.graph: bad params: %w", err)
		}
	}
	if params.GoalID == "" {
		return nil, fmt.Errorf("goal.graph: goal_id is required")
	}
	return h.buildGraph(ctx, params.GoalID)
}

func (h *GoalGraphHandler) buildGraph(ctx context.Context, goalID string) (any, error) {
	if h == nil || h.deps.GetGoal == nil {
		return nil, fmt.Errorf("goal.graph: goal store not configured")
	}
	goal, err := h.deps.GetGoal(ctx, goalID)
	if err != nil {
		return nil, fmt.Errorf("goal.graph: %w", err)
	}
	if goal == nil {
		// T4: typed not-found naming the id — never an empty object.
		return nil, fmt.Errorf("goal.graph: goal %q not found", goalID)
	}

	resp := &GoalGraphResponse{
		Goal:     goal,
		Plans:    []GoalGraphPlan{},
		Tasks:    []GoalGraphTask{},
		Verdicts: []GoalGraphVerdict{},
	}
	// #290: the goal's cap rides the rollup so the COST pane renders
	// spent/cap from one response.
	resp.Rollup.BudgetCapUSD = goal.BudgetCapUSD

	plansDB := h.dbOrNil(h.deps.PlansDB)
	if plansDB != nil {
		plans, err := h.readPlans(ctx, plansDB, goalID)
		if err != nil {
			return nil, err
		}
		resp.Plans = plans
	}

	var stepIDs []string
	tasksDB := h.dbOrNil(h.deps.TasksDB)
	if tasksDB != nil {
		tasks, err := h.readTasks(ctx, tasksDB, goalID)
		if err != nil {
			return nil, err
		}
		resp.Tasks = tasks
		for _, t := range tasks {
			for _, s := range t.Steps {
				stepIDs = append(stepIDs, s.ID)
			}
		}
	}

	// C2 rollup: fold every CostByGoal entry (per-task + task-less) into
	// the single C3 rollup block, renaming tokens_received -> tokens_recv.
	if h.deps.Metrics != nil {
		entries, err := h.deps.Metrics.CostByGoal(goalID, time.Time{})
		if err != nil {
			return nil, fmt.Errorf("goal.graph: cost rollup: %w", err)
		}
		for _, e := range entries {
			resp.Rollup.CostUSD += e.CostUSD
			resp.Rollup.TokensSent += e.TokensSent
			resp.Rollup.TokensRecv += e.TokensRecv
			resp.Rollup.Calls += e.Calls
			resp.Rollup.Errors += e.Errors
		}
	}

	if h.deps.Metrics != nil && len(stepIDs) > 0 {
		verdicts, err := h.readVerdicts(stepIDs)
		if err != nil {
			return nil, err
		}
		resp.Verdicts = verdicts
	}

	return resp, nil
}

func (h *GoalGraphHandler) dbOrNil(get func() *sql.DB) *sql.DB {
	if get == nil {
		return nil
	}
	return get()
}

// readPlans joins plans + plan_phases for the goal. Two bounded queries
// (plans by goal_id, phases by plan_id per plan) — plans per goal are
// small (ring-capped history), so the per-plan phase read stays bounded.
func (h *GoalGraphHandler) readPlans(ctx context.Context, db *sql.DB, goalID string) ([]GoalGraphPlan, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, title, state FROM plans WHERE goal_id = ? ORDER BY created_at ASC`, goalID)
	if err != nil {
		return nil, fmt.Errorf("goal.graph: list plans: %w", err)
	}
	defer rows.Close()
	out := []GoalGraphPlan{}
	for rows.Next() {
		var p GoalGraphPlan
		if err := rows.Scan(&p.ID, &p.Title, &p.State); err != nil {
			return nil, fmt.Errorf("goal.graph: scan plan: %w", err)
		}
		p.Phases = []GoalGraphPhase{}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("goal.graph: plans rows: %w", err)
	}

	for i := range out {
		phRows, err := db.QueryContext(ctx,
			`SELECT name, state FROM plan_phases WHERE plan_id = ? ORDER BY sequence ASC`, out[i].ID)
		if err != nil {
			return nil, fmt.Errorf("goal.graph: list phases for %s: %w", out[i].ID, err)
		}
		for phRows.Next() {
			var name, state string
			if err := phRows.Scan(&name, &state); err != nil {
				phRows.Close()
				return nil, fmt.Errorf("goal.graph: scan phase: %w", err)
			}
			phase := GoalGraphPhase{Name: name, State: state, DependsOn: []string{}}
			if n := len(out[i].Phases); n > 0 {
				// Sequence order = dependency order (see GoalGraphPhase).
				phase.DependsOn = append(phase.DependsOn, out[i].Phases[n-1].Name)
			}
			out[i].Phases = append(out[i].Phases, phase)
		}
		if err := phRows.Err(); err != nil {
			phRows.Close()
			return nil, fmt.Errorf("goal.graph: phases rows: %w", err)
		}
		phRows.Close()
	}
	return out, nil
}

// readTasks joins tasks + task_steps for the goal, deriving the progress
// block from the loaded steps.
func (h *GoalGraphHandler) readTasks(ctx context.Context, db *sql.DB, goalID string) ([]GoalGraphTask, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, state, assigned_agent, goal_id FROM tasks WHERE goal_id = ? ORDER BY created_at ASC`, goalID)
	if err != nil {
		return nil, fmt.Errorf("goal.graph: list tasks: %w", err)
	}
	defer rows.Close()
	out := []GoalGraphTask{}
	for rows.Next() {
		var (
			t      GoalGraphTask
			goalID sql.NullString
		)
		if err := rows.Scan(&t.ID, &t.State, &t.AssignedAgent, &goalID); err != nil {
			return nil, fmt.Errorf("goal.graph: scan task: %w", err)
		}
		t.GoalID = goalID.String
		t.Steps = []GoalGraphStep{}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("goal.graph: tasks rows: %w", err)
	}

	for i := range out {
		steps, err := h.readSteps(ctx, db, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Steps = steps
		out[i].Progress = GoalGraphProgress{Total: len(steps)}
		for _, s := range steps {
			if s.State == "completed" || s.State == "approved" {
				out[i].Progress.Completed++
			}
		}
	}
	return out, nil
}

// readSteps loads one task's steps with the persisted depends_on JSON
// decoded and revision_of inferred (see GoalGraphStep).
func (h *GoalGraphHandler) readSteps(ctx context.Context, db *sql.DB, taskID string) ([]GoalGraphStep, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, state, depends_on FROM task_steps WHERE task_id = ? ORDER BY sequence ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("goal.graph: list steps for %s: %w", taskID, err)
	}
	defer rows.Close()
	out := []GoalGraphStep{}
	for rows.Next() {
		var (
			s         GoalGraphStep
			dependsOn sql.NullString
		)
		if err := rows.Scan(&s.ID, &s.State, &dependsOn); err != nil {
			return nil, fmt.Errorf("goal.graph: scan step: %w", err)
		}
		s.DependsOn = []string{}
		if dependsOn.Valid && dependsOn.String != "" {
			if err := json.Unmarshal([]byte(dependsOn.String), &s.DependsOn); err != nil {
				return nil, fmt.Errorf("goal.graph: step %s depends_on: %w", s.ID, err)
			}
		}
		// revision_of is not a persisted column; CreateRevision's contract
		// is the "-rev-" id shape + the original appended as the LAST
		// dependency (internal/task/step.go CreateRevision /
		// IsRevisionStep).
		if task.IsRevisionStep(s.ID) && len(s.DependsOn) > 0 {
			s.RevisionOf = s.DependsOn[len(s.DependsOn)-1]
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("goal.graph: steps rows: %w", err)
	}
	return out, nil
}

// readVerdicts selects the model_review_verdicts rows for the goal's step
// ids (idx_mrv_step serves the IN list; one placeholder per id, bounded by
// the goal's step count).
func (h *GoalGraphHandler) readVerdicts(stepIDs []string) ([]GoalGraphVerdict, error) {
	db := h.deps.Metrics.DB()
	placeholders := make([]string, len(stepIDs))
	args := make([]any, len(stepIDs))
	for i, id := range stepIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	// #nosec G202 -- joinComma(placeholders) is a "?,?,..." list built one
	// literal "?" per step id; ids bind via args, never inlined into the SQL.
	query := `SELECT step_id, category, judge_model_id, timestamp
		FROM model_review_verdicts
		WHERE step_id IN (` + joinComma(placeholders) + `)
		ORDER BY timestamp ASC`
	rows, err := db.DB.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("goal.graph: list verdicts: %w", err)
	}
	defer rows.Close()
	out := []GoalGraphVerdict{}
	for rows.Next() {
		var v GoalGraphVerdict
		if err := rows.Scan(&v.SubjectID, &v.Verdict, &v.JudgeModelID, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("goal.graph: scan verdict: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("goal.graph: verdict rows: %w", err)
	}
	return out, nil
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}
