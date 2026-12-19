# Flutter Palette Sync - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate tests
> `test/theme/variants_gate_test.dart` and
> `test/widgets/background_matte_gate_test.dart` already exist and are
> committed; make them pass. Do NOT delete, skip, weaken, or rewrite them.
> Do NOT commit. Do NOT run git add. Do NOT use read_file on existing source
> files — explore with search_files or terminal cat. Write each file once
> and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Regenerate the Dart token mirror; add backgroundTint through the
  palette layer; registry-driven settings dropdown; theme-matched background
  matte; sweep 3 stray kanban hex literals.
- **Dependencies:** 00TF, 01 (tokens.json5 has 9 variants x 19 roles)
- **Estimated Context:** 50K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C (Dart files only — parallel-safe with group C's
  Go leaf 02; file-disjoint)

## Goal

Bring the Flutter side to parity with the expanded registry (R1, R3, R4, R5,
R7): the settings dropdown lists whatever variants exist (not the hard-coded
3), every palette carries a `backgroundTint` color, the gui-bg.png image gets
a per-theme color matte so the background reads as part of the theme instead
of a cyberpunk-only artifact, and the light variant sociopath switches
Material to Brightness.light with dark dropdown surfaces (a light ThemeData
on light palette or the dark-on-white menus break).

## Context

- `ui/flutter_ui/lib/theme/tokens_data.dart` — frozen const mirror of
  `theme/tokens.json5`; regenerate by transcribing the json5 (quoted keys).
  Parity test `test/theme/tokens_data_parity_test.dart` pins them equal.
- `ui/flutter_ui/lib/theme/app_palette.dart` — AppPalette class; add
  `backgroundTint` field (constructor + fromTokens line ~74 pattern) and
  `List<String> get paletteVariantNames`.
- `ui/flutter_ui/lib/theme/colors.dart` — CyberpunkColors forwarding shim;
  add `static Color get backgroundTint => _active.backgroundTint;`.
- `ui/flutter_ui/lib/features/settings/settings_panel.dart:911-923` —
  dropdown with hard-coded items; replace with registry-driven items.
- `ui/flutter_ui/lib/widgets/background_image.dart` — matte insertion point
  (C5: ColoredBox at alpha 0x33 of backgroundTint, between image and content).
- `ui/flutter_ui/lib/features/home/sidebar_home_screen.dart:746` —
  `tintColor: CyberpunkColors.greenSuccess` -> default palette backgroundTint
  (drop the explicit arg or pass backgroundTint).
- Strays to migrate (raw `Color(0x...)` outside lib/theme — the repo's stray
  guard class): `features/kanban/board_view.dart:273` (#1E1E24 -> surface),
  `board_view.dart:471` (#24242A -> surface), `card_tile.dart:38` (#2A2A31 ->
  surfaceAlt).
- `ui/flutter_ui/lib/theme/cyberpunk_theme.dart:22-23` — `build()` hard-codes
  `Brightness.dark` + `ColorScheme.dark(...)`; sociopath needs a luminance-
  derived brightness with matching `ColorScheme.light(...)` on* roles.

## Verified Anchors

- ui/flutter_ui/lib/theme/tokens_data.dart:1 - header - mirror contract note
- ui/flutter_ui/lib/theme/app_palette.dart:23,44,74 - background role lines - add backgroundTint beside them
- ui/flutter_ui/lib/theme/app_palette.dart:85-88 - palettes getter - registry for C4
- ui/flutter_ui/lib/features/settings/settings_panel.dart:911-923 - items const list - replace
- ui/flutter_ui/lib/widgets/background_image.dart:15-31,38-60 - both widgets - matte layer per C5
- ui/flutter_ui/lib/features/kanban/board_view.dart:273,471 + card_tile.dart:38 - strays
- ui/flutter_ui/lib/theme/cyberpunk_theme.dart:22 - Brightness.dark hard-coded - T5 target

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/theme/app_palette.dart
List<String> get paletteVariantNames;   // registry order from tokens_data
class AppPalette { final Color backgroundTint; ... }
// lib/theme/colors.dart
abstract class CyberpunkColors { static Color get backgroundTint; }
```

### What This Leaf Consumes

- C1 role set - `theme/tokens.json5` 9 variants x 19 roles (transcribe) - owner 01
- C4/C5 semantics as pinned in master.md

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Regenerate token mirror + backgroundTint through palette layer | Modify: lib/theme/tokens_data.dart, app_palette.dart, colors.dart; Test: test/theme/app_palette_test.dart (midnight textMuted pin :26 -> #767FA8, dated delta comment) | `flutter test test/theme/` | parity test RED on 9 vs 3; role missing; midnight pin RED | pass | Given mirror; Then equals tokens.json5 semantically incl. ruling-(d) midnight textMuted #767FA8; every AppPalette has backgroundTint |
| T2 | Registry-driven dropdown | Modify: lib/features/settings/settings_panel.dart | `flutter test test/theme/variants_gate_test.dart` | items hard-coded 3 | pass | Given 8 palettes; Then 8 DropdownMenuItems, values == paletteVariantNames |
| T3 | Background matte | Modify: lib/widgets/background_image.dart | `flutter test test/widgets/background_matte_gate_test.dart` | no matte layer | pass | Given BackgroundImage; Then ColoredBox backgroundTint alpha 0x33 between image and child |
| T4 | Sidebar tint + kanban strays | Modify: sidebar_home_screen.dart:746, board_view.dart:273,471, card_tile.dart:38 | `flutter analyze && flutter test` | n/a | pass | Given kanban widgets; Then no raw Color(0x outside lib/theme |
| T5 | Light brightness rule | Modify: lib/theme/cyberpunk_theme.dart (build()) | `flutter test test/theme/variants_gate_test.dart` | brightness always dark | pass | Given a palette whose background luminance > 0.5 (sociopath); Then ThemeData uses Brightness.light + ColorScheme.light with on* roles from palette.textPrimary family; all dark variants unchanged |

T2 detail: keep the live-swap `onChanged` behavior untouched
(settings_panel.dart:919-922); only the `items:` list changes from a const
list to `paletteVariantNames.map(...)`. Label text = variant name lowercase.

T5 detail: keep the mapping mechanical — brightness derives from the
palette, not the variant name, so a future light user theme (C6) works with
zero code. onPrimary/onSurface roles in ColorScheme follow the brightness
branch (dark text roles on light schemes).

T3 detail: cyberpunk's backgroundTint (#33200A, warm dark amber) keeps the
existing look approximately intact — that satisfies the zero-surprise
default; other themes get a visibly matching matte.

## Self-Verification Checklist

- [ ] All gate files + parity test green (variants, matte, brightness)
- [ ] `flutter analyze` 0 errors; `flutter test` full suite green
- [ ] CyberpunkColors member names unchanged (1,076 call-sites)
- [ ] No raw Color(0x added anywhere outside lib/theme
- [ ] All UI text lowercase

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [flutter test/analyze tails]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Mirror transcription matches tokens.json5 exactly (spot-check 3 roles x 3 variants)
- [ ] C4/C5 shapes match master.md exactly
- [ ] Dropdown rebuild preserves the legacy `theme`/`ui_theme` dual-write in _saveConnectionSettings
- [ ] Matte alpha and layer order per C5; content still readable (child above matte)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do not add a Flutter-side background image to the TUI or vice versa;
  matte is GUI-only (non-goal list, master Notes).
- If a widget test needs the fonts/assets bundle, follow the existing
  test/ setup (chat_tab tests pump full widgets today).
