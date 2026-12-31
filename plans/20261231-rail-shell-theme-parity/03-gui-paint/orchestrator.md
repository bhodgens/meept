# Branch 03 - GUI paint and palette editor

## Meta

- Parent: `../master.md`
- Kind: code branch (Flutter GUI) + one docs leaf (sketches)
- Goal: the GUI paint matches palette C and the 02 rail-split sketch's type and
  shape, and the palette editor's preview is the real rail-split shell with
  every role reachable and a hex field that accepts input.
- Dependencies: branch 01 (palette C values) for leaf 05 only.
- Leaves 01-04 are file-disjoint and run in parallel.

## Interface Contracts

C8 from `../master.md`.

### What This Branch Exposes

- `CyberpunkTypography.sansFont` (null/platform) and `.monoFont`
  (`SourceCodePro`) constants
- `kPreviewElementRoles` mapping to the real 02 shell elements (see leaf 03)
- `parseHexColor` accepting optional `#` and 3- or 6-digit input

### What This Branch Consumes

- palette roles via `CyberpunkColors` / `AppPalette` (branch 01 values)
- `deriveTier` (branch 01) only if leaf 03 needs a derived tier colour

## Child Index

| Child | Type | Scope | Deps | Group | Context |
|---|---|---|---|---|---|
| `00T-gui-gate.md` | gate | RED Dart tests for R9, R10 | none | G0 | 25K |
| `01-typography-sans-body.md` | leaf | typography.dart + primaryFont call sites + test | 00T | G1 | 25K |
| `02-radius-and-theme-shape.md` | leaf | cyberpunk_theme.dart radii + test | 00T | G1 | 15K |
| `03-picker-preview-real-shell.md` | leaf | palette_preview.dart + palette_editor_dialog.dart + test | 00T | G1 | 35K |
| `04-picker-hex-input.md` | leaf | palette_picker.dart + test | 00T | G1 | 15K |
| `05-sketches-repaint-to-c.md` | leaf | docs only: 5 sketches + 02 mockup :root to C | 01 | G2 | 15K |

G1 runs in ONE `delegate_task` call with four tasks (file-disjoint).

## Dispatch Protocol

Run 00T first; validate against the matrix. Then dispatch G1 (4 tasks, one
call). Review each return in-session, commit per leaf, then dispatch 05.
Every brief: work only in the worktree; do NOT commit/add; report files,
verify output, deviations, `Discovered issues`.

## Coding Conventions

- Dart: `dart format`; lowercase UI text; no literal hex outside
  `ui/flutter_ui/lib/theme/` and `sketches/`.
- Widget tests use `test/theme` or `test/features/settings` paths.

## Test Gate

| Feature | Unit test | e2e | Status |
|---|---|---|---|
| R9 typography | `test/theme/typography_theme_test.dart` (body styles have no fontFamily; label/button/code use SourceCodePro) | `flutter analyze` | PENDING |
| R9 radius | `test/theme/cyberpunk_theme_test.dart` (card radius 6, button radius 6) | `flutter analyze` | PENDING |
| R10 preview | `test/features/settings/palette_preview_test.dart` (element ids match 02 regions; every one of the 19 roles reachable) | `flutter analyze` | PENDING |
| R10 hex | `test/features/settings/palette_picker_test.dart` (`FF6600`, `#ff6600`, `#f60` parse; hue kept for greys) | `flutter analyze` | PENDING |

## Completion Tracking Table

| Child | Status | Commit | Notes |
|---|---|---|---|
| 00T-gui-gate | COMPLETE | 4aa20750f | |
| 01-typography-sans-body | COMPLETE | 70168b5aa | |
| 02-radius-and-theme-shape | COMPLETE | 70168b5aa | |
| 03-picker-preview-real-shell | COMPLETE | 70168b5aa | |
| 04-picker-hex-input | COMPLETE | 70168b5aa | |
| 05-sketches-repaint-to-c | COMPLETE | a087a761c | |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 00T-gui-gate | 20m | 70 | full | `flutter test test/theme test/features/settings` (~120s) |
| 01-typography-sans-body | 20m | 70 | low | `flutter analyze` (~60s) |
| 02-radius-and-theme-shape | 15m | 50 | low | one flutter test (~60s) |
| 03-picker-preview-real-shell | 30m | 110 | full | `flutter test test/features/settings` (~120s) |
| 04-picker-hex-input | 15m | 50 | low | `flutter test test/features/settings` (~120s) |
| 05-sketches-repaint-to-c | 15m | 40 | low | none |

## Integration Test Plan

1. `cd ui/flutter_ui && dart format --set-exit-if-changed lib test && flutter analyze`
2. `flutter test test/theme test/features/settings`
3. `grep -rn "#[0-9A-Fa-f]\{6\}" ui/flutter_ui/lib --include=*.dart | grep -v "lib/theme/"` is empty
4. Sketches: `:root` block of the six files equals the C ladder; screenshots
   rendered without overlap.

## Review Checklist

- [ ] body styles use no fontFamily; labels/buttons/code keep SourceCodePro
- [ ] card and button radii are 6
- [ ] preview element ids name real 02 regions; all 19 roles reachable
- [ ] hex field accepts optional `#` and 3/6 digits; greys keep hue
- [ ] sketches repainted match C1 exactly
- [ ] no gate weakened
