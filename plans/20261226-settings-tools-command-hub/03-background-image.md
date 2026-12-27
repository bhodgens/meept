# background image setting - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests exist and must be made to pass;
> never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Add the background image settings to the palette topic (show
  switch + image selector), the background prefs provider, and make
  BackgroundImage honour both. Also make the selector able to pick a local
  image on native.
- **Dependencies:** 02 (C1, C2, C3); owns C6
- **Estimated Context:** 28K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

The owner asked for a checkbox to show or hide the background image and the
ability to select one. Verified today: the app has ONE background asset
(`assets/images/gui-bg.png`, declared at `ui/flutter_ui/pubspec.yaml:102-103`),
`BackgroundImage` hardcodes that asset path (`background_image.dart:25, 71`),
and NO config or storage key exists for showing or choosing it (grep of
`internal/tui/config.go` and `storage_service.dart` returns nothing). So both
the toggle and the selector are new functionality.

## Context

- `ui/flutter_ui/lib/widgets/background_image.dart:11-85` - BackgroundImage and
  TintedBackgroundImage, both hardcode the asset
- `ui/flutter_ui/lib/features/home/gui_shell.dart:225` - shell-level mount;
  eight tab files also mount BackgroundImage (chat_tab.dart:42,
  section_content.dart:108, ...). Because every mount uses the same widget, the
  show flag applied in the widget covers every mount at once.
- `ui/flutter_ui/lib/features/settings/settings_client_sections.dart` (leaf 02)
  - appearance section with the `palette` topic
- `ui/flutter_ui/lib/core/client_config_parse.dart:14-39` - JSON5 decode
- `ui/flutter_ui/lib/core/platform/platform_native_helpers.dart` - native file
  helpers; keep dart:io there so web stays clean

## Verified Anchors

- `ui/flutter_ui/pubspec.yaml:102-103` - only `assets/images/gui-bg.png`
- `ui/flutter_ui/lib/widgets/background_image.dart:24-27, 70-74` - asset path
- `ui/flutter_ui/lib/features/home/gui_shell.dart:208-226` - shell background
  mount and the palette matte comment
- `ui/flutter_ui/lib/features/settings/settings_client_sections.dart` - the
  appearance section `palette` topic (owner of the palette row; leaf 02)
- `internal/tui/config.go:66-81` - RenderingConfig has no background fields
  (new keys are unknown to Go and preserved by merge-patch)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
// lib/providers/background_prefs_provider.dart  (C6)
class BackgroundPrefs { final bool show; final String file; } // file '' = built-in gui-bg.png
final backgroundPrefsProvider = Provider<BackgroundPrefs>((ref) { ... }); // derived from clientConfigProvider

// lib/features/settings/background_picker.dart
const String kBackgroundsDirName = 'backgrounds'; // ~/.meept/backgrounds
Future<String?> pickBackgroundImage(BuildContext context, {String current}); // returns '' = built-in, or stored file name
```

Config keys (client.json5, written through C2 `setValue`):
- `rendering.background_image` - bool, default true (show the background image)
- `rendering.background_image_file` - string, default "" (built-in gui-bg.png;
  otherwise a file name inside `~/.meept/backgrounds`)

### What This Leaf Consumes

- C1/C2/C3 (leaf 01, 02). The palette topic builder in
  `settings_client_sections.dart` from leaf 02.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Background prefs provider | Create `ui/flutter_ui/lib/providers/background_prefs_provider.dart`; export in `lib/providers/providers.dart` | `flutter test test/features/settings/background_image_test.dart` | provider missing | defaults show=true, file=''; missing keys use defaults; explicit values parse; invalid file falls back to built-in |
| T2 | BackgroundImage honours prefs | Modify `ui/flutter_ui/lib/widgets/background_image.dart`: ConsumerWidget watching C6; show=false returns child (no Image, no matte); file='' uses the bundled asset; file set uses `Image.file` on native and falls back to the asset on web | same test | widget ignores prefs | show=false renders only child; show=true renders asset; file set renders file on native |
| T3 | Palette topic rows | Modify `ui/flutter_ui/lib/features/settings/settings_client_sections.dart`: add `show background image` switch (key `rendering.background_image`) and `background image` select (`gui-bg (built in)`, `choose image file...`); select is disabled while the switch is off; choosing `choose image file...` reveals the `image path` text row (native only; web shows a hint that custom files are native only) | same test | rows missing | 3 rows when built-in selected, 4 when choose selected; PATCHes carry bool / string values; tooltips present |
| T4 | Picker dialog + copy | Create `ui/flutter_ui/lib/features/settings/background_picker.dart` and a native copy helper under `lib/core/platform/platform_native_helpers.dart`: dialog with a path field (or file picker if already available) that copies the chosen image into `~/.meept/backgrounds/<safe-name>.<ext>` and returns the stored name; rejects non png/jpg/webp | same test | picker missing | valid path copies and returns stored name; invalid extension rejected with a visible error; web path returns null |
| T5 | Live apply and reset | Ensure changing either row updates `backgroundPrefsProvider` immediately (via the shared client config state) and that the reset in the palette topic restores default (show on, built-in image) | same test | no live update | toggling hides/shows the background without a reload |

Given `rendering.background_image=false`, when the shell builds, then no
background Image widget exists in the tree. Given the switch is on and
`choose image file...` is selected, when a valid path is submitted, then the
file lands under `~/.meept/backgrounds` and `rendering.background_image_file`
holds the stored name.

## Self-Verification Checklist

- [ ] C6 exact; keys are the two documented rendering keys
- [ ] Show switch is a Switch; image select is a DropdownButton
- [ ] Tooltips on both rows and the picker controls
- [ ] Web build path has no dart:io import in shared files
- [ ] Gate tests for F4 untouched and passing

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub`, background tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] Both keys persist as typed values; defaults hold when absent
- [ ] No nested BackgroundImage double-matte regressions introduced
- [ ] No hex literals; lowercase labels; hyphens only
- [ ] Custom image path is validated (extension, existence, readable)
