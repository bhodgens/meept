# meept gui - settings + tools variations

Three self-contained, interactive mockups for the settings and tools surfaces,
built on the shipped rail-shell geometry and the `meept` palette tokens.

Open any file directly:

    open sketches/settings-tools/01-variation-a-section-rail.html
    open sketches/settings-tools/02-variation-b-card-index.html
    open sketches/settings-tools/03-variation-c-command-hub.html

| file | what it is |
|---|---|
| `01-variation-a-section-rail.html` | A - keeps the shipped shell; the 288px context column becomes the section list for settings and tools; one section at a time as cards; sticky save bar |
| `02-variation-b-card-index.html` | B - settings and tools open as a card grid index; clicking a card drills in with a breadcrumb and back control |
| `03-variation-c-command-hub.html` | C - left filterable list of every setting row, right inspector with key, value and patch; basic / advanced / files mode; open-tool tab strip |
| `04-variation-c2-sections.html` | C2 - the owner pick (2026-12-26): left list shows only high level sections; right side shows that section's children as topic cards (palette, markdown rendering, chrome, timestamps); every control has a plain-words tooltip; no dotted keys, JSON or patch text; raw JSON5 only under config files behind `edit raw`; palette topic carries `show background image` (switch) and `background image` (select, disabled while off) with an `image path` row for a local file |

Plan for C2: `plans/20261226-settings-tools-command-hub/master.md` (9 leaves:
00T test gate, 01 hub scaffold, 02 client sections, 03 background image,
04 stt wiring, 05 daemon sections and files, 06 tools directory, 07 tool
panel controls, 08 parity).

Every variation shows both surfaces: click `settings` or `tools` on the rail.
Controls follow one rule: switch for booleans, dropdown for two to five
choices (and for choices above five), text only for free values.

The written review with findings and the coverage catalogue is at
`.scratch/settings-tools-review-2026-12-26.md`.

## Interaction checks run

Each file was loaded in headless Chrome and driven with CDP: rail switch,
section switch, card open and back, switch flip and persistence, select change,
save bar show and hide, tool tab switch, tool launcher. No runtime exceptions.
