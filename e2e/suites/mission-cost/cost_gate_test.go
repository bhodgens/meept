//go:build e2e && mission_cost_pending

// Package mission_cost holds the T-G1 gate pins for the
// mission-control-foundation cost contracts (master.md C1/C2):
//
//	C1 — llm_calls gains cost_usd REAL NOT NULL DEFAULT 0,
//	     task_id / goal_id TEXT NOT NULL DEFAULT '' (+indexes
//	     idx_llm_calls_goal, idx_llm_calls_task), and LLMCallRecord gains
//	     CostUSD float64 / TaskID string / GoalID string.
//	C2 — CostRollup + (s *Store) CostByGoal / CostByTask windowed rollups.
//
// These are store-level probes: they open a temp-dir metrics.Store
// directly (house style of the model-rating suite) instead of booting the
// daemon, because the contracts pin the storage layer itself. The suite is
// RED until the cost leaves land C1/C2 — TestLLMCallsSchema_HasCostTaskGoal
// fails on the missing columns, and the remaining tests fail to compile on
// exactly the pinned C1 fields / C2 symbols. No stubs here: the names below
// ARE the contract.
package mission_cost

import (
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
)

const costTol = 1e-9

// newCostStore builds a fresh temp-dir metrics.Store (mirrors
// internal/metrics newTestStore: BatchSize 1, background flush parked —
// llm_calls writes are direct inserts).
func newCostStore(t *testing.T) *metrics.Store {
	t.Helper()
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// --- T1: schema probe -------------------------------------------------------

type llmCallColumnInfo struct {
	Name    string `db:"name"`
	Type    string `db:"type"`
	NotNull int    `db:"notnull"`
	Dflt    sql.NullString
}

// TestLLMCallsSchema_HasCostTaskGoal pins C1 on a fresh store: the three
// llm_calls columns exist, NOT NULL, with DEFAULT 0 / ” semantics, plus
// the two rollup indexes.
func TestLLMCallsSchema_HasCostTaskGoal(t *testing.T) {
	store := newCostStore(t)

	var cols []llmCallColumnInfo
	if err := store.DB().Select(&cols,
		`SELECT name, type, "notnull", dflt_value FROM pragma_table_info('llm_calls') ORDER BY cid`); err != nil {
		t.Fatal(err)
	}
	byName := map[string]llmCallColumnInfo{}
	for _, c := range cols {
		byName[c.Name] = c
	}

	want := []struct {
		col      string
		typ      string
		dfltWant string // exact match, or "<empty>" = SQL empty-string literal
	}{
		{"cost_usd", "REAL", "0"},
		{"task_id", "TEXT", "<empty>"},
		{"goal_id", "TEXT", "<empty>"},
	}
	for _, w := range want {
		c, ok := byName[w.col]
		if !ok {
			t.Fatalf("llm_calls missing column %q; have %v", w.col, len(byName))
		}
		if !strings.EqualFold(c.Type, w.typ) {
			t.Errorf("column %s: type = %q, want %s", w.col, c.Type, w.typ)
		}
		if c.NotNull != 1 {
			t.Errorf("column %s: NOT NULL constraint missing", w.col)
		}
		if !c.Dflt.Valid {
			t.Errorf("column %s: DEFAULT missing (contract pins NOT NULL DEFAULT)", w.col)
		} else if w.dfltWant == "<empty>" {
			if strings.Trim(c.Dflt.String, "'\"") != "" {
				t.Errorf("column %s: DEFAULT = %q, want empty string", w.col, c.Dflt.String)
			}
		} else if c.Dflt.String != w.dfltWant {
			t.Errorf("column %s: DEFAULT = %q, want %q", w.col, c.Dflt.String, w.dfltWant)
		}
	}

	var idx []string
	if err := store.DB().Select(&idx,
		`SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='llm_calls'`); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, n := range idx {
		have[n] = true
	}
	for _, n := range []string{"idx_llm_calls_goal", "idx_llm_calls_task"} {
		if !have[n] {
			t.Errorf("llm_calls missing index %q; have %v", n, idx)
		}
	}
}

// --- T2: RecordLLMCall round-trip -------------------------------------------

// TestRecordLLMCall_PersistsCostTaskGoal pins C1 end-to-end through the
// real write path: fields set on LLMCallRecord must land in the row, and
// unset fields must persist as the 0/"" defaults.
func TestRecordLLMCall_PersistsCostTaskGoal(t *testing.T) {
	store := newCostStore(t)
	now := time.Now()

	type row struct {
		CostUSD float64 `db:"cost_usd"`
		TaskID  string  `db:"task_id"`
		GoalID  string  `db:"goal_id"`
	}

	cases := []struct {
		name   string
		spanID string
		rec    metrics.LLMCallRecord
		want   row
	}{
		{
			name:   "populated",
			spanID: "gate-span-set",
			rec: metrics.LLMCallRecord{
				Timestamp: now, Provider: "prov-a", ModelID: "m1", AgentID: "coder",
				TokensSent: 100, TokensRecv: 10,
				CostUSD: 0.5, TaskID: "t1", GoalID: "g1",
			},
			want: row{CostUSD: 0.5, TaskID: "t1", GoalID: "g1"},
		},
		{
			name:   "zero-values",
			spanID: "gate-span-zero",
			rec: metrics.LLMCallRecord{
				Timestamp: now, Provider: "prov-a", ModelID: "m1", AgentID: "coder",
				TokensSent: 50, TokensRecv: 5,
			},
			want: row{CostUSD: 0, TaskID: "", GoalID: ""},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := tc.rec
			rec.SpanID = tc.spanID
			store.RecordLLMCall(rec)

			var got row
			if err := store.DB().Get(&got,
				`SELECT cost_usd, task_id, goal_id FROM llm_calls WHERE span_id = ?`, tc.spanID); err != nil {
				t.Fatalf("row not readable: %v", err)
			}
			if math.Abs(got.CostUSD-tc.want.CostUSD) > costTol {
				t.Errorf("cost_usd = %v, want %v", got.CostUSD, tc.want.CostUSD)
			}
			if got.TaskID != tc.want.TaskID || got.GoalID != tc.want.GoalID {
				t.Errorf("task/goal = %q/%q, want %q/%q",
					got.TaskID, got.GoalID, tc.want.TaskID, tc.want.GoalID)
			}
		})
	}
}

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
