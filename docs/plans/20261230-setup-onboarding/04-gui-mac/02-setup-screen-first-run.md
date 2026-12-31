# Flutter Setup Screen and First-Run Gate - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** The setup settings section and the first-run routing when setup
  is incomplete.
- **Dependencies:** 01-sdk-setup-client.md
- **Estimated Context:** 90K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Give the macOS GUI a structured setup flow: status, model source/provider
choice, credential entry (write-only), exposure with the hosted.meept.dev
option, plan preview, apply progress, verify result, and device pairing.
When `setup/status` reports `complete: false` after pairing, the app opens
the setup screen.

## Context

- Settings feature: `ui/flutter_ui/lib/features/settings/` (`settings_page.dart`,
  `settings_hub.dart`, `settings_daemon_sections.dart`).
- Raw models.json5 row lives at
  `settings_daemon_sections.dart:77-90`; keep it as an advanced entry.
- Pairing gate: `ui/flutter_ui/lib/features/pairing/pairing_gate.dart`.
- Theme: orange palette, Material 2 (`useMaterial3: false`); all text
  lowercase.
- Platform rule: no top-level `dart:io` without `kIsWeb`.

## Verified Anchors

- `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:77` -
  `files-models` row.
- `ui/flutter_ui/lib/features/settings/settings_hub.dart` - section/topic
  model.
- `ui/flutter_ui/lib/features/pairing/pairing_gate.dart:27` - `PairingGate`.
- `ui/flutter_ui/lib/services/sdk_client.dart` - setup methods (leaf 01).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `ui/flutter_ui/lib/features/settings/setup_section.dart` (new widget
  `SetupSection`) registered as a settings section "setup".
- First-run check in `main.dart` (or the post-pair callback): call
  `setupStatus()`; when `complete == false` open `SetupSection` as the
  landing view.

### What This Leaf Consumes

- SDK methods from leaf 01; C4 JSON shapes.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Setup section UI | Create `ui/flutter_ui/lib/features/settings/setup_section.dart`; modify `settings_page.dart` or `settings_hub.dart` | `cd ui/flutter_ui && flutter analyze lib/features/settings` | widget missing | no errors | Renders status, model source choices with size, provider list, credential field (obscured, cleared after submit), exposure with hosted.meept.dev option, plan preview, apply, verify |
| T2 | First-run routing | Modify `ui/flutter_ui/lib/main.dart` and the post-pair path | `flutter test test/e2e/setup_screen_test.dart` | gate RED | GREEN | Given status `complete: false`; Then the app lands on the setup section; Given `complete: true`; Then normal landing view |
| T3 | Credential hygiene | Modify `setup_section.dart` | same | gate RED | GREEN | After submit the controller clears the text and no widget tree text contains the key; the response is not stored beyond `present/last4` |

## Self-Verification Checklist

- [ ] `flutter analyze` clean on touched files
- [ ] `flutter test test/e2e/setup_screen_test.dart` passes
- [ ] `make e2e-affected-area AREA=gui-flows` passes
- [ ] No `dart:io` top-level import
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Uses only setup SDK methods (no raw config endpoints)
- [ ] Secret never stored or displayed after submit
- [ ] First-run routing does not block a working instance
- [ ] Lowercase UI text; orange theme consistent

Output: APPROVED or gaps with file:line.

## Notes

- If `setupStatus()` fails (daemon down), do not force the setup screen;
  show the existing connection error path.
- Leave the raw `models.json5` row in place and label it advanced.
