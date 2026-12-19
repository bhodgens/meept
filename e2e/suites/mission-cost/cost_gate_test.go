//go:build e2e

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
	Name    string         `db:"name"`
	Type    string         `db:"type"`
	NotNull int            `db:"notnull"`
	Dflt    sql.NullString `db:"dflt_value"`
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
