# Session column - session list replaces the sidebar slot

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** new internal/tui/sessioncolumn.go; app.go column wiring; models/sessions.go accessor; tests
- **Dependencies:** 01-rail-and-session-keys
- **Estimated Context:** 35K
- **Budget:** wall 30m | tool calls 110 | thinking tier full
- **Budget exceptions:** `go test ./internal/tui/` (~40s)
- **Concurrency Group:** G2

## Goal

Build the session column (C6) and render it in the shell's column region in place of `a.sidebar.View()`, fed by the sessions model data.

## Context

Sessions model (`internal/tui/models/sessions.go`) owns the fetched list in unexported fields and has no getter. Add a minimal accessor, keep the model initialised at startup, and render the 05 sketch column: header `sessions` + count, group label per project, status dot, name, age, selected highlight.

## Verified Anchors

- internal/tui/app.go:3545-3547 column render (`a.sidebar.View()`)
- internal/tui/app.go:1053-1067 SetSize wiring (`a.sidebar.SetSize`)
- internal/tui/models/sessions.go:56-100 struct; :478 Update; no exported row getter
- internal/tui/sidebar.go:1071-1190 old View (reference for row data only)
- internal/tui/format_duration.go, internal/tui/status.go - existing age formatting helpers

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
SessionColumnModel:
  View(width, height int) string
  Update(tea.Msg) tea.Cmd
  HandleClick(x, y int) tea.Cmd
models.SessionsModel.Rows() []types.Session
```

### What This Leaf Consumes

master.md C6; models.SessionsModel

## Tasks

| T1 | Add the row accessor | Modify: internal/tui/models/sessions.go | `go test ./internal/tui/models/ -run TestSessions` | PASS | Given loaded sessions; When Rows(); Then same order as the view |
| T2 | Create the column model | Create: internal/tui/sessioncolumn.go | `go test ./internal/tui/ -run TestSessionColumn` | PASS | Given 2 projects, 3 sessions; When View(24,20); Then header count 3, group labels, dots, names, ages |
| T3 | Wire the column into the shell | Modify: internal/tui/app.go | `go test ./internal/tui/ -run 'TestTUILayoutColumns|TestShell'` | PASS | Given 132x43; When View; Then column region width unchanged (35) and shows the session list |
| T4 | Click selects a session in the column | Modify: internal/tui/sessioncolumn.go, internal/tui/app.go | `go test ./internal/tui/ -run TestSessionColumn` | PASS | Given click on row 2; When HandleClick; Then selected row is row 2 |

## Self-Verification Checklist

- [ ] Column renders at 25-35 cells without clipping the age
- [ ] No sidebar dependency in the new file
- [ ] Sessions model initialised at startup so the column is never empty after connect
- [ ] Gate tests green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Column matches C6 element list
- [ ] Widths unchanged
- [ ] No literal hex in sessioncolumn.go

Output: APPROVED or specific gaps with file + line references.

