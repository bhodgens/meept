# Variant: ATTENTION-FIRST OPS DECK

**Design stance.** The question inbox IS the product. Everything else exists to
answer "what do I decide, and does it affect the mission?" — so the decision
cards own the widest, full-height center-left column, and the mission hierarchy
demotes to a compact always-visible left rail.

**Key choices.**
- Decision card anatomy: question → WHY NOW (deadline pressure) → trade-off
  table with the recommended row tinted cyan → RECOMMEND rationale → evidence
  refs → option buttons (recommended option pre-styled as the primary action).
- NASA/JPL flight-control palette: near-black, IBM Plex Mono, cyan primary /
  amber warn / muted red fail; 120px grid + 1% scanline overlay kept whisper-thin.
- Interactions: option click fades the card, rewrites it as a muted one-line
  history entry, and decrements QUEUE DEPTH live; filter chips (gate/budget/
  reopen/history toggle); card ref-click highlights the corresponding tree node;
  paused G4 rail subtree is dimmed; running task dot pulses.
- Interactions (v2): rail goal-row click focuses/dims its cards + count badge;
  resolve toast has a 5s UNDO; LIVE tick button drives spend/age telemetry;
  Ctrl/Cmd+K command palette (jump/filter/resolve-rec-on-all).
- Flat DOM, zero frameworks, single file; realistic Hermes meept data throughout.

**Trade-offs.** Telemetry is a strip, not panels — less at-a-glance cost detail
per goal (rollup lives in the rail footer). History collapse is one toggle, not
a separate view.

**Best for:** an operator whose job is unblocking agents — high-volume decision
queues, approval-gated fleets, few glances at charts.
