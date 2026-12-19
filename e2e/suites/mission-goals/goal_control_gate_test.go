//go:build e2e && mission_goals_pending

// TestGoalControl_* are the T-G2 gate pins for mission-control-foundation
// contract C3's control half (leaf 04, plans/20261218-mission-control-
// foundation/04-goal-control-rpc.md): the goal.pause / goal.resume /
// goal.cancel RPC handlers driving the existing employee GoalState machine
// (internal/employee/goal.go:104-112 goalTransitions).
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon — these
// pin the frozen C3 JSON for params {"goal_id","reason"} and result
// {"ok":true,"goal":<GoalJSON>} (error result on illegal transition),
// while the durable state pins read the sandbox goal store row directly so
// they never depend on the endpoint under test for ground truth.
//
// RED: goal.pause / goal.resume / goal.cancel are not registered, so every
// pinned call answers JSON-RPC error "method not found: goal.*" until leaf
// 04 lands. No stubs: the method names and JSON keys ARE the contract.
package mission_goals

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// assertControlOK pins the C3 control result for one accepted transition:
// no error envelope, result.ok == true, result.goal is an object echoing
// the goal id. The durable post-condition is asserted separately against
// goals.db (goalStateRaw) — the RPC goal object's state FIELD representation
// (enum int per the existing Goal JSON vs. enum string) is deliberately not
// pinned here; C3 freezes the shape's keys, the state machine is pinned via
// the store row.
func assertControlOK(t *testing.T, client *harness.RPCClient, method, goalID string, params map[string]any) {
	t.Helper()
	resp := client.Call(method, params)
	if e, ok := resp["error"]; ok && e != nil {
		t.Fatalf("%s on an active goal must succeed once C3 lands, got error envelope: %v", method, e)
	}
	result := asObject(t, resp["result"], method+" result")
	requireKeys(t, result, method+" result", "ok", "goal")
	if okv, _ := result["ok"].(bool); !okv {
		t.Errorf("%s result: ok = %v, want true", method, result["ok"])
	}
	goal := asObject(t, result["goal"], method+" result.goal")
	requireKeys(t, goal, method+" result.goal", "id", "state")
	if id, _ := goal["id"].(string); id != goalID {
		t.Errorf("%s result.goal.id = %v, want %s", method, goal["id"], goalID)
	}
}

// TestGoalControl_PauseResumeCancel (gate T1) pins the legal control edges
// of goalTransitions end-to-end through the RPC surface:
//
//	Given an active goal (created via the existing agents.goals.create);
//	When  goal.pause {"goal_id","reason"};
//	Then  result {"ok":true,"goal":{...}} and the durable row is "paused".
//	When  goal.resume; Then ok:true and the row is back to "active".
//	When  goal.cancel with a reason; Then ok:true, the row is "retired",
//	      and the reason is recorded (leaf T3: observable in the goal row
//	      or the daemon log).
func TestGoalControl_PauseResumeCancel(t *testing.T) {
	s := harness.Start(t)
	const empID = "mcf-control-emp"
	rpcCreateEmployee(t, s, empID)
	goalID := createGoal(t, s, empID, "keep the dashboard green", "every gate stays green", 5)

	client := harness.DialRPC(t, s.SocketPath)

	// -- pause: active -> paused ------------------------------------------
	if st := goalStateRaw(t, s, goalID); st != "active" {
		t.Fatalf("fixture goal state = %q, want active before pause", st)
	}
	assertControlOK(t, client, "goal.pause", goalID, map[string]any{
		"goal_id": goalID,
		"reason":  "operator drill: pause probe",
	})
	harness.WaitFor(t, 10*time.Second, "goal row persisted as paused", func() bool {
		return goalStateRaw(t, s, goalID) == "paused"
	})

	// -- resume: paused -> active -----------------------------------------
	assertControlOK(t, client, "goal.resume", goalID, map[string]any{
		"goal_id": goalID,
		"reason":  "operator drill: resume probe",
	})
	harness.WaitFor(t, 10*time.Second, "goal row persisted as active", func() bool {
		return goalStateRaw(t, s, goalID) == "active"
	})

	// -- cancel: active -> retired, reason recorded ------------------------
	const cancelReason = "operator drill: cancel reason mcf-unique-42"
	assertControlOK(t, client, "goal.cancel", goalID, map[string]any{
		"goal_id": goalID,
		"reason":  cancelReason,
	})
	harness.WaitFor(t, 10*time.Second, "goal row persisted as retired", func() bool {
		return goalStateRaw(t, s, goalID) == "retired"
	})

	// Gate T1 "cancel ... with reason recorded" + leaf 04 T3 (reason
	// observable in row or slog): scan every text-ish column of the goal
	// row, then fall back to the daemon log. The handler must leave the
	// reason SOMEWHERE durable; this pins that it does.
	if !goalRowContainsReason(t, s, goalID, cancelReason) &&
		!strings.Contains(s.Daemon.LogTail(), cancelReason) {
		t.Errorf("goal.cancel reason %q not observable in the goals.db row nor the daemon log (leaf 04 T3)", cancelReason)
	}
}

// goalRowContainsReason scans all column values of the goal row for the
// reason substring (covers whichever column leaf 04 carries it in — e.g.
// blocked_reason_json or a note column).
func goalRowContainsReason(t *testing.T, s *harness.Stack, goalID, reason string) bool {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "employees", "goals.db"))
	rows, err := db.Query(`SELECT * FROM employee_goals WHERE id = ?`, goalID)
	if err != nil {
		t.Fatalf("mission-goals: re-read goal row: %v", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("mission-goals: goal row columns: %v", err)
	}
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("mission-goals: scan goal row: %v", err)
		}
		for _, v := range raw {
			switch tv := v.(type) {
			case string:
				if strings.Contains(tv, reason) {
					return true
				}
			case []byte:
				if strings.Contains(string(tv), reason) {
					return true
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("mission-goals: iterate goal row: %v", err)
	}
	return false
}

// TestGoalControl_IllegalTransitionRejected (gate T2) pins the illegal-edge
// posture on BOTH control directions:
//
//	Given a retired goal; When goal.pause; Then error result, no ok:true,
//	      and the row stays "retired".
//	Given a blocked goal; When goal.resume; Then error result and the row
//	      stays "blocked" — goal.resume is the pause-reversal, NOT the
//	      human-gated unblock (goalTransitions: blocked -> active only via
//	      the human-bypass goal_update path; retired stays terminal).
//	Given the same; When the calls; Then the daemon survives (no panic:
//	      a follow-up ping still answers).
func TestGoalControl_IllegalTransitionRejected(t *testing.T) {
	s := harness.Start(t)
	const empID = "mcf-illegal-emp"
	rpcCreateEmployee(t, s, empID)

	// Two fixture goals, force-set into the illegal-source states (the
	// current RPC surface cannot produce retired/blocked on demand without
	// the endpoints under test).
	retiredID := createGoal(t, s, empID, "drill retired", "retired-source probe", 5)
	setGoalState(t, s, retiredID, "retired")
	blockedID := createGoal(t, s, empID, "drill blocked", "blocked-source probe", 5)
	setGoalState(t, s, blockedID, "blocked")

	client := harness.DialRPC(t, s.SocketPath)

	// -- pause a retired goal: rejected, state unchanged ------------------
	assertControlRejected(t, s, client, "goal.pause", retiredID,
		map[string]any{"goal_id": retiredID, "reason": "illegal: pause retired"}, "retired")

	// -- resume a blocked goal: rejected, state unchanged -----------------
	assertControlRejected(t, s, client, "goal.resume", blockedID,
		map[string]any{"goal_id": blockedID, "reason": "illegal: resume blocked"}, "blocked")

	// -- no panic: the daemon socket still answers ------------------------
	ping := client.Call("ping", nil)
	if e, ok := ping["error"]; ok && e != nil {
		t.Fatalf("daemon unhealthy after rejected transitions: error=%v", e)
	}
	if got, _ := ping["result"].(string); got != "pong" {
		t.Fatalf("ping after rejected transitions = %v, want pong (daemon may have panicked)", ping["result"])
	}
}

// assertControlRejected pins the illegal-transition posture: an error
// result (the daemon's JSON-RPC error envelope — internal/rpc/server.go
// turns a handler error into {"error":{"code","message"}}), a non-empty
// message, and the durable row unchanged.
func assertControlRejected(t *testing.T, s *harness.Stack, client *harness.RPCClient, method, goalID string, params map[string]any, wantState string) {
	t.Helper()
	resp := client.Call(method, params)

	var message string
	if errEnvelope, ok := resp["error"]; ok && errEnvelope != nil {
		if errObj, isObj := errEnvelope.(map[string]any); isObj {
			message, _ = errObj["message"].(string)
			if nfd, _ := errObj["message"].(string); strings.Contains(nfd, "method not found") {
				t.Errorf("%s on a %s goal: %q — handler NOT REGISTERED yet (leaf 04 gate RED); want a typed illegal-transition error", method, wantState, nfd)
			}
		} else if es, isStr := errEnvelope.(string); isStr {
			message = es
		} else {
			message = fmt.Sprintf("%v", errEnvelope)
		}
	} else if res, ok := resp["result"].(map[string]any); ok {
		// No error envelope: the handler answered with a result — the
		// edge was accepted or mis-shaped. Flag ok:true loudly, and still
		// harvest a reason/error string if the impl reports rejection
		// in-body instead.
		if okv, _ := res["ok"].(bool); okv {
			t.Errorf("%s on a %s goal returned ok:true — the illegal edge was ACCEPTED", method, wantState)
		}
		if r, _ := res["error"].(string); r != "" {
			message = r
		} else if r, _ := res["reason"].(string); r != "" {
			message = r
		}
	} else {
		t.Errorf("%s on a %s goal: response has neither an error envelope nor a result object: %v", method, wantState, resp)
	}
	if strings.TrimSpace(message) == "" {
		t.Errorf("%s on a %s goal: rejection carries no error message (C3: error result on the illegal transition)", method, wantState)
	}

	// The rejected call must not have touched the durable row.
	if st := goalStateRaw(t, s, goalID); st != wantState {
		t.Errorf("%s on a %s goal mutated the row: state = %q, want %q unchanged", method, wantState, st, wantState)
	}
}
