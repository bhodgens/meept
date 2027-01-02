# 005 - heatmap burndown

## stance

Replace the gantt bar as the *default* presentation mode with a per-plan
**daily token heatmap** on the shared 30-day axis. Time is read as
**intensity**, not geometry: every plan row is a full-width strip of 30
cells, so gaps, bursts, front-loading, and "drafting trickle" states are
visible at a glance without reading dates. Rows keep a conventional
progress bar, tok, and $ cost column. A burndown strip (tok/day bars +
cumulative $ line) sits under the grid and summarizes the visible
project. Classic gantt modes (flat, hierarchical, dependency) remain as
toggles for when you do care about calendar position.

## layout

- 2-pane: project picker as a dropdown in the top bar (not a project
  list pane), maximizing width for the 30-column grid.
- top bar carries per-project totals: tok, $, weighted % complete, and
  a dot-per-plan state count strip.
- rows: `200px meta | 30-cell lane | tok | cost`, vertical scroll.
- bottom: burndown panel (bars = tok/day across visible plans, yellow
  polyline = cumulative $ at the project's blended cost/tok).

## modes (toggle in top bar)

- **heatmap** (default): token intensity per day per plan; brighter
  orange = more tok burned that day.
- **flat**: one bar per plan, dashed when extending past the 30d window.
- **hierarchical**: chevron collapses/expands phase sub-bars under the
  plan bar (phases sized by step share), plus phase sub-rows.
- **dependency**: flat bars + dashed orange arrows for the two real
  dependencies (gui <- classifier, async <- voice).

## key choices

- heatmap color is opacity-only (`rgba(255,102,0,α)`) so no extra hex
  tokens are introduced; zero-burn days stay faint white.
- deterministic seeded RNG (mulberry32 keyed on plan id) generates
  per-day burn: complete plans are front-loaded, executing plans ramp
  toward today, pending/draft plans show a tiny trickle. No data file.
- the burndown's cumulative-$ line uses blended cost-per-tok of the
  project; hover a bar for that day's project burn.
- tooltips: heatmap cells give day-level burn + burned-so-far tok/$;
  bars give dates, duration, tok, cost, state.

## trade-offs

- heatmap cells are thin (30 per row at 1280px minus meta/tok/cost
  columns); day-level precision is honest but reading *exact* start/end
  dates requires switching out of heatmap mode.
- calendar position is lost in the default mode — a plan's absolute
  window is only in the detail pane and tooltips. If the owner wants
  "when did this run" as the primary read, this variant is wrong.
- 2-pane means no persistent project list; multi-project scanning is
  slower than a 3-pane variant.

## best for

Owners who judge plans by *effort shape* (bursts, stalls, tails, burn
rate) and cost trajectory rather than by calendar position — e.g.
spotting an executing plan whose burn went quiet last week, or whether
the $ curve is bending steeply.
