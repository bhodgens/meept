# 00T — voice-omni E2E Scenario Manifest + Skeleton Gate (test gate)

> **For the implementing agent:** Write the suite skeleton: manifest,
> scenario test funcs with pinned assertions, fake-promotion glue. Tests
> must FAIL RED (missing leg behavior), never error-on-setup.
> **Do NOT commit** — no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** e2e/suites/voice-omni skeleton proving the five acceptance
  scenarios' SHAPE before 01 fills them.
- **Dependencies:** branches 01-04 COMPLETE
- **Estimated Context:** 50K
- **Concurrency Group:** D

## Goal

Lock acceptance criteria in code: S1 happy call, S2 paraphrase,
S3 verbatim (per C-O5), S4 barge-in, S5 posture-denied fallback.

## Context

- [e2e/suites/voice-local/voice_local_test.go] - harness bring-up, shimPath, temp home
- [e2e/suites/voice-local/voice_events_test.go] - operator event ring asserts
- [e2e/harness/] - daemon harness (reuse; no new harness code without root sign-off)

## Verified Anchors

- [e2e/suites/voice-bargein_ev path: e2e/suites/voice-local/voice_bargein_ev_test.go] - clear-event client dial pattern for S4
- [scripts/voice-omni-analyze.py] - recording inputs the S1 assertion must produce

## Interface Contracts (From Parent)

### What This Leaf Exposes

`suite.json`/manifest entry for `voice-omni` (repo suite convention —
check how voice-local registers), scenario test names, shared fake server
helper (promote geminitest if branch 02 prepared it).

### What This Leaf Consumes

- [C-O1..C-O6] as black-box; [master Integration Test Plan] commands

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Suite scaffold + build tag + manifest registration | Create: e2e/suites/voice-omni/voice_omni_test.go (package per convention), suite manifest entry | `go vet -tags e2e ./e2e/suites/voice-omni/` | n/a | compiles | Given e2e tag; Then suite listed where voice-local is |
| T2 | S1 skeleton: open local call w/ omni keys → script fake: vad turn w/ "hello" → assert prompt dispatched (binding ran; fake got inject), transcript rows user+assistant, .raw recording non-empty — A8 SCOPING: the S1 harness config sets `voice.hosted.record_audio: true` (C-O10 hosted default is false; default-off is S9 TestOmniRetentionOff's assertion) | Test file | `go test -p 2 -tags e2e ./e2e/suites/voice-omni/ -run TestOmniCall -count=1` | leg behavior RED | PASS after 01 | Given fake scenario; When call; Then rows+recording |
| T3 | S2/S3 skeletons: mode assertion per C-O3 frame + fake-side receipt (paraphrase=text turn; verbatim=chosen mechanism evidence) | same | `-run TestOmniInject` | RED | PASS after 01 | Given config mode; Then fake sees exactly that mechanism |
| T4 | S4 skeleton: scripted VAD interruption mid-output → clear event to a dialed event client + interrupt-latency log line present in child.log | same | `-run TestOmniBargeIn` | RED | PASS after 01 | Given interrupt script; Then clear + latency line |
| T5 | S5 skeleton: sensitive-flagged turn + non-cleared omni posture ⇒ call runs CASCADE (fake Live never dialed) — daemon+child full stack | same | `-run TestOmniPostureFallback` | RED | PASS after 01 | Given posture denial; Then deepgram/piper fakes dialed, fake Live idle |

## Self-Verification Checklist

- [ ] Skeletons fail with leg-behavior assertion messages (not panics/setup errors)
- [ ] Nothing waits on real network; fake bound to 127.0.0.1 ephemeral port
- [ ] Suite registers in the same manifest file voice-local uses (verify by grep, not memory)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED output tails; 3. manifest location.

## Review Checklist (For Review Agent)

- [ ] All 5 scenarios map to master's Integration Test Plan bullets
- [ ] S5 uses the SAME posture doubles as 01/02 (no third posture notion)

## Notes

- Timing budgets generous (local leg already has slow-start margins);
  tighten only with flake data in 01.
- Amendment A7 (2026-11-28, pre-dispatch so no freeze broken): skeleton
  manifest gains S6 dual-adapter parity, S7 router (native/director/
  auto fail-open/ToolCall), S8 goAway-resume (fake clock), S9
  retention-off (no .raw, transcripts complete) — scenario test names
  TestOmniDualParity / TestOmniRouter / TestOmniGoAwayResume /
  TestOmniRetentionOff, bodies filled by 06/02.
