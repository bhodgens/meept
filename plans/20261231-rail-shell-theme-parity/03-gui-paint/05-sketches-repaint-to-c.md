# Repaint the six house sketches to palette C

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. After writing a file, do NOT read
> it back. Report files touched, verify output, deviations, and a
> `Discovered issues` section (empty allowed). Report suspected-wrong gate
> tests to the orchestrator instead of editing them.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** docs only: :root blocks of the five house sketches and the 02 GUI mockup
- **Dependencies:** 01 (tokens C published)
- **Estimated Context:** 15K
- **Budget:** wall 15m | tool calls 40 | thinking tier low
- **Budget exceptions:** none
- **Concurrency Group:** G2

## Goal

Repaint the five house sketches and the 02 rail-split GUI mockup to the C ladder so mockups and the registry agree.

## Context

Old house ladder: #000000/#1A1A1A/#2A2A2A/#333333/#E0E0E0/#8A93A3. New (C): bg #000000, panel/fill 1 #0E0E10, fill 2 #16161A, rule/border #2C2C31, text #E0E0E0, muted #8A8F98, dim #52555B, ruleStrong #212126. Accents unchanged (primary #FF6600, bright #FF8800, dark #CC5500, green #00FFAA, warn #FFCC00, err #FF3366, amber #FFAA33).

## Verified Anchors

- sketches/session-sidebar-top/index.html:2-3
- sketches/composer-modes/index.html:2-4
- sketches/collections/index.html:2-3
- sketches/session-citizens/index.html:2-3
- sketches/settings-tools/01-variation-a-section-rail.html:2-6
- sketches/gui-layouts/02-variant-a-rail-split.html:8-14 (--bg, --sur, --sur2, --sur3, --bd, --tx, --muted; --sur3 = #212126)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Six sketches with C :root blocks
```

### What This Leaf Consumes

master.md C1

## Tasks

| T1 | Rewrite the :root values (variables only, no layout edits) | Modify: the six files | `grep -c '#1A1A1A\|#2A2A2A\|#333333\|#8A93A3' <files>` == 0 in :root | PASS | Given files; When grep; Then zero old ladder values |
| T2 | Render each to PNG to confirm no visual break | Run headless Chrome screenshots into sketches/palette-compare/shots/ | files exist | PASS | Given files; When captured; Then each renders |

## Self-Verification Checklist

- [ ] Old ladder hexes gone from the six files
- [ ] No layout CSS changed
- [ ] Screenshots exist

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified/deleted path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** none / list with evidence

## Review Checklist (For Review Agent)

- [ ] Only colour variables changed
- [ ] 02 and the house sketches now agree

Output: APPROVED or specific gaps with file + line references.
