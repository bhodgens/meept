# 303-CARD-KANBAN — meept Tasks tab (drawer) sketch

Single self-contained HTML mockup: kanban board of tasks grouped **by task state**,
per the meept GUI drawer Tasks tab.

## Stance

Kanban columns ARE the task states: `pending | executing | awaiting_approval |
blocked | completed | failed`. Internal states `planning` and `testing` render
inside the **executing** column with a sub-state chip (and `rejected`/`cancelled`
render in failed) — six real-state headers instead of ten near-empty columns.
Column hints + chips always show the real internal state name.

## Key choices

- **Real data model**: wire fields exactly per `internal/task/task.go:49-111`
  (id, state, project_dir, goal_id, assigned_agent, total/completed/failed_jobs,
  token_usage, linked_sessions, created/started/updated_at). Steps use
  `internal/task/step.go:144-162` states (needs_info/reviewing/skipped shown live
  in the drawer) with review_verdict / review_reason rendered on the needs_info step.
- **Fake dataset**: 12 tasks across 3 plans (ws-filter parity, strategist-usa
  data audit, longmemeval harness rerun); 2 awaiting_approval (one needs_info),
  1 blocked, 3 executing/testing, 2 pending, 3 completed, 1 failed.
- **Gate UX**: awaiting_approval cards carry an orange 🔒 gate badge; drawer shows
  feint `task.approve` / `task.reject` buttons (real RPC names) and notes
  `orchestrator.task_approval_step_threshold = 5` + attention kinds.
- **Drag-feint**: HTML5 draggable; target column highlights; drop consults a
  transition map derived from the task state machine — valid → toast
  `state transition: executing → awaiting_approval (feint)`, invalid → error toast
  and card reverts. No persistence anywhere.
- **Live feint**: `task-20261226-0047` ticks pending → executing after ~8s, then
  progress/steps/tokens tick up; at 100% jobs it transitions to `testing`, flying
  into the executing column with a glow animation. Footer shows QueueJob WIP
  (pending/claimed/processing/completed/failed/dead) and priorities 1-4.

## Trade-offs

- Merged executing column loses per-step planning/testing granularity on the
  board (chip + drawer recover it) in exchange for fewer, real-state columns.
- Feints only: drag transitions and approve/reject do not persist or validate
  against a live daemon; the transition map is a hardcoded subset of the real machine.
- No frameworks/CDN; dense 1280×800 target; ~35KB.

## Best for

Deciding whether state-first kanban (vs plan-first or list) reads better for the
meept Tasks tab, and reviewing the gate/approval interaction affordances before
wiring real RPCs.
