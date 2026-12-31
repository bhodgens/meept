# Branch 02 - TUI rail shell parity

## Meta

- Parent: `../master.md`
- Kind: code branch (Go bubbletea TUI only)
- Goal: the TUI matches `sketches/gui-layouts/05-tui-rail-split.html` and the
  GUI section model. The old sidebar and its viz are deleted; the session
  column shows the session list; the shell carries surface fills, a divider
  rule and a surface-coloured header line.
- Dependencies: branch 01 (palette C values in tokens.json5).
- All leaves touch `internal/tui/app.go`; they run in ONE serial chain.

## Interface Contracts

C3, C4, C5, C6 from `../master.md`.

### What This Branch Exposes

- `internal/tui/sessioncolumn.go`: `SessionColumnModel` with
  `Update(tea.Msg) tea.Cmd`, `View(width, height int) string`,
  `HandleClick(x, y int) tea.Cmd`
- rail rows: 6 rows, `railSections(cfg)` returns chat(`sessions`, c), plans(l),
  tasks(t), agents(e), overwatch(o), queue(q)

### What This Branch Consumes

- palette C via `internal/tui/palette.go` (`Current()` roles: Surface,
  SurfaceAlt, Border, TextMuted, Primary, Background, Success, Warning, Error)
- `theme.DeriveTier("dim", ...)` for the dim tier (branch 01)

## Child Index

| Child | Type | Scope | Deps | Group | Context |
|---|---|---|---|---|---|
| `00T-tui-gate.md` | gate | RED tests: rail rows, column contents, paint styles, sidebar absence, sessions-view retirement | none | G0 | 30K |
| `01-rail-and-session-keys.md` | leaf | rail.go, config.go, modal.go, view_restore.go, key tests | 00T | G1 | 25K |
| `02-session-column.md` | leaf | new sessioncolumn.go + app.go column wiring | 01 | G2 | 35K |
| `03-delete-sidebar-viz.md` | leaf | delete sidebar.go, viz/, toggle, refs, tests | 02 | G3 | 25K |
| `04-retire-sessions-view.md` | leaf | delete full-screen sessions view + model render + tests | 03 | G4 | 25K |
| `05-shell-paint-header.md` | leaf | styles.go surfaces, header line, panel rule, goldens | 04 | G5 | 35K |

Serial chain G1..G5 because every leaf edits `internal/tui/app.go`. The
orchestrator reviews each leaf before dispatching the next.

## Dispatch Protocol

Run 00T first. Validate its tests against the matrix; commit parked RED under
`tui_gate_pending` if a hook blocks. Then dispatch each leaf alone (serial),
review in-session, commit, update this table.

Every brief: work only in the worktree; do NOT commit/add; report files,
verify output, deviations, `Discovered issues`. The full-shell golden at
132x43/96x30/80x24 is created by leaf 05 (it regenerates goldens with
`-update-golden` and then reads the new files to confirm the picture).

## Coding Conventions

- Go only; gofmt; comments lowercase for UI text.
- No literal hex in `internal/tui`: use `Current()` roles and
  `a.styles`. Backgrounds come from `Current().Surface` / `Current().Background`.
- Keyboard handling stays in `app.go` switches; no new key literals that bypass
  `clientConfig.Keybindings`.

## Test Gate

| Feature | Unit test | e2e | Status |
|---|---|---|---|
| R4 rail = GUI sections | `view_keys_test.go` (6 rows, c l t e o q), `rail_test.go` (`s` unbound, sessions row absent) | headless app | PENDING |
| R5 session column | `sessioncolumn_test.go` (header, group, dot, name, age, select) | headless app | PENDING |
| R6 sidebar deleted | `grep -c SidebarModel internal/tui` == 0 | `go build ./...` | PENDING |
| R7 paint | `styles_test.go` (rail/panel background = Surface, header = Surface not Primary, rule = Border) | golden re-render | PENDING |
| R8 sessions view retired | `view_keys_test.go` + `go build ./...` | `go test ./internal/tui/` | PENDING |

## Completion Tracking Table

| Child | Status | Commit | Notes |
|---|---|---|---|
| 00T-tui-gate | COMPLETE | 4aa20750f | |
| 01-rail-and-session-keys | COMPLETE | 74a9415d6 | |
| 02-session-column | COMPLETE | 74a9415d6 | |
| 03-delete-sidebar-viz | COMPLETE | 74a9415d6 | |
| 04-retire-sessions-view | COMPLETE | 74a9415d6 | |
| 05-shell-paint-header | COMPLETE | 74a9415d6 | |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 00T-tui-gate | 25m | 90 | full | `go test ./internal/tui/ -run ...` (~30s) |
| 01-rail-and-session-keys | 25m | 90 | full | `go test ./internal/tui/` (~40s) |
| 02-session-column | 30m | 110 | full | `go test ./internal/tui/` (~40s) |
| 03-delete-sidebar-viz | 25m | 80 | low | `go build ./...` + `go test ./internal/tui/` (~60s) |
| 04-retire-sessions-view | 25m | 90 | full | `go test ./internal/tui/` (~40s) |
| 05-shell-paint-header | 30m | 110 | full | golden regen (~30s) |

Stall policy: no-progress watchdog; steer at 1.5x declared wall. The serial
chain means each leaf must return; do not run two TUI leaves at once.

## Integration Test Plan

1. `go build ./...`
2. `go test ./internal/tui/ -count=1`
3. Render 132x43, 96x30, 80x24: rail 6 rows; column header `sessions` + count;
   rows with group/dot/name/age; no rounded box; no orange banner; header row
   surface-coloured; panel left rule; no braille block.
4. `grep -rn "SidebarModel\|viz\." internal/tui --include=*.go` returns only
   comments (zero code references).

## Review Checklist

- [ ] rail rows equal C5; `s` unbound in defaults and in a config override test
- [ ] column shows session list from `models.SessionsModel` data, not the old sidebar
- [ ] sidebar.go and internal/tui/viz/ deleted; toggle key removed
- [ ] header style background is Surface, not Primary; no orange banner
- [ ] goldens at three sizes regenerated and reviewed
- [ ] no gate weakened; no literal hex
