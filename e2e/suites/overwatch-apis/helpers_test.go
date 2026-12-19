//go:build e2e

// Shared helpers for the T-G1 overwatch gate suite (overwatch-tab
// contracts OW-C1 project.missions / OW-C2 attention.list; impl leaves
// 01/02). Seeding copies the mission-goals gate-suite idioms: existing
// RPC surfaces (agents.create / agents.goals.create / project.register)
// plus direct SQL into the sandbox plans.db / tasks.db / metrics.db after
// boot, so every table exists with its migrated column set.
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon
// (harness.Start + harness.DialRPC). RED until leaves 01/02 register the
// handlers: every pinned call lands as JSON-RPC -32601
// "method not found: project.missions" / "method not found: attention.list".
package overwatch_apis

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// rpcCreateEmployee registers a fixture employee through agents.create so
// the goal store's employee_id FK resolves to a real bot_definitions row
// (mission-goals idiom).
func rpcCreateEmployee(t *testing.T, s *harness.Stack, employee string) {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.create", map[string]any{
		"id":      employee,
		"name":    employee,
		"prompt":  "You are " + employee + ", an e2e overwatch gate probe.",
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

// createGoal seeds one active goal via agents.goals.create and returns its id.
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

// registerProject registers a local project through the existing
// project.register RPC (mode "local", status "active" come from the
// manager — internal/project/manager.go RegisterLocal). Each project needs
// its own directory: RegisterLocal dedupes by path, so two names on one
// path collapse to a single row. Returns the registered project id.
func registerProject(t *testing.T, s *harness.Stack, projectID, name, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("overwatch-apis: mkdir project dir %s: %v", dir, err)
	}
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("project.register", map[string]any{
		"id":         projectID,
		"name":       name,
		"local_path": dir,
	})
	if got, _ := created["id"].(string); got != projectID {
		t.Fatalf("project.register id = %v, want %s", created["id"], projectID)
	}
	return projectID
}

// openSandboxDB opens one of the scratch daemon's SQLite files read-write
// with a busy timeout, so inserts serialize against the daemon's WAL writers.
func openSandboxDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("overwatch-apis: open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Ping(); err != nil {
		t.Fatalf("overwatch-apis: ping %s: %v", path, err)
	}
	return db
}

// ---------------------------------------------------------------------------
// Join-input seeding (direct SQL, post-boot so migrated schemas exist)
// ---------------------------------------------------------------------------

// seedPlan inserts one plan row linked to the goal — and, for the OW-C1
// join, to a project via plans.project_id (” = unlinked, the value the
// store normalizes NULLs to, internal/plan/store_sqlite.go:164-171) —
// plus its phases.
func seedPlan(t *testing.T, s *harness.Stack, planID, goalID, projectID, taskID, title, state string, phases [][2]string) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "plans.db"))
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(
		`INSERT INTO plans (id, title, description, file_path, project_id, state, task_id, goal_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		planID, title, "overwatch gate fixture", "/tmp/"+planID+".md", projectID, state, taskID, goalID, now, now,
	); err != nil {
		t.Fatalf("overwatch-apis: seed plan %s: %v", planID, err)
	}
	for i, ph := range phases {
		phID := fmt.Sprintf("%s-phase-%d", planID, i)
		if _, err := db.Exec(
			`INSERT INTO plan_phases (id, plan_id, name, sequence, total_steps, completed_steps, failed_steps, state)
			 VALUES (?, ?, ?, ?, 0, 0, 0, ?)`,
			phID, planID, ph[0], i, ph[1],
		); err != nil {
			t.Fatalf("overwatch-apis: seed phase %s: %v", phID, err)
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
	completed := 0
	for _, st := range steps {
		if st[1] == "completed" || st[1] == "approved" {
			completed++
		}
	}
	if _, err := db.Exec(
		`INSERT INTO tasks (id, name, description, state, assigned_agent, goal_id, total_jobs, completed_jobs, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, taskID, "overwatch gate fixture", state, assignedAgent, goalID, len(steps), completed, now, now,
	); err != nil {
		t.Fatalf("overwatch-apis: seed task %s: %v", taskID, err)
	}
	for i := range steps {
		var depsJSON any
		if i < len(dependsOn) && len(dependsOn[i]) > 0 {
			ids := make([]string, 0, len(dependsOn[i]))
			for _, j := range dependsOn[i] {
				if j < 0 || j >= len(steps) {
					t.Fatalf("overwatch-apis: step dep index %d out of range", j)
				}
				ids = append(ids, steps[j][0])
			}
			raw, err := json.Marshal(ids)
			if err != nil {
				t.Fatalf("overwatch-apis: marshal depends_on: %v", err)
			}
			depsJSON = string(raw)
		}
		if _, err := db.Exec(
			`INSERT INTO task_steps (id, task_id, description, depends_on, state, sequence, revision_count, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			steps[i][0], taskID, "step "+steps[i][0], depsJSON, steps[i][1], i, now, now,
		); err != nil {
			t.Fatalf("overwatch-apis: seed step %s: %v", steps[i][0], err)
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

// seedLLMCalls inserts llm_calls rows attributed to the goal/task pair with
// deterministic cost/token/error counts, giving project.missions rollup[]
// (the C2 fold over the same table the goal-cost-rollup suite pins) known
// ground truth.
func seedLLMCalls(t *testing.T, s *harness.Stack, goalID, taskID string, rows []gateCallRow) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "metrics.db"))
	for i, r := range rows {
		span := fmt.Sprintf("ovw-gate-span-%s-%d", goalID, i)
		if _, err := db.Exec(
			`INSERT INTO llm_calls (provider, model_id, tokens_sent, tokens_received, error, span_id, cost_usd, task_id, goal_id)
			 VALUES ('gate', 'ovw-gate-model', ?, ?, ?, ?, ?, ?, ?)`,
			r.TokensSent, r.TokensRecv, r.Error, span, r.CostUSD, taskID, goalID,
		); err != nil {
			t.Fatalf("overwatch-apis: seed llm_call %s: %v", span, err)
		}
	}
}

// seedVerdict inserts one model_review_verdicts row graded on a step
// (leaf-07 gap-1 fold-in pin; goal-cost-rollup helper idiom). The rows are
// append-only and never retention-pruned (VR-RET-1), so a direct insert is
// stable within the test run.
func seedVerdict(t *testing.T, s *harness.Stack, stepID, judgeModel, category string) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "metrics.db"))
	if _, err := db.Exec(
		`INSERT INTO model_review_verdicts (step_id, category, judge_model_id, scope)
		 VALUES (?, ?, ?, 'overwatch')`,
		stepID, category, judgeModel,
	); err != nil {
		t.Fatalf("overwatch-apis: seed verdict for step %s: %v", stepID, err)
	}
}

// ---------------------------------------------------------------------------
// RED evidence + C3/OW-C2 JSON shape assertions
// ---------------------------------------------------------------------------

// requireMethodNotRegistered fails the test with the explicit gate-RED
// message when resp carries the JSON-RPC -32601 / "method not found"
// envelope (internal/rpc/server.go:529-535), proving the endpoint is
// missing rather than broken. Any other error envelope falls through to a
// plain RPC-error failure; a successful call returns the raw response for
// the caller's shape assertions.
func requireMethodNotRegistered(t *testing.T, resp map[string]any, method, leaf string) {
	t.Helper()
	e, hasErr := resp["error"]
	if !hasErr || e == nil {
		return
	}
	errObj, isObj := e.(map[string]any)
	if !isObj {
		t.Fatalf("%s: unexpected RPC error envelope: %v", method, e)
	}
	code, _ := errObj["code"].(float64)
	msg, _ := errObj["message"].(string)
	if code == -32601 || strings.Contains(msg, "method not found") {
		t.Fatalf("%s: handler NOT REGISTERED yet (%s gate RED): code=%v message=%q",
			method, leaf, errObj["code"], msg)
	}
	t.Fatalf("%s: RPC error: %v", method, e)
}

// requireKeys fails unless m has every named key (contract keys are
// frozen: the impl may ADD to nested payloads but must not omit these).
func requireKeys(t *testing.T, m map[string]any, where string, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			t.Errorf("%s: missing required key %q (keys present: %v)", where, k, mapKeys(m))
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

// unexpectedKeys lists keys of m outside the allowed set.
func unexpectedKeys(m map[string]any, allowed ...string) []string {
	allow := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		allow[k] = true
	}
	var extra []string
	for k := range m {
		if !allow[k] {
			extra = append(extra, k)
		}
	}
	return extra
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

// asArray unwraps a JSON value expected to be an array (contracts pin
// arrays, never null, for missing children).
func asArray(t *testing.T, v any, where string) []any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("%s: want JSON array (contracts pin arrays, never null), got %T (%v)", where, v, v)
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

// findByID returns the element of arr whose "id" equals id.
func findByID(t *testing.T, arr []any, id, where string) map[string]any {
	t.Helper()
	for _, e := range arr {
		obj, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if got, _ := obj["id"].(string); got == id {
			return obj
		}
	}
	t.Fatalf("%s: no element with id %q in %v", where, id, idsOf(arr))
	return nil
}

// findMissionByGoal returns the missions[] entry whose goal.id equals goalID.
func findMissionByGoal(t *testing.T, missions []any, goalID, where string) map[string]any {
	t.Helper()
	for _, e := range missions {
		obj, ok := e.(map[string]any)
		if !ok {
			continue
		}
		goal, ok := obj["goal"].(map[string]any)
		if !ok {
			continue
		}
		if got, _ := goal["id"].(string); got == goalID {
			return obj
		}
	}
	t.Fatalf("%s: no mission with goal.id %q (goals present: %v)", where, goalID, goalIDsOf(missions))
	return nil
}

// hasMissionForGoal reports whether missions[] contains a goal.id entry
// (non-fatiguing variant of findMissionByGoal for absence pins).
func hasMissionForGoal(missions []any, goalID string) bool {
	for _, e := range missions {
		obj, ok := e.(map[string]any)
		if !ok {
			continue
		}
		goal, ok := obj["goal"].(map[string]any)
		if !ok {
			continue
		}
		if got, _ := goal["id"].(string); got == goalID {
			return true
		}
	}
	return false
}

func idsOf(arr []any) []string {
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if obj, ok := e.(map[string]any); ok {
			if id, _ := obj["id"].(string); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

func goalIDsOf(missions []any) []string {
	out := make([]string, 0, len(missions))
	for _, e := range missions {
		if obj, ok := e.(map[string]any); ok {
			if goal, ok := obj["goal"].(map[string]any); ok {
				if id, _ := goal["id"].(string); id != "" {
					out = append(out, id)
				}
			}
		}
	}
	return out
}

// findItemByID returns the attention[] element whose "id" equals id,
// failing with the ids actually present.
func findItemByID(t *testing.T, items []any, id, where string) map[string]any {
	t.Helper()
	for _, e := range items {
		obj, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if got, _ := obj["id"].(string); got == id {
			return obj
		}
	}
	t.Fatalf("%s: no item with id %q (ids present: %v)", where, id, idsOf(items))
	return nil
}

// ---------------------------------------------------------------------------
// Misc small utilities
// ---------------------------------------------------------------------------

// projectDirIn returns a fresh sibling project directory under the
// sandbox work root (RegisterLocal dedupes by path, so a second project
// needs a second directory).
func projectDirIn(s *harness.Stack, name string) string {
	return filepath.Join(s.Work, "projects", name)
}

// httpGet performs one GET against the scratch daemon's HTTPS base with an
// insecure client (same transport as the harness's httpInsecureClient /
// the http-stream suite's; the sandbox runs with require_auth=false and a
// self-signed cert). It returns the raw response; the caller asserts
// status/body so an unregistered mirror route fails as an assertion, not
// a transport error.
func httpGet(t *testing.T, s *harness.Stack, path string) *http.Response {
	t.Helper()
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
	resp, err := client.Get(s.HTTPBaseURL() + path) //nolint:noctx // bounded test call
	if err != nil {
		t.Fatalf("http GET %s: %v", path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}

func itoa(i int) string { return strconv.Itoa(i) }
