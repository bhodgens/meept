# Gate G-RTS: Routing + State Model Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY. RED for missing-implementation
> reasons. Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for HI-4 (blocked TaskState), HI-5 (hard claim
  mode), finding J (first-class local providers), finding K (unrated-model
  policy).
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 25m | tool calls 70 | thinking full
- **Concurrency Group:** W0

## Goal

Pin four contracts across internal/task, internal/queue, internal/llm.

## Verified Anchors

- internal/task/task.go:18-36 + transitions.go map — no StateBlocked
- internal/queue/job.go:125-131 — soft-preference WithAgentID doc
- internal/llm/provider_registry.go:17-18 — ollama/lmstudio ids exist,
  vllm/llama-server absent (generic base_url only)
- internal/llm/quality.go:10 — "block unmarshals to the zero Quality"
  silent-degradation path

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests: `TestBlockedState_Legal`, `TestBlockedState_Illegal`,
`TestHardClaim_OpaqueAndWildcard`, `TestVLLMLlamaFirstClass`,
`TestUnrated_PolicyFlagged`.

### What This Leaf Consumes

- [HI-4] StateBlocked enum + edges; [HI-5] queue.hard_claims config
- leaf 10: ProviderIDVLLM / ProviderIDLlamaServer entries w/ discovery +
  capabilities; leaf 11: config llm.unrated_policy warn|floor|exclude

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | blocked: pending->blocked, blocked->executing/cancelled/failed legal; completed->blocked illegal; validateTaskStateString accepts; transitions_test-style table | Create: internal/task/blocked_state_gate_test.go | `go test ./internal/task -run TestBlockedState -count=1` | enum absent | later | table |
| T2 | hard_claims=true: agent A cannot claim B-pinned job; wildcard jobs claimable by all; false = today's behavior pinned | Create: internal/queue/hard_claim_gate_test.go | `go test ./internal/queue -run TestHardClaim -count=1` | config/SQL absent | later | claim races table |
| T3 | provider_registry lists vllm + llama-server w/ default base urls, caps incl CapToolConstraint, context-discovery hooks attached (mirror ollama test asserts) | Create: internal/llm/local_providers_gate_test.go | `go test ./internal/llm -run TestVLLMLlamaFirstClass -count=1` | ids absent | later | Given CanonicalProviders; Then both present |
| T4 | unrated model selection: policy=warn logs+serves; floor blocks quality-critical lanes; exclude skips — three table cases | Create: internal/llm/unrated_gate_test.go | `go test ./internal/llm -run TestUnrated -count=1` | silent zero-Quality today | later | Given zero Quality + code lane; Then per-policy outcome |

## Self-Verification Checklist

- [ ] Five pinned test names; only *_test.go; existing transition/claim
      pins untouched
- [ ] T2 pins BOTH hard and soft modes (regression safety)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** FAIL lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] HI-4/HI-5 edge sets match master contracts verbatim
- [ ] APPROVED or gaps
