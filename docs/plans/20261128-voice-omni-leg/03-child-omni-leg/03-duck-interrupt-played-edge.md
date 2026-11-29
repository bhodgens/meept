# Child Leg: Duck / Interrupt / Played-Edge + RMS Fallback Demotion — Implementation Leaf

> **For the implementing agent:** Make gate T4/T5/T6(+hybrid) pass. Do NOT
> weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Hosted interruption → existing clear/interrupt + played-edge
  accounting; local RMS barge gate demoted to fallback/latency guard on
  the omni leg (never double-fires); echo roster fed from hosted
  assistant finals; (hybrid C-O5) local-TTS verbatim splice into the
  omni output lane with hosted duck.
- **Dependencies:** 03/02 REVIEWED
- **Estimated Context:** 85K (largest leaf — if it strains, SPLIT the
  hybrid-splice task T4 into a follow-up leaf via delta protocol; the
  orchestrator authorizes, records in tracking notes)
- **Concurrency Group:** A-seq (third)

## Goal

Full-duplex feel WITHOUT losing the safety machinery: the daemon's clear
lane, played edges (phantom-edge guard pipeline.go:470), echo roster, and
the CLI's drainLiveSpeaker clear event all keep working when the audio
out is hosted instead of TTS.

## Context

- [internal/voicechild/pipeline.go:291-335] - interrupted latch + pendingInterrupt (RMS trip)
- [internal/voicechild/pipeline.go:1319-1326] - bargeInRms/4 floor logic (the demotion target)
- [internal/voiceframe/frame.go:82,85,92-105] - EventInterrupt/EventClear/EventPlayed
- [internal/voice/echo_roster.go:164] - RecordSpoken (daemon side, verified
  2026-11-28; child reports spoken text via the C-O3 `said` frame
  (EventSaid, added by amendment A8 — an additive child→daemon frame
  kind; the pre-A8 wording "existing said/transcript frame path" was
  wrong: NO existing frame carries spoken text child→daemon. A3/R9:
  this feed is the said-equivalent marker for router-NATIVE turns, where
  NO daemon say frame follows)
- [internal/voicechild/providers/pcmstream.go] + tts_qwen3_test.go - hybrid splice parts

## Verified Anchors

- [internal/voicechild/pipeline.go:470] - "last:true stream emits a phantom played edge" guard
- [internal/voicechild/pipeline.go:2177] - end-of-turn audio marker (C1 played edge)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- omni leg interrupt → same outward frame sequence as an RMS barge-in today
- spoken-text reporting for hosted assistant finals (echo feed)
- (hybrid) `playVerbatimPCM(pcm16k []byte, done func())`-style splice used by 04/05

### What This Leaf Consumes

- [C-O5] mute/duck surface if hybrid; [C-O6] resampler seam for 24k→16k

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | EventInterrupted ⇒ emit the existing clear/interrupt outward frames + played-edge bookkeeping (no phantom 'played' for cut audio — gate on the :470 guard behavior); flush/resample-stop cleanly | Modify: internal/voicechild/omni_leg.go (+ pipeline.go hook ≤5 lines) | `go test ./internal/voicechild/ -run TestOmniInterrupt -count=1` | wiring absent | PASS | Given interrupt mid-output; Then one interrupt frame, played edge consistent |
| T2 | RMS gate demotion: on omni leg, bargeInRms trip → fallback-only mode (e.g. arms ONLY if no hosted interrupt within N ms — per doc latency band) or fully suppressed per Q answer; pin ONE-interrupt-per-barge-in across both sources | Modify: pipeline.go:1319 region + omni_leg.go | same gate + existing barge tests green | double-fire possible | PASS | Given hosted interrupt then mic loud; Then exactly one outward interrupt |
| T3 | Echo feed: hosted assistant FINAL transcript → C-O3 `said` frame (EventSaid, A8: `{"event":"said","text":...,"final":true}`) → daemon RecordSpoken + AudioActive/silence seam see it (gate T5; amendment A3/R9 makes this the said-equivalent marker for NATIVE turns — no daemon say exists to record, the hosted transcript segment IS the spoken line). Final:false mid-segment updates permitted; bookkeeping consumes final:true only | Modify: omni_leg.go (+ frame.go const) | `go test ./internal/voicechild/ -run TestOmniEchoFeed -count=1` | feed absent | PASS | Given assistant final; Then said frame on text socket; Then roster gains the line |
| T4 | (IF HYBRID C-O5) verbatim splice: qwen3-TTS render via existing provider + pcmstream, resampled/queued into the omni output lane while adapter muted; resume unmuting after last chunk; played edge honest | Modify: omni_leg.go (+ tts hook) | `go test ./internal/voicechild/ -run TestOmniInject -count=1` | splice absent | PASS | Given verbatim inject; Then daemon hears exactly the local TTS of the text, hosted audio ducked mid-slice |

## Self-Verification Checklist

- [ ] Existing barge-in/rms tests UNMODIFIED green (T2 didn't change cascade behavior)
- [ ] One-interrupt-per-barge-in table case proven (T2)
- [ ] AudioActive seam still flips on omni output (silence timer correctness — daemon side asserts in 06)
- [ ] (hybrid) no double-voice: hosted audio truly muted while splice plays (fake scenario asserts order duck→splice→unmute)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. outputs; 3. demotion rule as implemented + doc basis;
4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] played-edge accounting diff-reviewed against the :2177/:470 invariants
- [ ] echo feed uses the C-O3 `said` frame (EventSaid, A8) — additive
      child→daemon kind on the EXISTING C1 text socket (the `inject`
      precedent: old daemon ignores it, cascade child never sends it);
      no new transport invented
- [ ] Cascade RMS behavior untouched (bargeInRms==0 phone legs unchanged)

## Notes

- Interrupt-latency log line (`omni interrupt latency_ms=`) belongs to
  T1's flush point (O2 telemetry).
