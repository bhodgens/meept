# inline controls, no overlays (V3)

**Question:** can the popups go away entirely for small choice sets?

## Design stance
choices with ≤6 options become chip rows or segmented controls; row actions expand in place; palette becomes a swatch grid; tools open a directory pane; zero popups

## What changes

- Scope, grouping and origin (5, 3, 6 options) become inline controls in the filter strip: segmented for 3 options, a wrapping chip row for 4-6.
- Row `⋯` expands a row-action strip under the row; the destructive action is pushed to the right edge.
- Palette picker becomes a 3-column swatch grid inside the settings row; background becomes a radio list.
- Rail `tools` opens a tools directory pane instead of a menu. Connection chip becomes inline details/disconnect links.

## Trade-offs
- Strong at: no overlays, current value always visible, nothing to discover behind a click
- Weak at: filter strip gets busy; the 6-option origin row wraps; row action strips push the list down

## How to drive it
- Column filters (scope, grouping, origin) pick options and filter the session list.
- Row `⋯` opens the row actions; `delete permanently` sits in the last position.
- Rail `tools` opens the tools list; rail `settings` shows the palette and background pickers.
- `?open=scope|grouping|origin|conn|row|palette|tools` opens a control on load.
- `?pane=settings` opens the settings pane on load.
