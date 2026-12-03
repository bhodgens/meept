# 00T — Supervisor Core Gate Tests (test gate)

> **For the implementing agent:** TESTS ONLY, RED. Production untouched.
> **Do NOT commit** — no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Config zero-value inertness, validation, judge fail-open
  table, posture, prefilter/hook budget, verdict accessors —
  internal/config + internal/agent.
- **Dependencies:** none (RED-by-design; judge rows also assert the
  frozen contract values — author them AFTER CONTRACT_FROZEN lands if
  the gate dispatches early)
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Freeze R7/R8/R6 behavior before implementation: the feature is inert by
default, the judge never stalls a turn, and the posture chain gates the
judge call.

## Context

- [internal/config/schema.go:3024] - ClassifierModel declaration style
  to mirror for the new fields
- [internal/config/schema.go:4754] - defaults block precedent
  (`ClassifierModel: ""`)
- [internal/agent/loop_refusal.go:77] - handleRefusal: the harness the
  supervisor composes with, never duplicates
- [internal/llm/posture.go] - data_posture chain (C4)

## Verified Anchors

- [internal/agent/loop.go:3994] - RunOnceWithParts (hook entry seam)
- [internal/agent/loop_refusal.go:245] - disclosure suffix precedent

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/config/supervisor_gate_test.go`,
`internal/agent/supervisor_gate_test.go`.

### What This Leaf Consumes

- [C-RS1] RefusalSupervisorConfig field names + zero values
- [C-RS2] verdict category string values (research-frozen)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Inertness golden: config zero-value => no judge call, reply byte-identical (table over 3 reply shapes incl. prose decline) | Test: internal/agent/supervisor_gate_test.go | `go test ./internal/agent/ -run TestSupervisorInert -count=1` | config fields undefined | PASS | Given disabled config + soft-decline reply; Then zero judge invocations, reply bytes equal |
| T2 | Config validation: unknown `actions` value => config error at load; defaults block carries enabled=false / timeout 1500 / retry_budget 1 / ["disclose"] / sanitize_target "fallback"; sanitize_retry in Actions with empty sanitize_model => config error (A1) | Test: internal/config/supervisor_gate_test.go | `go test ./internal/config/ -run TestSupervisorConfig -count=1` | fields undefined | PASS | Given actions ["banana"]; Then load errors naming the field; Given actions ["sanitize_retry"] with empty sanitize_model; Then load errors naming sanitize_model |
| T3 | Judge fail-open table: timeout / transport error / unparseable verdict => verdict not_refusal-equivalent, turn completes, ONE bounded log line each | Test: internal/agent/supervisor_gate_test.go | `go test ./internal/agent/ -run TestSupervisorFailOpen -count=1` | judge symbols undefined | PASS | Given each failure mode; Then completion unchanged, log count <=1 |
| T4 | Posture: sensitive turn + cloud-only judge candidate => judge call blocked, turn completes as not-refusal | Test | `go test ./internal/agent/ -run TestSupervisorPosture -count=1` | posture wiring absent | PASS | Given sensitive turn; Then no judge dial to non-cleared model |
| T5 | Hook budget: prefilter hit => exactly ONE judge call per turn; provider-signal RefusalError already fired => ZERO judge calls | Test | `go test ./internal/agent/ -run TestSupervisorBudget -count=1` | hook absent | PASS | Given both scenarios; Then call counts 1 and 0 |
| T6 | Verdict accessors: category + confidence reachable from the loop turn scope (branch 02's seam) | Test | `go test ./internal/agent/ -run TestSupervisorVerdictAccess -count=1` | accessors absent | PASS | Given a stored verdict; Then accessor returns exact category string |
| T7 | Judge prompt invariant (CONTRACT_FROZEN-gated): prompt names all five category values verbatim from the research doc | Test | `go test ./internal/agent/ -run TestSupervisorPrompt -count=1` | prompt not yet coded | PASS | Given built prompt; Then contains all five C-RS2 strings |

## Self-Verification Checklist

- [ ] RED only on missing supervisor symbols; no existing test file diffs
- [ ] Fakes: in-process judge double (no sockets); reuse the loop test
      harness patterns from loop_refusal_test.go
- [ ] No user/reply text asserted in log lines (privacy invariant)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED tail; 3. any contract ambiguity found.

## Review Checklist (For Review Agent)

- [ ] T1 golden compares reply BYTES, not just no-error
- [ ] T3 table covers all three failure modes independently
- [ ] T5 count assertions are exact (==1, ==0), not >=

## Notes

- If CONTRACT_FROZEN has not landed when this gate dispatches, author
  T1-T6 and leave T7 as a skipped stub with a dated note; the
  orchestrator dispatches the T7 fill as a one-task follow-up.
