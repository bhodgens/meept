# Token gate - RED tests for palettes C, B and derived tiers

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Tests only: pin palette C for meept/meept-clean, palette B for meept-lite, the derive helper, the lite client colours
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall 20m | tool calls 80 | thinking tier full
- **Budget exceptions:** `go test ./theme/` (~10s)
- **Concurrency Group:** G0

## Goal

Write failing Go tests in `theme/` and Dart tests in `ui/flutter_ui/test/theme/` that pin the frozen values C1, C2 and C3 from `../master.md`. No implementation code.

## Context

Repo: /Users/caimlas/git/meept. Go theme package holds the 19-role registry; the Dart mirror is hand-copied and parity-tested. The values live in `theme/tokens.json5`; their shape is documented in `../master.md` C1-C3.
Gate parking: if committing RED Go tests trips a hook, wrap them with `//go:build theme_gate_pending` (directive before `package`); leaf 01-01/01-02 lifts the tag.

## Verified Anchors

- theme/tokens.json5 - registry (meept at :47, meept-clean at :87)
- theme/tokens_test.go:111 - TestNamesFileOrder expected variant list (11 names)
- theme/tokens_gate_test.go:24-29 - wantVariants (11)
- theme/tokens_gate_test.go:33-52 - TestMeeptCleanDuplicatesMeept
- ui/flutter_ui/test/theme/tokens_data_parity_test.dart - Dart mirror parity
- ui/flutter_ui/test/theme/house_variant_test.dart - house colour pins
- internal/sharedclient/colors.go:9-19 - meept-lite 256-colour consts

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Go tests added:
- theme/tokens_gate_test.go: TestMeeptIsPaletteC, TestMeeptLiteIsPaletteB
- theme/derive_test.go: TestDeriveTier
Dart tests added:
- ui/flutter_ui/test/theme/derive_tiers_test.dart
```

### What This Leaf Consumes

- master.md C1, C2, C3

## Tasks

| T1 | Pin meept = C1 in tokens.json5 and the Dart mirror | Modify: theme/tokens_gate_test.go; Create: theme/palette_choice_test.go | `go test ./theme/ -run 'TestMeeptIsPaletteC'` | FAIL: meept.surface = #0E0E10 after impl; today #1A1A1A | PASS | Given tokens.json5; When parsed; Then meept equals the C1 table |
| T2 | Pin meept-clean byte-equal to meept and meept-lite = C2 | Modify: theme/tokens_gate_test.go; Create: theme/meept_lite_test.go | `go test ./theme/ -run 'TestMeeptLiteIsPaletteB|TestVariantSet'` | FAIL: no meept-lite variant yet | PASS | Given tokens.json5; When parsed; Then 12 variants and meept-lite equals C2 |
| T3 | Pin DeriveTier for dim and ruleStrong | Create: theme/derive_test.go | `go test ./theme/ -run TestDeriveTier` | FAIL: DeriveTier undefined | PASS | Given mix formulas; When DeriveTier called; Then dim(#8A8F98 over #0E0E10) = #52555B and unknown role returns false |
| T4 | Dart mirror pins | Create: ui/flutter_ui/test/theme/derive_tiers_test.dart | `cd ui/flutter_ui && flutter test test/theme/derive_tiers_test.dart` | FAIL: derive_tiers.dart missing | PASS | Given C roles; When deriveTier called; Then dim = #52555B |

## Self-Verification Checklist

- [ ] Every test fails RED for a missing-symbol or wrong-value reason
- [ ] No implementation code written
- [ ] Tests named exactly as in the matrix

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Gate tests assert exact hex literals from C1/C2/C3
- [ ] No implementation leaked into this leaf

Output: APPROVED or specific gaps with file + line references.

