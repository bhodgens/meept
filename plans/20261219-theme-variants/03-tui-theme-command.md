# TUI Theme Command - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD — the gate test
> `internal/tui/theme_switch_gate_test.go` already exists and is committed;
> make it pass. Do NOT delete, skip, weaken, or rewrite it. Do NOT commit.
> Do NOT run git add. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** `/theme` slash command: picker modal, direct-set form, persist
  `rendering.ui_theme`, live apply via tui.ApplyTheme (C7).
- **Dependencies:** 00TG, 01, 02, 06 (ApplyTheme exists; app.go settled)
- **Estimated Context:** 45K
- **Dispatch note:** starts ONLY after leaf 06 commits (app.go chain).
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Give the TUI the same theme surface the Flutter settings dropdown has
(R1): `meept tui` → `/theme` opens a picker of every registry variant
with the current one highlighted; `/theme <name>` sets and APPLIES it in
the same session via `tui.ApplyTheme` (C7, landed by leaf 06). Both paths
persist to the client config file so the choice survives restart. This
makes the TUI/GUI theme vocabulary and swap behavior identical without any
file editing by the user.

## Context

- `internal/tui/command_handler.go:185+` — `switch name { case "help": ... }`
  dispatch. Add `case "theme":`.
- `internal/tui/slash.go` — autocomplete/usage list for slash commands.
- `internal/tui/config.go:390` — `persistVerbosity(path, level string)` —
  the atomic read-modify-write of client.json5 to copy for ui_theme
  (config path is `clientConfigPath` from `LoadClientConfigPath()`).
- `internal/tui/modals/project_prompt.go` — modal component pattern
  (visible/selected/update/view) to model the picker on.
- `internal/tui/modal.go` + `app.go` — how modals are shown and routed
  through Update.
- `theme` package: `theme.TokensJSON5`, `theme.Parse`, `(Tokens).Names()`
  (C1) enumerate the variants; `SetPalette` (palette.go:142) validates a name.

## Verified Anchors

- internal/tui/command_handler.go:185 - case "help": - switch pattern
- internal/tui/config.go:50,222,336-338 - UITheme field + default - persistence target
- internal/tui/config.go:390 - persistVerbosity - persist idiom to mirror
- internal/tui/modals/project_prompt.go:22 - ProjectPromptModal - modal pattern
- internal/tui/app.go:312-321 - startup palette block - where the initial theme is applied (post-06: via tui.ApplyTheme)
- internal/tui/slash.go - command registry - add "theme" entry here

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// behavior contract C3 (master.md):
//  "/theme"        -> opens theme picker modal
//  "/theme <name>" -> tui.ApplyTheme(name); on success persist
//                     rendering.ui_theme=<name> + status "theme set to <name>";
//                     on failure the error names valid variants, config untouched
//  invalid name    -> error status listing valid variants; no persist
```

### What This Leaf Consumes

- C1 Names - `theme.Parse(theme.TokensJSON5).Names()` - owner 01
- C2 SetVariant semantics (picker highlights what app.go applied at startup) - owner 02

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Direct-set form + persistence | Modify: internal/tui/command_handler.go; Test: covered by gate + new handler tests | `go test ./internal/tui/ -run TestThemeCommand` | unknown command today | pass | Given "/theme nord"; When handled; Then config file has nord AND Current().Primary equals nord primary in the same session |
| T2 | Picker modal | Create: internal/tui/modals/theme_picker.go | `go test ./internal/tui/modals/ -run TestThemePicker` | n/a (new) | pass | Given picker; Then every Names() entry listed, current ui_theme highlighted, Enter selects -> same path as T1 |
| T3 | Wire modal into app Update/render + slash autocomplete | Modify: internal/tui/app.go (routing lines), internal/tui/slash.go, internal/tui/instructions.go | `go test ./internal/tui/ -run 'TestApp_Init\|TestSlash'` + `go build ./...` | n/a | pass | Given typing "/th"; Then "theme" autocompletes |
| T4 | Golden/render coverage for the picker | Test: extend existing golden test file pattern (golden_views_test.go) | `go test ./internal/tui/ -run TestGolden` | n/a | pass | Given picker rendered; Then golden stable |

Status/persistence notes:
- Persist with the same atomic pattern as persistVerbosity; on write error,
  report it and do NOT claim success.
- The command updates the in-memory config value too, so a second `/theme`
  in one session highlights the new pick.
- All UI text lowercase (repo rule).

## Self-Verification Checklist

- [ ] Gate test `TestThemeCommand` green without editing the gate file
- [ ] `/theme` (no arg) opens picker; Esc closes it, config untouched
- [ ] Unknown variant: error lists valid names; file untouched
- [ ] persist + live apply both happen: /theme nord repaints without restart
      (ApplyTheme return green) and the file carries nord
- [ ] gofmt clean; `go build ./...` green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [tails]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] C3 behavior matched exactly (both command forms, both outcomes)
- [ ] Uses tui.ApplyTheme (C7) — do NOT hand-roll a second rebuild sequence
- [ ] app.go diff is confined to modal routing (02's palette-block edit landed
      first; verify no collision)
- [ ] Picker derives the list from theme.Names() — adding a tokens.json5
      variant needs zero code here

Output: APPROVED or specific gaps with file + line references.

## Notes

- If the modal plumbing in app.go uses a modal-kind switch, add the new kind
  there; mirror the pending_changes modal if it is the closer pattern.
- Do not touch config.go's schema — UITheme already exists; only a persist
  helper is new.
