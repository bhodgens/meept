## Variant 001: current-faithful

### Design stance
Exact replica of the live plans tab as of 2026-12-26, so the owner compares
against ground truth rather than memory.

### Key choices
- Layout: 300px plan list (all sessions mixed, no project dimension) + detail pane.
- Faithful details: lowercase orange header + refresh, state dot tiles, phase
  cards with seq number and produces/consumes artifact lists, gate card strip
  (approval / compiler draft / waiting) above the detail, state-badge pills,
  `executing...` spinner pill, j/k footer hint.
- No tokens, no cost, no progress %, no dates anywhere - that absence is the
  baseline the redesign addresses.

### Trade-offs
- Strong at: showing exactly what exists today.
- Weak at: no per-project rollup, no time dimension, no cost/progress signal.

### Best for
- The "before" half of the before/after comparison.
