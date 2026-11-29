# E2E Stream Suite + Cadence Telemetry - Implementation Leaf (02-sentence-streaming)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests exist and are committed — make the F10 e2e row
> pass (first-sentence-early, stream_seq/llm_ms cadence echo, barge-in
> during stream, off-mode e2e pin). Implement ALL tasks with TDD.
> **Do NOT commit** — the orchestrator handles git. Do NOT read_file
> existing source — search_files/cat. Write once, don't read back. Report
> files, verify output, deviations, discovered issues.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Extend e2e/suites/voice-local with a hermetic fake LLM that
  streams deltas sentence-by-sentence; assert first-sentence audio dispatch
  precedes completion; echo stream_seq/llm_ms on the child cadence line
  (the ONLY pipeline.go edit in this tree, serialized after branch 01's
  01 leaf per root override).
- **Dependencies:** 02-talkloop-stream-dispatch.md merged;
  01-turn-boundary/01-child-caller-hot-hold.md merged (pipeline.go handoff)
- **Estimated Context:** ~75K
- **Concurrency Group:** D

## Goal

1. Fake provider parity: the suite's fake LLM currently returns the whole
   reply at once; give it a delta-streaming mode (feed the loop's
   streaming path the way ChatWithDeltaCallback does — verify hermetic
   fake parity BEFORE blaming any timeout, AGENTS.md rule).
2. Timing proof: with a fake that completes sentence 1 at t+300 ms and the
   full reply at t+2000 ms, the first say frame must arrive at the fake
   child transport at ~t+300 (assert < t+1500 — the plan's
   first-sentence-early win vs today's post-completion dispatch).
3. Cadence echo: child playback cadence line (internal/voicechild/pipeline.go
   ~2292, carries synth_ms/write_ms) gains stream_seq + llm_ms when the
   say frame carried them (CT8 read-only here).
4. Barge-in mid-stream e2e: caller interrupts between streamed sentences;
   assert zero further says played after the clear and the existing
   interrupt/clear machinery handled the queue (complements 02/03's unit
   proofs with the real child on the line).
5. Off-mode e2e pin: stream_reply=false reproduces exactly one
   post-completion say burst (today's shape).

## Context

Suite files: e2e/suites/voice-local/ (voice_local_test.go bootstrap;
voice_telemetry_phases_test.go is the telemetry-line assertion precedent;
`//go:build e2e`; full sweeps `-p 2` on macOS — port exhaustion rule).
Frame fields to read: CT8 `StreamSeq`/`LLMMs`. Child decode site:
internal/voicechild say-frame handler (frame.go EventSay consumers in
pipeline.go — locate via search_files, event == "say").

## Verified Anchors

- e2e/suites/voice-local/voice_telemetry_phases_test.go — telemetry assertion pattern
- e2e/suites/voice-local/voice_local_test.go — daemon+child in-process bootstrap, fake provider injection point
- internal/voicechild/pipeline.go:~2292 — cadence line (synth_ms / write_ms)
- internal/voiceframe/frame.go:25 — Frame fields (02 leaf added StreamSeq/LLMMs)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
e2e/suites/voice-local/voice_stream_test.go:
  TestStreamedFirstSentenceEarly,
  TestCadenceCarriesStreamFields,
  TestBargeInDuringStream,
  TestStreamOffE2EPin
```

### What This Leaf Consumes

- CT8 — StreamSeq/LLMMs on say frames; cadence line format
- CT7 — say path post-02 (streamed sequence + last=true)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Streaming fake provider mode | Test: Create e2e/suites/voice-local/voice_stream_test.go (fake harness helper inside suite) | `go test -tags e2e -p 2 ./e2e/suites/voice-local/ -run TestStreamedFirstSentenceEarly -count=1` | RED: no streaming mode / timing assert fails today (audio only after completion) | PASS | Given deltas (s1@300ms, full@2000ms); Then first say at transport <1500ms, sequence last=true once, concat == reply |
| T2 | Cadence echo | Modify: internal/voicechild/pipeline.go (~2292 line + say handler read); Test: voice_stream_test.go | `-run TestCadenceCarriesStreamFields` | RED: fields not echoed | PASS | Given streamed say; Then child log cadence line carries stream_seq=N (and llm_ms on seq 1) |
| T3 | Barge-in mid-stream + off pin | Test: voice_stream_test.go | `-run 'BargeInDuringStream|StreamOffE2EPin'` | RED | PASS | Given interrupt after sentence 1; Then clear frame + no further played audio says; off-mode golden == today |

## Self-Verification Checklist

- [ ] All four tests pass twice in a row (-count=2, no flakes)
- [ ] pipeline.go edit is telemetry-only (zero dispatch-behavior diff)
- [ ] No production timing constants changed; suite runtime delta <10 s
- [ ] Fake parity: streaming fake exercises the real ChatWithDeltaCallback path, not a mock of the talk loop
- [ ] gofmt; no artifacts; **DO NOT COMMIT** — the orchestrator handles git.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]
4. **Discovered issues:** [evidence]

## Review Checklist (For Review Agent)

- [ ] T1 timing bounds are generous enough for CI (no wall-clock flake) yet prove sub-completion dispatch
- [ ] Cadence echo is additive: non-streamed lines byte-identical
- [ ] Suite additions respect `-p 2` port budget (no new sockets left open)

## Notes

- If the suite's fake LLM seam can't reach the delta path, that's a
  harness gap: add the seam to the suite's fakes (e2e package), escalate
  to the orchestrator before touching internal/llm.
- The child log persists at $MEEPT_HOME/voice/child.log (85bf112bb) —
  assertions may read the captured slog handler instead of the file.
