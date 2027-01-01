# 004 — portfolio kanban

## stance

the plans rail becomes a **portfolio first, kanban-native** view: project list
(every project with token/cost totals, weighted % complete and per-state plan
counts) → a state-column board where each plan is a card carrying progress,
tokens, cost, dates and blocked-by info → a full detail pane per plan.

## key choices

- **kanban by state is the default presentation**, gantt modes are the toggle:
  board | hierarchical | dependencies | flat (button group + `v` key cycles).
  rationale: state is what the owner acts on (gates pending approval, what's
  executing); time is secondary context.
- **every card is a mini-dashboard**: state, tok, cost, date range, duration,
  % bar, blocked-by line. no click needed for the health of a portfolio.
- **column headers sum cost** per state — instantly shows where the money sits.
- **project tiles are totals-first**: weighted overall % (tok-weighted, not
  plan-count), summed tok/cost, per-state counts in state colors.
- gantt modes share one fixed axis (nov 24 → jan 17) with a today marker;
  hierarchical mode nests phase bars (tok-weighted positioning) with
  per-phase collapse chevrons; dependency mode draws bezier arrows between
  blocked-by bars; flat = one row per plan.
- tooltip on every card/bar (dates, duration, projected flag, steps, tok, cost).
- detail pane: state badge, metrics grid, dependencies section, phases with
  per-phase tok/cost split + step progress + produces/consumes artifacts,
  gate card w/ approve/reject/revise for pending_approval, state-appropriate
  actions. chevron collapses the whole pane.

## trade-offs

- 6 kanban columns eat horizontal space; on narrow windows the board scrolls
  horizontally (columns are fixed 176px). the chart modes are denser.
- bar labels only carry % (not tok/cost) to avoid chart noise — full numbers
  live in the tooltip and detail pane.
- phase positioning in hierarchical mode is tok-weighted and approximate, not
  date-true per phase (phase-level fake data carries no dates).
- no drag-and-drop between columns (state transitions are gate-driven in
  meept, so free dragging would lie about the workflow).

## best for

owners running several projects at once who want the **portfolio health at a
glance** — where the gates are stuck, what's burning tokens, which plans
block which — and treat the timeline as a secondary lens. closest to how
linear/board-tool users already think.
