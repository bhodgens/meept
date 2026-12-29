# Tasks Visualization -- rail Tasks section data contracts

The Flutter **Tasks** section (`ui/flutter_ui/lib/features/tasks/
tasks_section.dart`, mounted for `GuiSection.tasks` from `section_content.dart`)
is the owner-picked 302-tree-outline surface: a state filter strip over a
goal > plan > phase > task tree plus a task-inspector detail pane (header, step
table, per-step evidence and tool-call timeline). It renders live durations
from one local 1s ticker and reads the per-step ledger for the timeline.

This doc is the contract for the three HTTP surfaces behind it, the persisted
ledger that makes the timeline survive a daemon restart, and the timestamps
that drive the durations. Tree that built it:
`plans/tasks-visualization-fidelity/master.md` (COMPLETE 2026-12-27).

**Surface ownership (2026-12-28).** The drawer **Tasks** tab
(`features/home/widgets/drawer_tasks_tab.dart`, `DrawerTasksTabBody`) and the
legacy master-detail `features/tasks/tasks_tab.dart` pane are RETIRED: the
section above is the only tasks surface, so no second mounted tasks pane
exists. Consequences, deliberate and pinned in
`test/features/tasks/tasks_section_test.dart`:

- scope is the **active project** (`task.project_dir` under the project's
  `local_path`), not the active session; a project switch clears every cache
  and re-reads the list;
- rows with no `project_dir` cannot be attributed and are counted in a muted
  note instead of being merged into the tree;
- the drawer's `include lineage` toggle and its session-scoped task fetch
  retired with the drawer pane (no session scope left to widen);
- the drawer's 5s step poll retired too: the section's only timer is the
  local duration ticker (no I/O, TickerMode-gated).

## Layout and keyboard grammar

| Piece | Mockup source | Behaviour |
|---|---|---|
| filter strip | `#filters` | `all / pending / executing / awaiting_approval / blocked / completed / failed`; narrows rows only, never phase heads or counts |
| tree pane | `#treePane` | goal head (done/total) > plan block (state, phases/steps) > phase sub-groups when a plan's steps carry >1 phase > task rows (glyph, id, name, jobs, live duration for non-terminal) with the selected task's steps nested |
| detail pane | `#detail` | task inspector: state / agent / plan / phase / started / elapsed, the grouped step table, and the inspected step's evidence + tool-call timeline |
| keys | `document.keydown` | `j`/`k` (and arrows) move, `enter` opens, `-` collapses the selected task's plan, `+` expands all, `escape` backs out one level; every action also has a click path |

## Routes

| Method | Path | Handler | Returns |
|---|---|---|---|
| GET | `/api/v1/tasks` | `handleTaskList` | Task list; each task carries the IC2 plan join (`plan_id`, `plan_name`) resolved from its `goal_id` |
| GET | `/api/v1/tasks/{id}/steps` | `handleTaskSteps` | `{"steps": [...], "count": N}` -- the step rows the tab tree is built from |
| GET | `/api/v1/tasks/steps/{step_id}/tool-calls` | `handleStepToolCalls` | `{"step_id", "conversation_id", "calls": [...], "source"}` -- the per-step tool-call ledger |

All three are registered in `internal/comm/http/server.go` (the tool-call route
at the `GET /api/v1/tasks/steps/{step_id}/tool-calls` line in the task-endpoint
block) and handlers live in `internal/comm/http/api_handlers.go`.

## IC2 plan join on the task list

`GET /api/v1/tasks` does not import `internal/plan`. The task service carries a
`PlanLister` seam (`Task.SetPlanLister`) that performs ONE batched
`ListPlans(ctx, "", 1000)` lookup per list request and maps `goal_id` ->
`plan_id`/`plan_name`. It is wired twice, once per transport: the HTTP service
registry (`internal/services/service.go`, from `cfg.PlanStore`) and the RPC
`task.list_extended` handler (`internal/daemon/daemon.go`). A nil store keeps
tasks plan-less; a lookup error fails the join rather than the list.

## Step rows and timestamps

`GET /api/v1/tasks/{id}/steps` returns the `task.TaskStep` rows verbatim under
`steps` (`count` is the same list's length). Fields the tab depends on:

| JSON key | Meaning |
|---|---|
| `id`, `task_id`, `sequence` | identity and order |
| `state` | `StepState` (`pending` ... `scheduled`/`running` ... terminal) |
| `phase` | phase/milestone group the drawer renders as a tree node |
| `started_at` | RFC3339, first write that enters `scheduled`/`running` (IC3, migration 35) |
| `completed_at` | RFC3339, first write that enters a terminal state (IC3/FQ-1, migration 37) |
| `tool_calls` | the persisted ledger (`omitempty`) -- see below |
| `evidence`, `claims`, `validated`, `review_verdict` | evidence rows and review outcome the expander shows |

Both stamps are COALESCE first-transition-only, so a later state write cannot
rewrite them, and both are OMITTED from JSON when unset (pending steps and
pre-migration rows) -- the GUI never sees a zero year. A finished step's
duration is `completed_at - started_at`; a running step is timed against
`started_at` on the client clock.

## Per-step tool-call ledger

### Write path

1. The executor publishes `tool.execution.complete` per tool call
   (`conversation_id`, `tool_name`, `success`, `args_summary`, `result_size`,
   `duration_ms`, `error`, `timestamp`).
2. `AgentJobProcessor` subscribes to that topic once (`WithBus`) and its
   `toolEvidenceCollector` records one ORDERED entry per well-formed
   completion, success or failure. Only step-job conversations
   (`"step-<taskID>-<stepID>"` prefix) are retained -- chat/voice/employee
   turns are dropped so the map cannot grow for ledgers nobody drains. Bounds:
   100 calls per conversation, 64 tracked conversations, `args_summary` 200
   runes, `error` 500 runes (rune-safe, never splitting a multibyte
   character).
3. On the step job's completion path the envelope carries the drained
   `tool_calls` list; `internal/agent/tactical.go` persists it with the
   dedicated `StepStore.SetToolCalls` writer (the full-width step `Update` path
   does not touch the column, so later updates cannot erase it).
4. The step conversation id is deterministic and reused across retries, so the
   job processor discards any leftover ledger BEFORE the new attempt's tools
   run -- a prior attempt's calls can never leak into this attempt's timeline.

Persistence is `task_steps.tool_calls` (JSON array, migration 36); an empty
ledger clears the column.

### Read path

```bash
curl http://localhost:8081/api/v1/tasks/steps/step-abc/tool-calls
```

```json
{
  "step_id": "step-abc",
  "conversation_id": "conv-step-task-1-step-abc",
  "calls": [
    {
      "tool": "read_file",
      "args_summary": "path=internal/task/step.go",
      "result_size": 4210,
      "duration_ms": 12,
      "timestamp": "2026-12-27T10:00:00Z"
    }
  ],
  "source": "step-conversation"
}
```

| Field | Meaning |
|---|---|
| `calls` | always an array (empty when the step recorded none), ordered by completion |
| `calls[].tool` | tool name as executed |
| `calls[].args_summary` | bounded argument preview (200 runes in the collector, 200 in the fallback) |
| `calls[].result_size` | result bytes; `0` when not measured (session-store fallback) |
| `calls[].duration_ms` | call duration; `0` when not measured (session-store fallback) |
| `calls[].error` | present only on a failed call (bounded 500 runes) |
| `calls[].timestamp` | RFC3339, collector clock when the completion carried none |
| `source` | always the literal `step-conversation` today -- see the caveat below |

Status codes: `400` empty `step_id`; `503` when the task service is not
wired; `404` for an unknown step AND for a step the viewer cannot see (no
oracle); `200` with an empty `calls` array for a step that has no conversation
and no calls.

**Fallback.** When the persisted ledger is empty AND the step carries a
`conversation_id` that resolves to a visible session row, the handler reads the
session messages store's tool calls through the same query
`GET /api/v1/sessions/{id}/messages?include_tool_calls=true` uses and maps them
into the same `calls` shape with `result_size = 0`, `duration_ms = 0`. An
invisible or unresolvable session is treated as absent (no oracle). Steps
recorded before migration 36 therefore still render a timeline, and the tab
shows what the session transcript has rather than nothing.

**Caveat (documented as-is).** `source` is written as the constant
`step-conversation` on both paths, so it does NOT distinguish a persisted
ledger from the session-store fallback. A caller must not use `source` to tell
the two apart; the durable signal is `result_size`/`duration_ms` being `0`.

**SEC-2 visibility.** Steps carry no owner column, so the route inherits
visibility from the owning task's linked sessions: the step is viewable when
any linked session that resolves to a row is visible to the request's viewer;
a viewer-present request whose owning task cannot be resolved fails CLOSED, and
a nil viewer (legacy single-key mode) sees everything.

## GUI consumption

`tasks_section.dart` fetches the ledger when a step row is inspected
(`tasks-step-row-<id>`) and renders three explicit terminal states instead of
inventing rows: fetch failure (`tasks-step-tool-calls-unavailable` +
`tasks-step-tool-calls-retry`), empty ledger
(`tasks-step-tool-calls-empty`), and the timeline (`tasks-step-tool-calls`).
Fetches are guarded by a generation token plus a mounted check, so a stale
in-flight response from a previously selected step cannot paint into the
current one. The client helper is `SdkClient.getStepToolCalls`
(`ui/flutter_ui/lib/services/sdk_client.dart`).

Steps are read through `GET /tasks/{id}/steps` on open (fresh every time, one
in-flight fetch per task, generation guarded) and through the bounded tree
prefetch that feeds the phase level. Durations come from `started_at`/
`completed_at` on those rows, re-rendered by the section's local ticker.

## Schema history

| Migration | Change |
|---|---|
| 35 | `task_steps.started_at` (execution start stamp) |
| 36 | `task_steps.tool_calls` (per-step ledger; this doc) |
| 37 | `task_steps.completed_at` (terminal completion stamp) |

The registry contract (contiguous versions, forward-only, panic-on-invalid at
init) is `docs/workflows/migrations.md`.

## Edge Cases

- **Pre-migration steps** have NULL `started_at`/`completed_at` and no
  `tool_calls`; the section renders them with no duration and the empty-ledger
  line.
- **Non-step conversations** (chat, voice, employee) are never retained in the
  collector, so a chat turn's tools can never appear under a task step.
- **Retries and requeues** reuse the same conversation id; the discard-at-start
  rule keeps attempts separate.
- **A corrupt or cleared ledger** degrades to the session-store fallback (when a
  conversation id resolves), never to a hard error.
