# parity and pins - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Docs and manifest edits only. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat.

## Meta

- **Parent:** ../master.md
- **Scope:** Parity manifest, footer hints, pinned tests whose contract moved,
  generated docs.
- **Dependencies:** 01..07
- **Estimated Context:** 14K
- **Budget:** wall 15m | tool calls 60 | thinking low - mechanical update
- **Budget exceptions:** `flutter test` (~5m) and `make docs-check` (~3m)
- **Concurrency Group:** E

## Goal

Keep the TUI/GUI parity manifest honest and update pins that assert the old
tools-menu and settings-panel shapes. No new features.

## Context

- `internal/tui/testdata/gui_inventory.json` - parity manifest; deviations
  carry dated justifications
- `ui/flutter_ui/lib/core/gui_section.dart` - `kSectionHints` footer hints
- `ui/flutter_ui/test/features/home/tools_menu_test.dart` - pins the old menu
- `ui/flutter_ui/test/features/settings/` - pins old settings rows
- `make docs-check` / `make docs-generate` - generated docs gates

## Verified Anchors

- `internal/tui/testdata/gui_inventory.json:2` - manifest comment (deviations
  require justification)
- `internal/tui/testdata/gui_inventory.json:63` - `plans:interaction-model`
  deviation example with dated note
- `ui/flutter_ui/test/features/home/tools_menu_test.dart:182-225` - pins the
  menu tool list and shared back control

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Updated manifest rows and updated pins; no code API changes.

### What This Leaf Consumes

- The surfaces landed in leaves 01..07.

## Tasks

| Task ID | Update | Verify command | PASS state |
|---------|--------|----------------|------------|
| T1 | Add a dated `tools:directory` deviation noting the GUI groups the 11 tools and has no settings entry (settings lives on the rail); note the return-to-origin behaviour | `python3 -c "import json;json.load(open('internal/tui/testdata/gui_inventory.json'))"` | JSON valid; deviation present with date |
| T2 | Update `tools_menu_test.dart` pins to the new directory contract; update settings tests that referenced removed rows (modifier key, old chip bar) with dated contract-delta comments | `cd ui/flutter_ui && flutter test test/features/home test/features/settings` | all pass |
| T3 | Run `make docs-generate` and `make docs-check`; commit regenerated docs if the gate names any | `make docs-check` | gate green |

Given the manifest, when parsed, then the new deviation row exists and every
prior deviation is unchanged. Given the full test command, then no test still
asserts the removed popup.

## Self-Verification Checklist

- [ ] Manifest JSON valid; dated justification added
- [ ] Old pins updated with dated delta comments, never silently deleted
- [ ] `make docs-check` green
- [ ] No lib/ changes

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** tests and `make docs-check`
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] No generated-doc content removed by accident
- [ ] Every changed test explains why the contract moved
- [ ] Manifest unchanged where the surface did not move
