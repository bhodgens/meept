//go:build e2e && mission_cost_rollup_pending

// T3/T4 half of the mission-control-foundation T-G1 gate: the C2 rollup
// pins (metrics.CostRollup, Store.CostByGoal, Store.CostByTask) owned by
// leaf 03. Kept behind `mission_cost_rollup_pending` so the package
// compiles under plain `-tags e2e` once leaf 01 lands C1; leaf 03 lifts
// only the `&& mission_cost_rollup_pending` token on this file. The T1/T2
// helpers newCostStore and costTol live in cost_gate_test.go (same
// package, same build-conjunction requirement for shared helpers).

package mission_cost

import (
	"math"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
)

// --- T3/T4: C2 rollups (table-driven, incl. `since` windowing) ---------------

type gateCall struct {
	age                   time.Duration // timestamp = now - age
	provider, model, task string
	goal                  string
	cost                  float64
	sent                  int
	recv                  int
	isErr                 bool
}

func seed(store *metrics.Store, now time.Time, calls []gateCall) {
	for i, c := range calls {
		store.RecordLLMCall(metrics.LLMCallRecord{
			Timestamp:  now.Add(-c.age),
			Provider:   c.provider,
			ModelID:    c.model,
			AgentID:    "coder",
			TokensSent: c.sent,
			TokensRecv: c.recv,
			IsError:    c.isErr,
			CostUSD:    c.cost,
			TaskID:     c.task,
			GoalID:     c.goal,
			SpanID:     "gate2-span-" + itoa(i),
		})
	}
}

func itoa(i int) string {
	// tiny helper to avoid strconv import noise; spans just need to be unique
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// TestCostByGoal_RollupIncludesTaskless pins C2 CostByGoal: per-task
// entries within a goal, task-less (goal-only) rows as their own entry,
// other goals excluded, and `since` excluding older rows (T4).
func TestCostByGoal_RollupIncludesTaskless(t *testing.T) {
	now := time.Now()
	// Anchor `since` strictly between old and new rows so neither an
	// inclusive nor exclusive boundary comparison can vacuously pass.
	since := now.Add(-6 * time.Hour)

	cases := []struct {
		name  string
		calls []gateCall
		goal  string
		// wantByTask keyed by TaskID ("" = task-less goal-only entry)
		wantByTask map[string]metrics.CostRollup
		wantTotal  float64 // sum of entry costs
		wantCalls  int64
		wantErrors int64
	}{
		{
			name: "task-plus-taskless",
			calls: []gateCall{
				{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.5, sent: 100, recv: 10},
				{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.25, sent: 200, recv: 20},
				{provider: "p", model: "m1", task: "", goal: "g1", cost: 1.0, sent: 50, recv: 5, isErr: true},
			},
			goal: "g1",
			wantByTask: map[string]metrics.CostRollup{
				"t1": {TaskID: "t1", GoalID: "g1", CostUSD: 0.75, TokensSent: 300, TokensRecv: 30, Calls: 2, Errors: 0},
				"":   {TaskID: "", GoalID: "g1", CostUSD: 1.0, TokensSent: 50, TokensRecv: 5, Calls: 1, Errors: 1},
			},
			wantTotal:  1.75,
			wantCalls:  3,
			wantErrors: 1,
		},
		{
			name: "other-goal-excluded",
			calls: []gateCall{
				{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.5, sent: 100, recv: 10},
				{provider: "p", model: "m1", task: "", goal: "g1", cost: 1.0, sent: 50, recv: 5, isErr: true},
				{provider: "p", model: "m2", task: "t2", goal: "g2", cost: 9.9, sent: 900, recv: 90},
			},
			goal: "g1",
			wantByTask: map[string]metrics.CostRollup{
				"t1": {TaskID: "t1", GoalID: "g1", CostUSD: 0.5, TokensSent: 100, TokensRecv: 10, Calls: 1},
				"":   {TaskID: "", GoalID: "g1", CostUSD: 1.0, TokensSent: 50, TokensRecv: 5, Calls: 1, Errors: 1},
			},
			wantTotal:  1.5,
			wantCalls:  2,
			wantErrors: 1,
		},
		{
			name: "since-window", // T4: pre-since rows excluded entirely
			calls: []gateCall{
				{age: 24 * time.Hour, provider: "p", model: "m1", task: "t1", goal: "g1", cost: 100, sent: 999999},
				{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.5, sent: 100, recv: 10},
				{age: 24 * time.Hour, provider: "p", model: "m1", task: "", goal: "g1", cost: 100, isErr: true},
				{provider: "p", model: "m1", task: "", goal: "g1", cost: 1.0, sent: 50, recv: 5},
			},
			goal: "g1",
			wantByTask: map[string]metrics.CostRollup{
				"t1": {TaskID: "t1", GoalID: "g1", CostUSD: 0.5, TokensSent: 100, TokensRecv: 10, Calls: 1},
				"":   {TaskID: "", GoalID: "g1", CostUSD: 1.0, TokensSent: 50, TokensRecv: 5, Calls: 1},
			},
			wantTotal: 1.5,
			wantCalls: 2,
		},
		{
			name: "goal-with-no-calls",
			calls: []gateCall{
				{provider: "p", model: "m1", task: "t2", goal: "g2", cost: 9.9},
			},
			goal:       "g1",
			wantByTask: map[string]metrics.CostRollup{},
			wantTotal:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newCostStore(t)
			seed(store, now, tc.calls)

			got, err := store.CostByGoal(tc.goal, since)
			if err != nil {
				t.Fatalf("CostByGoal: %v", err)
			}
			if len(got) != len(tc.wantByTask) {
				t.Fatalf("entries = %d (%+v), want %d", len(got), got, len(tc.wantByTask))
			}
			var gotCalls, gotErrors int64
			var gotTotal float64
			for _, e := range got {
				w, ok := tc.wantByTask[e.TaskID]
				if !ok {
					t.Fatalf("unexpected entry for task %q: %+v", e.TaskID, e)
				}
				if e.GoalID != w.GoalID {
					t.Errorf("task %q: GoalID = %q, want %q", e.TaskID, e.GoalID, w.GoalID)
				}
				if math.Abs(e.CostUSD-w.CostUSD) > costTol {
					t.Errorf("task %q: CostUSD = %v, want %v", e.TaskID, e.CostUSD, w.CostUSD)
				}
				if e.TokensSent != w.TokensSent || e.TokensRecv != w.TokensRecv {
					t.Errorf("task %q: tokens = %d/%d, want %d/%d",
						e.TaskID, e.TokensSent, e.TokensRecv, w.TokensSent, w.TokensRecv)
				}
				if e.Calls != w.Calls || e.Errors != w.Errors {
					t.Errorf("task %q: calls/errors = %d/%d, want %d/%d",
						e.TaskID, e.Calls, e.Errors, w.Calls, w.Errors)
				}
				gotTotal += e.CostUSD
				gotCalls += e.Calls
				gotErrors += e.Errors
			}
			if math.Abs(gotTotal-tc.wantTotal) > costTol {
				t.Errorf("total cost = %v, want %v", gotTotal, tc.wantTotal)
			}
			if gotCalls != tc.wantCalls {
				t.Errorf("total calls = %d, want %d", gotCalls, tc.wantCalls)
			}
			if gotErrors != tc.wantErrors {
				t.Errorf("total errors = %d, want %d", gotErrors, tc.wantErrors)
			}
		})
	}
}

// TestCostByTask pins C2 CostByTask: a single rollup for one task across
// its calls, task-less rows of the same goal excluded, error counting, and
// `since` windowing (T4).
func TestCostByTask(t *testing.T) {
	now := time.Now()
	since := now.Add(-6 * time.Hour)

	store := newCostStore(t)
	seed(store, now, []gateCall{
		{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.5, sent: 100, recv: 10},
		{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.25, sent: 200, recv: 20, isErr: true},
		{provider: "p", model: "m1", task: "t1", goal: "g1", cost: 0.75, sent: 300, recv: 30},
		// same goal, task-less: must NOT appear in the task rollup
		{provider: "p", model: "m1", task: "", goal: "g1", cost: 1.0, sent: 50, recv: 5},
		// other task: excluded
		{provider: "p", model: "m2", task: "t2", goal: "g2", cost: 9.9, sent: 900, recv: 90},
		// t1 outside the window: excluded by since (T4)
		{age: 24 * time.Hour, provider: "p", model: "m1", task: "t1", goal: "g1", cost: 100, sent: 999999, isErr: true},
	})

	got, err := store.CostByTask("t1", since)
	if err != nil {
		t.Fatalf("CostByTask: %v", err)
	}
	if got.TaskID != "t1" || got.GoalID != "g1" {
		t.Errorf("ids = %q/%q, want t1/g1", got.TaskID, got.GoalID)
	}
	if math.Abs(got.CostUSD-1.5) > costTol {
		t.Errorf("CostUSD = %v, want 1.5", got.CostUSD)
	}
	if got.TokensSent != 600 || got.TokensRecv != 60 {
		t.Errorf("tokens = %d/%d, want 600/60", got.TokensSent, got.TokensRecv)
	}
	if got.Calls != 3 {
		t.Errorf("Calls = %d, want 3", got.Calls)
	}
	if got.Errors != 1 {
		t.Errorf("Errors = %d, want 1", got.Errors)
	}
}
