# Leaf 02: Populate Cost/Task/Goal At Client - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> from gate-metrics-cost exist — make F2 green. Do NOT weaken gate
> tests. Do NOT commit. Explore with search_files/terminal cat, not
> read_file. Write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C1 wiring at the single record choke point: every LLM call
  persists CostUSD, TaskID, and derived GoalID into llm_calls.
- **Dependencies:** 01 (REVIEWED)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 70 | thinking low — wiring to pinned C1/C2
- **Concurrency Group:** A2 (after 01 commits; sole internal/llm writer until 10)

## Goal

`Client.recordUsageStore` (internal/llm/client.go:2988) already receives
`chatOpts.taskID`, agentID, sessionID, and computes dollar cost before
Budget.RecordCostWithScope (client.go:1380-1387). Thread that computed cost
plus taskID into the LLMCallRecord. GoalID: resolve via an injected
resolver func `func(taskID string) string` (empty when taskID empty or
unknown) set at daemon wiring, so internal/llm does not import
internal/task or internal/employee. Cache the taskID->goalID lookup (sync.
Map, bounded) to avoid a store hit per call.

## Context

- internal/llm/client.go — recordUsageStore (:2988), cost computed at
  :1380-1384/:1713-1717, chatOptions struct (:1759, has taskID :1767),
  all error-path recordUsageStore call sites (refusal :1223, empty :1273,
  failover :1416)
- internal/daemon/components.go — where metrics Store + task Store are both
  wired (near :1412 metrics.db, :4094 tasks.db) — resolver injection site
- Cost must be recorded on ERROR rows too (0 vs computed; error rows
  without usage keep 0)

## Verified Anchors

- internal/llm/client.go:2988 — recordUsageStore
- internal/llm/client.go:1380-1387 — costUSD compute + RecordCostWithScope
- internal/llm/client.go:1767 — chatOptions.taskID

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Resolver injection: `func (c *Client) SetGoalResolver(fn func(taskID string) string)`
  (name frozen; leaf 10 depends on recordUsageStore unchanged otherwise)

### What This Leaf Consumes

- [C1] `LLMCallRecord{CostUSD, TaskID, GoalID}` (owner 01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | recordUsageStore fills CostUSD from computed usage cost + TaskID from chatOpts | Modify: internal/llm/client.go | `go test ./internal/llm -run 'TestProviderManager_RecordsDollarCost|TestRecord' -count=1` + metrics gate F2 | fields unset | populated | Given chat w/ usage; When recorded; then row has cost>0, task_id set |
| T2 | GoalID via resolver (cached); nil resolver -> '' | same + internal/daemon/components.go wiring | `go test ./internal/llm -run TestGoalResolver -count=1` (new test) | undefined | derived | Given resolver t1->g1; When recorded; Then goal_id g1; unknown task -> '' |
| T3 | Error/refusal/failover paths record task/goal too | same | existing failure-path tests extended in gate or new pin | — | all green | Given 429-exhausted call; When recorded; Then row keeps task/goal context |

## Self-Verification Checklist

- [ ] No double cost recording (TestProviderManager_NoDoubleCostRecording stays green)
- [ ] No new import edge internal/llm -> internal/task|employee
- [ ] Gate F1-F3 all GREEN; `make fmt && make lint` clean
- [ ] No production TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Resolver pattern keeps package boundaries (check imports)
- [ ] Cache bounded; no unbounded map growth
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
