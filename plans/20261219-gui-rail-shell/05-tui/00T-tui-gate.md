# 00T-TUI — Go test gate for the TUI shell

## DISPATCH INSTRUCTION

Implementer: write Go tests ONLY for the TUI shell contract. No implementation.
Every test must fail RED for a missing-symbol or wrong-value reason. Do NOT
commit. Do NOT run `git add`.

Parent: `orchestrator.md` (branch 05)
Scope: new and edited tests under `internal/tui/`.
Dependencies: root test gate validated.
Estimated context: 45K.

## Goal

Pin the TUI shell contract as failing Go tests before any layout code changes.

## Meta

- Parent: `orchestrator.md` (branch 05)
- Scope: `internal/tui/` tests only.
- Dependencies: root gate validated.
- Estimated context: 45K.

**Budget:** 25 min wall | 90 tool calls | thinking tier: full | gate exception:
`go test ./internal/tui/...` ~40 s.

## Tasks

### 1. Layout math

File: `internal/tui/layout_shell_test.go`

- `TestTUILayoutColumns` drives the layout with `tea.WindowSizeMsg` at three
  sizes and asserts the four column widths:
  - 132x43 wide: rail 4, column 25 (or the `min(30%,35)` rule value), panel 34,
    main = width - those.
  - 96x30 standard: rail 4, column >= 25, panel 0.
  - 80x24 compact: rail 0, column 0, panel 0, main = width.
- `TestTUIStatusZones`: the status line contains a left zone (state), a middle
  hint zone, and a right chip zone; assert the chip text survives at 80 cols
  (the hint truncates first).

### 2. Key map

File: `internal/tui/view_keys_test.go`

- `TestTUIViewKeys`: the keys read from `clientConfig.Keybindings.CommandPalette`
  select exactly `[chat, sessions, plans, tasks, agents, overwatch, queue]`.
  With DEFAULT config that is `c s l t e o q`.
- `TestTUIKeyRemap`: `projects` is bound to `p` and `view_plans` to `l`, asserted
  literally, so a later edit cannot silently undo the swap.
- `TestTUIKeyCollisions`: the seven rail actions hold seven distinct letters and
  none collides with `m`, `a`, `b`, `y`, `n`, `r`, `v`.
- A CUSTOM keybinding set must still render correctly, which proves the rail is
  config-driven rather than hard-coded.
- `TestTUIUnboundViews`: memory, search, activity and kanban are reachable from
  the palette and have no rail slot.
- `TestTUIHelpListsAllKeys`: the help modal lists all seven section keys, read
  from config rather than hard-coded.

### 3. Overwatch view

File: `internal/tui/overwatch_view_test.go`

- `TestViewOverwatchRenders`: with a stub RPC returning two missions, the view
  renders two mission rows and the header names the project.
- `TestViewOverwatchEmpty`: with an empty mission set, renders an empty state,
  not a blank panel.

### 4. Change cards

File: `internal/tui/change_card_test.go`

- `TestTUIChangeCard`: a change record renders kind tag, question, `why:` line,
  and option rows `A` and `B`.
- `TestTUIChangeCardResolve`: selecting `A` calls the resolve seam exactly once.
- `TestTUIChangeCardEmpty`: zero changes renders `nothing pending.`

### 5. Golden refresh

File: `internal/tui/golden_views_test.go` (edit)

Update the `status_bar` golden fixture path list so the new zone layout is
covered. Do not change existing golden VALUES in this leaf; regeneration happens
in leaf 01 after the layout lands.

## Interface Contract

Pins contract names from `orchestrator.md`: `TestTUILayoutColumns`,
`TestTUIViewKeys`, `TestViewOverwatchRenders`, `TestTUIChangeCard`,
`TestTUIStatusZones`. No production symbols.

## Self-Verification Checklist

- [ ] `go build ./...` clean (tests compile, production untouched).
- [ ] `go test ./internal/tui/ -run 'TestTUI|TestViewOverwatch' -count=1` shows
      every new test RED with the missing symbol named in the report.
- [ ] Existing suites still pass.
- [ ] `gofmt -l internal/tui` empty.

## Review Checklist

- [ ] Every assertion uses a literal from TUI-C1/C2/C3, not a recomputation.
- [ ] No test depends on private field names the leaves may rename.
- [ ] RED reasons recorded per test.

## Do NOT commit
