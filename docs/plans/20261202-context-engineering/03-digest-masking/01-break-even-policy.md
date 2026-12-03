# Break-Even Masking Policy — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (masking_test.go rows that touch Decide indirectly —
> the pure policy is primarily pinned by a package pin you append). Do NOT
> edit gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C4 — MaskingPolicyConfig + Decide(), pure, no I/O.
- **Dependencies:** none
- **Estimated Context:** 50K
- **Budget:** wall 15m | calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

The Context-Has-a-Price break-even rule as a pure function: mask iff
`R*c*B > (1-c)*S` (float epsilon 1e-9) AND `B >= MinSavingsFloorTokens`.
Reason strings are consumer-visible (logs/metrics) and frozen: "cadence",
"break_even_ok", "break_even_fail", "floor", "disabled".

## Context

- The compactor's prune constants are the floor's provenance:
  internal/llm/context_compactor.go:816-817 (protectedBudget 40000,
  minSavings 20000). The floor default here is 20000 (config-overridable).
- Cadence itself (t mod K' == 0) is wiring's job (leaf 02); Decide()
  receives the candidate and answers economics only — keep it pure.
- internal/llm cannot import internal/config: this struct is llm-side,
  mapped from config at the loop (branch pattern from loop.go:3651-3675).

## Verified Anchors

- internal/llm/context_compactor.go:814 — func (c *ContextCompactor) pruneToolOutputs(messages []ChatMessage) []ChatMessage
- internal/llm/context_compactor.go:816-817 — protectedBudget = 40000; minSavings = 20000

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C4 verbatim (../master.md Interface Contracts C4): MaskingPolicyConfig,
MaskDecision{ShouldMask bool; Reason string}, Decide(tokensRemoved,
suffixTokens, remainingCalls int) MaskDecision.
```

### What This Leaf Consumes

- None (pure).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | C4 types + Decide in internal/llm/masking_policy.go; defaults: KeepRecent 8, CadenceMultiplier 2, CachePriceRatio 0.1, BreakEven true, MinSavingsFloorTokens 20000 | Create: internal/llm/masking_policy.go | `go build ./internal/llm/` | gate RED on types | compiles |
| T2 | Package pin appended to an EXISTING internal/llm test file: table covering — break-even pass at c=0.5 with large B; refuse at c=0.1 with small B; refuse at c=0.03 always (rule: at c<=0.05 any realistic (B,S,R) fails — verify algebraically and pin the boundary row); floor refusal; disabled; zero-token edge cases (B=0, S=0, R=0) | Modify: existing internal/llm/context_compactor_test.go (append) | `go test -p 2 ./internal/llm/ -run TestMaskingPolicyDecide -count=10` | pin absent | green x10 (determinism) |
| T3 | Docs comment block on Decide quoting the rule and its source (Context-Has-a-Price Eq.2, R*c*B > (1-c)*S) verbatim | (same file as T1) | visual | n/a | comment present |

## Self-Verification Checklist

- [ ] Package pin green at -count=10; `go build ./...`; gofmt clean
- [ ] Reason strings exact per C4; epsilon 1e-9 on the comparison
- [ ] At c<=0.05 with defaults Decide never masks (pinned row)
- [ ] No I/O, no clock, no randomness in Decide

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail (incl. -count=10 pass);
3. Deviations.

## Review Checklist (For Review Agent)

- [ ] C4 field names/types exact; defaults exact
- [ ] The algebra: LHS = R*c*B, RHS = (1-c)*S — check the pinned rows
      actually compute these (a row asserting wrong LHS passes vacuously)
- [ ] No scope creep (no wiring here)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Go float determinism (pitfall 26): no map iteration in the computation;
  single expression; epsilon compare only against the product terms.
- Keep Decide allocation-free (returns a small struct by value).
