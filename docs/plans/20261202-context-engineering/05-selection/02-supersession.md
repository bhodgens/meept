# Supersession Marks — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (selection_test.go: TestSupersessionMark). Do NOT edit
> gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Reversible stale marks: identifier-Jaccard supersession
  detection between earlier/later blocks; marked blocks demoted in
  selection (never deleted); marks stored on Conversation (in-memory,
  per session lifetime).
- **Dependencies:** 01-protected-set-idf.md
- **Estimated Context:** 60K
- **Budget:** wall 20m | calls 90 | thinking full
- **Budget exceptions:** internal/agent sweep ~130s
- **Concurrency Group:** B

## Goal

When a later block's identifier set overlaps an earlier block at Jaccard
>= 0.5 AND the later block dominates (harness proxy for ReCAP's attention
dominance: later block is longer by tokens AND is an edit/write/tool-
result class that supersedes context), mark the earlier block stale.
Stale blocks rank below unmarked at equal score and cannot serve as
dependency-expansion predecessors (leaf 03 consumes this). Marks are
in-memory, reversible (config clear + auto-clear when a NEWER block
re-references the stale block's identifiers — revival beats staleness),
and NEVER delete or alter stored text.

## Context

- ReCAP rule (report section 3, methodology 3): Jaccard threshold 0.5;
  attention-dominance harness proxy: later.tokens > earlier.tokens * 1.5
  OR later is edit/write class referencing the same file. Keep both
  conditions configurable? No — pin the proxy; document the divergence
  from attention dominance (we cannot see attention; report caveat).
- Marks ride Conversation state: NEW file internal/agent/conversation_marks.go
  (file-disjoint from all other leaves) with mark/clear/query accessors
  keyed by message index. Not persisted: session lifetime only (restore
  starts clean — acceptable, marks are advisory; document).
- blockscore/supersession.go: pure Jaccard + dominance functions
  (stdlib-only).

## Verified Anchors

- internal/agent/blockscore/ — leaf-01 package (identifiers exported there)
- internal/agent/conversation.go:132 — MessageClassification (style
  reference for in-memory metadata; do not modify)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package blockscore
func Jaccard(a, b map[string]struct{}) float64
func Superseded(earlier, later IdentifierInfo) bool  // Jaccard>=0.5 AND dominance proxy
package agent (conversation_marks.go, on Conversation)
func (c *Conversation) MarkStale(idx int)
func (c *Conversation) ClearStale(idx int)
func (c *Conversation) StaleSet() map[int]struct{}   // copy
// SelectBlocks consumes: stale blocks get score penalty kappa=2.0
// standardized units (ReCAP kappa; config override selection.stale_penalty)
```

### What This Leaf Consumes

- blockscore identifiers (leaf 01); SelectBlocks scoring (leaf 01 —
  ADD the penalty term in THIS leaf: one-hunk edit to selection.go,
  coordinate file ownership — selection.go is leaf-01's file; this leaf
  gets an explicit ownership grant for that one hunk).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | blockscore/supersession.go: Jaccard + Superseded (pure; dominance proxy pinned) + table pin appended to an existing internal/agent test file (boundary: exactly 0.5 counts; file-rewrite case; identical-blocks case -> NOT superseded - dominance fails) | Create: internal/agent/blockscore/supersession.go; Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/blockscore/ -run TestSuperseded -count=10` | absent | green x10 |
| T2 | conversation_marks.go accessors + integration into SelectBlocks scoring (kappa penalty + expansion-exclusion hook for leaf 03: expose StaleSet to selection) | Create: internal/agent/conversation_marks.go; Modify: internal/agent/selection.go (one hunk), internal/agent/loop.go (compute marks at freeze — one hunk) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestSupersessionMark -count=1` | gate RED | GREEN |
| T3 | Revival auto-clear: a newer user/query message naming a stale block's identifiers (overlap >= 0.5 with the QUERY) clears the mark before scoring | Modify: internal/agent/conversation_marks.go, internal/agent/loop.go (freeze hunk) | pin appended: `go test -p 2 ./internal/agent/ -run TestStaleRevivalClears -count=1` | pin absent | green |
| T4 | Config: selection.stale_penalty (default 2.0) rides the [agent.selection] block | Modify: internal/config/schema.go | `go build ./internal/config/` | field undefined | compiles |
| T5 | Docs: supersession subsection (proxy divergence note: attention dominance replaced by lexical-volume proxy — report caveat quoted) | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F14 GREEN; sweeps green; build/vet/gofmt clean; -count=10 pins
- [ ] Marks never delete text (pins prove content untouched)
- [ ] Revival path works (T3 pin); penalty applies only to stale blocks
- [ ] Flag-off (selection disabled) => marks computed but unused =>
      byte-identical; gate edits absent

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (the selection.go
ownership grant used — list the hunks); 4. Dominance proxy exact rule.

## Review Checklist (For Review Agent)

- [ ] Jaccard boundary exact (>= 0.5 inclusive; epsilon-safe)
- [ ] Marks advisory-only (scoring + expansion exclusion; never removal)
- [ ] No persistence (in-memory; restore clean — documented)
- [ ] loop.go hunks: two small ones (mark pass at freeze; revival clear)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Identifier-heavy blocks (huge greps) can false-positive Jaccard vs
  unrelated later blocks — the dominance proxy (volume/class) is the
  guard; if both fire wrongly in the pin table, tighten to AND of
  same-primary-file when both blocks carry file paths (report the rule
  you landed).
