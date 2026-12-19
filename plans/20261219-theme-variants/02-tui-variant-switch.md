# TUI Variant Switch - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate tests from
> 00TG-go-gate-tests.md already exist and are committed; make them pass.
> Do NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit. Do
> NOT run git add. Do NOT use read_file on existing source files — explore
> with search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Make the two sub-package palette bridges honor the configured
  theme variant instead of hard-pinning cyberpunk; wire SetVariant at startup.
- **Dependencies:** 00TG, 01 (backgroundTint role + Names exist)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking low
  (MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts.)
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Fix the live consistency defect: with `rendering.ui_theme: midnight`, the
parent tui package and viz switch palettes but `internal/tui/models` and
`internal/tui/components/palette` keep rendering cyberpunk because their
`loadRoles()` resolves `theme.FrozenVariants[0]`. After this leaf every Go
palette consumer follows the config value, closing R5 for the TUI.

## Context

- `internal/tui/models/palette_bridge.go:27-41` — sync.Once loadRoles pinned
  to FrozenVariants[0]; roleHex/paletteColor/paletteHex read roleMap.
- `internal/tui/components/palette/bridge.go:23-37` — identical pattern.
- `internal/tui/app.go:312-321` — NewApp already calls
  `SetPalette(clientConfig.Rendering.UITheme)` and `viz.SetPalette(...)`.
  Add the two bridge calls beside them (import path: models is already
  imported by app.go's package graph; components/palette bridge is package
  `palette`).
- SetVariant is called at startup today, and again per live swap by leaf 06
  (contract C7, tui.ApplyTheme). The sync.Once that guards token PARSING can
  stay; the active-variant selection must become a mutex-guarded variable
  (or atomic.Value) so a later SetVariant re-points lookups without racing
  the program goroutine. Keep the never-panic fallback behavior intact.

## Verified Anchors

- internal/tui/models/palette_bridge.go:31-41 - loadRoles - FrozenVariants[0] pin to replace
- internal/tui/components/palette/bridge.go:23-37 - loadRoles - same
- internal/tui/app.go:312-321 - NewApp palette block - insertion point
- internal/tui/viz/colors.go:33-42 - SetPalette - the validation-error idiom to mirror
- theme/tokens.go - Names()/Parse - C1 API from leaf 01

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// package models
func SetVariant(name string) error
// package palette (internal/tui/components/palette)
func SetVariant(name string) error
// semantics: unknown name -> error listing valid variants (from
// theme tokens), role lookups keep prior state; success -> every
// paletteColor/paletteHex/Current() lookup resolves the named variant.
```

### What This Leaf Consumes

- C1 Names - `theme.Parse` + map keys (leaf 01)
- C2 semantics as pinned in master.md

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | models bridge SetVariant | Modify: internal/tui/models/palette_bridge.go | `go test ./internal/tui/models/ -run TestSetVariant` | SetVariant undefined | pass | Given SetVariant("dracula"); Then paletteColor("primary") == dracula.primary hex |
| T2 | components/palette bridge SetVariant | Modify: internal/tui/components/palette/bridge.go | `go test ./internal/tui/components/palette/ -run TestSetVariant` | same | pass | same, in that package |
| T3 | Wire at startup | Modify: internal/tui/app.go (lines ~312-321 only) | `go build ./... && go test ./internal/tui/ -run TestApp_Init` | n/a | pass | Given ui_theme midnight in client config; Then NewApp leaves both bridges on midnight |
| T4 | viz validation uses registry | Modify: internal/tui/viz/colors.go (slices.Contains(FrozenVariants...) -> parsed Names) | `go test ./internal/tui/viz/` | n/a | pass | Given a 9th file-only variant; Then viz.SetPalette accepts it |

T3 detail: call order in NewApp — `SetPalette` (parent), `viz.SetPalette`,
`models.SetVariant`, `palette.SetVariant`, all with the same non-fatal
warn/debug logging pattern already there. A failing variant name must not
abort startup.

T4 detail: viz currently rejects names outside theme.FrozenVariants
(internal/tui/viz/colors.go:38). Validate against `theme.Parse(theme.TokensJSON5)`
keys instead so a file-added variant is accepted everywhere with zero code edits.

## Self-Verification Checklist

- [ ] All four tasks green; gate tests untouched
- [ ] Fallback behavior preserved: malformed tokens -> cyberpunk literals, never panic
- [ ] No changes to the three other bridges' exported API beyond C2
- [ ] gofmt clean; `go build ./...` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [commands; tails]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Both bridges + viz now resolve the configured variant (grep: no
      remaining FrozenVariants[0] role pin outside fallback paths)
- [ ] SetVariant thread-safety story is sound for startup-only use
- [ ] app.go diff is confined to the palette block (03 will touch app.go
      later; keep this edit minimal and committed before 03 dispatches)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do NOT rebuild styles or force repaints here — that is leaf 06's job
  (C7). This leaf only makes the bridges re-pointable and correct.
