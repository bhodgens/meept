# Gate T-G2: Goal API Tests - Test Leaf

> **For the implementing agent:** You write TESTS ONLY. No implementation
> code. Tests fail RED for missing-implementation reasons. Do NOT commit.
> Do NOT use read_file on existing source files — explore with
> search_files or terminal cat. Write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for C3: goal.pause / goal.resume / goal.cancel
  control handlers and the goal.graph join endpoint (RPC + HTTP shape).
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 70 | thinking full
- **Concurrency Group:** W1

## Goal

Pin handler behavior for leaf 04 (control) and leaf 05 (graph) in
internal/rpc, testing through the package's existing handler-test pattern.

## Context

- internal/rpc/ — existing handler registration
  (`server.RegisterHandler("agents.roster", h.handleRoster)` in
  roster.go:141) and per-area handler files (epistemic.go,
  intake_status.go) with tests (intake_status_test.go) — copy that test
  harness style: build the handler set over an in-memory/temp store, call
  the handler function, assert the JSON result.
- internal/employee/goal.go — GoalState enum: GoalActive(:111 edge map),
  GoalPaused(:46), goalTransitions(:111-112: Active->{Paused,Blocked,Retired},
  Paused->{Active,Blocked,Retired})
- internal/task/task.go — TaskState enum + GoalID field (:70-73)

## Verified Anchors

- internal/rpc/roster.go:141 — RegisterHandler pattern
- internal/employee/goal.go:104-112 — goalTransitions legal edges
- internal/task/task.go:73 — Task.GoalID

## Interface Contracts (From Parent)

### What This Leaf Exposes

Gate tests: `TestGoalControl_PauseResumeCancel`,
`TestGoalControl_IllegalTransitionRejected`, `TestGoalGraph_ShapeAndRollup`.

### What This Leaf Consumes

- [C3] request/result JSON verbatim from master (goal.pause/resume/cancel:
  `{"goal_id","reason"}` -> `{"ok":true,"goal":{...}}`; goal.graph result
  keys: goal, plans, tasks[].steps[], rollup{cost_usd,...}, verdicts[])
- [C2] `CostByGoal` for the rollup block (owner 03) — mock/ignore in graph
  shape tests if store wiring is heavier; the shape keys are what must pin.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | pause: active goal -> paused; paused -> resume -> active; cancel from active -> retired with reason recorded | Create: internal/rpc/goal_control_gate_test.go | `go test ./internal/rpc -run TestGoalControl -count=1` | undefined handlers | state machine respected | Given active goal; When goal.pause; Then state paused and result ok:true |
| T2 | illegal edges rejected: pause a retired goal, resume a blocked goal — error result, state unchanged, no panic | same file | same | undefined | ErrIllegal-style message | Given retired goal; When pause; Then ok:false + error naming legal transitions |
| T3 | graph shape: seeded goal+plan+task+steps produce every C3 key with correct nested values (states as existing enum strings, depends_on arrays present) | Create: internal/rpc/goal_graph_gate_test.go | `go test ./internal/rpc -run TestGoalGraph -count=1` | undefined handler | JSON matches C3 | Given 1 goal/1 plan/2 tasks one with 2 dependent steps; When goal.graph; Then every key present, step depends_on correct, rollup block present |
| T4 | unknown goal_id -> typed not-found error, not empty object | goal_graph_gate_test.go | same | undefined | error | Given missing id; When graph; Then error mentions goal id |

## Self-Verification Checklist

- [ ] Three pinned test names present
- [ ] Only new *_test.go files created
- [ ] Tests exercise handler funcs, not network transport
- [ ] No production edits; write-once, report

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** FAIL output last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] C3 JSON keys asserted verbatim (drift here breaks the future client)
- [ ] Illegal-transition cases cover both control directions
- [ ] Harness matches package style; APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
