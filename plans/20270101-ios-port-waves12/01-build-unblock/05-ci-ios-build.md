# CI iOS Unsigned Build Job - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 01)
- **Scope:** Add a macOS CI job that runs flutter analyze, flutter test, and flutter build ios --no-codesign.
- **Dependencies:** 01-ios-runner, 02-flutter-platform-gates
- **Estimated Context:** 15K
- **Budget:** wall 10m | tool calls 40 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Make the iOS build a CI gate: a macOS runner job that installs Flutter 3.50.1, gets packages, runs analyze and tests, then builds the iOS app unsigned.

## Context

Existing Dart CI lives in `.github/workflows/code-quality.yml` job `e2e-gui` (around lines 264-300): ubuntu, subosito/flutter-action@v2 with flutter-version 3.50.1, `cd ui/flutter_ui && flutter pub get`, then make targets. The iOS job needs runs-on: macos-latest (Xcode preinstalled) and `flutter build ios --no-codesign`. Read the existing job for version pins and cache settings and stay consistent.

## Verified Anchors

- `.github/workflows/code-quality.yml:264-300` existing flutter steps and version pin - `ui/flutter_ui/pubspec.yaml` + `pubspec.lock` (leaf 02 adds url_launcher) - `ui/flutter_ui/ios/` (leaf 01)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
# new job in code-quality.yml (or new .github/workflows/ios.yml): ios-build
# runs-on: macos-latest
# steps: checkout, subosito/flutter-action@v2 (3.50.1, cache), flutter pub get, flutter analyze, flutter test, flutter build ios --no-codesign
```

### What This Leaf Consumes

- none (consumes leaf 01 and 02 outputs)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add the ios-build job | Modify: `.github/workflows/code-quality.yml` (append job) or create `.github/workflows/ios.yml` | `python3 -c "import yaml; yaml.safe_load(open('.github/workflows/ios.yml'))"` | job absent | YAML parses; job has steps checkout, flutter-action 3.50.1, pub get, analyze, test, build ios --no-codesign | Given workflow file; When parsed; Then job ios-build exists with runs-on macos-latest |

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

Keep the job independent of Go steps. Do not reference Apple certificates or provisioning in this tree.
