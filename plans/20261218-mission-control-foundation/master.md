# Mission Control Foundation - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 11 leaf documents under this node
- **Scope:** Backend foundation for a mission controller: per-goal/task cost
  persistence, goal-scoped control + graph APIs, evaluator reopen edge, and
  the wire-up of declared-but-unwired mechanisms (retry policy, MCP respawn,
  error records, compression metrics).
- **Source:** readiness review of 2026-12-18 (five parallel audits of
  ~/Downloads/meept_agent_review_brief.md). Reviewed commit 6e27c9e50.
- **Out of scope:** the Mission Control client view itself (recommendation
  3). It is in ideation with the owner; mockups live OUTSIDE this tree at
  `sketches/mission-control/` and a follow-on tree will consume C3.

## Goal

Three review findings block a mission controller view and weaken completion
proof:

1. Cost history is not durable. `llm_calls` records tokens per call but no
   `cost_usd`, `task_id`, or `goal_id`, and per-task cost lives only in the
   in-memory `Budget.taskCosts` map (internal/llm/budget.go:48). "What did
   this mission cost?" is unanswerable after a restart.
2. No mission-level control or rollup API. Pause/resume exist per session,
   agent, and task — not per goal (the durable "mission" entity is
   `employee.Goal`, internal/employee/goal.go). No single endpoint returns
   the goal -> plans -> tasks -> steps -> agents graph.
3. `completed` is a true terminal state: the task transition map has no
   out-edge (internal/task/transitions.go), so an evaluator cannot reopen
   finished work. Plus four unwired mechanisms found in the audit
   (pitfall-49 class: code exists, nothing calls it).

## Architecture

The Goal -> Plan -> Task -> Step -> Job chain already exists and is
durable; this tree adds the join and control layer over it, not a new
entity. Cost flows in at the single choke point `Client.recordUsageStore`
(internal/llm/client.go:2988), which already receives `chatOpts.taskID`.
Goal id is resolved from the task store by `task_id` — never by adding a
`goalID` field to chatOptions (the goal is a derived key; storing only
`task_id` avoids dual-key staleness). Reopen reuses the existing rejected-
step -> revision-step machinery (internal/task/step.go:348-378) rather
than inventing a second feedback path.

## Interface Contracts

### C1: LLMCallRecord extension (owner: 01-cost-columns-store.md)

```go
// internal/metrics/store.go — llm_calls gains, via internal/migrate registry:
//   cost_usd    REAL NOT NULL DEFAULT 0
//   task_id     TEXT NOT NULL DEFAULT ''
//   goal_id     TEXT NOT NULL DEFAULT ''
//   INDEX idx_llm_calls_goal (goal_id, timestamp)
//   INDEX idx_llm_calls_task (task_id, timestamp)
type LLMCallRecord struct {
    // ... existing fields unchanged ...
    CostUSD float64 `json:"cost_usd"`
    TaskID  string  `json:"task_id"`
    GoalID  string  `json:"goal_id"`
}
```

Consumers: 02 (populates), 03 (aggregates).

### C2: Cost rollup queries (owner: 03-cost-rollups.md)

```go
// internal/metrics — new file usage_cost.go
type CostRollup struct {
    TaskID      string  `json:"task_id"`
    GoalID      string  `json:"goal_id"`
    CostUSD     float64 `json:"cost_usd"`
    TokensSent  int64   `json:"tokens_sent"`
    TokensRecv  int64   `json:"tokens_received"`
    Calls       int64   `json:"calls"`
    Errors      int64   `json:"errors"`
}
func (s *Store) CostByGoal(goalID string, since time.Time) ([]CostRollup, error)
func (s *Store) CostByTask(taskID string, since time.Time) (CostRollup, error)
```

Goal rollup = `GROUP BY task_id` then a second pass that adds task-less
rows (`task_id = '' AND goal_id = ?`). Consumers: 05, 07, T-G2.

### C3: Goal graph + control JSON shapes (owners: 04 control, 05 graph)

```jsonc
// RPC goal.pause | goal.resume | goal.cancel | goal.reopen
// params: {"goal_id": "...", "reason": "..."}   // reason required on cancel/reopen
// result: {"ok": true, "goal": <GoalJSON>}      // error string on illegal transition

// RPC goal.graph — params: {"goal_id": "..."}
// result (HTTP mirror GET /api/v1/goals/{id}/graph):
{
  "goal":    {"id":"g1","employee_id":"e1","state":"active","objective":"...",
              "autonomy_tier":3,"health":"ok","max_rounds":5,"rounds_started":2},
  "plans":   [{"id":"p1","title":"...","state":"in_progress",
               "phases":[{"name":"01","state":"completed","depends_on":["00"]}]}],
  "tasks":   [{"id":"t1","state":"executing","assigned_agent":"coder",
               "goal_id":"g1","progress":{"completed":3,"total":7},
               "steps":[{"id":"s1","state":"approved","depends_on":["s0"],
                         "revision_of":""}]}],
  "rollup":  {"cost_usd":1.23,"tokens_sent":45000,"tokens_recv":9000,
              "calls":42,"errors":1},
  "verdicts":[{"subject_id":"s1","verdict":"rejected","judge_model_id":"...",
               "created_at":"..."}]
}
```

States are the existing enum strings verbatim (internal/task/task.go:18-36;
internal/plan/plan.go phase states; employee GoalState names). Field names
are frozen here; leaf 05 implements them exactly. Consumers: 07, the future
client tree.

### C4: Reopen transition edges (owner: 06-reopen-transition.md)

```go
// internal/task/transitions.go — taskTransitions gains ONE out-edge:
StateCompleted: {StateExecuting},   // evaluator reopen only
// internal/plan/transitions.go — mirror edge if StateCompleted currently
// admits only {confirmed}: add reopen per existing plan state naming.
// Reopen MUST write an audit event: SetStateChecked path already feeds
// task_state_transitions; no new table.
// Helper (exported, consumed by 07):
func (t *Task) Reopen(reason string) error // completed -> executing, audit row
```

Self-verify default (07): `VerificationConfig.EffectiveModel` (internal/
agent/verification_config.go) changes so an empty `Model` resolves to the
supervisor/judge tier when configured, else the worker model as today.
No new struct fields.

### C5: Wiring semantics (owner: T-G4)

```go
// 08: agent loop tool execution calls Registry.ExecuteWithRetry (exists,
//     internal/tools/registry.go:738) instead of Registry.Execute; loop-
//     level retry fallback stays as safety net.
// 09: Manager.StartHealthMonitor (internal/tools/mcp/manager.go:248) calls
//     RestartServer after StateError, bounded: max 3 restarts per server
//     per hour, then give-up + slog.Warn (counter map in manager).
// 10: llm retry/failover paths call Store.RecordError (exists,
//     internal/metrics/store.go:1141); RecordError gains a ctx param
//     (callers in-repo only).
// 11: agent loop publishes bus topic "compress.saved" payload
//     {"tokens_saved": N, "session_id": S} where contextFirewall stats
//     are read (internal/agent/loop.go:4555-4561); collector listener
//     (internal/metrics/collector.go:262) is already live.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| T-G1 | gate-metrics-cost.md | leaf (gate) | none | 35K | W1 |
| T-G2 | gate-goal-api.md | leaf (gate) | none | 40K | W1 |
| T-G3 | gate-reopen.md | leaf (gate) | none | 30K | W1 |
| T-G4 | gate-wiring.md | leaf (gate) | none | 35K | W1 |
| 01 | 01-cost-columns-store.md | leaf | T-G1 | 45K | A |
| 02 | 02-cost-populate-client.md | leaf | 01 | 45K | A2 |
| 03 | 03-cost-rollups.md | leaf | 01 | 40K | A |
| 04 | 04-goal-control-rpc.md | leaf | T-G2 | 55K | B |
| 05 | 05-goal-graph-endpoint.md | leaf | 03 | 65K | B2 |
| 06 | 06-reopen-transition.md | leaf | T-G3 | 35K | A |
| 07 | 07-goal-reopen-rpc-verifier.md | leaf | 04, 05, 06 | 55K | C |
| 08 | 08-wire-retry-executor.md | leaf | T-G4 | 40K | D |
| 09 | 09-wire-mcp-respawn.md | leaf | T-G4 | 40K | D |
| 10 | 10-wire-error-records.md | leaf | T-G4, 02 | 40K | D2 |
| 11 | 11-publish-compress-saved.md | leaf | T-G4 | 35K | D |

Gate leaves write ONLY `*_test.go` files. Impl leaves turn their branch's
gate tests GREEN and never edit gate test files (report suspected-wrong
gate tests to the orchestrator instead).

## Dispatch Protocol

Phase 0 — Test Gate (before ANY implementation dispatch):
1. Dispatch T-G1..T-G4 in one `delegate_task` call (4 tasks, file-disjoint:
   each writes only its own package's new `*_test.go` files).
2. Validate returned tests in-session against the Test Gate matrix. On any
   mismatch, update the LESSER artifact (tests or this doc) to reflect the
   GREATER. C-ids must appear verbatim in the tests.
3. Commit gate tests (`make lint`-clean), set branch rows TESTS_VALIDATED.

Phase 1 — Wave A (parallel): 01, 06 dispatch together. On 01 green: 03 with
02 (02 is llm-side, 01/03 metrics-side — file-disjoint; dispatch 02 after
01 commits because it imports the widened record shape).
Phase 2 — Wave B: 04 after T-G2 validated (independent of cost leaves);
05 after 03 (consumes C2).
Phase 3 — Wave C: 07 after 04+05+06 all REVIEWED (touches internal/rpc —
file-serialized against 04).
Phase 4 — Wave D (parallel with A/B/C; internal/tools, internal/tools/mcp,
internal/agent, internal/docs only — file-disjoint from all above except
10 after 02, both touch internal/llm): 08, 09, 11 immediately; 10 after 02
REVIEWED.

Review each returning leaf in-session (main model): read changed files, run
the leaf's verify commands, check the Review Checklist. Pass -> commit the
leaf's exact files (`git add <paths>`, message `feat(scope): <leaf> —
mission-control-foundation NN`), status REVIEWED. Gaps -> re-dispatch with
specific findings, max 3 iterations.

File-serialization override: internal/llm written by 02 then 10 (order
pinned). internal/rpc written by 04 then 07 (order pinned). No two
in-flight leaves share a file anywhere else.

## Review Checklist

The orchestrator (main model) verifies each child in-session before commit:

- [ ] All tasks from the leaf document implemented
- [ ] Interface contracts satisfied exactly (C1-C5 signatures/JSON keys)
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
      (any such diff = automatic NEEDS_FIXES)
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows repo conventions (AGENTS.md; no new context.Background()
      in request paths; slog; %w wrapping)
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print debugging, TODOs, placeholders)
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] pitfall-49 check: anything the leaf claims "wired" has a non-test
      caller (grep before REVIEWED)

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language:** Go, version per go.mod (do not pin a toolchain by hand).
- **Errors:** wrap with `%w`; classify via internal/errcls; sentinels for
  illegal transitions (follow `ErrInvalidTaskState` pattern).
- **Logging:** `log/slog` structured fields; no printf logging.
- **Context:** take `context.Context` as first param on new exported funcs;
  no new `context.Background()` in request paths.
- **Tests:** table-driven; place next to code; run
  `go test ./internal/<pkg> -run '<Pattern>' -count=1` as the verify step.
- **Migrations:** internal/migrate registry only; forward-only; sequential
  version numbers; never hand-edit CREATE TABLE for existing DBs.
- **Formatting:** `make fmt` then `make lint` before reporting.

## Requirement Traceability

| Req | Source (verbatim intent) | Plan element | Verified by |
|-----|--------------------------|--------------|-------------|
| R1 | "add task_id/goal_id/cost to llm_calls" | 01, 02, 03 / C1, C2 | T-G1 tests |
| R2 | "goal-scoped RPC/HTTP endpoints: goal.pause, goal.resume, goal.cancel" | 04 / C3 | T-G2 TestGoalControl_* |
| R3 | "goal.graph join goal -> plans -> phases -> steps -> agents + cost + verdicts" | 05 / C3 | T-G2 TestGoalGraph_* |
| R4 | "completed -> reopened transition edge" | 06, 07 / C4 | T-G3 tests |
| R5 | "verifier model defaults to a different model than the worker when configured" | 07 / C4 | T-G3 TestEffectiveModel_* |
| R6 | "wire-or-delete sweep: ExecuteWithRetry, MCP respawn, retry_attempts writer, compress.saved publisher, metrics.md" | 08, 09, 10, 11 + 11's doc task / C5 | T-G4 tests |
| R7 | Mission Control client view | DEFERRED — owner ideation in progress; mockups at sketches/mission-control/ and attention-queue component spec at plans/20261218-mission-control-foundation-attention-queue-spec.md (both outside this tree); follow-on tree consumes C3 | n/a |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| T-G1 | TESTS_VALIDATED (commit 30bfee15b; tagged RED, manifest todo->green at impl) | 0 | e2e/suites/mission-cost; A2 tag protocol applied |
| T-G2 | TESTS_VALIDATED | 0 | commit 41f3ac658 (socket-level RED -32601 only; manifest todo) |
| T-G3 | TESTS_VALIDATED | 0 | commit f6b49338f (retagged mission_reopen_pending + doc.go + manifest todo) |
| T-G4 | TESTS_VALIDATED | 0 | commit a7aa6b8e4 (4 honest REDs: no restart knob, dead compress listener, error_records unwired, zero ExecuteWithRetry callers) |
| 01 | COMPLETE | 0 | commits de6813963+1fc2f2f48; T-G1 schema+round-trip GREEN; delta: dflt_value db-tag |
| 02 | COMPLETE | 0 | commit bf976d1ff; resolver seam + 13-site wiring table verified, U1000 dead usageCostUSD removed at commit, probe deleted; issue #254 filed (anthropic/codex twins) |
| 03 | COMPLETE | 0 | commit 92438c5cc; usage_cost.go C2 verbatim, rollup tag lifted, T-G1 suite 4/4 GREEN; delta: gofmt smart-quote ascii repair |
| 06 | COMPLETE | 0 | commit 46dd4574c; reopen edge exact [executing]; audited task-level transition row via RecordTaskTransition; #251-sibling issue filed: #252 (step_id slot hack); reopen half green, verifier half tagged for 07 |
| 04 | COMPLETE | 0 | co-commit w/ 05; control gates GREEN (20.6s+0.4s scratch, then full suite GREEN 32s post-lift); graceful pause = fenced durable write only; reason via blocked_reason_json; audit ToolGateAudit+slog |
| 05 | COMPLETE | 0 | same commit; graph gates GREEN; revision_of inferred (IsRevisionStep), phase deps sequence-derived; sample JSON == C3 verbatim |
| 07 | COMPLETE | 0 | commit c23f048a0; report reconciled: package-level EffectiveModelWithTier (gate-pinned form) + opt-in tier default, revision via CreateRevisionWithContext on last terminal step (DependsOn chained per shipped contract — recorded delta vs sketch), IncrementTotalJobs after Update (A-08 clobber avoidance); INTEGRATION: all 5 checks PASS; make test -p 2 re-sweep proc_0c87ff8e5645 + goal-cost-rollup deleg_b8305b93 running |
| 08 | COMPLETE | 0 | commit 16d563c28; registry retry lane for policy-covered non-streaming tools, executor keeps streaming/unlisted ownership — no N×M double-retry; HasRetryPolicy exported; refusals non-retryable; pins appended to EXISTING executor_retry_test.go; docs/workflows/tool-routing.md section; gate retry-half GREEN under pending tag |
| 09 | COMPLETE | 0 | commit 594099d7b; RestartServer 3/hr rolling cap, give-up sticky+WARN; gate fixture delta level=warn; white-box aging test (documented tier deviation) |
| 10 | COMPLETE | 0 | commit cc1c9ef6d; recordRetryError at retry-scheduling sites in all 3 clients (openai/anthropic/codex), ctx honored in RecordError (ExecContext); error_record+retry_caller tags lifted, mission-wiring GREEN under plain e2e, manifest implemented; also narrows #254 (record-path hunks landed for both twins — cost fields still open) |
| 11 | COMPLETE | 0 | commit 95314f953; publishCompressSaved both Run paths + TopicCompressSaved + collector subscription (dead-listener fix) + metrics.md/logging.md corrections; compress gate GREEN |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| T-G1 | 20m | 60 | full | none |
| T-G2 | 25m | 70 | full | none |
| T-G3 | 15m | 50 | full | none |
| T-G4 | 20m | 60 | full | none |
| 01 | 20m | 80 | low — mechanical migration to C1 | none |
| 02 | 20m | 70 | low — wiring to C1/C2 pinned shape | none |
| 03 | 20m | 70 | low — SQL aggregation per C2 | none |
| 04 | 25m | 100 | full | none |
| 05 | 25m | 110 | full | none |
| 06 | 15m | 50 | low — one edge + helper | none |
| 07 | 25m | 100 | full | none |
| 08 | 20m | 70 | full — call-site choice | none |
| 09 | 20m | 70 | low — bounded restart per C5 | none |
| 10 | 20m | 60 | low — call-site insertion | none |
| 11 | 15m | 50 | low — topic publish + doc edits | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; thinking `low` briefs open with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."
No embedded long sweeps; each leaf runs only its package-scoped tests.

## Integration Test Plan

After all leaves REVIEWED, in the worktree:

1. `make build` — clean compile.
2. `make test` — full unit suite green (declared bounded sweep, ~20m;
   run as the integration gate, not per leaf).
3. Restart-persistence check: scripted daemon start -> issue LLM calls in a
   task with a goal -> daemon restart -> `goal.graph` rollup shows nonzero
   `cost_usd` for that goal (proves R1 durability; add as
   e2e/suites/goal-cost-rollup if the harness permits).
4. `goal.pause` then confirm no new round starts; `goal.resume` then
   confirm rounds continue (manual smoke with a tier-3 goal, or e2e).
5. `goal.reopen` on a completed task: assert task state executing, revision
   step exists, audit row exists (covered by T-G3 + e2e if added).
6. `grep -rn 'ExecuteWithRetry\|RecordError\|compress.saved' internal/ --include='*.go' | grep -v _test`
   — every named mechanism has a non-test caller (anti-pitfall-49 gate).

## Test Gate

Test leaves: T-G1..T-G4 — dispatched in Phase 0, validated by the control
agent (orchestrator, in-session). One gate leaf per subsystem cluster (four
subsystems, not eleven hot files).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | llm_calls cost/task/goal columns + record shape | 01 / C1 | T-G1 TestLLMCallsSchema_HasCostTaskGoal, TestRecordLLMCall_PersistsCostTaskGoal | n/a — e2e optional in Integration step 3 | PENDING |
| F2 | client populates cost/task/goal incl. error paths | 02 | T-G1 TestRecordUsageStore_FillsCostTaskGoal | same as F1 | PENDING |
| F3 | CostByGoal / CostByTask queries | 03 / C2 | T-G1 TestCostByGoal_RollupIncludesTaskless, TestCostByTask | same as F1 | PENDING |
| F4 | goal.pause/resume/cancel RPC+HTTP | 04 / C3 | T-G2 TestGoalControl_* table | n/a — smoke in Integration step 4 | PENDING |
| F5 | goal.graph join shape | 05 / C3 | T-G2 TestGoalGraph_ShapeAndRollup | same as F4 | PENDING |
| F6 | completed -> executing reopen edge + Reopen helper | 06 / C4 | T-G3 TestTaskReopen_* | n/a — covered by F7 tests | PENDING |
| F7 | goal.reopen RPC spawns revision + self-verify default | 07 / C4 | T-G3 TestGoalReopen_SpawnsWithRevision, TestEffectiveModel_PrefersConfiguredTier | n/a | PENDING |
| F8 | four wirings (retry/MCP/error-records/compress+docs) | 08-11 / C5 | T-G4 TestExecuteWithRetry_HasProductionCaller (behavioral), TestMCPHealthRespawns, TestRecordError_Wired, TestCompressSavedPublished | e2e/suites/breakers extends | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: (empty)

## Open Questions

1. Does the owner want a `mission` alias at the RPC boundary, or
   goal-named APIs with the client calling the surface "Mission Control"?
   Tree ships goal-named (C3) — an alias is a later thin layer, cheap.
2. Reopen semantics: tree ships reset-in-place to `executing` + revision
   step (C4). Alternative "spawn a whole new task, keep completed" was not
   chosen; flag at first review if the owner objects.
3. Pause semantics: graceful (finish in-flight round, stop next). Immediate
   interrupt via InterruptManager (internal/task/interrupt_manager.go) is a
   follow-on, not in this tree.
4. HTTP surface parity: C3 names the RPC verbs; leaf 04 adds HTTP mirrors
   only for the verbs an existing HTTP route group already covers
   (docs/reference/http-api-complete.md is the parity source).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Dispatch Addenda (dated)

### A2 — 2026-12-19: gate-tag protocol (compile-hook coexistence)

Gate suites carry `//go:build e2e && <suite>_pending` (directive line 1,
BEFORE package clause) because the U1000/staticcheck hook lane loads tagged
test packages and blocks commits that fail to compile (proven at T-G1
first commit attempt). Protocol:

- RED/gate verification runs: `go test -tags 'e2e <suite>_pending' ./e2e/suites/<suite> -run '<names>' -count=1`
- Impl leaf sanctioned diff: remove ONLY the `&& <suite>_pending` token from
  the build line; any other gate-file edit = NEEDS_FIXES.
- Suite dirs: mission-cost (T-G1), mission-goals (T-G2), mission-reopen
  (T-G3), mission-wiring (T-G4); tags mission_{cost,goals,reopen,wiring}_pending.

### A1 — 2026-12-19: e2e-tier test placement (repo invariant)

AGENTS.md hard rule discovered at execution bring-up: "All new feature
tests go in the hermetic e2e tier. No new unit test files for new
features" (docs/workflows/e2e-testing.md). For GATE leaves only, this
overrides the file paths in the leaf docs; test NAMES and assertions stay
frozen as pinned. Placement:

- T-G1 -> e2e/suites/mission-cost/ (new suite; `//go:build e2e`, harness.Start pattern from e2e/suites/smoke/)
- T-G2 -> e2e/suites/mission-goals/
- T-G3 -> e2e/suites/mission-reopen/
- T-G4 -> e2e/suites/mission-wiring/

Verify commands become `go test -tags e2e ./e2e/suites/<suite> -run '<TestName>' -count=1`.
RED proof = run with the tag, expect the pinned missing-implementation
failure. e2e/manifest.json registration (suites + path_map entries) is
ORCHESTRATOR-owned at each gate commit — leaves must NOT edit the manifest
(four parallel writers on one file). Full-suite check: `make
e2e-fast-area AREA=<suite>`. Implementation leaves turn the tagged suites
GREEN; internal-package unit-style assertions move into the suites
directly (query store APIs via the sandbox daemon's DBs, per smoke's
TasksDBPath pattern, or via harness CLI/RPC calls).

## Notes

- Sibling-session check before wave 1: `git worktree list` — this repo is
  shared with live parallel sessions (see skill concurrent-wave-execution).
- Hot files deliberately avoided: internal/agent/loop.go is edited only by
  08 and 11 (different regions, but serialize 08 before 11 if both touch
  the tool-execution block; orchestrator checks diffs).
- The audit transcripts behind every anchor citation:
  ~/.hermes/cache/delegation/live/deleg_46fc5442/task-{0..4}.log.
- `make lint`/gate-hook failures follow the meept-commit-gates skill;
  deadcode baseline updates are NOT allowed via --no-verify.
