# Retire the TUI full-screen sessions view

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** remove ViewSessions view arm, its key handling and Ctrl+S navigation, the full-screen sessions render, and its tests/golden
- **Dependencies:** 03-delete-sidebar-viz
- **Estimated Context:** 25K
- **Budget:** wall 25m | tool calls 90 | thinking tier full
- **Budget exceptions:** `go test ./internal/tui/` (~40s)
- **Concurrency Group:** G4

## Goal

With the rail row, key and palette row gone, the full-screen sessions view is unreachable. Delete the view: the `ViewSessions` case, its key dispatch, Ctrl+S navigation (falls back to steer toggle only), the SessionsModel `View()` render path and its golden, keeping the model data for the column.

## Context

Keep `models.SessionsModel` alive as the column's data source (Update still runs). Remove only its full-screen `View()` table render and the app's view switching to it.

## Verified Anchors

- internal/tui/app.go:48 ViewSessions const; :3009 switch case; :3090 keys.ViewSessions; :1250, :1724 setView(ViewSessions)
- internal/tui/models/sessions.go:872 View(); sessions_tree.go; sessions_test.go
- internal/tui/testdata/golden/sessions_view.txt
- internal/tui/render_tabs_testhelper_test.go:19 tab list
- internal/tui/removed_surfaces_test.go (gate)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package internal/tui has no ViewSessions identifier
```

### What This Leaf Consumes

03-delete-sidebar-viz output; models.SessionsModel

## Tasks

| T1 | Remove the view and its wiring | Modify: internal/tui/app.go, internal/tui/view_restore.go | `go test ./internal/tui/ -run TestRemovedSurfaces` | PASS | Given sources; When scanned; Then no ViewSessions |
| T2 | Remove the sessions View() render + its tests + golden | Modify: internal/tui/models/sessions.go; Delete: internal/tui/testdata/golden/sessions_view.txt; Modify: internal/tui/golden_views_test.go, render_tabs_testhelper_test.go | `go test ./internal/tui/... -count=1` | PASS | Given packages; When tested; Then green |
| T3 | Ctrl+S keeps steer toggle only | Modify: internal/tui/app.go:1237-1256 | `go test ./internal/tui/ -run TestSteer` | PASS | Given agent active; When ctrl+s; Then steer toggles |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `go test ./internal/tui/... -count=1` passes
- [ ] Column still receives session rows
- [ ] No sessions_view golden left

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] SessionsModel still used by the column
- [ ] Ctrl+S behaviour documented in the test
- [ ] No dead code left (deadcode gate)

Output: APPROVED or specific gaps with file + line references.

