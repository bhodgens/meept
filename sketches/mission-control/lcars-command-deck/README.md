# VARIANT: LCARS COMMAND DECK

**Stance:** Maximum stylization as an organizing system — Starfleet LCARS console language
(asymmetric rounded-rect "elbow" blocks, uppercase condensed labels, amber #ff9e64 /
teal #7eb8da / lilac #8c7fa0 on deep space) drives the whole hierarchy: three named BAYS
(1 Attention, 2 Mission Board, 3 Telemetry) instead of a generic card grid.

**Key choices:**
- BAY 1 is a horizontal scroll-snap row of decision cards; the question is set in large
  condensed caps, option A/B tabs use the palette color-coding, rec badge + age make the
  top ask unmistakable. Resolve click flips the card to a hatched RESOLVED block and
  decrements queue depth live.
- BAY 2 goals are stacked color-keyed bars with phase/task segment strips; clicking a bar
  filters BAY 1 to that goal (toggle/clear via the header tag).
- BAY 3 telemetry cells are big-number readouts (spend, breaches, rounds, queue, oldest ask).
- Interactions (v2): card spine click flashes the Bay 2 goal bar; goal chip click
  dims other Bay 1 cards + count badge; resolve toast has a 5s UNDO; LIVE pill in
  the header toggles a simulated tick (spend +$0.02, card A ages); Ctrl/Cmd+K
  command palette (jump/filter/resolve-rec-on-all).
- No glow/text-shadow effects; legibility via dark ink on light blocks, tabular numerals.

**Trade-offs:** heavy typography + 430px cards are wide; filter hides cross-goal context;
LCARS curvature costs vertical space vs a dense table.

**Best for:** an operator who wants a themed "bridge" glance-board where the next decision
is structurally the loudest thing on screen, not merely highlighted.
