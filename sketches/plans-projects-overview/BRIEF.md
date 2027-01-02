# Shared brief: plans -> projects overview mockups (2026-12-26)

Read this before building. These are THROWAWAY interactive mockups for the
owner to pick a direction. Not production code.

## The redesign being mocked (owner intent, binding)

The 'plans' rail section becomes a PER-PROJECT plans overview. For each
project the user sees:

- every plan associated with the project, on a shared TIME axis
- duration / time spent per plan
- tokens and dollar cost spent per plan
- implementation completeness per plan (progress bar and/or percentage)
- a GANTT-style chart that is TOGGLABLE between presentation modes:
  hierarchical (master plan -> phases as child bars), dependency (arrows
  between bars), flat (one row per plan). Other modes that convey progress
  are welcome as an extra toggle.
- pane structure: 3-pane (project list | main chart | detail) OR 2-pane
  (project picker as a dropdown in the top bar). The variants explore both.
- selecting a plan anywhere must surface its detail (phases, steps,
  tokens/cost split, gate state, artifacts produced/consumed).

## Current surface being replaced (for 001-current-faithful ONLY)

`ui/flutter_ui/lib/features/plans/plans_tab.dart` as of 2026-12-26:

- NO project dimension: a fixed 300px left list of ALL plans (title in
  lowercase + state color dot + state text under the title), a 1px divider,
  then a detail pane on BackgroundImage.
- Header row: 'plans' in orange lowercase + refresh icon button.
- Detail pane: title lowercase in orange + state badge (bordered pill,
  lowercase), description paragraph, then 'phases' label and phase cards:
  each card = sequence number (orange), phase name lowercase,
  'N/M steps', optional 'produces' artifact list (green, name (kind,
  required)) and 'consumes' list (orange), state badge on the right.
- 'actions' label with FilledButtons by state: pending_approval ->
  approve / reject / revise; completed -> confirm; approved ->
  'executing...' pill with spinner.
- Above the detail pane: a horizontal strip of gate cards (only when
  present): 'strategic approval: <task>' (orange border, approve/reject),
  'compiler draft: <task>' (bright orange border, draft markdown +
  seal button), 'waiting: <task>' (wait copy). 460px wide cards,
  dark panel bg, 6px radius.
- Keyboard hint: j/k navigate. Plans list has NO tokens, NO cost, NO
  progress %, NO dates - that absence is the point of the redesign.

## Data to fake realistically (shared dataset, every variant)

3 projects, plans carry the fields the redesign adds:

- projects: meept (Go daemon + GUI, active), strategist-usa (job-search
  stack, mostly done), longmemeval (eval harness, paused).
- meept plans (7): 'n8n promotion tree' MERGED/complete 100%,
  14d span, 2.1M tok, $6.40; 'voice latency audit' executing 72%,
  6d span, 890k tok, $2.80; 'gui sessions consolidation' approved 41%,
  4d, 412k tok, $1.35; 'classifier calibration wave' executing 83%,
  9d, 1.6M tok, $5.10; 'TX-1 palette migration' complete 100%, 3d,
  260k tok, $0.90; 'worktree scratch enforcement' complete 100%, 11d,
  1.9M tok, $5.90; 'async turn architecture' pending_approval 0%, 21d
  projected, 38k tok (drafting), $0.12.
- strategist-usa plans (4): 'capabilities resume v2' complete 100%,
  'self-sales tracker' executing 64%, 'resume tailoring pipeline'
  awaiting gate 25%, 'cover letter generator' cancelled 40%.
- longmemeval plans (2): 'harness port' executing 55%, 'judge rubric
  v3' draft 0%.
- Each meept plan gets 2-4 phases with per-phase progress and step
  counts (e.g. 'compile', 'review', 'integrate', 'gate'). Give 2 plans
  real dependencies (e.g. gui sessions consolidation blocked-by
  classifier calibration; async turn blocked-by voice latency).
- Totals per project: sum tokens, sum cost, overall % complete, plan
  count by state. Time axis ~ last 30 days, some plans overlapping.

## Shared theme tokens (meept cyberpunk, MUST use in all variants)

- bg #000 base with a SUBTLE layered feel: faint dark radial or repeating
  gradient (rgba whites at 2-4% alpha) so panels read layered.
- panel #101014 / #16161c, border #2a2a32, hover border #3d3d46
- text #e8e8ec, muted #8a8a94, faint #55555e
- primary (accent) #ff6600, positive #00ffaa, error #ff4d4d,
  running/active #ffcc00
- state colors: complete/confirmed/merged #00ffaa; pending_approval /
  awaiting gate #ff6600; approved/executing #ffcc00; failed/cancelled
  #ff4d4d; draft/paused #8a8a94
- font: system-ui stack; mono for ids/metrics (ui-monospace). ALL UI
  TEXT LOWERCASE (hard repo rule - no title case anywhere, buttons,
  headers, labels).
- rail: 68px wide, icons + 9px labels, active section = orange left bar.
  Plans rail key hint is 'l'. Keep the rail present in every variant
  (this is a mockup of a rail section, not a whole app).
- radius 6px, dense paddings, Linear-meets-terminal tool aesthetic.
- NO other hex literals than these tokens (blend with rgba/opacity).

## Interactivity bar (every variant MUST have, plain JS, no frameworks)

1. Project switch works (click in project pane or dropdown): plan rows,
   chart, and totals all update to that project's data.
2. Click a plan (row or bar) -> selects it (highlight), detail pane
   updates (phases with progress, steps done/total, tokens/cost split,
   state, artifacts, gate card if any).
3. Gantt/timeline mode toggle(s) WORK: hierarchical <-> dependency
   <-> flat re-render the chart. Dependency mode draws arrows between
   dependent bars. Hierarchical nests phase bars under the plan bar
   (collapsible).
4. One visible filter control that works (state filter or 'hide
   completed').
5. Hover on a bar/row shows a tooltip with dates + duration + tok + cost.
6. One collapse affordance (detail pane chevron or phase collapse)
   that visibly works.

## Structure per variant dir

`.scratch/sketches/plans-projects-overview/<NNN-stance-name>/index.html` +
`README.md` (stance, key choices, trade-offs, best-for). Single
self-contained HTML: inline <style>, inline <script>, no CDN, no build
step, no external fonts. Realistic content only. Viewport 1280x800
target; tolerate 1600px wide.
