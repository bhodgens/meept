---
name: master.md
description: Root orchestrator for the theme-variants tree — 6 new palettes, data-driven registry, live TUI swap, /theme command, user theme file, background matte
version: 2.0.0
author: Hermes Agent
license: MIT
metadata:
  hermes:
    tags: [theming, tui, flutter, tokens, contrast]
---

# Theme Variants + Switcher - Root Orchestrator

> **For the executing agent:** You are the orchestrator for this node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Amendments

- **2026-12-19 owner rulings (this revision, v2.0.0):**
  (a) TUI theme swap is LIVE (hot-swap, no restart) — overrides the
  foundation tree's restart-applied non-goal; leaf 06 added.
  (b) Arbitrary theming IS in scope: user-supplied `~/.meept/theme.json5`
  loaded by both clients at startup; leaves 07/08 added.
  (c) Variant mix: 3 proven community palettes (nord, gruvbox, dracula)
  + 2 in-house neon-family (acid, ember) + 1 light theme named sociopath.
  6 new variants, 9 total. Light themes are now in scope (sociopath only).
  (d) Contrast preview found existing midnight textMuted (#565F89) = 2.76:1
  vs background — below the planned 3.0 AA floor. Owner ruling: nudge it to
  #767FA8 (4.37:1, same blue-gray family). This is the ONLY allowed edit to
  a pre-existing hex; cyberpunk/midnight-elsewhere/solarized stay pinned.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 10 documents (2 test-gate, 8 implementation)
- **Scope:** Add 6 color variants to the shared token registry, make the
  variant list data-driven, fix the TUI sub-package variant-blindness, add
  live theme swap + a `/theme` picker command in the TUI, load a user theme
  file on both clients, drive the Flutter dropdown + background matte from
  the active palette, and update docs.

## Goal

The unified-theming foundation (`docs/plans/20260824-unified-theming/`,
COMPLETE, commit 5e3e9d9d4) shipped a shared `theme/tokens.json5` (3 variants
x 18 roles) consumed by both frontends. This tree extends it to the user's
ask: 9 variants, a data-driven registry, live switching on both surfaces, a
matching theme vocabulary between TUI and GUI, and a user theme file so
colors can be changed arbitrarily without touching repo code.

Delivered outcomes:
1. Six new variants — nord, gruvbox, dracula, acid, ember, sociopath (light)
   — in `theme/tokens.json5` with a WCAG contrast gate test.
2. New role `backgroundTint` (19 roles): the color drawn over the GUI
   background image so the matte matches each theme.
3. Registry data-driven: `theme.Parse` + both bridges + both pickers read
   the variant set from the file (plus user file), not hard-coded lists.
4. TUI `/theme` command: picker modal + direct set; persists
   `rendering.ui_theme`; applies LIVE (styles rebuild + repaint, no restart).
5. TUI sub-package fix: `models` and `components/palette` bridges honor the
   selected variant instead of pinning `FrozenVariants[0]` (cyberpunk) — a
   live defect today: `ui_theme: midnight` renders chat/kanban panels in
   cyberpunk colors.
6. User theme file `~/.meept/theme.json5` merged into the registry on both
   clients (name collision with a built-in: user file wins, logged).
7. Flutter: dropdown populated from the merged registry, background matte
   uses `palette.backgroundTint`, light-brightness Material for sociopath,
   token mirror regenerated.

## Architecture

`theme/tokens.json5` stays the single source of truth, Go-embedded via
`theme/embed.go` and hand-mirrored into `ui/flutter_ui/lib/theme/tokens_data.dart`
(a parity test pins the mirror). The Go side gains `theme.Registry()`: the
embedded built-ins merged with the optional user file (`theme.LoadUser`),
resolved once at startup before any palette consumer reads it. Three Go
palette consumers exist today — `internal/tui/palette.go` (parent, honors
config), `internal/tui/viz/colors.go` (honors config), and two sync.Once
bridges (`internal/tui/models/palette_bridge.go`,
`internal/tui/components/palette/bridge.go`) that pin
`theme.FrozenVariants[0]` — leaf 02 makes the bridges variant-mutable, leaf
06 makes the WHOLE chain safe to re-run mid-session via `tui.ApplyTheme(name)`:
the four palette setters plus `DefaultStyles()` rebuild plus a forced
repaint. The Flutter side reads the mirror (plus user file, leaf 08) into
`AppPalette`, forwards legacy `CyberpunkColors.*` getters, and already
live-swaps via `applyTheme` (palette_provider.dart:37). The background image
(`assets/images/gui-bg.png`) is Flutter-only; leaf 04 wraps it with a
`backgroundTint` ColoredBox at alpha 0x33.

## Interface Contracts

### C1: theme package registry API (Go)

```
// package theme — owner: 01-tokens-registry.md (built-ins),
//                  07-user-theme-file-go.md (LoadUser/Registry merge)
// Parse: cyberpunk/midnight/solarized remain REQUIRED baselines; any
// additional variant is legal iff its key matches ^[a-z0-9][a-z0-9-]{0,31}$
// and its role set == FrozenRoles exactly.
func Names(data []byte) ([]string, error)   // variant keys, file order
func (t Tokens) Names() []string            // sorted keys
var FrozenRoles = []string{ ...18 roles..., "backgroundTint" }  // 19
// Consumers: 02, 03, 05, 06, 07
```

### C2: TUI variant bridges (Go)

```
// package models — owner: 02-tui-variant-switch.md
func SetVariant(name string) error
// package palette (internal/tui/components/palette) — same addition
func SetVariant(name string) error
// Both read theme.Registry() (post-07) / embedded tokens (pre-07) and keep
// the never-panic cyberpunk fallback. Unknown name -> error listing valid
// variants, prior state untouched.
// Consumers: 06 (ApplyTheme), 05 (docs), gates
```

### C3: `/theme` command behavior (Go)

```
// owner: 03-tui-theme-command.md  (live-apply mechanism: C7, leaf 06)
// "/theme"        -> picker modal listing theme.Registry().Names(),
//                    current ui_theme highlighted, Enter selects
// "/theme <name>" -> validate; persist rendering.ui_theme into
//                    ~/.meept/client.json5 (pattern: persistVerbosity,
//                    internal/tui/config.go:390); then ApplyTheme(name);
//                    status "theme set to <name>" — NO restart hint
// "/theme <bad>"  -> error naming valid variants; config untouched
// Consumers: 05 (docs), gates
```

### C4: Flutter variant-name helper (Dart)

```
// owner: 04-flutter-palette-sync.md (merged-list growth: 08, no code change
// here — applyTheme and the dropdown read the merged map already)
// lib/theme/app_palette.dart:
List<String> get paletteVariantNames;  // merged registry keys
// AppPalette gains: final Color backgroundTint; (role 'backgroundTint')
// CyberpunkColors gains: static Color get backgroundTint;
// settings dropdown items built from paletteVariantNames, NOT the
// hard-coded 3-item list (settings_panel.dart:913-915).
// Consumers: 05 (docs), gates
```

### C5: Background matte rule (Dart)

```
// owner: 04-flutter-palette-sync.md
// widgets/background_image.dart: BackgroundImage draws gui-bg.png with a
// Positioned.fill ColoredBox, color = active palette backgroundTint at
// alpha 0x33 (~20%) beneath the content layer; TintedBackgroundImage keeps
// its explicit tintColor parameter but defaults to backgroundTint instead
// of the hard-coded greenSuccess call-site (sidebar_home_screen.dart:746).
// Consumers: 05 (docs), gates
```

### C6: User theme file (both languages)

```
// path: ~/.meept/theme.json5 — owner: 07 (Go), 08 (Flutter)
// shape: IDENTICAL to theme/tokens.json5 — map of variant name -> role ->
// "#RRGGBB"; one or MORE complete variants; comments allowed (JSON5,
// quoted keys). Merge rules, both sides byte-identical semantics:
//   name ^[a-z0-9][a-z0-9-]{0,31}$ ; roles == FrozenRoles exactly
//   collision with a built-in name -> USER FILE WINS (override), log warn
//   invalid/incomplete variant -> skipped with warn, others survive
//   file absent / empty -> silent no-op
// Consumers: C1/C2 registry reads, C3 picker, C4 dropdown
```

### C7: TUI live theme swap (Go)

```
// package tui — owner: 06-tui-live-swap.md
func ApplyTheme(name string) error
// sequence: SetPalette(name) -> viz.SetPalette(name) ->
//           models.SetVariant(name) -> palette.SetVariant(name) ->
//           rebuild a.styles = DefaultStyles() -> re-derive cached styles
//           in child components -> force one repaint (tea.WindowSizeMsg
//           resend with current dims)
// Safe to call at startup (NewApp uses it) and at runtime (/theme, leaf 03).
// Any setter error: abort the chain, return it, prior theme fully intact.
// Consumers: 03, gates
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00TG | 00TG-go-gate-tests.md | leaf (test-gate) | none | 40K | A |
| 00TF | 00TF-flutter-gate-tests.md | leaf (test-gate) | none | 35K | A |
| 01 | 01-tokens-registry.md | leaf | 00TG | 45K | B |
| 02 | 02-tui-variant-switch.md | leaf | 00TG, 01 | 40K | C |
| 04 | 04-flutter-palette-sync.md | leaf | 00TF, 01 | 55K | C |
| 06 | 06-tui-live-swap.md | leaf | 02 | 45K | C2 |
| 03 | 03-tui-theme-command.md | leaf | 01, 02, 06 | 45K | D |
| 07 | 07-user-theme-file-go.md | leaf | 01, 02, 06 | 40K | E |
| 08 | 08-user-theme-file-flutter.md | leaf | 04 | 40K | E |
| 05 | 05-docs-and-registry-guard.md | leaf | 01-04, 06-08 | 25K | F |

Dispatch order: {00TG ∥ 00TF} -> TESTS_VALIDATED -> {01} -> {02 ∥ 04} ->
{06} -> {03 ∥ 08} -> {07} -> {05} -> gates.

**File-serialization override (app.go / theme/tokens.go hot chain):**
`internal/tui/app.go` is written by 02 (startup block) -> 06 (ApplyTheme
refactor) -> 03 (modal routing) -> 07 (startup merge line), strictly in
that order, each landing after the previous commits. `theme/tokens.go` is
written by 01 -> 07. Never dispatch these four together; the concurrency
letters above already encode the chain.

File ownership (no overlap beyond the pinned chain):
- 00TG owns: `theme/tokens_gate_test.go`, `internal/tui/theme_switch_gate_test.go`,
  `internal/tui/live_swap_gate_test.go`, `theme/user_gate_test.go`,
  `internal/tui/models/palette_variant_gate_test.go`,
  `internal/tui/components/palette/variant_gate_test.go` (new files only).
- 00TF owns: `ui/flutter_ui/test/theme/variants_gate_test.dart`,
  `ui/flutter_ui/test/widgets/background_matte_gate_test.dart`,
  `ui/flutter_ui/test/theme/user_theme_gate_test.dart` (new files only).
- 01 owns: `theme/tokens.json5`, `theme/tokens.go`, `theme/tokens_test.go`.
- 02 owns: `internal/tui/models/palette_bridge.go`,
  `internal/tui/components/palette/bridge.go`, `internal/tui/app.go`
  (SetVariant wiring), `internal/tui/viz/colors.go` (registry validation).
- 03 owns: `internal/tui/command_handler.go`, `internal/tui/slash.go`,
  `internal/tui/instructions.go`, `internal/tui/modals/theme_picker.go`
  (new), `internal/tui/config.go` (persistTheme), `internal/tui/app.go`
  (modal routing lines only).
- 04 owns: `ui/flutter_ui/lib/theme/tokens_data.dart`, `app_palette.dart`,
  `colors.dart`, `cyberpunk_theme.dart` (brightness rule),
  `features/settings/settings_panel.dart` (dropdown items),
  `widgets/background_image.dart`, `sidebar_home_screen.dart:746`,
  kanban strays (`board_view.dart`, `card_tile.dart`).
- 06 owns: `internal/tui/palette.go` (mutex + ApplyTheme), `styles.go`
  (rebuild story), `selfimprove.go` / cached-style audit sites, `app.go`
  (ApplyTheme swap-in at startup + repaint hook).
- 07 owns: `theme/user.go` (new), `theme/tokens.go` (Registry),
  `internal/tui/app.go` (LoadUser before first palette read).
- 08 owns: `ui/flutter_ui/lib/theme/user_tokens.dart` (new),
  `ui/flutter_ui/lib/main.dart` (startup merge), its tests.
- 05 owns: `docs/configuration/theming.md`, `docs/agents/configuration.md`,
  stale 3-variant comments (`internal/tui/config.go:50`,
  `ui/flutter_ui/lib/core/constants.dart`, `storage_service.dart`,
  `palette_provider.dart`), `internal/tui/theme_registry_guard_test.go` (new).

## Dispatch Protocol

### Phase 0: Test Gate (before ANY implementation dispatch)

One `delegate_task` call, tasks[] = [00TG, 00TF]. Brief: "Write tests ONLY,
no implementation. Tests must fail RED for missing-implementation reasons
(compile failures on not-yet-added symbols are valid RED). Do NOT commit.
Do NOT run git add." Validate in-session against the Test Gate matrix;
delta protocol: lesser of plan/tests updates to greater. Commit gate tests;
mark TESTS_VALIDATED.

### Phase 1: Registry (01)

Dispatch 01 alone. Turns gate rows F1-F3 green. Review in-session, commit.

### Phase 2: Parallel pair (02 ∥ 04)

One `delegate_task` call with both — Go-side and Dart-side, file-disjoint.
Review each in-session; commit separately. F4/F6/F7/F8 green.

### Phase 3: Live swap (06)

Dispatch after 02 commits (shares app.go chain). F9 green. Review, commit.

### Phase 4: Command + Flutter user file (03 ∥ 08)

One call: 03 (Go; needs 06) and 08 (Dart; needs 04) are file-disjoint.
F5/F11 green. Review each, commit separately.

### Phase 5: Go user file (07)

Dispatch after 03 (app.go chain). F10 green. Review, commit.

### Phase 6: Docs + guard (05), then integration

Dispatch 05 last. Then run the Integration Test Plan; full suites; mark
COMPLETE.

Review is in-session (main model) at every phase — never a delegated
reviewer. Re-dispatch on gaps, max 3 cycles per leaf.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts C1-C7 satisfied exactly (names, paths, signatures)
- [ ] All specified files created/modified at exact paths; chain order honored
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] All UI text lowercase (repo rule); no new deps; no public renames beyond contract
- [ ] No debug artifacts, TODOs, placeholders
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] gofmt clean; `flutter analyze` 0 errors

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Go:** `charm.land/lipgloss/v2` + `github.com/tailscale/hujson` already in
  go.mod — no new deps. Errors wrapped with `%w`; no `_ = err`. In-package,
  table-driven tests. Go toolchain from go.mod — do not pin one by hand.
- **Dart:** follow the existing forwarding-shim idiom in
  `ui/flutter_ui/lib/theme/`; no `print`, use the app logger; top-level
  `dart:io` only behind `kIsWeb` guards (user_tokens.dart file read).
- **Naming:** lowercase variant names: cyberpunk, midnight, solarized, nord,
  gruvbox, dracula, acid, ember, sociopath. Role keys lowerCamel
  (backgroundTint).
- **Comments explain WHY; no TODO/placeholder artifacts in landed work.**
- **Never edit the existing variants' committed hexes** — EXCEPT ruling (d):
  midnight textMuted #565F89 -> #767FA8 (dated comment required at all three
  sites: tokens.json5, tokens_data.dart, app_palette_test.dart:26 pin).
  cyberpunk stays fully pinned; solarized gains only backgroundTint.
- Leaf agents: do NOT commit, do NOT git add; the orchestrator handles git.

## Requirement Traceability

| Req | Source (user words / rulings) | Plan element | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "dropdown under settings, maybe a menu option somewhere on TUI... keep it consistent" | 04 registry-driven dropdown; 03 `/theme` picker + C3 | TestThemeCommand*, variants_gate_test.dart |
| R2 | "generate 5 more ... best color practices" -> ruling (c): 3 proven + 2 in-house | 01 adds nord/gruvbox/dracula + acid/ember | TestVariantSet, TestContrastWCAG |
| R3 | "color matte on the background image that matches the theme" | C5 + 04; C1 backgroundTint role | background_matte_gate_test.dart |
| R4 | "colors/theme can be changed arbitrarily" -> ruling (b) | C1 registry + C6 `~/.meept/theme.json5` + 07/08 | TestParseExtraVariant, TestUserThemeOverride, user_theme_gate_test |
| R5 | "theme should be consistent between TUI and Flutter" | 02 bridge fix + shared tokens + parity tests | palette_variant_gate_test.go, tokens_data_parity_test.dart |
| R6 | ruling (a): live swap, no restart | C7 + 06 ApplyTheme; 03 uses it | live_swap_gate_test.go |
| R7 | ruling (c): "add a light theme for the sociopaths" — name: sociopath | 01 sociopath variant + 04 brightness rule | TestContrastWCAG, variants_gate_test brightness assertion |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00TG go gate tests | TESTS_VALIDATED | 1 | commit e4173b3dd; 6 files, //go:build gate_pending; RED proof per child report |
| 00TF flutter gate tests | TESTS_VALIDATED | 1 | commit e4173b3dd; 3 files, analyze 0 errors, runtime-RED; dart format applied at commit |
| 01 tokens registry | COMPLETE | 1 | commit 5626c9f37; 9x19 variants, gate tags lifted, contrast all-green no nudges; control fix (f): user_gate fixture hex generator repaired |
| 02 tui variant switch | COMPLETE | 1 | commit 95f0fe625; verified in-session 2026-12-19: TestSetVariant green both bridges |
| 04 flutter palette sync | COMPLETE | 1 | commit 5d26f9c66; verified: matte+variants gates 35/35, analyze 0 errors |
| 06 tui live swap | COMPLETE | 1 | commit 1d8ecf585; -race green per leaf report; absorbed 02 T3/T4 (ApplyTheme chain) |
| 03 tui theme command | COMPLETE | 1 | commit 3a1604dbb; /theme + picker + persist + live apply; golden green |
| 07 user theme file go | COMPLETE | 1 | commit e28a087d7; LoadUser/Registry merge; consumers re-pointed |
| 08 user theme file flutter | COMPLETE | 1 | commit e15599a65; user_theme_gate 4 tests green at palettes seam |
| 05 docs and guard | COMPLETE | 1 | commit cba3fcf46; theming.md rewrite + registry guard test + comment fixes |
| Integration gates | COMPLETE | 1 | 2026-12-19 in-session: go build ./... OK; go test ./theme/ ./internal/tui/... -count=1 all green; stray-literal + hardcoded-variant guards PASS; flutter test/theme 35/35, full suite 990 pass/1 pre-existing fail (tasks_detail_test, reproduced at 5d26f9c66^ AND on primary main -> filed as issue); integration step 3 (scratch 10th variant) covered by TestParseExtraVariant after owner declined the live-file proof |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until both test-gate leaves
reach TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00TG | 18m | 70 | full (test design) | none |
| 00TF | 18m | 70 | full (test design) | none |
| 01 | 25m | 90 | full (color judgment) | none |
| 02 | 20m | 70 | low (wiring to pinned C1/C2) | none |
| 04 | 30m | 110 | full (widget + mirror + brightness) | none |
| 06 | 30m | 120 | full (live repaint audit) | none |
| 03 | 25m | 110 | full (modal + persistence) | none |
| 07 | 20m | 80 | full (merge semantics) | none |
| 08 | 20m | 80 | low (mirrors C6 into Dart, mechanical after 04) | none |
| 05 | 15m | 40 | low (doc edits to settled facts) | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; thinking `low` briefs open with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."
Orchestrator stall-steers at ~1.5x wall, audits tool calls at 2x.

## Integration Test Plan

1. `go build ./...` and `go test ./theme/... ./internal/tui/...` green.
2. `cd ui/flutter_ui && flutter analyze && flutter test` green.
3. Registry-driven proof: add a scratch 10th variant to tokens.json5, run
   `go test ./theme/` — parse/contrast gate picks it up with zero code
   edits (then remove it).
4. Live swap proof: start the TUI, run `/theme dracula` — chat, kanban,
   sidebar, viz repaint to dracula in the SAME session (this is R6; before
   leaves 02+06, sub-panels stayed cyberpunk and a restart was required).
5. User file proof: write `~/.meept/theme.json5` with one custom variant
   (plus one that shadows cyberpunk); start both clients — the custom
   variant appears in `/theme` and the Flutter dropdown; the cyberpunk
   shadow wins; an intentionally incomplete variant is skipped with a warn.
6. Matte + light proof: pick sociopath in Flutter — background image gets
   the light tint, Material switches to Brightness.light, dropdown/menus
   render readable; pick it in the TUI — panels repaint light.
7. `/theme nord` persists `rendering.ui_theme` AND applies live; restart
   still shows nord.
8. Stray guards green: `go test ./internal/tui/ -run 'TestNoStrayColorLiterals|TestNoHardcodedVariantLists'`;
   no raw `Color(0x` outside lib/theme in Flutter.

## Test Gate

Test leaves: 00TG-go-gate-tests.md, 00TF-flutter-gate-tests.md — dispatched
in Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | 9-variant registry + backgroundTint role | 01 T1/T2 | theme/tokens_gate_test.go:TestVariantSet, TestRoleSetComplete | n/a — data file | VALIDATED |
| F2 | WCAG contrast gate (incl. sociopath light) | 01 T4 | TestContrastWCAG | n/a — test IS the gate | VALIDATED |
| F3 | Data-driven Parse | 01 T3 | TestParseExtraVariant | step 3 of Integration plan | VALIDATED |
| F4 | TUI bridges honor variant | 02 T1-T4 | models/palette_variant_gate_test.go, components/palette/variant_gate_test.go | step 4 | VALIDATED (95f0fe625) |
| F5 | /theme command + picker + persistence | 03 T1-T4 | internal/tui/theme_switch_gate_test.go | same file drives handler headless | VALIDATED (3a1604dbb) |
| F6 | Flutter dropdown from registry | 04 T2 | test/theme/variants_gate_test.dart | widget test pumps settings form | VALIDATED (5d26f9c66) |
| F7 | Background matte | 04 T3/T4 | test/widgets/background_matte_gate_test.dart | n/a | VALIDATED (5d26f9c66) |
| F8 | Flutter token mirror | 04 T1 | existing tokens_data_parity_test.dart (auto-extends) | n/a | VALIDATED (5d26f9c66) |
| F9 | TUI live swap (no restart) | 06 T1-T3 | internal/tui/live_swap_gate_test.go | step 4 | VALIDATED (1d8ecf585, -race) |
| F10 | Go user theme file merge/override | 07 T1-T3 | theme/user_gate_test.go | step 5 | VALIDATED (e28a087d7) |
| F11 | Flutter user theme file merge/override | 08 T1-T2 | test/theme/user_theme_gate_test.dart | step 5 | VALIDATED (e15599a65) |
| F12 | Light brightness rule for sociopath | 04 T5 | variants_gate_test.dart (brightness assertion) | step 6 | VALIDATED (5d26f9c66) |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: 2026-12-19, F1-F12 all VALIDATED after Phase-0 review. Row deltas
recorded per control-agent survey: (a) F4 viz-validation row has no dedicated
unit test — viz registry acceptance is covered by the F9 ApplyTheme chain +
manual integration step; (b) F5 live-apply assertion is behavioral in
package tui; (c) F6 paletteVariantNames pinned via grep-shape + registry-size
assertion because a top-level getter reference would break analyze — 04 must
name the getter exactly per C4; (d) F11 asserts at the AppPalette.palettes
seam — 08 must surface merged tokens through that getter; (e) gate files carry
//go:build gate_pending; each impl leaf's sanctioned diff strips its own tag
line(s).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Open Questions

- Q1: RESOLVED by owner ruling 2026-12-19: live TUI swap is in scope (leaf
  06); the foundation tree's restart-applied non-goal is overridden.
- Q2: menubar app (Swift, `menubar/MeeptMenuBar/Models/ClientSettings.swift`)
  keeps its own theme notion — out of scope (user ask covers TUI + Flutter).
- Q3 (non-blocking): in-house variant names "acid" and "ember" are the
  orchestrator's picks; rename by editing tokens.json5 only — the registry
  is data-driven, so nothing else needs to change.

## Notes

- Verified ground truth (2026-12-19 recon, re-confirmed for v2):
  - `theme/tokens.json5`: 3 variants x 18 roles; FrozenRoles/FrozenVariants
    hard-coded at theme/tokens.go:14-22.
  - `internal/tui/models/palette_bridge.go:35`,
    `internal/tui/components/palette/bridge.go:31`: pin
    `theme.FrozenVariants[0]` — the R5 defect.
  - `internal/tui/palette.go`: SetPalette + Current(); sync.Once guards token
    PARSING only, Color* vars are re-pointable — good news for leaf 06;
    the remaining live-swap risk is cached lipgloss.Style structs in
    `a.styles` (DefaultStyles, app.go:245) and child-component style fields.
  - TUI ui_theme plumbing: config.go:50/222/336-338; applied app.go:312-321;
    no slash command exists (command_handler.go:185 switch is the pattern).
  - Flutter dropdown exists with live swap (settings_panel.dart:876-923,
    palette_provider applyTheme); items hard-coded; storage key `ui_theme`
    (storage_service.dart:164).
  - Flutter tokens_data.dart is a hand mirror pinned by
    test/theme/tokens_data_parity_test.dart.
  - Background image Flutter-only; sidebar tint hard-coded green
    (sidebar_home_screen.dart:746); kanban strays board_view.dart:273/471,
    card_tile.dart:38.
- Non-goals (remaining): light themes OTHER than sociopath; TUI background
  image; menubar theming; theme sync between clients beyond shared tokens
  (each client keeps its own ui_theme preference).
