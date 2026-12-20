# Branch 04 — House variant as the default theme

## DISPATCH INSTRUCTION

Branch orchestrator for the new default theme variant. Read `../master.md`
first, then execute the Dispatch Protocol. Review children in-session as the
main model. Commit only after review passes.

Parent: `../master.md` (root)
Scope: one new palette variant, and making it the shipped default.
Dependencies: root test gate `../00T-gui-test-gate.md`.
Estimated context: 40K.

**Budget:** 20 min wall (orchestrator waits) | 35 tool calls | thinking tier: full

## Goal

Add one palette variant that carries the pre-theme GUI motif (orange `#FF6600`
on black, green `#00FFAA` for positive state) with no blue role anywhere, and
make it the default for both clients.

Critical fact established before authoring: the pre-theme `CyberpunkColors`
constants are byte-identical to today's `cyberpunk` variant. Verified at
`2d6124d12^:ui/flutter_ui/lib/theme/colors.dart`:

```
black #000000  darkGray #1A1A1A  midGray #2A2A2A  lightGray #333333
veryLightGray #E0E0E0  orangePrimary #FF6600  orangeBright #FF8800
orangeDark #CC5500  orangeGlow #FFAA33  orangeAccent #FF9933
greenSuccess #00FFAA  redAlert #FF3366  yellowWarning #FFCC00
blueInfo #3399FF  terminalGreen #33FF33  terminalAmber #FFB000
```

So this branch does NOT re-create the original palette: `cyberpunk` already IS
it. The new variant exists to differ in exactly one way that matters to the
owner: the `info` role stops being blue. Everything else is copied verbatim from
`cyberpunk` so the look is the pre-theme look.

## Interface Contracts

Master contracts apply. Branch-specific contract:

### GUI-C6: House variant

```json5
"meept": {
  // every role copied verbatim from "cyberpunk" except:
  "info": "#FFAA33",   // was #3399FF (blueInfo). #FFAA33 is cyberpunk's
                       // original orangeGlow, so the motif stays orange+green.
  // textMuted raised from #6B7280 to #8A93A3 for 4.5:1 on black and surface
  // (measured: #6B7280 is 4.34:1 on black, 3.60:1 on surface).
}
```

Rules:

- Variant name: `meept`. Lowercase, matches the user-theme name regex
  `^[a-z0-9][a-z0-9-]{0,31}$` enforced by `theme/user.go`.
- Exactly 18 roles, the frozen set in `theme.FrozenRoles`.
- No role may be blue-ish. `info` is the only role that changes relative to
  `cyberpunk`; `error` stays `#FF3366` (rose, not blue).
- Default flip: `rendering.ui_theme` default becomes `meept` in Go, in the
  shipped `config/meept.json5`, and in the Flutter startup fallback.
- `cyberpunk` stays available and unchanged, so a user on it sees no change.
- `TestVariantSet` in `theme/tokens_gate_test.go` currently pins exactly 9
  variants. It must be updated to 10 in the same commit that adds the variant,
  or the Go suite fails.

## Child Index

| # | document | kind | depends on |
|---|---|---|---|
| 01 | `01-go-default-variant.md` | leaf | 00T gate |
| 02 | `02-dart-default-variant.md` | leaf | 01 (tokens must exist first) |

## Dispatch Protocol

1. Confirm the root gate reports `TESTS_VALIDATED`.
2. Wave 5: dispatch `01` alone. It owns `theme/tokens.json5`,
   `theme/tokens_gate_test.go`, `internal/tui/config.go` and `config/meept.json5`.
3. Wave 6: dispatch `02`. It mirrors the variant into
   `ui/flutter_ui/lib/theme/tokens_data.dart` and flips the Flutter default.
   It must run after 01 so the Dart copy matches a real Go variant.
4. Review each in-session: parse the tokens file, run the Go theme suites, run the
   Flutter theme tier, and confirm the default flip by reading the resolved
   config rather than by eye.
5. Commit after review, staging exact paths. Update both tracking tables.

**Do NOT commit for implementers.**

## Review Checklist

- [ ] `theme/tokens.json5` carries 10 variants, all with 18 roles.
- [ ] `meept` differs from `cyberpunk` only in `info` and `textMuted`.
- [ ] `TestVariantSet` updated to 10 and passing.
- [ ] `TestNoHardcodedVariantLists` still passes (no new hard-coded lists).
- [ ] Go default is `meept`; `config/meept.json5` ships `meept`.
- [ ] Flutter `kTokensData` carries the same 10, byte-identical values.
- [ ] `cyberpunk` untouched (diff shows zero changes in that block).
- [ ] Docs table updated in `docs/workflows/theming.md`.

## Coding Conventions

Inherited from `../master.md`. Additional: JSON5 comment style follows the
existing `acid` and `ember` blocks in `theme/tokens.json5` (a one-line header
explaining the scheme, then the role map).

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 01 go default variant | PENDING | — | — |
| 02 dart default variant | PENDING | — | — |

## Execution Budgets

| leaf | wall (p50) | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 01 | 25 min | 80 | full | `go test ./theme/... ./internal/tui/...` ~40 s |
| 02 | 20 min | 60 | low | `flutter test test/theme` ~20 s |

Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `go build ./...`
2. `go test ./theme/... ./internal/tui/... ./internal/models/... -count=1`
3. `cd ui/flutter_ui && flutter test test/theme`
4. Start the daemon with a fresh home dir and confirm the resolved
   `rendering.ui_theme` is `meept`.
5. Confirm the TUI `/theme` picker lists 10 entries and applying `meept`
   repaints without restart (C7 live swap).
6. Confirm no blue appears on any surface at `meept` (visual check of the four
   shell regions).

## Test Gate

Gate owned by the root: `../00T-gui-test-gate.md`. This branch adds rows to
`gui_accent_law_test.dart` and relies on the existing Go pins.

| feature | gate test | status |
|---|---|---|
| variant registered | `theme.TestVariantSet` (10) | PENDING |
| dart token copy parity | existing `test/theme/` parity tier | PENDING |
| no blue in house variant | `TestHouseVariantHasNoBlue` | PENDING |
| default resolution | `TestDefaultVariantIsMeept` | PENDING |

## Open Questions

- Variant name `meept` is an assumption. Alternates: `void`, `original`.
  Renaming after the tokens file lands is a one-line change in two files, so this
  is cheap to correct.
- `info` value `#FFAA33` (amber-orange) is chosen so `info` stays distinguishable
  from `secondary` green. The alternative is `info = #00FFAA`, which collapses
  info into success. Say so if you prefer that.
