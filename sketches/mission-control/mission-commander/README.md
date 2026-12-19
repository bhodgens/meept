# Mission Commander Split

Variant 4 of the Mission Control dashboard mockup family. A two-pane
spacecraft-commander console: goal detail on the left, the attention
inbox on the right, a goal selector strip on top.

Open directly: `open index.html` (self-contained, no build, no external
JS/CSS; the IBM Plex Mono reference degrades to the system monospace
when offline).

## Layout

- **Top strip** — 4 goal tabs (state dot · name · employee/rounds/cost ·
  age-of-oldest-ask badge, `▲ 8m` amber or `no asks`), brand block, live
  UTC mission clock.
- **Left 55% — detail pane** for the selected goal:
  - header: objective, state chip, plan, rounds, cost rollup;
  - plan phase strip: `00`–`05` chips with done / in-progress (blinking)
    / blocked / failed states;
  - `GRAPH` tab: task cards with per-step status squares, `depends_on`
    arrows (`dep s3 → s4`), blocked/failed callouts, verdict badges
    (pass / flagged / rejected) on steps;
  - `COST` tab: CSS bar chart of the three cost buckets + dashed red
    cap line positioned per goal (G4 sits over cap);
  - `VERDICTS` tab: per-step review rows, including the rejected
    fence-sweep (`review_vacuity`, card C) for G2.
  - All 4 goals have full detail states; **G4 paused** renders dimmed
    with a "last round R12 · 03:41 MST / cap breach" note.
- **Right 45% — ATTENTION inbox**: cards (gate-approval A, budget B,
  reopen C) with question / why / A-B trade-offs / REC tag / evidence
  refs / age; plus the historical resolved strip (G3 approval, 3h ago).

## Interactions

1. **Goal-tab click** swaps the whole left pane (data states for G1–G4).
2. **Keyboard `1`–`4`** selects a goal; `g`/`c`/`v` switches left tabs;
   **Esc** blurs focus and clears highlights.
3. **Attention resolve** — clicking option A or B flips the card into a
   green resolved strip (`journaled: option B`) and fires a bottom
   toast `› journaled: option B — <label> (<ref>)`; the ask badge on
   the goal strip clears.
4. **Evidence jump** — clicking a card-A evidence ref (`turnjournal:run_42`
   → t-102, `bench cell-9` → t-101/s5) selects G1, switches to GRAPH,
   highlights and smooth-scrolls the matching step/task; journal-only
   refs answer with a toast.
5. **ALL CLEAR empty state** — resolving A+B+C drains the inbox into a
   cyan `ALL CLEAR` surface with a `replay open cards` drill button.
6. **Live feel** — ticking UTC mission clock, heartbeat counter in the
   footer, blinking in-progress chips, and card A's ask badge ages +1m
   every 12s.

## Aesthetic

Quiet dark `#0b0e13`, tabular mono numerals, thin cyan focus lines,
amber attention accents, 2px border radii — futuristic by precision,
not decoration.

## Data

Shared fake dataset across the family (4 goals, G1 plan
`voice-clone-ensure` phases 00–04 done / 05 in-progress, t-101/102/103,
G2 tier-2 `t-201`, G4 `t-401` budget failure at $12.40/$10.00 cap, 3
open attention cards + 1 resolved). Do not modify sibling variants in
this directory.
