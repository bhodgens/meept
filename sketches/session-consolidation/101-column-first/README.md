# 101 — COLUMN-FIRST

**Stance: evolution, not revolution.** The existing chat-pane layout survives
untouched: 68px rail, 288px session column left of the chat, chat pane with
header/bubbles/input. The consolidation is achieved by making the session
column *absorb* everything the old sessions tab offered — drill-down, tasks,
plans, trace, rename, archive, delete — instead of adding a new surface.

## Layout

- Rail: 68px, 7 sections. `chat` is renamed **`sessions`** (orange active bar
  + badge with live session count) — this is the renamed rail section per the
  owner ruling. Other sections present: plans, agents, overwatch, queue,
  automations (+ settings pinned at the bottom).
- Session column: 288px, grouped by project (meept / strategist-usa /
  longmemeval / ungrouped / archived), collapsible to a 26px chevron strip.
- Chat pane: header shows the selected session (name, project chip, origin
  chip, mono meta `N msgs · when · id`, run-state), bubbles render per
  session, input echoes.
- Detail: **overlay dialog centered over the chat pane** (`overview | tasks |
  plans | trace` tabs), opened per-row via the hover `i` affordance, the
  chat-header `i` button, or the context menu.

## Key choices

1. **Column-first means capability-complete, not just a list.** The 288px
   column today shows name/state/meta. Here every row gains a hover `i`
   button and a full right-click context menu (open detail / rename /
   archive / copy id / delete), so the old full-screen sessions tab has zero
   residual capability that the column lacks.
2. **Detail as modal overlay, not side panel.** A side panel would fight the
   288px column for horizontal space at 1280px; a centered dialog over the
   chat keeps the column-first geometry canonical and can be read at a glance
   while the session stays selected underneath.
3. **Rename actually mutates the DOM** (row name node, chat header if active,
   dialog title) with a confirm modal + toast; delete removes the row and
   reselects; archive moves the row into the `archived` group (visible only
   under `all` + origin `all`). Copy id writes to the clipboard.
4. **Filters at column top**: pills `all / running / needs-review` plus an
   origin dropdown (`all / human / agent / voice`), mirroring the existing
   `SessionFilter` + `originFilterModes` capabilities. They compose (both
   apply) and the header count badge updates live.
5. **Run-state dots pulse while running** (ok/running/error), needs-review
   flag renders as a `review` chip per row.
6. Esc closes menu → dialog → mini-modal in order; backdrop click dismisses.

## Trade-offs

- A 288px column is a cramped permanent home for detail; the modal does the
  heavy lifting, so anything beyond glance (trace, plans) costs one click.
- Putting tasks inside the session detail means there is no single place to
  see *all* tasks across sessions — this is the deliberate cost of ruling 3.
- Project-grouped list with an `archived` group is a mockup simplification of
  the real C4 group modes; acceptable for a direction mockup.

## Best for

Owners who live in the chat pane and want session control *without leaving
it* — the column is the single control surface, and nothing navigates away.
Least disruptive to existing muscle memory of any consolidation stance.

## Tasks-rail ruling

**The `tasks` rail slot is DROPPED.** Tasks are inherently session-scoped in
meept (every task row carries a `sourceSession`/sessionId and the existing
detail pane already filters `taskProvider` by sessionId) — there is no
meaningful task that isn't inspectable through its session's detail dialog
here. Keeping a top-level cross-session tasks pane would reintroduce the
second session surface the consolidation is deleting, and the old sessions
tab's task capability ("associated tasks, session-scoped") is fully preserved
inside the `tasks` tab of the per-session detail overlay. Rail shrinks to 7
sections with sessions as home: sessions / plans / agents / overwatch /
queue / automations (+ settings).

## Interactivity bar coverage

1. Row click selects + updates chat header and detail overlay ✔
2. Right-click custom context menu; click-elsewhere dismiss; rename mutates
   DOM; archive/delete/copy have confirm/toast feints ✔
3. Per-row hover `i` opens the tabbed detail dialog ✔
4. Tabs overview | tasks | plans | trace switch content; tasks tab shows the
   per-session task list with status chips ✔
5. Filter pills (all/running/needs-review) + origin dropdown visibly filter ✔
6. Column collapse chevron (`«`) → 26px strip; `»` expands ✔
