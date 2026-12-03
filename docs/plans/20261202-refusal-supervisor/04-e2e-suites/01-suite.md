# Refusal-Supervisor E2E Suite — Implementation Leaf

> **For the implementing agent:** Make the frozen S1-S7 scenario table
> GREEN. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement `e2e/suites/refusal-supervisor/`: fake judge
  double server + scratch rig + S1-S7 per the frozen table + revert
  non-vacuity proofs for S1/S4.
- **Dependencies:** 00T VALIDATED; branches 01-03 COMPLETE
- **Estimated Context:** 80K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Budget exceptions:** `MEEPT_E2E_SUITES=refusal-supervisor go test
  -tags e2e -p 2 ./e2e/suites/refusal-supervisor/` (~10m bounded sweep
  — a declared gate exception the stall watchdog reads as progress)
- **Concurrency Group:** D

## Goal

Every scenario from the 00T table passes against the real seams with a
fake judge; the legacy refusal suite stays untouched green.

## Context

- [e2e/suites/refusal/helpers_test.go + refusal_test.go] - the harness
  + scratch-rig pattern to extend (fake chatter, RegistryConfig
  patterns — root AGENTS.md fake-chatter rule:
  RegistryConfig.SharedChatter where a rig needs it)
- [e2e/suites/quota-park/] - a park/e2e suite with an event-assertion
  pattern worth copying for the escalated-payload checks
- [docs/research/refusal-judge-contract.md §6] - corpus fixtures
  (verbatim)
- [00T frozen scenario table] - S1-S7 (the spec)

## Verified Anchors

- [internal/agent/loop_refusal.go:245] - disclosure suffix (S2/S3 asserts)
- [internal/agent/verification_escalation.go:37] - topic (S1 payload assert)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
e2e/suites/refusal-supervisor/
  helpers_test.go   — fake judge double (loopback HTTP server speaking
                      the C-RS2 wire format; call-count + latency knobs)
  suite_test.go     — S1-S7, each with Given/When/Then from the table
Registered in the e2e manifest (00T landed the row).
```

### What This Leaf Consumes

- [C-RS1..C-RS5] via the real daemon seams (no re-implementation)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Fake judge double: loopback server, C-RS2 JSON responses, scripted verdicts, call counter, latency fault knob | Create: e2e/suites/refusal-supervisor/helpers_test.go | `go vet -tags e2e ./e2e/suites/refusal-supervisor/` | dir absent | builds | Given scenario; Then double serves scripted verdict + records calls |
| T2 | S1+S2 (detect + disclose): corpus soft-decline reply -> verdict -> suffix; payload key asserted | Create: suite_test.go | `MEEPT_E2E_SUITES=refusal-supervisor go test -tags e2e -count=1 -run 'S1|S2' ./e2e/suites/refusal-supervisor/` | suite absent | S1 S2 GREEN | Given table S1/S2; Then observables exact |
| T3 | S3 (one_hop): fallback double + preview-reset + hop assertions | Modify: suite_test.go | same, -run S3 | S3 absent | GREEN | Given one_hop config; Then fallback reply, hops +1, no mixed preview |
| T4 | S4 (fail-open) + S6 (flag-off golden, count==0) + S7 (posture negative) | Modify: suite_test.go | -run 'S4|S6|S7' | absent | GREEN | Given each; Then table observables exact |
| T5 | S5 (per-employee override): two judge doubles, spec override wins | Modify: suite_test.go | -run S5 | absent | GREEN | Given spec=a global=b; Then a receives the call |
| T6 | S8 (sanitize_retry, A1/D3): SanitizeModel double + fallback/same target doubles + decline variant | Modify: suite_test.go | -run S8 | absent | GREEN | Given table S8; Then sanitize + target dispatch, budget -1; decline => disclose + Warn |
| T7 | Non-vacuity revert proofs: revert the hook seam (S1) and the fail-open path (S4) one at a time => RED; re-apply => GREEN; record in notes | (procedure) | revert + suite run | n/a | proofs recorded | Given seam reverted; Then the scenario fails for the RIGHT reason |
| T8 | Full sweep GREEN + legacy parity: supervisor suite ~10m sweep + `go test -p 2 -tags e2e ./e2e/suites/refusal/...` untouched green | (procedure) | both commands | n/a | both GREEN | Given all; Then green + legacy byte-identical |

## Self-Verification Checklist

- [ ] `//go:build e2e` on every file; `-p 2` respected in sweeps
- [ ] Hermetic env: MEEPT_HOME scratch per suite run
- [ ] No real API keys; judge double is loopback-only
- [ ] Corpus fixtures verbatim from the research doc

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. full-sweep tail + legacy-suite tail; 3. revert-proof
   notes (what failed RED and why); 4. suite wall time.

## Review Checklist (For Review Agent)

- [ ] S6's judge-call count assertion is exact (==0)
- [ ] Revert proofs name the exact seam reverted
- [ ] No scenario asserts implementation internals (observable only)
- [ ] Manifest selector actually discovers the suite (run it via the
      selector env var, not by path only)

## Notes

- If a scenario cannot observe its expected event within the suite
  timeout, check the bus topic classification first (agent_progress
  relay) before extending timeouts.
- Sweep flakiness triage: `-count=1` single runs pass but sweep fails
  => port exhaustion; confirm `-p 2` and MEEPT_HOME isolation before
  retrying.
