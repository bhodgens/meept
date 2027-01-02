# 202 — composer chip (bind later)

**Stance: bind later.** Zero-friction capture first — clicking `+ new` creates an
unbound session *instantly* (selected, at top, no menu ever shown). The project
is a tag you attach when the session earns one, via a picker chip that lives in
the composer's vertical chip stack (left of the entry box, alongside the
existing steer / verbose / tts chips, same style family).

## Key choices

- **`+ new` never blocks.** No pre-creation menu, no modal, no project question.
  The row appears immediately with an `unbound` badge and a dashed hint bubble
  pointing at the chip.
- **The chip is the teaching point.** It reads `unbound` (muted, dashed) or
  `project: <name>` (orange tint, glowing dot). Clicking it opens a small menu
  anchored *above* the chip listing the 3 projects (name + mono path + live
  session count) plus a `(no project) / unbind` entry. Picking updates the chip
  label, the chat header badge, and the session row's badge in place — the chip
  binds the *current* session; it never creates one.
- **Chip state follows selection.** Switching rows re-reads that session's
  binding, so the chip is always a live read of the active session, not a
  lingering control.
- **Keyboard complete:** chip is focusable; Enter/Space opens, ↑↓ move,
  Enter binds, Escape closes and refocuses the chip.
- **Chips read real:** steer/verbose/tts toggle on/off with the same visual
  treatment, so the stack feels like a working control cluster, not a prop.
- Full interactivity bar honored: row click select, right-click context menu
  (rename actually renames in DOM, delete removes the row), `i` detail dialog
  with overview/tasks/plans/trace tabs, working filter, column collapse chevron.

## Trade-offs: MENU (201) vs CHIP (202) vs MODAL

| | speed to first message | explicitness | scalability |
|---|---|---|---|
| **Menu before create** | blocked — one extra decision before anything exists | highest: affiliation is deliberate and never forgotten | fine, but the tax is paid on *every* capture |
| **Composer chip (this)** | zero — capture is instant | medium: binding is one visible click away but optional | good; chip is one row in an existing stack |
| **Modal dialog** | worst — heavy interruption per session | high but hostile | worst; modal-per-capture doesn't survive real volume |

Chip's known cost: **easy to forget to bind** → unbound sessions pile up. The
mitigation here is visibility (the dashed `unbound` chip sits in the composer
the whole time, and row badges stay muted), not friction — a nudge, not a gate.
A future pass could add a soft "still unbound after N messages" hint, kept out
of this mockup on purpose.

## When this wins

Quick capture ("jot this down before I lose it"), voice-origin sessions, and
any workflow where project affiliation is genuinely decided a few messages in —
which is most of them. If every session were born with a known repo, 201's
menu-first would be right; real capture isn't like that.

## Tasks rail ruling

Tasks stay as a rail slot, serving as the **cross-session task view** (filter
all sessions' tasks by status/owner); per-session task lists live in the
session detail, matching the consolidation brief.
