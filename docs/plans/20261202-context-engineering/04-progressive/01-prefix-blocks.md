# Prefix Blocks — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (prefix_test.go: TestPrefixBlockRenderOrder, and F9
> rows). Do NOT edit gate tests. Do NOT commit. Do NOT use read_file on
> existing source files — search_files or terminal cat. Write once, never
> read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C5 — prefixBlocks on Conversation + AppendPrefixBlock/
  PrefixBlocks + render integration in buildMessageList and
  GetWindowedMessages.
- **Dependencies:** branch 02 (02-append-only) COMPLETE (render surface
  shared); nothing else
- **Estimated Context:** 60K
- **Budget:** wall 15m | calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

The Conversation gains an ordered, append-only list of immutable summary
blocks rendered between the system prompt and the windowed tail in EVERY
message-list producer. Blocks are never truncated, scored, masked, or
dropped by any existing mechanism.

## Context

- internal/agent/conversation.go:919 — GetWindowedMessages; the render
  result starts with the system prompt then anchors/tail. Prefix blocks
  insert immediately after the system prompt (position-stable: later
  blocks APPEND after earlier ones, tail moves down).
- internal/agent/conversation.go — buildMessageList backs GetMessages
  (grep `func (c *Conversation) buildMessageList`). Both producers get
  the blocks.
- Existing windowing interacts: the token budget applies to the TAIL
  ONLY (blocks are pre-budgeted by the progressive lane; they are
  system-role and anchored by policy, not by isAnchorMessageUnsafe).
- Fence/marker trust shape: block content uses the CONTEXT_SUMMARY
  trust-marker constants EXISTING at internal/llm/context_firewall.go:25-26
  (ContextSummaryStart = "<<<CONTEXT_SUMMARY" — two trailing '>', no
  standalone '>>>' literal exists — and ContextSummaryEnd =
  "<<<END_CONTEXT_SUMMARY>>>"); prefix blocks emit the PLAIN variant
  per amended master C5 (constants, never re-typed literals).

## Verified Anchors

- internal/agent/conversation.go:919 — func (c *Conversation) GetWindowedMessages(tokenBudget int) []llm.ChatMessage
- internal/agent/conversation.go:925 region — buildMessageList call inside GetWindowedMessages (grep-verify)
- internal/agent/conversation.go:512 — AddToolResult (append-method style exemplar)
- internal/llm/context_firewall.go:24-36 — trust-marker region (grep exact literals)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C5 verbatim (../master.md):
AppendPrefixBlock(block llm.ChatMessage); PrefixBlocks() []llm.ChatMessage
Render order [system, prefixBlocks..., tail] in buildMessageList +
GetWindowedMessages; block content shape
ContextSummaryStart + "\n" + text + "\n" + ContextSummaryEnd
(per amended master C5: constants from context_firewall.go:25-26,
PLAIN variant — Start "<<<CONTEXT_SUMMARY", End
"<<<END_CONTEXT_SUMMARY>>>")
```

### What This Leaf Consumes

- Conversation internals only; branch-02 render surface (landed).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | prefixBlocks field + AppendPrefixBlock (appends copy; panics? NO — logs + ignores nil/empty per nil-guard rule; immutable after append via defensive copy) + PrefixBlocks (copy out) in internal/agent/prefix_blocks.go | Create: internal/agent/prefix_blocks.go | `go build ./internal/agent/` | methods undefined (gate) | compiles |
| T2 | Render integration: buildMessageList + GetWindowedMessages emit [system, blocks..., tail]; budget math treats blocks as reserved (subtract from availableBudget before tail selection; blocks never dropped by the budget) | Modify: internal/agent/conversation.go | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestPrefixBlockRenderOrder -count=1` | gate RED | GREEN |
| T3 | Block-content helper (exported in llm? NO — internal/agent helper) building the C5 content shape from summary text; pin appended to an EXISTING internal/agent test file (shape + immutability: mutating the returned PrefixBlocks slice does not affect stored blocks) | (same files) + Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ -run TestPrefixBlockShapeImmutable -count=1` | pin absent | green |
| T4 | Interaction pin: windowing under budget pressure NEVER drops blocks (tiny budget + big blocks test via existing rig patterns) | Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ -run TestPrefixBlocksSurviveBudget -count=1` | pin absent | green |

## Self-Verification Checklist

- [ ] Gate F9 GREEN; build/vet/gofmt clean; package tests green
- [ ] Blocks survive TruncateByTokens too (grep: truncate path untouched —
      blocks live outside c.messages, so verify the truncate path cannot
      reach them structurally; pin if cheap)
- [ ] Flag-off: zero blocks => renders byte-identical (flagoff GREEN)
- [ ] No gate edits; exported surface minimal (2 methods + helper)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (esp. marker
literal sourcing decision).

## Review Checklist (For Review Agent)

- [ ] C5 exact: names, shape bytes, render order in both producers
- [ ] Budget math: blocks reserved before tail selection (no silent tail
      starvation — report the chosen reservation interaction)
- [ ] Defensive copies both directions
- [ ] No debug artifacts

Output: APPROVED or specific gaps with file + line references.

## Notes

- Blocks are llm.RoleSystem role (C5) — check no downstream code assumes
  exactly-one system message per request (grep RoleSystem handling in
  client serialization; the firewall already handles multi-system shapes
  for summaries — verify and report).
