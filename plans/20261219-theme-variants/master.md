---
name: master.md
description: Root orchestrator for the theme-variants tree — 5 new palettes, data-driven registry, TUI /theme command, background matte
version: 1.0.0
author: Hermes Agent
license: MIT
metadata:
  hermes:
    tags: [theming, tui, flutter, tokens, contrast]
---

# Theme Variants + Switcher - Root Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 7 documents (2 test-gate, 5 implementation)
- **Scope:** Add 5 new color variants to the shared token registry, make the
  variant list data-driven, fix the TUI sub-package variant-blindness, add a
  TUI `/theme` picker command, drive the Flutter dropdown + background image
  matte from the active palette, and update docs.

## Goal

The unified-theming foundation (`docs/plans/20260824-unified-theming/`,
COMPLETE, commit 5e3e9d9d4) shipped a shared `theme/tokens.json5` (3 variants
x 18 roles) consumed by both frontends. This tree extends it to the user's
ask: 8 total variants, a data-driven registry so adding a variant is a
one-file edit plus mirror regen, a `/theme` command surface in the TUI that
matches the Flutter settings dropdown, and a theme-matched color matte over
the GUI background image.

Delivered outcomes:
1. Five new variants — nord, gruvbox, onedark, dracula, catppuccin — added
   to `theme/tokens.json5` with a WCAG contrast gate test.
2. New role `backgroundTint` (19 roles): the color drawn over the GUI
   background image so the matte matches each theme.
3. Registry data-driven: `theme.Parse` + both bridges + both dropdowns read
   the variant set from the file, not hard-coded lists.
4. TUI `/theme` slash command: picker modal, persists `rendering.ui_theme`,
   applies on restart (restart-applied stays; hot-reload is a non-goal).
5. TUI sub-packages (`models`, `components/palette`) honor the selected
   variant instead of pinning `FrozenVariants[0]` (cyberpunk) — a live defect
   today: `ui_theme: midnight` renders chat/kanban panels in cyberpunk colors.
6. Flutter: dropdown populated from the palette registry, background matte
   uses `palette.backgroundTint`, token mirror regenerated.

## Architecture

`theme/tokens.json5` stays the single source of truth, Go-embedded via
`theme/embed.go` and hand-mirrored into `ui/flutter_ui/lib/theme/tokens_data.dart`
(a parity test pins the mirror). The Go side has three palette consumers:
`internal/tui/palette.go` (parent package, honors config today),
`internal/tui/viz/colors.go` (honors config today), and two sync.Once bridges
(`internal/tui/models/palette_bridge.go`,
`internal/tui/components/palette/bridge.go`) that today resolve
`theme.FrozenVariants[0]` unconditionally — leaf 02 adds a `SetVariant(name)`
setter and app.go calls it beside the existing `SetPalette` calls. The Flutter
side reads `tokens_data.dart` into `AppPalette`, forwards legacy
`CyberpunkColors.*` getters, and live-swaps via `applyTheme`. The background
image (`assets/images/gui-bg.png`) is Flutter-only; the matte leaf wraps it
with `backgroundTint` at fixed low alpha.

## Interface Contracts

### C1: theme package registry API (Go)

```
// package theme — owner: 01-tokens-registry.md
// changes: FrozenVariants becomes a fallback list; Parse now validates that
// EVERY variant present in the file defines exactly FrozenRoles (new role
// "backgroundTint" joins the frozen role list).
func Names(data []byte) ([]string, error)      // variant keys, file order
func (t Tokens) Names() []string               // sorted keys of the parsed map
var FrozenRoles = []string{ ...18 roles..., "backgroundTint" }  // 19
// Consumers: 02, 03, 05
```

### C2: TUI variant bridges (Go)

```
// package models — owner: 02-tui-variant-switch.md
func SetVariant(name string) error   // re-points role lookups; unknown => error
// package palette (internal/tui/components/palette) — same addition:
func SetVariant(name string) error
// app.go calls models.SetVariant + palette.SetVariant immediately after the
// existing SetPalette/viz.SetPalette block (internal/tui/app.go:312-321).
// Consumers: 05 (docs claim), gates
```

### C3: `/theme` command behavior (Go)

```
// owner: 03-tui-theme-command.md
// "/theme" alone       -> open picker modal listing theme.Names() values,
//                         current selection highlighted
// "/theme <name>"      -> validate; persist rendering.ui_theme into
//                         ~/.meept/client.json5 (pattern: persistVerbosity,
//                         internal/tui/config.go:390); status line:
//                         "theme set to <name> — restart meept tui to apply"
// "/theme <unknown>"   -> error naming valid variants, config untouched
// picker Enter         -> same as "/theme <name>"
// Consumers: 05 (docs), gates
```

### C4: Flutter variant-name helper (Dart)

```
// package theme surface — owner: 04-flutter-palette-sync.md
// lib/theme/app_palette.dart:
List<String> get paletteVariantNames;  // = AppPalette.palettes.keys.toList()
// settings_panel.dart theme dropdown items built from paletteVariantNames,
// NOT the hard-coded 3-item list (settings_panel.dart:913-915).
// AppPalette gains: final Color backgroundTint; (from role 'backgroundTint')
// CyberpunkColors gains: static Color get backgroundTint;
// Consumers: 05 (docs), gates
```

### C5: Background matte rule (Dart)

```
// owner: 04-flutter-palette-sync.md
// widgets/background_image.dart: BackgroundImage draws gui-bg.png with a
// Positioned.fill ColoredBox, color = active palette backgroundTint at
// alpha 0x33 (~20%) beneath the content layer; TintedBackgroundImage keeps
// its explicit tintColor parameter but defaults to backgroundTint at the
// existing tintOpacity instead of the hard-coded greenSuccess call-site at
// sidebar_home_screen.dart:746.
// Consumers: 05 (docs), gates
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00TG | 00TG-go-gate-tests.md | leaf (test-gate) | none | 35K | A |
| 00TF | 00TF-flutter-gate-tests.md | leaf (test-gate) | none | 30K | A |
| 01 | 01-tokens-registry.md | leaf | 00TG | 40K | B |
| 02 | 02-tui-variant-switch.md | leaf | 00TG, 01 | 40K | C |
| 03 | 03-tui-theme-command.md | leaf | 00TG, 01, 02 | 45K | D |
| 04 | 04-flutter-palette-sync.md | leaf | 00TF, 01 | 50K | C |
| 05 | 05-docs-and-registry-guard.md | leaf | 01-04 | 25K | E |

Dispatch order: {00TG, 00TF} -> TESTS_VALIDATED -> {01} -> {02 || 04} ->
{03} -> {05} -> gates.

File ownership (no overlap):
- 00TG owns: `theme/tokens_gate_test.go`, `internal/tui/theme_switch_gate_test.go`,
  `internal/tui/models/palette_variant_gate_test.go`,
  `internal/tui/components/palette/variant_gate_test.go` (new files only).
- 00TF owns: `ui/flutter_ui/test/theme/variants_gate_test.dart`,
  `ui/flutter_ui/test/widgets/background_matte_gate_test.dart` (new files only).
- 01 owns: `theme/tokens.json5`, `theme/tokens.go`, `theme/tokens_test.go`.
- 02 owns: `internal/tui/models/palette_bridge.go`,
  `internal/tui/components/palette/bridge.go`, `internal/tui/app.go`
  (the SetVariant wiring lines), `internal/tui/viz/colors.go` (registry
  validation only).
- 03 owns: `internal/tui/command_handler.go`, `internal/tui/slash.go`,
  `internal/tui/instructions.go`, `internal/tui/modals/theme_picker.go` (new),
  `internal/tui/config.go` (persistTheme), `internal/tui/app.go` (modal
  dispatch line only — serialize with 02's app.go edit: 03 dispatches AFTER
  02 commits).
- 04 owns: `ui/flutter_ui/lib/theme/tokens_data.dart`,
  `ui/flutter_ui/lib/theme/app_palette.dart`, `ui/flutter_ui/lib/theme/colors.dart`,
  `ui/flutter_ui/lib/features/settings/settings_panel.dart` (dropdown items),
  `ui/flutter_ui/lib/widgets/background_image.dart`,
  `ui/flutter_ui/lib/features/home/sidebar_home_screen.dart` (line 746 tint).
- 05 owns: `docs/configuration/theming.md`, `docs/agents/configuration.md`
  (theme mention), `internal/tui/config.go` comment line 50,
  `ui/flutter_ui/lib/core/constants.dart` doc comments.

## Dispatch Protocol

### Phase 0: Test Gate (before ANY implementation dispatch)

Dispatch 00TG + 00TF together via one `delegate_task` call (tasks[] = 2).
Brief: "Write tests ONLY, no implementation. Tests must fail RED for
missing-implementation reasons (including compile failures for not-yet-added
symbols). Do NOT commit. Do NOT run git add."
Validate in-session against the Test Gate matrix below; delta protocol: the
LESSER of plan/tests updates to the GREATER. Commit gate tests; mark
TESTS_VALIDATED.

### Phase 1: Registry (01)

Dispatch 01-tokens-registry.md alone. It turns the gate's registry/contrast
tests green. Commit on pass.

### Phase 2: Parallel pair (02 || 04)

Dispatch 02 and 04 in one `delegate_task` call — Go-side and Dart-side,
file-disjoint. Review each in-session; commit separately.

### Phase 3: Command surface (03)

Dispatch after 02 lands (03 edits app.go where 02 just landed SetVariant
calls; serializing avoids the shared-file race). Review, commit.

### Phase 4: Docs + guard (05) + integration

Dispatch 05 last (needs the final variant list + behavior). Then run the
Integration Test Plan; full-suite gates; mark COMPLETE.

Review is in-session (main model) at every phase — never a delegated
reviewer. Re-dispatch on gaps, max 3 cycles per leaf.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts C1-C5 satisfied exactly (names, paths, signatures)
- [ ] All specified files created/modified at exact paths; ownership table honored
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
  `ui/flutter_ui/lib/theme/`; no `print`, use the app logger; no top-level
  `dart:io` in shared code (kIsWeb guards).
- **Naming:** lowercase variant names (nord, gruvbox, onedark, dracula,
  catppuccin); role keys are lowerCamel (backgroundTint).
- **Comments explain WHY; no TODO/placeholder artifacts in landed work.**
- **Never edit the three existing variants' committed hexes** — cyberpunk is
  pinned as the zero-visual-diff default by parity tests; midnight/solarized
  only gain the new backgroundTint role.
- Leaf agents: do NOT commit, do NOT git add; the orchestrator handles git.

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "On Flutter it'd be a dropdown under settings, maybe a menu option somewhere on TUI" | Flutter dropdown already exists — 04 makes it registry-driven; 03 adds TUI `/theme` picker | TestThemeCommand*, variants_gate_test.dart |
| R2 | "generate 5 more ... good comparable color contrasts ... best color practices for UI" | 01 adds nord/gruvbox/onedark/dracula/catppuccin | TestVariantSet, TestContrastWCAG |
| R3 | "color matte on the background image that matches the theme" | C5 + 04 matte leaf; C1 backgroundTint role | background_matte_gate_test.dart |
| R4 | "theme function which has everything centralized for easy future modification (colors changed arbitrarily)" | C1 data-driven registry: adding a variant = tokens.json5 + mirror regen, no Go/Dart code edits | TestParseExtraVariant |
| R5 | "theme should be consistent between TUI and Flutter (at least colors)" | 01 shared tokens + 02 bridge fix (closes today's cyberpunk-pinned sub-package defect) + parity tests | palette_variant_gate_test.go, tokens_data_parity_test.dart |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00TG go gate tests | PENDING | 0 | |
| 00TF flutter gate tests | PENDING | 0 | |
| 01 tokens registry | PENDING | 0 | |
| 02 tui variant switch | PENDING | 0 | |
| 03 tui theme command | PENDING | 0 | |
| 04 flutter palette sync | PENDING | 0 | |
| 05 docs and guard | PENDING | 0 | |
| Integration gates | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until both test-gate leaves
reach TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00TG | 15m | 60 | full (test design) | none |
| 00TF | 15m | 60 | full (test design) | none |
| 01 | 20m | 80 | full (color judgment) | none |
| 02 | 20m | 70 | low (wiring to pinned C1/C2) | none |
| 03 | 25m | 110 | full (modal + persistence) | none |
| 04 | 25m | 100 | full (widget + mirror regen) | none |
| 05 | 15m | 40 | low (doc edits to settled facts) | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; thinking `low` briefs open with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."
Orchestrator stall-steers at ~1.5x wall, audits tool calls at 2x.

## Integration Test Plan

1. `go build ./...` and `go test ./theme/... ./internal/tui/...` green.
2. `cd ui/flutter_ui && flutter analyze && flutter test` green.
3. Registry-driven proof: add a scratch 9th variant to tokens.json5, run
   `go test ./theme/` — parse/contrast gate picks it up with zero code edits
   (then remove it).
4. Cross-surface parity: set `rendering.ui_theme: dracula` in
   `~/.meept/client.json5`; start the TUI — chat, kanban, sidebar, viz all
   render dracula (this is the 02 fix; before it, models/palette sub-packages
   stayed cyberpunk). Pick dracula in the Flutter settings dropdown — the
   whole app plus background matte switches live.
5. `/theme` round-trip: `/theme catppuccin` persists the key; restart applies.
6. Stray guards still green: `go test ./internal/tui/ -run TestNoStrayColorLiterals`;
   no raw `Color(0x` outside lib/theme in Flutter (kanban's 3 known strays are
   folded into 04's file list).

## Test Gate

Test leaves: 00TG-go-gate-tests.md, 00TF-flutter-gate-tests.md — dispatched
in Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | 8-variant registry + backgroundTint role | 01 T1/T2 | theme/tokens_gate_test.go:TestVariantSet, TestRoleSetComplete | n/a — data file | PENDING |
| F2 | WCAG contrast gate | 01 T3 | TestContrastWCAG | n/a — test IS the gate | PENDING |
| F3 | Data-driven Parse (no hard-coded names) | 01 T4 | TestParseExtraVariant | step 3 of Integration plan | PENDING |
| F4 | TUI bridges honor variant | 02 T1-T3 | models/palette_variant_gate_test.go, components/palette/variant_gate_test.go | step 4 of Integration plan (manual TUI boot) | PENDING |
| F5 | /theme command + picker + persistence | 03 T1-T4 | internal/tui/theme_switch_gate_test.go | same file drives handler headless | PENDING |
| F6 | Flutter dropdown from registry | 04 T2 | test/theme/variants_gate_test.dart | widget test pumps settings form | PENDING |
| F7 | Background matte | 04 T3/T4 | test/widgets/background_matte_gate_test.dart | n/a | PENDING |
| F8 | Flutter token mirror | 04 T1 | existing tokens_data_parity_test.dart (auto-extends) | n/a | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: (none yet)

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Open Questions

- Q1 (owner, non-blocking): TUI stays restart-applied per the 2026-08
  non-goal in the foundation tree. If live hot-swap in the TUI is wanted,
  that is a separate follow-up tree (DefaultStyles rebuild + mid-session
  repaint), not a scope increase here.
- Q2: the menubar app (`menubar/`, Swift) has its own `ClientSettings.swift`
  theme notion — out of scope for this tree (colors surface here is TUI +
  Flutter only, per the user ask).

## Notes

- Verified ground truth (2026-12-19 recon):
  - `theme/tokens.json5`: 3 variants x 18 roles; `theme/tokens.go:14-22`
    holds FrozenRoles + FrozenVariants (hard-coded — leaf 01 makes Parse
    file-driven; the two lists stay as validation baselines).
  - `internal/tui/models/palette_bridge.go:35` and
    `internal/tui/components/palette/bridge.go:31` both resolve
    `theme.FrozenVariants[0]` — cyberpunk, always. This is the consistency
    defect R5's plan element closes.
  - TUI `ui_theme` config plumbing: `internal/tui/config.go:50,222,336-338`;
    applied at `internal/tui/app.go:312-321`; no slash command exists.
  - Flutter dropdown already offers the 3 variants with live swap
    (`settings_panel.dart:876-923`, `palette_provider.dart applyTheme`);
    items are hard-coded; storage key `ui_theme`
    (`services/storage_service.dart:164`).
  - Flutter `tokens_data.dart` is a hand-mirrored copy of tokens.json5
    (pinned by `test/theme/tokens_data_parity_test.dart`).
  - Background image is Flutter-only (`assets/images/gui-bg.png`,
    `widgets/background_image.dart`); sidebar tint hard-coded to
    greenSuccess (`sidebar_home_screen.dart:746`).
  - Known Flutter strays: `board_view.dart:273,471`, `card_tile.dart:38`
    raw `Color(0x...)` — folded into leaf 04.
- Non-goals (carried from the foundation tree): light themes; TUI theme
  hot-reload; TUI-side background image; menubar app theming.
