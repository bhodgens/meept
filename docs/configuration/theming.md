# Theming

Meept's TUI and GUI share one set of color tokens. `theme/tokens.json5` at
the repo root is the single source of truth.

## Variants

| Variant    | Look |
|------------|------|
| meept      | **default** — the house palette: palette C — the original GUI orange and green, no blue role (`info` is amber `#FFAA33`), on the deep charcoal neutral ladder (`surface` `#0E0E10`, `surfaceAlt` `#16161A`, `border` `#2C2C31`, `textPrimary` `#E0E0E0`, `textMuted` `#8A8F98`, `error` `#FF3366`); the ONLY palette with a bundled background image (`assets/images/gui-bg.png`) |
| meept-clean| exact colour duplicate of `meept`, with NO bundled background image (background images are palette-scoped; see flutter_gui.md) |
| meept-lite | palette B — the low-noise companion to the house palette (muted mint secondary `#00D9A0`, rose error `#FF4D72`, sky-blue info `#59A6FF`, cooler neutrals `surface` `#141519`, `surfaceAlt` `#1D1F25`, `border` `#2F333D`), used by the meept-lite client colours; no bundled background image |
| cyberpunk  | orange-on-black, matches the historical GUI palette exactly |
| midnight   | tokyo-night style blues/greens on deep indigo |
| solarized  | classic solarized dark tones |
| nord       | arctic blues/purples on slate |
| gruvbox    | warm orange/accent on dark grey |
| dracula    | purple/pink on dark blue-grey |
| acid       | lime/cyan on near-black green |
| ember      | hot orange/amber on near-black brown |
| sociopath  | LIGHT variant — blood red on off-white |

`meept` keeps `cyberpunk`'s accent ramp, swaps the blue `info` for `#FFAA33`
(cyberpunk's own `primaryGlow`), and carries palette C's deep charcoal neutral
ladder (plan 20261231-rail-shell-theme-parity): `surface` `#0E0E10`,
`surfaceAlt` `#16161A`, `border` `#2C2C31`, `textPrimary` `#E0E0E0`,
`textMuted` `#8A8F98`, plus the mockup error red `#FF3366` (cyberpunk keeps
its lifted `#FF4F7B`). This replaces the 2026-12-30 mockup-grey ramp
(`surface` `#1A1A1A`, `surfaceAlt` `#2A2A2A`, `border` `#333333`, `textMuted`
`#8A93A3`). It is the shipped default for the TUI, the Flutter GUI, and
`config/client.json5`.

`meept-lite` is palette B, the low-noise companion (plan
20261231-rail-shell-theme-parity): same orange ramp, cooler neutrals
(`background` `#0B0B0C`, `surface` `#141519`, `surfaceAlt` `#1D1F25`,
`border` `#2F333D`, `textPrimary` `#E8E9EC`, `textMuted` `#9AA1AE`) and
softer status hues (`secondary`/`success`/`terminalGreen` `#00D9A0`,
`warning`/`terminalAmber` `#FFC44D`, `error` `#FF4D72`, `info` `#59A6FF`).

## Contrast floors

Every built-in variant clears WCAG 2.x AA on all three beds (`background`,
`surface`, `surfaceAlt`) — there is no allow-list:

- **4.5:1** (AA normal text): `textPrimary`, `textMuted`, `secondary`,
  `warning`, `primary`.
- **4.0:1** (owner mockup ruling): `error` — the house mockup red `#FF3366`
  measures 4.04:1 on `surfaceAlt`.
- **3.0:1** (AA non-text UI marks/status chips): `accent`, `success`, `info`.

`ui/flutter_ui/lib/theme/contrast.dart` holds the floor map; the Go gate
(`theme/tokens_gate_test.go`) and Dart gate
(`ui/flutter_ui/test/theme/variants_gate_test.dart`) enforce it on every
built-in variant, and the same floors are reported as an advisory warning
for user-file variants.

Palette option 1 (2026-12-29) lifted these hue-preserving values to clear
the floors on every bed:

| Variant | Lifted roles (old → new) |
|---------|---------------------------|
| cyberpunk | `error` `#FF3366` → `#FF4F7B` (meept uses the mockup `#FF3366` again, see above) |
| midnight | `textMuted` `#767FA8` → `#979CB2` |
| solarized | `primary`/`warning` `#B58900` → `#D3A001`, `secondary`/`success` `#859900` → `#9CB302`, `error` `#DC322F` → `#FF8482`, `info` `#268BD2` → `#268ED7`, `textPrimary` `#93A1A1` → `#9BABAB`, `textMuted` `#657B83` → `#8FADB7` |
| nord | `primary` `#88C0D0` → `#8BC5D5`, `secondary`/`success` `#A3BE8C` → `#A6C68B`, `error` `#BF616A` → `#F3A8AF`, `textMuted` `#94A4B8` → `#B3BDC9` |
| gruvbox | `primary` `#FE8019` → `#FFA55C`, `secondary` `#8EC07C` → `#92C87E`, `error` `#FB4934` → `#FFA196`, `textMuted` `#BDAE96` → `#C9B89C` |
| dracula | `primary` `#BD93F9` → `#CAA6FF`, `error` `#FF5555` → `#FF9C9C` |
| acid | `textMuted` `#77907A` → `#79937C` |
| ember | `error` `#FF2D55` → `#FF3D62` |
| sociopath | `error` `#D92D20` → `#C9261A`, `warning` `#B54708` → `#B24608`, `textMuted` `#6A6A64` → `#686864` |

## Roles

Every variant defines exactly these 19 roles (frozen; enforced by tests):

primary, primaryBright, primaryDark, primaryGlow, accent, secondary,
success, warning, error, info, background, backgroundTint, surface,
surfaceAlt, border, textPrimary, textMuted, terminalGreen, terminalAmber

`backgroundTint` is the GUI background matte: the Flutter app draws it over
`gui-bg.png` at alpha 0x33 (~20%), so the background image reads as a
theme-matched wash instead of a fixed color.

## Selecting a theme

Both surfaces list variants from the registry, never from a hard-coded list:
Go uses `theme.Registry()` (built-ins merged with the user file), Flutter
uses `paletteVariantNames` (mirror plus user file). The GUI settings
dropdown is registry-driven the same way.

### TUI

- Live swap via the `/theme` slash command — no restart needed:

  ```
  /theme              # opens a picker modal: j/k or up/down move, enter
                      # selects, esc cancels without touching anything
  /theme midnight     # applies immediately and persists the choice
  ```

  `/theme <name>` applies first, then saves `rendering.ui_theme` to
  `~/.meept/client.json5`. If the save fails, the theme stays applied for
  the current session and the status line says so. An unknown name errors
  with the valid variant list and leaves everything untouched.
- Or set the startup value in client config (`~/.meept/client.json5`):

  ```json5
  {
    rendering: {
      ui_theme: "midnight", // any registry name
    }
  }
  ```

- Set it from the CLI:

  ```
  meept config set rendering.ui_theme midnight
  ```

- Unknown or stale values in the config fall back to the house `meept`
  palette with a warn (both clients).
- Note: `rendering.theme` is a different key — it selects the *syntax
  highlighting* theme (chroma), not the UI palette.

### GUI (Flutter)

- Settings panel → "palette" dropdown (lists every registry variant). The
  swap applies immediately and is saved to the `ui_theme` key in local
  storage.
- The preference also mirrors to client config (`rendering.ui_theme`) and
  the GUI syncs the active palette from `rendering.ui_theme` on client-config
  load, so a theme chosen from the TUI/CLI is applied without a reload.
- Unknown or stale values fall back to the house `meept` palette.
- The palette editor is available on both desktop and web: desktop saves via
  `saveUserThemeVariant`, web saves through the daemon (`POST
  /api/v1/themes`, then refreshes the registry from `GET /api/v1/themes`).
  The daemon theme write is **loopback-only**: `POST /api/v1/themes` answers
  `403` (`theme write is restricted to loopback clients`) to any non-loopback
  client, so a web GUI on the same host as the daemon saves normally while a
  remote web browser (LAN/Tailscale) cannot persist a palette. The `GET` list
  is not loopback-gated; normal auth still applies.
- Brightness follows the palette, not the name: a palette whose background
  luminance exceeds 0.5 (e.g. sociopath, or a light user variant) renders
  with `Brightness.light` and a light ColorScheme automatically.
- The background matte (`backgroundTint`, see Roles) tints `gui-bg.png` in
  every view that uses the background image.

## User theme file

Both clients read `~/.meept/theme.json5` (under `$MEEPT_HOME` when set).
The file has the same shape as the embedded `theme/tokens.json5`:

```json5
{
  // JSON with comments, trailing commas and unquoted keys is accepted (both
  // sides parse with a tolerant JSON5-ish reader).
  "mytheme": {
    "primary": "#FFAA00",
    // ... all 19 roles, each a #RRGGBB hex
    "backgroundTint": "#332200"
  }
}
```

Rules (identical on both sides):

- Variant names must match `^[a-z0-9][a-z0-9-]{0,31}$`.
- A variant must define the full frozen role set (19 roles incl.
  `backgroundTint`), every value a `#RRGGBB` hex.
- A name that collides with a built-in variant: the USER FILE WINS
  (override, with a warning).
- An invalid or incomplete variant is skipped with a warning; valid
  siblings survive.
- An absent, empty, or malformed file is a silent no-op — the app starts
  with built-ins regardless.

## How consumers read the tokens

- Go: package `theme` embeds tokens.json5 and exposes `Parse`; `theme.Registry()`
  is the merged built-ins + user-file view used by `internal/tui`, `internal/tui/viz`,
  and both palette bridges.
- Flutter: `lib/theme/tokens_data.dart` holds a const copy of the same map;
  `lib/theme/user_tokens.dart` loads the user file and merges it at the same
  seam. A parity test (`test/theme/`) fails if the copy drifts from
  tokens.json5, and a Go guard test
  (`internal/tui/theme_registry_guard_test.go`) fails if any consumer
  re-introduces a hard-coded variant list.

## Adding a built-in variant

1. Add the variant with all 19 roles to `theme/tokens.json5` (file order =
   the Flutter dropdown order — `paletteVariantNames` reads the merged
   map's insertion order, so `tokens.json5` position + mirror position
   is what the GUI shows). The TUI picker is the exception: it renders
   `theme.Tokens.Names()`, which is SORTED alphabetically, regardless of
   file order.
2. Mirror it byte-exact in `ui/flutter_ui/lib/theme/tokens_data.dart`.
3. Run: `go test ./theme/ ./internal/tui/ -run 'TestVariantSet|TestRoleSetComplete|TestContrastWCAG|TestNoHardcodedVariantLists' -count=1`
   and `cd ui/flutter_ui && flutter test test/theme/`.
   Nothing else needs editing: the registry, both pickers, and the settings
   dropdown read the lists from the data.

Adding a personal theme needs no repo change at all — drop it in
`~/.meept/theme.json5`. The GUI picks it up on next launch; the TUI caches
the merged registry once per process, so restart the TUI (or the client)
before `/theme <newname>` will accept it.
