# Rail sections sync - sessions section retired, s unbound

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** internal/tui/rail.go, config.go, modal.go, view_restore.go, view_keys_test.go, rail_test.go
- **Dependencies:** 00T-tui-gate
- **Estimated Context:** 25K
- **Budget:** wall 25m | tool calls 90 | thinking tier full
- **Budget exceptions:** `go test ./internal/tui/` (~40s)
- **Concurrency Group:** G1

## Goal

Make the TUI rail match gui_section.dart: six rows (chat labelled sessions, plans, tasks, agents, overwatch, queue), `view_sessions` unbound by default, palette row removed, view_restore entry removed.

## Context

Source of truth: `ui/flutter_ui/lib/core/gui_section.dart` (`GuiSection`, `kSectionLabels`, `kSectionKeys`). The GUI retired the separate sessions section; the TUI still lists it and binds `s`.

## Verified Anchors

- internal/tui/rail.go:36-50 railSections
- internal/tui/config.go:137-143 CommandPaletteKeys; :218-224 defaults
- internal/tui/modal.go:209 palette row using keys.ViewSessions
- internal/tui/view_restore.go:38 ViewSessions map entry
- ui/flutter_ui/lib/core/gui_section.dart:24-71
- config/client.json5:38-46 command palette key defaults (mirror)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
railSections(cfg) returns 6 rows; CommandPaletteKeys.ViewSessions default ""
```

### What This Leaf Consumes

master.md C5; gate tests

## Tasks

| T1 | Drop the sessions rail row; chat row label `sessions` | Modify: internal/tui/rail.go | `go test ./internal/tui/ -run 'TestRailSections|TestTUIViewKeys'` | PASS | Given defaults; When railSections; Then 6 rows |
| T2 | Remove the ViewSessions field from CommandPaletteKeys (config.go:138 and :219), its palette row (modal.go:209), its view_restore entry (view_restore.go:38), and its key in config/client.json5:42 | Modify: internal/tui/config.go, internal/tui/modal.go, internal/tui/view_restore.go, config/client.json5 | `go test ./internal/tui/` | PASS | Given default config; When keys listed; Then s is not bound |
| T3 | Update pins | Modify: internal/tui/view_keys_test.go, internal/tui/rail_test.go, internal/tui/app_test.go:97 | `go test ./internal/tui/ -count=1` | PASS | Given package; When tested; Then green |

## Self-Verification Checklist

- [ ] `go test ./internal/tui/ -count=1` passes
- [ ] Lift `tui_gate_pending` from the rail/view_keys tests
- [ ] No literal key letters added to rail.go (keys read from config)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] 6 rows in GUI order without automations
- [ ] s unbound in defaults and config mirror
- [ ] No other key changed

Output: APPROVED or specific gaps with file + line references.

