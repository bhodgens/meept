# Dialog and settings gate tests - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this TEST-GATE
> leaf. Write tests ONLY; no product code. The new dialog file does not exist
> yet, so this test file fails at LOAD (undefined import / symbol) - valid Dart
> RED per plan-tree-execution-notes rule 46. Do NOT run git add/commit. Report
> files touched and RED lines.

## Meta

- **Parent:** ../master.md
- **Scope:** Widget tests pinning the dialog keys, role rows, preview click-to-role selection, absence of export/how-to UI, and the settings entry.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** R1, R3, R4, F4, F5, F6

## Goal

Pin contracts C2, C3, C4 as failing widget tests before implementation.

## Context

- Dialog entry: `showPaletteEditorDialog(context, baseVariantName:)` in lib/features/settings/palette_editor_dialog.dart (C2).
- Settings palette row: lib/features/settings/settings_client_sections.dart:120-137, tests in test/features/settings/settings_client_sections_test.dart.
- Dialog precedent: lib/features/settings/background_picker.dart:49-73.

## Verified Anchors

- lib/features/settings/settings_client_sections.dart:110-137 - appearance palette row
- lib/features/settings/settings_hub.dart:945-985 - rowBuilder path and keys
- sketches/theme-configurator/index.html - layout cues only

## Interface Contracts (From Parent)

- C2 dialog entry + keys; C3 preview element -> roles map; C4 settings entry (master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Dialog opens directly and shows 19 role rows, name field, save/cancel, no export/how-to | Create: test/features/settings/palette_editor_dialog_test.dart | `flutter test --no-pub test/features/settings/palette_editor_dialog_test.dart` | file/symbol missing | keys present; 19 `palette-role-*` rows; no text 'export' or 'how to' | Given a pumped MaterialApp; When showPaletteEditorDialog(baseVariantName: 'meept') is opened; Then the dialog renders 19 roles and no export or how-to widget |
| T2 | Preview click selects mapped role row | same file | same command | symbol missing | 'palette-role-selected' wraps the row for 'surface' after tapping 'palette-preview-bubble' | Given the open dialog; When the bubble element is tapped; Then the surface role row is selected |
| T3 | Invalid hex disables save; valid edits enable it | same file | same command | symbol missing | save enabled state flips | Given hex field 'palette-role-hex-primary' set to 'zz'; Then save is disabled |
| T4 | Settings entry: palette row has dropdown and 'edit palette' button that opens the dialog | same file (pump the settings section/hub as settings_client_sections_test.dart does) | same command | key 'palette-editor-open' missing | tapping it opens 'palette-editor-dialog' | Given settings appearance; When edit palette is tapped; Then the dialog opens |

## Self-Verification Checklist

- [ ] Tasks implemented and RED lines recorded
- [ ] No product code changed
- [ ] `dart format` applied; analyze clean on the file

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched, 2. RED output, 3. Deviations

## Review Checklist (For Review Agent)

- [ ] Assertions match C2-C4; RED at load; no product code touched

Output: APPROVED or gaps.

## Notes

- For the settings test reuse the pump pattern from test/features/settings/settings_client_sections_test.dart (StubDaemon + ProviderScope overrides). If the full hub is heavy, pump the palette topic section widget directly.
- Save-persistence test with a temp dir can live in the impl leaf test; the gate only pins the UI contract above.
