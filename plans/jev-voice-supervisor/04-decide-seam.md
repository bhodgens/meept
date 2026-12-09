# Supervisor Decide-Seam - Implementation Leaf

> **For the implementing agent:** Implement all tasks TDD. Both gate suites
> committed — make 00T-gate-supervisor green; never edit gate files.
> Do NOT commit.

## Meta
- **Parent:** ../master.md
- **Scope:** C3 in internal/voice/supervisor.go + the two new config fields on the Voice schema + daemon wiring choosing decide vs text shape. (C4 policy text/stanzas are owned by 05 — this leaf only exposes the seam C4 feeds.)
- **Dependencies:** 03, 00T-gate-supervisor, 01 (live C1, indirectly via 03)
- **Estimated Context:** 80K
- **Budget:** wall 30m | tool calls 130 | thinking full
- **Concurrency Group:** C

## Goal
The supervisor asks the voice-side model seam for a PROBABILITY when the
resolved supervisor model is decision-shaped, applies the configured
threshold + fail-open posture, and never changes behavior for text-shaped
chatter (byte-identity pins from the gate).

## Context
- `internal/voice/supervisor.go` — Check :165 order (disabled -> never-patterns -> cache -> Ask), SupervisorConfig :49 (add Threshold float64 + FailOpen bool, zero-value = fail-closed legacy), text path untouched
- `internal/config/schema.go` Voice block — supervisor_enabled/timeout_ms/model exist (~1426-1429 operator config); add `supervisor_threshold` + `supervisor_fail_open` fields beside them
- `internal/daemon/components.go` ~6310-6330 voiceSupervisorChatter — when ModelConfig.DecisionType=="systemone" for the resolved supervisor_model ref, wire a decider (over the SAME resolver ModelConfig base URL, per 03's client or a thin adapter exposing DecideSpeak) instead of the text *llm.Client chatter; both satisfy SupervisorConfig injection
- cache semantics (sentenceCache): keep keyed by sentence; decided verdicts cache too (same C6 TTL posture) — report the choice
- reason strings: decision:pass / decision:low-p / failopen — pin exact values in the leaf report for 05/07/08

## Verified Anchors
- supervisor.go:40-47,157-244; SupervisorConfig:49-55
- components.go voiceSupervisorChatter block (grep exact lines at exec)
- config schema supervisor_* fields (grep in schema.go)

## Interface Contracts (From Parent)
Exposes: SupervisorDecider interface, Check probability path, config keys,
reason strings. Consumes: C1/C2/C3, 03 behavior.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | interface + config fields | Modify: supervisor.go, internal/config/schema.go | gate RED->GREEN go test ./internal/voice/ -run TestSupervisor | gate fails on missing seam | all 4 gate tests green | per gate |
| T2 | daemon wiring shape-choice | Modify: internal/daemon/components.go | go build ./... && go test -p 2 ./internal/voice/ ./internal/daemon/ -count=1 | — | green | decider chosen when decision_type set |
| T3 | byte-identity + never-pattern order | gate covers; run FULL existing supervisor suite | same | — | all green | pins untouched |
| T4 | telemetry | supervisor Check logs one INFO line per decide: verdict + rounded p bucket (NEVER sentence text — C4 telemetry rule) | visual review + test | — | line present | — |

## Self-Verification Checklist
- [ ] supervisor_fail_open=false reproduces EXACT old deny-on-error behavior
- [ ] timeout budget still supervisor_timeout_ms (400ms) applies to the decide call ctx
- [ ] no sentence text in any log line
**DO NOT COMMIT.**

## Completion Report Format
1. files 2. gate+suite tails 3. reason-string + cache-decision summary (feeds 05/07/08)

## Review Checklist (For Review Agent)
- [ ] C3 pins: text path UNTOUCHED (diff review); order preserved; cache behavior documented
- [ ] telemetry privacy (no sentence in logs)

Output: APPROVED or gaps.

## Notes
Worktree per master. Cache: decision path reusing sentenceCache is FINE;
note that a cached decision skips re-evaluation even if threshold changed —
acceptable, cache is per-call-lifetime; report says so.
