# Edge Feed (Conditional on Spike PASS) — Implementation Leaf

> **DISPATCH CONDITION:** dispatch ONLY after 00-spike PASS and
> 01-importance-feed COMPLETE. Implement ALL tasks below using TDD. Gate
> tests: root matrix row F23 (added via delta protocol on PASS). Do NOT
> edit gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Attention-weighted dependency edges: the harvest pass also
  emits block-to-block attention mass; edges gain weights; DeriveEdges
  consumes weights (advisory: weights order-candidates, lexical rule
  unchanged); stale-exclusion and one-hop budget unchanged.
- **Dependencies:** 01-importance-feed.md COMPLETE; 05-03 edges
- **Estimated Context:** 60K
- **Budget:** wall 25m | calls 110 | thinking full
- **Budget exceptions:** internal/agent sweep ~130s
- **Concurrency Group:** C

## Goal

Upgrade edge quality with the second attention signal (ReCAP methodology
2): harvest JSON gains "edges": [{"from": i, "to": j, "mass": F}] (mass
= attention from block j's sampled positions to block i, j>i,
thresholded). DeriveEdges keeps the lexical derivation as the BASE and
uses weights to (a) rank candidates when the degree cap binds, (b) add
sub-threshold-lexical edges that attention confirms (mass >= 0.02).
Store: MessageEdge gains Weight float64 (schema-additive: new column via
the store's lazy-table pattern or JSON-encoded weight in an existing
column — follow the store's migration convention; grep it; report).
Selection expansion orders by weight. Lexical-only (proxy off) =>
weights 0 => today's order => byte-identical.

## Context

- internal/agent/blockscore/edges.go — DeriveEdges (05-03; degree cap 8).
- internal/session/store_edges.go — MessageEdge + Set/Get (05-03).
- Harvest contract from 01: extend with the edges array (pin both sides).
- Expansion: internal/agent/selection.go — one-hop pass (05-03).

## Verified Anchors

- internal/agent/blockscore/edges.go — DeriveEdges
- internal/session/store_edges.go — MessageEdge + store methods
- internal/agent/selection.go — expansion pass

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package blockscore: DeriveEdgesWeighted(blocks []IdentifierInfo,
    weights map[[2]int]float64, maxOutDegree int) []Edge  // Edge gains Weight
package session: MessageEdge gains Weight float64
package proxyattention: HarvestResult gains Edges []EdgeMass
```

### What This Leaf Consumes

- 01's harvest Store/contract; 05-03 edges + expansion.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Contract extension: HarvestResult.Edges + fake fixture update + JSON pins | Modify: internal/agent/proxyattention/harvest.go, fixture | `go test -p 2 ./internal/agent/proxyattention/ -run TestHarvestEdgesRoundTrip -count=1` (pin appended) | fields absent | green |
| T2 | DeriveEdgesWeighted: lexical base + attention-rank under cap + mass-threshold adds; deterministic (sort by (from,to)); pin -count=10 appended | Modify: internal/agent/blockscore/edges.go; Modify: existing test file (append) | `go test -p 2 ./internal/agent/blockscore/ -run TestDeriveEdgesWeighted -count=10` | fn absent | green x10 |
| T3 | Store: MessageEdge.Weight (migration per house convention — report choice) + Set/Get round-trip pin | Modify: internal/session/store_edges.go (+ schema if needed) | `go test -p 2 ./internal/session/ -run TestMessageEdgesWeight -count=1` (pin appended) | field absent | green |
| T4 | Selection expansion orders candidates by weight (desc) then chronological; weights 0 => identical order to 05-03 (byte-identical pin); loop passes weighted edges through | Modify: internal/agent/selection.go, internal/agent/loop_progressive.go (freeze hunk) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestDependencyRevival|TestEdgeWeightsOrderStable -count=1` | gate RED row | GREEN |
| T5 | Docs: edge-weights subsection (mass threshold 0.02, cap-rank rule, lexical-only parity) | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Builds/vets/gofmt clean; pins green -count=10
- [ ] Weights advisory-only: never create/remove membership beyond the
      05-03 rules (cap-rank + threshold-add are the ONLY weight effects)
- [ ] Lexical-only byte-identical (pin); flag-off unchanged
- [ ] Migration choice reported; no destructive schema change

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (migration choice);
4. Exact weight semantics as landed.

## Review Checklist (For Review Agent)

- [ ] One-hop/budget/stale rules untouched
- [ ] Determinism -count=10 (map iteration guarded)
- [ ] Store round-trip both stores; weights survive restart
- [ ] Gate edits absent

Output: APPROVED or specific gaps with file + line references.

## Notes

- Mass threshold 0.02 is ReCAP's theta — keep as a constant with a
  config override only if trivially wired; do not grow the config block
  beyond [agent.attention_proxy] without root approval.
