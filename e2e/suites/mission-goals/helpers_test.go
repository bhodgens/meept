//go:build e2e && mission_goals_pending

// Shared helpers for the T-G2 gate suite (mission-control-foundation C3:
// goal.pause / goal.resume / goal.cancel control RPC + goal.graph join
// endpoint).
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon
// (harness.Start + harness.DialRPC), the same pattern as the goals-plans and
// goal-completion suites. Seeding uses ONLY existing surface:
// agents.create / agents.goals.create RPC for the goal half, and direct
// SQL against the sandbox daemon's plans.db / tasks.db / metrics.db for the
// plan/task/step/verdict/call rows the graph join must find (inserting
// after boot, so every table exists with its migrated column set). The
// suite is RED until leaves 04/05 register the C3 handlers: every pinned
// call lands as JSON-RPC "method not found: goal.*".
package mission_goals

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// rpcCreateEmployee registers a fixture employee through agents.create so
// the goal store's employee_id FK resolves to a real bot_definitions row
// (mirrors e2e/suites/goals-plans).
func rpcCreateEmployee(t *testing.T, s *harness.Stack, employee string) {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.create", map[string]any{
		"id":      employee,
		"name":    employee,
		"prompt":  "You are " + employee + ", an e2e mission-control gate probe.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       employee,
			"role":          employee,
			"charter":       "Answer calls briefly.",
			"autonomy_tier": "tier_1_reactive",
			"escalates_to":  []string{"user"},
			"constraints": map[string]any{
				"tools_allowed": []string{},
				"risk_ceiling":  "medium",
			},
			"amendment_policy": map[string]any{
				"self_propose_allowed": false,
				"requires_approval":    true,
				"frozen_fields":        []string{},
			},
			"version":     1,
			"authored_by": "user",
		},
	})
	if got, _ := created["id"].(string); got != employee {
		t.Fatalf("agents.create id = %v, want %s", created["id"], employee)
	}
}

// createGoal seeds one active goal via the existing agents.goals.create RPC
// and returns its id. mandate is the goal's stable objective (C3 graph
// "objective" field maps from it — internal/employee/goal.go: "Mandate is
// the stable objective in plain prose").
func createGoal(t *testing.T, s *harness.Stack, employeeID, title, mandate string, maxRounds int) string {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.goals.create", map[string]any{
		"employee_id": employeeID,
		"title":       title,
		"mandate":     mandate,
		"source":      "user",
		"max_rounds":  maxRounds,
	})
	goal, _ := created["goal"].(map[string]any)
	if goal == nil {
		t.Fatalf("agents.goals.create returned no goal object: %v", created)
	}
	id, _ := goal["id"].(string)
	if id == "" {
		t.Fatalf("agents.goals.create goal has no id: %v", created)
	}
	return id
}

// goalStateRaw reads a goal's persisted state string directly from the
// sandbox goal store (employees/goals.db — the row the daemon writes with
// GoalState.String()). Used for post-error "state unchanged" pins so the
// read is independent of any goal.* endpoint under test.
func goalStateRaw(t *testing.T, s *harness.Stack, goalID string) string {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "employees", "goals.db"))
	var state string
	err := db.QueryRow(`SELECT state FROM employee_goals WHERE id = ?`, goalID).Scan(&state)
	if err != nil {
		t.Fatalf("mission-goals: read goal %s state from goals.db: %v", goalID, err)
	}
	return state
}

// setGoalState force-writes a goal's persisted state string (seed helper
// for terminal/blocked fixtures the current RPC surface cannot produce on
// demand). Values are the GoalState enum strings verbatim.
func setGoalState(t *testing.T, s *harness.Stack, goalID, state string) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "employees", "goals.db"))
	res, err := db.Exec(`UPDATE employee_goals SET state = ? WHERE id = ?`, state, goalID)
	if err != nil {
		t.Fatalf("mission-goals: force-set goal %s state=%s: %v", goalID, state, err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("mission-goals: force-set goal %s affected %d rows, want 1", goalID, n)
	}
}

// openSandboxDB opens one of the scratch daemon's SQLite files read-write
// with a busy timeout, so inserts serialize against the daemon's own WAL
// writers.
func openSandboxDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("mission-goals: open %s: %v", path, err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Ping(); err != nil {
		t.Fatalf("mission-goals: ping %s: %v", path, err)
	}
	return db
}

// ---------------------------------------------------------------------------
// Graph fixture seeding (direct SQL, post-boot so migrated schemas exist)
// ---------------------------------------------------------------------------

// seedPlan inserts one plan row linked to the goal plus its phases.
// phases: (name, state) pairs; plan state is a plan-enum string.
func seedPlan(t *testing.T, s *harness.Stack, planID, goalID, title, state string, phases [][2]string) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "plans.db"))
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(
		`INSERT INTO plans (id, title, description, file_path, state, goal_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		planID, title, "mission-goals gate fixture", "/tmp/"+planID+".md", state, goalID, now, now,
	); err != nil {
		t.Fatalf("mission-goals: seed plan %s: %v", planID, err)
	}
	for i, ph := range phases {
		phID := fmt.Sprintf("%s-phase-%d", planID, i)
		if _, err := db.Exec(
			`INSERT INTO plan_phases (id, plan_id, name, sequence, total_steps, completed_steps, failed_steps, state)
			 VALUES (?, ?, ?, ?, 0, 0, 0, ?)`,
			phID, planID, ph[0], i, ph[1],
		); err != nil {
			t.Fatalf("mission-goals: seed phase %s: %v", phID, err)
		}
	}
}

// seedTask inserts one task row linked to the goal, plus steps. steps:
// (id, state) pairs; a non-nil dependsOn for a step indexes into the same
// slice (materialised to real step ids before insert).
func seedTask(t *testing.T, s *harness.Stack, taskID, goalID, assignedAgent, state string,
	steps [][2]string, dependsOn [][]int) {
	t.Helper()
	db := openSandboxDB(t, s.TasksDBPath())
	now := time.Now().UTC().Format(time.RFC3339)
	// Keep the task's job counters consistent with the seeded steps so the
	// progress block matches whichever derivation leaf 05 uses (column vs.
	// step scan).
	completed := 0
	for _, st := range steps {
		if st[1] == "completed" || st[1] == "approved" {
			completed++
		}
	}
	if _, err := db.Exec(
		`INSERT INTO tasks (id, name, description, state, assigned_agent, goal_id, total_jobs, completed_jobs, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, taskID, "mission-goals gate fixture", state, assignedAgent, goalID, len(steps), completed, now, now,
	); err != nil {
		t.Fatalf("mission-goals: seed task %s: %v", taskID, err)
	}
	for i := range steps {
		var depsJSON any
		if i < len(dependsOn) && len(dependsOn[i]) > 0 {
			ids := make([]string, 0, len(dependsOn[i]))
			for _, j := range dependsOn[i] {
				if j < 0 || j >= len(steps) {
					t.Fatalf("mission-goals: step dep index %d out of range", j)
				}
				ids = append(ids, steps[j][0])
			}
			raw, err := json.Marshal(ids)
			if err != nil {
				t.Fatalf("mission-goals: marshal depends_on: %v", err)
			}
			depsJSON = string(raw)
		}
		if _, err := db.Exec(
			`INSERT INTO task_steps (id, task_id, description, depends_on, state, sequence, revision_count, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			steps[i][0], taskID, "step "+steps[i][0], depsJSON, steps[i][1], i, now, now,
		); err != nil {
			t.Fatalf("mission-goals: seed step %s: %v", steps[i][0], err)
		}
	}
}

// seedLLMCalls inserts llm_calls rows attributed to the goal/task pair with
// deterministic cost/token/error counts (C1 columns, present in the store
// schema today), giving goal.graph a known rollup ground truth.
func seedLLMCalls(t *testing.T, s *harness.Stack, goalID, taskID string, rows []gateCallRow) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "metrics.db"))
	for i, r := range rows {
		span := fmt.Sprintf("mcf-gate-span-%d", i)
		if _, err := db.Exec(
			`INSERT INTO llm_calls (provider, model_id, tokens_sent, tokens_received, error, span_id, cost_usd, task_id, goal_id)
			 VALUES ('gate', 'mcf-gate-model', ?, ?, ?, ?, ?, ?, ?)`,
			r.TokensSent, r.TokensRecv, r.Error, span, r.CostUSD, taskID, goalID,
		); err != nil {
			t.Fatalf("mission-goals: seed llm_call %s: %v", span, err)
		}
	}
}

// gateCallRow is one seeded llm_calls fixture row.
type gateCallRow struct {
	TokensSent int64
	TokensRecv int64
	Error      int
	CostUSD    float64
}

// seedVerdict inserts one model_review_verdicts row graded on a step
// (goal.graph verdicts[] must surface it keyed by the step id).
func seedVerdict(t *testing.T, s *harness.Stack, stepID, judgeModel, category string) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "metrics.db"))
	if _, err := db.Exec(
		`INSERT INTO model_review_verdicts (step_id, category, judge_model_id, scope)
		 VALUES (?, ?, ?, 'gate')`,
		stepID, category, judgeModel,
	); err != nil {
		t.Fatalf("mission-goals: seed verdict for step %s: %v", stepID, err)
	}
}

// ---------------------------------------------------------------------------
// C3 JSON shape assertions
// ---------------------------------------------------------------------------

// requireKeys fails unless m has every named key (top-level C3 objects are
// frozen: "result keys exactly", so the impl may ADD to nested payloads but
// must not omit or rename these).
func requireKeys(t *testing.T, m map[string]any, where string, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			t.Errorf("%s: missing required C3 key %q (keys present: %v)", where, k, mapKeys(m))
		}
	}
}

func mapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// asObject unwraps a JSON value expected to be an object.
func asObject(t *testing.T, v any, where string) map[string]any {
	t.Helper()
	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s: want JSON object, got %T (%v)", where, v, v)
	}
	return obj
}

// asArray unwraps a JSON value expected to be an array (C3: empty arrays,
// never null, for missing children).
func asArray(t *testing.T, v any, where string) []any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("%s: want JSON array (C3 pins arrays, never null), got %T (%v)", where, v, v)
	}
	return arr
}

// asNumber unwraps a JSON value expected to be a number.
func asNumber(t *testing.T, v any, where string) float64 {
	t.Helper()
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("%s: want JSON number, got %T (%v)", where, v, v)
	}
	return n
}

// asString unwraps a JSON value expected to be a string.
func asString(t *testing.T, v any, where string) string {
	t.Helper()
	str, ok := v.(string)
	if !ok {
		t.Fatalf("%s: want JSON string, got %T (%v)", where, v, v)
	}
	return str
}
