# 201 — dropdown-menu: project chosen BEFORE creation

**Stance:** clicking **`+ new`** drops an anchored menu under the button where
you pick the project first — explicit, one extra step, zero cleanup. No
session exists until a binding is chosen (or `(no project)` is chosen
deliberately).

## What the menu does

- Anchored directly under `+ new` in the 288px column header (absolutely
  positioned, no portal/backdrop).
- Header: `NEW SESSION — choose project`.
- Three project entries: name + mono path (`~/git/meept`,
  `~/git/strategist-usa`, `~/data/longmemeval`) + live session count badge.
- `(no project)` entry styled distinctly (italic, muted, "scratch · never
  lands in a repo").
- The current session's project is marked with an orange dot + `current`
  hint and defaults as the highlighted item.
- `+ add project…` footer is a feint (toast only).
- Keyboard-first: opens highlighted; `↑/↓` moves, `Enter` picks, `Esc`
  (or click-outside) dismisses without creating. Escape closes it from
  anywhere.

## After picking

- Menu closes; a new row **`untitled session`** with a fresh mono id
  (`sess-xxxx`) is inserted at the **top** of the column and selected.
- Row carries the chosen project badge (`meept` / `strategist-usa` /
  `longmemeval`) or a muted `unbound` badge.
- Chat header/composer reflect the binding; the message area shows a dashed
  **hint bubble** ("new session · bound to ~/git/meept — the first message
  creates the turn") until the first send. Repeatable: `+ new` works as
  many times as you like.

## Trade-offs: MENU vs CHIP vs MODAL

| | menu (201) | chip (pick-after-creation) | modal (dialog before creation) |
|---|---|---|---|
| speed | fastest *explicit* choice — one click, keyboard-native | fastest overall, but binding happens later or never | slowest: full dialog round-trip per session |
| explicitness | high — binding is a deliberate, visible act | low — easy to end up unbound by accident | highest — can't proceed without deciding |
| scalability | **degrades past ~10 projects** (flat list, no search) | fine for any count | scales (room for search/tree) |
| cost | blocks creation on a choice — no "just start typing" | zero blocking | most blocking + most chrome |

## When this wins

- Few projects (≤ ~10) that fit a flat menu.
- Project binding matters **at creation time** — dispatch routing, working
  directory, and plan scoping all derive from it, so post-hoc re-binding is
  expensive or error-prone.
- Keyboard-first flow: `+ new` → `Enter` on the pre-highlighted current
  project is two keystrokes to a correctly-bound session; `Esc` backs out
  with nothing created.

## Interactivity bar (all wired)

1. Click row → select, chat header + bubbles update.
2. Right-click row → context menu (open detail / rename — **actually
   renames in the DOM** / archive / copy id / delete → confirm modal removes
   the row); left-click elsewhere dismisses.
3. `i` hover affordance (and header `i`) → detail dialog with tabs
   `overview | tasks | plans | trace` that switch.
4. Filter control (`filter: all / needs-review / origin:…`) visibly narrows
   rows.
5. Column collapse chevron works (≪ / ≫ strip to restore).

## Tasks-rail ruling

Kept as a rail slot (cross-session view), but treated as out of scope for
this variant's interactions — tasks are rendered per-session in the detail
dialog per ruling 3. A cross-session tasks board can sit on top of that
later without changing this variant's new-session flow.

---

Throwaway mockup. Single self-contained HTML, inline `<style>`/`<script>`,
no CDN, no build step. Target viewport 1280×800.
