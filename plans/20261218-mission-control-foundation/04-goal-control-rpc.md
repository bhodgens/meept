# Leaf 04: Goal Control RPC Handlers - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> from gate-goal-api exist — make F4 green. Do NOT weaken gate tests.
> Do NOT commit. Explore with search_files/terminal cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C3 control half — goal.pause / goal.resume / goal.cancel RPC
  handlers over the existing employee Goal state machine.
- **Dependencies:** T-G2 (TESTS_VALIDATED)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** B (internal/rpc serialized: 04 before 07)

## Goal

Register three RPC handlers that drive the GoalState machine through its
store, with graceful semantics (pause = stop the NEXT round; in-flight work
finishes — the GoalLoop pause/park machinery already exists; do not
interrupt running turns). Validate against goalTransitions
(internal/employee/goal.go:104-112): illegal edges return a typed error and
change nothing.

## Context

- internal/employee/goal.go — GoalState enum + goalTransitions (:104-112);
  employee_goals SQLite table with migration helpers (:812-862 region
  shows the ALTER/migrate pattern already used there)
- internal/rpc/ — handler style: roster.go:141 RegisterHandler, Handler sig
  server.go:83 `func(ctx, json.RawMessage) (any, error)`; copy
  intake_status.go's wiring (how it reaches daemon components)
- Goal persistence updates: find the store method that writes goal state
  (search `employee_goals` UPDATEs in internal/employee/goal.go / store
  files); reuse it — add a method only if none takes state+reason
- Audit: if internal/auditlog is reachable from the rpc wiring the same way
  other handlers reach stores, append a record per control action; else
  slog.Info with goal_id, action, reason (state transition itself is
  durable). Note which in the report.

## Verified Anchors

- internal/employee/goal.go:104-112 — goalTransitions legal edges
- internal/rpc/server.go:83,191 — Handler type, New(cfg, msgBus, logger)
- internal/rpc/roster.go:141 — registration pattern

## Interface Contracts (From Parent)

### What This Leaf Exposes

- RPC methods `goal.pause`, `goal.resume`, `goal.cancel` with the C3
  request/result JSON verbatim. Registration func name mirrors the
  package's existing pattern (e.g. `RegisterGoalHandlers(...)` — match
  how intake/roster register; the gate tests pin the call).

### What This Leaf Consumes

- employee Goal store state writes (existing API)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Three handlers + registration | Create: internal/rpc/goal_control.go; wire in same site roster/intake wire there | `go test ./internal/rpc -run TestGoalControl -count=1` | undefined | gate GREEN | Given active goal; When pause handler; Then paused + ok:true |
| T2 | Illegal transitions rejected w/ typed error, state unchanged | same | gate T2 cases | — | gate GREEN | Given retired; When pause; Then error, row unchanged |
| T3 | reason persisted where the goal row can carry it (note column or slog if none) | same | — | — | logged | Given cancel w/ reason; When handled; Then reason observable in log/row |

## Self-Verification Checklist

- [ ] Gate F4 GREEN; no gate edits (`git diff --stat` shows gate files clean)
- [ ] Handlers take ctx first; no context.Background() in handler body
- [ ] `make build` compiles; rpc package tests green
- [ ] No scope creep into graph (leaf 05)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] JSON shapes match C3 verbatim (keys are the future client's contract)
- [ ] Pause is graceful (no turn interrupt calls)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
