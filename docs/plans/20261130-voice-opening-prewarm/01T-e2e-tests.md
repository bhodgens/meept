# E2E Test Gate - Implementation Leaf

> **For the implementing agent:** You are the e2e test implementer for this
> leaf. Write tests ONLY. No implementation. Every test must fail RED for a
> missing-implementation reason. Do NOT commit - the orchestrator handles all
> git operations after review. Do NOT modify non-test files except
> `e2e/manifest.json` rows for the new suite.

## Meta

- **Parent:** ../master.md (Contracts CP1-CP8, Test Gate matrix F1-F12)
- **Scope:** the hermetic e2e suite for opening prewarm, opening branch, and
  inbound hold
- **Dependencies:** none (dispatched with 00T)
- **Estimated Context:** ~55K
- **Concurrency Group:** A

## Goal

Pin the cross-boundary behaviour: config -> compose -> render -> store ->
talk loop -> audio, and the inbound hold interaction with the carrier answer.
Unit tests cannot see these seams. Repo rule: all new feature tests go in
the hermetic e2e tier.

## Context

- Existing suite to extend: `e2e/suites/voice_clips/` (its
  `testdata/clipchild/main.go` is a fake child that mirrors clip frames).
  Read it for the harness shape.
- New suite: `e2e/suites/voice_opening/`, registered in `e2e/manifest.json`
  with one row per test, title prefixed `[voice-opening]`.
- e2e rules: files carry `_test.go` plus `//go:build e2e`; the fake LLM
  chatter lives in `e2e/harness/fakellm.go`; no network, no real TTS.

## Verified Anchors

- `e2e/suites/voice_clips/voice_clips_test.go` - mirrored-line assertions on
  the real text socket.
- `e2e/suites/voice_clips/testdata/clipchild/main.go` - fake child that
  answers `clip_render` and reports `clip_ready`.
- `e2e/manifest.json:5829,5881` - existing clip rows to mirror in shape.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Committed e2e suite files plus manifest rows. They are the acceptance
surface for leaves 03, 05, 06, 07, 08.

### What This Leaf Consumes

CP1-CP8 verbatim. The reserved call-id prefix is `prewarm:`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | F1/F2: sweeper over a seeded store (persistent, keyed, ephemeral, protected). Assert survival and deletion sets. | Create: e2e/suites/voice_opening/sweep_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningSweep` | sweeper missing | GREEN |
| T2 | F4: absent config legacy. A config with no opening/inbound blocks produces a keys line byte-identical to the pre-tree golden and a first turn identical to the legacy path. | Create: e2e/suites/voice_opening/absent_legacy_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningAbsentLegacy` | keys/talk-loop delta | GREEN |
| T3 | F6/F7: opening branch. With `voice.opening.lines` set and a stored clip, the first final produces one `say` carrying `clip_id`, no turn, and correct transcript rows; with an unexpected answer class the live turn runs and no clip-bearing say appears. | Create: e2e/suites/voice_opening/branch_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningBranch` | branch missing | GREEN |
| T4 | F9: compose path. Fake LLM returns three lines; the daemon renders all three; the store holds three clips under the CP1 class; a second compile-free call hits the store with zero synth. | Create: e2e/suites/voice_opening/compose_render_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningComposeRender` | compose/dispatch missing | GREEN |
| T5 | F10: prewarm render before a call. Render with `prewarm:<employee>` before any call exists; assert `clip_ready`, a store entry, and that the later call's first say is a store hit (fake child reports zero Speak). | Create: e2e/suites/voice_opening/prewarm_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningPrewarm` | prewarm lane missing | GREEN |
| T6 | F11: gate ordering. A dial denied by the allowlist produces zero `clip_render` frames on any text socket. | Create: e2e/suites/voice_opening/gate_order_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningGateOrder` | dispatch missing | GREEN |
| T7 | F12: inbound hold. With `answer_hold_ms` positive, the fake carrier records the answer timestamp after the hold and before the budget expiry; with a tier-2 miss the call still answers on time and tier 1 plays. | Create: e2e/suites/voice_opening/inbound_hold_test.go | `go test -tags e2e ./e2e/suites/voice_opening/ -run TestOpeningInboundHold` | hold missing | GREEN |
| T8 | Register every new test in `e2e/manifest.json` with a `[voice-opening]` title and the suite name. | Modify: e2e/manifest.json | `go run ./e2e/harness -list` (or the repo's manifest check) | rows absent | rows present, suite listed |

## Self-Verification Checklist

- [ ] Every test RED for a missing-implementation reason, named per test
- [ ] All files carry `//go:build e2e`
- [ ] No real network, no real TTS, no real `$MEEPT_HOME` write (temp dirs only)
- [ ] Manifest rows present and consistent with the suite directories
- [ ] No skipped tests, no sleeps longer than the contract budget they assert
- [ ] `go vet -tags e2e ./e2e/suites/voice_opening/` reports only expected
  missing-symbol errors

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files created/modified:** list, with the F-row each covers
2. **RED evidence:** per-test output (last 10 lines each)
3. **Manifest rows added:** count and suite name
4. **Contract ambiguities:** none / list

## Review Checklist (For Review Agent)

- [ ] Each test asserts a contract, not an internal detail
- [ ] Timing assertions measure the contract (hold bound, zero synth), never a wall-clock guess
- [ ] The absent-config test compares against a real golden, not a re-derived value
- [ ] Manifest rows match the harness schema exactly
- [ ] No test depends on ordering between goroutines without an explicit edge

Output: APPROVED or specific gaps with file + line references.

## Notes

- The "zero synth" assertion is the whole point of R8. Make it a counter on
  the fake TTS provider, not an inference from timing.
- The inbound hold test must use a fake carrier controller, not telnyx.
