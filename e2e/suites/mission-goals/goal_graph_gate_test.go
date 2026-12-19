//go:build e2e && mission_goals_pending

// TestGoalGraph_* are the T-G2 gate pins for mission-control-foundation
// contract C3's join endpoint (leaf 05, plans/20261218-mission-control-
// foundation/05-goal-graph-endpoint.md): RPC goal.graph params
// {"goal_id":"..."} returning goal / plans[].phases[] / tasks[].steps[] /
// rollup / verdicts exactly as frozen in master.md C3.
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon. Fixture
// rows are seeded through existing surfaces only — agents.goals.create RPC
// for the goal, direct SQL into the sandbox plans.db / tasks.db /
// metrics.db for plan+phases, task+steps, llm_calls rollup ground truth,
// and model_review_verdicts rows.
//
// RED: goal.graph is not registered, so every pinned call answers JSON-RPC
// error "method not found: goal.graph" until leaf 05 lands.
package mission_goals

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

const costTol = 1e-9

// TestGoalGraph_ShapeAndRollup (gate T3) pins the full C3 result shape:
//
//	Given one active goal with a linked plan (2 phases, one depends on the
//	      other), one linked task (one step depends on the other), seeded
//	      llm_calls rows attributed to the goal/task, and one verdict on a
//	      step;
//	When  goal.graph {"goal_id": ...};
//	Then  result keys are exactly the C3 top-level set; goal carries the
//	      frozen field list with the objective mapping to the mandate and
//	      the state as the GoalJSON representation; plans[] phases carry
//	      name/state/depends_on; tasks[] carry assigned_agent, goal_id,
//	      the progress{completed,total} block, and steps[] with
//	      id/state/depends_on/revision_of (depends_on must resolve to the
//	      seeded dependency); rollup{cost_usd,tokens_sent,tokens_recv,
//	      calls,errors} matches the seeded ground truth; verdicts[] surface
//	      the seeded verdict keyed by subject_id.
func TestGoalGraph_ShapeAndRollup(t *testing.T) {
	s := harness.Start(t)
	const (
		empID    = "mcf-graph-emp"
		planID   = "mcf-graph-plan"
		taskID   = "mcf-graph-task"
		stepA    = "mcf-graph-step-a"
		stepB    = "mcf-graph-step-b"
		judgeMdl = "mcf-judge-model"
	)

	rpcCreateEmployee(t, s, empID)
	gid := createGoal(t, s, empID, "graph drill", "the graph drill mandate mcf-objective", 5)

	// Seed the join inputs (post-boot: migrated schemas guaranteed).
	// Plan: phase "00" completed, phase "01" in_progress depending on "00".
	seedPlan(t, s, planID, gid, "graph drill plan", "executing", [][2]string{
		{"00", "completed"},
		{"01", "in_progress"},
	})
	// Task: t1 executing on coder, goal-linked; stepB depends on stepA.
	seedTask(t, s, taskID, gid, "coder", "executing",
		[][2]string{{stepA, "approved"}, {stepB, "pending"}},
		[][]int{nil, {0}})
	// llm_calls ground truth: 3 calls, 1 error, 45000+500 sent,
	// 9000+250 recv, 1.23+0.27 USD (two attributed to the task, one
	// task-less but goal-attributed — the C2 second-pass shape).
	seedLLMCalls(t, s, gid, taskID, []gateCallRow{
		{TokensSent: 45000, TokensRecv: 9000, Error: 0, CostUSD: 1.23},
		{TokensSent: 500, TokensRecv: 250, Error: 1, CostUSD: 0.27},
	})
	seedLLMCalls(t, s, gid, "", []gateCallRow{
		{TokensSent: 100, TokensRecv: 50, Error: 0, CostUSD: 0.5},
	})
	// Verdict on stepA (the graph's verdicts[] must key it by subject id).
	seedVerdict(t, s, stepA, judgeMdl, "correctness")

	client := harness.DialRPC(t, s.SocketPath)
	resp := client.Call("goal.graph", map[string]any{"goal_id": gid})
	if e, ok := resp["error"]; ok && e != nil {
		if errObj, isObj := e.(map[string]any); isObj {
			if code, _ := errObj["code"].(float64); code == -32601 || strings.Contains(fmt.Sprintf("%v", errObj["message"]), "method not found") {
				t.Fatalf("goal.graph: handler NOT REGISTERED yet (leaf 05 gate RED): %v", errObj)
			}
		}
		t.Fatalf("goal.graph: RPC error: %v", e)
	}
	result := asObject(t, resp["result"], "goal.graph result")

	// -- top-level keys, exactly (C3: "result keys exactly") --------------
	requireKeys(t, result, "goal.graph result", "goal", "plans", "tasks", "rollup", "verdicts")
	if extra := unexpectedKeys(result, "goal", "plans", "tasks", "rollup", "verdicts"); len(extra) > 0 {
		t.Errorf("goal.graph result: unexpected top-level keys %v (C3 freezes the exact set)", extra)
	}

	// -- goal block --------------------------------------------------------
	goal := asObject(t, result["goal"], "result.goal")
	requireKeys(t, goal, "result.goal",
		"id", "employee_id", "state", "objective", "autonomy_tier",
		"health", "max_rounds", "rounds_started")
	if id, _ := goal["id"].(string); id != gid {
		t.Errorf("result.goal.id = %v, want %s", goal["id"], gid)
	}
	if eid, _ := goal["employee_id"].(string); eid != empID {
		t.Errorf("result.goal.employee_id = %v, want %s", goal["employee_id"], empID)
	}
	// C3: "objective" is the goal's stable objective — the Goal's Mandate.
	if obj, _ := goal["objective"].(string); obj != "the graph drill mandate mcf-objective" {
		t.Errorf("result.goal.objective = %v, want the seeded mandate", goal["objective"])
	}
	// C3 sample uses the enum STRING ("state":"active"); states are the
	// existing enum strings verbatim (master.md C3 note).
	assertGoalStateString(t, goal["state"], "active", "result.goal.state")
	if mr := asNumber(t, goal["max_rounds"], "result.goal.max_rounds"); mr != 5 {
		t.Errorf("result.goal.max_rounds = %v, want 5", goal["max_rounds"])
	}
	if rs := asNumber(t, goal["rounds_started"], "result.goal.rounds_started"); rs != 0 {
		t.Errorf("result.goal.rounds_started = %v, want 0", goal["rounds_started"])
	}
	// health + autonomy_tier must be present scalars (values ride the
	// existing representations; leaf 04/05 shape, not re-derived here).
	asNumberOrString(t, goal["health"], "result.goal.health")
	asNumberOrString(t, goal["autonomy_tier"], "result.goal.autonomy_tier")

	// -- plans block -------------------------------------------------------
	plans := asArray(t, result["plans"], "result.plans")
	plan := findByID(t, plans, planID, "result.plans")
	requireKeys(t, plan, "result.plans[]", "id", "title", "state", "phases")
	if title, _ := plan["title"].(string); title != "graph drill plan" {
		t.Errorf("plan title = %v, want %q", plan["title"], "graph drill plan")
	}
	// C3 plan states are the existing plan enum strings.
	assertEnumString(t, plan["state"], "executing", "result.plans[].state")
	phases := asArray(t, plan["phases"], "result.plans[].phases")
	if len(phases) != 2 {
		t.Fatalf("plan phases len = %d, want 2 (%v)", len(phases), phases)
	}
	ph00 := findByName(t, phases, "00", "result.plans[].phases")
	ph01 := findByName(t, phases, "01", "result.plans[].phases")
	requireKeys(t, ph00, "phase", "name", "state", "depends_on")
	requireKeys(t, ph01, "phase", "name", "state", "depends_on")
	assertEnumString(t, ph00["state"], "completed", "result.phases[].state (00)")
	assertEnumString(t, ph01["state"], "in_progress", "result.phases[].state (01)")
	// C3: "Empty arrays, never null, for missing children" — phase "00"
	// has no seeded dependency; "01" follows "00" in sequence. The join
	// must express phase order as depends_on either exactly or by the
	// documented name linkage; assert the bounded contract: 00 -> empty
	// array present; 01 -> array referencing a seeded phase name.
	dep00 := asArray(t, ph00["depends_on"], "phase 00 depends_on")
	if len(dep00) != 0 {
		t.Errorf("phase 00 depends_on = %v, want empty array (nothing precedes it)", dep00)
	}
	dep01 := asArray(t, ph01["depends_on"], "phase 01 depends_on")
	if len(dep01) != 1 {
		t.Fatalf("phase 01 depends_on = %v, want exactly one entry (the preceding phase)", dep01)
	}
	if name, _ := dep01[0].(string); name != "00" {
		t.Errorf("phase 01 depends_on[0] = %v, want %q", dep01[0], "00")
	}

	// -- tasks block -------------------------------------------------------
	tasks := asArray(t, result["tasks"], "result.tasks")
	task := findByID(t, tasks, taskID, "result.tasks")
	requireKeys(t, task, "result.tasks[]", "id", "state", "assigned_agent", "goal_id", "progress", "steps")
	assertEnumString(t, task["state"], "executing", "result.tasks[].state")
	if aa, _ := task["assigned_agent"].(string); aa != "coder" {
		t.Errorf("task assigned_agent = %v, want coder", task["assigned_agent"])
	}
	if gref, _ := task["goal_id"].(string); gref != gid {
		t.Errorf("task goal_id = %v, want %s", task["goal_id"], gid)
	}
	progress := asObject(t, task["progress"], "result.tasks[].progress")
	requireKeys(t, progress, "progress", "completed", "total")
	// Ground truth: 2 steps, 1 terminal-success (approved) — the store's
	// own completed/total convention (state IN completed|approved).
	if tot := asNumber(t, progress["total"], "progress.total"); tot != 2 {
		t.Errorf("task progress.total = %v, want 2", progress["total"])
	}
	if comp := asNumber(t, progress["completed"], "progress.completed"); comp != 1 {
		t.Errorf("task progress.completed = %v, want 1", progress["completed"])
	}
	steps := asArray(t, task["steps"], "result.tasks[].steps")
	if len(steps) != 2 {
		t.Fatalf("task steps len = %d, want 2 (%v)", len(steps), steps)
	}
	sA := findByID(t, steps, stepA, "result.tasks[].steps")
	sB := findByID(t, steps, stepB, "result.tasks[].steps")
	requireKeys(t, sA, "step", "id", "state", "depends_on", "revision_of")
	requireKeys(t, sB, "step", "id", "state", "depends_on", "revision_of")
	// Step states are the existing StepState enum strings.
	assertEnumString(t, sA["state"], "approved", "result.steps[].state (a)")
	assertEnumString(t, sB["state"], "pending", "result.steps[].state (b)")
	// depends_on: stepA none (empty array), stepB -> [stepA].
	depA := asArray(t, sA["depends_on"], "step a depends_on")
	if len(depA) != 0 {
		t.Errorf("step %s depends_on = %v, want empty array", stepA, depA)
	}
	depB := asArray(t, sB["depends_on"], "step b depends_on")
	if len(depB) != 1 {
		t.Fatalf("step %s depends_on = %v, want exactly [%s]", stepB, depB, stepA)
	}
	if want, _ := depB[0].(string); want != stepA {
		t.Errorf("step %s depends_on[0] = %v, want %s", stepB, depB[0], stepA)
	}
	// revision_of: neither step is a revision — the key must exist and be
	// the empty string (C3 sample: "revision_of":"").
	if ro, ok := sA["revision_of"].(string); !ok || ro != "" {
		t.Errorf("step %s revision_of = %v (%T), want empty string", stepA, sA["revision_of"], sA["revision_of"])
	}
	if ro, ok := sB["revision_of"].(string); !ok || ro != "" {
		t.Errorf("step %s revision_of = %v (%T), want empty string", stepB, sB["revision_of"], sB["revision_of"])
	}

	// -- rollup block (C2 ground truth) -------------------------------------
	rollup := asObject(t, result["rollup"], "result.rollup")
	requireKeys(t, rollup, "result.rollup", "cost_usd", "tokens_sent", "tokens_recv", "calls", "errors")
	if c := asNumber(t, rollup["cost_usd"], "rollup.cost_usd"); math.Abs(c-2.0) > costTol {
		t.Errorf("rollup.cost_usd = %v, want 2.0 (1.23+0.27+0.50 from seeded llm_calls)", rollup["cost_usd"])
	}
	if ts := asNumber(t, rollup["tokens_sent"], "rollup.tokens_sent"); ts != 45600 {
		t.Errorf("rollup.tokens_sent = %v, want 45600", rollup["tokens_sent"])
	}
	if tr := asNumber(t, rollup["tokens_recv"], "rollup.tokens_recv"); tr != 9300 {
		t.Errorf("rollup.tokens_recv = %v, want 9300", rollup["tokens_recv"])
	}
	if cl := asNumber(t, rollup["calls"], "rollup.calls"); cl != 3 {
		t.Errorf("rollup.calls = %v, want 3", rollup["calls"])
	}
	if er := asNumber(t, rollup["errors"], "rollup.errors"); er != 1 {
		t.Errorf("rollup.errors = %v, want 1", rollup["errors"])
	}

	// -- verdicts block ------------------------------------------------------
	verdicts := asArray(t, result["verdicts"], "result.verdicts")
	if len(verdicts) < 1 {
		t.Fatalf("verdicts = %v, want the seeded step verdict present", verdicts)
	}
	v := findByID(t, verdicts, stepA, "result.verdicts (by subject_id)")
	requireKeys(t, v, "verdict", "subject_id", "verdict", "judge_model_id", "created_at")
	if jm, _ := v["judge_model_id"].(string); jm != judgeMdl {
		t.Errorf("verdict judge_model_id = %v, want %s", v["judge_model_id"], judgeMdl)
	}
	if cr, _ := v["created_at"].(string); cr == "" {
		t.Errorf("verdict created_at = %v, want a timestamp string", v["created_at"])
	}
	// The verdict field itself is the existing review-verdict vocabulary
	// (category carries our seeded "correctness"; C3 only freezes the key
	// name "verdict" and that the row is reachable per-step).
	if vd, ok := v["verdict"].(string); !ok || vd == "" {
		t.Errorf("verdict.verdict = %v (%T), want a non-empty string", v["verdict"], v["verdict"])
	}
}

// TestGoalGraph_UnknownGoalRejected (gate T4) pins the not-found posture:
//
//	Given a goal_id that does not exist;
//	When  goal.graph;
//	Then  an error result whose message names the goal id — never an empty
//	      object or an all-empty payload.
func TestGoalGraph_UnknownGoalRejected(t *testing.T) {
	s := harness.Start(t)
	client := harness.DialRPC(t, s.SocketPath)

	const missing = "goal_does_not_exist_mcf"
	resp := client.Call("goal.graph", map[string]any{"goal_id": missing})

	errEnvelope, hasErr := resp["error"]
	resultObj, resultIsObj := resp["result"].(map[string]any)

	if hasErr && errEnvelope != nil {
		// Typed error envelope: message must name the id. (Guard: today
		// this answers "method not found: goal.graph" — a registration
		// miss is the leaf 05 gate RED, not a passing not-found shape.)
		var msg string
		if errObj, ok := errEnvelope.(map[string]any); ok {
			msg, _ = errObj["message"].(string)
			if code, _ := errObj["code"].(float64); code == -32601 || strings.Contains(msg, "method not found") {
				t.Fatalf("goal.graph: handler NOT REGISTERED yet (leaf 05 gate RED): %v", errObj)
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("%v", errEnvelope)
		}
		if !strings.Contains(msg, missing) {
			t.Errorf("goal.graph unknown-id error %q does not name the goal id %q", msg, missing)
		}
		return
	}

	// No error envelope — the only acceptable alt shape is an in-body
	// rejection naming the id. An all-empty success object is NOT
	// acceptable (T4: "typed not-found error, not empty object").
	if !resultIsObj {
		t.Fatalf("goal.graph unknown id: neither error envelope nor result object: %v", resp)
	}
	if _, hasGoal := resultObj["goal"]; hasGoal {
		if g, ok := resultObj["goal"].(map[string]any); ok && len(g) > 0 {
			t.Fatalf("goal.graph unknown id returned a non-empty goal object: %v", resultObj)
		}
	}
	combined, _ := json.Marshal(resultObj)
	if !strings.Contains(string(combined), missing) {
		t.Errorf("goal.graph unknown id answered %s — want an error naming %q", combined, missing)
	}
}

// ---------------------------------------------------------------------------
// shape assertion helpers
// ---------------------------------------------------------------------------

// unexpectedKeys returns keys in m not in the allowed set.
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

// assertEnumString pins a JSON value equal to an existing-enum string.
func assertEnumString(t *testing.T, v any, want, where string) {
	t.Helper()
	if got, ok := v.(string); !ok || got != want {
		t.Errorf("%s = %v (%T), want string %q", where, v, v, want)
	}
}

// assertGoalStateString accepts the GoalState representation for a state
// pin: the frozen C3 sample uses the enum string ("active"), while the
// existing employee.Goal JSON carries the int. Pin the MEANING (the goal
// must read as active = string "active" or the active enum value 0, per
// the goal-completion suite's own int-0 pin), so the test goes RED only on
// a wrong state, not on an encoding choice leaf 05 hasn't frozen.
func assertGoalStateString(t *testing.T, v any, want string, where string) {
	t.Helper()
	if got, ok := v.(string); ok {
		if got != want {
			t.Errorf("%s = %q, want %q", where, got, want)
		}
		return
	}
	if n, ok := v.(float64); ok {
		// GoalState iota: active=0, paused=1, retired=2, blocked=3.
		wantInt := map[string]float64{"active": 0, "paused": 1, "retired": 2, "blocked": 3}
		if exp, known := wantInt[want]; known && n != exp {
			t.Errorf("%s = %v, want %s (%d in the int encoding)", where, n, want, int(exp))
		}
		return
	}
	t.Errorf("%s = %v (%T), want the goal state (%q)", where, v, v, want)
}

// asNumberOrString accepts either scalar encoding for a present field.
func asNumberOrString(t *testing.T, v any, where string) {
	t.Helper()
	if v == nil {
		t.Errorf("%s missing (want the existing employee/health representation)", where)
		return
	}
	switch v.(type) {
	case float64, string:
	default:
		t.Errorf("%s = %v (%T), want a number or string", where, v, v)
	}
}

// findByID returns the element of arr whose "id" (or "subject_id" for the
// verdicts block) equals id, failing the test when absent.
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
		if got, _ := obj["subject_id"].(string); got == id {
			return obj
		}
	}
	t.Fatalf("%s: no element with id/subject_id %q in %v", where, id, arr)
	return nil
}

// findByName returns the phase element whose "name" equals name.
func findByName(t *testing.T, arr []any, name, where string) map[string]any {
	t.Helper()
	for _, e := range arr {
		obj, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if got, _ := obj["name"].(string); got == name {
			return obj
		}
	}
	t.Fatalf("%s: no element with name %q in %v", where, name, arr)
	return nil
}
