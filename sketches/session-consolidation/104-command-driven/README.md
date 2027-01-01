# 104 — COMMAND-DRIVEN

Keyboard-first, minimal chrome. The session column is **gone**: chat spans the
window and every session-management act flows through a command palette
(omnibar) summoned with **⌘K** or **/**. Sessions never occupy permanent pixels.

## Stance

`rail | chat full-width`. Sessions live behind a 640px omnibar overlay that
lists all sessions grouped by project with run-state dots, needs-review and
origin markers, filter-as-you-type (⌅/⇧ arrows, Enter to switch). A slim
**recent-3 switcher strip** above the chat header is the only mouse escape
hatch, and it collapses to a 16px sliver with `[` or its chevron.

## Key choices

- **Omnibar is real, not decorative**: type-to-filter, ↑↓ move highlight,
  Enter swaps the chat (header + bubbles re-render with a 280ms fade/slide
  transition), right-click or `.` on the highlighted result opens the same
  context menu as a row would, `i` opens the tabbed detail dialog.
- **Filter tokens in the query itself**: `review`, `error`, `running`, `ok`,
  `origin:agent`, any project or name substring — plus dedicated chips
  (needs-review toggle, origin cycle) for mouse users.
- **Archive state**: archived sessions sort to the bottom of omnibar results
  with an `archived` chip; unarchive via the same menu.
- **Rename actually mutates the DOM everywhere** — header, switcher tab,
  omnibar list, detail dialog all reflect the new name (per brief ruling).
- **Delete** confirm-modal removes the session; if it was active, the most
  recent remaining session becomes active.
- **Rail = 6 sections**: sessions (renamed from chat), plans, agents,
  overwatch, queue, automations. No tasks slot (see ruling below).

## Trade-offs

- Discoverability: nothing about sessions is visible until ⌘K. Mitigated by
  the recent-3 switcher and the omnibar hint in the composer.
- Power users win, novices pay: right-click exists only inside omnibar
  results, not on a persistent list.
- The switcher shows only 3 sessions — anything older requires the omnibar.

## Best for

Users who live on the keyboard and hate chrome; matches the TUI mental model
(`/sessions` palette) more than a GUI master-detail.

## Tasks rail ruling

**Dropped.** Tasks are strictly per-session context (owner ruling 3) — they
render in the detail dialog's Tasks tab with status chips
(queued/running/done/failed). A cross-session tasks pane would reintroduce a
second task surface, which is exactly the duplication this consolidation
kills. Cross-session task overview, if ever needed, belongs under `queue`.

## Brief interactivity points — how each maps

| # | Brief point | Variant 104 adaptation |
|---|---|---|
| 1 | Click row → select + update detail/chat header | Omnibar result **click** or **Enter** switches the active session: header (name, project chip, state dot, counts, review/origin badges) and chat bubbles swap with a visible transition. Switcher tabs do the same for mouse users. |
| 2 | Right-click row → context menu (open/rename/archive/delete/copy id); rename renames in DOM | Right-click any omnibar result, or press `.` on the highlighted result — same menu: open, inspect, rename, archive/unarchive, copy id, delete. Rename opens a mini-modal and **actually renames** across header, switcher, list, and dialog. Delete confirm-modal removes it. Click-elsewhere dismisses. |
| 3 | `i` affordance opens detail dialog (overview/tasks/plans/trace) | `i` on a highlighted omnibar result, `i` globally for the active session, the header "inspect" button, or the menu's Inspect item. |
| 4 | Detail tabs switch content; tasks tab = per-session list | Dialog has working overview / tasks / plans / trace tabs. Tasks tab shows this session's tasks with status chips; trace shows route + model + latency lines including error hops. |
| 5 | One filter control that visibly filters | **The omnibar IS the filter**: as-you-type token filtering (`review`, state words, `origin:x`, substrings) plus chips for needs-review and origin; result count and grouped list update live; empty state shown on no match. |
| 6 | Collapse/expand of column or detail pane | The session column doesn't exist, so collapse applies to the **switcher strip** (chevron button or `[` key) — height animates 36px → 16px. Dialog closes via ×, Esc, or scrim click. |
