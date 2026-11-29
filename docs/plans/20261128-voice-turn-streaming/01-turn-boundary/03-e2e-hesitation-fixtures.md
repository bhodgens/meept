# Hesitation E2E Fixtures (Breath-Mid-Sentence vs True-Stop) - Implementation Leaf (01-turn-boundary)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests are committed; extend the hermetic e2e tier with
> the paired hesitation fixtures the plan requires (AGENTS.md: new feature
> tests live in the hermetic e2e tier; turn_confirm-class changes REQUIRE
> paired hesitation recordings). Implement ALL tasks with TDD.
> **Do NOT commit** — the orchestrator handles all git operations. Do NOT
> use read_file on existing source — search_files/cat. Write once, don't
> read back. Report files, verify output, deviations, discovered issues.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** e2e/suites/voice-local additions: paired fake-audio scenarios
  (breath-mid-sentence vs true-stop) driving the real child pipeline +
  fake STT frames end-to-end, asserting prompt counts and timing.
- **Dependencies:** 01-child-caller-hot-hold.md (behavior merged)
- **Estimated Context:** ~70K
- **Concurrency Group:** D

## Goal

Prove at the suite level: (a) a breath mid-sentence (fake PCM loud burst
between two finals emitted by the fake Rumble-style STT, playback live)
yields exactly ONE prompt with the MERGED full utterance and no early
fragment prompt; (b) a true stop (mic cold) yields the immediate single
prompt as today; (c) the INFO hold line appears in the captured logs with
fragment preview + age.

## Context

Suite precedent: e2e/suites/voice-local/ (voice_local_test.go,
voice_bargein_ev_test.go, voice_telemetry_phases_test.go — `//go:build
e2e`, hermetic, daemon+child in-process with fakes). Hermetic fake parity
rule (AGENTS.md): verify the fake child/STT carries lastMicLoudAt stamping
via the PCM feed path before blaming timeouts. `-p 2` on macOS.

## Verified Anchors

- e2e/suites/voice-local/voice_local_test.go — suite bootstrap, fake STT frame injection
- e2e/suites/voice-local/voice_bargein_ev_test.go — barge-in event assertions (latch + live playback setup)
- internal/voicechild/callerhot_gate_test.go — the unit-level hot/cold stimulus shapes to mirror as fixtures
- internal/voicechild/pipeline.go:1514 — behavior under test (read-only here)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test function names for the root Integration Test Plan:

```
e2e/suites/voice-local/voice_hesitation_test.go:
  TestHesitationMidSentenceSinglePrompt,
  TestTrueStopImmediateDispatchUnchanged,
  TestCallerHotHoldTelemetryLine,
  TestHoldOffByteIdenticalLegacy
```

### What This Leaf Consumes

- CT1 — barge-in-final dispatch branch, reason strings "barge-in-final" / held path
- CT3/CT4 — `caller_hot_ms` keys field + `voice.caller_hot_hold_ms` config (default 300)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Paired fixture: breath-mid-sentence (loud burst, final "Hey, I", more PCM, final "here now", quiet) | Test: Create e2e/suites/voice-local/voice_hesitation_test.go | `go test -tags e2e -p 2 ./e2e/suites/voice-local/ -run TestHesitationMidSentence -count=1` | FAIL before (fragment prompt at 2) | 1 merged prompt only | Given stream_reply irrelevant, caller_hot default; When sequence plays; Then captured prompts == ["Hey, I here now"] (timer dispatch), never a 2-word turn |
| T2 | True-stop fixture (mic cold before final) | Test: voice_hesitation_test.go | `-run TestTrueStop` | n/a (should pass today too — regression pin) | PASS | Given cold mic + live playback; Then immediate "barge-in-final" prompt, same count/order as pre-change golden |
| T3 | Telemetry + off-switch fixtures | Test: voice_hesitation_test.go | `-run 'TelemetryLine|HoldOff'` | RED until T1 passes | PASS | Given hold fired; Then child/daemon log has caller_hot_hold + fragment + age_ms. Given caller_hot_hold_ms=0; Then byte-identical legacy: immediate fragment dispatch (documents the escape hatch) |

## Self-Verification Checklist

- [ ] All four tests exist and pass; suite run green at -p 2
- [ ] Fixtures are synthetic PCM/frames (no real audio files needed; document the ms timeline in comments matching the 23:03:35.x evidence)
- [ ] No implementation files touched
- [ ] Fake parity checked (fake child advances lastMicLoudAt through the PCM path)
- [ ] No flakes: no real-time sleeps >200 ms; deterministic timers

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines (both run and re-run -count=3 for flake check)
3. **Deviations:** [none / list]
4. **Discovered issues:** [evidence-backed new problems]

## Review Checklist (For Review Agent)

- [ ] Timeline matches the measured evidence call (comment cites local-9b2b7e4bdcf29778)
- [ ] T1 would FAIL on pre-change code (verify via `git stash`-free reasoning: assert on held-window behavior that only the new branch provides)
- [ ] No gate/unit test edits; no artifacts

## Notes

- If the suite's fake transport doesn't yet surface prompt reasons, add a
  capture hook IN THE TEST FILE (local harness type), not in production code.
- Keep each test under ~150 lines; share a setup helper.
