# 304-FOCUSED-NOW — meept Tasks tab sketch

## Stance
"What is happening NOW" — a single-thread-of-work pane. One big hero card for the
active (executing) task dominates the viewport: name, goal_id, assigned agent,
ticking elapsed timer, token_usage counter, and a live terminal-style step stream.
Everything else is a collapsed one-line row that expands on click.

## Key choices
- **Hero + stream as centerpiece.** The stream appends real bus/WS topic names
  (`agent.progress`, `step.review_completed`, `task.review_completed`,
  `task.completed`, `task.pending_approval`) as line prefixes — the labels are the
  actual event surface from internal/bus/critical.go and internal/comm/AGENTS.md,
  not invented strings. Step states walk pending→running→(reviewing→)completed
  per internal/task/step.go.
- **Real wire model.** All task fields (id, name, state, project_dir, goal_id,
  assigned_agent, total_jobs, completed_jobs, failed_jobs, token_usage, created/
  started/updated_at) mirror internal/task/task.go. States use the exact enum.
- **Attention strip** sits at top for awaiting_approval items with orange lock,
  `task.approve` / reject feint buttons; approving animates the item away, shows
  a "(feint)" toast, and marks the task so it is promoted to hero first when the
  current hero finishes.
- **Continuous promotion.** When the hero task completes (stream rolls all 6
  steps), the next queued task (approved gate first, else pending, else active)
  auto-promotes to hero and its cycle starts. Runs forever.
- **Filter** toggles completed/failed rows in the collapsed list.
- **Escape** collapses all expanded rows, deselects back to hero, dismisses toast.
- meept cyberpunk theme: #000 bg + faint radial, #101014/#16161c panels,
  #2a2a32 borders, #ff6600 accent, #00ffaa/#ff4d4d/#ffcc00 semantics,
  ui-monospace stream, 6px radius, 1280x800.

## Trade-offs
- Only one hero at a time — no split view of two executing tasks (their rows stay
  collapsed; detail micro-panel on click compensates).
- Ages/time are mocked at snapshot time; elapsed ticks live, ages are static.
- No per-step drilldown UI beyond stream lines + detail panel (kept the pane
  single-thread-of-work by design).
- Plain JS timers, no framework; fine for a throwaway mockup, not for real state
  handling.

## Best for
Validating the "terminal-tail + hero" mental model of the Tasks tab: does a live
step stream plus minimal collapsed rows answer "what is meept doing right now?"
at a glance. Not for testing dense multi-task grid layouts or approval workflows
at scale (see sibling sketches).
