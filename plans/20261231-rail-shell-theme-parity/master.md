# Rail Shell Theme and TUI Parity - Master Orchestrator

## Meta

- Tree: `plans/20261231-rail-shell-theme-parity/`
- Kind: code tree (Go TUI + Go theme + Dart mirror + Flutter GUI + docs)
- Owner ruling (2026-12-31): palette C becomes the `meept` house variant;
  palette B becomes the `meept-lite` theme; missing grey tiers are DERIVED
  (option 2a); the old TUI sidebar and its braille viz are DELETED (question 3:
  yes); work order is TUI first (option 4a), palette first in the tree only
  because every later leaf reads it.
- Source of truth for TUI look: `sketches/gui-layouts/05-tui-rail-split.html`.
- Source of truth for GUI look: `sketches/gui-layouts/02-variant-a-rail-split.html`.
- Source of truth for the section list on both clients:
  `ui/flutter_ui/lib/core/gui_section.dart` (`GuiSection`, `kSectionLabels`,
  `kSectionKeys`).
- Base commit: `acaf1c079` (main).
- Isolation worktree: `.hermes/worktrees/rail-shell-theme`, branch
  `plan/rail-shell-theme-parity`.
- Proposal with the full diagnosis: `NEXT-STEPS-tui-rail-split.md` (repo root).

## Goal

Make the TUI look like `sketches/gui-layouts/05-tui-rail-split.html` and share
the GUI section model, and make the GUI paint match its palette: sans body
type, radius 6, palette-driven surfaces, and a colour picker whose preview is
the real rail-split shell with every role selectable.

In scope: the token registry (`theme/tokens.json5` + Dart mirror), the derived
tier helper, the meept-lite client colours, the TUI shell (rail, session
column, header, surfaces, sidebar removal, session-view retirement, goldens),
GUI theme paint (typography, radius), the palette editor preview and picker,
the shared TUI/GUI parity manifest, and the five sketches repainted to C.

Non-goals: no daemon, RPC, store or HTTP changes. No GUI layout change (owner:
variant A layout is frozen). No new role in the registry (19 roles stay). No
change to TUI shell widths (`internal/tui/layout.go` stays as is).

## Requirement Traceability

| Req | Owner requirement | Leaves |
|---|---|---|
| R1 | `meept` house variant = palette C; `meept-clean` stays its byte-identical twin | 01-01 |
| R2 | `meept`-lite theme = palette B: registry variant `meept-lite` + the meept-lite client colours | 01-01, 01-03 |
| R3 | Missing grey tiers are derived from the six neutral roles; 19 roles stay frozen | 01-02 |
| R4 | TUI rail matches the GUI section model: separate `sessions` section retired, `s` unbound | 02-01 |
| R5 | TUI session column shows the session list (group, status dot, name, age) | 02-02 |
| R6 | Old `SidebarModel` and the braille viz are deleted; every datum keeps its view | 02-03 |
| R7 | TUI shell paint: surface fills, divider rule, surface-coloured header line, no orange banner | 02-04 |
| R8 | TUI no longer ships the full-screen sessions view; chat + column is the session surface | 02-04 |
| R9 | GUI paint: sans body type, mono labels, radius 6, palette-driven surfaces | 03-01, 03-02 |
| R10 | Palette editor preview is the real rail-split shell, every role selectable and named; hex field accepts input without `#` | 03-03, 03-04 |
| R11 | Shared parity manifest carries sections, shell regions and column contents; Go + Dart tests read it | 04-01 |
| R12 | The five house sketches and the 02 GUI mockup are repainted to the C ladder | 03-05 |

## Architecture

```
theme/tokens.json5                    # C for meept/meept-clean, new variant meept-lite = B
theme/derive.go (NEW)                 # derived neutral tiers for all palettes
internal/sharedclient/colors.go       # meept-lite 256-colour palette = B
internal/tui/rail.go                  # 6 rows from the GUI section model
internal/tui/config.go                # view_sessions default unbound
internal/tui/sessioncolumn.go (NEW)   # the session list column
internal/tui/sidebar.go, viz/         # DELETED
internal/tui/styles.go, app.go        # surface fills, header line, divider
ui/flutter_ui/lib/theme/typography.dart, cyberpunk_theme.dart
ui/flutter_ui/lib/features/settings/palette_preview.dart, palette_picker.dart
internal/tui/testdata/gui_inventory.json  # + sections, shell_regions, column_contents
sketches/*/index.html, sketches/gui-layouts/02-variant-a-rail-split.html
```

## Interface Contracts

### C1 Palette C - `meept` and `meept-clean` (19 roles)

| role | hex | role | hex |
|---|---|---|---|
| primary | #FF6600 | background | #000000 |
| primaryBright | #FF8800 | surface | #0E0E10 |
| primaryDark | #CC5500 | surfaceAlt | #16161A |
| primaryGlow | #FFAA33 | border | #2C2C31 |
| accent | #FF9933 | textPrimary | #E0E0E0 |
| secondary | #00FFAA | textMuted | #8A8F98 |
| success | #00FFAA | terminalGreen | #33FF33 |
| warning | #FFCC00 | terminalAmber | #FFB000 |
| error | #FF3366 | backgroundTint | #33200A |
| info | #FFAA33 | | |

### C2 Palette B - variant `meept-lite` (19 roles)

| role | hex | role | hex |
|---|---|---|---|
| primary | #FF6600 | background | #0B0B0C |
| primaryBright | #FF8800 | surface | #141519 |
| primaryDark | #CC5500 | surfaceAlt | #1D1F25 |
| primaryGlow | #FFAA33 | border | #2F333D |
| accent | #FF9933 | textPrimary | #E8E9EC |
| secondary | #00D9A0 | textMuted | #9AA1AE |
| success | #00D9A0 | terminalGreen | #00D9A0 |
| warning | #FFC44D | terminalAmber | #FFC44D |
| error | #FF4D72 | backgroundTint | #101113 |
| info | #59A6FF | | |

### C3 Derived neutral tiers (option 2a)

No new role. Renderers map the six neutrals and compute two extra tiers:

```
panel      = surface                      (the registry role itself)
raised     = surfaceAlt
rule       = border
dim        = mix(textMuted, surface, 0.55)    # 55% textMuted + 45% surface
ruleStrong = mix(border, surfaceAlt, 0.50)    # 50% border + 50% surfaceAlt
```

`mix(a, b, t)` = each channel `round(a*t + b*(1-t))` (round half up: exact .5 rounds up),
clamped 0..255, upper-case `#RRGGBB` output. For C: `dim` = #52555B, `ruleStrong` = #212126
(blue channel 37.5 rounds to 38). For palette C, `panel #0E0E10`, `raised #16161A`, `rule
#2C2C31` equal the 05 sketch exactly; `dim` computes to `#52555B` (sketch
`#5C616B`, within 10 units).

Go signature (`theme` package):
`func DeriveTier(role string, tokens map[string]string) (string, bool)` with
`role` in {`dim`, `ruleStrong`}; returns false for any other role or a palette
missing the source roles.
Dart mirror: `String? deriveTier(String role, Map<String, String> roles)` in a
new `ui/flutter_ui/lib/theme/derive_tiers.dart`.

### C4 TUI shell widths (unchanged)

`internal/tui/layout.go` stays: rail 4, column 25 / `min(30%,35)` cap 35, panel
34, main = remainder, floors unchanged. No rule column is added to the width
math. Separators: the panel draws a 1-cell `│` rule in `border` colour at its
left edge inside its 34 cells; the rail and column are separated by surface
fill (rail = surface, column = background); the column header and main header
each draw a full-width `─` rule in `border` colour on their bottom row.

### C5 Section model (source: gui_section.dart)

GUI sections in order: chat (label `sessions`, key `c`), plans (`l`), tasks
(`t`), agents (`e`), overwatch (`o`), queue (`q`), automations (`a`, GUI-only
rail entry, no TUI view). TUI rail = six rows in that order without
`automations`: chat, plans, tasks, agents, overwatch, queue. `view_sessions`
default binding becomes `""` (unbound); its palette row is removed.

### C6 Session column contents

One header row (`sessions` + right-aligned count), then grouped rows: a
lowercase group label (project name), then per session a status dot, the
session name (ellipsis-clipped), and the age (`42m`, `1h`, `1d`). Selected row:
`surfaceAlt` background and a `primary` left marker. Click selects.

### C7 Parity manifest additions

`internal/tui/testdata/gui_inventory.json` gains three top-level keys:

```json
"sections": [{"id":"chat","label":"sessions","key":"c","tui":true}, "... 7 rows"],
"shell_regions": ["rail","column","main","panel"],
"column_contents": ["header","group","dot","name","age"]
```

Go test: `internal/tui/parity_test.go` asserts the TUI rail rows equal the
manifest rows with `tui:true`, in order, with their keys. Dart test:
`ui/flutter_ui/test/features/home/parity_manifest_sections_test.dart` asserts
`GuiSection` order, `kSectionLabels` and `kSectionKeys` equal the manifest rows.

### C8 GUI paint

- Body type: no `fontFamily` (platform sans); labels, buttons, code, crumbs
  keep `SourceCodePro` (`CyberpunkTypography.monoFont`).
- Radius: cards and panels 6, buttons 6 (was 4 and 2).
- Surfaces already come from the palette; no literal hex outside
  `ui/flutter_ui/lib/theme/`.

### C9 Gate-test parking

Each `00T` gate leaf writes tests that start RED. If a repo hook blocks
committing RED Go test files, the gate leaf wraps them in
`//go:build <branch>_gate_pending` (directive before `package`), and the branch
orchestrator commits them parked. Each implementation leaf's SANCTIONED diff
includes deleting those build-tag lines from the gate test file. Never weaken,
skip or delete a gate assertion.

## Child Index

| Child | Type | Scope | Deps | Context |
|---|---|---|---|---|
| `01-theme-tokens/orchestrator.md` | branch | tokens C/B, derive helper, lite colours | none | 20K |
| `02-tui-shell/orchestrator.md` | branch | rail, column, sidebar deletion, sessions view retirement, paint | 01 | 30K |
| `03-gui-paint/orchestrator.md` | branch | typography, radius, picker preview + hex, sketch repaint | 01 (C for sketch repaint) | 25K |
| `04-parity-manifest.md` | leaf | manifest sections/shell/column + Go + Dart tests | 02-01 | 20K |

Branch order: 01 first (every other branch reads palette C). Then 02 and 03
run in parallel (file-disjoint). 04-01 runs after 02-01 (it pins the TUI rail).

## Dispatch Protocol

1. Create the isolation worktree once, in the primary checkout:
   `git worktree add .hermes/worktrees/rail-shell-theme -b plan/rail-shell-theme-parity`.
   Copy this tree in if untracked: `cp -R plans/20261231-rail-shell-theme-parity .hermes/worktrees/rail-shell-theme/plans/`.
2. Dispatch branch orchestrators as `delegate_task` children, one per ready
   branch, with the branch orchestrator path as context. The child works ONLY
   inside the worktree absolute path.
3. Each branch runs its own Test Gate first (00T), then its leaves in the
   declared concurrency groups.
4. The root reviews every branch return IN-SESSION (main model), never via a
   delegated reviewer: read the diff, run the branch's verify commands, compare
   against the contracts above.
5. Commit rules: implementation children never commit or `git add`. The
   orchestrator commits each reviewed leaf with explicit pathspecs. If a
   terminal consent gate blocks git commands, record the exact commands in the
   handover runbook instead of retrying.
6. Every leaf brief carries: the DISCOVERED-ISSUE FILING instruction (report
   new problems found with evidence; the orchestrator verifies and files them).
7. After all branches are REVIEWED: run the integration gates, merge the plan
   branch into main, remove the worktree, and deliver the completion report.

## Coding Conventions

- Go: gofmt; no literal hex in `internal/tui` (use palette roles); comments
  lowercase UI text; no `//nolint`.
- Dart: `dart format`; lowercase UI text; no literal hex outside
  `ui/flutter_ui/lib/theme/`.
- Every deleted symbol must leave zero references: `go build ./...` and
  `flutter analyze` clean.
- Tests: gate tests are never weakened; update pins with a dated contract-delta
  comment naming this tree.

## Test Gate

| Feature | Unit test | e2e / integration | Status |
|---|---|---|---|
| R1 meept=C, meept-clean=C | `theme/tokens_gate_test.go` pins + `test/theme/house_variant_test.dart` | `make docs-check` after regen | PENDING |
| R2 meept-lite=B | `theme/tokens_gate_test.go` variant set + `test/theme/variants_gate_test.dart` | `internal/sharedclient/colors_test.go` | PENDING |
| R3 derive tiers | `theme/derive_test.go` + `test/theme/derive_tiers_test.dart` | - | PENDING |
| R4 rail sections | `internal/tui/view_keys_test.go` + `internal/tui/rail_test.go` | `go test ./internal/tui/` | PENDING |
| R5 session column | `internal/tui/sessioncolumn_test.go` | headless app test | PENDING |
| R6 sidebar deleted | `grep -c SidebarModel internal/tui` == 0 + `go build ./...` | `go test ./internal/tui/` | PENDING |
| R7 shell paint | `internal/tui/styles_test.go` (surface fills, header style) | golden re-render | PENDING |
| R8 sessions view retired | `internal/tui/view_keys_test.go` + `go build ./...` | `go test ./internal/tui/` | PENDING |
| R9 GUI paint | `test/theme/typography_theme_test.dart`, `cyberpunk_theme_test.dart` | `flutter analyze` | PENDING |
| R10 picker | `test/features/settings/palette_preview_test.dart`, `palette_picker_test.dart` | `flutter analyze` | PENDING |
| R11 parity manifest | `internal/tui/parity_test.go` + `parity_manifest_sections_test.dart` | - | PENDING |
| R12 sketches | `grep` of `:root` blocks for C hexes | screenshot open | PENDING |

## Completion Tracking Table

| Child | Status | Commit | Notes |
|---|---|---|---|
| 01-theme-tokens | COMPLETE | 7b6b49586 | gate 4aa20750f |
| 02-tui-shell | COMPLETE | 74a9415d6 | gate 4aa20750f |
| 03-gui-paint | COMPLETE | 70168b5aa | sketches a087a761c |
| 04-parity-manifest | COMPLETE | 74a9415d6 + 70168b5aa | Go + Dart readers |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 01/00T | 20m | 80 | full | `go test ./theme/` (~10s) |
| 01/01 | 25m | 90 | low | `go run ./cmd/llmdoc` + `make docs-check` (~60s) |
| 01/02 | 25m | 90 | full | `go test ./theme/ ./ui... ` no; `flutter test test/theme/derive_tiers_test.dart` (~60s) |
| 01/03 | 15m | 50 | low | `go test ./internal/sharedclient/` (~10s) |
| 02/00T | 25m | 90 | full | `go test ./internal/tui/ -run 'Rail|Column|Paint'` (~30s) |
| 02/01 | 25m | 90 | full | `go test ./internal/tui/` (~40s) |
| 02/02 | 30m | 110 | full | `go test ./internal/tui/` (~40s) |
| 02/03 | 25m | 80 | low | `go build ./...` + `go test ./internal/tui/` (~60s) |
| 02/04 | 30m | 110 | full | golden regen `go test ./internal/tui/ -run TestGolden -update-golden` (~30s) |
| 02/05 | 25m | 100 | full | golden regen (~30s) |
| 03/00T | 20m | 70 | full | `flutter test test/theme test/features/settings` (~120s) |
| 03/01 | 20m | 70 | low | `flutter analyze` (~60s) |
| 03/02 | 15m | 50 | low | `flutter test test/theme/cyberpunk_theme_test.dart` (~60s) |
| 03/03 | 30m | 110 | full | `flutter test test/features/settings` (~120s) |
| 03/04 | 15m | 50 | low | `flutter test test/features/settings` (~120s) |
| 03/05 | 15m | 40 | low | screenshots optional |
| 04/01 | 25m | 80 | full | `go test ./internal/tui/ -run TestParity` + one flutter test (~90s) |

Dispatch policy: children run under the no-progress stall watchdog (heartbeat
reaper), not a wall-clock cap. All embedded long sweeps are declared above.
Orchestrator steers at ~1.5x declared wall, audits tool calls at 2x.

## Integration Test Plan

In the worktree after all branches are REVIEWED:
1. `go build ./...`
2. `go test ./theme/ ./internal/sharedclient/ ./internal/tui/ -count=1`
3. `cd ui/flutter_ui && dart format --set-exit-if-changed lib test && flutter analyze`
4. `cd ui/flutter_ui && flutter test test/theme test/features/settings test/features/home/parity_manifest_sections_test.dart`
5. `make docs-check`
6. Render the TUI at 132x43, 96x30, 80x24 and confirm: rail 6 rows, column
   session list, header surface-coloured, no orange banner, panel divider rule.
7. Merge `plan/rail-shell-theme-parity` into main; re-run steps 1-5 on the
   merged tree; remove the worktree.

## Review Checklist

- [ ] Every contract C1-C9 is implemented exactly (hex table compare by script)
- [ ] No literal hex added to `internal/tui` or outside `ui/flutter_ui/lib/theme/`
- [ ] `SidebarModel` and `viz` have zero references; toggle removed
- [ ] TUI rail equals `GuiSection` minus `automations`; `s` unbound
- [ ] Column shows session list; full-shell goldens exist at three sizes
- [ ] Picker preview names map to the 02 shell regions; all 19 roles reachable
- [ ] Parity manifest read by both a Go and a Dart test
- [ ] No gate test weakened; no `//nolint`; no debug artifacts
- [ ] Discovered issues filed or listed in the report
