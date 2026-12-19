# User Theme File (Go) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate test
> `theme/user_gate_test.go` already exists and is committed; make it pass.
> Do NOT delete, skip, weaken, or rewrite it. Do NOT commit. Do NOT run git
> add. Do NOT use read_file on existing source files — explore with
> search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Load + merge `~/.meept/theme.json5` into the Go theme registry
  so the user invents arbitrary variants without touching repo code (R4).
- **Dependencies:** 01 (Parse/Names), 02 (bridges), 06 (ApplyTheme + app.go
  chain free); dispatch after 03 commits
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** E

## Goal

Today all variants live in the embedded file. Owner ruling (b): support a
user file with identical shape. `theme.Registry()` becomes THE source for
every Go consumer: built-ins from the embed merged with user variants,
user wins name collisions (logged). The TUI startup and the `/theme` picker
then list user variants for free — leaf 06's ApplyTheme chain and leaf 03's
picker both resolve names through the registry, so no other code changes.

## Context

- `theme/tokens.go` — Parse validates and returns `Tokens` (map variant ->
  roles). This leaf adds merge, keeping Parse itself unchanged otherwise.
- `theme/embed.go` — `TokensJSON5` embedded bytes (built-ins).
- `internal/tui/config.go` — client config lives in `~/.meept/`
  (LoadClientConfigPath resolves the dir) — reuse that dir resolution for
  the user theme path; grep for the helper, do not re-implement expansion.
- Consumers to re-point at the registry: `internal/tui/palette.go`
  (SetPalette token source), `viz/colors.go` (SetPalette validation),
  `models/palette_bridge.go` + `components/palette/bridge.go` (SetVariant /
  role lookups). All currently call `theme.Parse(theme.TokensJSON5)` — they
  switch to a once-initialized `theme.Registry()`.

## Verified Anchors

- theme/tokens.go:32-63 - Parse - merge builds on this
- theme/embed.go:1-11 - TokensJSON5 embed - built-in source
- internal/tui/palette.go:142 - SetPalette - token source -> Registry
- internal/tui/viz/colors.go:33-42 - SetPalette - validation source -> Registry
- internal/tui/config.go - client config dir resolution - reuse for ~/.meept path

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// package theme — C6 (Go side):
func LoadUser(dir string) (Tokens, error)   // dir = ~/.meept (injected for tests)
func Registry() Tokens                       // built-ins merged with user
//   first call parses embed + user file once (sync.Once), caches result;
//   malformed user file -> warn + built-ins only (never fatal);
//   user variant: same validation as Parse, user hexes override on collision.
```

### What This Leaf Consumes

- C1 Parse/Names (leaf 01) - exact
- C2/C7 setters (leaves 02/06) - names they accept now include user variants

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | LoadUser + merge | Create: theme/user.go; Test: theme/user_gate_test.go (exists) | `go test ./theme/ -run TestUserTheme` | undefined | pass | Given temp dir with valid + colliding + incomplete variants; Then merge rules C6 hold |
| T2 | Registry() accessor | Modify: theme/user.go (or tokens.go) | same + `go test ./theme/` | n/a | pass | Given no user file; Then Registry() == built-in Parse (zero-diff) |
| T3 | Re-point Go consumers | Modify: palette.go, viz/colors.go, models/palette_bridge.go, components/palette/bridge.go (token source -> Registry()) | `go test ./internal/tui/... && go build ./...` | n/a | pass | Given a user variant "mytheme"; Then SetPalette("mytheme") and all bridges accept it |
| T4 | Startup wiring + docs comment | Modify: internal/tui/app.go (Registry init before the palette block), internal/tui/config.go:50 comment | `go test ./internal/tui/ -run TestApp_Init` | n/a | pass | Given tui start with user file; Then picker (leaf 03) lists user variants |

## Self-Verification Checklist

- [ ] Gate test green without edits; zero-diff when file absent (T2)
- [ ] Malformed/incomplete user variants never break startup (warn + skip)
- [ ] No writes to ~/.meept (read-only feature)
- [ ] gofmt clean; `go build ./...` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [tails]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] C6 merge rules byte-for-byte (collision = user wins + warn; incomplete
      = skip + warn; absent = silent)
- [ ] Registry() initialization happens before first palette read in NewApp
- [ ] Built-in parity tests still pin the 9 repo variants (user file does not
      leak into them)
- [ ] Sync.Once + live-swap interaction sound (Registry immutable after init)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Keep `theme/tokens.json5` REQUIRED-baseline validation intact: cyberpunk/
  midnight/solarized must exist in the BUILT-IN file; a user file may shadow
  their hexes but cannot remove them.
- The user file is NOT mirrored to Flutter tokens_data.dart (parity test
  reads only the embedded file) — Flutter has its own loader, leaf 08.
