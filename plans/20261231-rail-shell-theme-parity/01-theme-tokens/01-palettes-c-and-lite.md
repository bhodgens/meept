# Palettes C and meept-lite - registry, Dart mirror, docs

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** tokens.json5 meept/meept-clean = C, new variant meept-lite = B; Dart mirror; variant-list tests; theming docs; llms regen
- **Dependencies:** 00T-token-gate
- **Estimated Context:** 30K
- **Budget:** wall 25m | tool calls 90 | thinking tier low
- **Budget exceptions:** `go run ./cmd/llmdoc` + `make docs-check` (~60s)
- **Concurrency Group:** G1

## Goal

Apply palette C to `meept` and `meept-clean`, add variant `meept-lite` with palette B in the Go registry, the Dart mirror and the docs. Lift the `theme_gate_pending` tag on the gate tests.

## Context

Values are frozen in `../master.md` C1 and C2. `meept-clean` must stay byte-identical to `meept`. The Dart mirror is hand-written and parity-tested. Adding a variant is data-driven on the Go side.

## Verified Anchors

- theme/tokens.json5:47-78 meept, :87-107 meept-clean
- theme/tokens_test.go:111 expected variant order
- theme/tokens_gate_test.go:24 wantVariants
- ui/flutter_ui/lib/theme/tokens_data.dart meept + meept-clean blocks
- docs/configuration/theming.md
- docs/generated/llms-readme-full.txt (regenerated)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
tokens.json5 variants: meept (C1), meept-clean (C1), meept-lite (C2)
```

### What This Leaf Consumes

master.md C1, C2; gate tests from 00T

## Tasks

| T1 | Rewrite meept and meept-clean to C1; insert meept-lite (C2) after meept-clean in file order | Modify: theme/tokens.json5 | `go test ./theme/ -run 'TestMeeptIsPaletteC|TestMeeptCleanDuplicatesMeept|TestNamesFileOrder'` | FAIL before | PASS | Given tokens.json5; When parsed; Then meept=C1, clean==meept, names[3]=meept-lite |
| T2 | Mirror the three variants in Dart | Modify: ui/flutter_ui/lib/theme/tokens_data.dart | `cd ui/flutter_ui && flutter test test/theme/tokens_data_parity_test.dart` | PASS | Given mirror; When parsed; Then 12 variants match tokens.json5 |
| T3 | Update variant-count tests to 12 and lift gate tag | Modify: theme/tokens_test.go, theme/tokens_gate_test.go | `go test ./theme/ -count=1` | PASS | Given list tests; When run; Then green |
| T4 | Update theming doc + regenerate llms doc | Modify: docs/configuration/theming.md; Run: `go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt` | `make docs-check` | PASS | Given docs; When checked; Then green |

## Self-Verification Checklist

- [ ] `go test ./theme/ -count=1` passes
- [ ] `flutter test test/theme` parity tests pass
- [ ] `make docs-check` passes
- [ ] The `theme_gate_pending` build tag lines are removed from the gate test files

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Hex values match C1/C2 byte-for-byte
- [ ] meept-lite is at index 3 in file order
- [ ] No other variant changed

Output: APPROVED or specific gaps with file + line references.

