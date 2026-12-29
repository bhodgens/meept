# composer mode controls - four mockup variations

design-review set for the three composer mode controls (steer / verbose / tts)
in the meept Flutter chat composer. mockups only: no Flutter or Dart file was
touched. source of truth for behaviour and geometry:
`ui/flutter_ui/lib/features/chat/chat_input.dart` (composer row, `_ComposerChip`,
`_SendButton`, `_EntryField`), `lib/providers/verbosity_provider.dart`,
`lib/providers/tts_provider.dart`.

open the gallery first:

```
open /Users/caimlas/git/meept/sketches/composer-modes/index.html
```

## what the three controls do (verified in the code)

| control | behaviour | rest | on |
|---|---|---|---|
| steer | arms steer mode: the next message is injected into the running turn instead of queued as a new turn | off | armed, `roles.primary` |
| verbose | cycles reply verbosity quiet -> normal -> verbose -> quiet (names from `VerbosityLevel`: `quiet` 0, `normal` 1, `verbose` 2; default `normal`) | `verbose:normal` | `verbose:verbose`, `roles.primary` |
| tts | toggles text-to-speech read-aloud of assistant replies | off | on, `roles.secondary` (#00FFAA) |

shipped shape today: three `_ComposerChip` pills stacked vertically left of the
entry. each pill is 26px tall inside a 44px tap box (`_kChipHeight`,
`_kChipPadH`), 4px gaps, no tooltip, so the column is about 140px tall and
about 112px wide next to a 3-line entry that is 74px tall. the row itself is
composer padding 16 / 8, 8px gaps, 44x44 send (`_kSendSize`), entry minLines 3 /
maxLines 8 (expanded cap 40).

## the four variations

| # | file | display principle | space beside the entry | state at rest | to arm steer | rank |
|---|---|---|---|---|---|---|
| 01 | `01-icon-rail.html` | three 15px icon buttons stacked vertically, tooltips only, 1-3 bars lit on the level icon show verbosity | 26px wide, 82px tall | glyphs + colour only, no words | 1 click | 2 |
| 02 | `02-micro-labels.html` | three borderless 10px text micro-labels stacked vertically, muted at rest, accent word + 2px left bar when on | 96px wide, 64px tall | three muted words | 1 click | 1 |
| 03 | `03-overflow-popover.html` | one 26px `···` button opens a popover: steer switch, quiet / normal / verbose segment, tts switch | 26px wide, 26px tall (popover overlays) | one muted button, tinted when any mode is on | 2 clicks | 4 |
| 04 | `04-inside-footer.html` | controls move inside the entry box as a footer row bottom-left inside the border; send stays at 44x44 far right | 0px beside the entry, 32px footer inside it | three muted words inside the box | 1 click | 3 |

measured in the built pages: empty entry 3 lines = 74px (74px text area + a 32px
footer row = 99px in 04); expanded entry 15 lines = 290px (315px in 04).

every page shows:

- one numbered heading (01 ... 04), a one-line description of the principle, and
  a pros / costs list for that variation;
- the composer band at the 1100px pane width with `#000` background, 1px `#333`
  top border, 16 / 8 padding, 8px row gaps, and the 44x44 `#FF6600` send button;
- two live composer instances on one shared state: an empty 3-line entry and a
  15-line expanded draft, both bottom-aligned the way the shipped row is;
- clickable controls: steer and tts toggle, verbose cycles quiet / normal /
  verbose, and both bands update together;
- a real hover tooltip (one fixed-position `#tip` element, positioned from the
  anchor rect, shown on hover and on keyboard focus, never a `title` attribute);
- a 2px `#FF6600` `:focus-visible` outline on every control;
- a dashed "mockup harness" bar with the live state readout and `set rest` /
  `set all on` buttons. that bar is mockup chrome, not product UI.

## ranked recommendation

1. **02 micro labels** - words stay visible so nothing is learned by hover, the
   muted borderless column reads quieter than today's pills, active state is a
   word plus a bar, and it keeps the vertical stack the owner asked for. cost:
   `verbose:normal` holds the column at 96px.
2. **01 icon rail** - smallest (26px) and one click for everything, but the
   three glyphs only mean something after a hover. pick it when entry width
   beats first-use discoverability; raise targets from 26px to 30px if adopted.
3. **04 inside footer** - the most familiar chat-composer shape and zero width
   beside the entry, but it drops the vertical stack and adds 25px to the empty
   box. if the vertical stack is negotiable, it outranks 01.
4. **03 overflow popover** - cleanest rest state and the most learnable menu,
   but armed steer is the one state that must not hide behind a button, and the
   common toggles cost two clicks.

## shots

all captures are 1440px wide, full page, rest state first, then the state the
page is named for.

```
shots/index.png
shots/icon-rail.png               shots/icon-rail-active.png
shots/micro-labels.png            shots/micro-labels-active.png
shots/overflow-popover.png        shots/overflow-popover-open.png        shots/overflow-popover-active.png
shots/inside-footer.png           shots/inside-footer-active.png
```

- `-active.png`: all three modes on (`set all on`), popover open for 03.
- `-open.png` (03 only): rest state, popover open above the tall band's trigger.

## open lines

```
open /Users/caimlas/git/meept/sketches/composer-modes/index.html
open /Users/caimlas/git/meept/sketches/composer-modes/01-icon-rail.html
open /Users/caimlas/git/meept/sketches/composer-modes/02-micro-labels.html
open /Users/caimlas/git/meept/sketches/composer-modes/03-overflow-popover.html
open /Users/caimlas/git/meept/sketches/composer-modes/04-inside-footer.html
```

## files

```
sketches/composer-modes/
  build.py                  generator: shared css/js + per-variation control cluster; writes the 4 pages and index.html
  verify.mjs                headless verification (node + /Users/caimlas/node_modules/playwright, channel chrome)
  index.html                gallery: cards, head-to-head table, ranked list
  01-icon-rail.html
  02-micro-labels.html
  03-overflow-popover.html
  04-inside-footer.html
  README.md
  shots/                    screenshots written by verify.mjs
```

rebuild and re-verify:

```
python3 /Users/caimlas/git/meept/sketches/composer-modes/build.py
node /Users/caimlas/git/meept/sketches/composer-modes/verify.mjs
```

## verification (last run: 171 / 171 checks passed)

`verify.mjs` runs, per page:

- `node --check` on every inline `<script>` block;
- geometry: two bands, 1100px pane, 1px top border, `#000` band, 44x44 send in
  `#FF6600`, no horizontal overflow, empty entry height, 15-line expanded entry;
- interaction: click steer / tts and assert the `on` class in both bands and the
  readout; click verbose three times and assert normal -> verbose -> quiet ->
  normal plus the label text; cycling verbosity never shifts the entry's left
  edge; harness presets; `set rest` returns the state;
- tooltips: hover each of the three controls, assert `#tip` visible with text,
  zero rect intersection with the anchor, hidden again on mouse-out; same for
  keyboard focus;
- focus: after a Tab, programmatic focus on each control matches
  `:focus-visible` with a solid 2px `rgb(255, 102, 0)` outline;
- 03 only: popover opens, is fully inside the viewport and left-aligned to its
  trigger, switch and segment clicks update state, only one menu opens at a
  time, escape closes and refocuses the trigger, outside click closes;
- zero pageerror / console errors per page;
- gallery: 4 cards, 4 loaded images, 4 table rows, rank column matches the
  ranked list, no overflow, no errors.

each screenshot was then inspected with vision for overlap, clipping and broken
layout.

## deviations to know about before implementing

- **entry border**: the shipped entry is a black fill on the black band with no
  border, so all four mockups draw a 1px `#333` box to make the entry geometry
  readable. variation 04 needs that border to make sense. if the owner wants the
  shipped no-border look, drop it from 01-03 and 04 becomes unworkable as drawn.
- **not drawn**: the expanded-state expand / collapse caret button above the
  entry (44x44) and the right-edge scrollbar. the mockups isolate the control
  cluster.
- **targets**: 26px (01, 03) and 20px rows (02) are below the shipped 44px chip
  target. acceptable for a mouse-first desktop app; raise them if touch matters.
- **on state is never colour alone**: 01 adds an inset ring, 02 a 2px left bar,
  03 an armed tint plus a ring and real switch knob positions, 04 a 5px dot plus
  an inset ring.
- **copy**: strings and tooltips are lowercase and use hyphens, never em-dashes.
  tooltip wording states the real behaviour (steer injects into the running
  turn; verbosity cycles quiet / normal / verbose, quiet = completion events,
  verbose adds tool starts; tts reads assistant replies aloud).
