# theme configurator (sketch)

standalone, offline html sketch of a palette configurator for meept themes.
tune the 19 frozen colour roles, watch a meept shell repaint from them, and
export a `theme.json5` variant that the gui and tui already know how to load.
no flutter, go or dart product code is touched by this folder.

## files

- `index.html` - the deliverable, single self-contained file (no cdn, no network).
- `index.template.html` - source template with a `/*__TOKENS__*/` placeholder.
- `build.py` - reads `theme/tokens.json5` (string-aware `//` comment strip,
  trailing comma drop, 19-role validation) and bakes the 11 built-in variants
  into `index.html`. rerun after any tokens change:
  `python3 sketches/theme-configurator/build.py`
- `verify.mjs` - headless playwright checks + screenshots (see verification).
- `shots/01-default-meept.png`, `shots/02-nord-edited.png` - review shots.

## what it does

- left: base-variant dropdown (all 11 built-ins in `tokens.json5` file order,
  default `meept`), variant-name field validated against
  `^[a-z0-9][a-z0-9-]{0,31}$`, and `reset to base`.
- live preview: a small meept shell (rail 68, sessions column 288, chat pane,
  message bubbles, terminal block, composer with icon rail, primary send
  button, secondary `tts on` button, warning and error text). every one of the
  19 roles is painted somewhere in the preview.
- role editor: 19 rows of swatch, role name, hex field + native colour input.
  the 8 text-carrying roles (`primary`, `secondary`, `success`, `warning`,
  `error`, `info`, `textPrimary`, `textMuted`) carry three wcag badges against
  `background`, `surface` and `surfaceAlt`. same math as
  `ui/flutter_ui/lib/theme/contrast.dart` (sRGB 0.03928 threshold, 0.2126 /
  0.7152 / 0.0722 coefficients).
- badge bands: green `>= 4.5` (aa text), amber `3.0-4.5` (clears the aa
  non-text floor only), red `< 3.0`. the brief said "red below 4.5" and
  "amber 3.0-4.5"; those overlap, so this uses the three disjoint bands that
  the two numeric cutoffs imply.
- export: read-only json5 textarea + `download theme.json5`. the file holds
  only the edited variant, all 19 roles in frozen order, uppercase `#RRGGBB`,
  with a few `//` header comments (both loaders strip those). a changed-count
  vs the base variant is shown next to the reset button and in the export
  header.
- validation: invalid hex marks the field bad, leaves the token untouched and
  reverts on blur. invalid variant name shows the regex rule, disables the
  download and keeps the last valid name in the export (flagged in the header).

## how to use the export

1. download `theme.json5` and save it as `~/.meept/theme.json5` (or under
   `$MEEPT_HOME` when set). if the file already exists, paste this one variant
   into the existing object instead of overwriting other variants.
2. restart the gui, then pick the variant name under
   `settings > appearance > palette`. the dropdown reads the merged registry
   (built-ins + user file).
3. tui: restart it, then `/theme <name>` applies the palette live and persists
   `rendering.ui_theme` to `~/.meept/client.json5`.

the export is strict json with `//` header comments, so it parses after the
loaders' comment strip. rules the loaders enforce and this sketch mirrors:
variant name regex above; exactly the 19 frozen role keys; every value
`#RRGGBB`; a user variant whose name matches a built-in overrides the
built-in (user file wins, warning logged); invalid or incomplete variants are
skipped while valid siblings survive.

## limits

- the gui merges `~/.meept/theme.json5` once at startup, so a restart is
  required to see a new or edited file.
- the tui caches the merged registry once per process, so it also needs a
  restart before `/theme <newname>` accepts a freshly added variant.
- the gui web build cannot read a local `theme.json5` at all (no file access).
- low contrast is advisory: a low-contrast user variant still loads and only
  logs a warning. the badges here are guidance, not a gate.
- the sketch edits colours only. per-palette background images under
  `~/.meept/backgrounds/<palette>/` and the built-in `meept` background picture
  are outside the token model. `meept` and `meept-clean` are byte-identical in
  colour; the picture belongs to `meept` only.
- page chrome (strip, cards, editor) stays on the house `meept` palette so the
  controls stay readable while the preview card follows the edited tokens.

## verification

`node sketches/theme-configurator/verify.mjs` (playwright at
`/Users/caimlas/node_modules/playwright`, `chromium.launch({channel:'chrome'})`,
viewport 1440x900, then 1100 for an overflow check). 72/72 checks pass:

- `node --check` on the inline script: pass (extracted to a temp file).
- offline: no external `src`/`href`, zero non-`file://` requests, zero
  pageerror/console errors.
- edit a hex field: swatch computed colour, preview `--primary`, native colour
  picker, export json and changed-count all update; lowercase input
  normalises to uppercase.
- colour picker input drives the hex field and export.
- switch base to `nord`: all 19 fields equal `tokens.json5` nord values, name
  resets, preview `--bg`/`--muted` repaint, export key is `nord`.
- contrast badges: nord `info` shows amber on surface (3.74) and surfaceAlt
  (3.21); nord `primary` starts all green, flips to red at `#111111`
  (1.51 / 1.88 / 2.19) and back to green at `#FFFFFF` (12.49 / 10.06 / 8.63).
- export: parses after comment strip, exactly one variant, all 19 keys in
  frozen order, no trailing comma; downloaded `theme.json5` equals the
  textarea.
- name validation gates the download; invalid hex reverts on blur.
- no horizontal overflow at 1440 or 1100 in either state.
- `vision_analyze` on both shots: clean (no overlap, clipping, overflow, or
  hidden bars). the first shot pass caught a `position:sticky` strip painting
  mid-page under fullPage capture; the strip is now static and the export box
  tall enough to show all 26 lines.

## tokens.json5 notes

- 11 built-ins, all with exactly the 19 roles in canonical order, all
  `#RRGGBB`. `meept-clean` is byte-identical to `meept` in colour.
- `docs/features.md` still says "10 built-in variants" in a couple of places;
  `tokens.json5` and the gui mirror have 11.
- `cyberpunk.error` is `#FF4F7B`, not the `#FF3366` still quoted in
  `sketches/session-citizens/final-a-sessions.html` and the mockup
  conventions snippet.
- every built-in clears 3.0 on the 8 text roles; the lowest is `solarized`
  `info` at 3.06. amber badges appear at rest on `solarized` info, `nord`
  info (3.21), and `gruvbox` success (4.27) / info (3.28).
- `contrast.dart` uses a different floor map than the badge spec here:
  `kTextRoleFloors` puts `success` and `info` at the 3.0 ui floor and also
  includes `accent` at 3.0; the badge spec lists 8 roles (drops `accent`, puts
  `success`/`info` in the text group). the sketch follows the badge spec for
  what rows get badges but uses the same contrast math.
- `tokens.json5` comment in `meept` has a typo: "the blue blueInfo value".

**Decision: not recorded here.** The shipped editor lives in Settings; which
of these sketches it came from was not written down when it landed.
