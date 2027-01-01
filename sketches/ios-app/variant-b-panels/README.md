# variant b panels — landscape composer + sidebar options

Picked shell: variant b (compact rail). This page puts a harness bar above the
landscape phone so both landscape problems can be compared in one place.

## composer options

| option | what it does | composer height | chat stream |
|--------|--------------|-----------------|-------------|
| compact docked | always visible; landscape compaction applies (icon gap 0, rail buttons 34pt, 26pt visuals, 38pt entry/send); the entry stretches to the full composer row height in both orientations | 135pt | 197pt |
| bottom tray | composer starts collapsed to a 39pt tray bar (`message meept… ▴`); tap the bar to open, `▾` collapses again | 39pt collapsed | 293pt |
| peek pill | composer hidden; a floating orange `message` pill bottom-right opens it; `▾` collapses back to the pill | 0pt collapsed | 332pt |

## sidebar options (session list, not the rail)

| option | what it does |
|--------|--------------|
| docked | session column sits at 280pt between rail and conversation |
| strip (‹‹) | column hidden; a 26pt strip handle on the left reopens it and pushes the conversation right (layout column, never overlays); `<<` in the header collapses it; in landscape the strip shows only the chevron, not the word "sessions" |
| slide-in tray (picked) | column hidden behind a 22pt edge handle and a 3pt orange edge cue; tap the handle or swipe right from the left edge (drag ≥34pt) to slide the column in over the conversation after the rail with a scrim; swipe left on it, pick a session, tap the scrim, or press `<<` to close |

Orientation: the harness has an `orient` group (auto / portrait / landscape). landscape
forces the 844×390 frame in any window; auto follows the viewport (wide and ≤520px
tall). Deep states: `?composer=docked|tray|peek`, `?sidebar=docked|strip|tray`,
`?tray=open`, `?orient=portrait|landscape`.
The same options work on the picked variant page (`../variant-b-rail/index.html`).

Verified: 79/79 self-test checks pass in landscape (844×390); 0 fail (includes the edge-swipe open/close checks). No horizontal overflow.
Owner decisions (2026-12-31): composer keeps all three options (compact docked default, bottom tray, peek pill); sidebar uses the slide-in tray with the edge-swipe gesture; v1 scope is full desktop feature parity.
Files: `index.html`, screenshots `../shots/panels.png`, `../shots/panels-tray.png`,
`../shots/panels-peek.png`, `../shots/b-landscape-tray.png`, `../shots/b-landscape-strip.png`,
`../shots/b-landscape-sidebar-tray.png`.
