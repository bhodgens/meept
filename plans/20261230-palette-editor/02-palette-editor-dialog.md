# Palette editor dialog - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks. Make the committed gate tests pass; do NOT edit test
> files. Do NOT commit. Do NOT read a file back after writing it.

## Meta

- **Parent:** ../master.md
- **Scope:** Build the palette editor modal: 19 role rows with hex + colour picker, clickable shell preview mapped to roles, Save writing the variant via C1.
- **Dependencies:** 01-theme-save-runtime.md
- **Estimated Context:** 60K
- **Budget:** wall 30m | tool calls 140 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C
- **Audit references:** R1, R2, R3, R4

## Goal

Create `lib/features/settings/palette_editor_dialog.dart` exposing
`showPaletteEditorDialog` (contract C2) with a local, live preview (contract
C3) and a Save that calls `saveUserThemeVariant` and returns the variant name.
No export textarea, no download, no how-to panel.

## Context

- Layout cues: `sketches/theme-configurator/index.html` (19 role rows left, shell preview right; it also has export/how-to panels - OMIT those).
- Dialog precedent: `lib/features/settings/background_picker.dart:49-73` (showDialog + stateful private widget).
- Colours: use `lib/theme/contrast.dart` (`contrastRatio`, `contrastViolations`) for the per-role badge; raw hex strings only inside this dialog state and the theme layer.
- HAZARD: never change the active theme (themeNameProvider / clientConfig) from inside the dialog; `palette_app.dart` pops PopupRoutes and re-keys MaterialApp on theme-name change. Preview uses a local `AppPalette`-shaped colour map.

## Verified Anchors

- lib/theme/user_tokens.dart - C1 API saved earlier (saveUserThemeVariant, kPaletteRoles, PaletteSaveStatus)
- lib/theme/app_palette.dart:60-113 - fromTokens/palettes/forName for seeding
- lib/theme/contrast.dart:44-97 - relativeLuminance, contrastRatio, contrastViolations
- lib/features/settings/background_picker.dart:49-73 - dialog pattern

## Interface Contracts (From Parent)

- C2 dialog entry point + required widget keys (master.md).
- C3 preview element -> roles map (master.md; every role used at least once).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Dialog scaffold + state: name, 19 role values seeded from base, selected role, dirty | Create: lib/features/settings/palette_editor_dialog.dart | `flutter test --no-pub test/features/settings/palette_editor_dialog_test.dart` | symbol missing | gate T1 passes | Per C2 |
| T2 | Role rows: swatch button, hex field, picker popup (hue/sat/val sliders), validation disables save | same file (or palette_picker.dart) | same command | gate T3 | invalid hex disables save | Per C2 |
| T3 | Shell preview built from local colours with palette-preview-<id> keys; tap selects first mapped role and scrolls the row into view | same file (or palette_preview.dart) | same command | gate T2 | selected row wrapped in 'palette-role-selected' | Per C3 |
| T4 | Save button: calls saveUserThemeVariant(name, roles); on saved -> Navigator.pop(context, name); on unsupportedWeb show notice and keep open (web: notice visible, save disabled at build) | same file | same command + a temp-dir save test | n/a | file written, name returned | Given valid edits and a temp dir override in tests; When save is tapped; Then variant saved and name returned |

## Self-Verification Checklist

- [ ] Gate tests pass; no test file edited
- [ ] C2 keys exact; C3 every role covered, click selects first role
- [ ] No export/how-to widgets; no active-theme change while open
- [ ] `dart format`; analyze clean; no new packages; strings lowercase

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched, 2. verify output tail, 3. deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests pass; dialog usable at 1280x800 without overflow; role rows scroll
- [ ] Click maps per C3; save path per C1; no theme switch inside dialog

Output: APPROVED or gaps.

## Notes

- Keep the file under ~1,200 lines; split preview/picker into sibling files if needed (still owned by this leaf).
- The app's actual widget theme is NOT your preview: use plain Containers with edited colours.
- For tests, an optional `dirOverride` parameter on the dialog is allowed by addendum; prefer `debugDefaultUserThemeDir` seam only if a test needs it - ask the orchestrator first.
