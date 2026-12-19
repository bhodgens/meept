# Variant: CHRONO BOARD — MISSION TIMELINE

**Design stance.** Time IS the hero. The primary question this board answers is
"which projects are in process, over time?" — so a 24-hour swimlane chart owns
the top third of the screen, and the event stream / attention queue are its
zoom-in detail, not the other way around.

**Key choices.**
- **Timeline (top ~34%).** One swimlane per goal, x-axis = hours ago (T−24h at
  left, NOW line pinned right, teal). Plan phases and tasks are positioned bars:
  done = dim teal fill, in-progress = amber fill with a pulsing head (G1 phase
  05 running, t-101 coder 4/7), failed = coral segment (t-401 fail at step 6,
  G2 first-pass rejection), blocked/pending = striped dashed ghost (t-103,
  t-201, G3 plan). The G4 sweep bar shows 12 internal round ticks; the $10.00
  cap is a vertical coral cap-line where the red failure segment lands. G1
  spans the recent 6h (phases 00–04 done + 05 running); G2 wave-B spans
  yesterday.
- **Global scrub crosshair** over the lane field with a floating `T−hh:mm`
  label — reads exact times off the axis anywhere.
- **Focus = the master interaction.** Clicking any timeline bar (or event row,
  or pressing `1-4`) focuses that goal: other lanes dim to 28%, the event
  stream filters to that goal, and the matching attention card auto-expands
  while the others fade (A↔G1, B↔G4, C↔G2). G3 has no open decision → a
  dedicated "NO OPEN DECISIONS FOR G3" note explains the stall lives in the
  plan gate. Click again / `ESC` to clear.
- **Event stream (left 60%).** Append-only monospace log with real timestamps
  (`ts · KIND chip · goal · msg`), kind filter chips ALL/FAIL/REVIEW/BUDGET/PROBE,
  and a LIVE toggle that prepends a simulated event every 4s with a flash-in
  animation.
- **Attention queue (right 40%).** The 3 shared cards as compact rows that
  expand in place (why-now / trade-off A·B with pro/con tinted / REC line /
  evidence refs / option buttons). Option click resolves → row collapses to a
  one-line `✓ RESOLVED …` history entry, counts decrement in header + panel
  head, toast confirms. Emptying the queue reveals **ALL CLEAR**.
- **Aesthetic.** Near-black, 96px horizon lines, whisper scanline overlay,
  IBM Plex Mono throughout, teal/amber/coral semantic fills only, all labels
  letterspaced caps. Futuristic-minimal; no gradients beyond one panel fade.

**Interactions (7 distinct).** (1) timeline bar / event row / `1-4` → goal
focus (dim + filter + card expand), (2) `F` cycles focus, `ESC` clears,
(3) LIVE toggle via button or `L`, with 4s append timer, (4) kind filter chips,
(5) attention card expand/collapse in place, (6) option-click resolve → history
line + toast + live counters, (7) lane scrub crosshair with time readout.
Plus a running header clock.

**Trade-offs.** The swimlane chart compresses per-task detail — you see spans
and states, not step progress text beyond the bar label. Two lanes (G3) are
nearly empty by design: the emptiness IS the status. Focus mode filters the
stream, so cross-goal correlation needs clearing focus first.

**Best for:** an operator asking "what's moving right now, how long has it been
moving, and where did time go yesterday?" — fleet leads reviewing multi-day
agent activity against a clock.
