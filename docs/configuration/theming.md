# Theming

Meept's TUI and GUI share one set of color tokens. `theme/tokens.json5` at
the repo root is the single source of truth.

## Variants

| Variant    | Look |
|------------|------|
| meept      | **default** — the house palette: the original GUI orange and green, no blue role (`info` is amber `#FFAA33`), muted text lifted to `#8A93A3` for 4.5:1 |
| cyberpunk  | orange-on-black, matches the historical GUI palette exactly |
| midnight   | tokyo-night style blues/greens on deep indigo |
| solarized  | classic solarized dark tones |
| nord       | arctic blues/purples on slate |
| gruvbox    | warm orange/accent on dark grey |
| dracula    | purple/pink on dark blue-grey |
| acid       | lime/cyan on near-black green |
| ember      | hot orange/amber on near-black brown |
| sociopath  | LIGHT variant — blood red on off-white |

`meept` copies `cyberpunk` role for role and changes exactly two: `info`
(`#3399FF` blue → `#FFAA33`, cyberpunk's own `primaryGlow`) and `textMuted`
(`#6B7280` → `#8A93A3`). It is the shipped default for the TUI, the Flutter
GUI, and `config/client.json5`; `cyberpunk` stays available untouched, so
anyone on it sees no change.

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

- Unknown or stale values in the config fall back to cyberpunk with a warn.
- Note: `rendering.theme` is a different key — it selects the *syntax
  highlighting* theme (chroma), not the UI palette.

### GUI (Flutter)

- Settings panel → "theme" dropdown (lists every registry variant). The
  swap applies immediately and is saved to the `ui_theme` key in local
  storage.
- The preference also mirrors to client config (`rendering.ui_theme`) when
  saved through settings.
- Unknown or stale values fall back to cyberpunk.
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
  // JSON with // line comments is accepted (both sides strip comments
  // before parsing); trailing commas are tolerated.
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
