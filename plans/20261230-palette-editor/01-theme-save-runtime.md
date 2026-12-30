# Theme save runtime - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks. The failing gate tests ALREADY EXIST and are committed
> - make them pass; do NOT edit any test file. Do NOT commit. Do NOT read a
> file back after writing it.

## Meta

- **Parent:** ../master.md
- **Scope:** Add the validated theme.json5 writer + reload to user_tokens.dart and a palette revision provider so a same-name edit republishes.
- **Dependencies:** 00T-theme-runtime-tests.md
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** R2

## Goal

Implement `saveUserThemeVariant` (atomic write, merge with existing user
variants, validate, reload) and `paletteRevisionProvider` per contract C1.

## Context

- `lib/theme/user_tokens.dart` currently reads/merges only; reuse its validation regexes `_variantNameRe`, `_hexValueRe`, `_frozenRoles`, `defaultUserThemeDir()`, and the kIsWeb guard.
- The file on disk: `$MEEPT_HOME/theme.json5` (else `~/.meept/theme.json5`), JSON5 variant map `{ "name": { role: "#RRGGBB", ... } }`.
- `lib/theme/palette_provider.dart`: `paletteProvider` currently watches only `themeNameProvider`; add the revision watch.

## Verified Anchors

- lib/theme/user_tokens.dart:34-81 - role set, merged map, defaultUserThemeDir
- lib/theme/user_tokens.dart:89-195 - loadUserTokens
- lib/theme/palette_provider.dart:16-27 - themeNameProvider, paletteProvider
- lib/theme/app_palette.dart:57-113 - fromTokens, palettes, forName, paletteVariantNames

## Interface Contracts (From Parent)

- C1 theme runtime save API (exact signatures in master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add kPaletteRoles, PaletteSaveStatus, saveUserThemeVariant | Modify: lib/theme/user_tokens.dart | `flutter test --no-pub test/theme/user_theme_save_test.dart` | symbol undefined | gate tests pass | Per C1 |
| T2 | Add paletteRevisionProvider and watch it in paletteProvider | Modify: lib/theme/palette_provider.dart | same command | symbol undefined | same-name edit republishes | Given merged map edited and revision bumped; Then paletteProvider resolves new colour |
| T3 | Keep startup path unchanged: main.dart calls loadUserTokens once | none expected | `flutter test --no-pub test/theme test/theme/user_theme_gate_test.dart` | n/a | all pass | Given startup; Then registry behaves as before |

## Self-Verification Checklist

- [ ] All gate tests pass; no test file edited
- [ ] C1 exact (names, statuses, atomic write, mode 0600, dir 0700, merge)
- [ ] `dart format`; analyze clean on touched files; no new packages
- [ ] On-disk format stays readable by the existing loader and the Go side (same shape, full 19 roles)

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched, 2. verify output tail, 3. deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests pass; writer is atomic and validated; no web IO; no scope creep

Output: APPROVED or gaps.

## Notes

- Write with `writeAsString` to a temp sibling then `rename`; create dir with `Directory.create(recursive: true)`.
- Serialize the merged map with stable key order (kPaletteRoles) and 2-space indent so the file stays diffable.
- `saveUserThemeVariant` must call `resetUserTokens(); await loadUserTokens(dir);` after a successful write and return `saved` only then.
