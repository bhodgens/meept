# Protected Set + IDF Selection — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (selection_test.go: TestProtectedSetSurvives). Do NOT
> edit gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C8 — blockscore package (identifiers, session IDF, scores),
  SelectBlocks with protected set, loop/config integration, omission
  notice, importance-channel seam.
- **Dependencies:** branches 02 (snapshot), 03 (masking) COMPLETE (loop.go
  window); branch 04-04 not required for this leaf
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 110 | thinking full
- **Budget exceptions:** internal/agent sweep ~130s
- **Concurrency Group:** A

## Goal

Scored membership selection per C8: protected set always included (all
user messages, anchors via isAnchorMessageUnsafe conversation.go:683,
latest edit/write tool result per modified file); remaining blocks ranked
by standardized importance (empty until branch 08 feeds it) + lambda *
standardized IDF identifier overlap with the turn query; greedy pack to
BudgetTokens; output indices chronological; omission notice appended when
anything dropped. Opt-in [agent.selection]; flag-off = today's window.

## Context

- Anchors: conversation.go:683 isAnchorMessageUnsafe. User detection:
  RoleUser. Edit/write tools: enumerate from internal/tools/builtin
  (file_write / file_edit equivalents — grep the registered names; pin
  the exact list in the test and docs).
- Identifier extraction: code-like tokens (>= IdentifierMinLen chars,
  default 4), dotted paths, short stop list (the/and/for/with/this/that
  + a few code-irrelevant words); extract from message content AND
  serialized tool-call arguments.
- Session IDF: document frequency per identifier across the session's
  blocks (computed per selection pass — no persistence needed for tier-1).
- Importance seam: SelectBlocks takes an importance map[string]float64
  keyed by message index (block text hash); empty map = importance
  channel zero — lexical drives ranking (ReCAP pre-attention behavior).
- Where selection applies: under append-only mode, selection runs at
  FREEZE and picks membership for the turn; mid-turn appends bypass
  selection (they are the live tail). Legacy mode: selection runs in
  GetWindowedMessages' place when enabled. Both paths call the same
  SelectBlocks.

## Verified Anchors

- internal/agent/conversation.go:683 — isAnchorMessageUnsafe
- internal/agent/conversation.go:919 — GetWindowedMessages
- internal/config/schema.go:2818 — schema region for [agent.selection]
- internal/agent/loop.go:6066-6086 — render region (branch-02 modified; re-grep)
- internal/tools/builtin — tool name registry (grep at dispatch for edit/write names)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C8 verbatim (../master.md): SelectionConfig + SelectBlocks(messages,
budget SelectionConfig, query string, importance map[string]float64) []int
— NOTE: C8's two-arg shape gains the importance seam as the 4th param
(root-approved deviation D6; consumers: 02/03 + 08).
```

### What This Leaf Consumes

- Conversation internals (anchors), branch-02 freeze point.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | blockscore package: identifiers.go (extraction + stop list), idf.go (session doc frequencies), scores.go (standardize with epsilon, lexical score, greedy pack); stdlib-only imports | Create: internal/agent/blockscore/{identifiers,idf,scores}.go | `go build ./internal/agent/...` | package absent (gate) | compiles |
| T2 | SelectBlocks per C8 (+importance param): protected set first, ranked fill, chronological output, dropped-count return? NO — count derivable; keep C8 signature + importance | Create: internal/agent/selection.go | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestProtectedSetSurvives -count=1` | gate RED | GREEN |
| T3 | Config [agent.selection] per C8 + defaults; loop integration: freeze-time selection under append-only, GetWindowedMessages replacement under legacy mode; omission notice `[N earlier messages omitted; workspace remains available]` appended (lowercase) when dropped > 0 | Modify: internal/config/schema.go, internal/agent/loop.go, internal/agent/conversation.go (legacy-mode hook) | `go build ./internal/config/ ./internal/agent/` | fields undefined | compiles |
| T4 | Pins appended to existing test files: (a) blockscore determinism -count=10 (same history+query -> same indices); (b) tie-break chronological (equal scores -> earlier index wins); (c) edit/write tool list pinned | Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ ./internal/agent/blockscore/ -run TestSelectionDeterminism|TestSelectionTieBreak|TestEditWriteToolList -count=10` | pins absent | green x10 |
| T5 | Docs: selection section (protected set, scoring channels, importance seam for 08, omission notice) in the loop workflow doc | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F13 GREEN; package sweeps green; build/vet/gofmt clean
- [ ] Deterministic -count=10; epsilon compares; sorted map keys
- [ ] Protected set survives any budget; chronological output; membership-only
- [ ] Flag-off byte-identical; no gate edits; stdlib-only blockscore
- [ ] Every new exported symbol has a production caller (deadcode)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (the C8 signature
addition is pre-approved — note it landed); 4. Edit/write tool list.

## Review Checklist (For Review Agent)

- [ ] C8 fields exact + defaults exact (lambda 0.5, jaccard 0.5, delta 0.1)
- [ ] Importance channel zero-value behavior (lexical-only) proven in pin
- [ ] Selection never reorders (indices sorted ascending)
- [ ] Omission notice exact bytes; appended only when dropped > 0
- [ ] Legacy-mode hook preserves non-selected behavior when disabled

Output: APPROVED or specific gaps with file + line references.

## Notes

- Query text = the turn's user message (the freeze-time trigger input);
  if empty, lexical channel is zero and protection+importance drive all
  membership (budget then packs by importance then chronological).
- The omission notice rides INSIDE the resend view (a one-line system-role
  note after the selected region or as the tail prefix — pick ONE spot,
  pin it; must be identical across iterations under append-only).
