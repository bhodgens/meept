package daemon

// budget_trip_rpc.go — issue #290 daemon wiring: the two seams the
// attention feed's per-goal budget-cap source reads (rpc.AttentionDeps
// .GoalBudgetCaps / .GoalSpend), installed inside registerAttentionRPC.
// internal/rpc cannot import internal/employee (cycle rule), so the
// reads live here as plain SQL over the stores' DB handles.
//
// LAYERING: GoalBudgetCaps is one bounded SELECT over employee_goals
// (the cap column #290 added); GoalSpend is ONE aggregate GROUP BY
// query over llm_calls — the same rows the C2 CostByGoal fold reads
// (SUM(cost_usd) over ALL rows of the goal, including error rows and
// task-less rows, exactly what the rollup's cost_usd sums), never one
// query per goal. Each seam is nil-safe on its store: an unwired store
// leaves the closure nil and the kind degrades to absent, never a boot
// failure.

import (
	"context"
	"database/sql"

	"github.com/bhodgens/meept/internal/rpc"
	"github.com/jmoiron/sqlx"
)

// goalBudgetCapsReader returns the per-goal USD caps from the goal
// store: goal id -> cap, for every row with budget_cap_usd > 0. Nil
// db => nil (the kind degrades to absent, never an error).
func goalBudgetCapsReader(goalDB *sql.DB) func(ctx context.Context) (map[string]float64, error) {
	if goalDB == nil {
		return nil
	}
	return func(ctx context.Context) (map[string]float64, error) {
		rows, err := goalDB.QueryContext(ctx,
			`SELECT id, budget_cap_usd FROM employee_goals WHERE budget_cap_usd IS NOT NULL AND budget_cap_usd > 0`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		caps := make(map[string]float64)
		for rows.Next() {
			var id string
			var capUSD sql.NullFloat64
			if err := rows.Scan(&id, &capUSD); err != nil {
				return nil, err
			}
			if id != "" && capUSD.Valid && capUSD.Float64 > 0 {
				caps[id] = capUSD.Float64
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return caps, nil
	}
}

// goalSpendReader returns each goal's spent USD total over the metrics
// ledger (ONE aggregate GROUP BY over llm_calls — the same rows the C2
// CostByGoal fold sums: error rows included, task-less rows included).
// Nil db => nil (kind absent).
func goalSpendReader(metricsDB *sqlx.DB) func(ctx context.Context) ([]rpc.GoalSpendEntry, error) {
	if metricsDB == nil {
		return nil
	}
	return func(ctx context.Context) ([]rpc.GoalSpendEntry, error) {
		rows, err := metricsDB.QueryContext(ctx,
			`SELECT goal_id, COALESCE(SUM(cost_usd), 0) FROM llm_calls
			 WHERE goal_id IS NOT NULL AND goal_id <> ''
			 GROUP BY goal_id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := make([]rpc.GoalSpendEntry, 0, 8)
		for rows.Next() {
			var goalID string
			var spent float64
			if err := rows.Scan(&goalID, &spent); err != nil {
				return nil, err
			}
			if goalID == "" {
				continue
			}
			out = append(out, rpc.GoalSpendEntry{GoalID: goalID, SpentUSD: spent})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return out, nil
	}
}
