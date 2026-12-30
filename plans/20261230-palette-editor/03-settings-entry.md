# Settings entry for palette editor - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks. Make the committed gate tests pass; do NOT edit test
> files. Do NOT commit. Do NOT read a file back after writing it.

## Meta

- **Parent:** ../master.md
- **Scope:** Convert the settings palette row to a reactive rowBuilder and add the 'edit palette' button that opens the dialog and applies the saved variant.
- **Dependencies:** 02-palette-editor-dialog.md
- **Estimated Context:** 30K
- **Budget:** wall 15m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D
- **Audit references:** R1

## Goal

In `lib/features/settings/settings_client_sections.dart`, make
`rendering.ui_theme` a `rowBuilder` (dropdown from `paletteVariantNames`,
reactive to `paletteRevisionProvider`) and add a `palette-editor-open` button
row ('edit palette') that calls `showPaletteEditorDialog` and applies the
returned name. Web: button disabled with a desktop-only hint. Contract C4.

## Context

- Row spec at lib/features/settings/settings_client_sections.dart:120-137; the rowBuilder precedent (`_backgroundShowRow`) at 574-640; hub rowBuilder path at settings_hub.dart:945-985.
- The palette dropdown currently stores via client config `rendering.ui_theme` (sync branch `client_config_provider.dart` theme case).
- Dialog entry (landed by leaf 02): `showPaletteEditorDialog(context, baseVariantName:) -> Future<String?>`.

## Verified Anchors

- lib/features/settings/settings_client_sections.dart:110-137 - appearance palette row
- lib/features/settings/settings_client_sections.dart:574-640 - rowBuilder precedent
- lib/features/settings/settings_hub.dart:945-985 - rowBuilder wiring, SettingsRowScope binding
- lib/theme/palette_provider.dart - paletteRevisionProvider (leaf 01)
- lib/theme/app_palette.dart - paletteVariantNames

## Interface Contracts (From Parent)

- C4 settings entry (master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Replace the palette choice row with a rowBuilder (live options + dropdown + binding.apply) | Modify: lib/features/settings/settings_client_sections.dart | `flutter test --no-pub test/features/settings/settings_client_sections_test.dart test/features/settings/palette_editor_dialog_test.dart` | gate T4: key missing | dropdown lists all variants reactively, writes rendering.ui_theme | Given the appearance section; When rendered; Then the palette dropdown shows registry variants |
| T2 | Add the 'edit palette' button row key palette-editor-open | same file | same command | gate T4 | tapping opens 'palette-editor-dialog' | Given appearance; When edit palette is tapped; Then the dialog opens with base = current palette |
| T3 | Apply returned name: bump paletteRevisionProvider then clientConfig setValue('rendering.ui_theme', name) | same file | same command | n/a | shell switches to saved variant; dropdown shows it | Given dialog returns 'my-theme'; When saved; Then ui_theme writes and the shell palette is my-theme |

## Self-Verification Checklist

- [ ] Gate tests pass; no test file edited
- [ ] C4 exact (keys, labels, web disabled hint)
- [ ] Existing settings tests still pass (palette row lists 11 built-ins + user variants)
- [ ] `dart format`; analyze clean; lowercase strings

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched, 2. verify output tail, 3. deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests pass; dropdown stays registry-driven; button >=44 hit; web path disabled

Output: APPROVED or gaps.

## Notes

- The 'edit palette' row is display-only with a rowBuilder; it needs no client config key, give it a plain id key.
- On web (`kIsWeb`) render the button disabled and a hint 'palette editing is available in the desktop app'.
