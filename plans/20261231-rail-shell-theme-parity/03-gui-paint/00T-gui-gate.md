# GUI gate - RED tests for typography, radius, picker preview and hex

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Dart tests under ui/flutter_ui/test/theme and test/features/settings only
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall 20m | tool calls 70 | thinking tier full
- **Budget exceptions:** `flutter test test/theme test/features/settings` (~120s)
- **Concurrency Group:** G0

## Goal

Write failing Dart tests for R9 and R10. No implementation.

## Context

Flutter tests run from `ui/flutter_ui`: `flutter test <path>`. Existing theme tests live in `test/theme/`. The palette editor tests live under `test/features/settings/` (create the dir if absent).

## Verified Anchors

- ui/flutter_ui/lib/theme/typography.dart:5-81
- ui/flutter_ui/lib/theme/cyberpunk_theme.dart:100-120 card and button radius
- ui/flutter_ui/lib/features/settings/palette_preview.dart:1-60
- ui/flutter_ui/lib/features/settings/palette_editor_dialog.dart:26-48 kPreviewElementRoles
- ui/flutter_ui/lib/features/settings/palette_picker.dart:13-25 parseHexColor/formatHexColor
- ui/flutter_ui/test/theme/typography_theme_test.dart, cyberpunk_theme_test.dart

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Tests added:
- test/theme/typography_theme_test.dart (add cases)
- test/theme/cyberpunk_theme_test.dart (add cases)
- test/features/settings/palette_preview_test.dart
- test/features/settings/palette_picker_test.dart
```

### What This Leaf Consumes

master.md C8

## Tasks

| T1 | Pin body sans / label mono | Modify: test/theme/typography_theme_test.dart | `flutter test test/theme/typography_theme_test.dart` | FAIL: bodyLarge.fontFamily is SourceCodePro | PASS | Given bodyLarge; When fontFamily read; Then null; label/button/code == SourceCodePro |
| T2 | Pin radius 6 | Modify: test/theme/cyberpunk_theme_test.dart | `flutter test test/theme/cyberpunk_theme_test.dart` | FAIL: radii 4/2 | PASS | Given theme; When card/button shape inspected; Then radius 6 |
| T3 | Pin preview = real shell + all 19 roles | Create: test/features/settings/palette_preview_test.dart | `flutter test test/features/settings/palette_preview_test.dart` | FAIL: ids are the miniature set | PASS | Given preview; When each element tapped; Then the union of mapped roles == the 19 frozen roles and ids are the 02 region names |
| T4 | Pin hex parsing | Create: test/features/settings/palette_picker_test.dart | `flutter test test/features/settings/palette_picker_test.dart` | FAIL: `FF6600` and `#f60` return null | PASS | Given inputs FF6600, #ff6600, #f60; When parsed; Then #FF6600 |

## Self-Verification Checklist

- [ ] Every new test fails RED for a missing-symbol or wrong-value reason
- [ ] No implementation written

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Tests assert contract values
- [ ] Role union test enumerates FrozenRoles' 19 keys

Output: APPROVED or specific gaps with file + line references.
