# Leaf 05: Goal Graph Endpoint - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> from gate-goal-api exist — make F5 green. Do NOT weaken gate tests.
> Do NOT commit. Explore with search_files/terminal cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C3 graph half — `goal.graph` RPC join: goal -> plans -> phases,
  tasks -> steps (with depends_on + revision_of), plus C2 cost rollup and
  per-subject review verdicts.
- **Dependencies:** 03 (REVIEWED, for C2)
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Concurrency Group:** B2 (after 04 REVIEWED — both touch internal/rpc)

## Goal

One read-only endpoint returning the whole mission picture in one call,
shaped EXACTLY as master C3's goal.graph JSON. This is the single data
source for the future Mission Control client view — key names are frozen
consumer contracts, not suggestions.

## Context

- Links already exist as data: plans.goal_id (internal/plan/store_sqlite.go
  :203-210 migration), tasks.goal_id (internal/task/task.go:70-73),
  task_steps.depends_on (internal/task/step.go:491), step revision linkage
  via CreateRevisionWithContext (:348-378 — reuse its revision_of field if
  persisted; if only inferable via DependsOn, map it explicitly and note
  in report)
- Phases: compiled plan phase states (internal/plan/plan.go:37-45 phase
  states; plan doc storage per manager) — read via existing plan store
  API, do not re-parse markdown
- Verdicts: internal/metrics/review_verdicts.go model_review_verdicts —
  step_id indexed (:79); select rows for the goal's step ids
- Cost: C2 `CostByGoal(goalID, since=time.Time{})` (zero since = all time)
- Employee: goal rows carry employee_id (employee_goals); include verbatim

## Verified Anchors

- internal/plan/store_sqlite.go:203-210 — plans.goal_id
- internal/task/task.go:70-73 — Task.GoalID
- internal/task/step.go:491 — depends_on persistence
- internal/metrics/review_verdicts.go:57-82 — model_review_verdicts + step index

## Interface Contracts (From Parent)

### What This Leaf Exposes

- RPC `goal.graph` result JSON exactly as C3 (incl. rollup + verdicts
  blocks). Empty arrays, never null, for missing children.

### What This Leaf Consumes

- [C2] CostByGoal (owner 03)
- existing plan/task/step/verdict store reads

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Join query + response struct per C3 | Create: internal/rpc/goal_graph.go | `go test ./internal/rpc -run TestGoalGraph -count=1` | undefined | gate GREEN | Given seeded goal w/ plan+tasks+steps; When handler; Then every C3 key correct |
| T2 | rollup block from C2; verdicts filtered to goal's steps | same | gate shape test | — | gate GREEN | Given recorded calls + verdicts; Then rollup cost matches, verdict subjects are goal steps |
| T3 | unknown goal -> typed not-found (T4 gate case) | same | gate | — | gate GREEN | Given missing id; Then error names id |

## Self-Verification Checklist

- [ ] Field-by-field check against C3 block (run a sample JSON through
      both and diff keys)
- [ ] No nulls where C3 says arrays; states are existing enum strings
- [ ] Single handler registration co-located w/ 04's file or clearly split
- [ ] `make build` + rpc tests green; fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Sample response JSON** (one goal, real shape from a test) — required
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Sample JSON keys == C3 verbatim
- [ ] N+1 query risk acceptable (single-join or bounded per-section reads
      — flag if one query per step)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
