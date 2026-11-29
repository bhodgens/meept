# TalkLoop Streamed Say Dispatch - Implementation Leaf (02-sentence-streaming)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests exist and are committed — make the F7/F8/F10 rows
> pass (sequence, no-drop, off-matrix, frame fields). Do NOT delete, skip,
> weaken, or rewrite any gate test. Implement ALL tasks with TDD.
> **Do NOT commit** — the orchestrator handles git. Do NOT read_file
> existing source — search_files/cat. Write once, don't read back. Report
> files, verify output, deviations, discovered issues.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Consume the turn's StreamSink in the talk loop: stream each
  completed sentence as a say frame while Turns.Run is still generating;
  reconcile with the existing ConnectSentences completion path so no text
  is ever dropped or double-spoken.
- **Dependencies:** 01-turn-runner-delta-sink.md (sink + bridge merged)
- **Estimated Context:** ~95K
- **Concurrency Group:** C (owns internal/voice/talkloop.go +
  internal/voiceframe/frame.go during its run)

## Goal

Today (talkloop.go): the goroutine at ~1630 calls
`reply, err := t.deps.Turns.Run(turnCtx, ...)` (:1671) and only then
emits verdicts (ConnectSentences block ~1690-1760 feeds p.checks; Run
plays them; sayClip :837 is the single audible choke). Change: when the
turn ctx carries a StreamSink (CT5 — its presence means this call is on
the streaming-eligible branch: stream_reply on AND supervisor off, per
root matrix), run a concurrent streamer alongside Turns.Run:

```
loop: sentence, ok := sink.NextSentence(turnCtx)
  -> sayScripted(ccid, sentence, "" /*live synth, root OQ: no clips*/, false)
  -> streamSeq++; on first sentence log llm_stream_ms (dispatch->complete)
after sink closed (Run returned): remainder := sink.Remainder()
```

Reconciliation invariant (the leaf's core): after Turns.Run returns the
FULL authoritative reply, replay nothing already spoken: the streamed
prefix (sentences + anything drained) plus `remainder` must be exactly the
reply (whitespace-normalized). Feed the remainder through the EXISTING
ConnectSentences tail logic (splitRunesCapped/splitFirstSentence,
:1690-1760) minus the already-spoken prefix, with last=true on the final
unit. If streaming produced nothing (fast completion), behavior == today.
The verdict channel p.checks: streamed says BYPASS supervisor checks (P1
guarantees supervisor off) but MUST respect checkStale/gen fencing
(:1666-1690 pattern) so an interrupt mid-stream kills emission exactly
like today's draft-death path (return silently on turnCtx.Err()).

## Context

CT8: Frame gains `StreamSeq int json:"stream_seq,omitempty"` +
`LLMMs int64 json:"llm_ms,omitempty"` (internal/voiceframe/frame.go:25 —
additive, old child ignores). sayClip builds the Frame literal (:837-845);
extend it with two params OR a sayFrameWithStream variant that still
delegates through sayClip (ECHO CONTRACT: sayClip stays the single choke —
add fields there, keep signature change local). The child cadence-line
echo (pipeline.go ~2292 synth_ms/write_ms) is leaf 04's job, not yours.
Transcript/history: unchanged — p.replyText = reply stays authoritative
for logTurnFinal; binding row + persistExchange record the full reply
once (gate tests pin; you touch nothing on that path).

## Verified Anchors

- internal/voice/talkloop.go:1671 — Turns.Run call (the blocking site to parallelize)
- internal/voice/talkloop.go:817/837 — sayScripted / sayClip (route ALL streamed speech through these)
- internal/voice/talkloop.go:1690-1760 — ConnectSentences block (remainder flows through this minus spoken prefix)
- internal/voiceframe/frame.go:25 — Frame (CT8 fields land here)
- internal/voice/stream.go — StreamSink API (01 leaf output)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/voiceframe/frame.go: StreamSeq/LLMMs additive fields (CT8)
// talkloop internal: func (t *TalkLoop) streamSayTurn(...) (streamedPrefixLen int, err) — name at implementer's discretion, private
// last=true emitted EXACTLY once per turn on every path (today's contract preserved)
```

### What This Leaf Consumes

- CT5 — `StreamSinkFrom(ctx)`, `NextSentence(ctx) (string, bool)`, `Remainder()`, Close-after-Run (01 bridge)
- CT7 — sayScripted(:817)/sayClip(:837)/checkStale/ConnectSentences tail
- CT8 — Frame additive fields

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | CT8 frame fields + sayClip plumbing | Modify: internal/voiceframe/frame.go, internal/voice/talkloop.go (say path) | `go test ./internal/voice/ ./internal/voiceframe/ -run 'StreamFields|StreamSaySequence' -count=1` | RED: fields missing | F10-partial GREEN | Given streamed say; Then frame JSON carries stream_seq ordinal, llm_ms>0 only on first; off-path JSON omits both (omitempty golden) |
| T2 | Streamer goroutine in runTurn | Modify: internal/voice/talkloop.go (~1630-1770 block) | `-run 'TestStreamSaySequence|TestStreamNoDroppedText' -count=1` | RED | F7 GREEN | Given sink on ctx + fake 3-sentence slow reply; Then ≥2 says start BEFORE Run returns; concatenated == reply; exactly one last=true |
| T3 | Remainder reconciliation + no-sink legacy path | Modify: talkloop.go (same block) | `-run 'NoDroppedText|StreamOffLegacyShape'` | RED | F7/F8 GREEN | Given partial stream then fast close; Then remainder unit(s) speak the unspoken tail, no overlap of already-spoken prefix; no sink == byte-identical today |
| T4 | llm_stream_ms INFO telemetry | Modify: talkloop.go (first sentence) | log assertion in TestSayFramesCarryStreamFields | RED | PASS | Given streamed turn; Then INFO "voice talk loop: llm_stream" ccid seq=1 ms=... ; child echo comes in leaf 04 |

## Self-Verification Checklist

- [ ] F7/F8/F10 rows GREEN; F9 rows may stay RED (03 not merged)
- [ ] last=true exactly once on every interleaving (add -count=10 flake run)
- [ ] checkStale/gen respected; interrupt = silent death like today
- [ ] Off path (no sink) code-identical: gate golden tests pass untouched
- [ ] Transcript/logTurnFinal paths untouched
- [ ] gofmt; no artifacts; no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]
4. **Discovered issues:** [evidence]

## Review Checklist (For Review Agent)

- [ ] No second say choke introduced (everything via sayClip)
- [ ] Prefix-vs-remainder diff logic whitespace-robust (deltas split mid-word)
- [ ] Race detector clean: `go test -race ./internal/voice/ -run Stream -count=2`
- [ ] Frame JSON omitempty golden proves byte-identical off-wire

## Notes

- The filler lane (:1620 filler/fragment-clarify) runs BEFORE Turns.Run —
  untouched; a fragment-clarify turn never has a sink (Run never called).
- If the supervisor-on call site could ever receive a sink despite P1,
  defend: streamer only attaches when BOTH sink present AND
  !ConnectSentences-relevant check lane — belt row belongs to gate F8.
