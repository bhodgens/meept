# meept gui — dropdown menu mockups

Four self-contained HTML pages, generated from one script (`build.py`). No build step, no
server, no dependencies.

    open sketches/dropdown-menus/index.html          # gallery, app style, screenshots
    open sketches/dropdown-menus/01-current/index.html
    open sketches/dropdown-menus/02-terminal-menu/index.html
    open sketches/dropdown-menus/03-command-menu/index.html
    open sketches/dropdown-menus/04-inline-controls/index.html

| variant | question | files |
|---|---|---|
| CHOSEN `05-chosen-command-menu` | the picked design: V2 command menu, footer bar removed | `05-chosen-command-menu/index.html` |
| V0 `01-current` | baseline: what the Flutter app renders today | `01-current/index.html` |
| V1 `02-terminal-menu` | does one consistent terminal-style menu family fix the look? | `02-terminal-menu/index.html` |
| V2 `03-command-menu` | do type-to-filter, keyboard nav and a confirm step fix long lists and misclicks? | `03-command-menu/index.html` |
| V3 `04-inline-controls` | can small choice sets stop being popups at all? | `04-inline-controls/index.html` |

Every page is the same shell, same data and same state model. Only the picker mechanism
changes:

- shell: rail 68px | session column 288px | main pane; top bar 48px; `meept` palette tokens
  parsed from `ui/flutter_ui/lib/theme/tokens_data.dart` at build time
- data: 8 sessions, 4 projects, 10 tools (`tools_dropdown.dart`), 12 palettes
- eight live pickers per page: project scope, grouping, origin, connection chip, session row
  `⋯`, palette, background image, tools

## Owner ruling (2026-12-31)

V2 (`03-command-menu`) is the design, with one exception: the bottom footer bar
(the bar carrying the `x of y` counter and the key hints) is removed. The chosen
page `05-chosen-command-menu/` renders that combination and is featured first in
the gallery. The Flutter implementation is `ui/flutter_ui/lib/widgets/command_menu.dart`.

## Live controls

- Column pickers filter the session list. Grouping switches between `identity feed`,
  `three lanes` (lane tabs `projects` / `employees` / `agents`) and `project only`.
- `delete permanently` shows a toast; the real surface owns the confirm dialog.
- Rail `settings` shows the palette and background pickers. A palette pick rewrites the
  page CSS variables (all 12 token sets are embedded).
- Rail `tools` opens the tools list: a menu in V0–V2, a directory pane in V3.
- URL hashes open a state directly: `#open=scope|grouping|origin|conn|row|palette|tools`,
  `#pane=settings|tools`, `#id=s4` for a row menu.

## Comparison

| dimension | V0 current | V1 terminal menu | V2 command menu | V3 inline controls |
|---|---|---|---|---|
| panel | 4px radius, shadow, no border | 2px radius, 1px border, no shadow | 6px radius, 1px border, soft shadow | no overlay |
| row height | 32 / 34 / 44 / 48 per call site | 34 everywhere | 30 min (two-line rows grow) | 26 segments / 26 chips |
| selected state | orange text only | filled dot + accent text | check mark + accent text | filled chip / swatch border |
| destructive | plain row | red, below a 1px rule | red, second click confirms | right-aligned red button in the strip |
| long lists | scroll, no filter | scroll + category headers | type-to-filter + keyboard | directory pane / swatch grid |
| keyboard | ↑↓ enter esc (no hint) | ↑↓ enter esc + footer hint | ↑↓ enter esc + filter field | tab / click only |
| settings picker | underlined DropdownButton | same pill + same menu | same pill + filterable menu | swatch grid + radio list |

## Measured facts the baseline copies

- no `popupMenuTheme` or `dropdownMenuTheme` in `ui/flutter_ui/lib` — menus fall back to
  Material defaults for shape, shadow, padding, ink
- `surface_kit.dart:522` scope selector: `color: surfaceAlt`, item height 34, selected option
  is accent text only
- `session_column.dart:1595` row menu (`showMenu`): item height 32, `delete permanently` is a
  plain item, no separator, no red
- `session_column.dart:2895`, `:2973` origin / grouping menus: item height 44
- `connection_status.dart:206` connection menu: default item height (48)
- `settings_hub.dart:1080`, `settings_client_sections.dart:636`, `:830`:
  `DropdownButton` with an underline — a third control family
- `tools_dropdown.dart`: ten tool entries in one flat menu, no filter, no category grouping

## Verification

`python3 verify_ui_mockup.py <page> --assertions asserts.js` (skill script) passes on all
four pages: static checks (script syntax, id integrity, tag balance) plus ~24 behaviour
assertions per page (boot render, scope filter, keyboard pick, Escape close, row menu,
destructive arming in V2, disabled `fork session`, measured menu radius / shadow / row
heights, palette token swap, tools filter, inline segments, swatch grid, tools pane, no
horizontal overflow at 1400x950).

Screenshots: `bash shoot.sh` writes `shots/<variant>{,-row,-settings,-tools}.png` plus
`shots/index.png` at 1440x900.

## Rebuild

    python3 sketches/dropdown-menus/build.py
    bash sketches/dropdown-menus/shoot.sh
