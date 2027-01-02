# 203 — modal-browser: '+ new' opens a searchable project browser

Part of the new-session project-picker sketch set (see
`../session-consolidation/BRIEF.md` for shared tokens, fake data, and the
interactivity bar). Single self-contained `index.html`, viewport 1280x800.

## Stance

**Projects are a searchable corpus, not a shortlist — the picker should be a
browser.** The owner runs sessions across many repos (`~/git/meept`,
`~/git/strategist-usa`, `~/data/longmemeval`, plus deliberately unbound
scratch). A '+ new' flow that assumes three buttons can't answer "which repo
was longmemeval in again?" or "how many sessions are already open there?".

## What the modal does

- **Dark scrim over the shell**; centered modal ~480px with header
  'new session', auto-focused filter input (`placeholder: filter projects…`),
  and an explicit keymap footer (↑↓ navigate · ⏎ create · esc cancel).
- **RECENT section pinned at top** (starred; meept + longmemeval marked
  'recent') then **ALL PROJECTS** — every entry shows name + mono path +
  live session count.
- **'no project' is a distinct CARD**, not a list row — dashed border,
  its own icon, its own copy. Unbinding a session is a different decision
  than binding one, and the UI should say so.
- Typing filters across BOTH sections live (matches name *or* path, so
  `lon` finds longmemeval via `~/data/longmemeval`); empty state reads
  'no projects match'.
- **Enter creates from the highlighted entry**; ArrowUp/Down moves the
  highlight (mouse hover also moves it); Escape, ✕, or scrim-click cancels
  with nothing created.
- On pick: modal closes, `untitled session` (fresh `sess-xxxx`) inserts at
  the TOP of the column, is selected, chat shows the empty-state block with
  the session id + binding; project badge reads the chosen project or
  `unbound` (dashed chip). Fully repeatable.

## Key choices

- The modal reuses the shell's scrim/dialog vocabulary (same tokens, radius,
  shadows) so it reads as part of the app, not a browser-native prompt.
- Session counts in the picker are computed from the live session list —
  create a session and the count updates next time you open the modal.
- The rest of the shell honors the brief's interactivity bar: row select,
  right-click context menu (rename actually renames in the DOM; delete
  removes the row), hover-'i' detail dialog with overview|tasks|plans|trace
  tabs, origin filter that visibly narrows, collapse chevron on the column,
  composer chips (steer/verbose/tts).

## Trade-offs: MENU vs CHIP vs MODAL

| | menu (dropdown under '+ new') | chip row (one button per project) | **modal browser (this variant)** |
|---|---|---|---|
| speed | fastest (1 click) | fast if few projects | slowest: open → maybe type → enter (2-3 clicks) |
| explicitness | low — easy to misfire | high — targets are always visible | highest — deliberate, confirmable, keyboard-legible |
| scalability | poor — a long menu is a worse version of this | poor — breaks past ~4 projects, no search | **best** — search + recents + counts scale to dozens |
| screen cost | none | permanent (row of chrome) | covers the UI while open |
| metadata (path, counts) | cramped | none | room for path + session count per entry |

## When this wins

- **10+ projects** (or plausibly many): any flat affordance stops scaling;
  search becomes the primary interaction.
- **Multi-repo users** who don't remember paths — the mono path line makes
  the binding target unambiguous before you commit.
- **Discoverability matters**: session counts per project surface "this repo
  already has 5 open sessions" at pick time, which nothing else offers.
- Accept the cost: it's the heaviest interaction of the three (covers the
  screen, blocks the shell, one more click than a menu). If '+ new' is
  fired dozens of times a day against a *small* project set, a chip row or
  menu will feel faster — the modal earns its weight only when the corpus
  is big enough that finding the right project is the actual task.
