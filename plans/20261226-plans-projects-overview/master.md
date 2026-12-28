# plans -> projects overview: implementation plan (owner-approved design 003 + burn)

Design contract: `.scratch/sketches/plans-projects-overview/003-dropdown-split/index.html`
(the owner pick, 2026-12-26, with the 4th "burn" mode). Mockup = spec for
layout and interactions; the FIELD CONTRACT below overrides the mockup's
invented fields wherever the daemon does not carry the data.

## Ground truth (verified 2026-12-26, file:line)

- `Plan` carries: `id, title, description, project_id, state, created_at,
  updated_at, approved_at, confirmed_at, phases[]` (internal/plan/plan.go:57-62,
  sdk/dart api_models.dart:1259). Phase carries `total_steps /
  completed_steps` -> completion % is real and per-phase.
- `GET /api/v1/plans?project_id=&limit=` already filters by project
  (internal/comm/http/api_handlers.go:3483-3489). `GET /api/v1/projects`
  exists; the GUI already calls it (providers.dart:77).
- Tokens/cost DO exist in the daemon: `metrics.db` `llm_calls` rows carry
  `session_id, tokens_sent, tokens_recv, cost_usd, timestamp, task_id`
  (internal/metrics/store.go:903-953), BUT there is NO plan_id attribution
  and NO HTTP endpoint that returns per-plan or per-day usage. Adding plan
  attribution = daemon-side work.
- Dependencies between plans: plan-level deps exist in the plan FILE format
  (compiler dep_inheritance) but are NOT on the served `Plan` JSON, and not
  between plans.

## Field contract for v1 (what the GUI may render)

| mockup element | v1 data source | rule |
|---|---|---|
| project dropdown + totals | `GET /api/v1/projects` + per-project plan sums | real |
| plan table rows (title/state/span) | `GET /api/v1/plans?project_id=` | real |
| progress % + per-phase bars | `phases[].completed_steps/total_steps`; plan % = completed/total summed | real |
| timeline bar window | `created_at -> updated_at` (confirmed_at when complete); NO phase-level dates | real |
| tokens per plan | NEW: `GET /api/v1/usage/rollup?group_by=plan` (see leaf 01) | new endpoint |
| cost per plan | same rollup (cost_usd sums) | new endpoint |
| burn heatmap (daily) | same rollup, `bucket=day` | new endpoint |
| dependency arrows | NOT RENDERED in v1 | deferred: no plan-to-plan dep data served |
| gantt modes | hierarchical / flat / burn | real; `dependency` mode ships as flat + disabled button (tooltip "needs plan deps - deferred") |
| tooltip dates | created/updated window | real |

Dependency mode is DEFERRED, not faked. The button renders disabled with an
explanatory tooltip; do not synthesize arrows from guesswork.

## Design tokens (from the shipped TX-1 wave)

- AppPalette roles only - zero new hex literals (no-hex guard walks lib/).
  Colors map: accent #ff6600->primary role, #00ffaa->positive, #ffcc00 ->
  running/warning role, #ff4d4d->error, panels/borders/text via existing
  roles. Use theme tokens file, not literals.
- ALL UI TEXT LOWERCASE (hard repo rule).
- Reuse lib/widgets/loading.dart (LoadBar / LoadingOrContent) - no
  per-surface spinners; every action branch gives visible feedback.
- Route-local toggles (selected plan, view mode, filters) live in
  app-scope providers, NOT route-local state (routes dispose on section
  switch; silently reset user toggles).
- 429 discipline: plans list = ONE request per project switch; usage rollup
  = ONE batched request per project switch (never per-plan fetches; the
  rollup endpoint takes project_id and returns all plans' buckets at once).

## Leaves

### 01-daemon-usage-rollup (Go, ~4 files)
`GET /api/v1/usage/rollup?project_id=<id>&days=<30>` ->
`{ plans: [{plan_id, tokens, cost_usd, days: [{date, tokens, cost_usd}]}],
totals: {tokens, cost_usd}, window: {from, to} }`.

Attribution chain (all existing, direction verified): llm_calls.task_id ->
plans.task_id (Plan.TaskID, internal/plan/plan.go:66; column at
store_sqlite.go:86) - join ON tasks' task id EQUALS plans.task_id, i.e.
resolve plan per llm_calls row via `WHERE plans.task_id =
llm_calls.task_id` (a task maps to at most one plan row this way; build the
mapping by loading plans for the project first, then grouping in Go - no
SQL join across DBs needed: metrics.db and plans.db are separate files).
Calls whose task_id matches no project plan land in an `unattributed`
bucket (rendered as an "unattributed" row in burn mode, muted color -
honest data, no invention).
Implementation: extend metrics ReadOnlyStore path with a plan-grouped query
(load the project's plans first, map plan_id->task_id, then aggregate
llm_calls by that mapping and by day), new handler in internal/comm/http,
register route, e2e + unit tests. Cost = sum(cost_usd) (0 when provider doesn't
cost - render $0.00 honestly). No plan JSON schema change. 25-min wall,
thinking tier low-mid. Do NOT commit (orchestrator commits).

### 02-gui-projects-plans-surface (Flutter, ~5 files)
Rebuild PlansTab as the projects overview per the 003 mockup:
topbar = plans title + project dropdown (existing projects provider) +
mode toggle group [hierarchical | flat | burn] + state filter dropdown +
totals strip + detail-pane chevron; table over chart pane; 400px
collapsible detail pane (progress, window, tok/cost, phases with
expand/collapse, gate card preserved); gantt rows from
created->updated windows with state-colored progress fill; burn mode =
per-plan daily strips + burn strip (tok/day bars + cumulative cost line)
from the leaf-01 rollup; timeline axis = last 30 days + today marker;
dependency mode button disabled with tooltip.
State in app-scope providers; single-flight loaders; background matte +
no-hex + lowercase rules; widget tests pinning: project switch re-renders,
mode toggle works, filter works, detail select works, totals update.
25-min wall, thinking full. Do NOT commit.

### 03-parity-and-pins (Flutter+docs, small)
- gui_inventory.json parity manifest entry for the reworked plans surface.
- Footer hint update (gui_section.dart kSectionHints for plans - new
  interactions, keep j/k if the list keeps keyboard nav).
- e2e/parity pins: update any pin test asserting the old plans-tab shape
  (dated contract-delta comments).
- docs: api docs touch for the new endpoint (docs-check gate names it).
- `make docs-generate` + llms-readme regen if any documented package
  surface changed (leaf 01 adds an HTTP route - check both gates).
Do NOT commit.

## Dispatch order

01 (Go daemon) and 02 (GUI) are contract-coupled, not file-coupled: pin the
rollup JSON contract above in BOTH briefs; 02 may build against the pinned
contract with fixture data while 01 lands. 03 after both. Test-gate rule:
each leaf carries its own tests (repo TDD standard); full-suite green is
the final gate in-session, not per-leaf.

## Completion tracking table

| leaf | status | evidence |
|---|---|---|
| 01-daemon-usage-rollup | COMPLETE (commit 0bd73bcdc) | go build/vet green; comm/http + metrics tests green; e2e usage-rollup suite green (orchestrator-verified) |
| 02-gui-projects-plans-surface | COMPLETE (commit 485c9d122) | flutter test 1258/1258 green, verified 4x independently (orchestrator run included) |
| 03-parity-and-pins | COMPLETE (commit 374e571e8) | TestParity ok; make docs-check green; go vet -tags e2e clean (orchestrator-verified) |

Executed 2026-12-26 on worktree branch `plan/plans-projects-overview`
(base a6dc68a95). **Merged to main**: the three leaf commits and the close are
all ancestors of main `8c7773628` — `6fc996200` (leaf 01), `801b5b318`
(leaf 02), `689d247e9` (leaf 03), `d03e27569` (docs close) — so the daemon + GUI
from a plain main checkout carry this tree; there is nothing to run "from the
worktree". (Corrected 2026-12-27 per bughunt0927 scope-H finding H-10, which
found this paragraph still describing an owner-gated, unmerged state.)

The evidence shas in the tracking table above (`0bd73bcdc`, `485c9d122`,
`374e571e8`) predate the repo history rewrite and no longer resolve in this
clone — use the four main commits named here as the resolvable provenance
(bughunt0927 scope-H finding H-11).
