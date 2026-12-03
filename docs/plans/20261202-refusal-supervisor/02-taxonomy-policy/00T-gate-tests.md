# 00T — Taxonomy + Policy Gate Tests (test gate)

> **For the implementing agent:** TESTS ONLY, RED. Production untouched.
> **Do NOT commit** — no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Policy table, confidence gate, action executors, event
  payload — internal/agent.
- **Dependencies:** 01/01 config fields committed
- **Estimated Context:** 50K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Freeze R2/R3: the taxonomy governs; the default config annotates only;
one_hop reuses the existing hop machinery exactly once.

## Context

- [internal/agent/loop_refusal.go:77] - handleRefusal (one_hop delegates here)
- [internal/agent/verification_escalation.go:37] - TopicAgentModelEscalated
- [internal/agent/loop_refusal.go:245] - disclosure suffix precedent

## Verified Anchors

- [internal/agent/loop_refusal.go:31] - maxRefusalFallbackHops (delegation
  must consume from THIS counter via handleRefusal, never a second one)

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/agent/supervisor_policy_gate_test.go`.

### What This Leaf Consumes

- [C-RS2] verdict accessors (01/03)
- [C-RS3] policy table + action set (01 here)
- [C-RS5] event payload key + disclosure shapes (02 here)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Policy table: every category -> its exact allowed-action set (C-RS3); unknown category => not_refusal-equivalent | Test: internal/agent/supervisor_policy_gate_test.go | `go test ./internal/agent/ -run TestSupervisorPolicyTable -count=1` | table absent | PASS | Given each category; Then allowed set matches C-RS3 exactly |
| T2 | Confidence gate: verdict below the frozen threshold behaves as not_refusal for ACTION selection (verdict itself still stored) | Test | `go test ./internal/agent/ -run TestSupervisorConfidence -count=1` | gate absent | PASS | Given confidence 0.2 soft_decline; Then no action fires, slot retains verdict |
| T3 | Disclose executor: reply gains EXACTLY the C-RS5 suffix, nothing else mutated; idempotent (no double suffix) | Test | `go test ./internal/agent/ -run TestSupervisorDisclose -count=1` | executor absent | PASS | Given declined reply; Then suffix appended once; other bytes equal |
| T4 | one_hop delegation: handleRefusal invoked once, hop counter +1, epoch bumped, escalated event carries supervisor_category | Test | `go test ./internal/agent/ -run TestSupervisorOneHop -count=1` | executor absent | PASS | Given one_hop opted + soft_decline; Then single delegation, payload key present |
| T5 | Surface executor: reply returned unchanged, category logged, no event | Test | `go test ./internal/agent/ -run TestSupervisorSurface -count=1` | executor absent | PASS | Given surface; Then zero mutation |
| T6 | Default-config guard: Actions=["disclose"] => one_hop/surface/sanitize UNREACHABLE (policy resolution clamps to disclose) | Test | `go test ./internal/agent/ -run TestSupervisorDefaultClamp -count=1` | clamp absent | PASS | Given default config + soft_decline; Then disclose fires, never one_hop |
| T7 | sanitize_retry rows (A1/D3): partial_boundary + configured sanitize => executor invoked once, supervisor budget consumed, SanitizeModel called (never the judge/serving model); not-sanitizable => degrade to disclose + Warn | Test | `go test ./internal/agent/ -run TestSupervisorSanitize -count=1` | executor absent | PASS | Given sanitize config + partial_boundary verdict; Then one sanitize call + one target dispatch, budget -1; Given not-sanitizable signal; Then disclose suffix + Warn |

## Self-Verification Checklist

- [ ] RED only on missing policy/executor symbols
- [ ] No new bus topic string anywhere in the test file
- [ ] Hop assertions read the REAL counter (not a test double of it)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED tail; 3. ambiguities (threshold source doc
   section if unclear).

## Review Checklist (For Review Agent)

- [ ] C-RS3 sets asserted exhaustively (every category x every action)
- [ ] Suffix byte-exact vs C-RS5
- [ ] T4 asserts hops via the loop's own counter accessor

## Notes

- The threshold value comes from the research doc §3 — quote it in the
  test with a comment naming the doc section.
