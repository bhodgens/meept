# Queue, Automations, Tools — consistency review + mockups

Reviewed against the surfaces you named as correct: sessions, plans, tasks (the 302
section), settings.

## What I found (code evidence)

| Surface | Size | What it has today | What the consistent surfaces have |
|---|---|---|---|
| `features/queue/queue_tab.dart` | 389 lines | one column + `_QueueStatsHeader`; detail inline/expanded | `plans-topbar` (eyebrow + title + counts + primary action), `tasks-filter` strip, master/detail panes |
| `features/automations/automations_list.dart` | 507 lines | rows + kebab menu, ad-hoc chip row + search | same topbar/filter grammar; a detail surface for rules and records |
| `features/tools/tools_hub.dart` | 454 lines | flat list of entries + filter field; a tool replaces the whole pane | master/detail model (like tasks/plans), categories, per-item state |

Six concrete inconsistencies:

1. **No shared top bar.** plans and tasks open with an eyebrow, a title, count pills
   and one primary action (`plans-topbar`). Queue has only a stats header, automations
   has none, tools has none.
2. **No shared filter strip.** tasks owns `_FilterStrip` (surfaceAlt bar, 14/7 padding,
   chip grammar). Queue/automations build their own chip rows; tools has only a text field.
3. **Different navigation model.** plans and tasks are master/detail: the list narrows,
   the right pane keeps context. Queue expands detail inline; tools replaces the entire
   pane, so you lose the list.
4. **Tools reads as a settings page, not a surface.** No grouping, no purpose line per
   tool, and no availability state, which is why a switched-off calendar looked like a
   broken one until we shipped the not-configured state.
5. **Empty/error grammar differs.** Some panes print a bare string, some show a banner;
   there is no consistent "nothing matches here, clear the filter" escape hatch.
6. **Row anatomy differs.** plans/tasks rows carry status dot + primary + meta +
   right-aligned time. Queue and automations vary in column order and what is right-aligned,
   so scanning across the three surfaces costs the reader a re-learn each time.

## Design principles applied

1. One header grammar: eyebrow, title, count pills, one primary action.
2. One filter strip: state chips left, search right, same height and padding everywhere.
3. Collections that can grow are master/detail, never replace-the-pane navigation.
4. State is never carried by colour alone: every dot has a word beside it.
5. Availability is first class: ready / needs config / off, each with the action that
   fixes it, so a disabled feature never looks broken.
6. Destructive actions live behind a row menu and require confirm; reversible ones
   (pause, run now) stay one click.
7. Empty states offer the escape hatch inline ("no jobs match · show all").

## Files

Open all three:
`open .scratch/sketches/queue-automations-tools/01-queue/index.html .scratch/sketches/queue-automations-tools/02-automations/index.html .scratch/sketches/queue-automations-tools/03-tools/index.html`

### 01-queue
Topbar counts (depth, running, pending, done 24h, failed) + `+ enqueue`. Filter chips
(all/running/pending/failed/dead letter) + search. Rows: state dot, job id, kind, agent,
attempts, age, kebab. Detail pane: state badge and attempt line, failure text in a bounded
block, attempt timeline, context (task, session, project, priority), actions retry / cancel
/ open task.
Interactive: chips and search filter the list; clicking a row retargets the detail; the
filter that matches nothing offers "show all".

### 02-automations
Topbar counts (enabled, paused, next run) + `+ new automation`. Filter chips
(all/enabled/paused/ended) + search. Rows: inline toggle, name + target, humanised schedule,
last outcome and duration, next run, kebab. Detail pane: rule (trigger, target, on failure,
permissions), recent records with outcome colour and result counts, actions run now / pause /
delete.
Interactive: toggles flip and update the counts live; filters and search narrow; row click
retargets the detail.

### 03-tools
Three columns so the tool panel keeps the list in view: category nav with counts, tool list
with availability dots and one-line purpose, panel host on the right. Topbar counts
ready / needs config / off.
Interactive: category filter, search across name and purpose, and selecting a tool swaps the
panel. The calendar panel shows the not-configured state we just shipped; kanban shows a
needs-config state; users shows off.

## Not in these mockups

- No new data: every field shown already exists on the wire.
- No palette changes: the tokens are the app's own (black ground, `#ff6600` accent, mono).
- Tools does not gain a settings tab; configuration stays in settings, the panel only links
  to it.
