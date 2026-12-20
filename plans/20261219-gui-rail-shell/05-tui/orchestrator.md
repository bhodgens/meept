# Branch 05 — TUI parity

## DISPATCH INSTRUCTION

Branch orchestrator for the TUI half of the rail shell. Read `../master.md`
first, then execute the Dispatch Protocol. Review children in-session as the main
model. Commit only after review passes.

Parent: `../master.md` (root)
Scope: the Go bubbletea TUI in `internal/tui`.
Dependencies: root gate validated, plus leaf 01-01 for the shared section model.
Estimated context: 55K.

**Budget:** 30 min wall (orchestrator waits) | 45 tool calls | thinking tier: full

## Goal

Make the TUI look and navigate like the new GUI: a numbered section rail, the
session column on the left, a context panel on the right, a three-zone status
line, and change cards with the same anatomy. Visual contract:
`sketches/gui-layouts/05-tui-rail-split.html` (three terminal sizes, interactive).

## Interface Contracts

Master GUI-C1 and GUI-C4 apply. TUI-specific:

### TUI-C1: Shell geometry in cells

| element | value | today |
|---|---|---|
| rail | 4 cells (configured key + glyph), hidden under 90 cols | none |
| session column | 25 (standard), `min(30%,35)` floor 25 (wide) | same formula, but on the RIGHT |
| context panel | 34 cells, hidden under 120 cols | none |

Column width, corrected 2026-12-19 by leaf 05-01's measurement: the column is
`25` for every width in `[90, 120)`, and only above 120 does the proportional
rule `max(min(width*30/100, 35), 25)` apply. The pre-correction text implied the
proportional rule held everywhere, which would give 28 cells at width 96 — the
gate asserts the literal 25, and implementation follows the gate.
| header | 1 line (existing optional header) | same |
| composer | fills the remaining middle width | same |
| status | 1 line, 3 zones | 1 line, flat run |

Layout modes map to existing constants: wide >= 120 cols (panel visible),
standard >= 90 (panel hidden, column visible), compact < 90 (`LayoutCompact`:
column and rail hidden).

**Side flip:** the session column moves from the right edge to the left edge, so
the two clients match. `app.go` currently joins `mainView` then `sidebarView`
(`lipgloss.JoinHorizontal` at `internal/tui/app.go:3476`); it becomes
`rail | column | main | panel`.

### TUI-C2: View parity and keys

```
c chat   s sessions   l plans   t tasks   e agents   o overwatch   q queue
```

Owner remap (answer 1): `projects` moves to `p`, `overwatch` takes `o`. `p` was
`view_plans`, so plans moves to `l` (free; reads as "plan").

| action | old | new | note |
|---|---|---|---|
| view_chat | c | c | unchanged |
| view_sessions | s | s | unchanged |
| view_plans | p | **l** | vacated by projects |
| view_tasks | t | t | unchanged |
| view_agents | e | e | unchanged |
| view_overwatch | none | **o** | new |
| view_queue | q | q | unchanged |
| projects | o | **p** | owner remap |
| view_memory / activity / kanban | m / a / b | same | palette only |
| sidebar / new / rename / memory_review | y / n / r / v | same | unchanged |

Collision rule the leaf must assert: the seven rail actions hold seven distinct
letters, none of which equals `m`, `a`, `b`, `y`, `n`, `r` or `v`. The sessions
view's `o` origin filter keeps working because `o` resolves on the palette path
before the sessions view sees it (`internal/tui/config.go:211-218`).

`ViewOverwatch` is added to the `ViewType` enum after `ViewAgents`
(`internal/tui/app.go:46-60`).

Memory, search, activity and kanban keep their palette letters (`m`, `/`, `a`,
`b`) and get no rail slot. Nothing is renumbered; the correction that killed the
earlier "1-7" proposal is recorded in master Open Questions.

### TUI-C3: Change cards

`ctrl+d` opens the changes surface with the GUI-C4 anatomy rendered in cells:
kind tag and age on one row, the question, a `why:` line with a left rule, the
recommendation when present, then option rows `A` and `B`. Resolve uses the same
path the existing pending-changes modal uses.

## Child Index

| # | document | kind | depends on |
|---|---|---|---|
| 00T | `00T-tui-gate.md` | leaf (gate, Go) | 00T root gate |
| 01 | `01-tui-shell-layout.md` | leaf | 00T |
| 02 | `02-tui-overwatch-view.md` | leaf | 01 |
| 03 | `03-tui-change-cards.md` | leaf | 02 |

The three implementation leaves are SEQUENTIAL, not parallel: all three edit
`internal/tui/app.go` (layout math, key map, panel wiring). Declaring them
file-disjoint would be a lie that costs a stopped child.

## Dispatch Protocol

1. Wave 7: `00T-tui-gate.md`. Go tests only, RED by design.
2. Wave 8: `01-tui-shell-layout.md`.
3. Wave 9: `02-tui-overwatch-view.md`.
4. Wave 10: `03-tui-change-cards.md`.
5. Review each in-session: run the golden tests, read the layout math, and check
   the three terminal sizes by rendering with a fixed `tea.WindowSizeMsg`.
6. Commit after review with exact paths. Update both tracking tables.

**Do NOT commit for implementers.** Do NOT run `git add` for them.

## Review Checklist

- [ ] Portrait of the layout matches the mockup at 132x43, 96x30 and 80x24.
- [ ] Column is on the LEFT; panel on the RIGHT.
- [ ] Rail shows each section's configured key and marks the active row.
- [ ] Panel hidden under 120 cols; rail and column hidden under 90.
- [ ] `ViewOverwatch` renders mission rows, not a stub.
- [ ] `ctrl+d` shows cards with question + why + options.
- [ ] Status line has three zones and truncates the middle, never the chips.
- [ ] No blue: every colour comes from the palette roles, and `info` is not used.
- [ ] Golden tests updated in the same commits.

## Coding Conventions

Repo Go rules from `AGENTS.md`: `gofmt`, no ignored errors, table tests via
`internal/tui/tableutil` for tabular views, lowercase UI text, keys documented in
the `?` help modal.

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 00T tui gate | PENDING | — | — |
| 01 shell layout | PENDING | — | — |
| 02 overwatch view | PENDING | — | — |
| 03 change cards | PENDING | — | — |

## Execution Budgets

| leaf | wall (p50) | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 00T | 25 min | 90 | full | `go test ./internal/tui/...` ~40 s |
| 01 | 30 min | 120 | full | goldens regenerate ~20 s |
| 02 | 25 min | 90 | full | — |
| 03 | 25 min | 90 | full | — |

Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `go build ./...`
2. `go test ./internal/tui/... -count=1`
3. Golden refresh: `go test ./internal/tui -run TestGolden -update` then a clean
   run to confirm stability.
4. Manual at 132x43, 96x30, 80x24: all 7 sections reachable by key, panel
   toggle by `ctrl+\`, changes by `ctrl+d`, palette by `ctrl+x`.
5. Parity check against the GUI: same section order, same status fields, same
   change-card fields.

## Test Gate

Gate owned by this branch: `00T-tui-gate.md` (Go). The root gate stays Dart-only.

| feature | gate test | status |
|---|---|---|
| layout math at 3 sizes | `TestTUILayoutColumns` | PENDING |
| key map from config | `TestTUIViewKeys` | PENDING |
| overwatch view | `TestViewOverwatchRenders` | PENDING |
| change card anatomy | `TestTUIChangeCard` | PENDING |
| status zones | `TestTUIStatusZones` | PENDING |

## Open Questions

- Q-TUI1 (resolved by measurement): there is no renumbering, because the TUI
  binds letters from config. The only new binding is `w` for overwatch.
- Q-TUI2: whether the GUI rail should ALSO show digits (cmd+1..7). That is a GUI
  question, not a TUI one; the TUI shows letters because that is what it binds.
- Q-TUI3 (deferred, tracked): the duplication this branch lives with is filed as
  GitHub issue #277 "refactor(config): one global keybinding table in its own
  file, read by TUI and GUI". This branch edits the current two-table arrangement
  and records the duplication in its leaf reports; #277 removes it.
