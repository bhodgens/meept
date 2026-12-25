package rpc

// project_missions.go — the project-scoped missions index (overwatch-tab
// contract OW-C1, plan tree 20261218-overwatch-tab leaf 01): RPC
// project.missions with params {"project_id": "..."} ("" = all projects)
// returning
//
//	{"project": {...}|null, "missions": [...], "attention": [...]}
//
// with the key names frozen verbatim by master.md OW-C1. Each mission is
// {goal, plans, tasks, rollup, asks, verdicts} reusing the C3 block shapes
// from goal_graph.go (same package: the C3 readers are called directly, no
// serialization copy). verdicts[] is the leaf-07 gap-1 fold-in (additive
// key; see the MissionEntry doc). Join path pinned by OW-C1: plans WHERE
// project_id = ? -> goal ids from plans.goal_id (+ plans.task_id ->
// tasks.goal_id); goals have no project column — never invent one. Goals
// with no project-linked plan surface under the "Unassigned" bucket ONLY
// in the all-scope (project_id == "") call.
//
// LAYERING: same rule as goal_graph.go — internal/rpc may not import
// internal/employee, so the goal halves arrive through the injected
// GetGoal/ListGoalIDs seams the daemon wiring fills. project, plan, task
// and metrics stores are importable directly.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/project"
)

// unassignedBucketName is the frozen OW-C1 attribution for goals that no
// project-linked plan reaches (all-scope call only).
const unassignedBucketName = "Unassigned"

// ProjectMissionsDeps wires the join's sources. Every field is optional
// except PlansDB (the join key lives on plans): a nil source degrades its
// section (null project block / empty goals / zero rollup) rather than
// failing the call.
type ProjectMissionsDeps struct {
	// Projects resolves the project block (the daemon's
	// *project.ProjectManager handle).
	Projects *project.ProjectManager
	// GetGoal resolves a goal id to the frozen C3 goal block, same seam
	// as GoalGraphDeps.GetGoal: (nil, nil) means "no such goal".
	GetGoal func(ctx context.Context, goalID string) (*GoalGraphNode, error)
	// ListGoalIDs enumerates every known goal id (all employees). Only
	// consulted by the all-scope call to grow the Unassigned bucket past
	// the goals that ''-bucket plans reach (goals with no plans at all).
	// nil => bucket derives from ''-project plans only.
	ListGoalIDs func(ctx context.Context) ([]string, error)
	// PlansDB / TasksDB are the store handles for the joins
	// (plan.SQLiteStore.DB() / task.Store.DB()).
	PlansDB func() *sql.DB
	TasksDB func() *sql.DB
	// Metrics supplies the C2 CostByGoal fold.
	Metrics *metrics.Store
}

// ProjectMissionsHandler serves project.missions from the injected sources.
// It holds a GoalGraphHandler built over the same handles to reuse the C3
// plan/task/step readers verbatim (master.md: reuse, do not duplicate
// serialization).
type ProjectMissionsHandler struct {
	deps  ProjectMissionsDeps
	graph *GoalGraphHandler
}

// NewProjectMissionsHandler builds the handler.
func NewProjectMissionsHandler(deps ProjectMissionsDeps) *ProjectMissionsHandler {
	return &ProjectMissionsHandler{
		deps: deps,
		graph: NewGoalGraphHandler(GoalGraphDeps{
			GetGoal: deps.GetGoal,
			PlansDB: deps.PlansDB,
			TasksDB: deps.TasksDB,
			Metrics: deps.Metrics,
		}),
	}
}

// MissionEntry is one OW-C1 missions[] element. The five contract keys are
// goal / plans / tasks / rollup / asks; project_id / project_name are the
// per-mission attribution the all-scope call needs (the frozen
// "Unassigned" bucket rides on project_name). verdicts is the leaf-07
// contract-gap fold-in (master.md addendum, gap 1): the C3 GoalGraphVerdict
// rows for the mission's steps, same builder goal.graph uses — additive
// key, same sanction posture as project_id/project_name.
type MissionEntry struct {
	Goal        *GoalGraphNode     `json:"goal"`
	Plans       []GoalGraphPlan    `json:"plans"`
	Tasks       []GoalGraphTask    `json:"tasks"`
	Rollup      GoalGraphRollup    `json:"rollup"`
	Asks        int                `json:"asks"`
	Verdicts    []GoalGraphVerdict `json:"verdicts"`
	ProjectID   string             `json:"project_id"`
	ProjectName string             `json:"project_name"`
}

// ProjectMissionsResponse is the complete OW-C1 result. Attention is the
// project-scoped OW-C2 item list (leaf 02): the SAME task-store assembly
// behind the asks count (openAttentionItems), so the gate pin
// asks == len(attention items for that goal) holds by construction.
type ProjectMissionsResponse struct {
	Project   *project.Project `json:"project"`
	Missions  []MissionEntry   `json:"missions"`
	Attention []any            `json:"attention"`
}

// RegisterProjectMissionsMethods registers project.missions on server.
// Nil-safe.
func (h *ProjectMissionsHandler) RegisterProjectMissionsMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("project.missions", h.handleProjectMissions)
}

// RegisterProjectMissionsRPC is the daemon-side registration seam
// (mirrors RegisterGoalGraphRPC).
func RegisterProjectMissionsRPC(server *Server, deps ProjectMissionsDeps) {
	if server == nil {
		return
	}
	NewProjectMissionsHandler(deps).RegisterProjectMissionsMethods(server)
}

// handleProjectMissions answers project.missions {"project_id": "..."}
// ("" = all projects + Unassigned bucket).
func (h *ProjectMissionsHandler) handleProjectMissions(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		ProjectID string `json:"project_id"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, fmt.Errorf("project.missions: bad params: %w", err)
		}
	}
	if h == nil || h.deps.GetGoal == nil {
		return nil, fmt.Errorf("project.missions: goal store not configured")
	}
	plansDB := h.dbOrNil(h.deps.PlansDB)
	if plansDB == nil {
		return nil, fmt.Errorf("project.missions: plan store not configured")
	}

	resp := &ProjectMissionsResponse{
		Project:   nil,
		Missions:  []MissionEntry{},
		Attention: []any{},
	}

	// Scoped call: the project block is the registered project verbatim.
	// An unknown id is a clear error, never an empty object. A daemon
	// without the project manager keeps answering (null block).
	if params.ProjectID != "" && h.deps.Projects != nil {
		p, err := h.deps.Projects.Get(ctx, params.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("project.missions: %w", err)
		}
		if p == nil {
			return nil, fmt.Errorf("project.missions: project %q not found", params.ProjectID)
		}
		resp.Project = p
	}

	goalOrder, goalProject, err := h.collectGoals(ctx, plansDB, params.ProjectID)
	if err != nil {
		return nil, err
	}

	if params.ProjectID == "" {
		// Unassigned bucket growth: every goal the store knows that no
		// plan join reached (goals with no plans at all). OW-C1 pins the
		// bucket for the all-scope call only.
		if h.deps.ListGoalIDs != nil {
			all, err := h.deps.ListGoalIDs(ctx)
			if err != nil {
				return nil, fmt.Errorf("project.missions: list goals: %w", err)
			}
			for _, gid := range all {
				if _, seen := goalProject[gid]; !seen {
					goalOrder = append(goalOrder, gid)
					goalProject[gid] = ""
				}
			}
		}
	}

	// Project-name cache so the join stays a bounded number of reads.
	nameCache := map[string]string{}
	if params.ProjectID != "" {
		nameCache[params.ProjectID] = projectNameOf(resp.Project)
	}

	for _, goalID := range goalOrder {
		goal, err := h.deps.GetGoal(ctx, goalID)
		if err != nil {
			return nil, fmt.Errorf("project.missions: %w", err)
		}
		if goal == nil {
			// Dangling plan.goal_id (goal since deleted): skip, never a
			// half-empty mission entry.
			continue
		}
		// #290: the goal's cap rides the mission's rollup (the COST
		// pane's cap line), same single-response spent/cap posture as
		// goal.graph.
		rollupBudgetCap := goal.BudgetCapUSD
		projID := goalProject[goalID]
		projName, ok := nameCache[projID]
		if !ok {
			projName = ""
			if projID != "" && h.deps.Projects != nil {
				if p, err := h.deps.Projects.Get(ctx, projID); err == nil && p != nil {
					projName = p.Name
				}
			}
			nameCache[projID] = projName
		}
		if projID == "" {
			projName = unassignedBucketName
		}

		entry := MissionEntry{
			Goal:        goal,
			Plans:       []GoalGraphPlan{},
			Tasks:       []GoalGraphTask{},
			Verdicts:    []GoalGraphVerdict{},
			Asks:        0,
			ProjectID:   projID,
			ProjectName: projName,
		}
		// #290: the goal's cap rides the mission's rollup (the COST
		// pane's cap line), same single-response spent/cap posture as
		// goal.graph.
		entry.Rollup.BudgetCapUSD = rollupBudgetCap
		plans, err := h.graph.readPlans(ctx, plansDB, goalID)
		if err != nil {
			return nil, err
		}
		entry.Plans = plans
		if tasksDB := h.dbOrNil(h.deps.TasksDB); tasksDB != nil {
			tasks, err := h.graph.readTasks(ctx, tasksDB, goalID)
			if err != nil {
				return nil, err
			}
			entry.Tasks = tasks
			// Leaf-07 gap-1 fold-in: the C3 verdict rows for this
			// mission's steps, same reader goal.graph uses (the
			// graph handler was built over the same deps, so the
			// Metrics seam is shared — nil Metrics just skips).
			if h.deps.Metrics != nil {
				var stepIDs []string
				for _, t := range tasks {
					for _, s := range t.Steps {
						stepIDs = append(stepIDs, s.ID)
					}
				}
				if len(stepIDs) > 0 {
					verdicts, err := h.graph.readVerdicts(stepIDs)
					if err != nil {
						return nil, err
					}
					entry.Verdicts = verdicts
				}
			}
			// Leaf-02 wiring: the asks count AND the result.attention
			// items come from the SAME assembly (openAttentionItems,
			// the one count path) — asks == len(attention items for
			// this goal) by construction, and the frozen gate key
			// plan_id rides the mission's first plan (the join's
			// created_at order). The live gate/budget sources are
			// NOT task-store rows: attention.list folds them in for
			// the feed, project.missions keeps the task-store half
			// so the asks pin holds.
			planID := ""
			if len(entry.Plans) > 0 {
				planID = entry.Plans[0].ID
			}
			attnItems, err := openAttentionItems(ctx, tasksDB, goalID, projID, planID)
			if err != nil {
				return nil, err
			}
			entry.Asks = len(attnItems)
			for i := range attnItems {
				resp.Attention = append(resp.Attention, attnItems[i])
			}
		}
		// C2 rollup fold, same rename posture as goal.graph
		// (tokens_received -> tokens_recv). Issue #291: the CostByGoal
		// entries are ALREADY per-task, so the breakdown maps build
		// without a second query — per_task is the entry set verbatim
		// (the task-less entry keyed "" is the goal's own rows and
		// stays out), per_plan regroups each task's cost through
		// plans.task_id (the OW-C1 join's own association).
		if h.deps.Metrics != nil {
			entries, err := h.deps.Metrics.CostByGoal(goalID, time.Time{})
			if err != nil {
				return nil, fmt.Errorf("project.missions: cost rollup: %w", err)
			}
			for _, e := range entries {
				entry.Rollup.CostUSD += e.CostUSD
				entry.Rollup.TokensSent += e.TokensSent
				entry.Rollup.TokensRecv += e.TokensRecv
				entry.Rollup.Calls += e.Calls
				entry.Rollup.Errors += e.Errors
				if e.TaskID == "" {
					continue
				}
				if entry.Rollup.PerTask == nil {
					entry.Rollup.PerTask = map[string]float64{}
				}
				entry.Rollup.PerTask[e.TaskID] += e.CostUSD
			}
			// per_plan: plan attribution rides the task rows read above
			// (entry.Tasks[].goal_id == goalID). The join is plans.task_id
			// -> task id; a task under no plan stays out of per_plan.
			if len(entry.Rollup.PerTask) > 0 && plansDB != nil {
				planByTask, err := readPlanByTask(ctx, plansDB, goalID)
				if err != nil {
					return nil, err
				}
				for taskID, cost := range entry.Rollup.PerTask {
					if planID, ok := planByTask[taskID]; ok {
						if entry.Rollup.PerPlan == nil {
							entry.Rollup.PerPlan = map[string]float64{}
						}
						entry.Rollup.PerPlan[planID] += cost
					}
				}
			}
		}
		resp.Missions = append(resp.Missions, entry)
	}

	return resp, nil
}

// collectGoals runs the OW-C1 join: plans filtered by project_id (scoped)
// or all rows (all-scope), collecting goal ids from plans.goal_id plus
// plans.task_id -> tasks.goal_id. Returns the goal ids in first-seen
// order and the owning project_id per goal (” = Unassigned bucket in the
// all-scope call; a goal reached by both a linked and an unlinked plan
// keeps the linked attribution).
func (h *ProjectMissionsHandler) collectGoals(ctx context.Context, plansDB *sql.DB, projectID string) ([]string, map[string]string, error) {
	query := `SELECT goal_id, task_id, project_id FROM plans`
	args := []any{}
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY created_at ASC, id ASC`
	rows, err := plansDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("project.missions: list plans: %w", err)
	}
	defer rows.Close()

	goalOrder := []string{}
	goalProject := map[string]string{}
	type taskLink struct {
		taskID string
		projID string
	}
	var links []taskLink
	add := func(goalID, projID string) {
		if goalID == "" {
			return
		}
		if prev, seen := goalProject[goalID]; !seen {
			goalOrder = append(goalOrder, goalID)
			goalProject[goalID] = projID
		} else if prev == "" && projID != "" {
			// Linked attribution wins over the '' bucket.
			goalProject[goalID] = projID
		}
	}
	for rows.Next() {
		var (
			goalID, planTaskID, planProjID sql.NullString
		)
		if err := rows.Scan(&goalID, &planTaskID, &planProjID); err != nil {
			return nil, nil, fmt.Errorf("project.missions: scan plan join: %w", err)
		}
		add(goalID.String, planProjID.String)
		if planTaskID.String != "" {
			links = append(links, taskLink{taskID: planTaskID.String, projID: planProjID.String})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("project.missions: plan join rows: %w", err)
	}
	rows.Close()

	// plans.task_id -> tasks.goal_id leg (OW-C1 pinned join). Bounded by
	// the plan count of one project; one placeholder per id. The goal a
	// linked plan's task points at keeps that plan's project attribution.
	if len(links) > 0 && h.dbOrNil(h.deps.TasksDB) != nil {
		tasksDB := h.dbOrNil(h.deps.TasksDB)
		placeholders := make([]string, len(links))
		args := make([]any, len(links))
		for i, l := range links {
			placeholders[i] = "?"
			args[i] = l.taskID
		}
		// #nosec G202 -- joinComma(placeholders) is a "?,?,..." list built one
		// literal "?" per link; task ids bind via args, never inlined.
		trows, err := tasksDB.QueryContext(ctx,
			`SELECT id, goal_id FROM tasks WHERE id IN (`+joinComma(placeholders)+`)`, args...)
		if err != nil {
			return nil, nil, fmt.Errorf("project.missions: task goal link: %w", err)
		}
		defer trows.Close()
		projByTask := map[string]string{}
		for _, l := range links {
			if _, ok := projByTask[l.taskID]; !ok {
				projByTask[l.taskID] = l.projID
			}
		}
		for trows.Next() {
			var (
				taskID string
				goalID sql.NullString
			)
			if err := trows.Scan(&taskID, &goalID); err != nil {
				return nil, nil, fmt.Errorf("project.missions: scan task goal link: %w", err)
			}
			add(goalID.String, projByTask[taskID])
		}
		if err := trows.Err(); err != nil {
			return nil, nil, fmt.Errorf("project.missions: task link rows: %w", err)
		}
	}
	return goalOrder, goalProject, nil
}

func (h *ProjectMissionsHandler) dbOrNil(get func() *sql.DB) *sql.DB {
	if get == nil {
		return nil
	}
	return get()
}

// readPlanByTask returns the plan ids a goal's tasks belong to: the
// issue-#291 per-plan cost association (plans.task_id -> task id). Task
// ids with no owning plan are absent; the map is bounded by the goal's
// plan count. Multiple plans over one task keep the FIRST by the same
// created_at order the OW-C1 join uses (deterministic).
func readPlanByTask(ctx context.Context, plansDB *sql.DB, goalID string) (map[string]string, error) {
	rows, err := plansDB.QueryContext(ctx,
		`SELECT task_id, id FROM plans WHERE goal_id = ? AND task_id IS NOT NULL AND task_id <> ''
		 ORDER BY created_at ASC, id ASC`, goalID)
	if err != nil {
		return nil, fmt.Errorf("project.missions: plan-task map: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var taskID, planID string
		if err := rows.Scan(&taskID, &planID); err != nil {
			return nil, fmt.Errorf("project.missions: scan plan-task map: %w", err)
		}
		if _, seen := out[taskID]; !seen {
			out[taskID] = planID
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("project.missions: plan-task map rows: %w", err)
	}
	return out, nil
}

func projectNameOf(p *project.Project) string {
	if p == nil {
		return ""
	}
	return p.Name
}
