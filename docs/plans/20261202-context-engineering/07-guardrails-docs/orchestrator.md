# Prompt-Side Guardrails + Docs Rollup — Branch Orchestrator

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 1 leaf (01-guardrails-docs.md)
- **Scope:** M7 — prompt-side economic guardrails (no big evidence
  injection defaults, small-payload locations, answer-side retrieval
  where task shape allows) + tree-wide docs rollup (workflows, report
  cross-links, stale-doc fixes from the inventory).

## Goal

Zero-infrastructure policy defaults from the Context-Has-a-Price paper:
the memory-budget pin (MaxMemoryContextTokens 2000 respected; the existing
budgeting already enforces — pin, don't change), locations-over-payload
guidance in the prompt assembly docs, and the stale surfaces the inventory
flagged: docs/reference/agent-loop-tools.md compaction claim (agent-loop
doc claims compaction mode skips TruncateByTokens; loop calls it
unconditionally) and internal/services/session_service.go:546 maybeCompact
comment (zero matches in tree). Plus the tree's own docs rollup: every
branch leaf wrote its own section — this leaf verifies coverage, fixes
cross-references, and adds the report-to-tree map.

## Architecture

Docs + one pin test. No behavior changes except the memory-budget pin
test (asserts existing behavior — GREEN from authoring; it is a
regression tripwire).

## Interface Contracts

None new (consumes C1/C7 only).

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-guardrails-docs.md | leaf | branches 02-06 COMPLETE (docs exist to roll up) | 50K | A |

Note: branch 07 has no code surface beyond the two stale fixes; it does
not enter the loop.go/components.go ownership chains.

## Dispatch Protocol

Wave A: 01 after branches 02-06 report COMPLETE. Review: pins green,
docs verify, stale fixes landed; commit; report COMPLETE to root.

## Review Checklist

- [ ] Stale-doc fixes: agent-loop-tools.md corrected; session_service.go
      comment corrected (code comment only — no behavior change)
- [ ] Memory-budget pin GREEN (tripwire, not a change)
- [ ] Guardrail guidance present in prompt-assembly docs (locations-over-
      payload, answer-side retrieval where applicable)
- [ ] Docs cross-reference the tree + report; every branch's doc section
      exists (checklist in the leaf)
- [ ] Flagoff tests still GREEN; no gate edits; no behavior changes

## Coding Conventions

Verbatim from ../master.md Coding Conventions. Docs rule: hyphens, no
em-dashes.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | efficient | guardrails = free wins (M7) | TestMemoryBudgetRespected (tripwire) |
| R2 | papers assessment | doc rollup maps report M0-M7 to tree | docs |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-guardrails-docs | PENDING | 0 | |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-guardrails-docs | 20m | 70 | low | none |

Dispatch policy per root master.md.

## Integration Test Plan

Flagoff + memory pins green; docs links resolve; root integration suite
unaffected.

## Test Gate

Root rows F20 (flagoff + memory tripwire). Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- The stale agent-loop-tools.md fix was flagged twice (inventory +
  feature map). Correct the token-budget section to describe BOTH modes
  accurately: per-iteration window always applies; compaction adds
  utilization-triggered summarization via the firewall (and, post-tree,
  progressive replaces it when enabled).
