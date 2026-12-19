# User Theme File (Flutter) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate test
> `test/theme/user_theme_gate_test.dart` already exists and is committed;
> make it pass. Do NOT delete, skip, weaken, or rewrite it. Do NOT commit.
> Do NOT run git add. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Load + merge `~/.meept/theme.json5` into the Flutter palette
  registry so both clients expose the same arbitrary-theme capability (R4).
- **Dependencies:** 04 (mirror + backgroundTint + registry helper landed)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 80 | thinking low
  (MECHANICAL LEAF: mirrors C6 into Dart; do not re-derive pinned contracts.)
- **Budget exceptions:** none
- **Concurrency Group:** E (Dart files only — parallel-safe with leaf 07's Go files)

## Goal

Merge rules identical to Go (C6): user variants added to the palette map,
user hexes win name collisions (logged), incomplete variants skipped
(warned), absent file silent no-op. The settings dropdown (registry-driven
after 04) and `applyTheme` then pick up user themes for free; the live-swap
provider path needs no changes.

## Context

- `ui/flutter_ui/lib/theme/tokens_data.dart` — frozen built-in map (mirror of
  tokens.json5, owned by 04 — this leaf does NOT edit it).
- `ui/flutter_ui/lib/theme/app_palette.dart` — `AppPalette.fromTokens(name)`
  + `palettes` getter + `forName` built from `kTokensData`; C4 added
  `paletteVariantNames`. This leaf introduces a mutable merged snapshot that
  those getters consult instead of raw kTokensData.
- `ui/flutter_ui/lib/main.dart:65` — `initStoredTheme()` runs before runApp:
  the merge point (user file read must land before palette resolution).
- JSON5: Dart has no json5 dep in pubspec. Decision (pinned): accept
  **plain-JSON** in the user file path — parse with `dart:convert` after
  stripping `//` line comments by hand (document this in the file header +
  docs leaf); do NOT add a dependency.
- File read: `dart:io` — wrap behind `kIsWeb` guard (web build: no user file,
  silent). Home dir: `Platform.environment['HOME']` pattern — grep existing
  usages in lib/ first and reuse, else `path_provider` if already a dep
  (check pubspec before assuming).

## Verified Anchors

- ui/flutter_ui/lib/theme/app_palette.dart:85-95 - palettes/forName - merge targets
- ui/flutter_ui/lib/main.dart:65 - initStoredTheme call site - wiring point
- ui/flutter_ui/lib/theme/palette_provider.dart:37 - applyTheme - no change needed (consumes forName)
- ui/flutter_ui/pubspec.yaml - dependencies - check path_provider BEFORE writing file code

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/theme/user_tokens.dart (new):
Future<void> loadUserTokens(String dir);  // dir injectable for tests
Map<String, Map<String, String>> get mergedTokensData; // built-ins + user
// app_palette.dart switches kTokensData reads -> mergedTokensData
```

### What This Leaf Consumes

- C4 - app_palette registry shape (post-04) - owner 04
- C6 - merge semantics (identical to Go leaf 07) - owner master

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | User file loader + merge | Create: lib/theme/user_tokens.dart | `flutter test test/theme/user_theme_gate_test.dart` | entrypoint undefined | pass | Given temp dir with custom/override/incomplete variants; Then merged map follows C6 exactly |
| T2 | Wire at startup | Modify: lib/main.dart (before initStoredTheme), lib/theme/app_palette.dart (merged source) | `flutter test test/theme/ && flutter analyze` | n/a | pass | Given ~/.meept/theme.json5 present; Then AppPalette.palettes contains its variants at app start |

## Self-Verification Checklist

- [ ] Gate test green without edits
- [ ] Zero-diff with no user file (T2: mergedTokensData == built-ins)
- [ ] kIsWeb guard present; no dart:io crash on web target
- [ ] No pubspec changes (verify; if path_provider needed it IS already there — confirm via grep, else use HOME env)
- [ ] `flutter analyze` 0 errors; full `flutter test` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [tails]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] C6 merge rules match leaf 07's Go behavior exactly (collision = user
      wins + log; incomplete = skip + warn; absent = silent)
- [ ] Comment-strip parser cannot corrupt hex values (property check in T1)
- [ ] app_palette.dart diff is a source swap, not a rewrite of 04's additions
- [ ] Web/IO guard verified

Output: APPROVED or specific gaps with file + line references.

## Notes

- The parity test (tokens_data vs tokens.json5) must keep reading ONLY the
  built-in mirror — user file never touches repo tokens.
- Sociopath brightness rule (04 T5) is luminance-derived, so a user light
  theme gets correct Material brightness with zero extra code — do not add
  name-based logic.
