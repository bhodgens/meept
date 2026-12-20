# Leaf 04-02 — Dart token copy and Flutter default flip

## DISPATCH INSTRUCTION

Implementer: mirror the `meept` variant into the Flutter token const and make it
the Flutter startup default. Do NOT commit. Do NOT run `git add`.

Parent: `orchestrator.md` (branch 04)
Scope: `ui/flutter_ui/lib/theme/tokens_data.dart`,
`ui/flutter_ui/lib/theme/app_palette.dart`, `ui/flutter_ui/lib/main.dart`.
Dependencies: leaf 04-01 (the Go variant must exist first).
Estimated context: 35K.

## Goal

Give the Flutter client the same 10 variants, byte-identical to the Go token
file, with `meept` as the startup fallback.

## Meta

- Parent: `orchestrator.md` (branch 04)
- Scope: 3 files.
- Dependencies: leaf 04-01.
- Estimated context: 35K.

**Budget:** 20 min wall | 60 tool calls | thinking tier: low | gate exception:
`flutter test test/theme` ~20 s.

## Tasks

### 1. Copy the variant

`ui/flutter_ui/lib/theme/tokens_data.dart` is the const mirror of
`theme/tokens.json5` (see its header comment). Add the `meept` map with the same
18 roles and the same two differences. Copy values from the Go file, do not retype
from memory.

### 2. Fallback

- `app_palette.dart`: the unknown-name fallback currently resolves to a fixed
  variant. Point it at `meept` so an unset or unknown theme lands on the house
  palette.
- `main.dart` `initStoredTheme()`: the legacy `theme` key fallback and the
  `initialThemeName` default must resolve to `meept`.

### 3. Parity check

`test/theme/` already asserts the Dart const matches the Go file (theme tree
leaf 04/05). Confirm that test runs against 10 variants and still passes; if it
compares counts, bump the count there too and say so in the report.

## Interface Contract

Exposes the `meept` entry in `kTokensData` and the `AppPalette` fallback. Existing
variant names and values are untouched.

## Self-Verification Checklist

- [ ] `flutter analyze` clean.
- [ ] `flutter test test/theme` green.
- [ ] `grep -c "'#'" tokens_data.dart` sanity: 10 variants x 18 roles.
- [ ] Startup with no stored theme renders `meept`.
- [ ] `cyberpunk` block diff is zero.

## Review Checklist

- [ ] Values match the Go file byte for byte.
- [ ] Fallback pointed at `meept` in both places.
- [ ] No new hard-coded variant name list (the registry guard covers it).
- [ ] Existing variants unchanged.

## Do NOT commit
