# Dual-Adapter Parity + Router/Lifecycle/Retention Suite Tasks — Implementation Leaf

> **For the implementing agent:** Make the committed skeleton scenarios
> S6-S9 pass (06/00T carries them as of amendment A7). Do NOT delete,
> skip, weaken, or rewrite skeleton assertions — if one contradicts the
> frozen contracts or reality, STOP and report to the orchestrator.
> Do NOT commit.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Amendment scenarios added to `e2e/suites/voice-omni/` by
  A1-A6: S6 dual-adapter protocol parity (Gemini fake + DashScope qwen
  fake, identical C-O1 event sequence + identical frame outcomes), S7
  router (native/director/auto fail-open/ToolCall), S8 goAway-resume
  (fake clock), S9 retention-off (no .raw, transcripts complete).
- **Dependencies:** 06/00T VALIDATED; branches 01-04 + 05 committed
  (05/03 clone cases tolerated-SKIPPED if Q-O1 parked — root records)
- **Estimated Context:** 85K
- **Concurrency Group:** D

## Goal

Prove the amendment's architecture claims end-to-end, hermetically:
the core seam is vendor-neutral (S6), the router never stalls a call
(S7), a 15-minute wall doesn't drop the conversation (S8), and retention
config controls bytes without ever touching text (S9).

## Context

- Fakes: Gemini fake per branch 02 (promoted geminitest or copied
  scenarios — 00T's promotion note); DashScope fake per branch 05
  (fakedashscope scenarios `setup_ok, vad_turn, function_call, error_close`
  — reuse as 06/00T registered).
- [internal/voice/omni/omni.go] - the amended C-O1 event set — S6's
  assertion target: the SAME ordered event sequence from both vendors.
- [internal/voice/callstore.go:83-87] - TranscriptLine (source field, C-O9)
- [internal/config/schema.go:6659] - LocalConfig struct - record_audio
  field home (A6); cmd/meept/voice.go resolvedRecordDir precedence
- Router config: voice.omni_router / voice.omni_router_timeout_ms (04/02,
  A3); classifier lane stubbed by the suite's existing fake-LLM harness
  (hermetic: NEVER call a real classifier model).

## Verified Anchors

- [docs/plans/20261128-voice-omni-leg/master.md §C-O1/C-O7/C-O8/C-O9/C-O10] - the amended contracts
- [e2e/suites/voice-local/voice_local_test.go] - harness bring-up pattern

## Interface Contracts (From Parent)

### What This Leaf Exposes

Green suite `voice-omni` incl. S6-S9 + fake-parity evidence on both
fakes (tx/rx dumps on failure, repo rule).

### What This Leaf Consumes

- [C-O1..C-O10]; [master Integration Test Plan] amendment rows

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | S6 parity: run one scripted conversation (greeting, two user turns, barge-in) against fake Gemini and fake DashScope; assert identical ordered C-O1 event kinds + identical prompt/inject frames + identical transcript row shapes (only `omni_vendor` config differs) | Modify: e2e/suites/voice-omni/voice_omni_parity_test.go (new file, 00T skeleton) | `go test -p 2 -tags e2e ./e2e/suites/voice-omni/ -run TestOmniDualParity -count=1` | skeleton RED | PASS | Given both fakes; Then event-sequence diff empty |
| T2 | S7 router: chitchat⇒NATIVE (fake classifier NO verdict; loop-call counter zero; native assistant row source=omni-native), tool-needed⇒DIRECTOR (loop ran, inject frame), classifier timeout⇒fail-open NATIVE (advance fake clock past 400 ms), hosted ToolCall⇒vendor round-trip no loop | Test file | `-run TestOmniRouter` | skeleton RED | PASS | Given each verdict case; Then outcome rows + frame presence exactly per C-O7 |
| T3 | S8 goAway: fake sends goAway timeLeft=60s at fake-clock T; assert EventGoAway, resumption-handle reconnect accepted by fake, audio chunks continue with NO EventClosed and no dropped-turn (transcript rows complete across the seam) | Test file | `-run TestOmniGoAwayResume` | skeleton RED | PASS | Given resume supported; Then call survives T+60s transparently |
| T4 | S9 retention-off: hosted leg, voice.hosted.record_audio=false (default); assert ZERO .raw files under the recordings dir after a full call, transcript rows user+assistant present with source values; control case retention=true ⇒ files appear with same analysis format | Test file | `-run TestOmniRetentionOff` | skeleton RED | PASS | Given default config; Then no bytes on disk, text complete |
| T5 | Flake pass: `-count=2` twice + `-p 2` co-run with voice-local (port rule) | same | `go test -p 2 -tags e2e ./e2e/suites/voice-omni/... ./e2e/suites/voice-local/... -count=1` | — | both PASS | Given co-run; Then green |

## Self-Verification Checklist

- [ ] Zero skeleton assertion edits (git diff shows only body fills)
- [ ] Both fakes dump tx/rx parity logs (rule pre-loaded)
- [ ] No real GOOGLE_API_KEY / DASHSCOPE_API_KEY touched; fake-only, hermetic env
- [ ] S6 diff-based assert (event sequence equality), not two hand-written expectations that can drift

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. two green run outputs; 3. any contract-vs-reality
mismatch found (STOPPED cases listed); 4. 05/03 skip-status if parked.

## Review Checklist (For Review Agent)

- [ ] S6 genuinely mounts BOTH adapters via registry names only (grep: no vendor-specific branches in the scenario body)
- [ ] S7 fail-open case proves bounded latency (fake clock, not a sleep)
- [ ] S9 control-case parity: same scenario retention-on writes files (the ONLY diff is the flag)
- [ ] Suite green in master Phase-4 sweep without edits

## Notes

- If branch 05 is still gated (CONTRACT_FROZEN_QWEN pending) when 06
  dispatches, S6 runs Gemini-only with the DashScope case t.Skip
  ("waiting CONTRACT_FROZEN_QWEN") — root flips the skip at 05 completion;
  the skip must be recorded in the tracking table, never left silently.
