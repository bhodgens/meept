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

Digits select exactly:

```
1 chat  2 sessions  3 plans  4 tasks  5 agents  6 overwatch  7 queue
```

Remove digits from memory, search, activity and kanban. Keep their palette
entries. If they already have letters (`m`, `/`, `a`, `b`), keep those letters and
document them in the help modal.

### 3. Overwatch view

New `internal/tui/overwatch_view.go`:

- Header: project name and mission count.
- Rows: one per mission, name and phase progress, status colour by state.
- Asks badge: count from the attention feed when available.
- Empty state: `no missions for this project`.
- Data comes from the same RPCs the GUI uses (`project.missions`,
  `attention.list`); reuse the existing RPC client, do not add a method.

### 4. Tests to update deliberately

Every test that pins view order or a digit key must change in this commit and the
report must list them: `internal/tui/app_test.go`, any `tab order` pins, and the
help-modal expectations. Do not delete assertions; update the expected order.

### 5. Help modal

The `?` dialog lists the seven digit keys plus the palette-only views and their
letters.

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

- [ ] No digit collides with a palette-only view.
- [ ] Order matches GUI `GuiSection` exactly.
- [ ] Overwatch reuses existing RPCs, adds none.
- [ ] Updated tests are listed in the report, none deleted.

## Do NOT commit
