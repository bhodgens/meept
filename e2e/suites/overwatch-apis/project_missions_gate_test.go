//go:build e2e && overwatch_apis_pending

// TestProjectMissions_* are the T-G1 gate pins for overwatch-tab contract
// OW-C1 (plans/20261218-overwatch-tab/master.md): RPC project.missions
// params {"project_id": "..."} ("" = all projects) returning
// project / missions[].{goal,plans,tasks,rollup,asks} / attention, joined
// via plans.project_id -> plans.goal_id (+ plans.task_id / tasks.goal_id)
// -> goal blocks. Foundation leaf 01 implements it.
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon. Fixture
// rows seeded through existing surfaces only: project.register /
// agents.create / agents.goals.create RPC + direct SQL into the sandbox
// plans.db / tasks.db / metrics.db (mission-goals gate idiom).
//
// RED: project.missions is not registered, so every pinned call answers
// JSON-RPC -32601 "method not found: project.missions".
package overwatch_apis

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

const costTol = 1e-9

// TestProjectMissions_ScopeAndJoin (gate T1, matrix F1) pins the OW-C1
// result shape and the project-scoped join:
//
//	Given two registered projects (alpha/beta), one goal per project
//	      linked through a plan carrying plans.project_id, one task per
//	      goal, and seeded llm_calls rows attributed to each goal;
//	When  project.missions {"project_id": <alpha>};
//	Then  result keys are exactly project/missions/attention; the project
//	      block is the registered project (id, name, mode "local", status
//	      "active"); missions[] contains alpha's goal and NOT beta's;
//	      each mission carries goal/plans/tasks/rollup/asks; the plan and
//	      task blocks reuse the C3 field names; rollup{cost_usd,
//	      tokens_sent, tokens_recv, calls, errors} matches alpha's seeded
//	      ground truth (beta's rows excluded); asks is a number equal to
//	      the count of result.attention items scoped to that goal.
func TestProjectMissions_ScopeAndJoin(t *testing.T) {
	s := harness.Start(t)
	const (
		empID = "ovw-emp-scope"
		projA = "ovw-proj-alpha"
		projB = "ovw-proj-beta"
		planA = "ovw-plan-alpha"
		planB = "ovw-plan-beta"
		taskA = "ovw-task-alpha"
		taskB = "ovw-task-beta"
		stepA = "ovw-step-alpha-a"
	)

	rpcCreateEmployee(t, s, empID)
	registerProject(t, s, projA, "alpha", s.ProjectDir)
	registerProject(t, s, projB, "beta", projectDirIn(s, "beta"))

	client := harness.DialRPC(t, s.SocketPath)

	// Goals through the existing RPC; ids are store-generated, so the
	// pins below reference the returned ids directly.
	goalAID := createGoal(t, s, empID, "alpha mission", "alpha mandate", 5)
	goalBID := createGoal(t, s, empID, "beta mission", "beta mandate", 5)

	// Join inputs: plans carry project_id (OW-C1 join key), tasks link to
	// goals, llm_calls give the rollup ground truth.
	seedPlan(t, s, planA, goalAID, projA, taskA, "alpha plan", "executing", [][2]string{{"01", "in_progress"}})
	seedPlan(t, s, planB, goalBID, projB, taskB, "beta plan", "executing", [][2]string{{"01", "in_progress"}})
	seedTask(t, s, taskA, goalAID, "coder", "executing", [][2]string{{stepA, "approved"}}, nil)
	seedTask(t, s, taskB, goalBID, "coder", "executing",
		[][2]string{{"ovw-step-beta-a", "approved"}}, nil)
	// alpha ground truth: 2 calls, 1 error, 45500 sent, 9250 recv, 1.50 USD.
	seedLLMCalls(t, s, goalAID, taskA, []gateCallRow{
		{TokensSent: 45000, TokensRecv: 9000, Error: 0, CostUSD: 1.25},
		{TokensSent: 500, TokensRecv: 250, Error: 1, CostUSD: 0.25},
	})
	// beta rows must NOT leak into alpha's rollup.
	seedLLMCalls(t, s, goalBID, taskB, []gateCallRow{
		{TokensSent: 700, TokensRecv: 70, Error: 0, CostUSD: 7.0},
	})

	resp := client.Call("project.missions", map[string]any{"project_id": projA})
	requireMethodNotRegistered(t, resp, "project.missions", "leaf 01")

	result := asObject(t, resp["result"], "project.missions result")

	// -- top-level keys (OW-C1: project, missions, attention) ------------
	requireKeys(t, result, "project.missions result", "project", "missions", "attention")

	// -- project block: project.Project verbatim --------------------------
	proj := asObject(t, result["project"], "result.project")
	requireKeys(t, proj, "result.project", "id", "name", "mode", "status")
	if id, _ := proj["id"].(string); id != projA {
		t.Errorf("result.project.id = %v, want %s", proj["id"], projA)
	}
	if name, _ := proj["name"].(string); name != "alpha" {
		t.Errorf("result.project.name = %v, want alpha", proj["name"])
	}
	if mode, _ := proj["mode"].(string); mode != "local" {
		t.Errorf("result.project.mode = %v, want %q (project.RegisterLocal)", proj["mode"], "local")
	}
	if status, _ := proj["status"].(string); status != "active" {
		t.Errorf("result.project.status = %v, want %q", proj["status"], "active")
	}

	// -- missions[] scoped to alpha; beta excluded ------------------------
	missions := asArray(t, result["missions"], "result.missions")
	mission := findMissionByGoal(t, missions, goalAID, "result.missions")
	if hasMissionForGoal(missions, goalBID) {
		t.Errorf("result.missions contains beta goal %s in the alpha-scoped call (OW-C1: only that project's missions)", goalBID)
	}

	// -- mission entry keys -----------------------------------------------
	requireKeys(t, mission, "result.missions[]", "goal", "plans", "tasks", "rollup", "asks")

	goalBlock := asObject(t, mission["goal"], "mission.goal")
	requireKeys(t, goalBlock, "mission.goal", "id", "employee_id", "state", "objective")
	if id, _ := goalBlock["id"].(string); id != goalAID {
		t.Errorf("mission.goal.id = %v, want %s", goalBlock["id"], goalAID)
	}

	plans := asArray(t, mission["plans"], "mission.plans")
	plan := findByID(t, plans, planA, "mission.plans")
	if extra := unexpectedKeys(plan, "id", "title", "state", "phases"); len(extra) > 0 {
		t.Logf("mission.plans[] extra keys %v (C3 block may extend, not shrink)", extra)
	}
	requireKeys(t, plan, "mission.plans[]", "id", "title", "state", "phases")
	if asArray(t, plan["phases"], "mission.plans[].phases"); len(asArray(t, plan["phases"], "mission.plans[].phases")) != 1 {
		t.Errorf("plan %s phases len != 1", planA)
	}
	// beta's plan must not ride into alpha's mission join.
	for _, p := range plans {
		if obj, ok := p.(map[string]any); ok {
			if got, _ := obj["id"].(string); got == planB {
				t.Errorf("mission.plans contains beta plan %s in the alpha-scoped call", planB)
			}
		}
	}

	tasks := asArray(t, mission["tasks"], "mission.tasks")
	task := findByID(t, tasks, taskA, "mission.tasks")
	requireKeys(t, task, "mission.tasks[]", "id", "state", "assigned_agent", "goal_id", "steps")
	if gref, _ := task["goal_id"].(string); gref != goalAID {
		t.Errorf("mission.tasks[].goal_id = %v, want %s", task["goal_id"], goalAID)
	}

	// -- rollup block (C2 fold, alpha ground truth only) ------------------
	rollup := asObject(t, mission["rollup"], "mission.rollup")
	requireKeys(t, rollup, "mission.rollup", "cost_usd", "tokens_sent", "tokens_recv", "calls", "errors")
	if c := asNumber(t, rollup["cost_usd"], "rollup.cost_usd"); math.Abs(c-1.50) > costTol {
		t.Errorf("rollup.cost_usd = %v, want 1.50 (beta rows must not leak)", rollup["cost_usd"])
	}
	if v := asNumber(t, rollup["tokens_sent"], "rollup.tokens_sent"); v != 45500 {
		t.Errorf("rollup.tokens_sent = %v, want 45500", rollup["tokens_sent"])
	}
	if v := asNumber(t, rollup["tokens_recv"], "rollup.tokens_recv"); v != 9250 {
		t.Errorf("rollup.tokens_recv = %v, want 9250", rollup["tokens_recv"])
	}
	if v := asNumber(t, rollup["calls"], "rollup.calls"); v != 2 {
		t.Errorf("rollup.calls = %v, want 2", rollup["calls"])
	}
	if v := asNumber(t, rollup["errors"], "rollup.errors"); v != 1 {
		t.Errorf("rollup.errors = %v, want 1", rollup["errors"])
	}

	// -- attention[] + asks -----------------------------------------------
	attn := asArray(t, result["attention"], "result.attention")
	asks := asNumber(t, mission["asks"], "mission.asks")
	var forGoal float64
	for _, a := range attn {
		obj, ok := a.(map[string]any)
		if !ok {
			t.Fatalf("result.attention: element is not an object: %v", a)
		}
		if gid, _ := obj["goal_id"].(string); gid == goalAID {
			forGoal++
		}
	}
	if asks != forGoal {
		t.Errorf("mission.asks = %v, want %v (asks == attention items for that goal; one count path, master.md note)", asks, forGoal)
	}

	// -- HTTP mirror (OW-C1: GET /api/v1/projects/{id}/missions) ----------
	// Light probe: same JSON as RPC. Only reached once the RPC half works,
	// so it never masks the -32601 RED evidence above.
	httpResp := httpGet(t, s, "/api/v1/projects/"+projA+"/missions")
	if httpResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(httpResp.Body)
		t.Errorf("GET /api/v1/projects/%s/missions: status %d, want 200 (HTTP mirror not live): %s",
			projA, httpResp.StatusCode, truncate(string(body), 300))
		return
	}
	body, err := io.ReadAll(httpResp.Body)
	if err != nil {
		t.Fatalf("http mirror read: %v", err)
	}
	var mirror map[string]any
	if err := json.Unmarshal(body, &mirror); err != nil {
		t.Fatalf("http mirror decode: %v (body %s)", err, truncate(string(body), 300))
	}
	requireKeys(t, mirror, "http mirror result", "project", "missions", "attention")
}

// TestProjectMissions_UnassignedBucket (gate T1/T2, matrix F1) pins the
// all-scope rule: project_id == "" returns ALL projects' missions plus an
// "Unassigned" bucket for goals whose plans have no project link, and the
// scoped call must NOT surface unassigned goals.
//
//	Given project alpha with a linked goal, and a second goal reachable
//	      only through a plan with project_id = '' (unlinked);
//	When  project.missions {"project_id": ""};
//	Then  both goals appear and the unlinked one is attributed to the
//	      "Unassigned" bucket (pinned as: the bucket name appears in the
//	      all-scope payload — OW-C1 freezes the bucket NAME but not its
//	      nesting, so this pin is shape-tolerant by design);
//	When  project.missions {"project_id": alpha};
//	Then  the unlinked goal is absent.
func TestProjectMissions_UnassignedBucket(t *testing.T) {
	s := harness.Start(t)
	const (
		empID = "ovw-emp-unassigned"
		projA = "ovw-proj-unassigned-a"
		planL = "ovw-plan-linked"
		planU = "ovw-plan-unlinked"
		taskU = "ovw-task-unlinked"
		stepU = "ovw-step-unlinked"
	)

	rpcCreateEmployee(t, s, empID)
	registerProject(t, s, projA, "unassigned-a", s.ProjectDir)
	client := harness.DialRPC(t, s.SocketPath)

	linkedGoal := createGoal(t, s, empID, "linked mission", "linked mandate", 5)
	unlinkedGoal := createGoal(t, s, empID, "unlinked mission", "unlinked mandate", 5)

	seedPlan(t, s, planL, linkedGoal, projA, "", "linked plan", "executing", nil)
	seedPlan(t, s, planU, unlinkedGoal, "", taskU, "unlinked plan", "executing", nil)
	seedTask(t, s, taskU, unlinkedGoal, "coder", "pending", [][2]string{{stepU, "pending"}}, nil)

	// All-scope call.
	resp := client.Call("project.missions", map[string]any{"project_id": ""})
	requireMethodNotRegistered(t, resp, "project.missions (all-scope)", "leaf 01")
	result := asObject(t, resp["result"], "project.missions all-scope result")
	requireKeys(t, result, "project.missions all-scope result", "missions", "attention")

	missions := asArray(t, result["missions"], "all-scope result.missions")
	if !hasMissionForGoal(missions, linkedGoal) {
		t.Errorf("all-scope missions missing the project-linked goal %s (present: %v)", linkedGoal, goalIDsOf(missions))
	}
	if !hasMissionForGoal(missions, unlinkedGoal) {
		t.Errorf("all-scope missions missing the unlinked goal %s — OW-C1 surfaces it under the Unassigned bucket (present: %v)",
			unlinkedGoal, goalIDsOf(missions))
	}
	// Bucket naming pin (shape-tolerant: any nesting that carries the
	// literal "Unassigned" attribution satisfies OW-C1).
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal all-scope result: %v", err)
	}
	if !contains(string(raw), "Unassigned") {
		t.Errorf("all-scope result carries no %q attribution for the unlinked goal (OW-C1: project_id==\"\" bucket \"Unassigned\")", "Unassigned")
	}

	// Scoped call: unassigned must NOT appear.
	resp = client.Call("project.missions", map[string]any{"project_id": projA})
	requireMethodNotRegistered(t, resp, "project.missions (scoped)", "leaf 01")
	scoped := asObject(t, resp["result"], "project.missions scoped result")
	scopedMissions := asArray(t, scoped["missions"], "scoped result.missions")
	if hasMissionForGoal(scopedMissions, unlinkedGoal) {
		t.Errorf("scoped call for %s contains the unlinked goal %s — Unassigned surfaces ONLY in the all-projects call", projA, unlinkedGoal)
	}
	if !hasMissionForGoal(scopedMissions, linkedGoal) {
		t.Errorf("scoped call for %s missing its linked goal %s", projA, linkedGoal)
	}
}
