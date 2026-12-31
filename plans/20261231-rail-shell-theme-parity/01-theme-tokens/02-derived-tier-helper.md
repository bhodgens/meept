# Derived tier helper - Go and Dart

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** theme/derive.go + test; ui/flutter_ui/lib/theme/derive_tiers.dart + test
- **Dependencies:** 01-palettes-c-and-lite (for the pinned dim value)
- **Estimated Context:** 25K
- **Budget:** wall 25m | tool calls 90 | thinking tier full
- **Budget exceptions:** `go test ./theme/` (~10s) + one flutter test (~60s)
- **Concurrency Group:** G2

## Goal

Implement C3: `theme.DeriveTier(role, tokens)` and `deriveTier(role, roles)` computing `dim` and `ruleStrong` from the six neutral roles.

## Context

Rounding: each channel round(a*t + b*(1-t)) (half away from zero (round half up: .5 goes up)), clamp 0..255, output upper-case #RRGGBB. Roles: `dim` = mix(textMuted, surface, 0.55); `ruleStrong` = mix(border, surfaceAlt, 0.50). Any other role returns false/null. A palette missing a source role returns false/null.

## Verified Anchors

- theme/tokens.go:17-24 FrozenRoles (six neutrals among 19)
- theme/derive_test.go (from 00T)
- ui/flutter_ui/test/theme/derive_tiers_test.dart (from 00T)
- ui/flutter_ui/lib/theme/tokens_data.dart

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
func DeriveTier(role string, tokens map[string]string) (string, bool)
String? deriveTier(String role, Map<String, String> roles)
```

### What This Leaf Consumes

master.md C3

## Tasks

| T1 | Go helper | Create: theme/derive.go; Modify: theme/derive_test.go | `go test ./theme/ -run TestDeriveTier` | FAIL before | PASS | Given meept=C tokens; When DeriveTier("dim") ; Then #52555B,true |
| T2 | Dart mirror | Create: ui/flutter_ui/lib/theme/derive_tiers.dart; Modify: the dart test | `cd ui/flutter_ui && flutter test test/theme/derive_tiers_test.dart` | FAIL before | PASS | same values |
| T3 | Lift the gate tag on derive tests | Modify: theme/derive_test.go | `go test ./theme/ -count=1` | PASS | Given package; When tested; Then green |

## Self-Verification Checklist

- [ ] Both suites pass
- [ ] Go and Dart return identical strings for the meept/meept-lite/cyberpunk palettes
- [ ] Gate tag lines removed

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Formula matches C3 exactly
- [ ] No role other than dim/ruleStrong is derivable
- [ ] No literal palette values hard-coded in the helper

Output: APPROVED or specific gaps with file + line references.

