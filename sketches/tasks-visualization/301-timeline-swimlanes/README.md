# 301 — Timeline Swimlanes (Tasks tab mockup)

One self-contained `index.html`. Plain JS, no frameworks, no CDN. Viewport target 1280×800.

## Stance

Tasks are horizontal **lanes by state** — pending | executing/testing | awaiting_approval (gates) | blocked | completed | failed — flowing left-to-right across the hours of today. Time answers "where did this task's life go"; lanes answer "what needs my attention right now". Gates sit in their own lane so the approval queue is a single glance: orange dashed-border cards with a lock glyph. A yellow time cursor shows "now" against every lane at once.

## Key choices

- **State = lane, not color-on-one-row.** Six fixed lanes with meept palette per state; y-position encodes state, x encodes time. Filtering dims non-matching lanes instead of hiding them, so lane structure stays stable.
- **Gates are visually louder than everything else.** Dashed orange border + 🔒 glyph + `awaiting_approval` lane. Detail drawer shows which gate kind fired (`needs_info` step review vs `task_approval` step-threshold, citing `orchestrator.task_approval_step_threshold`).
- **Card width = task duration** (created_at → updated_at), with an inline jobs progress bar (green done / red failed segments) so long tasks read as "long" without opening the drawer.
- **Live feint loops forever:** a pending task ticks → executing every ~4s, jobs/step stream advance, it completes, cools down for one cycle, resets to pending and repeats. Restart-safe, no state persistence needed.
- **Hover tooltip** = age (from created_at) + token_usage + last update time — the two things you check before clicking.
- **Real wire model:** field names, state enums, and step states mirror `internal/task/task.go:17-111`, `internal/task/step.go:144-270`; RPC names (task.approve / task.reject), attention kinds, and plan/queue context appear in gate notes.

## Trade-offs

- **Lane y-axis wastes vertical space** vs a compact list, and completed/failed lanes get long idle tracks — acceptable at 12 tasks, would need collapsing at 50+.
- **Fixed 06:00–24:00 window** drops pre-6am-created tasks to the left edge (clamped, not lost); a scrollable/zoomable axis was out of scope for a mockup.
- **Card labels truncate** on short durations; full name is in tooltip + drawer.
- **Simulated time** for the live tick uses wall-clock `now` for the cursor, so the cursor and card ends stay consistent by construction.

## Best for

- Spotting the approval queue instantly (dedicated gate lane + dashed orange cards).
- Reading task *durations and overlaps* across the day — which lanes were busy when.
- Reviewing a specific gate before task.approve/task.reject: drawer shows steps, verdicts, and threshold context.
- Watching work move between states live (pending → executing → completed) without a refresh.
- Not ideal for: comparing tasks across goals/projects (no grouping by goal_id), or dense backlogs >20 tasks per lane.
