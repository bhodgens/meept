# leaf 02/03 — delegated-agent guard: scheduling category refused for subagents

## DISPATCH

Implement every task below with TDD. **DO NOT COMMIT. DO NOT run
`git add`.** The control agent reviews, verifies, and commits. Worktree:
`.hermes/worktrees/dsh-autoparity` (branch `plan/dsh-autoparity`). All
`go test` commands take `-p 2`.

## Meta

- Parent: ./orchestrator.md (Interface Contracts → "Guard")
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Estimated Context:** 65K
- **Concurrency Group:** C (dispatch only after leaves 01+02 commit — the
  gate must cover the full 13-tool category incl. update/history, and it
  edits `internal/agent/executor.go` which leaf 01 also edits)

## Goal

dsh parity ("A delegated subagent cannot use scheduled tasks"): when a
tool call executes inside a DELEGATED CHILD session's turn, every tool in
the `"scheduling"` category is refused at the dispatch boundary with the
literal token `not_available_for_delegated_agents` in the error. Parent /
top-level sessions behave byte-identically to today.

## Context — the honest delta (read first)

The dispatch brief assumed an existing "scheduler tool gate" in
`internal/agent` pinned by `dispatcher_task_gate_test.go`, to be extended.
**Verified 2026-12-24: that is not what exists.**
`internal/agent/dispatcher_task_gate_test.go` pins `dispatchConsumesTask`
— an orphan-task-creation regression for `IntentSchedule` chat routing
(:29-50), unrelated to tool dispatch. Greps `grep -rn
'scheduler.*gate\|Category() == "scheduling"\|delegateDepthFromContext'
internal/agent/executor.go` → no production scheduler/tool-category gate
exists at all. The brief's other suggestion (`internal/tools/builtin/
schedule_guard.go` wrapping each tool's Execute) was rejected by the
parent: it would edit every tool file and still misses the dispatch
boundary. The pinned design for this leaf: a NEW hard gate in
`Executor.Execute`, directly beside the existing exposure-plan hard
refusal precedent, keyed on the tool CATEGORY so it covers all 13
scheduling tools (11 pre-existing + update/history) and any future one
without touching `schedule_register.go` — the file leaves 01/02 own.

**Delegation marker (reuse, do not invent):** the delegate child's turn
context is already stamped with nesting depth at Spawn
(`internal/agent/delegate.go:739`:
`go m.runChild(contextWithDelegateDepth(childCtx, depth), req, childID, rec)`;
key `delegateDepthKey` :52, setter :66, reader
`delegateDepthFromContext` :56). The stamp's ctx-reachability into tool
execution is PROVEN by an existing consumer: the `delegate_task` tool's
own Execute path reads `delegateDepthFromContext(ctx)` at :637 from the
child's tool-execution ctx. So `delegateDepthFromContext(ctx) > 0` inside
`Executor.Execute` IS the "delegated session" predicate — no new ctx key,
no `internal/tools` change, no import-cycle dance (`agent` cannot import
`builtin`: `internal/agent/cache.go:37-38`).

Residual gap to report (not to fix here): turns re-entered via paths that
build a FRESH ctx not descended from `childCtx` (steering/resume of a
child — `runChildTurn` callers) may lose the depth stamp. The test pin for
this is out of budget; record as an unacted observation with file:line and
let the control agent decide on a follow-up.

## Verified Anchors (grep-confirmed 2026-12-24, trust over the brief)

- `internal/agent/executor.go:1555` `func (e *Executor) Execute(ctx
  context.Context, toolCall llm.ToolCall) *ExecutionResult`.
  - Exposure-plan hard gate precedent **:1596-1606** (pattern to mirror:
    check BEFORE `registry.Get`, return `&ExecutionResult{ToolCallID,
    Success:false, Error: fmt.Sprintf(...)}` + `e.logger.Warn`).
  - `registry := e.registry` snapshot :1581-1585; `tool :=
    registry.Get(toolName)` :1611; args parse above the gate region
    (~:1560-1580 — read to find the exact insertion point after
    toolName/args are known and before any side effect).
  - `e.logPermissionDecision(...)` exists (:1640 neighborhood) — mirror
    the refusal's audit line like the group-deny verdict does.
- `internal/tools/interface.go:188` `Categorizer{ Category() string }`,
  `tools.GetCategory(t Tool) string` **:192** ("general" fallback for
  non-implementers — the gate must match `"scheduling"` exactly; a nil
  tool (unknown name) never reaches it).
- Category `"scheduling"` verified on ALL current tools:
  schedule_create `tool_schedule_create.go:40`, list/get
  `tool_schedule_list.go` (Name anchors :25/:137), delete/pause/resume/
  run-now `tool_schedule_delete.go:24/:95/:166/:237` blocks, cron_create
  `tool_cron_create.go:31-ish Category`, job_start
  `tool_job_start.go:62`, job_status `tool_job_status.go:29`, job_stop
  `tool_job_stop.go:27`. After leaves 01/02 merge: + schedule_update +
  schedule_history = 13.
- Delegation stamps: `delegate.go:52` (key), :56 (reader), :66
  (setter), :716 (`context.WithoutCancel` — values survive, which is why
  the stamp rides into the child turn), :739 (stamp site), :46-50
  (comment: set on the child's own turn context).
- `dispatcher_task_gate_test.go:29-50` — proves the brief's "existing
  scheduler tool gate" claim wrong (pins `dispatchConsumesTask`).
- Test-home precedent: `internal/agent/delegate_test.go` exists (in-package
  tests can construct `&Executor{}` + a fake registry; executor tests
  already build registries with stub tools — check
  `executor_arggate_test.go` for the minimal Executor+registry harness
  pattern and reuse it).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- **Delegated-scheduling refusal**: in `Executor.Execute`, after
  toolName/args resolution and after the exposure-plan gate, before
  permission/execution: `delegateDepthFromContext(ctx) > 0 &&
  registry-served tool's tools.GetCategory == "scheduling"` ⇒
  `ExecutionResult{Success:false, Error: fmt.Sprintf("tool %q is
  not_available_for_delegated_agents: scheduled tasks are a
  parent-session capability", toolName)}` + Warn log + permission-decision
  audit line. The token `not_available_for_delegated_agents` must appear
  verbatim (master.md F6 pins the refusal text reaching the model).
- Predicate helper (file-local, unexported): `schedulingRefusedFor-
  Delegated(ctx, tool)` in executor.go — kept tiny so a later session-id-
  based marker (ChildDescriptor) can replace the depth heuristic without
  touching the gate site.

### What This Leaf Consumes

- Leaves 01+02 merged (13-tool category; executor.go ToolActionMap block
  stable).
- `delegateDepthFromContext` (delegate.go:56, same package).
- `tools.GetCategory` (internal/tools/interface.go:192).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | RED pin: category refusal via depth-stamped ctx + coverage census | `internal/agent/delegate_schedguard_test.go`? **NO — append to existing `internal/agent/delegate_test.go`** (no new unit-test files for features; in-package pins ride existing files) | `go test ./internal/agent/ -run TestDelegatedSession -p 2` | gate absent → child ctx executes the stub scheduling tool successfully | 3 pins green | Given ctx with delegateDepth=1, when Execute a stub tool Category()=="scheduling", then Success:false + token; Given depth 0, then normal path reached; Given category "general", then untouched |
| T2 | Production gate | `internal/agent/executor.go` (edit only) | same as T1 | — | T1 green | Insertion exactly after exposure-plan gate (:1606), before `if registry == nil` / permission check |
| T3 | Whole-category census + non-regression | same test file append | `go test ./internal/agent/ -run 'DelegatedSession|Delegate' -p 2` | census not yet asserted | all 13 registered names (via builtin-independent category check: iterate a registry populated with production scheduler tools is import-cycle-safe ONLY through the daemon-side gate — see Notes; do it here with a stub per known name list) | Given the 13-name list, when stubbed as scheduling category under child ctx, then every one refuses with the token |

(Files changed: 1 code file + 1 existing test file. Well within ≤4.)

### TDD steps

**T1.** In `internal/agent/delegate_test.go` (or the executor-harness
file it already uses — mirror `executor_arggate_test.go`'s stub
registry/tool construction), add:

```go
type stubSchedTool struct{ tools.ToolDefaults } // Name "sched_stub", Category "scheduling", Execute sets a flag
func TestDelegatedSession_RefusesSchedulingCategory(t *testing.T) {
  // e := executor with registry{stubSchedTool}
  // ctx := contextWithDelegateDepth(context.Background(), 1)
  // res := e.Execute(ctx, llm.ToolCall{...})
  // assert !res.Success, strings.Contains(res.Error, "not_available_for_delegated_agents"),
  // assert stub.Execute never ran (flag false) — refusal is PRE-execution
}
func TestDelegatedSession_TopLevelUnaffected(t *testing.T) { /* depth 0 ctx → stub ran */ }
func TestDelegatedSession_NonSchedulingCategoryUnaffected(t *testing.T) { /* Category "general" stub ran under depth 2 */ }
```

Run — first test must fail (stub executes today).

**T2.** Insert in `executor.go` right after the exposure-plan block
(:1596-1606):

```go
// dsh parity (tree 20261224-dsh-autoparity 02/03): a delegated subagent
// cannot use scheduled tasks. Category-keyed so update/history and any
// future scheduling tool are covered without touching the provider.
if delegateDepthFromContext(ctx) > 0 {
    if t := registry.Get(toolName); t != nil && tools.GetCategory(t) == "scheduling" {
        e.logger.Warn("Scheduling tool refused for delegated agent",
            "agent", e.agentID, "tool", toolName)
        return &ExecutionResult{
            ToolCallID: toolCall.ID,
            Success:    false,
            Error: fmt.Sprintf("tool %q is not_available_for_delegated_agents: "+
                "scheduled tasks are a parent-session capability", toolName),
        }
    }
}
```

(`registry` is already snapshotted at :1581-1585 — reuse it, do not
re-snapshot.) GREEN T1.

**T3.** Append a census test: table of the 13 names
(schedule_create/list/get/delete/pause/resume/run_now + cron_create +
job_start/status/stop + schedule_update + schedule_history) each stubbed
with Category "scheduling"; under depth ctx every name refuses with the
token; under depth 0 every name reaches its normal path (stub ran). This
is the F6 "executor guard pins" row of master.md's Test Gate table.

## Self-Verification Checklist

**DO NOT COMMIT.**

- [ ] `go build ./...` clean.
- [ ] `go test ./internal/agent/ -run 'TestDelegatedSession' -p 2` green with pasted RED evidence.
- [ ] `go test ./internal/agent/ -run 'Delegate|Dispatcher|Executor' -p 2` green — zero regressions in the delegate family.
- [ ] Refusal happens BEFORE `registry`-mutating/permission paths and before `e.Execute` reaches `executeToolWithRetry` — stub-side-effect flag proves it.
- [ ] Top-level (depth-0) behavior byte-identical: the added block is unreachable without a stamp.
- [ ] No edits to `schedule_register.go`, tool files, or `internal/session/*`.
- [ ] `git status`: exactly `internal/agent/executor.go` + `internal/agent/delegate_test.go`.

## Completion Report Format

```
LEAF 02/03 — delegated scheduling guard
STATUS: COMPLETE | DELTA | BLOCKED
Files changed: <paths + line deltas>
RED evidence: <stub-ran-under-child-ctx failure output>
GREEN evidence: <one line per verify command>
Contract notes: census count asserted (13); refusal audit-line decision
  (logPermissionDecision called or not, and why)
Unacted observations: <file:line of resume/steering ctx paths that may
  bypass the depth stamp — delegate.go:462 runChildTurn callers; what; why
  not acted on>
```

## Review Checklist (For Review Agent)

- [ ] Gate placement is BEFORE any execution side effect and AFTER the toolName/args extraction; it cannot be bypassed by the batch paths (`executor.go:2382/2467/2492/2536` all funnel through `e.Execute` — confirm, they do).
- [ ] Category match is exact `"scheduling"`; `"general"` fallback for non-Categorizer tools never trips it.
- [ ] Error contains the verbatim token; model-facing wording actionable (parent-session pointer).
- [ ] depth>0 predicate choice documented vs. the rejected ChildDescriptor/session-origin alternative (session `origin=="agent"` would also catch non-delegate agent-created sessions — WRONG scope; dsh doctrine is delegation, depth is delegation).
- [ ] No new test FILE created (append rule held).
- [ ] Report lists the resume-path residual.

## Notes

- Why not the brief's `schedule_guard.go` wrapper: per-tool Execute edits
  would (a) touch every builtin scheduler file — file-budget and serial-
  chain violation, (b) miss the pre-execution boundary semantics dsh
  pins, (c) still not survive new tools; the category-keyed dispatch gate
  is strictly stronger and is the brief's own RECOMMENDED fallback
  ("executor tool-dispatch gate … extend that production gate") once the
  "existing gate" assumption is corrected to "new gate."
- The census test stubs the category (agent package cannot construct
  builtin tools — import cycle). The REAL 13-name category truth is owned
  by leaf 01/02's provider registration; if a future tool joins the
  category without joining the census list, the daemon-side
  `registry_parity_completeness_test.go` still boots the live registry —
  add nothing there; the gate covers by category, the census documents
  intent.
