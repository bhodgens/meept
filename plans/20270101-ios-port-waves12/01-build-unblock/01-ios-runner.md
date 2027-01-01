# iOS Runner, Info.plist, Deep Link - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 01)
- **Scope:** Create the iOS runner project (B1), set bundle id/display name/usage strings (B8), and implement the meept:// deep link channel for iOS (B7).
- **Dependencies:** 00T gate
- **Estimated Context:** 35K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Budget exceptions:** `flutter build ios --no-codesign` first run 10-20m (pod install)
- **Concurrency Group:** A

## Goal

Give ui/flutter_ui a real iOS target that builds unsigned, carries the bundle id com.meept.ui, shows the name "meept", declares microphone/speech usage strings, registers the meept URL scheme, and answers the Dart `com.meept/deep_link` channel with initialLink/onDeepLink.

## Context

Run `flutter create --platforms=ios --org com.meept .` inside `ui/flutter_ui` (Flutter 3.50.1). That creates `ios/` with Runner, RunnerTests, RunnerUITests, AppDelegate, Info.plist. Then patch the project settings and plist. The Dart side already exists: `lib/core/deep_link.dart:39` channel `com.meept/deep_link`, `:188` invokes `initialLink`; the macOS reference implementation is `macos/Runner/DeepLinkChannel.swift`. Do not touch lib/ files outside the deep link channel wiring in AppDelegate/Swift.

## Verified Anchors

- `ui/flutter_ui/lib/core/deep_link.dart:39` MethodChannel `com.meept/deep_link` - `:188` invokeMethod `initialLink` - `ui/flutter_ui/macos/Runner/DeepLinkChannel.swift` macOS reference - `ui/flutter_ui/macos/Runner/Info.plist` URL scheme + usage strings reference - `ui/flutter_ui/ios/` does not exist yet (verified)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// ios/Runner/AppDelegate.swift
// channel com.meept/deep_link: method initialLink returns pending/launch URL string;
// incoming URLs via application(_:open:options:) or scene openURLContexts invoke onDeepLink(String)
```

### What This Leaf Consumes

- C1 platform predicate is owned by leaf 02; do not create it here
- Dart channel contract is frozen by `lib/core/deep_link.dart`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Generate the iOS runner | `cd ui/flutter_ui && flutter create --platforms=ios --org com.meept .` | `ls ui/flutter_ui/ios/Runner.xcodeproj` | directory absent | ios project files exist | Given clean repo; When create runs; Then ios/ exists and `flutter pub get` still passes |
| T2 | Set bundle id, display name, usage strings, URL scheme | Modify: `ios/Runner.xcodeproj/project.pbxproj`, `ios/Runner/Info.plist` | `grep -c "com.meept.ui" ios/Runner.xcodeproj/project.pbxproj` | default bundle id com.meept.meeptUi | PRODUCT_BUNDLE_IDENTIFIER com.meept.ui on Runner (and tests), CFBundleDisplayName meept, NSMicrophoneUsageDescription, NSSpeechRecognitionUsageDescription, CFBundleURLTypes meept | Given Info.plist read; When plist parsed; Then all keys present |
| T3 | iOS deep link bridge | Modify: `ios/Runner/AppDelegate.swift` (and SceneDelegate if generated) | `cd ui/flutter_ui && flutter analyze` | channel returns nothing | Swift compiles; method initialLink + onDeepLink implemented per macOS reference | Given a meept:// URL launch; When channel initialLink is called; Then the URL string is returned and later URLs arrive as onDeepLink |
| T4 | Unsigned iOS build succeeds | run build | `cd ui/flutter_ui && flutter build ios --no-codesign` | build not attempted | exit 0, Runner.app produced | Given Xcode 26.2 host; When build ios --no-codesign runs; Then exit 0 |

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

Do not set up signing; --no-codesign only. Keep the generated iOS files as Flutter created them except the listed edits. `ios/Pods` and build output are gitignored by the generated ios/.gitignore.
