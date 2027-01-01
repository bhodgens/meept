# Shared brief: session-UI consolidation mockups (2026-12-28)

Read this plus `.scratch/sessions-chat-consolidation-proposal.md` (capability
matrix section 1) before building. These are THROWAWAY interactive mockups for
the owner to pick a direction. Not production code.

## The consolidation being mocked (owner rulings, binding)

1. ONE session surface. The old 'sessions' tab dies. The chat pane is
   RENAMED 'sessions' and becomes the session home (rail label 'sessions').
2. Session drill-down survives: the owner must be able to inspect a session's
   data (metadata, plans, dispatch trace) from the list.
3. Tasks become PER-SESSION context: they live under the session detail, not
   as a separate top-level pane.
4. Interaction idioms the owner wants explored: RIGHT-CLICK context menu on
   session rows (rename / archive / delete / open detail) and an 'i' info
   affordance opening a detail dialog or panel.
5. The rail keeps 7 sections after rename: sessions (was chat), plans, tasks,
   agents, overwatch, queue, automations. NOTE: if tasks fold into session
   detail, the 'tasks' rail slot question must be answered in the variant
   (keep it as a cross-session task view, or drop it - state your choice).

## Data to fake realistically (reuse in every variant)

- 10-14 sessions across 3 projects (meept, strategist-usa, longmemeval) +
  2 ungrouped. Each: name, project, run state (ok / running / error),
  message count, last-active relative time, needs-review flag on 2-3,
  origin (human / agent / voice) on some.
- Session detail: created date, id, origin, model, token cost, tasks
  (3-5 per session with status chips queued/running/done/failed),
  1-2 plans, dispatch trace (route + model + latency lines).
- Active conversation: a few chat bubbles so the chat context reads real.

## Shared theme tokens (meept cyberpunk, MUST use in all variants)

- bg #000 base with a SUBTLE background image feel: use a faint dark radial
  or repeating gradient (rgba whites at 2-4% alpha) so panels read layered.
- panel #101014 / #16161c, border #2a2a32, hover border #3d3d46
- text #e8e8ec, muted #8a8a94, faint #55555e
- primary (accent) #ff6600, positive #00ffaa, error #ff4d4d, running #ffcc00
- font: system-ui stack; mono for ids/metrics (ui-monospace)
- Rail: 68px, icons + 9px labels, active = orange left bar + orange icon.
- Radius 6px, dense paddings (tool aesthetic, Linear-meets-terminal).

## Interactivity bar (each variant MUST have, in plain JS, no frameworks)

1. Click a session row -> selects it (highlight), updates the detail surface
   and (where present) the chat header with that session's data.
2. Right-click a row -> custom context menu (open detail, rename, archive,
   delete, copy id). Left-click elsewhere dismisses. Rename/delete show a
   small confirm/toast feint (no real mutation needed, but a rename SHOULD
   actually rename in the DOM).
3. An 'i' affordance per row (or in the row hover actions) opens the detail
   dialog/panel with tabs: overview | tasks | plans | trace.
4. Detail tabs switch content. Tasks tab shows the per-session task list.
5. One filter control (origin or needs-review) that visibly filters rows.
6. Collapse/expand of the session column or detail pane where the variant
   has one (chevron works).

## Structure per variant dir

`.scratch/sketches/session-consolidation/<NNN-stance-name>/index.html` +
`README.md` (stance, key choices, trade-offs, best-for, tasks-rail ruling).
Single self-contained HTML: inline <style>, inline <script>, no CDN, no
build step. Realistic content only. Viewport 1280x800 target.
