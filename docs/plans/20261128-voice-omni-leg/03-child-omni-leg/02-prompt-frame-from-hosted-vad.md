# Child Leg: Hosted VAD Finals → Existing last:true Prompt Frames — Implementation Leaf

> **For the implementing agent:** Make gate T3 pass. Gate tests frozen:
> do NOT weaken. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** omni_leg.go event pump: the amended C-O1 user-turn events
  (EventTurnStart / EventInterimTranscript / EventTurnFinal — A1 naming;
  was EventTranscript+EventTurnEnd) → the existing
  accumulateFinal/dispatchAggregated/emitPrompt
  path (C-O4), honoring the Q-V5 research answer on aggregation + the
  turn_confirm_ms window interaction. Router visibility (A3): hosted
  finals STILL ride the C1 prompt frame (last:true) so echo guards +
  transcript rows + the daemon-side C-O7 router all see them.
- **Dependencies:** 03/01 REVIEWED
- **Estimated Context:** 70K
- **Concurrency Group:** A-seq (second)

## Goal

One frame contract to the daemon, two ways to get there: hosted finals
become the SAME prompt frames STT finals are today, so daemon dispatch,
echo guards, transcript rows and the event ring run UNCHANGED — the
"heard/dispatch/final" telemetry (O2) comes free.

## Context

- [internal/voicechild/pipeline.go:1274] - dispatchAggregated (one final prompt per window)
- [internal/voicechild/pipeline.go:1340-1350] - emitPrompt: last:true starts an employee turn
- [internal/voicechild/pipeline.go:184-201] - turnConfirm window + pendingFinalTimer identity
- Research doc Q-V5 answer INLINED in brief (hosted VAD finality semantics).

## Verified Anchors

- [internal/voiceframe/frame.go:19-21] - Last *bool semantics (only final prompts start turns)
- [internal/voicechild/pipeline.go:370] - the comment pinning "dispatching a FINAL prompt frame (emitPrompt with tr.Final==true)"

## Interface Contracts (From Parent)

### What This Leaf Exposes

Deterministic mapping table (documented in omni_leg.go header):
EventTranscript(user, Final) + EventTurnEnd ⇒ exactly the pipeline's
existing final-handling entry (call the SAME function STT finals call —
no parallel emitter).

### What This Leaf Consumes

- [C-O4] seam; [C-O1] events; [C-O2] turn_confirm_ms still on keys

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Route hosted user finals into the existing final handler (energy/word-gate applicability per Q-V5 answer — if the gate should NOT apply to hosted finals, disable it for them explicitly and say why in the header) | Modify: internal/voicechild/omni_leg.go | `go test ./internal/voicechild/ -run TestOmniPromptFrame -count=1` | pump not routing | PASS | Given 2 finals within confirm window; Then ONE last:true frame |
| T2 | Partials (Final=false) mirror STT partial behavior IF the doc says hosted partials exist (Q-V5); else suppress — table case either way | Modify: omni_leg.go | same | — | PASS | Given partial stream; Then last:false frames match today's partial policy or none |
| T3 | INFO telemetry: `omni turn_start/turn_end seq=<n>` + turn latency ms lines | Modify: omni_leg.go | `go test ./internal/voicechild/ -run TestOmniPromptFrame -v | grep 'omni turn'` | — | PASS | Given a turn; Then start/end lines with ms delta |

## Self-Verification Checklist

- [ ] Gate T3 GREEN; cascade aggregation tests untouched-green
- [ ] Frame wire keys byte-exact vs rawQueue asserts (gate uses waitRawLine)
- [ ] No double-dispatch when hosted turn_end arrives with no transcript (ignore + WARN)
- [ ] Header table documents Q-V5 resolution + gate applicability decision

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. outputs; 3. the mapping table as written.

## Review Checklist (For Review Agent)

- [ ] Genuinely calls the existing emitter (grep: no second `emitPrompt`-lookalike)
- [ ] turn_confirm interplay matches the research answer, not habit
- [ ] Telemetry lines carry call_id for correlation with daemon events

## Notes

- Assistant-side finals are NOT prompt frames — they flow to the echo
  feed (03/03) and transcript recording (C-O9). AMENDED by A3 (R9): the
  router's NATIVE verdict means NO daemon say/inject follows the prompt
  frame — the daemon must NOT wait on a loop reply to release audio on a
  NATIVE turn. The silence AudioActive seam (internal/voice/talkloop.go:291
  deps field, :745 silenceAudioActive — verified 2026-11-28) and the
  nudge-timer semantics therefore stay intact ONLY because the child
  emits a said-equivalent marker for hosted assistant speech (03/03's
  echo feed carries it): echo_roster RecordSpoken
  (internal/voice/echo_roster.go:164 — verified) records hosted speech,
  else echo self-triggering returns. A NATIVE turn produces no daemon
  say: the played-edge machinery treats the hosted OUTPUT's own edges
  (omni_leg splice) as the audio truth. Pinned as requirement R9 with
  the 00T T5 marker test.
