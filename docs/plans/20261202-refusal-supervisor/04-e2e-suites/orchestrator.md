# E2E Suites — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 2 leaves (00T, 01)
- **Scope:** The hermetic `e2e/suites/refusal-supervisor` suite: full
  feature scenarios against fake judge doubles + the legacy-parity
  proof. Issue #214 Phase 1-3 acceptance.

## Goal

One suite proves every root Test Gate row end-to-end: soft-decline
detection, taxonomy actions, per-employee override, UI event payload,
flag-off inertness, fail-open, posture. Plus the legacy refusal suite
staying green untouched.

## Architecture

Hermetic e2e tier (`//go:build e2e`, `-p 2` on macOS): a fake judge
double server (no sockets in unit tests; here a real loopback fake per
the voice-omni fake-server pattern) + a scratch daemon rig per the
existing refusal suite harness (e2e/suites/refusal/helpers_test.go).
Fixtures: the research doc's corpus rows verbatim.

## Interface Contracts

Consumes: C-RS1..C-RS5 all. Exposes: the suite manifest registration
(the manifest row the repo's e2e registry requires) + the
`MEEPT_E2E_SUITES=refusal-supervisor` selector.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | 01/03, 02/02 REVIEWED | 50K | D |
| 01 | 01-suite.md | leaf | 00T VALIDATED + branches 01-03 COMPLETE | 80K | D |

## Dispatch Protocol

### Phase 0: Test Gate

00T authors the scenario TABLE + manifest row (RED: suite dir absent).
Validate; commit; TESTS_VALIDATED.

### Phase 1: Implementation

01 after branches 01-03 COMPLETE (suite exercises the real seams).
Gate exceptions: the bounded e2e sweep (~10m) declared in budgets.

### Phase 2: Review and Commit Each Child

`MEEPT_E2E_SUITES=refusal-supervisor go test -tags e2e -count=1
./e2e/suites/refusal-supervisor/` GREEN + legacy
`go test -p 2 -tags e2e ./e2e/suites/refusal/...` GREEN untouched.

### Phase 3: Integration Review

Root Phase-4 integration commands all green; non-vacuity: each fix-or
scenario shows RED when the feature seam is reverted (revert proof
like the voice-omni S4/S6 pattern). Report COMPLETE.

## Review Checklist

- [ ] Scenario table covers every root Test Gate row F2-F8
- [ ] Fake judge parity: scenarios run against the fake, not a live model
- [ ] Flag-off scenario asserts ZERO judge calls + byte-identical reply
- [ ] Legacy refusal suite untouched green
- [ ] No real API keys; hermetic env (MEEPT_HOME scratch)
- [ ] Non-vacuity revert proofs recorded for at least the soft-decline
      and fail-open scenarios

## Coding Conventions

Master conventions; plus: e2e files carry `//go:build e2e` + `_test.go`
naming (root AGENTS.md fixtures rule); helpers extend
e2e/suites/refusal/helpers_test.go patterns rather than duplicating.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1 | soft-decline detected end-to-end | 01 S1 | suite S1 |
| R2/R3 | taxonomy + actions end-to-end | 01 S2-S3 | suite S2/S3 |
| R4 | per-employee override end-to-end | 01 S5 | suite S5 |
| R7 | flag-off inertness | 01 S6 | suite S6 |
| R8 | fail-open end-to-end | 01 S4 | suite S4 |
| R6 | posture negative | 01 S7 | suite S7 |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | COMPLETE | 1 | manifest @ 7a9cb520a; reconciled post-merge | |
| 01-suite | COMPLETE | 1 | suite @ fea0e5b2b (1.3s in-process; declared exception unspent); reconciled post-merge |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 15m | 50 | full | none |
| 01 | 30m | 120 | full | `MEEPT_E2E_SUITES=refusal-supervisor go test -tags e2e -p 2` (~10m bounded sweep) |

Dispatch policy: per master.

## Integration Test Plan

Root master Integration Test Plan commands are the acceptance set; the
suite adds the manifest row so repo-level suite runners discover it.

S9 (live-daemon flag-on) is required before branch 05 closes;
in-process S1-S8 do not exercise the wiring.

## Test Gate

Test leaf: 00T-gate-tests.md — dispatched in Phase 0 (scenario table
freeze; impl leaf 01 makes it GREEN).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | scenario table + manifest registration | 00T T1 | 00T (table lint) | 01 suite | PENDING |
| F2 | S1-S7 scenarios GREEN | 01 T1-T7 | n/a (suite leaf) | 01 suite | PENDING |

Delta log: (empty — entries added at branch review).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda.

## Open Questions

None (scenario set frozen from the root Test Gate matrix).

## Notes

- Suite scenarios (S1-S7) are enumerated in 00T; 01 implements them
  exactly — scenario drift = delta protocol at review.
