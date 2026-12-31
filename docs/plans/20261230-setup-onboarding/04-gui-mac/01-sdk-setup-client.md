# Flutter Setup SDK Client - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Add typed setup API methods and models to the Flutter SDK.
- **Dependencies:** 00T-gui-tests.md validated
- **Estimated Context:** 70K
- **Budget:** wall [20m] | tool calls [80] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Expose `/api/v1/setup/*` in `sdk_client.dart` with typed models matching the
frozen JSON shapes so the setup screen never builds raw maps.

## Context

- `ui/flutter_ui/lib/services/sdk_client.dart` holds `SdkClient` with `_get`
  style helpers (see `getDefaultModel` at :2122).
- Models live in `ui/flutter_ui/lib/models/api_models.dart` (`@freezed`);
  run `dart run build_runner build --delete-conflicting-outputs` after
  changes.
- JSON shapes: design section 3.5 and `internal/setup/response.go`.

## Verified Anchors

- `ui/flutter_ui/lib/services/sdk_client.dart:2122` - `getDefaultModel`.
- `ui/flutter_ui/lib/models/api_models.dart` - freezed models.
- `ui/flutter_ui/lib/services/sdk_client.dart` - `_get`/post helpers.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
Future<Map<String, dynamic>> setupStatus();
Future<Map<String, dynamic>> setupCatalog();
Future<Map<String, dynamic>> setupPlan(Map<String, dynamic> options);
Future<Map<String, dynamic>> setupApply(String planId);
Future<Map<String, dynamic>> setupRun(String runId);
Future<Map<String, dynamic>> setupVerify();
Future<Map<String, dynamic>> setupCredentialGet(String provider);
Future<Map<String, dynamic>> setupCredentialPut(String provider, String apiKey);
Future<Map<String, dynamic>> setupCredentialDelete(String provider);
Future<Map<String, dynamic>> setupPairCode();
Future<Map<String, dynamic>> setupDevices();
Future<Map<String, dynamic>> setupRevokeDevice(String id);
```

### What This Leaf Consumes

- C4 endpoint list.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | SDK methods | Modify `ui/flutter_ui/lib/services/sdk_client.dart` | `cd ui/flutter_ui && flutter analyze lib/services/sdk_client.dart` | methods missing | no errors | Each method calls the right path/method with the existing auth header; 202 responses expose `run_id` |
| T2 | Typed models (optional thin wrappers) | Modify `ui/flutter_ui/lib/models/api_models.dart`; run build_runner | `dart run build_runner build --delete-conflicting-outputs` | gate RED | GREEN | Models deserialize the snake_case fields used by the setup screen |

## Self-Verification Checklist

- [ ] `flutter analyze` clean on touched files
- [ ] `flutter test test/e2e/setup_screen_test.dart` passes once leaf 02 lands
- [ ] No secret logged from SDK methods
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Paths and verbs match C4 exactly
- [ ] Method naming matches ticket (camelCase)
- [ ] build_runner output committed with the model change

Output: APPROVED or gaps with file:line.

## Notes

- Keep methods on `SdkClient`; do not add a second HTTP client.
