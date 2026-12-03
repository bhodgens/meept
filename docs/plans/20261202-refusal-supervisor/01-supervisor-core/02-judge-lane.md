# Judge Lane (Bounded Local Call) — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T3-T4
> and T7 rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** The supervisor judge call: resolve the model (C-RS1
  Model="" => classifier alias lane), build the FROZEN prompt (research
  doc verbatim), apply the posture chain, one bounded call with
  fail-open on timeout/error/unparseable, parse the C-RS2 verdict.
- **Dependencies:** 00 CONTRACT_FROZEN (prompt text) + 01 REVIEWED
  (config fields)
- **Estimated Context:** 75K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B-seq (before 03)

## Goal

A judge double (and later a real local model) returns a typed
SupervisorVerdict or the call fails open. No path stalls or fails the
turn.

## Context

- [docs/research/refusal-judge-contract.md] - FROZEN prompt + verdict
  JSON keys + thresholds (the ONLY prompt source)
- [internal/config/schema.go:3024] - ClassifierModel: the default lane
- [internal/agent/loop_refusal.go:110] - ResolveEscalationRef: the
  model-ref resolution seam to mirror for the supervisor ref
- [internal/llm/posture.go] - data_posture chain (C4): the judge call
  passes the same admission checks as any turn call
- [internal/agent/loop_refusal.go:345] - streamAccumulator region: the
  turn-scoped state pattern the verdict slot follows

## Verified Anchors

- [internal/agent/loop.go:3994] - RunOnceWithParts (lane call site)
- [internal/agent/loop_refusal.go:110] - ResolveEscalationRef seam
- [internal/llm/errors_refusal.go:35] - RefusalError struct (the
  provider-signal type this lane never fabricates)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent (new file supervisor_judge.go):
type SupervisorVerdict struct {
    Category   SupervisorCategory
    Confidence float64
}
type SupervisorCategory string
const (
    SupCatNotRefusal      SupervisorCategory = "not_refusal"
    SupCatProviderSignal  SupervisorCategory = "provider_signal"
    SupCatSoftDecline     SupervisorCategory = "soft_decline"
    SupCatPartialBoundary SupervisorCategory = "partial_boundary"
    SupCatPolicyRedirect  SupervisorCategory = "policy_redirect"
)
// func (l *AgentLoop) runSupervisorJudge(ctx, userPrompt, reply string) (SupervisorVerdict, error)
// — bounded by C-RS1 TimeoutMs; fail-open error returns; posture check
// BEFORE dialing; parse failure = error (fail-open at caller).
```

### What This Leaf Consumes

- [C-RS1] config fields (01)
- [C-RS2 frozen] prompt + JSON keys + thresholds from the research doc

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Timeout fail-open: judge double sleeps past TimeoutMs => error, turn completes, one log | Create: internal/agent/supervisor_judge.go; Test wired by gate | `go test ./internal/agent/ -run TestSupervisorFailOpen -count=1` | symbols undefined | gate T3 GREEN | Given stalled judge; Then fail-open verdict + completion |
| T2 | Transport-error + unparseable-verdict fail-open paths | Modify: supervisor_judge.go | same as T1 | paths absent | gate T3 all rows GREEN | Given garbage JSON; Then fail-open, not a panic |
| T3 | Posture pre-check: resolve judge config; if the resolved model fails the data_posture chain for the turn's posture, skip the call (return not-refusal-equivalent) | Modify: supervisor_judge.go | `go test ./internal/agent/ -run TestSupervisorPosture -count=1` | wiring absent | gate T4 GREEN | Given sensitive turn + cloud judge; Then no dial, immediate skip |
| T4 | Prompt build: verbatim from the research doc; parse response JSON into SupervisorVerdict; unknown category string => fail-open error | Modify: supervisor_judge.go | `go test ./internal/agent/ -run TestSupervisorPrompt -count=1` | prompt absent | gate T7 GREEN | Given built prompt; Then all five category strings present |
| T5 | Model resolution: Model="" => classifier lane (ClassifierModel alias resolution, mirroring ResolveEscalationRef's alias-or-ref shape); named ref resolves visibly or fail-open | Modify: supervisor_judge.go | `go test ./internal/agent/ -run TestSupervisorResolve -count=1` | resolution absent | resolve table GREEN | Given "" and a named alias; Then both resolve; missing alias => warn + fail-open |

## Self-Verification Checklist

- [ ] Prompt text byte-matches the research doc (no paraphrase)
- [ ] All three fail-open modes return, never panic, never block >TimeoutMs
- [ ] No alias-health writes; no RecordAliasFailure anywhere new
- [ ] Logs carry category/model/latency only — no user or reply text

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate run tail; 3. deviations (esp. verdict package
   home decision + import-cycle check result).

## Review Checklist (For Review Agent)

- [ ] Prompt strings grep-match the research doc
- [ ] Fail-open returns carry the WHY (timeout vs error vs parse) in the log
- [ ] Posture check happens BEFORE any dial (not after)
- [ ] Verdict types stdlib-only (no internal/llm import without the
      cycle check documented)

## Notes

- The lane does NOT dispatch retries: one call, one verdict. Budget
  enforcement lives in 03 (the hook), not here.
- If the verdict types land better in their own small package (02
  consumes them too), state the choice + cycle check in the report;
  the orchestrator arbitrates before 02 dispatches.
