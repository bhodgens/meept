# Flutter Platform Gates and iOS URL Opener - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 01)
- **Scope:** Add C1 platform predicates; gate window_manager, WindowGeometryService, Process opener, chmod, and dev-key reads off iOS; add url_launcher for iOS openExternal.
- **Dependencies:** 00T gate
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Stop the app from crashing or shelling out on iOS while keeping desktop behaviour byte-identical. Deliver C1 `lib/core/platform/platform_target.dart` used by every iOS leaf.

## Context

Current code runs desktop paths whenever `!kIsWeb`: `lib/main.dart:83` WindowGeometryService.initialize, `:87-88` windowManager.setPreventClose/addListener, `:104` SdkApiClient.initCertPinning, `:266-270` WindowCloseHandler. `window_manager 0.4.3` has no iOS implementation (plugin pubspec platforms linux/macos/windows only). `platform_open_native.dart:24-33` uses Process.run open/xdg-open. `user_tokens.dart:328-330,388-389` uses chmod via Process. `storage_service.dart:145-155` reads $HOME/.meept/dev_key (harmless miss on iOS; guard explicitly).

## Verified Anchors

- `ui/flutter_ui/lib/main.dart:83,87-88,104,266-270` desktop-only calls - `ui/flutter_ui/lib/services/window_geometry_service.dart:28-49` initialize - `ui/flutter_ui/lib/core/platform/platform_open_native.dart:24-33` Process.run - `ui/flutter_ui/lib/theme/user_tokens.dart:328-330,388-389` chmod - `ui/flutter_ui/lib/services/storage_service.dart:145-155` dev key read - `ui/flutter_ui/lib/core/platform/platform_native_helpers.dart:22,31,40` Platform.isX helpers - `ui/flutter_ui/pubspec.yaml:40` window_manager; `pubspec.lock` lockfile

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/core/platform/platform_target.dart
bool get isIosPlatform;
bool get isDesktopPlatform;
// tests: test/core/platform_target_test.dart (use debugDefaultTargetPlatformOverride; restore after each test)
```

### What This Leaf Consumes

- C1 contract (see `../master.md`)
- No edit to `pairing_service.dart` / `daemon_cert_pinner.dart` (owned by leaf 04)
- No edit to ios/ (owned by leaf 01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add C1 predicates + unit tests | Create: `lib/core/platform/platform_target.dart`, `test/core/platform_target_test.dart` | `cd ui/flutter_ui && flutter test test/core/platform_target_test.dart` | file/function missing | tests pass for iOS, macOS, web overrides | Given defaultTargetPlatform override iOS; When isIosPlatform called; Then true and isDesktopPlatform false |
| T2 | Gate desktop window calls in main.dart and geometry service | Modify: `lib/main.dart`, `lib/services/window_geometry_service.dart` | `cd ui/flutter_ui && flutter analyze` | calls run for every !kIsWeb | windowManager/geometry/close-handler only run when isDesktopPlatform; iOS path skips them | Given isIosPlatform true; When startup path evaluated; Then window_manager is never invoked |
| T3 | iOS-safe openExternal via url_launcher | Modify: `lib/core/platform/platform_open_native.dart`, `pubspec.yaml`, `pubspec.lock`; Test: `test/core/platform_open_contract_test.dart` | `cd ui/flutter_ui && flutter test test/core/platform_open_contract_test.dart` | iOS falls through to "no external opener" | on iOS launchUrl(Uri.parse(url)) is used; macOS/Linux Process path unchanged | Given Platform.isIOS; When openExternal(url); Then launchUrl called (mocked) and true returned |
| T4 | Guard chmod and dev-key read on iOS | Modify: `lib/theme/user_tokens.dart`, `lib/services/storage_service.dart` | `cd ui/flutter_ui && flutter analyze && flutter test test/core/` | Process.run throws on iOS | chmod skipped on iOS; _tryReadDevKeyFile returns null on iOS without filesystem access | Given isIosPlatform true; When chmod/dev-key helpers run; Then no Process call and null key |

## Self-Verification Checklist

- [ ] All tasks implemented and the verify commands pass
- [ ] Interface contracts satisfied exactly
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - only what the tasks specify
- [ ] Existing desktop tests still pass

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines of each verify command
3. **Deviations:** none or list with rationale
4. **Discovered issues:** any new problem found, with evidence

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; tests passing; gate tests untouched
- [ ] Interface contracts match exactly (signatures, types, paths)
- [ ] Conventions followed; no bugs, no security issues, no secret logging
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

Keep existing imports tidy: move dart:io usage behind conditional imports where web analysis would break. platform_open_native.dart already imports dart:io only for native; url_launcher works native only - keep the web conditional import intact.
