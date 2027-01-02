# 103 — DRAWER-DETAIL

**Stance:** reuse the existing context drawer as the session-detail destination.
No new overlay surface. Layout stays exactly the current rail shell —
`[rail | session column | chat | context drawer]` — but the drawer's tab strip
gains a first `session` tab that holds overview / tasks / plans / trace of the
active session. Drill-down becomes a *persistent panel swap*, not a modal.

## Key choices

- **Drawer tabs: `session | plans | changes`** (`plans` = the old slot's global
  plan list, `changes` = pending-changes slot). The old `tools` slot folds into
  the session tab's overview sub-tab as chips — tool panels are
  session-scoped anyway, so they belong beside session metadata.
- **Session tab has 4 sub-tabs: overview | tasks | plans | trace** — the same
  content partition the deleted `session_info_overlay` + `sessions_detail.dart`
  provided, now read from one provider-shaped store instead of embedding the
  sessions-tab widget tree.
- **Right-click a row → `inspect in drawer`** selects the session AND jumps the
  drawer to the session tab. The `i` hover button per row and the `i` /
  `Enter` keyboard shortcuts do the same. Selection always re-renders chat
  header + session tab together (single `selectSession()` path).
- **Tasks rail slot: DROPPED.** Ruling below.

## Tasks-rail ruling

**Drop the tasks slot from the rail** (7 sections → 6: sessions, plans, agents,
overwatch, queue, automations). Tasks in the proposal are already
session-scoped (`taskProvider` filtered by sessionId in `sessions_detail.dart`);
a top-level cross-session task pane was only reachable from the old sessions
tab and duplicated that filtered view. The cross-session answer lives in the
drawer's `plans` tab, where each plan card carries its leaf/task progress —
the owner's real cross-session question is "what is the fleet working on,"
which plans already answer better than a flat task list would.

## Interactivity bar (all 6, plain JS)

1. **Row click selects** — highlight + chat header (dot/name/meta/chips) +
   drawer session tab all update.
2. **Right-click context menu** — inspect / rename / archive-unarchive / copy
   id / delete, with a `hr` before the destructive item; dismisses on any
   outside click or Escape. **Rename actually mutates** the DOM (list row,
   chat header, drawer header). Delete shows a confirm dialog and removes the
   row (mock); archive dims the row.
3. **`i` affordance** — hover button per row + `i`/`Enter` keys → drawer
   session tab on the active session.
4. **Detail tabs switch** — session tab sub-tabs overview/tasks/plans/trace
   render per-session content; tasks sub-tab is the per-session task list with
   queued/running/done/failed chips.
5. **Filter** — pills: all / needs-review / human / agent / voice; visibly
   filters rows, empty groups vanish, count badge updates.
6. **Collapse/expand** — chevrons collapse the session column AND the drawer
   to slim reopen strips (chat gains the reclaimed width).

Extras: arrows browse rows, global plans/changes tabs are functional, toasts
for mock actions, copy-id hits the clipboard.

## Trade-offs

- Drawer at 360px is tight for 4 sub-tabs of session detail — dense mono
  typography makes it work, but a wide-trace view would want the drawer
  temporarily widened (not mocked).
- Without the tasks rail slot, "show me every failed task across sessions"
  has no dedicated surface. Accepted: that query belongs to overwatch/queue,
  not a session browser.
- Tools folded into the session tab means there is no global "open tool
  panels" view; acceptable since panels are chat-section surfaces in the
  current GUI too.

## Best for

Owners who want drill-down *alongside* the conversation — inspect a session
while keeping the chat visible, no modal to dismiss. Cheapest consolidation:
one surface dies (sessions tab), zero new surfaces are born.
