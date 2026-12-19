//go:build e2e && mission_reopen_pending

// Package mission_reopen is the T-G3 gate suite for mission-control-foundation
// contract C4 (plans/20261218-mission-control-foundation/gate-reopen.md):
// the completed -> executing reopen edge, Task.Reopen(reason), the goal.reopen
// RPC (revision step + task flip), and the verifier EffectiveModel tier
// default. These are TESTS-ONLY gate tests — they are RED until leaves 06/07
// land; do not delete or weaken them to green.
//
// Placement note: the leaf table names internal/*_gate_test.go files, but
// master.md:381 routes T-G3 to this e2e-tier suite dir and root AGENTS.md
// forbids new unit test files for new features. All four pinned test names
// live here; the internal-package assertions (Reopen + transition map shape)
// run as module-internal in-process tests against the real internal/task
// types, so they fail with `undefined: task.Reopen` compile-RED exactly as
// the leaf's RED reason specifies.
package mission_reopen

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/task"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// devNull discards the registry's log output during in-process gate tests.
type devNull struct{}

func (devNull) Write(p []byte) (int, error) { return len(p), nil }

var _ io.Writer = devNull{}

// ---------------------------------------------------------------------------
// TestTaskReopen_CompletedToExecutingAllowed (gate T1)
//
// Given: a completed task on a scratch task-registry DB (real Store/Registry,
//
//	same migration path the daemon uses).
//
// When:  Task.Reopen("evidence missing") is called and the task is persisted.
// Then:  the in-memory state is executing, the reloaded row is executing,
//
//	and a task_state_transitions audit row carrying the reason exists.
//
//	The same edge must be drivable through the checked Registry.UpdateState
//	path (the C4 edge is in the SINGLE enforcement source, taskTransitions).
//
// RED: undefined: task.Reopen (compile).
// ---------------------------------------------------------------------------

func TestTaskReopen_CompletedToExecutingAllowed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	reg, err := task.NewRegistry(dbPath, nil, slog.New(slog.NewTextHandler(devNull{}, nil)))
	if err != nil {
		t.Fatalf("mission-reopen: new registry: %v", err)
	}
	defer reg.Close()
	ctx := context.Background()

	// Seed a completed task through the real store: pending -> executing ->
	// completed (both legal edges today).
	created, err := reg.Create(ctx, "reopen-allowed", "gate T1 fixture")
	if err != nil {
		t.Fatalf("mission-reopen: create task: %v", err)
	}
	created.SetState(task.StateExecuting)
	if err := created.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("mission-reopen: seed completed: %v", err)
	}
	if err := reg.Update(ctx, created); err != nil {
		t.Fatalf("mission-reopen: persist seeded task: %v", err)
	}

	// --- Reopen helper (leaf 06 C4): completed -> executing, reason carried.
	tk, err := reg.Get(ctx, created.ID)
	if err != nil || tk == nil {
		t.Fatalf("mission-reopen: get task: %v", err)
	}
	if err := tk.Reopen("evidence missing"); err != nil {
		t.Fatalf("Reopen on a completed task must succeed once C4 lands, got: %v", err)
	}
	if tk.State != task.StateExecuting {
		t.Fatalf("after Reopen: state = %s, want executing", tk.State)
	}
	if err := reg.Update(ctx, tk); err != nil {
		t.Fatalf("mission-reopen: persist reopened task: %v", err)
	}
	// The persisted row must read back executing (audited write path, not
	// just an in-memory flip).
	reloaded, err := reg.Get(ctx, created.ID)
	if err != nil || reloaded == nil {
		t.Fatalf("mission-reopen: reload task: %v", err)
	}
	if reloaded.State != task.StateExecuting {
		t.Fatalf("reloaded state = %s, want executing", reloaded.State)
	}

	// Audit row: the leaf pins "task_state_transitions has a row" carrying the
	// reason. The transition-audited write path is the registry pattern at
	// internal/task/registry.go (SetStateChecked + reason row); leaf 06 must
	// route Reopen through an audited write so the row exists.
	assertTaskTransitionRow(t, dbPath, created.ID, "completed", "executing", "evidence missing")

	// --- The C4 edge must be legal via the checked registry path too (the
	// transition map is the SINGLE enforcement source; RPC/HTTP write surfaces
	// drive state through UpdateState).
	second, err := reg.Create(ctx, "reopen-via-registry", "gate T1 registry-path fixture")
	if err != nil {
		t.Fatalf("mission-reopen: create second task: %v", err)
	}
	second.SetState(task.StateExecuting)
	if err := second.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("mission-reopen: seed second completed: %v", err)
	}
	if err := reg.Update(ctx, second); err != nil {
		t.Fatalf("mission-reopen: persist second task: %v", err)
	}
	if err := reg.UpdateState(ctx, second.ID, task.StateExecuting); err != nil {
		t.Fatalf("Registry.UpdateState(completed -> executing) must be allowed once C4 lands, got: %v", err)
	}
	got, err := reg.Get(ctx, second.ID)
	if err != nil || got == nil {
		t.Fatalf("mission-reopen: get second task: %v", err)
	}
	if got.State != task.StateExecuting {
		t.Fatalf("second task state = %s, want executing", got.State)
	}
}

// ---------------------------------------------------------------------------
// TestTaskReopen_NonCompletedRejected (gate T2)
//
// Two halves:
//
//	a) Task.Reopen must ERROR on every non-completed state (executing,
//	   failed, cancelled, pending, planning, awaiting_approval, testing,
//	   rejected) and must not mutate the state.
//	b) The completed out-edge set is EXACTLY {executing} — asserted through
//	   exported behavior (SetStateChecked / Registry.UpdateState), which
//	   reads the unexported taskTransitions map: completed must reject
//	   transitions to every other state, and AllowedTransitionsText must
//	   advertise the reopen edge so error text across surfaces stays honest.
//
// RED: undefined: task.Reopen (compile).
// ---------------------------------------------------------------------------

func TestTaskReopen_NonCompletedRejected(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tasks.db")
	reg, err := task.NewRegistry(dbPath, nil, slog.New(slog.NewTextHandler(devNull{}, nil)))
	if err != nil {
		t.Fatalf("mission-reopen: new registry: %v", err)
	}
	defer reg.Close()
	ctx := context.Background()

	// (a) Reopen is accepted ONLY from completed.
	nonCompleted := []task.TaskState{
		task.StatePending,
		task.StatePlanning,
		task.StateAwaitingApproval,
		task.StateExecuting,
		task.StateTesting,
		task.StateFailed,
		task.StateRejected,
		task.StateCancelled,
	}
	for i, st := range nonCompleted {
		tk, err := reg.Create(ctx, "reopen-reject", "gate T2 fixture")
		if err != nil {
			t.Fatalf("mission-reopen: create fixture %d: %v", i, err)
		}
		// Direct seed via SetState — bypasses the edge table on purpose;
		// the fixture state itself is not under test.
		tk.SetState(st)
		if err := reg.Update(ctx, tk); err != nil {
			t.Fatalf("mission-reopen: persist fixture %d: %v", i, err)
		}
		fresh, err := reg.Get(ctx, tk.ID)
		if err != nil || fresh == nil {
			t.Fatalf("mission-reopen: get fixture %d: %v", i, err)
		}
		if err := fresh.Reopen("must be rejected from " + st.String()); err == nil {
			t.Fatalf("Reopen from %s must be rejected (C4: completed is the only legal source state)", st)
		}
		if fresh.State != st {
			t.Fatalf("rejected Reopen must not mutate state: %s -> %s", st, fresh.State)
		}
	}

	// (b) completed's ONLY out-edge is executing. SetStateChecked enforces
	// taskTransitions, so rejecting every other target (plus the C4 edge
	// being accepted — asserted in the allowed test) pins the exact shape.
	tk, err := reg.Create(ctx, "reopen-edge-shape", "gate T2 edge-shape fixture")
	if err != nil {
		t.Fatalf("mission-reopen: create edge-shape fixture: %v", err)
	}
	tk.SetState(task.StateExecuting)
	if err := tk.SetStateChecked(task.StateCompleted); err != nil {
		t.Fatalf("mission-reopen: seed edge-shape completed: %v", err)
	}
	for _, to := range []task.TaskState{
		task.StatePending,
		task.StatePlanning,
		task.StateAwaitingApproval,
		task.StateTesting,
		task.StateFailed,
		task.StateRejected,
		task.StateCancelled,
	} {
		// Fresh copy each probe so a hypothetical accepted edge can't leak.
		probe := *tk
		if err := probe.SetStateChecked(to); err == nil {
			t.Fatalf("completed -> %s must remain illegal (C4 adds EXACTLY the executing out-edge, no widening)", to)
		}
		if probe.State != task.StateCompleted {
			t.Fatalf("rejected SetStateChecked(completed -> %s) mutated state to %s", to, probe.State)
		}
	}
	// The positive edge on the same copy (guards against a test that only
	// ever saw rejections pass vacuously).
	if err := tk.SetStateChecked(task.StateExecuting); err != nil {
		t.Fatalf("completed -> executing must be legal once C4 lands: %v", err)
	}

	// The human-readable edge list (shipped verbatim on every transport's
	// error text) must name the reopen edge — the leaf 06 brief requires the
	// prose list to be updated with the map.
	if txt := task.AllowedTransitionsText(); !reopenEdgeAdvertised(txt) {
		t.Fatalf("AllowedTransitionsText must advertise the completed -> executing reopen edge once C4 lands; got: %q", txt)
	}
}

// reopenEdgeAdvertised reports whether the edge list names a completed ->
// executing edge in the shipped "<from> -> <targets>" prose shape, e.g.
// "completed -> executing".
func reopenEdgeAdvertised(text string) bool {
	for _, clause := range strings.Split(text, ";") {
		from, targets, ok := strings.Cut(strings.TrimSpace(clause), "->")
		if !ok {
			continue
		}
		if strings.TrimSpace(from) != "completed" {
			continue
		}
		for _, t := range strings.FieldsFunc(targets, func(r rune) bool { return r == '/' || r == ' ' }) {
			if t == "executing" {
				return true
			}
		}
	}
	return false
}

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

// openRW opens tasks.db read-write with the daemon's WAL + busy timeout DSN
// (internal/task/store.go) so the test seeds rows while the daemon serves.
func openRW(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("mission-reopen: open %s: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatalf("mission-reopen: ping %s: %v", path, err)
	}
	t.Cleanup(func() { db.Close() })
	return db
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

// hasReopenAuditEvidence accepts either a task-level transition row (step_id
// = task id — the Task-level reopen audit the daemon store has no writer for
// today, hence leaf 07's job) or a step-level row on any of the task's steps
// recording a completed -> executing edge.
func hasReopenAuditEvidence(t *testing.T, dbPath, taskID, origStepID string) bool {
	t.Helper()
	db := openRW(t, dbPath)
	rows, err := db.Query(`SELECT step_id, from_state, to_state, COALESCE(reason,'')
		FROM task_state_transitions
		WHERE step_id IN (?, ?)`, taskID, origStepID)
	if err != nil {
		t.Logf("mission-reopen: transition query: %v", err)
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var stepID, from, to, reason string
		if err := rows.Scan(&stepID, &from, &to, &reason); err != nil {
			continue
		}
		if from == "completed" && to == "executing" {
			return true
		}
		// Revision-step creation audit rows ("update"-reasoned or rejected
		// transitions) also count as an audit trail for the reopen event.
		if stepID != taskID && strings.Contains(reason, "MRREOPEN") {
			return true
		}
	}
	return false
}

// assertTaskTransitionRow queries task_state_transitions for the reopen edge
// carrying the reason. The step_id column is deliberately NOT pinned to a
// specific value: internal/task currently has NO task-level writer for this
// table (rows are keyed by step id today; leaf 06 owns introducing the
// task-reopen row — see Discovered issues), so the gate pins the edge +
// reason, the contract C4 actually freezes.
func assertTaskTransitionRow(t *testing.T, dbPath, taskID, from, to, reason string) {
	t.Helper()
	db := openRW(t, dbPath)
	rows, err := db.Query(`SELECT step_id, COALESCE(reason,'') FROM task_state_transitions
		WHERE from_state = ? AND to_state = ?`, from, to)
	if err != nil {
		t.Fatalf("mission-reopen: query transitions: %v", err)
	}
	defer rows.Close()
	var seen []string
	for rows.Next() {
		var sid, r string
		if err := rows.Scan(&sid, &r); err != nil {
			t.Fatalf("mission-reopen: scan transition: %v", err)
		}
		seen = append(seen, sid+"|"+r)
		if strings.Contains(r, reason) {
			return
		}
	}
	// Also accept a row keyed to the task id with a step-level shape
	// (reason may ride the Update-reason slot).
	if len(seen) == 0 {
		t.Fatalf("reopen wrote no task_state_transitions audit row for %s (%s -> %s)", taskID, from, to)
	}
	t.Fatalf("audit rows %v none carry the reopen reason %q", seen, reason)
}
