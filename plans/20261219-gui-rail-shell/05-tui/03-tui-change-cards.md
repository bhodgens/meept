# Leaf 05-03 — TUI change cards

## DISPATCH INSTRUCTION

Implementer: render pending changes as decision cards in the context panel and
wire `ctrl+d` to that surface. Do NOT commit. Do NOT run `git add`.

Parent: `orchestrator.md` (branch 05)
Scope: `internal/tui/panel.go` (changes body), new
`internal/tui/change_card.go`, `internal/tui/app.go` (key).
Dependencies: leaf 05-02.
Estimated context: 50K.

## Goal

Give the TUI the same change-card anatomy as the GUI so one product has one way
of showing a decision.

## Meta

- Parent: `orchestrator.md` (branch 05)
- Scope: panel changes body, card widget, key binding.
- Dependencies: leaf 05-02.
- Estimated context: 50K.

**Budget:** 25 min wall | 90 tool calls | thinking tier: full

## Tasks

### 1. Card renderer (TUI-C3)

New `internal/tui/change_card.go`:

```
file change                     4m
approve 2 changes in theme/?
why: 2 files · +41/-0 · oldest 4m
rec: A · approve all
 A  approve all                       apply
 B  review one by one
```

Rules: bordered box, 1-cell padding, tag row dim, question at `textPrimary`,
`why:` line with a 2-cell left rule in `border`, recommendation in `secondary`,
option keys in `primary`, recommended option marked. Width follows the panel; text
wraps, it never truncates the question.

### 2. Data

Use the pending changes the TUI already tracks (`pendingChangesCount` and the
existing `changes.list` fetch used by the pending-changes modal). Build the same
fields the GUI builds: question, why line, options A/B, recommendation key.

### 3. Key

`ctrl+d` opens the panel on the `changes` tab, and opens the panel if hidden.

Owner answer Q7: the existing pending-changes MODAL is REPLACED by this panel
view. Delete `internal/tui/modals/pending_changes.go` and its wiring in
`internal/tui/app.go`, and move the accept confirmation into the card's option
row so a destructive accept still requires a deliberate second action. Record in
the report which modal tests moved and which were deleted.

### 4. Resolve

Option `A` resolves through the same path the modal used. Option `B` opens the
per-file list. After a resolve, the card disappears and the status chip count
drops.

### 5. Empty state

Zero changes renders `nothing pending.` in the panel, not an empty box.

## Interface Contract

```go
type ChangeCard struct{ /* fields mirroring GUI ChangeCardModel */ }
func (c ChangeCard) Render(width int) string
```

Field names mirror the GUI model so the same JSON can feed both.

## Self-Verification Checklist

- [ ] `go build ./...` clean.
- [ ] `go test ./internal/tui/... -count=1` green, including
      `TestTUIChangeCard`, `TestTUIChangeCardResolve`, `TestTUIChangeCardEmpty`.
- [ ] Question text wraps at 34 cells without truncation.
- [ ] `ctrl+d` opens the changes tab; `esc` closes the panel.
- [ ] No `info` role; no literal hex.

## Review Checklist

- [ ] Card order matches GUI-C4 exactly.
- [ ] Recommendation shown only when the data supports it.
- [ ] Old modal is gone; no duplicate change surface remains.
- [ ] Chip count follows the resolve.

## Do NOT commit
