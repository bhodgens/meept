# Hermetic E2E Suites for the Omni Leg — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (00T gate plan, 01 hermetic suite, 02 dual-adapter
  parity + amendment scenarios — 02 added by amendments A1-A7)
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
falls back to cascade. AMENDMENT scenarios (A1-A7, 2026-11-28): S6
DUAL-ADAPTER PARITY — the SAME scripted conversation runs against BOTH
fakes (fake Gemini Live + fake DashScope Qwen) through the identical C-O1
event sequence and produces the same frame/transcript outcomes (protocol-
agnosticism proof; qwen fake from branch 05); S7 ROUTER — auto mode:
chitchat turn ⇒ NATIVE (zero loop calls, native audio kept, bookkeeping
rows), tool-needed turn ⇒ DIRECTOR (loop ran, inject came back),
classifier-timeout turn ⇒ fail-open NATIVE, hosted ToolCall ⇒ vendor
round-trip without a loop; S8 GOAWAY-RESUME — fake clock advances past
goAway ⇒ adapter resumes with the handle, child sees no event gap (02/04);
S9 RETENTION-OFF — hosted leg with voice.hosted.record_audio=false ⇒ NO
.raw files on disk while transcripts stay complete with source values
(C-O9/C-O10).

## Interface Contracts

Consumes every contract: C-O1..C-O6 as black-box behavior over the real
child binary + daemon harness.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | branches 01-04 + 05 COMPLETE | 50K | D |
| 01 | 01-hermetic-suite.md | leaf | 00T VALIDATED | 90K | D |
| 02 | 02-dual-adapter-parity-suite.md | leaf (A1/A3/A4/A6) | 00T VALIDATED + 05 committed (skip-rule if gated) | 85K | D (file-disjoint new test file from 01) |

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
| R6 | (A1) dual-adapter protocol parity | 06/01 S6 | same scenario, both fakes, identical outcomes |
| R8 | (A3) router outcomes + fail-open | 06/01 S7 | loop-call counts, inject presence, timeout case |
| C-O8 | (A4) goAway resume continuity | 06/01 S8 | fake clock + no event gap |
| R11 | (A6) transcripts always / retention config | 06/01 S9 | no .raw + complete source rows |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | REVIEWED | 2 | @ 8f7555245 (RPC source @ 67be7cace) |
| 01-hermetic-suite | REVIEWED | 2 | PARTIAL @ 8f9176871 (S1-S3+S5; S4 latency-log shape + post-merge fixes @ 624d9d372, per master.md); reopened by 2026-12-11 omni audit (H26 dead omni_director_pending gate layer, M27 coverage holes, L28 vacuity) |
| 02-dual-adapter-parity-suite | REVIEWED | 2 | PARTIAL @ da98a87c2 (S7+S8; tool_response lane end-to-end); MERGED @ b6490fded; S4/S6 GREEN post-merge; reopened by 2026-12-11 omni audit (H26/M27) |

## Integration Test Plan

This branch IS the integration test: commands in master §Integration
Test Plan; success = all voice-omni scenarios pass hermetically and the
pre-existing voice suites stay green in the same sweep.

## Test Gate

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1-F11 | (all) acceptance roll-up | master matrix | branch gates (already VALIDATED) | S1-S5 in 06/01 | PARTIAL GREEN (S1-S3+S5 @ 8f9176871; S4 GREEN post-merge @ 624d9d372; suite voice-omni on merged main) |
| F12-F17 | amendment acceptance (A1-A7) | master matrix | branch gates 05/04/02/03 | S6-S9 in 06/02 | PARTIAL GREEN (S6+S7+S8; S6 parity fixed @ 624d9d372; `MEEPT_E2E_SUITES=voice-omni go test -tags e2e -count=1 ./e2e/suites/voice-omni/` GREEN ~112s) |

## Frozen Documents

Leaves freeze at dispatch.

## Open Questions

- Fake promotion (geminitest package vs in-suite copy) — 06/00T T1 records the choice.

## Notes

- If a scenario fails, FIRST prove the fake matches the research doc
  (capture fake tx/rx to t.Log), THEN suspect the leg — the repo's
  hermetic-double-parity rule; a mis-ported fake wasted waves before.
