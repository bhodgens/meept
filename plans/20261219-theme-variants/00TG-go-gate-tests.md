# Go Gate Tests - Test-Gate Leaf

> **For the implementing agent:** You are the test author for this leaf.
> Write tests ONLY — no implementation code. Every test must fail RED for
> missing-implementation reasons (a compile failure on a not-yet-existing
> symbol is a valid RED). Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files — explore with search_files or
> terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Go-side gate tests for the 9-variant registry, contrast rule,
  data-driven Parse, TUI bridge variant switching, live swap, the `/theme`
  command, and the user theme file merge.
- **Dependencies:** none (dispatches first)
- **Estimated Context:** 40K
- **Budget:** wall 18m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the acceptance criteria of contracts C1-C3, C6, C7 as failing tests
before any implementation lands. The orchestrator validates these against
the Test Gate matrix in master.md; the lesser of plan/tests updates to the
greater.

## Context

- `theme/tokens.json5` — 3 variants today; 01 adds 6 + role `backgroundTint`.
- `theme/tokens.go` — Parse validates FrozenVariants/FrozenRoles; 01 adds
  `Names(data []byte) ([]string, error)` and makes unknown-extra variants
  legal if complete; 07 adds `LoadUser`/`Registry`.
- `internal/tui/models/palette_bridge.go:35` and
  `internal/tui/components/palette/bridge.go:31` — both pin
  `theme.FrozenVariants[0]`; 02 adds `SetVariant(name string) error`.
- `internal/tui/palette.go` — `SetPalette`/`Current()` (restart-applied
  today); 06 adds `tui.ApplyTheme(name string) error` (live chain, C7).
- `internal/tui/command_handler.go` — `case "help":` at line 185 shows the
  command switch pattern; 03 adds `case "theme":`.
- `internal/tui/config.go:390` — `persistVerbosity(path, level string)`
  shows the client-config persist pattern `/theme` must follow.

## Verified Anchors

- theme/tokens.go:14-22 - FrozenRoles, FrozenVariants - current frozen lists
- internal/tui/models/palette_bridge.go:27-41 - loadRoles - FrozenVariants[0] pin
- internal/tui/components/palette/bridge.go:23-37 - loadRoles - same pin
- internal/tui/app.go:312-321 - NewApp palette block - SetPalette call site
- internal/tui/config.go:390 - persistVerbosity - persistence idiom
- internal/tui/command_handler.go:185 - case "help": - command dispatch idiom
- internal/tui/app.go:245 - a.styles = DefaultStyles() - cached-styles target of live swap

## Interface Contracts (From Parent)

### What This Leaf Exposes

Six new test files (paths below) that 01/02/03/06/07 turn GREEN.

### What This Leaf Consumes

- C1 Names - `func Names(data []byte) ([]string, error)` - owner 01
- C1 role - FrozenRoles contains `"backgroundTint"` - owner 01
- C2 SetVariant - `func SetVariant(name string) error` in packages `models`
  and `palette` (components/palette) - owner 02
- C3 command - `handleCommand("theme ...")` behavior, live-apply variant - owner 03
- C6 user file - `theme.LoadUser(dir string) (Tokens, error)` + merge - owner 07
- C7 live swap - `tui.ApplyTheme(name string) error` - owner 06

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Registry + role + data-driven Parse + contrast tests | Create: `theme/tokens_gate_test.go` | `go test ./theme/ -run 'TestVariantSet\|TestRoleSetComplete\|TestContrastWCAG\|TestParseExtraVariant'` | compile fail: Names undefined; then variant/contrast assertions fail | all pass once 01 lands | Given tokens.json5 with 9 variants; When Parse; Then every variant defines 19 roles incl. backgroundTint and passes the contrast rule |
| T2 | Bridge variant-switch tests | Create: `internal/tui/models/palette_variant_gate_test.go`, `internal/tui/components/palette/variant_gate_test.go` | `go test ./internal/tui/models/ ./internal/tui/components/palette/ -run TestSetVariant` | compile fail: SetVariant undefined | pass once 02 lands | Given SetVariant("dracula"); When paletteColor("primary"); Then equals tokens.dracula.primary hex |
| T3 | Live-swap tests | Create: `internal/tui/live_swap_gate_test.go` | `go test ./internal/tui/ -run TestApplyTheme` | compile fail: ApplyTheme undefined | pass once 06 lands | Given a constructed app with cyberpunk; When ApplyTheme("nord"); Then Current() resolves nord AND a.styles.Title foreground equals nord primary (no restart) |
| T4 | `/theme` command tests | Create: `internal/tui/theme_switch_gate_test.go` | `go test ./internal/tui/ -run TestThemeCommand` | unknown command path today -> assertions fail | pass once 03 lands | Given "/theme nord"; When handled; Then client.json5 rendering.ui_theme == "nord", Current() is nord in the SAME session, status text names no restart |
| T5 | User theme file merge tests | Create: `theme/user_gate_test.go` | `go test ./theme/ -run TestUserTheme` | compile fail: LoadUser undefined | pass once 07 lands | Given a dir with theme.json5 defining one custom variant + one cyberpunk override + one incomplete variant; Then Registry() contains the custom variant, cyberpunk equals the USER hexes, the incomplete variant is absent, and no error aborts the load |

T1 contrast rule to encode (table-driven, per variant): textPrimary vs
background and textMuted vs background must both reach WCAG AA — 4.5:1 for
textPrimary, 3.0:1 floor for textMuted. primary vs background: 3.0:1 floor.
The rule is direction-agnostic (works for the light sociopath variant
because ratio is symmetric; the brighter-of pair is not assumed — compute
(l1+0.05)/(l2+0.05) with sRGB relative luminance, stdlib only).

T2 note: the bridges are sync.Once-guarded today; the gate test must call
SetVariant BEFORE the first role lookup in the test process and assert the
unknown-name error path names valid variants. If Once ordering makes
in-process switching untestable, assert what IS testable (error path + any
CurrentVariant()-style observable 02 exposes) and flag the constraint in the
completion report — do not restructure implementation files.

T3 note: construct the app via the existing headless test harness (see
headless_test.go, app_test.go for the pattern). Assert at least three
independent style surfaces change (Title/StatusBar/PanelBorder) so a partial
rebuild fails the gate. Do not require terminal emulation: structural
assertions on the styles + Current() palette are the contract.

T4 note: drive the command through the existing in-package command-handler
test style (command_handler_plan_test.go pattern). Persistence assertion
uses a temp HOME / temp config path, never ~/.meept.

## Self-Verification Checklist

- [ ] Only *_test.go files created; zero non-test files touched
- [ ] Every planned assertion maps to a master.md Test Gate row (F1-F5, F9, F10)
- [ ] Tests fail RED for missing-implementation reasons, not typos
- [ ] `gofmt` clean on new files
- [ ] No scope creep

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created path]
2. **Verify command + output:** [the five go test commands; RED output tails]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Tests exercise contracts C1-C3, C6, C7 exactly as pinned in master.md
- [ ] No implementation code snuck in; gate files are additive only
- [ ] Contrast thresholds match master F2 wording (AA floors)
- [ ] RED failures are all missing-symbol/missing-behavior, verified by running them

Output: APPROVED or specific gaps with file + line references.

## Notes

- The existing `theme/tokens_test.go` pins cyberpunk hexes (zero-visual-diff
  guarantee) — do not duplicate or weaken those pins; your file is additive.
- Once 01 lands `backgroundTint`, T1's role-count assertion (19) must match
  the new FrozenRoles length — that is the intended coupling.
- T5 must NOT touch the real ~/.meept — point LoadUser at a t.TempDir().
