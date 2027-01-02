# 105 · HYBRID-CONSOLE (integrator variant)

Composes the strongest elements of the other stances into one shell, with the
seams deliberately closed so it reads as a single product.

## Stance

The session column of the 102-style stance, the drawer of 103, and the
omnibar of 104 — mounted in ONE shell:

- **Collapsible session column** — default ON, 288px fixed (matches
  `gui_shell.dart`'s `columnOpen` semantics), chevron collapse to a 34px
  strip and back, right-click context menus on rows, `i` affordance on hover.
- **Context drawer (right, 340px)** — the SINGLE detail surface. Tabs:
  session | tasks | plans | trace. The `session` tab renders the full
  session detail (overview + tasks + plans + trace sections), so the detail
  is a drawer tab, not a modal.
- **Omnibar in the top bar** — full-width top bar, omnibar centered,
  `⌘K` / click to open. Searches sessions AND projects AND runs commands
  (toggle column/drawer, set filters, jump to board). Enter jumps: selects
  the session, flashes its row, opens the drawer.

## ONE destination for `i` (ruling kept: drawer, modal deleted)

The brief requires picking ONE destination for session detail. **Choice: the
drawer's session tab.** There is no modal in this variant — it was deleted,
not merely hidden.

Why drawer over modal:

1. Selection syncing is continuous: clicking a row re-renders the drawer
   live, so detail and conversation are always in sync with the list. A
   modal freezes detail at open time and has to fight the selection model.
2. Tasks become per-session context (ruling 3): the drawer tasks tab and the
   board can highlight the same task with one shared highlight key
   (`sessionId:taskIndex`), which a modal covering the chat can't show
   alongside the board.
3. The drawer persists next to chat (TUI-shell-like `rail | column | main |
   panel`), so "inspect then keep working" is zero-cost. A modal forces
   open/inspect/dismiss every time.

## Tasks rail ruling (binding question answered)

**KEPT — as a cross-session board scoped to the selected project.** The body
of the `tasks` rail slot renders a queued/running/done/failed board built
from ALL sessions, filtered to the selected session's project (scope chip +
explanation line in the board header state this explicitly). If the selected
session is ungrouped, the board shows the ungrouped session only, and says
so. Rationale: ruling 3 moves per-session task management into session
detail (drawer tasks tab — kept), but the owner still needs a cross-session
answer to "what is running across meept right now", which neither the column
nor the drawer can give. The board is the cross-session view; the drawer
tasks tab is the per-session view; they share one highlight system: clicking
a drawer task highlights the same task, and clicking a board card jumps to
its session, flashes the row, and highlights the task in the drawer.

## The 6 interactivity points — where they live

1. **Row select** → highlight + chat header (title/project/state chip/meta)
   + drawer session tab all re-render. Flash animation on programmatic jumps.
2. **Right-click menu** → open detail / rename (actually renames in DOM:
   inline input, Enter commits, Esc cancels, list+chat header+drawer all
   update) / archive / copy id / delete (confirm popover, feint). Click
   elsewhere or Esc dismisses.
3. **`i` affordance** → row-hover button, opens the DRAWER session tab
   (chosen destination; no modal exists).
4. **Detail tabs switch** → drawer tabs session | tasks | plans | trace,
   content per tab, session tasks tab is the per-session list.
5. **Filter pills** → all / active / needs-review, with live counts,
   visibly filters grouped rows.
6. **Column collapse** → chevron collapses to strip and re-expands; also
   exposed as an omnibar command and mirrors the `columnOpen` provider idea.

Plus the omnibar (`⌘K`): fuzzy search sessions (run-state dot + project
subtitle), project jumps, and command entries; arrows + Enter + Esc.

## One-product details (the integrator work)

- One highlight key format everywhere (`sessionId:taskIndex`) so drawer and
  board agree.
- Selecting a session re-scopes the board (its header says the scope follows
  the selected session's project) — column, chat, drawer, and board all
  derive from a single `S.selected`.
- The top bar carries live counts (running / needs-review) fed by the same
  render pass as the column header and rail badge — one source of truth.
- Omnibar actions reuse the same handlers as the UI (no duplicate logic).
- Deleting the selected session falls over to the first live session;
  deleting/archiving is a feint with toast, per brief.

## Trade-offs / best-for

- Drawer takes 340px permanently: on <1100px widths chat gets tight; a
  `⌘/` toggle and close button exist, but no responsive break.
- The board filtered-by-selected-project is implicit — if the owner selects
  an unrelated session, board scope moves under them (header announces it).
  An explicit scope dropdown would be the production fix.
- Best for: the owner who wants ONE shell where browsing (column), acting
  (context menu / rename), inspecting (drawer), and coordinating across
  sessions (omnibar + board) never leave the same window.
