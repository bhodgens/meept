//go:build e2e

// goal-cost-rollup-01: the master.md Integration Test Plan item 3 scenario
// (mission-control-foundation, R1 durability):
//
//	Given a scratch daemon with a goal (agents.goals.create), a plan, one
//	      task linked to the goal, llm_calls rows attributed to the
//	      goal/task with known cost/tokens/errors, and a verdict row;
//	When  goal.pause succeeds (row durable), the daemon is SIGTERMed and a
//	      FRESH daemon process boots against the SAME state dir, and
//	      goal.graph is called on the restarted socket;
//	Then  the rollup block matches the seeded ground-truth sums (the new
//	      process could only have read them from metrics.db — daemon
//	      memory died with the first process), verdicts/plans/tasks
//	      sections still render, and the paused goal state is still
//	      persisted.
//
// Seam mirrors the two suites this integration composes: mission-goals
// seeding (RPC + direct sandbox SQL) and state-restart re-boot idiom.
package goal_cost_rollup

import (
	"math"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

const costTol = 1e-9

// Seeded ground truth: two task-attributed calls + one task-less (but
// goal-attributed) call — the C2 second-pass shape folded by goal.graph
// into one C3 rollup block.
//
//	cost:   1.23 + 0.27 + 0.50 = 2.00
//	sent:   45000 + 500 + 100  = 45600
//	recv:   9000 + 250 + 50    = 9300
//	calls:  3   errors: 1
func TestGoalCostRollupSurvivesRestart(t *testing.T) {
	s := harness.Start(t)

	const (
		empID    = "gcr-emp"
		planID   = "gcr-plan"
		taskID   = "gcr-task"
		stepA    = "gcr-step-a"
		judgeMdl = "gcr-judge-model"
	)

	// -- seed through live surfaces (post-boot: migrated schemas exist) --
	rpcCreateEmployee(t, s, empID)
	goalID := createGoal(t, s, empID, "rollup drill", "the rollup drill mandate gcr-objective", 5)

	seedPlan(t, s, planID, goalID, "rollup drill plan", "executing", [][2]string{
		{"00", "completed"},
		{"01", "in_progress"},
	})
	seedTask(t, s, taskID, goalID, "coder", "executing", [][2]string{
		{stepA, "approved"},
	})
	seedLLMCalls(t, s, goalID, taskID, []callRow{
		{TokensSent: 45000, TokensRecv: 9000, Error: 0, CostUSD: 1.23},
		{TokensSent: 500, TokensRecv: 250, Error: 1, CostUSD: 0.27},
	})
	seedLLMCalls(t, s, goalID, "", []callRow{
		{TokensSent: 100, TokensRecv: 50, Error: 0, CostUSD: 0.5},
	})
	seedVerdict(t, s, stepA, judgeMdl, "correctness")

	// -- pause BEFORE restart: the durable row must survive too ---------
	client := harness.DialRPC(t, s.SocketPath)
	paused := client.CallResult("goal.pause", map[string]any{
		"goal_id": goalID,
		"reason":  "rollup integration: pause before restart",
	})
	if ok, _ := paused["ok"].(bool); !ok {
		t.Fatalf("goal.pause before restart: ok = %v, want true (%s)", paused["ok"], jsonCompact(t, paused))
	}
	harness.WaitFor(t, 10*time.Second, "goal row persisted as paused", func() bool {
		return goalStateRaw(t, s, goalID) == "paused"
	})

	// Sanity: the rollup is readable pre-restart (isolates a failure below
	// to the restart, not the seeding).
	pre := client.CallResult("goal.graph", map[string]any{"goal_id": goalID})
	assertRollupGroundTruth(t, pre, "pre-restart")

	// -- restart: SIGTERM the harness daemon, boot a fresh one ---------
	stop := restartDaemon(t, s)
	defer stop()

	// New socket connection to the NEW process — nothing here can be
	// served from the old process's memory.
	rClient := harness.DialRPC(t, s.SocketPath)
	resp := rClient.Call("goal.graph", map[string]any{"goal_id": goalID})
	if e, ok := resp["error"]; ok && e != nil {
		t.Fatalf("goal.graph after daemon restart: RPC error: %v", e)
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("goal.graph after restart: result is not an object: %v", resp["result"])
	}

	// -- rollup: the durability claim -----------------------------------
	assertRollupGroundTruth(t, result, "post-restart")

	// -- the rest of the C3 graph still renders on the new process ------
	if goal, ok := result["goal"].(map[string]any); !ok || goal["id"] != goalID {
		t.Errorf("post-restart result.goal = %v, want the seeded goal %s", result["goal"], goalID)
	}
	plans, ok := result["plans"].([]any)
	if !ok {
		t.Fatalf("post-restart result.plans is not an array: %T", result["plans"])
	}
	if !containsID(plans, planID) {
		t.Errorf("post-restart result.plans missing seeded plan %s: %s", planID, jsonCompact(t, plans))
	}
	tasks, ok := result["tasks"].([]any)
	if !ok {
		t.Fatalf("post-restart result.tasks is not an array: %T", result["tasks"])
	}
	task := findByID(t, tasks, taskID)
	if prog, ok := task["progress"].(map[string]any); !ok || prog["total"] != float64(1) || prog["completed"] != float64(1) {
		t.Errorf("post-restart task progress = %v, want {completed:1,total:1} from the reloaded steps", task["progress"])
	}
	verdicts, ok := result["verdicts"].([]any)
	if !ok {
		t.Fatalf("post-restart result.verdicts is not an array: %T", result["verdicts"])
	}
	if !containsID(verdicts, stepA) {
		t.Errorf("post-restart verdicts missing seeded verdict for step %s: %s", stepA, jsonCompact(t, verdicts))
	}

	// -- pause state survives the restart (durable row, not memory) -----
	if state := goalStateRaw(t, s, goalID); state != "paused" {
		t.Errorf("goal state after restart = %q, want paused (durable goal.pause)", state)
	}
	// The restarted RPC surface agrees with the store.
	graphGoal, _ := result["goal"].(map[string]any)
	if st, _ := graphGoal["state"].(string); st != "paused" {
		t.Errorf("post-restart result.goal.state = %v (%T), want \"paused\"", graphGoal["state"], graphGoal["state"])
	}
}

// assertRollupGroundTruth pins the C3 rollup block against the seeded
// llm_calls sums: cost 2.00, tokens 45600 sent / 9300 recv, 3 calls, 1 error.
func assertRollupGroundTruth(t *testing.T, graphResult map[string]any, where string) {
	t.Helper()
	rollup, ok := graphResult["rollup"].(map[string]any)
	if !ok {
		t.Fatalf("%s: result.rollup is not an object: %T (%s)", where, graphResult["rollup"], jsonCompact(t, graphResult))
	}
	num := func(key string) float64 {
		v, ok := rollup[key].(float64)
		if !ok {
			t.Fatalf("%s: rollup.%s is not a JSON number: %T (%s)", where, key, rollup[key], jsonCompact(t, rollup))
		}
		return v
	}
	if c := num("cost_usd"); math.Abs(c-2.0) > costTol {
		t.Errorf("%s: rollup.cost_usd = %v, want 2.0 (1.23+0.27+0.50 seeded)", where, c)
	}
	if ts := num("tokens_sent"); ts != 45600 {
		t.Errorf("%s: rollup.tokens_sent = %v, want 45600", where, ts)
	}
	if tr := num("tokens_recv"); tr != 9300 {
		t.Errorf("%s: rollup.tokens_recv = %v, want 9300", where, tr)
	}
	if cl := num("calls"); cl != 3 {
		t.Errorf("%s: rollup.calls = %v, want 3", where, cl)
	}
	if er := num("errors"); er != 1 {
		t.Errorf("%s: rollup.errors = %v, want 1", where, er)
	}
}

// containsID reports whether any object in arr carries id/subject_id == id.
func containsID(arr []any, id string) bool {
	for _, e := range arr {
		obj, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if got, _ := obj["id"].(string); got == id {
			return true
		}
		if got, _ := obj["subject_id"].(string); got == id {
			return true
		}
	}
	return false
}

// findByID returns the object with id == id, failing the test when absent.
func findByID(t *testing.T, arr []any, id string) map[string]any {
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
	t.Fatalf("no element with id %q in %s", id, jsonCompact(t, arr))
	return nil
}
