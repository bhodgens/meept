# TUI Live Swap - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate test
> `internal/tui/live_swap_gate_test.go` already exists and is committed;
> make it pass. Do NOT delete, skip, weaken, or rewrite it. Do NOT commit.
> Do NOT run git add. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Make the TUI apply a theme mid-session: `tui.ApplyTheme(name)`
  re-points every palette source, rebuilds cached styles, forces a repaint.
- **Dependencies:** 02 (bridges mutable; app.go chain settled)
- **Estimated Context:** 45K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C2 (after 02 commits, before 03 dispatches)

## Goal

Owner ruling 2026-12-19 (R6): `/theme` must swap live, no restart. Today
every palette source is startup-only, `app.styles` is built once
(app.go:245 `DefaultStyles()`), and pkg-level style vars freeze at init in
two places. This leaf adds the one canonical live-swap entrypoint (C7) that
startup and the runtime command both call.

## Context

- `internal/tui/palette.go` — `SetPalette` (line 142) re-points the package
  Color* vars from `theme` tokens; `Current()` (line 158). Token PARSING is
  sync.Once-guarded (fine); the vars themselves are re-pointable.
- `internal/tui/viz/colors.go` — `SetPalette(name)` already re-points vars.
- `internal/tui/models/palette_bridge.go`, `components/palette/bridge.go` —
  `SetVariant` added by leaf 02.
- `internal/tui/styles.go` — `DefaultStyles()` builds the full Styles struct
  from the package Color* vars; app.go:245 calls it once.
- Cached-style audit targets (foundation-tree recon, re-verify):
  `internal/tui/selfimprove.go` si* style vars, `models/sessions.go`
  archivedRowStyle — pkg-level styles frozen at init. Either convert them to
  functions of the current palette or re-point them inside ApplyTheme.
- Repaint: bubbletea v2 (`charm.land/bubbletea/v2`) — resend
  `tea.WindowSizeMsg{Width, Height}` with current dims to force full redraw;
  grep how the app stores last width/height first.

## Verified Anchors

- internal/tui/palette.go:142,158 - SetPalette, Current - the re-point chain start
- internal/tui/app.go:245 - a.styles = DefaultStyles() - single call site to re-run
- internal/tui/app.go:312-321 - NewApp palette block - replace with ApplyTheme call
- internal/tui/styles.go - DefaultStyles - derives from Color* vars (verify all reads happen inside)
- internal/tui/selfimprove.go - si* pkg-level styles - audit target
- internal/tui/models/sessions.go - archivedRowStyle - audit target

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// package tui — C7:
func ApplyTheme(name string) error
// NewApp uses it for startup too (same chain, fail-soft: warn + defaults).
```

### What This Leaf Consumes

- C2 SetVariant (models, palette bridges) - owner 02
- SetPalette/viz.SetPalette (existing) - foundation tree

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | ApplyTheme chain | Modify: internal/tui/palette.go | `go test ./internal/tui/ -run TestApplyTheme` | undefined | pass | Given ApplyTheme("nord"); Then the 4 setters ran and error==nil; unknown name -> error, prior theme intact |
| T2 | Styles rebuild + repaint | Modify: internal/tui/palette.go or app.go (chain + WindowSizeMsg resend inside the tea.Model method ApplyTheme calls when an app exists — keep it callable pre-app) | same gate | styles stale after swap | pass | Given constructed app; When ApplyTheme; Then a.styles differ per new palette AND one repaint msg emitted |
| T3 | Cached-style audit | Modify: selfimprove.go, models/sessions.go (+ any grep-found pkg-level lipgloss.Style init vars in internal/tui) | `go test ./internal/tui/... && grep -rn 'lipgloss.NewStyle()' internal/tui --include='*.go' \| grep -v _test \| grep '^\S*:.*var '` | n/a | pass | Given post-swap render path; Then no pkg-level frozen style survives that bakes old hexes (convert to funcs or refresh in ApplyTheme) |
| T4 | Startup uses ApplyTheme | Modify: internal/tui/app.go:312-321 block | `go test ./internal/tui/ -run TestApp_Init && go build ./...` | n/a | pass | Given NewApp with ui_theme; Then identical behavior to today via the shared chain |

T2 detail: DefaultStyles() reads the package vars, so after T1's re-point a
simple `a.styles = DefaultStyles()` refresh is correct — the hard part is
COMPONENTS that copied styles into their own fields at construction (sidebar
modals, approval cards — grep `styles Styles` / `ModalStyles` struct fields).
Enumerate them in the report; wire a re-seed for any that render after
startup (modal constructors run per-open, so most self-heal — prove it per
component, don't assume).

## Self-Verification Checklist

- [ ] Gate test green; no gate edits
- [ ] Startup path unchanged in behavior (T4): same defaults, same logs
- [ ] Audit report lists every pkg-level style found and its disposition
- [ ] Fail-soft: ApplyTheme error never panics; prior palette intact on error
- [ ] gofmt clean; `go build ./...` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [tails]
3. **Deviations:** [none / list]
4. **Cached-style census:** [every frozen style var found -> fix applied]

## Review Checklist (For Review Agent)

- [ ] C7 sequence exactly as pinned (4 setters -> styles rebuild -> repaint)
- [ ] Race story sound: swap happens on the program goroutine (Update),
      never from another goroutine mid-frame
- [ ] No golden-test regressions (run `go test ./internal/tui/ -run TestGolden`)
- [ ] app.go diff confined to the palette block (03 adds routing later)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do NOT persist config here (leaf 03 owns persist) and do NOT add the
  slash command — chain boundary discipline; ApplyTheme is mechanism only.
