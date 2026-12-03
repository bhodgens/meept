# Advisory Result-Check Hook — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T5 row
> pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** The post-verification advisory result-check: after the
  FROZEN output-filter chain completes a step, one bounded judge call
  re-reads result-vs-claims and LOGS divergences. Advisory only: no
  gating, no retries, no step-state mutation. D4 owned here.
- **Dependencies:** 01 + 02 REVIEWED (this branch)
- **Estimated Context:** 65K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C-seq (last)

## Goal

The "checking results" half of the source post's fleet vision, landed
safely: divergence telemetry exists without touching the frozen
verification pipeline's semantics.

## Context

- [docs/workflows/output-filters.md] - the FROZEN order: result ->
  claims-vs-evidence -> filters -> validation -> ReviewStep ->
  adversarial verification. This hook runs AFTER all of it.
- [internal/agent/loop_refusal.go:31] - budget discipline precedent
- [01/02 supervisor_judge.go] - the judge lane + posture + fail-open
  (reused; the result-check is a second caller with its own budget)
- [docs/research/refusal-judge-contract.md] - prompt style (the
  result-check prompt is a NEW section this leaf requests via the
  orchestrator addendum if not present — see Notes)

## Verified Anchors

- [internal/agent/loop.go:3994] - RunOnceWithParts (step assembly region)
- [docs/workflows/output-filters.md] - chain order citation

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent (new file supervisor_resultcheck.go):
// func (l *AgentLoop) runSupervisorResultCheck(ctx, stepResult, claims string)
//   - fires AFTER the verification chain completes, per step, when
//     Enabled; budget 1 call/step; posture + fail-open identical to
//     the reply judge;
//   - output: ONE advisory log line (structured: divergence bool,
//     category, latency) — NEVER a retry, NEVER step-state mutation,
//     NEVER a filter-chain verdict.
```

### What This Leaf Consumes

- [C-RS1] Enabled/Model/TimeoutMs
- [01/02] judge lane (bounded call, posture, fail-open)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Hook placement: locate the post-verification completion point in the step pipeline; call the check AFTER it; feature-off adds zero work | Create: internal/agent/supervisor_resultcheck.go; Modify: the step pipeline completion site (locate by symbol) | `go test ./internal/agent/ -run TestSupervisorResultCheck -count=1` | hook absent | gate T5 GREEN | Given verified step; Then one advisory call after verification; Given disabled; Then zero calls |
| T2 | Budget + fail-open: 1 call/step max; timeout/error => single log with why, no second attempt | Modify: supervisor_resultcheck.go | `go test ./internal/agent/ -run TestSupervisorResultCheck -count=1` | budget absent | rows GREEN | Given stalled judge; Then one fail-open log, turn continues |
| T3 | Divergence log: structured fields only (no result text in logs — privacy); divergence flag from the verdict category mapping | Modify: supervisor_resultcheck.go | `go test ./internal/agent/ -run TestSupervisorResultCheck -count=1` | mapping absent | log fields asserted | Given divergence verdict; Then log carries divergence=true + category, no user text |
| T4 | Doc: result-check section in the feature doc (ordering diagram: strictly after the frozen chain; advisory semantics; D4 status) | Modify: docs/workflows/refusal-supervisor.md | `grep -c "result-check" docs/workflows/refusal-supervisor.md` >= 2 | section absent | doc present | Given reader; Then ordering + advisory contract documented |

## Self-Verification Checklist

- [ ] ZERO mutations of: FilterRetryCount, validation retries, ReviewStep
      verdicts, step state
- [ ] The frozen chain's existing tests untouched green
- [ ] Budget is per-step (not per-turn) and independent of the reply
      judge's per-turn budget
- [ ] No user text in any log line

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate tail; 3. the exact completion-site anchor used;
4. D4 status note (beside, pending owner merge ruling).

## Review Checklist (For Review Agent)

- [ ] Hook site is AFTER adversarial verification in the pipeline
      (grep the ordering; cite both anchors)
- [ ] A forced divergence verdict changes NOTHING downstream (state
      snapshot before/after equal)
- [ ] Feature doc states D4 is open and the check is advisory

## Notes

- The result-check PROMPT is not in the research doc (leaf 00 scoped
  the reply judge). Do NOT invent prompt text: use the research doc's
  judge prompt SKELETON with the result-vs-claims substitution point
  marked, and file the full prompt as a discovered issue for the
  orchestrator — either an addendum to the research doc (lesser
  artifact updates) or a follow-up leaf. Record the decision in the
  report; the orchestrator arbitrates before review.
- D4: if the owner rules MERGE into adversarial verification before
  dispatch, this leaf re-scopes via addendum (verification-pipeline
  extension instead of advisory hook).
