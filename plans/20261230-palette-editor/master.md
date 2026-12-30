# Palette editor modal - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 5 documents (2 test-gate leaves, 3 implementation leaves)
- **Scope:** Add a palette editor modal to the Flutter GUI, opened from Settings > appearance, that edits the 19 colour roles with a clickable live preview and saves the variant into `~/.meept/theme.json5` automatically.

## Goal

Owner request: turn the standalone palette configurator sketch
(`sketches/theme-configurator/index.html`) into an in-app modal dialog
reachable from Settings next to the palette dropdown. Theme creation must
happen automatically from inside meept (no export textarea, no how-to panel).
Live-preview elements must be clickable: clicking an element selects and
highlights the role(s) that style it. Implementation is Dart-only: the desktop
app writes `~/.meept/theme.json5` directly; on web the dialog opens read-only
with a notice (the web build cannot read or write the file; a daemon theme
endpoint is out of scope and named as a follow-up).

## Architecture

Three layers, file-disjoint:
1. Theme runtime (`lib/theme/user_tokens.dart`, `palette_provider.dart`): a
   validated atomic writer for `<meept home>/theme.json5`, a reload, and a
   revision counter so the palette registry republishes a same-name colour edit.
2. Dialog (`lib/features/settings/palette_editor_dialog.dart`, new files): the
   modal editor with 19 role rows, a colour picker popup, and a miniature shell
   preview whose elements map to roles; Save returns the saved variant name.
3. Settings entry (`lib/features/settings/settings_client_sections.dart`): the
   palette row becomes a `rowBuilder` (dropdown from the live registry) plus an
   `edit palette` button that opens the dialog and applies the returned name.

## Interface Contracts

### C1: theme runtime save API

```
// lib/theme/user_tokens.dart
const List<String> kPaletteRoles = <the 19 frozen role names, tokens.json5 order>;
enum PaletteSaveStatus { saved, unsupportedWeb, invalidName, invalidRoles, ioError }
Future<PaletteSaveStatus> saveUserThemeVariant({
  required String name,
  required Map<String, String> roles,
  String? dir, // default defaultUserThemeDir()
});
// - name must match ^[a-z0-9][a-z0-9-]{0,31}$
// - roles keys must equal kPaletteRoles exactly; every value ^#[0-9a-fA-F]{6}$
// - merges with other valid variants already in <dir>/theme.json5 (same name replaced)
// - writes atomically (temp file in same dir + rename, mode 0600; creates dir 0700)
// - on success: resetUserTokens(); await loadUserTokens(dir); returns saved
// - kIsWeb or empty dir -> unsupportedWeb (no file IO)
// Owner: 01-theme-save-runtime.md

// lib/theme/palette_provider.dart
final paletteRevisionProvider = StateProvider<int>((ref) => 0);
// paletteProvider watches paletteRevisionProvider so bumping it republishes the
// active palette even when the variant NAME did not change.
```

### C2: dialog entry point

```
// lib/features/settings/palette_editor_dialog.dart
Future<String?> showPaletteEditorDialog(BuildContext context, {required String baseVariantName});
// Modal dialog (showDialog, barrierDismissible false, Esc closes, own state).
// Seeded from the registry entry for baseVariantName (unknown -> house palette).
// Returns the saved variant name on save, null on cancel/close.
// Required widget keys:
//   dialog 'palette-editor-dialog'; name field 'palette-editor-name';
//   save 'palette-editor-save'; cancel 'palette-editor-cancel';
//   web notice 'palette-editor-web-notice' (shown and save disabled on web);
//   role row 'palette-role-<role>' (19 rows, kPaletteRoles order);
//   hex field 'palette-role-hex-<role>'; swatch button 'palette-role-swatch-<role>';
//   picker popup 'palette-role-picker-<role>' with 'palette-picker-hue',
//   'palette-picker-sat', 'palette-picker-val'; selected row is wrapped in a
//   widget with key 'palette-role-selected' (contains the selected row key);
//   preview element 'palette-preview-<elementId>' (see C3 mapping).
// No export textarea, no download button, no how-to panel.
// Owner: 02-palette-editor-dialog.md
```

### C3: preview element -> roles map

```
// pinned in palette_editor_dialog.dart; every one of the 19 roles appears at least once
const Map<String, List<String>> kPreviewElementRoles = {
  'bg':            ['background', 'backgroundTint'],
  'rail-active':   ['primary', 'background'],
  'glow-ring':     ['primaryGlow', 'surface'],
  'bright-accent': ['primaryBright', 'primaryDark'],
  'accent-chip':   ['accent', 'background'],
  'tab-active':    ['primary', 'textMuted'],
  'bubble':        ['surface', 'textPrimary'],
  'bubble-user':   ['surfaceAlt', 'primary'],
  'primary-button':['primary', 'background'],
  'secondary-badge':['secondary', 'surface'],
  'success-text':  ['success', 'background'],
  'warning-text':  ['warning', 'background'],
  'error-text':    ['error', 'background'],
  'info-text':     ['info', 'background'],
  'muted-text':    ['textMuted', 'surface'],
  'divider':       ['border', 'surface'],
  'terminal':      ['terminalGreen', 'terminalAmber', 'background'],
};
// Clicking an element selects its FIRST role (highlights that row, scrolls to it).
// Owner: 02-palette-editor-dialog.md
```

### C4: settings entry

```
// lib/features/settings/settings_client_sections.dart
// Row key 'rendering.ui_theme' becomes a rowBuilder (precedent: _backgroundShowRow):
//   - dropdown of paletteVariantNames, reactive to paletteRevisionProvider
//   - writes via SettingsRowScope binding.apply(name) (client config PATCH)
// New row key 'palette-editor-open', label 'edit palette', button (>=44 hit):
//   - calls showPaletteEditorDialog(context, baseVariantName: current)
//   - on non-null result: bump paletteRevisionProvider, then binding-less direct
//     ref.read(clientConfigProvider.notifier).setValue('rendering.ui_theme', name)
//   - on web: disabled with hint 'palette editing is available in the desktop app'
// Owner: 03-settings-entry.md
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-theme-runtime-tests.md | leaf (test gate) | none | 35K | A |
| 00U | 00T-dialog-settings-tests.md | leaf (test gate) | none | 40K | A |
| 01 | 01-theme-save-runtime.md | leaf | 00T | 35K | B |
| 02 | 02-palette-editor-dialog.md | leaf | 01 | 60K | C |
| 03 | 03-settings-entry.md | leaf | 02 | 30K | D |

Write sets: 01 = lib/theme/user_tokens.dart, lib/theme/palette_provider.dart,
new test/theme file; 02 = new lib/features/settings/palette_editor_dialog.dart
(+ optional palette_preview.dart); 03 = settings_client_sections.dart + new
settings test file. Sequential B -> C -> D because 03 imports 02's symbol and
02 imports 01's save API.

## Dispatch Protocol

For each concurrency group, in dependency order. Full recipe: skill
`hierarchical-plan-execution`.

### Phase 0: Test Gate

Dispatch 00T and 00U first: tests only, fail RED against the current code
(00U fails at LOAD because palette_editor_dialog.dart does not exist - valid
Dart RED per plan-tree-execution-notes rule 46). Validate in-session against
the matrix, `dart format` each file, commit gate tests, set TESTS_VALIDATED.

### Phase 1: Group B (leaf 01)

One delegate_task call. Brief carries leaf text, C1, no-commit, verify command
`flutter test --no-pub test/theme/user_theme_save_test.dart`.

### Phase 2: Group C (leaf 02)

Brief carries leaf text, C2 and C3 verbatim, the sketch path for layout cues,
the hazard note (never change the active theme while the dialog is open: the
shell pops PopupRoutes and re-keys MaterialApp on theme-name change).

### Phase 3: Group D (leaf 03)

Brief carries leaf text, C4, and that 02's dialog is landed.

### Phase 4: Review and Commit Each Child

Review in-session (main model). Gate-test diff must be empty. Pass: commit and
status REVIEWED. Gaps: re-dispatch, max 3 cycles.

### Phase 5: Integration Review

`flutter analyze --no-pub` zero issues; the full `flutter test --no-pub` suite;
commit integration fixes; mark children COMPLETE.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (exact keys, names, signatures)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Code follows project conventions (lowercase strings, CyberpunkColors roles, no raw hex outside theme)
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- Dart/Flutter, package `meept_ui`, `ui/flutter_ui`.
- Lowercase UI strings; hyphens, never em-dashes.
- Colours through `AppPalette` fields; raw hex only inside the theme layer.
- `ValueKey('kebab-case')` on anything a test measures or taps.
- A11y: Semantics labels + keyboard focus on every control; tap targets >=44 for buttons (role rows may be 36+ with a full-row InkWell).
- `dart format` every changed file; `flutter analyze --no-pub` clean on touched files.
- No new packages.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "turn this into a modal dialog that is accessible from settings next to pallete selection" | 02 dialog / 03 settings entry / C2, C4 | settings palette row + dialog keys tests |
| R2 | "make it so that the theme creation can happen automatically from within meept" | 01 saveUserThemeVariant + reload / 03 apply | user_theme_save_test + dialog save test |
| R3 | "omit the export and how to use sections" | 02 dialog (no export/how-to widgets) | dialog test asserts absence |
| R4 | "individual elements in the live preview can be clicked, and when clicked, it highlights the element to change from roles" | 02 C3 map + selection | dialog preview-click test |
| R5 | "create a hierarchial plan to do this, then execute it" | master + all leaves | tracking table COMPLETE |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-theme-runtime-tests | TESTS_VALIDATED | 1 | RED confirmed in worktree: undefined kPaletteRoles/PaletteSaveStatus/saveUserThemeVariant |
| 00T-dialog-settings-tests | TESTS_VALIDATED | 1 | RED confirmed: dialog file missing (load error), method not found |
| 01-theme-save-runtime | REVIEWED | 1 | saveUserThemeVariant + kPaletteRoles + paletteRevisionProvider; theme tests 67 pass |
| 02-palette-editor-dialog | REVIEWED | 1 | dialog + preview + HSV picker (1142 lines, 3 files); gate T1-T3 pass; T4 pending leaf 03 |
| 03-settings-entry | REVIEWED | 1 | reactive palette rowBuilder + edit palette button; gate T4 + settings tests pass |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-theme-runtime-tests | 15m | 60 | full | none |
| 00T-dialog-settings-tests | 20m | 80 | full | none |
| 01-theme-save-runtime | 20m | 80 | full | none |
| 02-palette-editor-dialog | 30m | 140 | full | none |
| 03-settings-entry | 15m | 70 | full | none |

Dispatch policy: one delegate_task call per group. Full-suite
`flutter test --no-pub` is orchestrator-only (about 45 s locally).

## Integration Test Plan

```
cd ui/flutter_ui && flutter analyze --no-pub        # No issues found!
cd ui/flutter_ui && flutter test --no-pub test/theme test/features/settings  # gate + leaf tests pass
cd ui/flutter_ui && flutter test --no-pub           # full suite passes
```

Cross-boundary check: a dialog save must leave the saved variant visible in
the settings dropdown and active in the shell (paletteRevisionProvider bump).

## Test Gate

Test leaves: 00T-theme-runtime-tests.md, 00T-dialog-settings-tests.md.

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | save variant to theme.json5 merging others | 01 T1 | user_theme_save_test: save+merge, 0600, other variants kept | n/a | PENDING |
| F2 | reject invalid name/roles/hex; web returns unsupportedWeb | 01 T2 | user_theme_save_test validation cases | n/a | PENDING |
| F3 | reload republishes same-name colour edit | 01 T3 | user_theme_save_test + palette_provider revision test | n/a | PENDING |
| F4 | dialog opens from settings, 19 role rows, no export/how-to | 02/03 | palette_editor_dialog_test | n/a | PENDING |
| F5 | preview element click selects mapped role row | 02 C3 | palette_editor_dialog_test click 'palette-preview-bubble' -> 'palette-role-selected' holds role 'surface' | n/a | PENDING |
| F6 | save returns variant name and persists | 03 T2 | dialog save test with temp dir | n/a | PENDING |

Delta log: none

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda.

## Open Questions

- Web save: out of scope for this tree (read-only notice). Follow-up: daemon
  GET/POST /api/v1/themes + web registry load from the daemon.
- Delete/rename of an existing user variant: not in this tree; saving over an
  existing name (built-in or user) is the overwrite path (user file wins).

## Notes

- Hazard (survey): `lib/theme/palette_app.dart:105-108` pops every PopupRoute
  on a theme-name change and re-keys MaterialApp by palette name, so the
  dialog must preview with a LOCAL palette and never change the active theme
  while open.
- `paletteVariantNames` recomputes from `mergedTokensData` on every call, but
  the settings row baked `options` when `clientSettingsSections()` ran; convert
  the row to a `rowBuilder` so the list is live.
- `~/.meept/theme.json5` is read at app startup (`main.dart:69`); the editor
  calls `loadUserTokens` again after saving.
- Reference sketch: `sketches/theme-configurator/index.html` (layout cues only;
  omit export, download, how-to).
