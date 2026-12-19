# Flutter Gate Tests - Test-Gate Leaf

> **For the implementing agent:** You are the test author for this leaf.
> Write tests ONLY — no implementation code. Every test must fail RED for
> missing-implementation reasons. Do NOT commit. Do NOT run git add. Do NOT
> use read_file on existing source files — explore with search_files or
> terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Dart-side gate tests for the token mirror, registry-driven
  dropdown, backgroundTint role, light-brightness rule, background matte, and
  the user theme file merge.
- **Dependencies:** none (dispatches with 00TG)
- **Estimated Context:** 35K
- **Budget:** wall 18m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin contracts C4/C5/C6 (Dart side) and the mirror refresh (F8) plus the
sociopath light rule (F12) as failing Flutter tests before leaves 04 and 08
implement them.

## Context

- `ui/flutter_ui/lib/theme/tokens_data.dart` — hand mirror of
  `theme/tokens.json5`; `test/theme/tokens_data_parity_test.dart` already
  compares it to the json5 file and auto-extends as variants are added (F8).
- `ui/flutter_ui/lib/theme/app_palette.dart:74` — `_hex(roles[...])` per
  role; 04 adds `backgroundTint` field.
- `ui/flutter_ui/lib/theme/palette_provider.dart:37` — `applyTheme` live-swap.
- `ui/flutter_ui/lib/widgets/background_image.dart` —
  BackgroundImage / TintedBackgroundImage; 04 adds the matte layer per C5.
- `ui/flutter_ui/lib/theme/cyberpunk_theme.dart` — build(palette) produces
  ThemeData; 04 adds the brightness rule (F12).

## Verified Anchors

- ui/flutter_ui/test/theme/tokens_data_parity_test.dart:17 - reads ../../theme/tokens.json5
- ui/flutter_ui/lib/theme/app_palette.dart:85-88 - palettes map getter - registry source for C4
- ui/flutter_ui/lib/features/settings/settings_panel.dart:911-923 - hard-coded dropdown items + onChanged live swap
- ui/flutter_ui/lib/widgets/background_image.dart:15-31 - BackgroundImage Stack layers
- ui/flutter_ui/lib/features/home/sidebar_home_screen.dart:746 - hard-coded greenSuccess tint

## Interface Contracts (From Parent)

### What This Leaf Exposes

Three new test files (paths below) that 04/08 turn GREEN.

### What This Leaf Consumes

- C4 - `List<String> get paletteVariantNames` in app_palette.dart - owner 04
- C4 - `AppPalette.backgroundTint` + `CyberpunkColors.backgroundTint` - owner 04
- C5 - BackgroundImage matte layer rules - owner 04
- C6 - Dart user-file merge semantics (path `~/.meept/theme.json5`, same
  rules as Go) - owner 08

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Mirror + registry + role tests | Create: `ui/flutter_ui/test/theme/variants_gate_test.dart` | `flutter test test/theme/variants_gate_test.dart` | backgroundTint undefined; variant count 3 != 9 | pass once 04 lands | Given tokens_data mirror; Then 9 named variants incl. nord/gruvbox/dracula/acid/ember/sociopath, each with backgroundTint; paletteVariantNames length == palettes length |
| T2 | Matte widget tests | Create: `ui/flutter_ui/test/widgets/background_matte_gate_test.dart` | `flutter test test/widgets/background_matte_gate_test.dart` | matte layer absent | pass once 04 lands | Given BackgroundImage under dracula palette; Then a ColoredBox with dracula.backgroundTint at alpha ~0x33 sits between image and child |
| T3 | Dropdown-registry + brightness tests | Add to T1 file | same | items are the hard-coded 3; brightness always dark | pass once 04 lands | Given the settings theme field builder path; Then item values == paletteVariantNames. Given CyberpunkTheme.build(palette); Then ThemeData.brightness == Brightness.light exactly when palette background relative luminance > 0.5 (sociopath today; all dark variants stay Brightness.dark) |
| T4 | User theme file merge tests | Create: `ui/flutter_ui/test/theme/user_theme_gate_test.dart` | `flutter test test/theme/user_theme_gate_test.dart` | merge entrypoint undefined | pass once 08 lands | Given a temp-dir theme.json5 with custom + cyberpunk-override + incomplete variants; Then merged palettes contain the custom one, cyberpunk hexes equal the user's, incomplete absent |

T2 implementation note: test via `tester.pumpWidget` of BackgroundImage with
a small test image or mocked asset bundle; assert the widget tree contains a
ColoredBox whose color matches `AppPalette.forName('dracula').backgroundTint
.withAlpha(0x33)`. If asset loading blocks the test, assert on the wrapper
structure (Stack child order) and report the constraint.

T3 scope guard: if the dropdown is not extractable to a pure function today,
assert instead that settings_panel.dart contains no literal `'midnight'` /
`'solarized'` item strings (grep-style test via File read is acceptable in
`test/`, same relative-path discovery as tokens_data_parity_test.dart).
Report which shape you chose.

T4 note: the merge entrypoint must be injectable with a directory (test
uses t.TempDir equivalent: `Directory.systemTemp.createTempSync`), never the
real ~/.meept. If 08's chosen API differs in name, assert the BEHAVIOR via
whatever loader exists and flag the name delta to the orchestrator.

## Self-Verification Checklist

- [ ] Only files under ui/flutter_ui/test/ created; zero lib/ files touched
- [ ] Assertions map to master Test Gate rows F6/F7/F8/F11/F12
- [ ] `flutter analyze` reports 0 errors on the new test files (undefined
      symbols in RED tests are acceptable ONLY as test-run failures, not
      analyze blockers — if analyze must stay clean pre-implementation,
      express the RED as runtime expect() failures against the 3-variant
      state and flag it to the orchestrator)
- [ ] No scope creep

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created path]
2. **Verify command + output:** [flutter test invocations; RED tails]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Tests exercise C4/C5/C6 exactly as pinned in master.md
- [ ] No lib/ edits; gate files are additive only
- [ ] RED failures verified by running `flutter test`
- [ ] Existing suite is not modified

Output: APPROVED or specific gaps with file + line references.

## Notes

- The parity test (tokens_data_parity_test.dart) already auto-fails the
  moment 01 adds variants without 04 regenerating the mirror — do not
  duplicate it; your T1 covers NEW assertions (9 names, backgroundTint,
  registry-driven list, brightness rule).
