# 302-TREE-OUTLINE — meept GUI Tasks tab sketch

## Stance
Goal > plan > task > steps rendered as an indented, collapsible tree with per-state
glyphs. This is the densest of the three directions and mirrors the meept TUI's
tasks/jobs/lineage views most directly.

**SELECTED — owner pick 2026-12-27.** Extended in place with a 3-level
introspection drill-down (spec below).

## Key choices
- **Glyphs over badges**: ✔ completed, spinner (CSS `@keyframes`) running/executing/testing,
  🔒 padlock for awaiting_approval/reviewing, ✘ failed/rejected/cancelled, dashed circle
  pending/planning/ready, ⊘ blocked/needs_info, ↷ skipped. Glyph column is fixed-width so
  rows scan vertically.
- **Exact wire names**: task states from `internal/task/task.go:17-35`, step states from
  `internal/step.go:144-162`, plan/phases from `internal/plan/plan.go`. Detail panel shows
  every wire field (goal_id, project_dir, assigned_agent, jobs counters, token_usage,
  created/updated).
- **Live feint**: a 2.6s interval walks `task-20261226-0054` through
  pending → executing, steps pending → running → completed, then loops the task reset.
  Spinner animates throughout.
- **Filters** are chips that *dim* non-matching tasks (not hide) so tree shape stays stable.
- **TUI parity keyboard**: j/k (and arrows) move selection, Enter opens the inspector,
  +/- collapse branches, Esc backs out one level.
- Rejected steps surface `review_verdict` + full `review_reason` inline in the tree and
  inspector. Inspector shows task.approve / task.reject buttons and the
  `orchestrator.task_approval_step_threshold = 5` gate hint.

## Introspection drill-down (3 levels) — added 2026-12-27

Answers "what did the agents actually do". Plain JS, no CDN, cyberpunk tokens; fake data
mirrors the real wire models:

- Evidence rows: `pkg/models/evidence.go:40-53` — `{type, subject, value, timestamp,
  source}`; types include `file_hash, file_exists, file_deleted, api_response, db_row,
  process_exit, shell_output, transcript_fetched, transcript_hash`.
- `linked_sessions[]`: `internal/task/task.go:64` (joins to session transcripts).
- Steps carry `review_verdict / review_reason / claims / token_usage / agent_id`
  (`internal/task/step.go`); the tool-call timeline feints the per-turn route/model/latency
  of the C5 dispatch-trace endpoint.

### Level 1 — the tree (existing)
Each task row is now clearly clickable as an affordance in its own right: a `›` chevron,
stronger hover (bg + border highlight + chevron turns accent), `role="button"`,
`tabindex="0"`, `aria-expanded` reflecting the inline step expansion, and Space toggles
expansion while Enter/click opens the inspector. Step rows in the tree are also
inspectable (click/Enter jumps straight to level 3 for that step).

### Level 2 — task inspector (the detail panel, now a drawer-style overlay)
Clicking a task opens the inspector over the right pane (slide-in animation):

- **Task header**: name, state glyph + state chip, plan binding (`plan_id`), goal_id,
  project_dir, assigned_agent, progress `completed/total` jobs (+failed), token_usage,
  created_at/updated_at, computed age.
- **Step list**, grouped into active / queued-blocked / done. Each row: `›` chevron,
  sequence, state glyph, description, state, review-verdict chip (approved/rejected/
  reviewing), agent_id, token_usage as a per-step duration proxy. Clicking a row opens
  level 3. Rejected steps repeat their review_reason inline.
- **Linked sessions**: one card per `linked_sessions[]` entry — session id, agent,
  started_at, turn count, and a `view transcript` toggle that expands a scrollable
  pre-block of the feinted transcript (per-turn `tool · args → result · route · latency`).

### Level 3 — step detail (evidence view)
Clicking a step in the inspector opens the step's evidence view:

- **Evidence table**: one row per Evidence — type badge (color-coded by type), source
  tool, subject (mono), value (truncated, click to expand inline), timestamp.
- **Tool-call timeline**: vertical timeline of the agent's tool calls for the step,
  sourced from the linked session transcript — `t01 tool args → result-size · duration`,
  error turns tinted red. Fake but realistic entries.
- **Review verdict + reason** when reviewed (approved=green / rejected=red box);
  `validated` + `validation_error` surface in the header kv block.
- **Claims + token usage footer**: bulleted agent claims, then a footer with step
  token_usage, task total, and the transcript session id.

### Navigation & a11y
- Breadcrumb back: `tasks ▸ <task-id> ▸ step N`; crumb buttons jump to their level.
- Escape pops one level at a time (step detail → inspector → tree); `✕ esc` button in
  the crumb bar closes fully.
- Everything keyboard-navigable: rows are focusable (`tabindex="0"`) with
  `:focus-visible` outlines, Enter/Space activate, `aria-expanded`/`aria-haspopup` on
  toggles, `aria-label`s on rows and crumbs.

### Drill-demonstrable fake data
`STEP_DETAIL` covers steps across states: a completed step with a full evidence table +
timeline (`task-0042.1`), the failed repro step with `process_exit` evidence and red
timeline turns (`task-0045.0`), the rejected BLS backfill step with a review_reason and
`db_row`/`shell_output` evidence (`task-0053.1`), and a completed pprof-capture step
(`task-0061.2`). Sessions live in `SESSIONS` / `TASK_SESSIONS` maps keyed by session id.

## Trade-offs
- Dimming instead of hiding keeps context but means filtered-out tasks still occupy rows.
- Fixed 470px inspector pane (widened from 380 for evidence tables); no responsive
  breakpoints (mockup targets 1280×800).
- Continuous live loop mutates dataset objects in place — fine for a throwaway mock.
- Evidence values truncate at ~124px; click-to-expand is per-value, not per-table.

## Best for
Users who already live in the TUI and want the GUI drawer to feel identical: dense,
monospace-heavy, keyboard-drivable, status-glyph scannable — plus a full audit trail
drill (evidence + tool-call timeline + transcripts) when they want to know what the
agents actually did.
