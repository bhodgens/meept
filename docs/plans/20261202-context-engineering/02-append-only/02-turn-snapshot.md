# Turn Prompt Snapshot + Loop Integration — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (append_only_test.go: TestTurnPrefixByteStable,
> TestOverflowFallbackRerender). Do NOT edit gate tests. Do NOT commit.
> Do NOT use read_file on existing source files — search_files or terminal
> cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C3 — turnPromptSnapshot on AgentLoop, freeze/append methods,
  loop integration in reasoningCycle, overflow fallback, config block.
- **Dependencies:** 01-frozen-option.md (C2 landed, GREEN)
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 100 | thinking full
- **Budget exceptions:** `go test -p 2 ./internal/agent/` ~130s — declared
  bounded sweep, progress not a hang
- **Concurrency Group:** B

## Goal

The loop renders the turn prompt once at iteration 1, freezes it (C3), and
for iterations 2..N appends only the new assistant/tool messages, calling
the LLM with WithFrozenPrompt(true). On would-be overflow, fallback =
"rerender" (default) restores the legacy path for the rest of the turn.
Opt-in: [agent.append_only_prompt] enabled default false; flag-off
byte-identical.

## Context

- internal/agent/loop.go:6066-6086 — the per-iteration budget + render
  region: iterBudget via seam (:6066), TruncateByTokens (:6073),
  GetWindowedMessages (:6086). The freeze integration REPLACES the
  unconditional calls with a mode switch: iteration 1 (or legacy mode)
  runs today's path then freezes; iterations 2..N under append-only skip
  both calls and use the snapshot + appends.
- internal/agent/loop.go:6095-6101 — prefillStash append (still appends).
- internal/agent/loop.go:6113-6153 — pendingHookMessages PREPEND lane.
  Under append-only: hooks that staged messages at iteration N>1 are
  appended at the SNAPSHOT TAIL (never prepended mid-list), and 03 will
  make the stage-once discipline; here, document the append-at-tail rule
  in the snapshot method doc and implement appendTurnMessages to place
  hook messages at the tail in staging order.
- ValidateContextSize: internal/llm/context_firewall.go (grep at dispatch;
  exported on ContextFirewall). The loop holds loop.contextFirewall
  (loop.go:3678). Overflow check: estimate snapshot tokens with the same
  3-chars/token heuristic the conversation uses (conversation.go:703) OR
  call ValidateContextSize on the final list — prefer ValidateContextSize
  for parity; if its signature needs a threshold, use
  iterBudget + loop context limit (allocator-derived when the seam is on).
- Config: [agent.append_only_prompt] block — new struct
  AppendOnlyPromptConfig{Enabled bool, OverflowFallback string} in
  internal/config/schema.go near AgentCompactionConfig (schema.go:2818
  region), DefaultConfig entry Enabled:false, OverflowFallback:"rerender";
  AgentConfig gains the field; loop reads it where
  l.restoreMessageLimit is set (loop.go:11449 region pattern) and 11245
  (clone-to-loop pattern).

## Verified Anchors

- internal/agent/loop.go:6066 — iterBudget := l.iterationBudgetViaSeam(ctx)
- internal/agent/loop.go:6073 — removed := conv.TruncateByTokens(effectiveBudget)
- internal/agent/loop.go:6086 — messages := conv.GetWindowedMessages(effectiveBudget)
- internal/agent/loop.go:6095-6101 — prefillStash append
- internal/agent/loop.go:6113-6153 — pendingHookMessages prepend lane
- internal/agent/loop.go:3651-3675 — config->llm mapping exemplar (SetCompactor wiring)
- internal/agent/loop.go:11449 + 11245 — config field wiring patterns
- internal/config/schema.go:2818 — AgentCompactionConfig region
- internal/agent/conversation.go:695 — TruncateByTokens (legacy path unchanged)
- internal/llm/warm.go NOT used here (no warm in chat loop today)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C3 verbatim (../master.md):
On AgentLoop: turnPromptSnapshot []llm.ChatMessage; turnPromptHash string
freezeTurnPrompt(messages []llm.ChatMessage)
appendTurnMessages(msgs ...llm.ChatMessage)
overflow_fallback config; ValidateContextSize guardrail.
```

### What This Leaf Consumes

- C2 WithFrozenPrompt (01-frozen-option.md, landed).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Config: AppendOnlyPromptConfig struct + DefaultConfig + AgentConfig field + loop wiring (both config-entry patterns :11245/:11449) | Modify: internal/config/schema.go, internal/agent/loop.go | `go build ./internal/config/ ./internal/agent/` | fields undefined (gate) | compiles |
| T2 | C3 methods: internal/agent/loop_snapshot.go — freezeTurnPrompt (stores copy + sha256 of rendered bytes), appendTurnMessages (append at tail, recompute hash), snapshot getters; snapshot cleared in resetTurnGuards / turn-start path (grep resetTurnGuards) | Create: internal/agent/loop_snapshot.go | `go build ./internal/agent/` | methods undefined (gate) | compiles |
| T3 | reasoningCycle integration: enabled + iteration 1 => run legacy render then freeze; iterations 2..N => append new messages, use snapshot + WithFrozenPrompt(true), SKIP TruncateByTokens/GetWindowedMessages; overflow check before call => fallback rerender marks the turn legacy (rest of turn on old path) | Modify: internal/agent/loop.go (render region 6066-6086 + chatOpts 6237 region) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestTurnPrefixByteStable|TestOverflowFallbackRerender -count=1` | gate RED | GREEN |
| T4 | Package pin appended to an EXISTING internal/agent test file: iteration-2 request messages = snapshot + appended messages ONLY (no re-window), verified via a scripted multi-iteration test using existing loop test rig (grep newTestOrchestrator / loop test helpers in internal/agent/*_test.go) | Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ -run TestSnapshotAppendOnlyIteration -count=1` | test absent | green |
| T5 | Docs: docs/workflows/agent.md (or the loop's workflow doc — grep docs/workflows/ for the agent loop doc) gains an append-only prompt section: behavior, config keys, fallback semantics | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate tests GREEN; full `go test -p 2 ./internal/agent/` green
      (declared ~130s sweep)
- [ ] `go build ./...`; `go vet ./internal/agent/ ./internal/config/`; gofmt clean
- [ ] Flag-off byte-identical (flagoff GREEN); Enabled default false
- [ ] Snapshot never persists across turns; hash recomputed on append
- [ ] No gate-test edits; no new unit test files; grep for production
      callers of every exported symbol you added (deadcode gate)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail (incl. the package sweep);
3. Deviations (esp. if ValidateContextSize signature forced an adaptation
— report the exact call shape).

## Review Checklist (For Review Agent)

- [ ] C3 exact; loop.go hunks confined to render region + chatOpts region
      + wiring regions
- [ ] Iterations 2..N make NO TruncateByTokens call (grep the new path)
- [ ] Fallback rerender applies for the REST of the turn (sticky), not one
      iteration
- [ ] Hook messages append at tail under frozen mode
- [ ] Config keys json5+toml tagged; defaults false; configui unaffected
- [ ] No debug artifacts; line-number corruption absent

Output: APPROVED or specific gaps with file + line references.

## Notes

- Token estimate for the overflow check: prefer ValidateContextSize on the
  final message list; if it needs the model limit, source it from the
  same model resolution the firewall wiring uses (loop.go:3616-3630 region
  builds the ModelConfig — reuse that accessor, do not re-resolve).
- The snapshot holds the RENDERED list (post-transform, post-PII, post-
  hooks): it is what was sent, not what is stored. Conversation history
  is untouched by this leaf.
- 03 (next leaf) owns lane discipline; do not pre-optimize transform lanes
  here — but if a transform fires per-iteration on the frozen path, the
  gate test TestLanesFrozenAfterIteration1 stays RED until 03 lands. That
  is expected sequencing, not a defect.
