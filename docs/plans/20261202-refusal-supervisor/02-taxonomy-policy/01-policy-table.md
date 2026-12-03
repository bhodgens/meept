# Policy Table (Category -> Action Resolution) — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T1, T2,
> T6 rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C-RS3: the pure policy-resolution function + package-scope
  table mapping verdict categories to allowed actions, confidence
  gating, and the default-config clamp.
- **Dependencies:** 01/03 verdict accessors REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B (dispatched before 02 — shared-file serialization)

## Goal

A pure, table-driven decision layer: (category, confidence, configured
actions) -> one action, with fail-safe defaults. No model calls, no
state mutation.

## Context

- [internal/agent/loop_refusal.go:19-22] - the precedence-comment style
  to mirror for the table documentation
- [docs/research/refusal-judge-contract.md §2-3] - category definitions
  + confidence threshold (frozen values)
- [C-RS3 in master.md] - the category -> allowed-action sets (verbatim)

## Verified Anchors

- [internal/agent/loop_refusal.go:31] - maxRefusalFallbackHops (delegation
  target's budget — this leaf never touches it)
- [internal/agent/supervisor_judge.go] - SupervisorCategory constants
  (01/02 output; resolve by symbol, not line)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent (new file supervisor_policy.go):
type SupervisorAction string
const (
    SupActDisclose SupervisorAction = "disclose"
    SupActOneHop   SupervisorAction = "one_hop"
    SupActSurface  SupervisorAction = "surface"
)
// var supervisorPolicyTable = map[SupervisorCategory][]SupervisorAction{...} // per C-RS3, comment per row
// func resolveSupervisorAction(v SupervisorVerdict, configured []string) SupervisorAction
//   - confidence below the frozen threshold => SupActDisclose (annotate-only)
//     unless disclose not configured => no-op surface semantics (return "" sentinel? NO —
//     return SupActDisclose only if allowed; else the category's surface row)
//   - unknown category / unknown configured action => fail-safe disclose-or-surface
//   - DEFAULT clamp: configured==["disclose"] can never resolve one_hop
```

### What This Leaf Consumes

- [C-RS2] SupervisorVerdict/Category (01/02)
- [C-RS1] configured Actions strings (01/01)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Table literal per C-RS3 (A1-amended: partial_boundary gains sanitize_retry) with per-row why-comments; resolution fn selects the highest-priority configured action within the category's allowed set | Create: internal/agent/supervisor_policy.go; Test via gate | `go test ./internal/agent/ -run TestSupervisorPolicyTable -count=1` | symbols absent | gate T1 GREEN | Given category+config; Then resolved action is in the allowed set and configured |
| T2 | Confidence gate from the frozen threshold: below => disclose (or the category's surface fallback) | Modify: supervisor_policy.go | `go test ./internal/agent/ -run TestSupervisorConfidence -count=1` | gate absent | gate T2 GREEN | Given low confidence; Then annotate-only |
| T3 | Default clamp: ["disclose"] config mathematically cannot resolve one_hop/surface/sanitize_retry (assert in fn, not just tests) | Modify: supervisor_policy.go | `go test ./internal/agent/ -run TestSupervisorDefaultClamp -count=1` | clamp absent | gate T6 GREEN | Given defaults; Then one_hop unreachable for every category |
| T4 | Fail-safe rows: unknown category, empty configured list, unknown configured string => disclose-or-surface, never panic, never one_hop; sanitize_retry configured but sanitize_model empty cannot happen (config load rejects) — resolution treats it as disclose defensively anyway | Modify: supervisor_policy.go | `go test ./internal/agent/ -run TestSupervisorPolicyTable -count=1` | rows absent | malformed-input rows GREEN | Given garbage inputs; Then safe action, no panic |

## Self-Verification Checklist

- [ ] Table rows comment-match C-RS3 exactly (five categories)
- [ ] Pure function: no loop-state reads/writes, no logging of user text
- [ ] Threshold constant cites the research doc section

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate tail; 3. any C-RS3 ambiguity resolved + how.

## Review Checklist (For Review Agent)

- [ ] provider_signal row routes ONLY to one_hop per C-RS3
- [ ] Resolution is deterministic (table iteration ordered — map range
      is not; sort or use ordered slice)
- [ ] No dead code (every declared symbol is called by the executors
      leaf or the hook)

## Notes

- Deterministic selection: when multiple configured actions are
  allowed, prefer disclose > one_hop > surface (annotate before act;
  act before give-up). State this order in the table comment.
