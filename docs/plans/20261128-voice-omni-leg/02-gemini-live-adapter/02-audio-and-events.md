# Gemini Adapter: Audio In/Out, VAD→Events, Interruption — Implementation Leaf

> **For the implementing agent:** Make gate tests T3 pass; replace the
> SendAudio/Interrupt stubs with the real frozen-protocol paths. Do NOT
> weaken gate tests/fixtures. Do NOT commit. Write once, no read_file.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** realtime_input audio frames; output-audio → EventAudioChunk;
  server VAD activity/turn messages → EventTurnStart/EventTranscript/
  EventTurnEnd; interruption semantics → EventInterrupted + pending-output
  flush; NegotiatedOutputRate.
- **Dependencies:** 02/01 REVIEWED (same files)
- **Estimated Context:** 65K
- **Concurrency Group:** A-seq (second)

## Goal

The full-duplex feel the owner is buying (R5): hosted VAD events become
core events 1:1, output audio streams with rate self-description, and an
interruption stops audio delivery without closing the session.

## Context

- Frozen sections INLINED: input audio framing, output audio shape,
  `realtimeInputConfig`/VAD field tree, interruption semantics,
  transcription event shapes.
- [internal/voice/omni/omni.go] - Event contract: Audio is s16le at
  NegotiatedOutputRate; Role/Text/Final for transcripts.
- Child-side resampling (24k→16k) is branch 03's job via the Resampler
  seam — this adapter resamples NOTHING.

## Verified Anchors

- [docs/research/gemini-live-wire.md §Audio in, §Audio out, §VAD, §Interruption, §Transcription]
- [internal/voicechild/pipeline.go:1340] - emitPrompt/last-semantics consumer preview (why Final matters)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Behavioral completion of `SendAudio`, `Interrupt`,
`NegotiatedOutputRate`; event emission order
turn_start → transcript(user, final) → turn_end.

### What This Leaf Consumes

- [C-O1] Event kinds; [C-O6] 16k input passthrough, native output rate

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | SendAudio: wrap 640B s16le into frozen realtime_input audio part; tolerate any-multiple sizes (buffer to chunk rule from doc); write via the conn mutex | Modify: internal/voice/omni/gemini/gemini.go | `go test ./internal/voice/omni/gemini/ -run TestAudioEvents -count=1` | stub returns ErrNotImplemented | PASS | Given fake receives audio; Then frozen field names + b64/raw per doc |
| T2 | Read pump: out-audio messages → EventAudioChunk (Audio=s16le bytes); capture output rate from setup echo/doc ⇒ NegotiatedOutputRate | Modify: gemini.go | same | — | PASS | Given audio_out_stream scenario; Then ≥2 chunks, rate == frozen |
| T3 | VAD/turn messages → EventTurnStart, EventTranscript (Role user/assistant, Final per doc's final-vs-partial signal), EventTurnEnd | Modify: gemini.go | same, order assertion | — | PASS | Given vad_turn script; Then exact event order + Final on last user transcript |
| T4 | Interruption: doc's flush mechanism ⇒ stop emitting audio events, drop pending, emit EventInterrupted once per user turn (reuse pipeline.go:291 "one interrupt per barge-in" idiom); Interrupt() client-side variant per doc | Modify: gemini.go | `go test ... -run TestAudioEvents/interrupt` | — | PASS | Given interrupt_flush script mid-stream; Then EventInterrupted, zero further EventAudioChunk until next model turn |

## Self-Verification Checklist

- [ ] Gate T3 GREEN unmodified; registry/lifecycle tests still green
- [ ] No goroutine leaks after Close mid-stream (race + count)
- [ ] Event channel/backpressure: adapter never blocks the WS pump on a slow consumer (per-event send is bounded or drops with an observation log — pick per doc; note choice)
- [ ] Partial-transcript policy documented (emit Final=false or suppress — per frozen doc)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test output; 3. backpressure + partial-transcript
policy decisions; 4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] Interrupt idempotence per turn (no double EventInterrupted)
- [ ] Audio bytes arrive WITHOUT resampling (spot-check a chunk length vs doc)
- [ ] Event order tests match R5 (hosted VAD authoritative)

## Notes

- Assistant-side transcript events feed the echo roster in 03/03 — emit
  them with Role="assistant", Final=true at the doc's completion signal.
