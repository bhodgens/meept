# Trigger, Apply, Epoch — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (prefix_test.go: TestTauHardFallback, TestEpochRollover,
> TestBackgroundApplyNoLatencySpike). Do NOT edit gate tests. Do NOT
> commit. Do NOT use read_file on existing source files — search_files or
> terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Loop-side trigger/apply/epoch: per-iteration check of token
  count vs tau thresholds, TryCollect apply (append block + tail reset),
  tau_hard synchronous fallback, epoch rollover at prefix cap, firewall
  inline-Compact demotion to overflow-only.
- **Dependencies:** 01-prefix-blocks.md, 02-background-summarizer.md
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 110 | thinking full
- **Budget exceptions:** internal/agent sweep ~130s; internal/llm sweep ~90s
- **Concurrency Group:** C (loop.go ownership window; coordinate with root)

## Goal

Per APEC Algorithm 3 (quoted in report section 1, appendix of
CONTEXT_ENGINEERING_REPORT.md source analysis): apply-if-READY first,
then tau_hard sync fallback, then tau_soft start (guarded by prefix-cap
and one in-flight job). The apply appends the READY block (C5) and
logically retires the segment: the tail renders only post-snapEnd
messages. The prefix itself carries a token budget — at
PrefixSoftCapTokens, stop launching background jobs; at tau_hard with a
full prefix, run ONE synchronous full compaction (existing compactor)
and start a new epoch (prefix = the single new block).

## Context

- Render point + snapshot: loop.go:6066-6086 region (branch 02 landed
  the freeze; this leaf adds the trigger check BESIDE the budget calc,
  pre-render each iteration).
- Trigger budget: context_limit minus output reserve — resolve via the
  same model accessor the firewall wiring uses (loop.go:3616-3630
  region); utilization = (prefix tokens + snapshot + tail tokens)/budget.
- Prefix token estimate: 3-chars/token heuristic (conversation.go:703
  convention) over PrefixBlocks contents.
- tau_hard fallback: existing compactor Compact (context_compactor.go:179)
  over the whole active window when background work is not READY in time;
  the result block becomes the new epoch's single block; tail = recent
  messages after the cut (compactor's findCutPoint already returns
  ToKeep — reuse its result shape).
- Firewall demotion: internal/llm/context_firewall.go:637-664 — the
  compactor trigger at utilization >= ratio runs INLINE on the hot path.
  When compaction.progressive.enabled, that trigger is DISABLED (the
  firewall keeps Compact available only via the overflow strategies
  :684-725 and the explicit API). Flag-off: utilization trigger restored
  byte-identical.
- Post-snapEnd preservation: on apply, messages after the snapshot point
  are PRESERVED even if they were created before the collect (APEC line
  6-7: tail = msg[snapEnd+1..]) — implement via the snapshot's known
  message list indices, not store IDs (in-memory tail math).

## Verified Anchors

- internal/agent/loop.go:6066 — iterBudget region (branch-02 modified; re-grep at dispatch)
- internal/llm/context_firewall.go:637-664 — inline compactor trigger region
- internal/llm/context_firewall.go:684-725 — overflow strategies (remain)
- internal/llm/context_compactor.go:179/:422 — Compact / findCutPoint
- internal/config/schema.go — [compaction.progressive] block (leaf 02 T3)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- No new public API. Loop-internal trigger state; consumes C5/C6.

### What This Leaf Consumes

- C5 AppendPrefixBlock/PrefixBlocks (leaf 01); C6 ProgressiveCompactor
  StartSegment/TryCollect + WireProgressiveCompactor (leaf 02); compactor
  Compact (existing).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Loop trigger check: each iteration (append-only mode AND legacy mode both — progressive is orthogonal), compute utilization; at tau_soft && prefix < cap && no in-flight => pc.StartSegment(snapshot range); at tau_hard && READY absent => sync full compaction fallback (existing compactor) then epoch reset | Modify: internal/agent/loop.go (beside render region), internal/agent/loop_progressive.go (new, logic) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestTauHardFallback -count=1` | gate RED | GREEN |
| T2 | Apply: each iteration, pc.TryCollect() => append block (C5) + tail-start update (post-snapEnd); non-blocking (never inside an LLM call) | Modify: internal/agent/loop_progressive.go | `-run TestBackgroundApplyNoLatencySpike` | gate RED | GREEN |
| T3 | Epoch rollover: prefix tokens >= PrefixSoftCapTokens => stop StartSegment; tau_hard with full prefix => sync full compaction -> prefix = [one new block], epoch++ (counter for logs/metrics only) | Modify: internal/agent/loop_progressive.go | `-run TestEpochRollover` | gate RED | GREEN |
| T4 | Firewall demotion: compaction.progressive.enabled disables the utilization-driven inline Compact trigger (:637-664); overflow strategies untouched; disabled => byte-identical legacy behavior | Modify: internal/llm/context_firewall.go, wiring in internal/agent/loop.go:3651-3675 region | appended pin in existing internal/llm test file: `go test -p 2 ./internal/llm/ -run TestProgressiveDisablesInlineTrigger -count=1` | pin absent | green |
| T5 | Docs: progressive section (thresholds, epoch semantics, firewall demotion, APEC citation) in the loop workflow doc | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gates F10/F11 GREEN; package sweeps green; build/vet/gofmt clean
- [ ] Apply NEVER blocks an LLM call (TryCollect non-blocking, gate proves)
- [ ] tau_hard fallback works when the background job was lost/never ran
- [ ] Post-snapEnd messages survive apply (pin appended if gate lacks it)
- [ ] Flag-off byte-identical both features (progressive disabled AND
      firewall trigger restored); gate edits absent

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations; 4. Trigger-state
fields added to the loop (names).

## Review Checklist (For Review Agent)

- [ ] Algorithm order: apply-first, then hard, then soft-start (APEC order)
- [ ] Epoch reset leaves EXACTLY one block
- [ ] Inline-trigger demotion gated on progressive.enabled only
- [ ] No utilization/masking/compaction triple-trigger interaction bugs
      (run the masking gate tests too — they share loop.go)
- [ ] loop.go hunks minimal; no deadcode (deadcode gate runs on commit)

Output: APPROVED or specific gaps with file + line references.

## Notes

- The trigger check must not fire during a FROZEN turn's mid-iterations
  in a way that re-renders: apply mutates prefixBlocks + tail-start, which
  is append-shaped at the region boundary (blocks append after existing
  blocks; tail shrinks from the front — the snapshot hash changes on
  apply; document that apply forces one deliberate prefix break at the
  NEXT iteration, which is the design's expected cost; the gate's latency
  assertion covers the summarize cost, not the apply re-prefill).
- Metrics: log one line per apply/epoch/fallback with tokens before/after
  (pattern: firewall logging at context_firewall.go:66+ region).
