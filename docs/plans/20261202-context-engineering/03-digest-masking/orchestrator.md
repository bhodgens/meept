# Digest + Masking — Branch Orchestrator

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (01-break-even-policy.md, 02-observation-masking.md,
  03-source-digests.md)
- **Scope:** M2 + M5 — break-even-gated batched observation masking (C4)
  and deterministic source digests for oversized tool outputs with spill
  recall.

## Goal

Two removal paths, both cache-aware. Masking (M2): keep last K=8 tool
observations verbatim; at steps t mod K'=2K, mask older observation
CONTENTS to a one-line placeholder — but only when the break-even rule
(R*c*B > (1-c)*S, C4) holds for the endpoint's cache price ratio; at
c<=0.05 it never fires. Digests (M5): oversized tool outputs are digested
deterministically at RESULT-ENTRY time (no model calls) with the original
spilled for recall — digest shift the break-even price ~2x lower than
summarization and keep the prefix intact at entry.

## Architecture

Policy math is pure (leaf 01, no I/O). Wiring (leaf 02) hangs the policy
off the existing pruneToolOutputs backward-walk shape
(context_compactor.go:814-909: protectedBudget :816, minSavings :817,
stub replacement) as a STANDALONE policy type the loop consults — NOT
inside the compactor, because masking is cadence-driven (step count) not
utilization-driven, and must work with compaction disabled. Digests
(leaf 03) hook the tool-result entry path (loop.go:6981-7001 budget
region + AddToolResult conversation.go:512 fence wrapping) and reuse the
SpillService (spill.go:67/98).

## Interface Contracts

C4 verbatim in ../master.md. Leaf 01 owns the policy type;
leaf 02 owns config + loop wiring; leaf 03 owns digest-at-entry + recall.

Cross-leaf file ownership (STRICT):
- 01: new file internal/llm/masking_policy.go (pure).
- 02: internal/llm/tool_output_markers.go region is READ-ONLY (fence
  byte-identity rule); internal/agent/loop.go masking consult point
  (after 02-append-only branch COMPLETE — loop.go is serialized
  cross-branch: this branch's loop hunk waits for branch 02);
  internal/config/schema.go masking block ([agent.prompt_masking]).
- 03: internal/agent/loop.go budget-region digest hook (03-03 T3), NOT
  conversation.go — AddToolResult itself is read-only reference; new
  digest helper internal/agent/tool_digest.go,
  internal/llm/spill.go (recall helper addition allowed: new exported
  func on SpillService), internal/config/schema.go digest block
  ([agent.tool_digest]).

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-break-even-policy.md | leaf | none | 50K | A |
| 02 | 02-observation-masking.md | leaf | 01, branch-02-done | 70K | B |
| 03 | 03-source-digests.md | leaf | none (01 not required) | 70K | A (parallel with 01) |

## Dispatch Protocol

1. Wave A: 01-break-even-policy.md || 03-source-digests.md
   (file-disjoint). Review each: named tests green; commit separately.
2. Wave B (after branch 02 reports COMPLETE): 02-observation-masking.md.
   Review: gate F6/F7 green; flagoff green; commit.
3. Report COMPLETE to root.

## Review Checklist

- [ ] C4 Decide() exact: rule R*c*B > (1-c)*S AND B >= floor; reason strings exact
- [ ] Masking placeholder lowercase, names token count, NEVER masks
      reasoning/actions/anchors/fences (TOOL_OUTPUT fence identity rule)
- [ ] Digests deterministic (same input -> same digest; no timestamps in
      digest text), spill pointer shape stable
- [ ] At cache_price_ratio <= 0.05 Decide() never returns ShouldMask
- [ ] Flag-off byte-identical for both features; gate tests untouched

## Coding Conventions

Verbatim from ../master.md Coding Conventions. Add: float epsilon compare
in Decide (no exact != on the product terms — use > with a 1e-9 guard).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | small + efficient + low/no resolution loss | masking keeps solve parity (ObsDrop), digests deterministic | F6-F8 |
| R2 (report Eq.2) | break-even rule Eq.2 | leaf 01 T1 | TestBreakEvenRefusesAtLowC |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-break-even-policy | VALIDATED | 1 | landed in c4da9de24 (combined with 03-02 per wire-then-land); orchestrator repaired test block (dup field, math import, honest c=0.03 row at R<=9) |
| 02-observation-masking | VALIDATED | 1 | landed in c4da9de24; gate F7 rig fix (unaddressable literal .Decide); fence-identity via marker constants |
| 03-source-digests | VALIDATED | 1 | abc8e8366; orchestrator fixes: dropped test-only sort helper (U1000), added missing construction-time WithToolDigestConfig wiring |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-break-even-policy | 15m | 60 | full | none |
| 02-observation-masking | 25m | 100 | full | internal/agent sweep ~130s |
| 03-source-digests | 25m | 100 | full | same |

Dispatch policy per root master.md.

## Integration Test Plan

Root commands scoped: internal/llm/, internal/agent/, internal/config/,
e2e rows F6-F8; flagoff GREEN; compaction-disabled masking works (masking
is independent of compaction.enabled).

## Test Gate

Root rows F6, F7, F8. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- R (remaining calls estimate): v1 = budget tracker when opted in
  (conversation.go:39-137 AvailableBudgetForTurn), else static fallback
  from config (masking.static_remaining_calls, default 4). Leaf 02 wires
  the estimate; leaf 01's Decide takes R as an argument (pure).
- Cache price ratio sourcing: global config default 0.1; per-model
  override via models.json5 optional field cache_price_ratio (leaf 02;
  ModelDef gains the optional field — providers.go ModelDef mapping is
  the pattern). Local llama endpoints: set 0.03 in the user's config —
  docs state it; no auto-detection in this tree. NOTE (C4 operating
  point): at c=0.1 with default R<=9, break-even NEVER passes (B<=S);
  gate scenarios asserting a mask event must set cache_price_ratio
  >= 0.5 or break_even=false (root F6 row pins 0.5).
