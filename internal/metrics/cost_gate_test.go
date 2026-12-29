package metrics

// 04-cost-usage TEST-GATE T4 (master GC6; branch contract C-D3; plan leaf
// 00T-cost-usage-tests.md, leaf 03).
//
// C-D3: metrics.db llm_calls gains additive columns
//
//	cost_status TEXT NOT NULL DEFAULT 'unknown'  // estimated|provider_reported|unpriced|unknown
//	cost_source TEXT NOT NULL DEFAULT ''         // models_json5|provider|none
//
// LLMCallRecord gains CostStatus/CostSource and RecordLLMCall persists them.
// Rollup: /api/v1/usage/rollup attributes plan spend via llm_calls.task_id ->
// plans.task_id and via plans.source_session -> llm_calls.session_id;
// CostByTask/CostByGoal return real non-zero sums once ids are populated.
//
// RED reason: llm_calls has no cost_status/cost_source columns and
// LLMCallRecord has no CostStatus/CostSource fields.
// GREEN path: additive migration + record fields + persistence; rollup
// attribution returns the fixture plan/goal sums.

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/jmoiron/sqlx"
)

// sfCostMetricsStore builds a temp metrics store and an independent sqlx
// sidecar on the same database file for raw column assertions.
func sfCostMetricsStore(t *testing.T) (*Store, *sqlx.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "metrics.db")
	store, err := NewStore(&StoreConfig{
		DatabasePath:  dbPath,
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	db, err := sqlx.Connect("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sidecar: %v", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatalf("sidecar busy_timeout: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return store, db
}

// sfCostColumnRow is one PRAGMA table_info row. CID and PK are scanned even
// though only Name/Type/NotNull/Dflt are asserted: sqlx StructScan requires
// every column of the result set to map to a destination field.
type sfCostColumnRow struct {
	CID     int            `db:"cid"`
	Name    string         `db:"name"`
	Type    string         `db:"type"`
	NotNull int            `db:"notnull"`
	Dflt    sql.NullString `db:"dflt_value"`
	PK      int            `db:"pk"`
}

// TestGateCost_Columns pins the additive llm_calls columns and their exact
// names/types/defaults/not-null posture.
func TestGateCost_Columns(t *testing.T) {
	_, db := sfCostMetricsStore(t)

	var cols []sfCostColumnRow
	if err := db.Select(&cols, `PRAGMA table_info(llm_calls)`); err != nil {
		t.Fatalf("PRAGMA table_info(llm_calls): %v", err)
	}
	byName := map[string]sfCostColumnRow{}
	for _, c := range cols {
		byName[c.Name] = c
	}

	cs, ok := byName["cost_status"]
	if !ok {
		t.Fatalf("llm_calls missing additive column cost_status (columns: %v)", keysOfCostColumns(byName))
	}
	if !strings.EqualFold(cs.Type, "TEXT") {
		t.Errorf("cost_status type = %q, want TEXT", cs.Type)
	}
	if cs.NotNull != 1 {
		t.Errorf("cost_status NOT NULL = %d, want 1", cs.NotNull)
	}
	if !cs.Dflt.Valid || !strings.Contains(cs.Dflt.String, "unknown") {
		t.Errorf("cost_status default = %+v, want 'unknown'", cs.Dflt)
	}

	src, ok := byName["cost_source"]
	if !ok {
		t.Fatalf("llm_calls missing additive column cost_source (columns: %v)", keysOfCostColumns(byName))
	}
	if !strings.EqualFold(src.Type, "TEXT") {
		t.Errorf("cost_source type = %q, want TEXT", src.Type)
	}
	if src.NotNull != 1 {
		t.Errorf("cost_source NOT NULL = %d, want 1", src.NotNull)
	}
	if !src.Dflt.Valid || strings.Trim(src.Dflt.String, "'") != "" {
		t.Errorf("cost_source default = %+v, want ''", src.Dflt)
	}
}

func keysOfCostColumns(m map[string]sfCostColumnRow) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestGateCost_ProvenancePersistence: LLMCallRecord.CostStatus/CostSource
// round-trip to the raw columns for every contract enum/source pair.
func TestGateCost_ProvenancePersistence(t *testing.T) {
	store, db := sfCostMetricsStore(t)

	cases := []struct {
		status string
		source string
	}{
		{"estimated", "models_json5"},
		{"provider_reported", "provider"},
		{"unpriced", "none"},
		{"unknown", "none"},
	}
	now := time.Now()
	for i, tc := range cases {
		modelID := "model-" + tc.status
		store.RecordLLMCall(LLMCallRecord{
			Timestamp:  now,
			Provider:   "prov",
			ModelID:    modelID,
			SessionID:  "session-prov",
			TokensSent: 10,
			TokensRecv: 5,
			CostUSD:    0.01,
			CostStatus: tc.status,
			CostSource: tc.source,
		})

		var got struct {
			CostStatus string `db:"cost_status"`
			CostSource string `db:"cost_source"`
		}
		var err error
		deadline := time.Now().Add(2 * time.Second)
		for {
			err = db.Get(&got, `SELECT cost_status, cost_source FROM llm_calls WHERE model_id = ?`, modelID)
			if err == nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("case %d (%s): read llm_calls: %v", i, tc.status, err)
		}
		if got.CostStatus != tc.status {
			t.Errorf("case %d: cost_status = %q, want %q", i, got.CostStatus, tc.status)
		}
		if got.CostSource != tc.source {
			t.Errorf("case %d: cost_source = %q, want %q", i, got.CostSource, tc.source)
		}
	}
}

// TestGatePlanRollupAttribution: fixture llm_calls rows attribute non-zero
// plan spend by task arm and by canonical session arm, and goal/task rollups
// return the fixture sums.
func TestGatePlanRollupAttribution(t *testing.T) {
	store, _ := sfCostMetricsStore(t)
	now := time.Now()
	rows := []LLMCallRecord{
		// plan-a task arm
		{Timestamp: now, Provider: "p", ModelID: "m", SessionID: "session-1", TaskID: "task-plan-a",
			TokensSent: 100, TokensRecv: 20, CostUSD: 0.5,
			CostStatus: "estimated", CostSource: "models_json5"},
		// plan-b session arm (no task attribution; canonical session id)
		{Timestamp: now, Provider: "p", ModelID: "m", SessionID: "session-plan-b",
			TokensSent: 40, TokensRecv: 10, CostUSD: 0.25,
			CostStatus: "estimated", CostSource: "models_json5"},
		// goal-attributed task row
		{Timestamp: now, Provider: "p", ModelID: "m", SessionID: "session-1",
			TaskID: "task-goal-1", GoalID: "goal-9",
			TokensSent: 60, TokensRecv: 0, CostUSD: 0.125,
			CostStatus: "estimated", CostSource: "models_json5"},
	}
	for _, r := range rows {
		store.RecordLLMCall(r)
	}

	refs := []PlanRef{
		{PlanID: "plan-a", TaskID: "task-plan-a"},
		{PlanID: "plan-b", SessionID: "session-plan-b"},
		{PlanID: "plan-c"},
	}
	rollup, err := store.PlanUsageRollup(context.Background(), refs, 7)
	if err != nil {
		t.Fatalf("PlanUsageRollup: %v", err)
	}
	byPlan := map[string]PlanUsageRollup{}
	for _, p := range rollup.Plans {
		byPlan[p.PlanID] = p
	}

	if p := byPlan["plan-a"]; p.Tokens != 120 || math.Abs(p.CostUSD-0.5) > 1e-9 {
		t.Errorf("plan-a rollup = {tokens:%d cost:%v}, want {120 0.5}", p.Tokens, p.CostUSD)
	}
	if p := byPlan["plan-b"]; p.Tokens != 50 || math.Abs(p.CostUSD-0.25) > 1e-9 {
		t.Errorf("plan-b rollup = {tokens:%d cost:%v}, want {50 0.25}", p.Tokens, p.CostUSD)
	}
	if p := byPlan["plan-b"]; p.ViaSessionTokens != 50 || math.Abs(p.ViaSessionCostUSD-0.25) > 1e-9 {
		t.Errorf("plan-b via-session = {tokens:%d cost:%v}, want {50 0.25}", p.ViaSessionTokens, p.ViaSessionCostUSD)
	}
	if p := byPlan["plan-c"]; p.Tokens != 0 || p.CostUSD != 0 {
		t.Errorf("plan-c rollup = {tokens:%d cost:%v}, want zero", p.Tokens, p.CostUSD)
	}
	if rollup.Totals.Tokens != 230 || math.Abs(rollup.Totals.CostUSD-0.875) > 1e-9 {
		t.Errorf("rollup totals = {tokens:%d cost:%v}, want {230 0.875}", rollup.Totals.Tokens, rollup.Totals.CostUSD)
	}

	since := now.Add(-time.Hour)
	goalRows, err := store.CostByGoal("goal-9", since)
	if err != nil {
		t.Fatalf("CostByGoal: %v", err)
	}
	var goalCalls int64
	var goalCost float64
	for _, gr := range goalRows {
		goalCalls += gr.Calls
		goalCost += gr.CostUSD
	}
	if goalCalls != 1 || math.Abs(goalCost-0.125) > 1e-9 {
		t.Errorf("CostByGoal(goal-9) = {calls:%d cost:%v}, want {1 0.125}", goalCalls, goalCost)
	}
	taskRoll, err := store.CostByTask("task-goal-1", since)
	if err != nil {
		t.Fatalf("CostByTask: %v", err)
	}
	if taskRoll.Calls != 1 || math.Abs(taskRoll.CostUSD-0.125) > 1e-9 {
		t.Errorf("CostByTask(task-goal-1) = {calls:%d cost:%v}, want {1 0.125}", taskRoll.Calls, taskRoll.CostUSD)
	}
}
