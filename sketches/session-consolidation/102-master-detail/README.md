# 102 — MASTER-DETAIL

## Stance

Keep the roomy master-detail the sessions tab had, but make it THE chat home.
Layout: `[rail | session list 300px | detail rail 260px | chat pane]`. The old
'sessions' tab dies; the chat pane is renamed 'sessions' (rail label
`sessions`) and carries the full session surface: browse, filter, select,
rename/archive/delete via right-click, and drill-down — all without leaving
chat. Selection never navigates; the chat pane follows the selected session.

## Key choices

- **Detail rail, not dialog.** The 'i' affordance (row hover button + global
  `i` key + chevron) toggles a 260px always-visible detail rail showing
  overview / tasks / plans / trace of the SELECTED session. No modal overlay —
  session data stays visible while you chat. Collapse leaves a 24px strip with
  a vertical "detail" label and an `i` button.
- **Richer rows.** Run-state dots (ok green / running amber glow / error red
  glow), needs-review `REVIEW` badges, meta line `origin · N msgs · last`.
  Grouped by project (meept / strategist-usa / longmemeval / ungrouped).
- **Filter pills** (all / running / needs review / origin: human agent voice)
  with live counts; filtering visibly removes rows and updates the count line.
- **Right-click context menu**: open detail, rename (REAL DOM rename — modal,
  Enter to commit, updates list + detail + chat header), archive (toast feint),
  delete (confirm modal feint), copy id. Click-elsewhere and Escape dismiss.
- **Chat header** mirrors the selection: dot, name, REVIEW badge, project, id,
  message count, last-active. Chat bubbles per session (user/agent), input
  works (enter/send appends a user bubble and bumps the count).

## Trade-offs

- 300 + 260 + 68 px of chrome leaves ~640px of chat at 1280 — acceptable for a
  tool aesthetic, tight on small laptops (the detail rail collapses to recover
  260px).
- Detail rail means session inspection is one glance away but only for ONE
  session at a time (vs. the old tab's side-by-side list+detail breadth). Fine:
  drill-down intent is per-session.
- Plans/trace got compact treatments in the rail; heavy trace exploration would
  still want a wider surface in production.

## Best for

Owner-centric daily driving: you live in chat and want session context
(selection, tasks, review flags) permanently in view without mode switches.
Worst fit: bulk session gardening across many sessions at once.

## Tasks-rail ruling

**KEPT as a cross-session task view.** Folding tasks into session detail
killed the only place to see "what is the fleet working on right now" across
sessions — that question doesn't belong to any single session. The rail
`tasks` slot navigates to a grouped board (project → task rows with status
chips and source-session labels); clicking a task jumps to (and selects) its
session. The per-session tasks tab in the detail rail shows the SAME task
data scoped to one session — two views of one store, stated as such in both
surfaces.

## Interactivity bar (6/6)

1. Row select → highlights row, updates detail rail AND chat header. ✔
2. Right-click row → custom menu; rename actually renames in the DOM;
   left-click elsewhere dismisses; archive/delete toast/confirm feints. ✔
3. `i` affordance (hover button per row + `i` key) opens detail panel. ✔
4. Detail tabs overview | tasks | plans | trace switch content; tasks tab
   shows the per-session task list inline. ✔
5. Filter pills (needs-review + origin + running) visibly filter rows. ✔
6. Detail rail collapse/expand chevron works (24px strip + restore). ✔
