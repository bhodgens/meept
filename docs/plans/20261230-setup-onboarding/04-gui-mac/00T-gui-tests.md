# GUI Setup Test Gate - Test Leaf

> **For the test implementer:** You write tests ONLY. No implementation.
> Tests must fail RED for missing-implementation reasons. Do NOT commit.
> Do NOT run git add.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Dart tests for the setup SDK methods and setup screen.
- **Dependencies:** 02-api COMPLETE.
- **Estimated Context:** 40K
- **Budget:** wall [15m] | tool calls [60] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Author `ui/flutter_ui/test/e2e/setup_screen_test.dart` with a fake SDK (or
fake HTTP client) that returns setup status/catalog/plan/apply/verify JSON
matching the frozen shapes.

## Context

- Existing Dart e2e tests: `ui/flutter_ui/test/e2e/`.
- SDK: `ui/flutter_ui/lib/services/sdk_client.dart` (`_get` helper pattern
  at :2122).
- JSON shapes: `docs/plans/2026-12-30-setup-onboarding-design.md` section
  3.5 and `internal/setup/response.go` (branch 02).

## Verified Anchors

- `ui/flutter_ui/lib/services/sdk_client.dart:2122` - `getDefaultModel`.
- `ui/flutter_ui/test/e2e/` - test conventions.
- `ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:77` -
  current raw models.json5 row.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test file `ui/flutter_ui/test/e2e/setup_screen_test.dart`:

- status incomplete renders the setup entry;
- catalog lists at least one model source with a size;
- credential PUT call carries the key and the widget never displays or
  stores it after submit;
- plan preview shows changed steps with `***` for secrets;
- verify result renders ok.

### What This Leaf Consumes

- C4 JSON shapes; SDK methods from leaf 01.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Widget tests | Create `ui/flutter_ui/test/e2e/setup_screen_test.dart` | `cd ui/flutter_ui && flutter test test/e2e/setup_screen_test.dart` | missing widget/SDK methods | GREEN | Given a fake client returning incomplete status; When the settings screen opens; Then the setup section is visible and shows "incomplete"; When a key is submitted; Then no widget text contains the key |

## Self-Verification Checklist

- [ ] Test file compiles and fails RED on a missing symbol
- [ ] No real network calls; fakes only
- [ ] No implementation code written

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Tests assert behavior, not private widget internals
- [ ] Key never asserted as visible text
- [ ] Naming matches existing e2e tests

Output: APPROVED or gaps with file:line.

## Notes

- If existing e2e tests inject a fake `SdkClient` via provider overrides,
  follow that pattern.
