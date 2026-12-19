# Leaf 03: Cost Rollup Queries - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> from gate-metrics-cost exist — make F3 green. Do NOT weaken gate
> tests. Do NOT commit. Explore with search_files/terminal cat. Write once,
> stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C2 only — CostByGoal / CostByTask SQL aggregations over
  llm_calls in internal/metrics.
- **Dependencies:** 01 (REVIEWED)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking low — SQL aggregation per C2
- **Concurrency Group:** A (file-disjoint from 02: usage_cost.go new file)

## Goal

Add internal/metrics/usage_cost.go implementing exactly the C2 signatures:

```go
type CostRollup struct { TaskID string; GoalID string; CostUSD float64;
    TokensSent int64; TokensRecv int64; Calls int64; Errors int64 }
func (s *Store) CostByGoal(goalID string, since time.Time) ([]CostRollup, error)
func (s *Store) CostByTask(taskID string, since time.Time) (CostRollup, error)
```

CostByGoal: `GROUP BY task_id WHERE goal_id=? AND timestamp>=?` + a second
query folding task-less rows (`task_id=''`) — per master C2 note. Errors
count via the existing `error` column. Follow usage.go query style
(ModelUsageSince :96-125).

## Context

- internal/metrics/store.go — llm_calls columns post-leaf-01 (cost_usd,
  task_id, goal_id, error INTEGER)
- internal/metrics/usage.go — existing aggregation query patterns + ctx use
- sqlite: timestamps stored `strftime(... 'now')` UTC text — compare with
  the same format the existing since-window queries use (copy their
  time-format helper; do not invent a new one)

## Verified Anchors

- internal/metrics/usage.go:96-125 — ModelUsageSince pattern
- internal/metrics/store.go:270-292 — llm_calls shape (post-01)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C2] verbatim (struct field JSON tags from master C2).

### What This Leaf Consumes

- [C1] columns (owner 01).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | CostByGoal per-task + task-less rollup | Create: internal/metrics/usage_cost.go | `go test ./internal/metrics -run TestCostByGoal -count=1` | undefined | gate GREEN | Given mixed rows; When query; Then entries and totals correct |
| T2 | CostByTask single-row aggregate | same | `go test ./internal/metrics -run TestCostByTask -count=1` | undefined | gate GREEN | Given 3 rows t1; When query; Then sums |
| T3 | since-window exclusion + empty goal -> empty slice not error | same | gate windowing test | n/a | boundary | Given old rows; When since newer; Then excluded |

## Self-Verification Checklist

- [ ] Only C2 names/JSON tags shipped (05/07 consume them verbatim)
- [ ] No float equality on sums (epsilon or integer-cents compare in tests)
- [ ] `make fmt && make lint` clean; package suite green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] SQL parameterized; no string-concat ids
- [ ] Gate untouched; APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
