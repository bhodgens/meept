# Branch 01 - Theme tokens (C house, B meept-lite, derived tiers)

## Meta

- Parent: `../master.md`
- Kind: code branch (Go theme package + Dart mirror + Go lite client)
- Goal: palette C becomes `meept`/`meept-clean`, new variant `meept-lite`
  carries palette B, the derived-tier helper exists in Go and Dart, and the
  meept-lite client colours follow B.
- Dependencies: none. Every other branch reads palette C.

## Interface Contracts

C1, C2, C3 from `../master.md` are the frozen values for this branch.

### What This Branch Exposes

- `theme.DeriveTier(role string, tokens map[string]string) (string, bool)`
  (roles: `dim`, `ruleStrong`)
- `ui/flutter_ui/lib/theme/derive_tiers.dart`:
  `String? deriveTier(String role, Map<String, String> roles)`
- tokens.json5 variants: `meept` (C), `meept-clean` (C twin), `meept-lite` (B)

### What This Branch Consumes

- Nothing from other branches.

## Child Index

| Child | Type | Scope | Deps | Group | Context |
|---|---|---|---|---|---|
| `00T-token-gate.md` | gate | RED Go + Dart tests for C1, C2, C3 | none | G0 | 25K |
| `01-palettes-c-and-lite.md` | leaf | tokens.json5, Dart mirror, tests, docs | 00T | G1 | 30K |
| `02-derived-tier-helper.md` | leaf | theme/derive.go + Dart derive + tests | 01 | G2 | 25K |
| `03-lite-client-colors.md` | leaf | internal/sharedclient/colors.go + test | 00T | G1 | 15K |

G1 (01 and 03) is file-disjoint and runs in parallel after the gate.

## Dispatch Protocol

Run 00T first; validate each returned test against the Test Gate matrix. Then
dispatch G1 in one `delegate_task` call with two tasks. Then dispatch 02.
Review every return in-session (read the diff, run the verify commands). If a
RED test file cannot be committed because a hook compiles it, park it under the
`theme_gate_pending` build tag per master C9; leaf 01/02 lifts the tag.

Brief every child: work only in the worktree path; do NOT commit; do NOT run
git add; report files touched, verify output, deviations, and a `Discovered
issues` section.

## Coding Conventions

- Go: gofmt; table-driven tests; no literal hex outside `theme/` and tests.
- Dart: `dart format`; mirror Go values byte-for-byte.
- Comments: state the frozen value and the tree date (2026-12-31).

## Test Gate

| Feature | Unit test | e2e | Status |
|---|---|---|---|
| R1 meept/meept-clean = C | `theme/tokens_gate_test.go::TestMeeptIsPaletteC` | `make docs-check` | PENDING |
| R2 meept-lite = B | `theme/tokens_gate_test.go::TestMeeptLiteIsPaletteB` + `TestVariantSet` 12 rows | - | PENDING |
| R3 derive | `theme/derive_test.go` (dim/ruleStrong/mix/false cases) + `test/theme/derive_tiers_test.dart` | - | PENDING |
| R2 client | `internal/sharedclient/colors_test.go` | - | PENDING |

## Completion Tracking Table

| Child | Status | Commit | Notes |
|---|---|---|---|
| 00T-token-gate | COMPLETE | 7b6b49586 | gate 4aa20750f |
| 01-palettes-c-and-lite | COMPLETE | 7b6b49586 | gate 4aa20750f |
| 02-derived-tier-helper | COMPLETE | 7b6b49586 | gate 4aa20750f |
| 03-lite-client-colors | COMPLETE | 7b6b49586 | gate 4aa20750f |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 00T-token-gate | 20m | 80 | full | `go test ./theme/` (~10s) |
| 01-palettes-c-and-lite | 25m | 90 | low | `go run ./cmd/llmdoc` + `make docs-check` (~60s) |
| 02-derived-tier-helper | 25m | 90 | full | `go test ./theme/` + one flutter test (~60s) |
| 03-lite-client-colors | 15m | 50 | low | `go test ./internal/sharedclient/` (~10s) |

Stall policy: no-progress watchdog; steer at 1.5x declared wall.

## Integration Test Plan

1. `go test ./theme/ ./internal/sharedclient/ -count=1`
2. `make docs-check`
3. `cd ui/flutter_ui && flutter test test/theme`
4. Script check: the 19 hex values of `meept` equal C1, `meept-clean` equals
   `meept`, `meept-lite` equals C2.

## Review Checklist

- [ ] C1/C2 hex tables match byte-for-byte
- [ ] 12 variants registered in file order (meept-lite after meept-clean)
- [ ] derive helper matches C3 with rounded half-up channels
- [ ] lite client 256-colour values are the nearest xterm-256 entry to B
- [ ] no gate weakened
