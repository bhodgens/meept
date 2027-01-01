# meept ios — shell mockups

Interactive mockups of the existing Flutter UI rebuilt for an iPhone, plus the
requirements review to start the iOS port.

## what is here

- `index.html` — hub: comparison table, screenshots, blockers, decisions, verification.
- `REQUIREMENTS.md` — evidence-backed iOS build review (file:line for every blocker).
- `variant-a-tab-bar/` — bottom tab bar (5 tabs incl. more sheet), context as bottom sheet.
- `variant-b-rail/` — compact 50px rail with all 9 destinations, context as right drawer.
- `variant-c-chat-first/` — sessions home, chat push, 8-tile sections grid page.
- `variant-b-panels/` — picked variant b + harness comparing landscape composer options
  (compact docked / bottom tray / peek pill) and sidebar options (docked / strip /
  slide-in tray). Query params on variant b: `?composer=docked|tray|peek`,
  `?sidebar=docked|strip|tray`, `?tray=open`.
- `shared/ios.css`, `shared/core.js` — shared tokens (from `tokens_data.dart` meept variant),
  data, and click behaviour. Every variant uses the same data and controls.
- `shots/` — screenshots of each variant and key states (chat, context, connect).

## how to use

Open `sketches/ios-app/index.html` in a browser. Open a variant directly to use it
as a phone (the page widens to full-bleed at ≤520px, otherwise shows a 390×844 frame).

Every control works: sessions|collections lane tabs, collection rows, the filter
summary popover (status + origin), inline session search, project collapse, the
composer icon rail (steer / verbosity / tts), mic, send (simulated reply), back,
tabs/rail/grid tiles, context tabs, change accept, tool category chips + tool rows,
row accordions, and the connect/pair sheet from the connection chip.

## verification

Each variant has an embedded self-test that clicks real controls and asserts visible
DOM state. Run with `?selftest=1` and read `document.body.dataset.selftest`.

```
CH="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
"$CH" --headless=new --disable-gpu --disable-features=MacAppCodeSignClone \
  --virtual-time-budget=4000 --window-size=600,1000 --dump-dom \
  "file://$PWD/variant-a-tab-bar/index.html?selftest=1" | grep -o 'data-selftest="[^"]*"'
```

Last run (2026-12-31): portrait a 62/62, b 63/63, c 64/64; landscape a 66/66, b 67/67,
c 68/68; variant-b-panels 79/79. 0 fail. No horizontal overflow at 390pt design width,
at the 500px headless viewport, or at 844×390 landscape.

Manual orientation: every mockup accepts `?orient=portrait|landscape` (and `auto` is
the default viewport rule). The panels harness has an orient switch (auto / portrait /
landscape) so landscape can be viewed in a normal desktop window.

Decisions (2026-12-31): variant b (compact rail); network path LAN for dev + hosted
meept.dev relay for shipped builds; pairing code/QR carries the cert fingerprint;
composer keeps all three options (compact docked, bottom tray, peek pill); sidebar
uses the slide-in tray with an edge-swipe gesture (swipe right from the left edge to
open, swipe left to close) plus `<<`; bundle id com.meept.ui; TestFlight internal
first; v1 scope is full desktop feature parity. Push/background: APNs in v1, as a leaf
right after the shell runs on a device. Composer: the text entry stretches to the
full composer row height in both orientations (entry = rail = 140pt portrait, 102pt
landscape) so there is no dead whitespace; landscape compacts the rail (gap 0, 34pt
buttons, 38pt mic/send; composer 135pt) and can collapse to a 39pt tray bar or a
floating peek pill. Session column: `<<` collapses it to a 26pt strip that pushes the
conversation right (no overlay); in landscape the strip has no label, only the chevron;
or it opens as a slide-in tray with scrim. The hub index embeds the panels mockup as a
live iframe.

Both orientations: portrait is the 390×844 phone frame; landscape (844×390, window
wider than tall) turns sessions into a two-pane split — session column 280pt left,
conversation right, other sections full width, status bar hidden, compact tab bar.

Fidelity: the mockups follow the current Flutter implementation. The session column
uses the sessions|collections lane tabs, search/+ /<< icons row, filter summary
popover and collections lane (session_column.dart:1880-2095, collections_lane.dart).
The composer is the icon rail (steer bolt, verbosity bars, tts) beside a black level
entry, mic and 44x44 send — not text mode chips (chat_input.dart:2530-2740). Chat
bubbles have no avatars (chat_message_bubble.dart:289-341) and plan events render as
a plan notification bubble (plan_notification_bubble.dart).

## status

- Mockups: complete and verified.
- iOS code: none landed. `ui/flutter_ui/ios/` does not exist.
- Awaiting owner pick: variant a, b, or c (see hub decision bar).
