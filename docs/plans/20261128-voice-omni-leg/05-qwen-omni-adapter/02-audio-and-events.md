# Qwen Adapter: Audio In/Out, VAD→Events, Interruption — Implementation Leaf

> **For the implementing agent:** Make gate tests T3/T4 pass; replace the
> SendAudio/Interrupt/AppendTurn stubs with the real frozen-protocol
> paths. Do NOT weaken gate tests/fixtures. Do NOT commit. Write once, no
> read_file.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** input_audio_buffer.append framing; output-audio deltas →
  audio-chunk events; server VAD speech_started/speech_stopped/committed
  → turn_start/turn_end (+ transcription events → transcript events);
  interruption semantics; AppendTurn (Q-O2 answer); the C-O7 vendor-native
  ToolCall round-trip; NegotiatedOutputRate.
- **Dependencies:** 05/01 REVIEWED (same files)
- **Estimated Context:** 65K
- **Concurrency Group:** A-seq (second)

## Goal

Full-duplex parity with the Gemini adapter THROUGH THE SAME C-O1 surface
(R6/A1): hosted VAD events become core events 1:1, output audio streams
with rate self-description, an interruption stops audio delivery without
closing the session, and a hosted function call round-trips so the
router's vendor-native route works on BOTH vendors.

## Context

- Frozen sections INLINED: input audio framing (format `pcm`, sample_rate
  default 16000 — Q confirmation), output delta shape + Q-O3 rate,
  turn_detection surface (`server_vad`; `semantic_vad` on 3.8 — Qwen
  docs: "supports `semantic_vad`, which filters out backchannel speech
  and background noise to reduce false turn detection"), interruption
  semantics, transcription events (Q-O4), function-call events (Q-O6).
- [internal/voice/omni/omni.go] - amended Event contract: audio is s16le
  at NegotiatedOutputRate; AppendTurn(role,text,interrupt bool),
  SetVADMode(...) map onto the frozen qwen shapes HERE, not in the child.
- Child-side resampling (native→16k) is branch 03's job via the Resampler
  seam — this adapter resamples NOTHING.
- C-O7 route pin: when the fake emits response.function_call_arguments.done
  the adapter emits ToolCall(id,name,args) ONCE (deltas accumulate, no
  per-delta events); the child-side caller returns the result via the
  adapter's tool-result method (frozen shape `conversation.item.create`
  + `response.create`); ToolCallCancelled ids arrive on response.done /
  cancel equivalents per doc.

## Verified Anchors

- [docs/research/qwen-omni-realtime-wire.md §Audio in, §Audio out, §VAD, §Interruption, §Transcription, §Function calling]
- [internal/voicechild/pipeline.go:1340] - emitPrompt/last-semantics consumer preview (why Final matters)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Behavioral completion of `SendAudio`, `Interrupt`, `AppendTurn`,
`SetVADMode`, `NegotiatedOutputRate`, tool-result return; event emission
order turn_start → transcript(user, final) → turn_end. SetVADMode maps
core modes to `turn_detection.type` values (server_vad / semantic_vad /
manual via turn_detection:null) per the frozen doc; unsupported mode ⇒
ErrUnsupported (graceful-degradation clause, A1).

### What This Leaf Consumes

- [C-O1] amended Event kinds; [C-O6] 16k input passthrough (frozen default); [C-O7] ToolCall route

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | SendAudio: wrap 640B s16le into frozen input_audio_buffer.append; buffer to chunk rule from doc; conn-mutex write | Modify: adapter file | `go test <pkg> -run TestQwenAudioEvents -count=1` | stub ErrNotImplemented | PASS | Given fake receives audio; Then frozen field names + b64/raw per doc |
| T2 | Read pump: out-audio deltas ⇒ audio-chunk events; capture output rate from session echo/doc ⇒ NegotiatedOutputRate (Q-O3) | Modify: adapter file | same | — | PASS | Given audio_out_stream scenario; Then ≥2 chunks, rate == frozen |
| T3 | VAD/turn events ⇒ turn_start/transcript(user/assistant, Final per Q-O4)/turn_end; interruption semantics per doc ⇒ interrupted event once + pending audio dropped | Modify: adapter file | same, order assertion | — | PASS | Given vad_turn + interrupt scripts; Then exact event order; interrupted once per barge-in |
| T4 | AppendTurn (Q-O2 frozen shape: conversation.item.create w/ role) + ToolCall round-trip (T4 gate): accumulate function_call_arguments.delta ⇒ ToolCall; tool-result send + response.create per doc | Modify: adapter file (or inject.go split if file grows past ~600 lines) | `go test <pkg> -run TestQwenInjectionTools -count=1` | — | PASS | Given AppendTurn("user","say hi to Sam",false); Then fake sees frozen item create; given function_call script; Then round-trip matches doc field-for-field |
| T5 | SetVADMode + INFO observation line `qwen omni mode=<v>` (no payload) | Modify: adapter file | same | — | PASS | Given mode semantic on a tier without it; Then ErrUnsupported, session keeps prior mode |

## Self-Verification Checklist

- [ ] Gate T3/T4 GREEN unmodified; lifecycle tests still green
- [ ] No goroutine leaks after Close mid-stream (race + count)
- [ ] Event channel/backpressure: adapter never blocks the WS pump on a slow consumer (policy noted, mirroring 02/02's choice)
- [ ] Partial-transcript policy documented (emit Final=false or suppress — per 00b doc)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test output; 3. backpressure + partial-transcript +
Q-O3 rate decisions; 4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] Interrupt idempotence per turn (no double interrupted)
- [ ] Audio bytes arrive WITHOUT resampling (spot-check a chunk length vs doc)
- [ ] ToolCall surface carries id+name+parsed args (the router needs exactly that)
- [ ] ZERO Gemini field names (A1 boundary proof — grep)

## Notes

- Assistant-side transcript events feed the echo roster in 03/03 — emit
  them with Role="assistant", Final=true at the doc's completion signal
  (C-O9 source for this vendor).
