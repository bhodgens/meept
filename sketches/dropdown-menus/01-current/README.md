# current (reconstruction) (V0)

**Question:** the baseline: what the real Flutter app renders today

## Design stance
what ships today: Material popup defaults — 4px radius, drop shadow, no border, colour-only selection, row heights drift 32/34/44/48, no filter, no footer

## What changes

- Reconstruction of the shipped Material popups: `color: palette.surfaceAlt`, 4px radius, drop shadow,
  no border, 16px text inset, 8px top/bottom padding.
- Row heights follow the real call sites: scope 34, row menu 32, origin and grouping 44, connection 48.
- Selected option is orange text only. `delete permanently` is a plain row. No filter, no footer hint.
- Settings pickers are an underlined DropdownButton, a different visual family from the pills.

## Trade-offs
- Strong at: familiar Material behaviour, zero code changes
- Weak at: looks bolted onto the terminal palette; selected state is colour-only; row heights drift

## How to drive it
- Column filters (scope, grouping, origin) pick options and filter the session list.
- Row `⋯` opens the row actions; `delete permanently` sits in the last position.
- Rail `tools` opens the tools list; rail `settings` shows the palette and background pickers.
- `?open=scope|grouping|origin|conn|row|palette|tools` opens a control on load.
- `?pane=settings` opens the settings pane on load.
