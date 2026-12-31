# meept-lite client palette = B (256-colour)

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** internal/sharedclient/colors.go mapped to palette B; small test
- **Dependencies:** 00T-token-gate
- **Estimated Context:** 15K
- **Budget:** wall 15m | tool calls 50 | thinking tier low
- **Budget exceptions:** `go test ./internal/sharedclient/` (~10s)
- **Concurrency Group:** G1

## Goal

Set the meept-lite (termbox 256-colour) palette to the nearest xterm-256 entries for palette B, and pin the mapping in a test.

## Context

termbox uses 256-colour indices. Compute the nearest xterm-256 entry for B's roles: prompt primary #FF6600, text #E8E9EC, muted #9AA1AE, error #FF4D72, success #00D9A0. Background stays `termbox.ColorDefault` (transparency).

## Verified Anchors

- internal/sharedclient/colors.go:9-19 consts (ColorOrange 208, ColorWhite 255, ColorGrey 242, ColorMuted 242, ColorError 196, ColorSuccess 35)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
ColorOrange, ColorWhite, ColorGrey, ColorMuted, ColorError, ColorSuccess (names unchanged)
```

### What This Leaf Consumes

master.md C2

## Tasks

| T1 | Compute nearest 256 indices and update the consts | Modify: internal/sharedclient/colors.go | `go build ./internal/sharedclient/` | PASS | Given B hexes; When mapped; Then each const is the nearest xterm-256 index |
| T2 | Pin the mapping | Create: internal/sharedclient/colors_test.go | `go test ./internal/sharedclient/ -run TestLitePaletteMatchesB` | PASS | Given consts; When compared to the xterm table; Then matches B |

## Self-Verification Checklist

- [ ] Test passes
- [ ] No other package imports changed
- [ ] Background remains ColorDefault

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Constants are the nearest xterm-256 entries
- [ ] Comment records the source hex per const

Output: APPROVED or specific gaps with file + line references.

