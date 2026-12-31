# TUI gate - RED tests for rail sync, session column, paint, sidebar removal

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Tests only under internal/tui/: rail rows, session column, paint styles, sidebar/viz absence, sessions-view retirement
- **Dependencies:** none
- **Estimated Context:** 30K
- **Budget:** wall 25m | tool calls 90 | thinking tier full
- **Budget exceptions:** `go test ./internal/tui/ -run 'Rail|Column|Paint|Parity'` (~30s)
- **Concurrency Group:** G0

## Goal

Write failing Go tests that pin C4, C5, C6 and the R6/R7/R8 contracts. No implementation.

## Context

Gate parking: if a repo hook blocks committing RED Go test files, wrap new files and edited assertions with `//go:build tui_gate_pending` (directive before `package`); each implementation leaf lifts the tag in its sanctioned diff. `internal/tui` tests render via the headless app (`newHeadlessApp(t, 132, 43)`).

## Verified Anchors

- internal/tui/rail.go:36-50 railSections (today 7 rows incl. sessions)
- internal/tui/view_keys_test.go - pins the old 7-section list
- internal/tui/app_test.go:97, :906 old view list and 132x43 sizes
- internal/tui/layout_shell_test.go:28 TestTUILayoutColumns
- internal/tui/styles.go:226-250 RailActive/RailInactive/PanelHeader
- internal/tui/app.go:3643 renderHeader, :3710 HeaderBar render
- internal/tui/sidebar.go exists; internal/tui/viz/ package exists

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Go test files added:
- internal/tui/rail_test.go
- internal/tui/sessioncolumn_test.go
- internal/tui/shell_paint_test.go
- internal/tui/removed_surfaces_test.go
Edited:
- internal/tui/view_keys_test.go
```

### What This Leaf Consumes

master.md C4, C5, C6, C7

## Tasks

| T1 | Pin rail = 6 rows | Create: internal/tui/rail_test.go; Modify: internal/tui/view_keys_test.go | `go test ./internal/tui/ -run 'TestRailSections|TestTUIViewKeys'` | FAIL: today 7 rows with sessions | PASS | Given default config; When railSections; Then chat(sessions)/plans/tasks/agents/overwatch/queue and view_keys lists c l t e o q |
| T2 | Pin the session column | Create: internal/tui/sessioncolumn_test.go | `go test ./internal/tui/ -run TestSessionColumn` | FAIL: SessionColumnModel undefined | PASS | Given two sessions in two projects; When View(24, 20); Then header row `sessions` + count, group label, status dot, name, age; selected row has surfaceAlt bg |
| T3 | Pin the paint | Create: internal/tui/shell_paint_test.go | `go test ./internal/tui/ -run TestShellPaint` | FAIL: styles lack surfaces | PASS | Given default styles; When inspected; Then rail/column/panel fills are Current().Surface or Background per C4, HeaderLine bg = Surface, header render has no primary bg |
| T4 | Pin removed surfaces | Create: internal/tui/removed_surfaces_test.go | `go test ./internal/tui/ -run TestRemovedSurfaces` | FAIL now | PASS | Given package dir; When scanning sources; Then no `SidebarModel`, no `ViewSessions`, no `VizTickMsg`, no sidebar toggle binding |
| T5 | Full-shell goldens at three sizes | Create: internal/tui/golden_shell_test.go | `go test ./internal/tui/ -run TestGoldenShell` | FAIL: fixtures absent | PASS | Given 132x43, 96x30, 80x24; When rendered; Then golden files match (created by leaf 05 with -update-golden) |

## Self-Verification Checklist

- [ ] Every new test fails RED for a missing-symbol or wrong-value reason
- [ ] No implementation written
- [ ] Layout width assertions from TestTUILayoutColumns unchanged

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Gate tests assert the contract values, not implementation details
- [ ] Golden shell test uses the existing assertGolden harness

Output: APPROVED or specific gaps with file + line references.

