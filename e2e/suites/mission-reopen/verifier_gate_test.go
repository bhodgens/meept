//go:build e2e

// Leaf 07 half of the T-G3 gate suite: the verifier EffectiveModel tier
// default and the goal.reopen RPC. Split mechanically from
// mission_reopen_test.go (f6b49338f), assertions unchanged; leaf 07 landed
// (goal.reopen RPC + EffectiveModelWithTier), so the pending tag is lifted.
// Do not delete or weaken.
package mission_reopen

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/agent"
)

// ---------------------------------------------------------------------------
// TestEffectiveModel_PrefersConfiguredTier (gate T3)
//
// Verifier model resolution order once leaf 07 lands:
//
//	v.Model (explicit) -> supervisor/judge tier -> agentModel.
//
// Asserted against BOTH pinned names: the new exported helper
// agent.EffectiveModelWithTier(agentModel, supervisorModel) and the existing
// VerificationConfig.EffectiveModel — the leaf doc freezes EffectiveModel's
// behavior change (tier preference), so an empty Model with a configured
// supervisor tier must NOT resolve to the worker model.
//
// RED: undefined: agent.EffectiveModelWithTier (compile); after it lands,
// the EffectiveModel delegation half fails behaviorally if the tier is
// ignored (today empty -> agentModel always).
// ---------------------------------------------------------------------------

func TestEffectiveModel_PrefersConfiguredTier(t *testing.T) {
	// --- Pinned helper (leaf 07): EffectiveModelWithTier(agentModel,
	// supervisorModel). Case: empty explicit model + configured supervisor/
	// judge tier -> the TIER wins, not the worker model. Today this
	// resolution never happens (EffectiveModel returns agentModel whenever
	// v.Model is empty) — the symbol does not even exist yet: compile-RED.
	if got := agent.EffectiveModelWithTier("worker-m", "sup"); got != "sup" {
		t.Fatalf("EffectiveModelWithTier(worker, supervisor \"sup\") = %q, want \"sup\"", got)
	}
	// Case: no supervisor configured -> agentModel (fallback is strictly
	// opt-in; unconfigured = old behavior, per the leaf 07 review
	// checklist).
	if got := agent.EffectiveModelWithTier("worker-m", ""); got != "worker-m" {
		t.Fatalf("EffectiveModelWithTier(worker, empty supervisor) = %q, want %q (tier fallback is opt-in)", got, "worker-m")
	}

	// --- Config form unchanged contract: explicit v.Model wins over the
	// worker model. (With an explicit Model set, tier resolution never
	// applies — the resolution order is v.Model -> tier -> agentModel.)
	explicit := agent.VerificationConfig{Model: "explicit-judge"}
	if got := explicit.EffectiveModel("worker-m"); got != "explicit-judge" {
		t.Fatalf("EffectiveModel with explicit Model = %q, want %q", got, "explicit-judge")
	}
	// Delegation row: existing EffectiveModel(agentModel) keeps the old
	// behavior for current callers — empty config + no tier context = the
	// worker model (leaf 07: "have existing EffectiveModel delegate with \"\"
	// so all current callers compile unchanged").
	emptyCfg := agent.VerificationConfig{}
	if got := emptyCfg.EffectiveModel("worker-m"); got != "worker-m" {
		t.Fatalf("EffectiveModel delegation (no tier arg) = %q, want %q", got, "worker-m")
	}
}

// ---------------------------------------------------------------------------
// TestGoalReopen_SpawnsWithRevision (gate T4)
//
// Given: a scratch daemon; a completed task (state seeded directly in
//
//	tasks.db — the legal write paths cannot reach completed without a live
//	executing turn) carrying one terminal step, bound to a real goal row.
//
// When: the goal.reopen RPC seam (C3 envelope: {"goal_id","task_id",
//
//	"reason"}) is called.
//
// Then: the task flips to executing, exactly one revision step exists for
//
//	the task (IsRevisionStep / "-rev-" id shape) whose DependsOn names the
//	original step and whose description carries the reviewer reason
//	verbatim, and the reopen is auditable (task_state_transitions row for
//	the task).
//
// RED (behavioral, not compile): goal.reopen returns "method not found"
// until leaf 07 registers it; assertions then fail on missing revision +
// state.
// ---------------------------------------------------------------------------

func TestGoalReopen_SpawnsWithRevision(t *testing.T) {
	s := harness.Start(t, harness.WithConfigOverlay(map[string]any{
		"employees.defaults.gate.enabled": true,
	}))

	// Real goal row via the landed goals API (goal store FK on employee_id).
	rpc := harness.DialRPC(t, s.SocketPath)
	rpc.CallResult("agents.create", reopenEmployeeDef("mr-emp"))
	goalRes := rpc.CallResult("agents.goals.create", map[string]any{
		"employee_id": "mr-emp",
		"title":       "MRREOPEN-01 goal",
		"mandate":     "pursue the MRREOPEN-01 mandate",
		"source":      "user",
	})
	goal, _ := goalRes["goal"].(map[string]any)
	goalID, _ := goal["id"].(string)
	if goalID == "" {
		t.Fatalf("goal-reopen: agents.goals.create returned no goal id: %v", goalRes)
	}

	dbPath := s.TasksDBPath()
	// tasks.db is opened lazily by the daemon (components.go NewRegistry at
	// boot); confirm it exists before seeding.
	harness.WaitFor(t, 30*time.Second, "tasks.db to exist", func() bool {
		return fileExists(dbPath)
	})

	// Seed: one completed task under the goal + one terminal step.
	taskID, stepID := seedCompletedTaskWithStep(t, dbPath, "MRREOPEN-01 task", goalID)

	before := countSteps(t, dbPath, taskID)

	resp := rpc.CallError("goal.reopen", map[string]any{
		"goal_id": goalID,
		"task_id": taskID,
		"reason":  "evidence missing: MRREOPEN-01",
	})
	if e, ok := resp["error"]; ok && e != nil {
		// The seam does not exist yet (leaf 07 unregistered) — hard RED,
		// not a skip: the gate must fail until goal.reopen is shipped.
		t.Fatalf("goal.reopen RPC seam missing/rejected on a reopenable task: %v (leaf 07 owns registration)", e)
	}

	// Task flips to executing.
	harness.WaitFor(t, 15*time.Second, "task state executing after goal.reopen", func() bool {
		for _, row := range harness.Tasks(t, dbPath) {
			if row.ID == taskID && row.State == "executing" {
				return true
			}
		}
		return false
	})

	// Exactly one revision step appears, DependsOn the original, reason
	// carried verbatim in the description (CreateRevisionWithContext shape:
	// "[REVISION] <desc>\n\nFeedback: <reason>" + "-rev-" id).
	harness.WaitFor(t, 15*time.Second, "revision step row", func() bool {
		return countRevisionSteps(t, dbPath, taskID) >= 1
	})
	if after := countSteps(t, dbPath, taskID); after != before+1 {
		t.Fatalf("goal.reopen must spawn EXACTLY one revision step: before=%d after=%d", before, after)
	}
	rev := oneRevisionStep(t, dbPath, taskID)
	if !strings.Contains(rev.dependsOn, stepID) {
		t.Fatalf("revision step DependsOn %q does not name the original step %q", rev.dependsOn, stepID)
	}
	if !strings.Contains(rev.description, "MRREOPEN-01") {
		t.Fatalf("revision step description must carry the reviewer reason verbatim; got: %.200q", rev.description)
	}

	// Auditability: the reopen must be recorded (task-level transition row
	// preferred; a step-level row on the revision step is the audited
	// fallback). Observational per the harness rule — leaf 07 pins the exact
	// writer — but at least ONE of the two must exist or the reopen is
	// unauditable, which C4 forbids ("Reopen MUST write an audit event").
	if !hasReopenAuditEvidence(t, dbPath, taskID, stepID) {
		t.Fatalf("goal.reopen wrote no audit evidence: no task_state_transitions row for the task's completed -> executing edge or the revision step")
	}

	// Negative half (leaf 07 T2): reopening an EXECUTING task must fail with
	// a typed error and create no step.
	secondID, _ := seedCompletedTaskWithStep(t, dbPath, "MRREOPEN-01b task", goalID)
	// The negative fixture must be executing (reopen is completed-only), so
	// re-seed the row directly — routing it through reopen would be circular.
	setTaskState(t, dbPath, secondID, "executing")
	secondBefore := countSteps(t, dbPath, secondID)
	neg := rpc.CallError("goal.reopen", map[string]any{
		"goal_id": goalID,
		"task_id": secondID,
		"reason":  "illegal reopen of an executing task",
	})
	if neg["error"] == nil {
		t.Fatalf("goal.reopen on an executing task must be rejected (only completed tasks reopen); got result: %v", neg["result"])
	}
	if after := countSteps(t, dbPath, secondID); after != secondBefore {
		t.Fatalf("rejected goal.reopen must create no steps: before=%d after=%d", secondBefore, after)
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// reopenEmployeeDef is an agents.create payload satisfying the hire-path
// validation (mirrors goal-completion / goals-plans fixtures).
func reopenEmployeeDef(id string) map[string]any {
	return map[string]any{
		"id":      id,
		"name":    id,
		"prompt":  "You are " + id + ", an e2e mission-reopen probe.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       id,
			"role":          id,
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
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// idSuffix is a unique fixture-id token (time + pid only — test fixtures,
// not production ids; the repo rule against UnixNano ids covers production).
func idSuffix() string {
	return strconv.FormatInt(time.Now().UnixMicro(), 36) + "-" + strconv.Itoa(os.Getpid())
}

// seedCompletedTaskWithStep inserts a completed task under goalID with one
// approved terminal step directly into tasks.db (the daemon store reads its
// own rows; no cache), returning the task + step ids. State is seeded raw
// because no legal write path reaches completed without a live turn.
func seedCompletedTaskWithStep(t *testing.T, dbPath, name, goalID string) (taskID, stepID string) {
	t.Helper()
	db := openRW(t, dbPath)
	now := time.Now().UTC().Format(time.RFC3339)
	taskID = "task-mrseed-" + idSuffix()
	stepID = "step-mrorig-" + idSuffix()

	_, err := db.Exec(`INSERT INTO tasks (id, name, description, state,
		total_jobs, completed_jobs, failed_jobs, created_at, updated_at, goal_id)
		VALUES (?, ?, 'gate T4 seeded completed task', 'completed', 1, 1, 0, ?, ?, ?)`,
		taskID, name, now, now, goalID)
	if err != nil {
		t.Fatalf("mission-reopen: seed task row: %v", err)
	}
	_, err = db.Exec(`INSERT INTO task_steps (id, task_id, description, state,
		sequence, revision_count, validated, created_at, updated_at)
		VALUES (?, ?, 'original step for reopen gate', 'approved', 0, 0, 1, ?, ?)`,
		stepID, taskID, now, now)
	if err != nil {
		t.Fatalf("mission-reopen: seed step row: %v", err)
	}
	return taskID, stepID
}

func setTaskState(t *testing.T, dbPath, taskID, state string) {
	t.Helper()
	db := openRW(t, dbPath)
	_, err := db.Exec(`UPDATE tasks SET state = ?, updated_at = ? WHERE id = ?`,
		state, time.Now().UTC().Format(time.RFC3339), taskID)
	if err != nil {
		t.Fatalf("mission-reopen: set task state: %v", err)
	}
}

type stepInfo struct {
	id          string
	description string
	dependsOn   string
}

func countSteps(t *testing.T, dbPath, taskID string) int {
	t.Helper()
	steps := stepsOf(t, dbPath, taskID)
	return len(steps)
}

func countRevisionSteps(t *testing.T, dbPath, taskID string) int {
	t.Helper()
	n := 0
	for _, s := range stepsOf(t, dbPath, taskID) {
		if strings.Contains(s.id, "-rev-") {
			n++
		}
	}
	return n
}

func oneRevisionStep(t *testing.T, dbPath, taskID string) stepInfo {
	t.Helper()
	var found []stepInfo
	for _, s := range stepsOf(t, dbPath, taskID) {
		if strings.Contains(s.id, "-rev-") {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one revision step, found %d", len(found))
	}
	return found[0]
}

func stepsOf(t *testing.T, dbPath, taskID string) []stepInfo {
	t.Helper()
	db := openRW(t, dbPath)
	rows, err := db.Query(`SELECT id, COALESCE(description,''), COALESCE(depends_on,'') FROM task_steps WHERE task_id = ?`, taskID)
	if err != nil {
		t.Fatalf("mission-reopen: query steps: %v", err)
	}
	defer rows.Close()
	var out []stepInfo
	for rows.Next() {
		var s stepInfo
		if err := rows.Scan(&s.id, &s.description, &s.dependsOn); err != nil {
			t.Fatalf("mission-reopen: scan step: %v", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("mission-reopen: iterate steps: %v", err)
	}
	return out
}

// hasReopenAuditEvidence accepts either a task-level transition row
// (post-#252: task_id set, step_id NULL) or the legacy step-slot shape
// (pre-#252 rows rode step_id). The task-level shape is the preferred
// evidence; the legacy shape is accepted for old databases.
func hasReopenAuditEvidence(t *testing.T, dbPath, taskID, origStepID string) bool {
	t.Helper()
	db := openRW(t, dbPath)
	rows, err := db.Query(`SELECT COALESCE(step_id,''), COALESCE(task_id,''), from_state, to_state, COALESCE(reason,'')
		FROM task_state_transitions
		WHERE step_id IN (?, ?) OR task_id = ?`, taskID, origStepID, taskID)
	if err != nil {
		t.Logf("mission-reopen: transition query: %v", err)
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var stepID, taskIDCol, from, to, reason string
		if err := rows.Scan(&stepID, &taskIDCol, &from, &to, &reason); err != nil {
			continue
		}
		if from == "completed" && to == "executing" {
			return true
		}
		// Revision-step creation audit rows ("update"-reasoned or rejected
		// transitions) also count as an audit trail for the reopen event.
		if taskIDCol == "" && stepID != taskID && strings.Contains(reason, "MRREOPEN") {
			return true
		}
	}
	return false
}

