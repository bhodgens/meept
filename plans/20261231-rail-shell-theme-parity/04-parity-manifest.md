# Parity manifest - sections, shell regions, column contents

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** `../master.md`
- **Scope:** `internal/tui/testdata/gui_inventory.json` (three new keys), `internal/tui/parity_test.go` (Go reader), new Dart reader test `ui/flutter_ui/test/features/home/parity_manifest_sections_test.dart`
- **Dependencies:** branch 02 leaf `01-rail-and-session-keys` (the TUI rail must already be the 6-row list)
- **Estimated Context:** 25K
- **Budget:** wall 25m | tool calls 80 | thinking tier full
- **Budget exceptions:** `go test ./internal/tui/ -run TestParity` (~30s) + one flutter test (~90s)
- **Concurrency Group:** G1

## Goal

Make the shared TUI/GUI manifest cover the things that drifted: the rail
section list (order, label, key, tui flag), the shell regions and the column
contents. A Go test reads it for the TUI; a Dart test reads it for the GUI.

## Context

The manifest already covers palette rows, shortcuts and status elements
(`internal/tui/testdata/gui_inventory.json`), and `internal/tui/parity_test.go`
compares the TUI against it. Its header comment says the manifest is
hand-maintained because the GUI has no Go test runner; the Flutter suite can
read the same file (`ui/flutter_ui/test/features/home/tools_directory_test.dart`
walks up to the repo root the same way). Section drift shipped because the
manifest had no section list.

## Verified Anchors

- internal/tui/testdata/gui_inventory.json - keys: palette_commands, shortcuts, status_elements, deviations, gui_surfaces
- internal/tui/parity_test.go:13-22 - manifest contract comment
- internal/tui/rail.go:36-50 - railSections (after branch 02 leaf 01: 6 rows)
- ui/flutter_ui/lib/core/gui_section.dart:24-38 GuiSection, :52-71 kSectionLabels and kSectionKeys
- ui/flutter_ui/test/features/home/tools_directory_test.dart:72 - repo-root walk to the manifest
- master.md C5, C7

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
manifest keys:
"sections": [{"id","label","key","tui"} x7]
"shell_regions": ["rail","column","main","panel"]
"column_contents": ["header","group","dot","name","age"]
```

### What This Leaf Consumes

- master.md C5 (section order: chat labelled `sessions` key `c`; plans `l`;
  tasks `t`; agents `e`; overwatch `o`; queue `q`; automations `a`, tui false)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add `sections`, `shell_regions`, `column_contents` to the manifest and a deviation entry for `automations` | Modify: internal/tui/testdata/gui_inventory.json | `python3 -c "import json;json.load(open('internal/tui/testdata/gui_inventory.json'))"` | invalid json if malformed | PASS | Given manifest; When parsed; Then 7 sections, 4 regions, 5 column parts |
| T2 | Go reader test | Modify: internal/tui/parity_test.go | `go test ./internal/tui/ -run TestParity` | FAIL before the manifest has sections | PASS | Given railSections(default); When compared; Then equals manifest sections with tui true, in order, same keys and labels |
| T3 | Dart reader test | Create: ui/flutter_ui/test/features/home/parity_manifest_sections_test.dart | `cd ui/flutter_ui && flutter test test/features/home/parity_manifest_sections_test.dart` | FAIL before the Dart test exists | PASS | Given manifest; When compared; Then GuiSection.values order, kSectionLabels and kSectionKeys match the manifest rows |

## Self-Verification Checklist

- [ ] JSON valid; existing keys untouched (palette_commands, shortcuts, status_elements, deviations, gui_surfaces)
- [ ] Go parity test passes and would fail if a rail row is dropped or renamed
- [ ] Dart test passes and would fail if GuiSection changes
- [ ] Deviation entry explains why `automations` is GUI-only (no TUI view)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Manifest keys match master C7 exactly
- [ ] Both readers compare order, id, label and key
- [ ] `automations` carries `tui:false` with a deviation entry
- [ ] No production code changed
