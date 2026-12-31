# Delete old sidebar and its TUI wiring

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** delete internal/tui/sidebar.go + tests; remove a.sidebar wiring, toggle key, viz tick from TUI; rename sidebarWidth to columnWidth
- **Dependencies:** 02-session-column
- **Estimated Context:** 25K
- **Budget:** wall 25m | tool calls 80 | thinking tier low
- **Budget exceptions:** `go build ./...` + `go test ./internal/tui/` (~60s)
- **Concurrency Group:** G3

## Goal

Delete `SidebarModel` and every TUI reference to it, plus the TUI's viz tick/palette calls and the sidebar toggle binding. `internal/tui/viz` stays (cmd/animation imports it).

## Context

The old sidebar is now dead: the column is rendered by SessionColumnModel. The repo has a deadcode gate, so every leftover reference must go. `internal/tui/palette.go:225` calls `viz.SetPalette` and `app.go:2517` handles `viz.VizTickMsg`; remove both TUI uses but keep the package.

## Verified Anchors

- internal/tui/sidebar.go (1758 lines) + sidebar_plan_test.go
- internal/tui/app.go:2517 VizTickMsg, :3128 keys.Sidebar case, :4079 help hint, field `sidebar` at :~150
- internal/tui/palette.go:225 viz.SetPalette
- internal/tui/config.go:144 Sidebar key default "y"; modal.go:219 palette row
- internal/tui/golden_breadth_test.go:66 sidebar golden
- internal/tui/testdata/golden/sidebar.txt
- cmd/animation/main.go imports internal/tui/viz (keep the package)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package internal/tui compiles with zero SidebarModel references; a.columnWidth field
```

### What This Leaf Consumes

02-session-column output

## Tasks

| T1 | Remove app.go wiring and delete sidebar.go | Modify: internal/tui/app.go, internal/tui/palette.go; Delete: internal/tui/sidebar.go | `go build ./internal/tui/` | PASS | Given package; When built; Then no sidebar refs |
| T2 | Remove config key, palette row, help hint | Modify: internal/tui/config.go, internal/tui/modal.go, internal/tui/app.go, config/client.json5 | `go test ./internal/tui/ -count=1` | PASS | Given defaults; When parsed; Then no sidebar key |
| T3 | Delete sidebar tests + golden, rename sidebarWidth to columnWidth | Delete: internal/tui/sidebar_plan_test.go, internal/tui/testdata/golden/sidebar.txt; Modify: internal/tui/golden_breadth_test.go, app.go | `go test ./internal/tui/ -count=1` | PASS | Given package; When tested; Then green |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `go test ./internal/tui/ -count=1` passes
- [ ] cmd/animation still builds
- [ ] `grep -rn SidebarModel internal/tui` returns nothing
- [ ] removed_surfaces gate test green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] No dangling golden entry
- [ ] No config key left in client.json5 template
- [ ] viz package retained

Output: APPROVED or specific gaps with file + line references.

