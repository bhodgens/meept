# LLM→TTS Sentence Streaming - Branch Orchestrator

> **For the executing agent:** You are the branch orchestrator. Dispatch
> 00T first (Phase 0), validate in-session, then the impl chain, review
> in-session, commit. Do NOT implement code yourself. Root: ../master.md
> (contracts CT4–CT8, conventions, serialization rules).

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 5 leaves (00T gate, 01 delta sink, 02 talkloop dispatch, 03 cancel/guard, 04 e2e suite)
- **Scope:** Speak each completed sentence of the LLM reply as it streams,
  instead of waiting for the full completion + full synth; config
  `voice.stream_reply`, DEFAULT ON; off = today, byte-identical.

## Goal

Evidence call local-9b2b7e4bdcf29778: text done at 23:03:36.644 (804 ms
generation) but reply audio began ~23:03:41 — the voice lane blocks on the
COMPLETE reply, then qwen3-TTS (serializing on socrates:8001, measured ttfb
0.4 s idle) synthesizes it. The streaming seam already exists for the chat
GUI: llm.Client.ChatWithDeltaCallback (internal/llm/client.go:2992) consumed
by agent.loop chatWithFailoverRaw (~7684; wrappedOnDelta ~7920-7945) driving
publishStreamDelta (loop.go:10504) to the bus WS. The voice lane does NOT
subscribe: loopTurnRunner.Run (internal/daemon/voice_employee.go:703) calls
the manager RunOnce and waits. Close that gap on the voice path only.

## Architecture

Three layers, one seam each:

1. **Agent layer (01):** per-loop voice delta sink — `SetVoiceDeltaSink`
   (CT6) invoked inside the existing streamOnDelta closure (loop.go
   ~6245-6251), assistant TEXT deltas only, exactly what publishStreamDelta
   receives. loopTurnRunner.Run installs a fresh sink on the per-session
   loop clone before RunOnce (same lifecycle pattern as the reasoning-
   capture sink, voice_employee.go ~885) and bridges it into the turn ctx
   via CT5's WithStreamSink so the talk loop can pull it without knowing
   the agent package (import pin: internal/voice never imports
   internal/agent).
2. **Voice layer (02):** when `stream_reply` is on AND the supervisor-off
   branch (CT7 P1 matrix) is taken, the talk loop, instead of blocking on
   Turns.Run then emitting, consumes StreamSink.NextSentence(ctx) while the
   turn runs: each completed sentence (split at sentence terminator over
   the accumulated text; SplitSentences semantics, supervisor.go:457) is
   dispatched as a say frame (last=false) via sayClip; when Run returns,
   the REMAINDER (whatever streamed deltas did not complete as a sentence)
   goes through the existing ConnectSentences tail logic so no text is ever
   dropped — final say keeps last=true.
3. **Cancel/guard (03):** CT7 P2/P3 — per-sentence guard pre-check via a
   daemon-installed callback (SpokenReplyViolation shape); violation stops
   streaming and hands the remainder to the completion-then-guard path;
   turnCtx cancel drains emission (existing clear/gen machinery mutes).
4. **E2E (04):** hermetic fake that streams deltas sentence-by-sentence
   into e2e/suites/voice-local, telemetry assertions (CT8 stream_seq /
   llm_ms on say frames; child cadence line echoes them).

## Interface Contracts

Full definitions live once in ../master.md. This branch implements CT5,
CT6, CT7 (posture P1–P4), CT8, and CT4's `StreamReply` half.

### Consumed

- CT4 config — `VoiceConfig.StreamReply *bool` json/toml `stream_reply`; DefaultConfig resolves ON (nil = true; explicit false = legacy path)
- CT5 TurnRunner seam — StreamSink type + WithStreamSink/StreamSinkFrom (new internal/voice/stream.go)
- CT6 delta emit — `func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string))` at loop.go streamOnDelta site
- CT7 say dispatch — sayScripted :817 / sayClip :837 / SplitSentences supervisor.go:457 / verdicts on p.checks / ConnectSentences block ~1690-1760
- CT8 Frame — `StreamSeq int json:"stream_seq,omitempty"` + `LLMMs int64 json:"llm_ms,omitempty"` on say frames

### Exposed by this branch

```go
// internal/voice/stream.go (created by 01, consumed by 02/03/04):
type StreamSink struct{ ... }
func NewStreamSink() *StreamSink
func (s *StreamSink) OnDelta(text string)
func (s *StreamSink) NextSentence(ctx context.Context) (string, bool) // ok=false when closed w/ no complete sentence left
func (s *StreamSink) Remainder() string // complete-sentence-prefixed accumulated text not yet returned
func (s *StreamSink) Close()
func WithStreamSink(ctx context.Context, s *StreamSink) context.Context
func StreamSinkFrom(ctx context.Context) *StreamSink // nil when streaming off
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (tests) | none | ~70K | A |
| 01 | 01-turn-runner-delta-sink.md | leaf | 00T | ~85K | B |
| 02 | 02-talkloop-stream-dispatch.md | leaf | 01 | ~95K | C |
| 03 | 03-cancel-guard-interplay.md | leaf | 02 | ~80K | C' (after 02 — talkloop.go shared) |
| 04 | 04-e2e-stream-suite.md | leaf | 02 | ~75K | D (after 02; NOT concurrent with 01-turn-boundary/01 — pipeline.go serialization, root override) |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-gate-tests.md: tests only (voice package StreamSink shape
tests, talkloop stream/off matrix tests, agent-sink seam test via fake
loop), RED for missing implementation, do NOT commit. Validate in-session
against the Test Gate matrix; run `go test ./internal/voice/ -run Stream
-count=1` (expect compile-RED on missing symbols — commit gate with
--no-verify + justification if hooks trip); deltas lesser→greater; commit
`test(voice): sentence-streaming gate tests (F5-F10)`; TESTS_VALIDATED.

### Phase 1: Sink seam (01)

Dispatch 01 with gate paths + CT5/CT6 inlined. Acceptance: 00T sink tests
GREEN; off-path installs no sink (StreamSinkFrom nil) → talk loop cannot
stream even if 02 merged early.

### Phase 2: Dispatch (02), then interplay (03)

Serial (talkloop.go shared). 02: streaming branch in the runTurn flow +
CT8 frame fields + remainder reconciliation (no dropped/double text is the
leaf's core invariant). 03: guard pre-check hook + ctx-cancel drain +
supervisor-matrix inertness proof.

### Phase 3: E2E (04)

Dispatch after 02 (and after branch 01's pipeline.go leaf per the root
serialization override — the cadence echo is 04's ONLY pipeline.go edit).
Fake provider streams sentence-by-sentence; hermetic suite; verify fake
parity before blaming timeouts (AGENTS.md harness posture).

### Phase 4: Review + Integration

Per-child in-session review + commits (`feat(voice): ...`, `feat(agent):
...`). Branch integration: full command set below; report COMPLETE to root.

## Review Checklist

- [ ] Root checklist items all pass per child
- [ ] No text dropped or spoken twice across any interleaving (streamed sentences + remainder + last=true exactly once)
- [ ] stream_reply=false AND supervisor_enabled=true rows byte-identical to today
- [ ] p.checks verdict channel never double-fed (single close, single final)
- [ ] transcript row = full reply once (CT7 P4); persistExchange untouched ordering
- [ ] gate-test diff empty; no artifacts; gofmt

## Coding Conventions

Per root master.md §Coding Conventions. Branch additions: never block the
talk loop's Run select on sink channels without ctx.Done() alternatives;
sink accumulation is mutex-guarded, no I/O inside.

## Requirement Traceability

Root R5–R12. Branch rows:

| Req | Leaf/task | Verified by |
|-----|-----------|-------------|
| R5 default-on config | 01 T1 | TestStreamReplyDefault |
| R6 off = byte-identical | 02 T1 | TestStreamOffLegacyShape |
| R7 supervisor matrix | 02 T2 + 03 T3 | TestSupervisorPathUnchanged |
| R8 guard stop/fallback posture | 03 T1 | TestGuardViolationStopsStream |
| R9 cancel stops emission | 03 T2 | TestCancelStopsStreamEmission |
| R10 deltas = assistant text only | 01 T2 | TestDeltaSinkReceivesTextOnly |
| R11 full reply once in transcript | 02 T4 | TestTranscriptFullReplyOnce |
| R12 llm_stream_ms/stream_seq telemetry | 02 T3 + 04 | TestSayFramesCarryStreamSeq / cadence echo test |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-turn-runner-delta-sink | PENDING | 0 | |
| 02-talkloop-stream-dispatch | PENDING | 0 | |
| 03-cancel-guard-interplay | PENDING | 0 | |
| 04-e2e-stream-suite | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Integration Test Plan

```bash
go test ./internal/voice/ -run 'Stream' -count=1
go test ./internal/agent/ ./internal/daemon/ -run 'DeltaSink|VoiceDelta|Spoken' -count=1
go test -tags e2e -p 2 ./e2e/suites/voice-local/ -run 'Stream' -count=1
go test -tags e2e -p 2 ./e2e/suites/voice-bargein/ -count=1   # barge-in during streamed reply
```

Expected: streamed turn's first say frame lands before the fake LLM's
completion timestamp (the e2e proof of first-sentence-early); off/matrix
rows byte-identical; barge-in mid-stream leaves no orphan says queued.

## Test Gate

Test leaf: 00T-gate-tests.md — dispatched Phase 0, validated in-session.

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F5 | StreamSink sentence-splitting + ctx-safe drain | 01 T2/T3 | TestStreamSinkSplitsSentences / TestStreamSinkCancel | 04 | PENDING |
| F6 | voice delta sink wired, text-only, per-turn fresh | 01 T2 | TestDeltaSinkReceivesTextOnly / TestSinkIsPerTurnFresh | 04 | PENDING |
| F7 | streamed say dispatch, ordinal final, no dup/drop | 02 T2/T4 | TestStreamSaySequence / TestStreamNoDroppedText | 04 first-sentence-early | PENDING |
| F8 | off / supervisor-on matrix byte-identical | 02 T1 | TestStreamOffLegacyShape / TestSupervisorPathUnchanged | 04 off-mode row | PENDING |
| F9 | guard stop-and-fallback + cancel drain | 03 T1/T2 | TestGuardViolationStopsStream / TestCancelStopsStreamEmission | 04 barge-in stream e2e | PENDING |
| F10 | stream_seq/llm_ms frames + cadence echo | 02 T3 / 04 | TestSayFramesCarryStreamFields | TestCadenceCarriesStreamFields | PENDING |

Delta log: (none yet).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride the brief as dated addenda.

## Open Questions

1. Does the first streamed sentence need a minimum length to avoid a
   2-word opener sounding choppy in connected prosody? Default: none (the
   CT7 fast-first-audio split already emits short openers today); tune in
   live validation.
2. llm_ms on EVERY say vs. first only: default first only (stream_seq
   carries ordinals).

## Notes

- The reasoning-capture sink (voice_employee.go ~855-895) is the exact
  wiring precedent for a per-loop callback installed by the runner and
  cleared after; mirror its clone-lifecycle safety (cached clones, rebound
  sessions → always reset/nil).
- qwen3 does not stream audio; the win is earlier TTS queue entry per
  sentence, overlapping synth with generation — child depth-2 prefetch
  (pipeline.go ~1690 comment context) then plays continuously.
- Do not touch publishStreamDelta's GUI behavior; the voice sink is a
  second consumer at the same site, independent failure-isolated (a dead
  voice sink never errors the LLM call: sink callback must return nil
  always / swallow).
