package rpc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/task"
)

// Issue #291 pins (owner ask 2026-12-19): the OW-C1 rollup gains additive
// per_task / per_plan USD maps over the goal's llm_calls; per-plan groups
// through plans.task_id. Byte-compatibility posture: the summary fields
// (cost_usd/tokens_sent/tokens_recv/calls/errors) keep their frozen keys,
// and a goal with no attributed rows emits NO breakdown keys (omitempty).
//
// RED-proof: before GoalGraphRollup gained PerTask/PerPlan this file
// failed to COMPILE (unknown field) — it cannot pass vacuously against a
// pre-change tree.

type missionsFixture struct {
	handler  *ProjectMissionsHandler
	tasks    *task.Store
	plans    *plan.SQLiteStore
	metrics  *metrics.Store
	closeAll func()
}

func newMissionsFixture(t *testing.T) *missionsFixture {
	t.Helper()
	dir := t.TempDir()
	tasks, err := task.NewStore(filepath.Join(dir, "tasks.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	plans, err := plan.NewSQLiteStore(filepath.Join(dir, "plans.db"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("plan store: %v", err)
	}
	mstore, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(dir, "metrics.db"),
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	f := &missionsFixture{
		tasks:   tasks,
		plans:   plans,
		metrics: mstore,
	}
	f.handler = NewProjectMissionsHandler(ProjectMissionsDeps{
		GetGoal: func(_ context.Context, goalID string) (*GoalGraphNode, error) {
			if goalID == "" {
				return nil, nil
			}
			return &GoalGraphNode{
				ID: goalID, EmployeeID: "e-291", State: "active",
				Objective: "291 fixture goal", AutonomyTier: "tier-2",
				Health: "ok", MaxRounds: 5,
			}, nil
		},
		ListGoalIDs: func(_ context.Context) ([]string, error) { return nil, nil },
		TasksDB:     func() *sql.DB { return tasks.DB() },
		PlansDB:     func() *sql.DB { return plans.DB() },
		Metrics:     mstore,
	})
	f.closeAll = func() {
		_ = tasks.Close()
		_ = plans.Close()
		_ = mstore.Close()
	}
	return f
}

// seed291Task inserts a goal-attributed task row (raw SQL: the fixture
// needs exactly the columns the OW-C1 join reads).
func seed291Task(t *testing.T, f *missionsFixture, taskID, goalID string) {
	t.Helper()
	now := "2026-12-18T00:00:00Z"
	_, err := f.tasks.DB().Exec(
		`INSERT INTO tasks (id, name, state, created_at, updated_at, goal_id, assigned_agent) VALUES (?, 'seed', 'executing', ?, ?, ?, '')`,
		taskID, now, now, goalID,
	)
	if err != nil {
		t.Fatalf("seed task %s: %v", taskID, err)
	}
}

// seed291Plan inserts a plan row linking a task (plans.task_id).
func seed291Plan(t *testing.T, f *missionsFixture, planID, taskID, goalID string) {
	t.Helper()
	_, err := f.plans.DB().Exec(
		`INSERT INTO plans (id, title, file_path, state, task_id, goal_id, created_at, updated_at)
		 VALUES (?, '291 plan', 'p.md', 'planning', ?, ?, '2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`,
		planID, taskID, goalID,
	)
	if err != nil {
		t.Fatalf("seed plan %s: %v", planID, err)
	}
}

// seed291Call inserts one attributed llm_calls row.
func seed291Call(t *testing.T, f *missionsFixture, taskID, goalID string, cost float64) {
	t.Helper()
	span := fmt.Sprintf("ovw-291-%s-%d", taskID, time.Now().UnixNano())
	_, err := f.metrics.DB().Exec(
		`INSERT INTO llm_calls (provider, model_id, tokens_sent, tokens_received, error, span_id, cost_usd, task_id, goal_id, timestamp)
		 VALUES ('t291', 'm-291', 100, 50, 0, ?, ?, ?, ?, ?)`,
		span, cost, taskID, goalID, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		t.Fatalf("seed llm_call %s: %v", span, err)
	}
}

// rollup291 calls project.missions all-scope and returns the mission's
// rollup block JSON.
func rollup291(t *testing.T, f *missionsFixture) map[string]any {
	t.Helper()
	raw := json.RawMessage(`{"project_id": ""}`)
	res, err := f.handler.handleProjectMissions(context.Background(), raw)
	if err != nil {
		t.Fatalf("project.missions: %v", err)
	}
	resp, ok := res.(*ProjectMissionsResponse)
	if !ok {
		t.Fatalf("result shape = %T", res)
	}
	if len(resp.Missions) != 1 {
		t.Fatalf("missions len = %d, want 1", len(resp.Missions))
	}
	enc, err := json.Marshal(resp.Missions[0].Rollup)
	if err != nil {
		t.Fatalf("marshal rollup: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(enc, &m); err != nil {
		t.Fatalf("unmarshal rollup: %v", err)
	}
	return m
}

func approxCost(t *testing.T, v any) float64 {
	t.Helper()
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("cost value %v not a number", v)
	}
	return n
}

func TestMissionsRollup_PerTaskPerPlan(t *testing.T) {
	f := newMissionsFixture(t)
	defer f.closeAll()

	const goal = "g-291"
	seed291Task(t, f, "t-a", goal)
	seed291Task(t, f, "t-b", goal)
	// One plan row carrying BOTH task links isn't expressible
	// (plans.task_id is a single column), so two plans own one task each;
	// per_plan keys stay distinct and the totals still fold to ~2.00.
	seed291Plan(t, f, "p-1", "t-a", goal)
	seed291Plan(t, f, "p-2", "t-b", goal)
	seed291Call(t, f, "t-a", goal, 1.25)
	seed291Call(t, f, "t-b", goal, 0.75)

	m := rollup291(t, f)

	// Summary stays byte-compatible: the frozen five keys only, correct
	// totals (1.25 + 0.75 = 2.00).
	for _, key := range []string{"cost_usd", "tokens_sent", "tokens_recv", "calls", "errors"} {
		if _, ok := m[key]; !ok {
			t.Errorf("summary key %q missing from rollup %v", key, m)
		}
	}
	if got := approxCost(t, m["cost_usd"]); got < 1.99 || got > 2.01 {
		t.Errorf("summary cost_usd = %v, want ~2.00", m["cost_usd"])
	}

	// per_task: two tasks, exact USD each.
	perTask, ok := m["per_task"].(map[string]any)
	if !ok {
		t.Fatalf("per_task missing or wrong shape: %v", m["per_task"])
	}
	if len(perTask) != 2 {
		t.Errorf("per_task len = %d (%v), want 2", len(perTask), perTask)
	}
	if c := approxCost(t, perTask["t-a"]); c < 1.24 || c > 1.26 {
		t.Errorf("per_task[t-a] = %v, want ~1.25", perTask["t-a"])
	}
	if c := approxCost(t, perTask["t-b"]); c < 0.74 || c > 0.76 {
		t.Errorf("per_task[t-b] = %v, want ~0.75", perTask["t-b"])
	}

	// per_plan: each task rides its own plan, so per_plan mirrors
	// per_task keyed by plan id (p-1 ~1.25, p-2 ~0.75).
	perPlan, ok := m["per_plan"].(map[string]any)
	if !ok {
		t.Fatalf("per_plan missing or wrong shape: %v", m["per_plan"])
	}
	if len(perPlan) != 2 {
		t.Errorf("per_plan len = %d (%v), want 2", len(perPlan), perPlan)
	}
	if c := approxCost(t, perPlan["p-1"]); c < 1.24 || c > 1.26 {
		t.Errorf("per_plan[p-1] = %v, want ~1.25", perPlan["p-1"])
	}
	if c := approxCost(t, perPlan["p-2"]); c < 0.74 || c > 0.76 {
		t.Errorf("per_plan[p-2] = %v, want ~0.75", perPlan["p-2"])
	}
}

// TestMissionsRollup_PerTaskIsolation pins the scoping rule: llm_calls
// rows of OTHER goals must not leak into this goal's breakdown maps.
func TestMissionsRollup_PerTaskIsolation(t *testing.T) {
	f := newMissionsFixture(t)
	defer f.closeAll()

	seed291Task(t, f, "t-mine", "g-mine")
	seed291Task(t, f, "t-other", "g-other")
	seed291Plan(t, f, "p-mine", "t-mine", "g-mine")
	seed291Call(t, f, "t-mine", "g-mine", 0.50)
	seed291Call(t, f, "t-other", "g-other", 9.99)

	m := rollup291(t, f)
	if got := approxCost(t, m["cost_usd"]); got < 0.49 || got > 0.51 {
		t.Fatalf("summary cost_usd = %v, want ~0.50 (other-goal rows must not leak)", m["cost_usd"])
	}
	perTask := m["per_task"].(map[string]any)
	if _, leaked := perTask["t-other"]; leaked {
		t.Errorf("per_task contains another goal's task: %v", perTask)
	}
	if c := approxCost(t, perTask["t-mine"]); c < 0.49 || c > 0.51 {
		t.Errorf("per_task[t-mine] = %v, want ~0.50", perTask["t-mine"])
	}
	perPlan := m["per_plan"].(map[string]any)
	if _, leaked := perPlan["p-mine"]; !leaked {
		t.Errorf("per_plan missing the owning plan: %v", perPlan)
	}
}

// TestMissionsRollup_BreakdownOmitEmpty pins the byte-compat posture: a
// goal with NO attributed llm_calls emits no per_task/per_plan keys at
// all — consumers pinning the legacy rollup shape keep parsing.
func TestMissionsRollup_BreakdownOmitEmpty(t *testing.T) {
	f := newMissionsFixture(t)
	defer f.closeAll()

	// The goal is discoverable only through the plans join, so the plan
	// row is required; its task link stays NULL (plans.task_id is
	// nullable) and the task carries no llm_calls.
	if _, err := f.plans.DB().Exec(
		`INSERT INTO plans (id, title, file_path, state, task_id, goal_id, created_at, updated_at)
		 VALUES ('p-quiet', 'quiet plan', 'q.md', 'planning', NULL, 'g-quiet', '2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`,
	); err != nil {
		t.Fatalf("seed quiet plan: %v", err)
	}
	seed291Task(t, f, "t-quiet", "g-quiet")
	m := rollup291(t, f)
	for _, key := range []string{"per_task", "per_plan"} {
		if _, present := m[key]; present {
			t.Errorf("%s emitted on a call-less goal: %v (want omitempty absence)", key, m)
		}
	}
	want := []string{"calls", "cost_usd", "errors", "tokens_recv", "tokens_sent"}
	for _, key := range want {
		if _, ok := m[key]; !ok {
			t.Errorf("summary key %q missing on legacy shape: %v", key, m)
		}
	}
}
