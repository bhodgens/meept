# Gate T-G1: Metrics Cost Tests - Test Leaf

> **For the implementing agent:** You write TESTS ONLY. No implementation
> code, no production file edits. Tests must fail RED for
> missing-implementation reasons (compile failure counts only when the
> missing symbol is exactly the pinned contract below — prefer runtime
> assertions against existing APIs where possible, use the pinned names for
> new ones). Do NOT commit. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. Write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for C1 (llm_calls cost/task/goal columns + record
  shape) and C2 (CostByGoal/CostByTask rollups) in internal/metrics.
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Concurrency Group:** W1

## Goal

Pin the contract the cost leaves (01, 02, 03) must satisfy, as executable
tests in internal/metrics. Follow the existing test style in
internal/metrics/store_test.go and llm_calls_test.go.

## Context

- internal/metrics/store.go — Store, RecordLLMCall (:909), llm_calls CREATE
  TABLE (:270-292), storeMigrations migrate registry (:429)
- internal/metrics/llm_calls_test.go — existing per-call test patterns
  (TestRecordLLMCall_WindowedAggregation)
- Tests create a temp-dir SQLite store via the package's existing test
  helper (find it in store_test.go; do not invent a new constructor).

## Verified Anchors

- internal/metrics/store.go:270-292 — llm_calls CREATE TABLE (no cost/task/
  goal columns today — grep `cost` returns empty, audit-confirmed)
- internal/metrics/store.go:909 — `func (s *Store) RecordLLMCall(record LLMCallRecord)`
- internal/metrics/store_test.go — TestStore_LLMCallsSchemaHasSessionAndDetailTokens (schema-probe pattern to copy)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Gate tests named exactly (master Test Gate F1-F3):
`TestLLMCallsSchema_HasCostTaskGoal`, `TestRecordLLMCall_PersistsCostTaskGoal`,
`TestCostByGoal_RollupIncludesTaskless`, `TestCostByTask`.

### What This Leaf Consumes

- [C1] `LLMCallRecord{... CostUSD float64; TaskID string; GoalID string}` +
  llm_calls columns cost_usd/task_id/goal_id + indexes (owner 01)
- [C2] `CostRollup` struct + `(s *Store) CostByGoal(goalID string, since
  time.Time) ([]CostRollup, error)` + `CostByTask(taskID string, since
  time.Time) (CostRollup, error)` (owner 03)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Schema probe: llm_calls has cost_usd, task_id, goal_id columns | Create: internal/metrics/llm_cost_gate_test.go | `go test ./internal/metrics -run TestLLMCallsSchema_HasCostTaskGoal -count=1` | compile fail: new C2 symbols absent (write C2 tests against pinned names) | PRAGMA table_info shows all three | Given a fresh Store; When reading llm_calls schema; Then the three columns exist with DEFAULT 0/'' |
| T2 | Round-trip: RecordLLMCall persists the three fields | same file | `go test ./internal/metrics -run TestRecordLLMCall_PersistsCostTaskGoal -count=1` | C1 fields do not exist | recorded row queryable with same values | Given a call recorded with CostUSD 0.5 TaskID t1 GoalID g1; When reading the row back via SQL; Then values match |
| T3 | CostByGoal rolls per-task rows AND task-less goal rows into per-task entries plus total | same file | `go test ./internal/metrics -run 'TestCostByGoal_RollupIncludesTaskless|TestCostByTask' -count=1` | undefined: CostByGoal | correct sums | Given 3 calls (2 on t1/g1, 1 goal-only g1); When CostByGoal(g1); Then len==2 entries, total cost = sum, Calls/Errors counted |
| T4 | Windowing: `since` excludes older rows | same file | as T3 | undefined | boundary honored | Given one old one new row; When since=newTime; Then only new counted |

Table-driven where a case matrix fits (T3). Use time injection or
timestamp column override if the store exposes one; else insert with
explicit timestamps via raw SQL (matches existing llm_calls_test.go
approach).

## Self-Verification Checklist

- [ ] All four test names present exactly as pinned
- [ ] Tests compile ONLY against pinned contract names (this is why they
      are RED now — that is correct, do not stub implementations)
- [ ] No production file modified; `git status` shows only new *_test.go
- [ ] No skip/t.Skip — these must fail, not skip

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines showing FAIL reasons
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Red reasons match the F1-F3 matrix rows in master
- [ ] No invented contract names beyond C1/C2
- [ ] Style matches package tests; temp DB cleaned via t.Cleanup

Output: APPROVED or specific gaps with file + line references.
