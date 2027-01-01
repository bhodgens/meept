# variant b — compact rail

Stance: keep the desktop shell, compact it. A 50px left rail keeps all 9 destinations
(the 7 sections plus tools and settings) one tap away in the same order as today.
Context stays a right-side drawer with the same 5 tabs. Chat pushes over the
sessions list inside the content area.

Key choices:
- Rail reuses the desktop labels shortened where needed (watch, auto); 44×46 targets.
- Top bar keeps brand, title, context toggle, connect icon, and the connection chip.
- The right drawer starts below the status bar so the clock stays visible.

Trade-offs:
- Highest fidelity to the existing code, lowest build risk: same rail structure at a
  phone breakpoint.
- A 50px rail takes 13% of a 390pt screen and labels are 8.5px; not an iOS-native pattern;
  the drawer covers most of the list when open.
- Best for: power users moving from the desktop app; fastest parity milestone.

Verified: 62/62 portrait and 64/64 landscape self-test checks pass; no horizontal overflow.
Picked variant (owner, 2026-12-31). Landscape: compact composer (icon gap 0, 38pt
entry/send, rail 102pt; composer 135pt vs 171pt), collapse button on the composer
and a tray bar to restore it, `<<` collapses the session column to a strip handle.
Options via query: `?composer=docked|tray|peek`, `?sidebar=docked|strip|tray`,
`?tray=open`, `?orient=portrait|landscape`. Compare them in `../variant-b-panels/index.html`.
Landscape: rail + session column + conversation (the desktop three-column shell).
Files: `index.html`, screenshots `../shots/b.png`, `../shots/b-context.png`, `../shots/b-landscape.png`,
`../shots/b-landscape-tray.png`, `../shots/b-landscape-peek.png`,
`../shots/b-landscape-strip.png`, `../shots/b-landscape-sidebar-tray.png`.
Fidelity: shares the current session column (lane tabs + collections lane + filter
popover) and the icon-rail composer with the other variants.
