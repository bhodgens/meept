# Observation Masking Wiring — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (masking_test.go: TestBatchedMaskingCadence,
> TestMaskedPlaceholderShape, TestBreakEvenRefusesAtLowC). Do NOT edit
> gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Wire C4 into the loop: step counting, K/K' cadence,
  observation counting, masked-placeholder rewrite, R estimate, config
  plumbing (global + per-model cache_price_ratio).
- **Dependencies:** 01-break-even-policy.md (landed); branch 02
  (02-append-only) COMPLETE — this leaf edits internal/agent/loop.go.
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 100 | thinking full
- **Budget exceptions:** `go test -p 2 ./internal/agent/` ~130s
- **Concurrency Group:** B

## Goal

At each agent step (one action+observation exchange), if `t mod K' == 0`
with K' = CadenceMultiplier*K, collect observations older than the newest
K, compute B (tokens to remove), S (tokens after the first masked
message), R (remaining-calls estimate), call Decide(), and on
ShouldMask rewrite those observation CONTENTS in the resend view to a
one-line lowercase placeholder — never touching reasoning, actions,
anchors, user messages, or the `<<<TOOL_OUTPUT:...>>>` fence literals
(identity rule). The rewrite applies to the frozen snapshot's view of
history going forward: masked spans stay masked (stable, so the next
prefix cache hit still lands after the one deliberate break).

## Context

- Loop step counter: the iteration counter exists (reasoningCycle
  `iteration` variable); a TURN-scoped step counter needs adding
  (increment where a tool result is appended — grep AddToolResult call
  sites in loop.go).
- The fence wrappers: `Conversation.AddToolResult` (conversation.go:512)
  wraps content in `<<<TOOL_OUTPUT:<id>>>...<<<END_TOOL_OUTPUT>>>` —
  masking replaces ONLY the inner content, preserving both fence lines
  byte-identically. Marker constants: internal/llm/tool_output_markers.go:27.
- Observation identification: Role==RoleTool messages (plus fence
  presence) — the paper's "observation" = tool result. Assistant
  reasoning/actions are never masked (ObsDrop accuracy-preserving rule).
- R estimate: REMAINING CALLS, not tokens. Source: config
  static_remaining_calls (default 4) when the budget tracker is absent;
  if AvailableBudgetForTurn (conversation.go:90) is wired, CONVERT it —
  that method returns a TOKEN budget, and Decide's R is a call count
  (divide by an estimated per-call prompt token count, or fall back to
  static_remaining_calls when the tracker is nil). Never feed a token
  number straight into R: at token scale the rule masks on every cadence
  step, at default-call scale (R<=9) break-even never passes at
  c=0.1 (C4 note in master) — both are wrong; the unit is CALLS.
- Per-model price: ModelDef gains optional cache_price_ratio
  (internal/llm/providers.go — ModelDef struct at :74, grep
  `type ModelDef struct`); ModelConfig
  gains CachePriceRatio float64 mapped at the ModelDef->ModelConfig
  mapping site (providers.go mapping region — grep-verify the exact
  lines; the :737 area is inside the mapping, not a stable anchor); loop
  resolves ratio = model override else global config.
- Config block (C7): MaskingConfig rides CompactionConfig
  (internal/config/schema.go:972) as a sub-block? NO — masking is
  independent of compaction: new top-level-adjacent block
  [compaction.masking] is misleading; use [agent.prompt_masking]
  {enabled, keep_recent, cadence_multiplier, cache_price_ratio,
  break_even, min_savings_floor_tokens, static_remaining_calls} near
  AgentCompactionConfig (schema.go:2818 region), defaults per C4,
  enabled=false.

## Verified Anchors

- internal/llm/masking_policy.go — Decide (from leaf 01)
- internal/agent/conversation.go:512 — AddToolResult with fence wrapping
- internal/llm/tool_output_markers.go:27 — ToolOutputMarkerEnd
- internal/llm/context_compactor.go:814-909 — pruneToolOutputs backward-walk shape (reference only — do NOT integrate there)
- internal/agent/conversation.go:90 — AvailableBudgetForTurn
- internal/config/schema.go:972 / :2818 — schema regions

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Config struct PromptMaskingConfig (internal/config) + loop-side
  application. No new exported llm symbols beyond what leaf 01 added
  (deadcode gate: everything added here must have a production caller
  immediately).

### What This Leaf Consumes

- C4 Decide (leaf 01); C3 snapshot state (branch 02) — masked rewrites
  apply to the resend view: under append-only mode the snapshot's
  history region is the view; under legacy mode, the rewrite applies via
  GetWindowedMessages output post-processing (same helper, both paths).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Config: PromptMaskingConfig + defaults + wiring to loop (both patterns loop.go:11245/11449 region) | Modify: internal/config/schema.go, internal/agent/loop.go | `go build ./internal/config/ ./internal/agent/` | fields undefined | compiles |
| T2 | ModelDef/ModelConfig cache_price_ratio optional field + mapping + loop resolution (model ratio > 0 wins, else global) | Modify: internal/llm/providers.go, internal/llm/models.go, internal/agent/loop.go | `go build ./internal/llm/` | field undefined | compiles |
| T3 | Loop masking pass: turn-scoped step counter (increment at tool-result append), cadence check, candidate collection (older-than-K tool observations via fence identification), B/S token estimate (3-chars/token heuristic consistent with conversation.go:703), R estimate, Decide, masked rewrite helper (placeholder: `<<<masked: N tokens>>>` lowercase; fences preserved; recompute snapshot hash if under append-only) | Modify: internal/agent/loop.go (+ new internal/agent/loop_masking.go for the helper) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestBatchedMaskingCadence|TestMaskedPlaceholderShape|TestBreakEvenRefusesAtLowC -count=1` | gate RED | GREEN |
| T4 | Package pin: masked spans stay masked across subsequent iterations (stability) + fences byte-identical post-mask + reasoning/actions untouched | Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ -run TestMaskedSpanStability -count=1` | pin absent | green |
| T5 | Docs: masking section in the loop workflow doc (cadence, economics, c<=0.05 never fires, per-model override) | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F6/F7 GREEN; package sweep green; build/vet/gofmt clean
- [ ] Masking works with compaction.enabled=false (independence)
- [ ] At ratio 0.03 a full masked-cadence turn performs ZERO mask events
      (gate row) — flagoff + low-c both pinned
- [ ] No gate edits; every new exported symbol has a production caller
- [ ] Placeholder lowercase (UI text rule)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations; 4. The exact
masked-rewrite byte shape.

## Review Checklist (For Review Agent)

- [ ] Fence literals byte-identical post-mask (test proves it)
- [ ] Mask decision logged with Reason string (ops visibility)
- [ ] R estimate fallback wired (tracker nil path)
- [ ] Per-model override resolution order correct
- [ ] No utilization-triggered coupling to the compactor

Output: APPROVED or specific gaps with file + line references.

## Notes

- The one deliberate cache break per masking event is the FEATURE — do
  not try to avoid it by incremental masking; batch is the measured
  optimum (ObsDrop k'=2k; report M2).
- If the frozen snapshot is active, apply the mask to the snapshot AND
  the stored resend view consistently (single helper — divergence here is
  the classic drift bug the gate test pins).
