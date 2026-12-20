# Leaf 05-02 — Overwatch view and key parity

## DISPATCH INSTRUCTION

Implementer: add `ViewOverwatch`, re-number the numbered views to the shared
section order, and move memory/search/activity/kanban to palette-only.
Do NOT commit. Do NOT run `git add`.

Parent: `orchestrator.md` (branch 05)
Scope: `internal/tui/app.go` (view enum, key handling, help), a new
`internal/tui/overwatch_view.go`.
Dependencies: leaf 05-01.
Estimated context: 55K.

## Goal

Give the TUI the same seven numbered sections as the GUI, with a working
overwatch board, and update every order-pinning test on purpose.

## Meta

- Parent: `orchestrator.md` (branch 05)
- Scope: view enum, key map, help modal, new view file, order tests.
- Dependencies: leaf 05-01.
- Estimated context: 55K.

**Budget:** 25 min wall | 90 tool calls | thinking tier: full

## Tasks

### 1. Enum

Add `ViewOverwatch` to `ViewType` after `ViewAgents`
(`internal/tui/app.go:46-60`), keeping `ViewActivity` and `ViewKanban` last.

### 2. Key map (TUI-C2)

Do NOT invent keys. Reuse the configured set and add one:

```
c chat  s sessions  l plans  t tasks  e agents  o overwatch (new)  q queue
```

(`projects` takes `p`; `view_plans` moves to `l`.)

- Read the existing bindings from `clientConfig.Keybindings.CommandPalette`
  (`internal/tui/config.go:194-210`).
- Remap `projects` from `o` to `p`, and `view_plans` from `p` to `l` (owner
  answer 1). Update the config defaults AND the docs comment beside them.
- Add `ViewOverwatch` with default `o`.
- Document the swap in the help modal so a user who had `p` for plans sees why it
  changed.
- The rail renders `LayoutKey + glyph`, so a custom binding changes the rail
  automatically.
- memory, search, activity and kanban keep their letters and get no rail slot.

### 3. Overwatch view

New `internal/tui/overwatch_view.go`:

- Header: project name and mission count.
- Rows: one per mission, name and phase progress, status colour by state.
- Asks badge: count from the attention feed when available.
- Empty state: `no missions for this project`.
- Data comes from the same RPCs the GUI uses (`project.missions`,
  `attention.list`); reuse the existing RPC client, do not add a method.

### 4. Tests to update deliberately

Every test that pins view order or a key binding must be checked in this commit and the
report must list them: `internal/tui/app_test.go`, any `tab order` pins, and the
help-modal expectations. Do not delete assertions; update the expected order.

### 5. Help modal

The `?` dialog lists the seven section keys (read from config) plus the
palette-only views and their letters.

## Interface Contract

`ViewOverwatch` is the last numbered intent before the palette-only views.
Section order is shared with the GUI and must not diverge.

## Self-Verification Checklist

- [ ] `go build ./...` clean.
- [ ] `go test ./internal/tui/... -count=1` green.
- [ ] `TestTUIViewKeys` and `TestTUIUnnumberedViews` green.
- [ ] `TestViewOverwatchRenders` and `TestViewOverwatchEmpty` green.
- [ ] Palette still reaches memory, search, activity, kanban.
- [ ] Help modal lists all keys.

## Review Checklist

- [ ] No new key collides with an existing binding (checked against config defaults).
- [ ] Order matches GUI `GuiSection` exactly.
- [ ] Overwatch reuses existing RPCs, adds none.
- [ ] Updated tests are listed in the report, none deleted.

## Do NOT commit
