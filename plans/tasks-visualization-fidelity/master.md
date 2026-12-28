# Tasks-Visualization Fidelity: master orchestrator

> Status: COMPLETE 2026-12-27 (both leaves — see the Completion Tracking
> Table). This header previously still read PENDING while the tree had closed;
> corrected 2026-12-27 per the bughunt0927 scope-H docs-truth audit (finding
> H-07). The authored stamp (2026-12-28) is left exactly as written.
> Owner pick: 302-tree-outline with
> introspection drill (mockup:
> `.scratch/sketches/tasks-visualization/302-tree-outline/index.html`).
> Implemented: drawer_tasks_tab.dart (5d60fd88e) with 4 named data gaps.
> This tree closes those gaps.

## Goal

Bring the drawer Tasks tab to full 302-mockup fidelity by closing the four
data gaps named in commit 5d60fd88e, plus the mockup's tool-call timeline
(per-step, not session-wide).

## Requirement Traceability

| Req | Requirement | Resolves in |
|---|---|---|
| R1 | Per-step tool-call attribution: each step's evidence view shows the tool calls THAT STEP's agent made | 01-daemon (stamps), 02-gui (renders) |
| R2 | Plan-grouped tree with real plan names + phase level | 01-daemon (joins), 02-gui (renders) |
| R3 | Step durations for non-terminal steps | 01-daemon (started_at), 02-gui (renders live) |
| R4 | Task-inspector tool-call timeline sourced per-step (mockup L3) | 01-daemon + 02-gui (R1 consumer) |

## Interface Contracts (frozen)

### IC1: step tool-call attribution (R1/R4)

Wire: `task.steps` rows gain `conversation_id` (already persisted,
internal/task/step.go:309 — additive JSON field, empty for legacy rows).

New HTTP route: `GET /api/v1/tasks/steps/{step_id}/tool-calls` ->
`{step_id, conversation_id, calls: [{tool, args_summary, result_size,
duration_ms, error, timestamp}], source: "step-conversation"}`.

Sourcing rule (AMENDED 2026-12-27, see IC1 amendment below): the step row's
persisted per-step tool-call ledger is the primary source; the session
messages store is the fallback for a step whose conversation id resolves to a
session row. Handler lives beside handleProjectRebind in
internal/comm/http/api_handlers.go.

### IC1 amendment (orchestrator ruling, 2026-12-27)

Verified premise break: step jobs execute under an ephemeral conversation id
(`step-<taskID>-<stepID>`, internal/daemon/components_surfaces.go Process) and
never persist transcript rows to the session messages store (that store is
written only by the chat lane's persistExchangeWithTurn; step.ConversationID
is stamped only by orchestrator phase transitions as
`phase-<phaseID>-<stepID>`). A route reading only the messages store by
step_conversation_id returns empty for every executed step (vacuous green).

Frozen wire contract (unchanged): route path and response shape above.

Amended sourcing:
1. Per-step tool-call ledger persisted on the step row at step-job completion
   (additive `task_steps.tool_calls` JSON column, migration step after the
   current highest; TaskStep gains `tool_calls` array of
   {tool, args_summary, result_size, duration_ms, error, timestamp}).
2. Capture: the executor's `tool.execution.complete` event gains
   `args_summary` (bounded, use the existing summarizeArgs helper),
   `result_size`, `error`, `duration_ms`, `timestamp`; the AgentJobProcessor's
   per-conversation collector records the list and drains it into
   result["tool_calls"] at step completion; TacticalScheduler.OnJobCompleted
   persists it via a new StepStore setter.
3. Route: step row is the primary source; if the row carries no persisted
   calls and step.ConversationID resolves to a session row, fall back to the
   session messages store tool-call query (the original plan text).
4. Unknown step -> 404; step with no conversation and no calls -> empty calls
   + source "step-conversation".

### IC2: plan join (R2)

`task.list_extended` rows gain two additive fields: `plan_id` (resolved via
goal_id -> plan.goal_id lookup the GUI does manually today) and `plan_name`
(denormalized at resolve time). The HTTP task list (`GET /api/v1/tasks`,
services.TaskService.List — the route the Flutter GUI actually consumes)
carries the same `goal_id`/`plan_id`/`plan_name` join fields (orchestrator
delta, 2026-12-27: the GUI reads /api/v1/tasks, not the RPC
task.list_extended). Phase level: `task.steps` rows gain
`phase` (already persisted, internal/task/step.go:543 — additive). GUI tree
gains plan-name heads and phase sub-groups ONLY when >1 phase exists.

### IC3: step started_at (R3)

`task.steps` rows gain `started_at` (RFC3339, null for pending) AND
`completed_at` (RFC3339, null for non-terminal; additive `task_steps.completed_at`
column, migration 37; UAC delta 2026-12-27 — the TaskStep wire had no
completed_at, so terminal durations were impossible). started_at stamps on the
first transition to StepRunning OR StepScheduled (production dispatch writes
StepScheduled; UAC delta 2026-12-27). Duration = completed_at - started_at;
GUI renders live (now - started_at) for active steps.

## Child index

| child | scope | deps | est |
|---|---|---|---|
| 01-daemon.md | IC1+IC2+IC3 server side: step conversation_id+phase in task.steps payload, started_at transition, task.list_extended plan fields, tool-calls route, tests | none | ~18K |
| 02-gui.md | drawer_tasks_tab renders phase level, live durations, per-step tool-call timeline via IC1 route; removes the four gap notes | 01-daemon | ~20K |

Sequential: 02 depends on 01's wire fields. Single files-per-child; both fit
one agent each.

## Test Gate

| Req | unit | e2e/manual | status |
|---|---|---|---|
| R1 | step_visualization_test.go + step_tool_calls_route_test.go + executor/tactical/daemon ledger tests | live UAT: step detail shows per-step timeline from the route | PASS |
| R2 | registry_list_extended_plan_test.go + task_service_plan_join_test.go | live UAT: tree shows plan names + phase groups | PASS |
| R3 | TestStepStore_SetStateSetsStartedAt + TestStepStore_SetStateSetsCompletedAt + roundtrip/migration tests | live UAT: running/scheduled step ticks, terminal shows completed_at - started_at | PASS |
| R4 | = R1 consumer (drawer_tasks_tree_test.dart FQ-4/FQ-7 cases) | = R1 manual | PASS |

## Execution Budgets

| leaf | wall | tool calls | thinking | gate exceptions |
|---|---|---|---|---|
| 01-daemon | 25m | 60-100 | full | go test ./internal/comm/http (~100s, named) |
| 02-gui | 25m | 50-90 | full | targeted flutter suites (~120s, named) |

Dispatch policy: sequential (02 after 01 reaches REVIEWED). Children do NOT
commit; orchestrator reviews in-session and commits per leaf.

## Dispatch Protocol

Sequential: dispatch 01-daemon first; on its return, review in-session
(verify IC1-IC3 field names verbatim, run go tests), commit, then dispatch
02-gui naming 01's landed commit. Leaf agents: "Do NOT commit. Do NOT run
git add. Write code, run tests, report results only." Re-dispatch past 2x
budget only the missing half (pitfall 25). Discovered issues: the leaf
reports every NEW problem found with evidence; the orchestrator files a
GitHub issue at discovery.

## Review Checklist (orchestrator, in-session per leaf)

- Contracts IC1-IC3 field names match master verbatim (grep the diff)
- 01: no new storage; started_at in the running transition only; route auth
- 02: ticker stops off-pane; timeline per-step; legacy rows decode
- No debug artifacts/TODOs; format clean; scope = touched files only

## Coding Conventions

Go: gofmt, go vet, table-driven tests, error wrapping with %w. Dart: the
repo's stub-subclass test convention, palette roles only (zero hex),
loading.dart for in-flight states, POL-05 activation-timer idiom for
drawer fetches.

## Completion Tracking Table

| leaf | status |
|---|---|
| 01-daemon | COMPLETE 2026-12-27 (9cedd9bb9, 4aff89713; UAC fixes 4c0e65edb) |
| 02-gui | COMPLETE 2026-12-27 (7f04797bf; UAC fixes b5b68e76c) |

Tree COMPLETE 2026-12-27. UAC review: .scratch/qa-review-2026-12-27-tasks.md
(4 audit domains, 35 findings filed: #445-#462 fixed+closed, #463-#479 open
deferred). Integration gates: full flutter suite 1530 pass, go build/vet green,
go test task/services/comm-http green, make graphs-check/docs-check green, live
headless-browser UAT on the mock daemon green before and after the UAC fixes.

## Integration Test Plan

After both leaves REVIEWED: full flutter suite + go vet ./internal/comm/http
./internal/task; manual: drawer tasks tab on a live daemon with a completed
task — verify plan names, phase groups, live durations, per-step timeline.
Docs: make docs-check (http route addition may touch generated docs).

## Non-goals

- Goal titles endpoint (goals stay id-only; separate future work)
- Editing the 302 mockup further (it is the spec, already introspection-extended)
