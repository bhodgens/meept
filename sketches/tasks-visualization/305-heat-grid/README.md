# 305-heat-grid

## Variant: compact fleet heatmap

### Design stance
Fleet-scale activity at a glance: one row per plan, one column per day, so "is the fleet moving and where is it stuck" reads off the grid in a second.

### Key choices
- Rows = 3 plans + `ungrouped`; columns = last 14 days (calendar-heatmap layout, GitHub-contribution-graph familiar).
- Cell intensity = completed count + live presence (executing/testing weighted 1.5×), orange accent scale. Tint overrides: ≥34% failed/blocked → red tint; ≥30% awaiting_approval → `#ffcc00` gate tint. Tiny dot strips on each cell show fail/gate/live presence beyond raw intensity.
- Hover → tooltip chip: day totals, per-task state + name + token_usage (top 6).
- Click cell → day detail panel (task chips + state counts); click chip → task micro-detail using the exact wire-field names from `internal/task/task.go` (id, state, goal_id, project_dir, assigned_agent, total/completed/failed_jobs, token_usage in/out, created_at, updated_at) plus gate hint (`task.approve/task.reject`, threshold 5).
- Right-side today strip: six mini lanes (pending / executing / awaiting_approval / blocked / completed / failed) with counts, total, tokens-today.
- LIVE feint: after ~3s one pending task flips to executing, the today-strip recounts, and today's cell pulses once; loop clock ticks every second.
- State filter chips re-tint the grid (recompute intensity over the filtered subset) and filter tooltips/panels.

### Trade-offs
- Strong at: spotting dense vs dead days, per-plan throughput, and where attention (gates) is piling up — all in one glance; dense but readable at 1280×800.
- Weak at: individual task browsing (14×4 cells cap the dataset on screen), no drill-down beyond one task, day-of-week alignment not shown, no multi-day trend line.

### Best for
Fleet-scale status overview in the Tasks tab drawer — the "morning check" view: which plans moved, which days went dark, and what needs approval now.
