# 00T — Child Omni Leg Gate Tests (test gate)

> **For the implementing agent:** TESTS ONLY, RED. Reuse/promote the fake
> Live server fixture (see ../orchestrator.md; if 06's promotion note
> applied, import geminitest; else copy the scenario tables into a
> child-side _test.go — copying is allowed, divergence is not).
> **Do NOT commit.**

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Gate the leg-strategy switch, hosted-final prompt emission,
  interrupt/duck/played-edge behavior inside internal/voicechild with a
  fake daemon-side frame recorder.
- **Dependencies:** CONTRACT_FROZEN; branches 01+02 committed; turn-streaming rebase done
- **Estimated Context:** 75K
- **Concurrency Group:** A

## Goal

Freeze what "the child runs an omni leg" means on the C1 wire and in the
existing dispatch machinery BEFORE implementation — including the legacy
byte-identity guarantee (O1) and the RMS-suppression rule (R5).

## Context

- [internal/voicechild/child_test.go:37-236] - daemon-side fake frame
  recorder + rawQueue wire-shape pinning — THE harness to extend.
- [internal/voicechild/pipeline.go:1278, keys.go:308] - dispatchAggregated/emitPrompt targets.
- [internal/voiceframe/frame.go:80-121] - event kinds incl. played/clear/interrupt.

## Verified Anchors

- [internal/voicechild/child_test.go:221] - waitRawLine for byte-exact frame asserts
- [internal/voicechild/pipeline.go:335] - pendingInterrupt latch (RMS trip) to be demoted

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/voicechild/omni_leg_gate_test.go` (+ additive fixture files).

### What This Leaf Consumes

- [C-O2] keys omni fields; [C-O3] inject frame; [C-O4] prompt seam; [C-O5] mode incl. hybrid if chosen; [C-O6] rates

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | keys decode: omni fields populate; a keys line WITHOUT them (old daemon) ⇒ cascade leg, ALL existing pipeline tests green (this is mostly a golden of existing behavior — assert, don't re-test cascade) | Test: omni_leg_gate_test.go | `go test ./internal/voicechild/ -run TestOmniKeys -count=1` | decoder fields undefined | PASS | Given legacy keys line bytes; Then byte-golden of child behavior identical |
| T2 | Strategy switch: keys w/ omni_vendor="gemini" + fake Live server ⇒ omni session constructed; mic 640B chunks reach SendAudio; NO STT provider dialed | Test | `go test ./internal/voicechild/ -run TestOmniLegSelect -count=1` | switch absent | PASS | Given omni keys; When open; Then fake Live got setup, deepgram/piper fakes untouched |
| T3 | Hosted final ⇒ ONE last:true prompt frame via existing emitter; partial transcripts ⇒ last:false (or suppressed — pin Q-V5's answer); turn_confirm aggregation applies EXACTLY as today (multi-final coalescing table mirroring existing aggregation tests, not new logic) | Test | `go test ./internal/voicechild/ -run TestOmniPromptFrame -count=1` | pump absent | PASS | Given fake vad_turn 2 finals in window; Then one last:true frame, wire keys byte-exact (call_id/event/text/last/from/to) |
| T4 | Interrupt lane: hosted EventInterrupted ⇒ existing interrupt/clear emission + played-edge accounting intact; local RMS trip during omni leg either suppressed or fallback-only per doc answer — ONE interrupt per barge-in, never double | Test | `go test ... -run TestOmniInterrupt -count=1` | wiring absent | PASS | Given interrupt script during output; Then daemon saw clear/interrupt frame once, played edge sane |
| T5 | Echo feed: hosted assistant final transcript ⇒ child emits the C-O3 `said` frame (EventSaid, A8 — pinned contract, not confirm-at-dispatch) ⇒ echo_roster.RecordSpoken(call,text) observed daemon-side | Test | `go test ... -run TestOmniEchoFeed -count=1` | feed absent | PASS | Given assistant transcript; Then said frame on the text socket; Then RecordSpoken side-effect |
| T6 | Inject frame: fake inject frame (paraphrase + verbatim) reaches adapter InjectText with mode honored | Test | `go test ... -run TestOmniInject -count=1` | handler absent | PASS | Given {event:inject,mode:verbatim}; Then fake Live received the C-O5 mechanism |

## Self-Verification Checklist

- [ ] All six RED only on missing production symbols; existing suite untouched-green
- [ ] Wire asserts use rawQueue byte lines (frame-shape fidelity), not decoded structs alone
- [ ] Fake Live scenarios unchanged from branch 02 (parity rule)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED output; 3. any contract ambiguity hit (report, don't invent).

## Review Checklist (For Review Agent)

- [ ] T3's aggregation table mirrors existing dispatchAggregated tests 1:1
- [ ] T1 golden proves byte-identity, not just functional parity
- [ ] Fake parity re-verified (timeouts blamed on the fake first — repo rule)

## Notes

- If the hybrid-verbatim C-O5 variant was chosen, T6's verbatim case
  asserts the duck-control call + local-TTS splice ENTRY (splice completeness is 03/03 + 06).
- Amendment A6 (2026-11-28, pre-dispatch so no freeze broken): gate
  gains T7 rows — retention-gate decode/gate/source-stamp cases per
  03/04-retention-gate.md (keys decode omni_record_audio; tee writes
  nothing when false; transcript `source` values; CLI record-dir
  precedence). Matrix row F17.
