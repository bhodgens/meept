# Swarm Test Gate (Full Failing Suite) - Implementation Leaf

> **For the implementing agent:** You are the TEST-GATE implementer for
> this leaf. Write TESTS ONLY - no implementation. Every test must fail RED
> for a missing-implementation reason (undefined symbol), not a compile
> error from hand-rolled stubs of future code. Report suspected-wrong gate
> expectations to the orchestrator instead of adjusting them. Do NOT
> commit. Do NOT use read_file on existing source files - explore with
> search_files or terminal cat. After writing a file, do NOT read it back -
> write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** the complete failing unit-test suite for the swarm tree: TestGate file covering contracts C1-C5 behaviors F1-F9.
- **Dependencies:** none (tests compile against CONTRACT names that leaves 01-05 will define; use minimal `var _ =` reference style ONLY inside test expectations, never stub implementations)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A (file-disjoint from leaf 01: this leaf creates ONLY *_test.go files under internal/swarm/)
- **Issues:** bhodgens/meept#481 (epic #480)
- **Audit references:** master.md Test Gate matrix F1-F9

## Goal

Encode the swarm contracts as executable expectations BEFORE any
implementation exists. Leaves 01-04 make these tests pass; the orchestrator
validates the suite against the Test Gate matrix in Phase 0 and never lets
a later leaf weaken a gate test.

## Context

Package internal/swarm does not exist yet. Create it with the test files
only. A Go package consisting solely of _test.go files compiles under
`go test`; every test references contract symbols (ParsePlan, OpenStore,
NewRunner, NewReferee, NewLoop) and fails RED with "undefined" errors -
this is the EXPECTED gate state. Do not write a single line of
non-test code, and do not create stub implementations to make the suite
compile further: undefined-symbol failures ARE the RED state.

- plans/20261227-swarm-agent/master.md - contracts C1-C5 + Test Gate matrix - the spec you encode
- Leaf docs 01-04 - task tables - the Given/When/Then details per test

## Verified Anchors

- plans/20261227-swarm-agent/master.md - [Contracts C1-C5] - symbol and field names (grep the master doc, not the code)
- plans/20261227-swarm-agent/01-swarm-state.md through 04-swarm-loop.md - [T-row Given/When/Then columns] - assertion details

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/swarm/gate_test.go (or split: plan_gate_test.go, state_gate_test.go,
eval_gate_test.go, referee_gate_test.go, loop_gate_test.go)
Test names MUST match the Test Gate matrix cell names:
TestParsePlan, TestIsBetter, TestStore, TestSwarmConfig, TestScoreParse,
TestEvaluateDir, TestVerifyCandidate, TestEvalTimeout, TestRefereeParse,
TestRefereeThreshold, TestRefereePromptContract, TestStretchTiers,
TestStretchFallback, TestLoopRunDrains, TestLoopGreedySeeding,
TestLoopPromotion, TestBudgetPool, TestHotBudgetEdit, TestStaleGenDefaultOff,
TestLegRequestAmnesia
```

### What This Leaf Consumes

- Contract symbols C1-C5 (undefined today - that is the point)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state (post-implementation, for validation only) | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Contract tests F2-F7 subset: plan/store/config | Create: internal/swarm/plan_gate_test.go, internal/swarm/state_gate_test.go, internal/swarm/config_gate_test.go | `go test ./internal/swarm/ -count=1` 2>&1 | all tests fail RED (undefined: ParsePlan / OpenStore / SwarmConfig) | per leaf 01 T1-T4 rows | encode leaf 01's four GWT rows exactly (JSON field-name asserts included) |
| T2 | Contract tests F3-F4 subset: eval + referee | Create: internal/swarm/eval_gate_test.go, internal/swarm/referee_gate_test.go | `go test ./internal/swarm/ -count=1` 2>&1 | all tests fail RED (undefined: NewRunner / NewReferee) | per leaves 02-03 rows | encode the SWARM_SCORE parse, timeout-kill, threshold, prompt-verbatim, tier-band, and fallback rows exactly |
| T3 | Contract tests F1-F2 + F5-F7: loop | Create: internal/swarm/loop_gate_test.go | `go test ./internal/swarm/ -count=1` 2>&1 | all tests fail RED (undefined: NewLoop / LegRequest) | per leaf 04 rows | encode drain-count, greedy-seeding, promotion-gate, budget-pool, hot-edit, stale-gen-default-off, and amnesia-shape rows exactly |
| T4 | RED-state report | (report only) | `go test ./internal/swarm/ -count=1 2>&1 | grep -c 'undefined'` | report the count | n/a | The completion report MUST list the exact undefined-symbol list so the orchestrator can pin the gate |

## Self-Verification Checklist

- [ ] Every test name matches the Test Gate matrix exactly
- [ ] Zero non-test code written (no .go files without _test suffix under internal/swarm/)
- [ ] No stub implementations of contract symbols
- [ ] Assertions encode CONTRACT field names verbatim (json tag strings appear in the asserts)
- [ ] Report lists every expected-undefined symbol

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [test files created]
2. **Verify command + output:** `go test ./internal/swarm/ -count=1` (RED expected) + the undefined-symbol list
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Tests only; no implementation code
- [ ] Every matrix row F1-F9 has at least one named test
- [ ] JSON contract field names asserted as literal strings
- [ ] Doubt-clause prompt assertion is a verbatim substring check
- [ ] No line-number corruption; no debug artifacts

Output: APPROVED or specific gaps with file + line references.

## Notes

- config_gate_test.go tests internal/config's SwarmConfig schema (leaf 01
  T4) but lives under internal/swarm/ ONLY if the test needs no config
  package imports beyond the schema - if the SwarmConfig symbol lives in
  internal/config, put the config gate test in internal/config/ as
  swarm_config_gate_test.go instead (state the choice in the report).
- Keep table-driven style; one t.Run per GWT row so later leaves can
  report partial progress per row.
- The prompt-verbatim assertion must check the exact doubt-clause
  substring from contract C4, not a paraphrase.
