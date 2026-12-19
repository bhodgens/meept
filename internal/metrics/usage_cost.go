// Package metrics: windowed mission-control cost rollups (contract C2)
// over the append-only llm_calls ledger.
//
// CostByGoal folds a goal's calls into one entry per task plus a separate
// entry for the goal's task-less (goal-only) rows; CostByTask aggregates a
// single task. Both are bounded below by `since` using the same byte-wise
// RFC3339 comparison as the existing windowed usage queries (RecordLLMCall
// stores timestamps as ts.UTC().Format(time.RFC3339), so a UTC-formatted
// bound compares correctly without a date function).
package metrics

import (
	"fmt"
	"time"
)

// CostRollup is one aggregate row of a mission-control cost rollup: the
// spend and call counts of llm_calls rows grouped under a single task
// within a goal (CostByGoal entries), or of one task overall (CostByTask).
// The JSON tags are the frozen C2 contract surface consumed by the API
// layer; TaskID is "" on the task-less (goal-only) entry.
type CostRollup struct {
	TaskID     string  `json:"task_id"`
	GoalID     string  `json:"goal_id"`
	CostUSD    float64 `json:"cost_usd"`
	TokensSent int64   `json:"tokens_sent"`
	TokensRecv int64   `json:"tokens_received"`
	Calls      int64   `json:"calls"`
	Errors     int64   `json:"errors"`
}

// costByGoalTasksQuery aggregates the task-attributed rows of one goal in
// the [since, now] window, grouped per task. goal_id is constant across
// each group (WHERE goal_id = ?), so MAX(goal_id) just reads it back.
// ORDER BY task_id keeps the list deterministic.
const costByGoalTasksQuery = `
SELECT task_id,
       MAX(goal_id)                      AS goal_id,
       COALESCE(SUM(cost_usd), 0)        AS cost_usd,
       COALESCE(SUM(tokens_sent), 0)     AS tokens_sent,
       COALESCE(SUM(tokens_received), 0) AS tokens_received,
       COUNT(*)                          AS calls,
       COALESCE(SUM(error), 0)           AS errors
FROM llm_calls
WHERE goal_id = ? AND task_id != '' AND timestamp >= ?
GROUP BY task_id
ORDER BY task_id`

// costByGoalTasklessQuery folds the goal's task-less rows (empty task_id,
// valid goal-only attributions) into one aggregate. The query is an
// ungrouped aggregate, so it always yields exactly one row; Calls == 0
// means the goal had no task-less rows in the window and no entry is
// appended.
const costByGoalTasklessQuery = `
SELECT COALESCE(MAX(goal_id), ''),
       COALESCE(SUM(cost_usd), 0),
       COALESCE(SUM(tokens_sent), 0),
       COALESCE(SUM(tokens_received), 0),
       COUNT(*),
       COALESCE(SUM(error), 0)
FROM llm_calls
WHERE goal_id = ? AND task_id = '' AND timestamp >= ?`

// CostByGoal reports the C2 per-goal cost rollup: one entry per task that
// made calls for goalID at or after since, plus a separate entry (TaskID
// "") folding the goal's task-less rows. Rows of other goals are excluded;
// a goal with no calls in the window yields an empty (len 0, non-nil)
// slice, not an error.
func (s *Store) CostByGoal(goalID string, since time.Time) ([]CostRollup, error) {
	out := []CostRollup{}
	if s.db == nil {
		return out, nil
	}
	bound := since.UTC().Format(time.RFC3339)

	rows, err := s.db.Query(costByGoalTasksQuery, goalID, bound)
	if err != nil {
		return nil, fmt.Errorf("cost rollup by goal %q: %w", goalID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var r CostRollup
		if err := rows.Scan(&r.TaskID, &r.GoalID, &r.CostUSD, &r.TokensSent,
			&r.TokensRecv, &r.Calls, &r.Errors); err != nil {
			return nil, fmt.Errorf("cost rollup by goal %q: scan: %w", goalID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cost rollup by goal %q: rows: %w", goalID, err)
	}

	var taskless CostRollup
	if err := s.db.QueryRow(costByGoalTasklessQuery, goalID, bound).Scan(
		&taskless.GoalID, &taskless.CostUSD, &taskless.TokensSent,
		&taskless.TokensRecv, &taskless.Calls, &taskless.Errors); err != nil {
		return nil, fmt.Errorf("cost rollup by goal %q: task-less fold: %w", goalID, err)
	}
	if taskless.Calls > 0 {
		// TaskID stays "" -- the task-less (goal-only) entry marker.
		out = append(out, taskless)
	}
	return out, nil
}

// costByTaskQuery aggregates one task's rows in the [since, now] window.
// Task-less rows are excluded (WHERE task_id = ? with a non-empty id only
// ever matches attributed rows; seeding "" here would scan goal-only
// rows, which CostByGoal reports separately). goal_id is read back via
// MAX(goal_id): mission-control rows attribute one task to one goal, so
// the aggregate is deterministic for well-formed data; if a task ever
// spanned goals, the lexicographically greatest goal id is reported.
const costByTaskQuery = `
SELECT COALESCE(MAX(goal_id), ''),
       COALESCE(SUM(cost_usd), 0),
       COALESCE(SUM(tokens_sent), 0),
       COALESCE(SUM(tokens_received), 0),
       COUNT(*),
       COALESCE(SUM(error), 0)
FROM llm_calls
WHERE task_id = ? AND timestamp >= ?`

// CostByTask reports the C2 rollup for a single task over
// [since, now]: total cost, token sums, call count, and error count.
// Rows without this task_id (including task-less rows of the same goal)
// are excluded. When the task has no calls in the window the zero
// CostRollup is returned -- the ids are NOT echoed back (Calls == 0 is the
// "no data" signal; no gate case pins the empty shape, and leaving the
// struct fully zero keeps "no rows" distinguishable from "rows under
// this id").
func (s *Store) CostByTask(taskID string, since time.Time) (CostRollup, error) {
	var out CostRollup
	if s.db == nil {
		return out, nil
	}
	var goalID string
	err := s.db.QueryRow(costByTaskQuery, taskID, since.UTC().Format(time.RFC3339)).Scan(
		&goalID, &out.CostUSD, &out.TokensSent, &out.TokensRecv, &out.Calls, &out.Errors)
	if err != nil {
		return CostRollup{}, fmt.Errorf("cost rollup by task %q: %w", taskID, err)
	}
	if out.Calls == 0 {
		return CostRollup{}, nil
	}
	out.TaskID = taskID
	out.GoalID = goalID
	return out, nil
}
