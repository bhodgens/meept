# 003-dropdown-split

## stance

2-pane split: the project dimension lives in the top bar as a dropdown +
inline totals strip, leaving a tall chart area (plan table above, gantt
below) plus a collapsible 400px detail pane on the right. The whole
viewport is the time axis.

## key choices

- project picker = dropdown in the top bar; switching it swaps plan table,
  gantt and totals in one render pass
- totals (plans / tokens / cost / avg % / per-state counts) always visible
  in the header — the project summary is a first-class surface, not buried
- vertical split inside the chart pane: familiar plan table (title,
  progress, tokens, cost, span, state) on top, full-width gantt below;
  maximizes horizontal room for 30+ day spans
- gantt modes: hierarchical (collapsible phase bars under the plan bar),
  dependency (dashed elbow arrows between blocked-by bars), flat, and burn
  (per-plan daily token heatmap strips + a burn strip: tok/day bars and a
  cumulative cost line; complete plans front-load, in-flight plans ramp;
  projected plans show an honest empty strip) — ported from variant 005
  as an owner ruling, 2026-12-26
- state filter dropdown in the top bar (`all states / hide completed /
  in flight only / needs gate`); hover tooltip shows dates, duration,
  tokens, cost, progress
- detail pane collapses via the `»` chevron in the header; phases
  expand/collapse inside it; gate card renders per gate kind
  (approve/reject/revise, seal draft, waiting)

## trade-offs

- the project list costs one click instead of one glance — no side-by-side
  project comparison, and switching projects has no spatial memory
- the table + gantt stack halves the vertical room per lane versus a
  dedicated full-height gantt; long hierarchies scroll
- a dropdown hides other projects entirely — no ambient awareness of what
  the other two projects are doing right now

## best for

wide time spans and detailed per-plan work: 2-pane gives the gantt the
most pixels, so it suits heavy hierarchical/dependency inspection with the
detail pane open, on a 1280×800+ display where the header has room for the
picker + modes + filter + totals.
