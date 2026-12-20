# Leaf 04-01 — Go tokens and default flip

## DISPATCH INSTRUCTION

Implementer: add the `meept` variant to the frozen token file, update the pin
that counts variants, and make it the default for the daemon and the shipped
config. Do NOT commit. Do NOT run `git add`.

Parent: `orchestrator.md` (branch 04)
Scope: `theme/tokens.json5`, `theme/tokens_gate_test.go`, `internal/tui/config.go`,
`config/meept.json5`, `docs/workflows/theming.md`.
Dependencies: root gate validated.
Estimated context: 40K.

## Goal

Register one new palette variant that keeps the pre-theme orange and green motif
with no blue role, and make it the shipped default without changing `cyberpunk`.

## Meta

- Parent: `orchestrator.md` (branch 04)
- Scope: as listed above, 5 files.
- Dependencies: root gate validated.
- Estimated context: 40K.

**Budget:** 25 min wall | 80 tool calls | thinking tier: full | gate exception:
`go test ./theme/... ./internal/tui/...` ~40 s.

## Tasks

### 1. Add the variant

In `theme/tokens.json5`, add a block after `cyberpunk`. Copy all 18 roles from
`cyberpunk` verbatim, then change exactly two:

```
"info":      "#FFAA33",   // was #3399FF (blueInfo)
"textMuted": "#8A93A3",   // was #6B7280; 4.5:1 on #000 and #1A1A1A
```

Header comment style: match the existing `acid` / `ember` blocks, one line
explaining the scheme (for example: "meept — the shipped house palette: the
original GUI orange and green, no blue role.").

### 2. Update the pin

`theme/tokens_gate_test.go` `TestVariantSet` pins the variant count (9 today).
Update the count and add `meept` to the expected set. Do not loosen the test into
a range; keep it exact.

There is a SECOND exact pin the first draft missed:
`theme/tokens_test.go` `TestNamesFileOrder` pins the 9-name file order. It must
grow to 10 with `meept` in its file position, or the theme package fails.

### 3. Flip the default in Go

- `internal/tui/config.go`: the `UITheme` doc comment says `default: "cyberpunk"`.
  Change the documented default and the actual default assignment to `meept`.
  There are two sites: the field doc at :63 and the missing-field warn default at :350.
- Verify with `grep -rn "cyberpunk" internal/tui/config.go internal/config/` that no
  other default site carries `cyberpunk` as a fallback.

### 4. Flip the shipped config

`config/client.json5`: set `rendering.ui_theme` to `meept` (line ~83).

CORRECTION (measured by leaf 04-01, 2026-12-19): this leaf first named
`config/meept.json5`, which is wrong twice over — it has no `rendering` block and
is not decoded into `tui.ClientConfig`; `RenderingConfig` comes from
`config/client.json5` via `LoadClientConfigPath`. Adding the key to meept.json5
would have been dead config.

### 5. Docs

`docs/configuration/theming.md`: the 9-variant table becomes 10. Add a row for
`meept` stating the motif and the two changed roles, and note it is the default.

CORRECTION (measured by leaf 04-01): the leaf first said `docs/workflows/theming.md`,
which does not exist. The real document is `docs/configuration/theming.md`.
Regenerate any generated doc that embeds the variant list (`make docs` if such a
target exists; otherwise report the file list).

## Interface Contract

Registers variant `meept` with the frozen 18-role set. Exposes nothing else.
Branch leaf 02 mirrors these exact values into Dart and must not invent others.

## Self-Verification Checklist

- [ ] `go build ./...` clean.
- [ ] `go test ./theme/... -count=1` green, including the updated exact-count pin.
- [ ] `go test ./internal/tui/... -count=1` green (registry guard included).
- [ ] `git diff theme/tokens.json5` shows ZERO changes inside the `cyberpunk` block.
- [ ] `meept` block has exactly 18 keys; compare with `cyberpunk` by parsing.
- [ ] Default resolution: read the resolved config and confirm `meept`.

## Review Checklist

- [ ] Only two roles differ from `cyberpunk`.
- [ ] Pin remains exact (no range, no skip).
- [ ] No hard-coded variant list introduced anywhere.
- [ ] Docs table updated and generated docs regenerated.
- [ ] `config/meept.json5` states the default explicitly.

## Do NOT commit
