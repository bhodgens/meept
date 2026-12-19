# Leaf 02: Attention Feed Endpoint - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (F2 rows) exist — make them pass. Do NOT weaken gate tests. Do NOT
> commit. No read_file on source — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** OW-C2 — `attention.list` RPC + `GET /api/v1/attention`:
  unified operator-question feed synthesized from five real sources.
- **Dependencies:** T-G1 (TESTS_VALIDATED), 01 (REVIEWED — shares rpc
  serialization site), foundation 04/06 (gate park list + reopen exist)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Concurrency Group:** A2 (after 01; both touch internal/rpc registration)

## Goal

Implement attention.list per OW-C2 source mapping. Each source query is
EXISTING state — no new persistence:

1. task_approval: `SELECT ... FROM tasks WHERE state='awaiting_approval'`
   (option labels: A=Approve B=Reject via resolve task.approve/task.reject —
   params match internal/rpc/task_approval.go:38-39 handlers).
2. gate_approval: parked approval gates — enumerate goals with
   Gate.Type approval in parked state (internal/gate/gate.go:47-54; find
   the parked-goal query the RPC approve_gate handler reads from and reuse
   it). Resolve -> agents.goals.approve_gate (reject -> the paired reject
   route if one exists; else B resolves to a no-op-with-reason note —
   document).
3. budget: per-task cost vs cap from Budget snapshots (budget.go
   taskCosts + CheckBudgetWithScope) — in-memory source, staleness noted;
   no resolve RPC -> omit resolve block, options = "continue" (clears by
   raising cap = out of scope, say so in why) vs "stop task" (resolve
   task.cancel).
4. reopen: steps with state rejected and no successful revision
   (step.go:919-931 rule); resolve -> goal.reopen (foundation C4).
5. blocked: tasks pending whose DependsOn chain is terminal-failed
   (tactical dep cascade) — read-only item, resolve->null, options =
   "acknowledge" (client-local dismiss) vs "cancel task" (task.cancel).

question/why text: assemble from the source record fields (title, reason,
amounts) — plain sentences, no LLM call. Deterministic id
`att:<kind>:<subject_id>` where subject_id = task/step/goal id. age_secs
from the source's state-entry timestamp (task updated / step rejected_at /
gate parked_at).

## Context

- internal/rpc/task_approval.go:38-39 — task.approve/reject
- internal/gate/gate.go:47-54,163-173 — approval gate parks + never-shells
- internal/llm/budget.go:29-51,337 — in-memory task cost + scopes
- internal/task/step.go:919-931 — unresolved-rejection rule
- foundation master.md C3/C4 (goal.reopen params) — INLINED at dispatch

## Verified Anchors

- internal/rpc/task_approval.go:38 — approve/reject registration
- internal/gate/gate.go:47-54 — approval gate type parks
- internal/llm/budget.go:48 — taskCosts map (source of budget items)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [OW-C2] item JSON verbatim incl. resolve{rpc,params}; `attention.list`
  RPC + `GET /api/v1/attention`.

### What This Leaf Consumes

- task/gate/budget/step stores via injected handles at the rpc wiring site
- [C4] goal.reopen name (foundation)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Five source queries + item assembly | Create: internal/rpc/attention.go; register at group site | `go test ./internal/rpc -run TestAttentionList -count=1` | undefined | gate F2 GREEN | Given one item per source; When list; Then 5 kinds, ids deterministic |
| T2 | project_id scoping (filter via OW-C1 join keys) | same | gate | — | GREEN | Given p2 items; When list p1; Then excluded |
| T3 | resolve passthrough correctness | same | gate T3 | — | GREEN | Given task_approval item; Then resolve.rpc task.approve + params loadable by that handler (call it in-test against fake) |
| T4 | HTTP route + docs row | internal/comm/http + docs/reference/http-api-complete.md | route test | — | live | GET returns same payload |

## Self-Verification Checklist

- [ ] No new tables/columns; all five sources read existing state
- [ ] ask-count reuse: expose a countByProject helper leaf 01 uses (no
      duplicate SQL — check 01's decision and unify)
- [ ] Gate untouched; fmt/lint; package tests green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** last 20 lines
3. **Deviations:** [none / per-source resolve decisions]

## Review Checklist (For Review Agent)

- [ ] kind set == OW-C2 exactly; no LLM generation of question text
- [ ] budget item marked non-durable source in code comment
- [ ] APPROVED or gaps
