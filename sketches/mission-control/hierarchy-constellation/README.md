# Mission Control — Variant: Hierarchy Constellation

**Stance:** the hierarchy IS the hero. Goals are mission cards in a quiet center
canvas; each unfolds into a plan→task dependency flow drawn left-to-right with
pure-CSS connectors (dashed amber = blocked edge, dashed red = fail edge, dotted
= provenance). Steps are segmented bars (cyan = current, red = failure point).
**Attention queue:** right-docked drawer, glowing badge count (3), slides open via
transform; every card carries question / why / trade-offs / recommendation /
options. Clicking an option collapses the card into the resolved history and
decrements the badge. **Aesthetic:** Linear/Vercel minimal dark (#0a0a0f family),
Inter, 1px borders, generous whitespace; cyan glow reserved exclusively for
actionable items (badge, recommended option) — everything else stays quiet.
**Interactions (v2):** goal-id chip click focuses the drawer (dims other
cards + count badge) and card goal-tag click expands/flashes the goal card;
resolve toast has a 5s UNDO; header ❚❚ live button toggles a simulated tick
(spend +$0.02, card A ages). Kept keyboard-light — no command palette here.
**Best for:** operators who think in goal→plan→task structure and want the whole
decomposition at a glance with decisions kept in a side rail, not the feed.
