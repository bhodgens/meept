# Hermetic E2E Suites for the Omni Leg — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 2 leaves (00T gate plan, 01 hermetic suite)
- **Scope:** `e2e/suites/voice-omni/` — a full-call hermetic e2e suite
  driving daemon + child against a fake Gemini Live WS server double,
  proving dispatch→loop→injection→transcripts→events→barge-in end to end.

## Goal

The tree's acceptance proof (owner shape 06 + repo rule: all new feature
tests in the hermetic e2e tier). `//go:build e2e`; full sweeps run
`-p 2` on macOS; fake parity verified BEFORE blaming any timeout.

## Architecture

Suite mirrors e2e/suites/voice-local conventions (harness package,
shimPath/piper-model writers, local call open path). The fake Live server
runs in-suite on a unix/TCP listener; keys config points
omni_base_url at it. Scenarios: happy call, paraphrase injection,
verbatim injection (per C-O5), fake-VAD barge-in, posture-denied call
falls back to cascade.

## Interface Contracts

Consumes every contract: C-O1..C-O6 as black-box behavior over the real
child binary + daemon harness.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | branches 01-04 COMPLETE | 50K | D |
| 01 | 01-hermetic-suite.md | leaf | 00T VALIDATED | 90K | D |

## Dispatch Protocol

### Phase 0: Test Gate

00T authors the SCENARIO MANIFEST + failing skeleton tests (structure,
assertions, fake-promotion glue). Validate against the matrix; commit;
TESTS_VALIDATED. Then 01 fills the bodies (01 may run as "make the
committed skeletons pass" — the repo's e2e gate-test convention).

### Phase 1-2: Dispatch, review in-session, commit per leaf.

### Phase 3: Integration Review

`go test -p 2 -tags e2e ./e2e/suites/voice-omni/...` green twice
consecutively (flake check); cascade suites regression green; report
COMPLETE to root.

## Review Checklist

- [ ] Every suite run hermetic: no real Google calls, temp MEEPT_HOME,
      no shared ports (harness allocates)
- [ ] Fake parity re-checked vs docs/research/gemini-live-wire.md at review (repo rule)
- [ ] Assertions on surfaces the owner listed: transcript rows both roles,
      event ring kinds, child.log omni INFO lines, .raw recording exists
- [ ] `-p 2` discipline; no unguarded t.Parallel across socket holders

## Coding Conventions

Master conventions; plus: suite build tag `e2e`; helper file names follow
voice-local (`*_test.go`, package per suite convention).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1-R5 | full feature acceptance | 06/01 scenarios S1-S5 | suite green x2 |
| O2 | telemetry surfaces carry the leg | 06/01 S4/S5 asserts | event/log/recording checks |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-hermetic-suite | PENDING | 0 | |

## Integration Test Plan

This branch IS the integration test: commands in master §Integration
Test Plan; success = all voice-omni scenarios pass hermetically and the
pre-existing voice suites stay green in the same sweep.

## Test Gate

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1-F11 | (all) acceptance roll-up | master matrix | branch gates (already VALIDATED) | S1-S5 in 06/01 | PENDING |

## Frozen Documents

Leaves freeze at dispatch.

## Open Questions

- Fake promotion (geminitest package vs in-suite copy) — 06/00T T1 records the choice.

## Notes

- If a scenario fails, FIRST prove the fake matches the research doc
  (capture fake tx/rx to t.Log), THEN suspect the leg — the repo's
  hermetic-double-parity rule; a mis-ported fake wasted waves before.
