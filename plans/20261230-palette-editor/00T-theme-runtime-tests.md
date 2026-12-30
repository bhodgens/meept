# Theme runtime gate tests - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this TEST-GATE
> leaf. Write tests ONLY; no product code. Every new assertion must fail RED
> against current code for a missing-implementation reason (undefined symbol is
> valid Dart RED here). Do NOT run git add/commit. Do not read a file back
> after writing it. Report files touched and RED lines.

## Meta

- **Parent:** ../master.md
- **Scope:** Unit tests pinning the theme save API and the palette revision republish (contract C1).
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 15m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** R2, F1, F2, F3

## Goal

Pin `saveUserThemeVariant`, `kPaletteRoles`, `PaletteSaveStatus`, and
`paletteRevisionProvider` as failing tests before they exist.

## Context

- Existing theme tests: test/theme/user_theme_gate_test.dart, user_tokens_contrast_test.dart, app_palette_test.dart.
- `user_tokens.dart` has `loadUserTokens`, `resetUserTokens`, `mergedTokensData`, `defaultUserThemeDir`.
- File test convention: tests inject a temp dir, never touch real ~/.meept.

## Verified Anchors

- lib/theme/user_tokens.dart:34-60 - role set, merged map, getters
- lib/theme/user_tokens.dart:89-195 - loadUserTokens contract
- lib/theme/palette_provider.dart:12-27 - themeNameProvider, paletteProvider
- lib/theme/app_palette.dart:94-113 - palettes, forName, paletteVariantNames

## Interface Contracts (From Parent)

- C1 theme runtime save API (definition in master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | New test: save writes a valid variant file and merges with an existing user variant | Create: test/theme/user_theme_save_test.dart | `flutter test --no-pub test/theme/user_theme_save_test.dart` | `saveUserThemeVariant` undefined | returns saved; file has both variants; mergedTokensData contains the new one | Given a temp dir with an existing valid variant; When saveUserThemeVariant runs with a 19-role map; Then status saved and both variants parse |
| T2 | Validation cases: bad name, missing role, bad hex | same file | same command | undefined symbol | invalidName / invalidRoles returned, no file written | Given invalid input; When save runs; Then matching status and no file change |
| T3 | Revision bump republishes paletteProvider | same file (ProviderContainer) | same command | `paletteRevisionProvider` undefined | after editing mergedTokensData + bump, paletteProvider emits the new colour | Given a container watching paletteProvider; When paletteRevisionProvider bumps; Then the read palette differs |

## Self-Verification Checklist

- [ ] Tasks implemented and RED lines recorded
- [ ] No product code changed
- [ ] `dart format` applied; `flutter analyze --no-pub` clean on the file

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched, 2. RED output lines, 3. Deviations

## Review Checklist (For Review Agent)

- [ ] Assertions match C1 exactly; RED for the right reason; no product code touched

Output: APPROVED or gaps.

## Notes

- Use `Directory.systemTemp.createTemp` + `addTearDown` delete.
- Build a valid 19-role map from `kTokensData['meept']` style values; do not hard-code legacy hexes.
