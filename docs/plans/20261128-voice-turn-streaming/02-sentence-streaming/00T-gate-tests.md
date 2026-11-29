# Sentence-Streaming Gate Tests - Test-Gate Leaf (02-sentence-streaming)

> **For the implementing agent:** You are the TEST-ONLY implementer for this
> gate leaf. Write tests ONLY — no implementation files. Tests must fail
> RED for missing-behavior reasons (missing StreamSink symbol / missing
> streamed dispatch), never syntax errors. Confirm the RED reason once.
> **Do NOT commit. Do NOT run git add.** The orchestrator validates against
> the branch Test Gate matrix and commits. Report files + RED output.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Unit-tier gate tests for the streaming seam: StreamSink
  behavior (01), stream dispatch matrix (02), cancel/guard posture (03),
  telemetry fields (02/04).
- **Dependencies:** none (dispatched first, Phase 0)
- **Estimated Context:** ~70K
- **Concurrency Group:** A

## Goal

Freeze features F5–F10 as executable tests before implementation: sink
splits sentences at terminators over accumulated deltas; text-deltas-only
feeding; per-turn freshness; streamed say sequence with exactly one
last=true and no dropped/duplicated text; `stream_reply=false` and
supervisor-on rows byte-identical; ctx cancel stops emission; guard
violation stops streaming and hands the remainder to the completion path;
transcript records the FULL reply exactly once; say frames carry
stream_seq/llm_ms.

## Context

- internal/voice/supervisor.go:457 — SplitSentences semantics the sink must match
- internal/voice/talkloop.go:1671 — `reply, err := t.deps.Turns.Run(...)` blocking site; verdicts on p.checks; checkStale; ConnectSentences block ~1690-1760 (the branch streaming composes with)
- internal/daemon/voice_employee.go:703/925 — loopTurnRunner.Run + persistExchange; reasoning-capture sink ~855-895 wiring precedent; agent.SpokenReplyViolation call site :873
- internal/voiceframe/frame.go:25 — Frame (additive StreamSeq/LLMMs target)
- Existing talkloop test fakes (internal/voice/*_test.go) supply the fake
  TurnRunner + Send-capture harness the gate tests reuse.

## Verified Anchors

- internal/voice/supervisor.go:457 — `func SplitSentences(draft string) []string`
- internal/voice/talkloop.go:817,837 — sayScripted / sayClip (the single audible choke every streamed say must route through)
- internal/daemon/voice_employee.go:703 — loopTurnRunner.Run
- internal/voice/binding.go:110 — TurnRunner (interface stays UNCHANGED — assert this in a compile-shape test)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/voice/stream_test.go:
  TestStreamSinkSplitsSentences, TestStreamSinkCancel,
  TestStreamSinkRemainder, TestTurnRunnerInterfaceUnchanged
internal/voice/talkloop_stream_test.go:
  TestStreamSaySequence, TestStreamNoDroppedText,
  TestStreamOffLegacyShape, TestSupervisorPathUnchanged,
  TestSayFramesCarryStreamFields, TestCancelStopsStreamEmission,
  TestGuardViolationStopsStream
internal/daemon test (nearest voice_employee_test.go file):
  TestDeltaSinkReceivesTextOnly, TestSinkIsPerTurnFresh,
  TestTranscriptFullReplyOnce, TestStreamReplyDefault
```

### What This Leaf Consumes

- CT5 — StreamSink API (NewStreamSink/OnDelta/NextSentence/Remainder/Close/WithStreamSink/StreamSinkFrom)
- CT6 — `func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string))` (test via the loop fake the daemon tests already use — never a live network call)
- CT7 — sayClip choke + verdict channel + P1-P4 posture
- CT8 — `StreamSeq int json:"stream_seq,omitempty"` / `LLMMs int64 json:"llm_ms,omitempty"` on Frame

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | StreamSink unit tests (F5) | Test: Create internal/voice/stream_test.go | `go test ./internal/voice/ -run TestStreamSink -count=1` | compile RED: StreamSink undefined | GREEN after 01 | Given deltas "The quick brown" + "fox jumps. Over the"; When NextSentence; Then first sentence on the '.' boundary, Remainder keeps the tail; ctx cancel returns promptly with ok=false |
| T2 | Say-sequence + no-drop/dup tests (F7) | Test: Create internal/voice/talkloop_stream_test.go | `-run 'TestStreamSaySequence|TestStreamNoDroppedText'` | RED (no streaming branch) | GREEN after 02 | Given fake runner that OnDeltas a 3-sentence reply then returns; When turn runs with stream on; Then ≥2 says with last=true exactly once, concatenated say text == reply (whitespace-normalized) |
| T3 | Matrix/off tests (F8) | Test: talkloop_stream_test.go + TestTurnRunnerInterfaceUnchanged | `-run 'StreamOff|SupervisorPathUnchanged|InterfaceUnchanged'` | off rows may pass today (pins); others compile-RED via config field | PASS | Given stream_reply=false or supervisor on; Then sends identical to golden today-shape (single completion say); interface still exactly `Run(ctx, SessionHandle, string) (string, error)` |
| T4 | Guard + cancel + transcript + telemetry tests (F9, F10, F6) | Test: talkloop_stream_test.go; daemon tests in existing voice_employee_test.go style file | `-run 'Cancel|GuardViolation|TranscriptFull|DeltaSink|StreamReplyDefault|StreamFields'` | RED | GREEN after 01-03 | Given fake guard tripping on sentence 2; Then streaming stops, remainder via completion path. Given turnCtx cancel mid-stream; Then no new say frames after cancel. Given streamed turn; Then transcript store has ONE row with the FULL reply; frames carry stream_seq 1..N and llm_ms>0 on first; loopTurnRunner sets fresh sink per Run, fake loop receives text deltas only (no tool-arg-shaped payloads), config default on |

## Self-Verification Checklist

- [ ] Tests only; zero non-test files touched
- [ ] Every matrix row F5–F10 has ≥1 named test
- [ ] RED reasons are missing-symbol/missing-behavior only (`go vet` clean)
- [ ] Golden-shape pins use today's exact wire bytes for the off rows
- [ ] No masked-literal corruption: `grep -c '\\*\\*\\*\\*'` = 0 on new files

**DO NOT COMMIT.** The orchestrator validates and commits the gate.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify commands + RED output:** last 20 lines each
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Names match the exposed list exactly (matrix mapping)
- [ ] Assertions on frame sequences / store rows, not internals
- [ ] Off-mode pins genuinely byte-identical (golden JSON compare)

## Notes

- Do NOT create a new unit-test dir; files sit beside the existing package
  tests (measurement-rule precedent for turn-class changes).
- The fake-loop harness for SetVoiceDeltaSink lives in the daemon package
  tests (existing manager fakes) — never import internal/agent from
  internal/voice tests (import pin).
