# 002 — three-pane-gantt

## stance

The full information payload is visible at once: 68px rail · 212px project list ·
flex chart · 330px detail. The project pane doubles as the totals rollup — each
project card carries plan count, summed tokens, summed cost, average completion,
a completion bar, and state dots, so cross-project comparison happens without
switching. The chart pane is a shared-time-axis gantt (nov 27 → dec 26, 30
columns) with three togglable presentation modes over the same rows.

## key choices

- **3-pane over dropdown**: project switching is a persistent left list, not a
  select. Chosen because the brief's per-project totals (tok / $ / %) need a
  place to live; a dropdown would hide the comparison surface.
- **mode segment**: hierarchical (collapsible phase rows under each plan bar,
  chevron on the row label), dependency (svg arrows drawn between bars, with
  `meept`'s two real deps: gui-sessions ← classifier-calibration, async-turn ←
  voice-latency), flat (plain one-row-per-plan lanes).
- **bar fill = progress**: every bar carries an inner fill in its state color
  at the plan's completion %, so progress reads even without the detail pane.
- **projected plans** (async turn, judge rubric) render dashed-border bars.
- **filter**: state filter select fed from the active project's states; detail
  selection re-clamps when the selected plan is filtered out.
- **tooltip** on every bar: dates → duration → tok → cost → % → state.
- **two collapse affordances**: detail-pane chevron (330px → 26px) and
  per-phase collapse in the detail cards.
- **j/k** moves selection (wraps), **enter** toggles phase expansion.
- per-phase token share estimated from step-count weighting (shown in detail).

## trade-offs

- Phase bars are carved into equal shares of the plan span (with per-phase
  progress fills), not true per-phase dates — the fake dataset only carries a
  plan-level span. Real phases would need their own start/end.
- The fixed 188px row-label column truncates long plan names; flat mode has no
  label on the bar itself (label lives in the row header).
- The 30-day window clips the async turn 21d projected span at the right edge;
  the tooltip notes "projected".
- No drag-to-reschedule: mockup is read/select only, per the brief's bar.

## best-for

Owners who live in the timeline: when the question is "what is running now,
what blocks what, and where did the tokens go" across all of a project's plans
at once. The persistent project pane also makes it the best variant for
cross-project triage. Weakest when screen width is tight — it is the widest
chrome of the variants.
