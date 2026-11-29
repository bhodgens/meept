# 00T — Director Lane Gate Tests (test gate)

> **For the implementing agent:** TESTS ONLY, RED. Production untouched.
> **Do NOT commit** — no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** TalkLoop say-vs-inject routing, mode resolution precedence,
  scripted-lane router behavior, and the keys-emit posture already
  covered in branch 01 (no re-testing) — daemon-side internal/voice +
  internal/config.
- **Dependencies:** EventInject const available (see orchestrator Phase 0 note)
- **Estimated Context:** 60K
- **Concurrency Group:** C

## Goal

Freeze R2/R3/R5 daemon behavior: the loop is unchanged; only the OUT
decision varies; config precedence matches the tts_voice pattern.

## Context

- [internal/voice/talkloop.go:799-841] - say/sayClip emit chokepoint (router target)
- [internal/voice/binding.go:313-329] - AppendTranscript user/assistant rows (must stay the transcript source for inject too)
- [internal/voice/profile.go:85-90] - resolution chain to mirror for omni config
- [internal/config/schema.go:5988] - VoiceConfig; :6497 EmployeeLegConfig

## Verified Anchors

- [internal/voice/talkloop.go:236-245] - RecordSpokenLine optional seam (scripted lines)
- [internal/voiceframe/frame.go:26-34] - Frame struct where Mode lands (03 side; tests assert names)

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/voice/talkloop_omni_gate_test.go`,
`internal/config/voice_omni_gate_test.go`.

### What This Leaf Consumes

- [C-O3] {"event":"inject","mode":...}; [C-O2] omni_* names; [C-O1] InjectMode wire values

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Router table: call-leg=omni ⇒ inject frame (mode, text); call-leg=cascade ⇒ say frames EXACTLY as today (reuse existing talkloop harness — wrap, don't fork) | Test: talkloop_omni_gate_test.go | `go test ./internal/voice/ -run TestTalkLoopOmniRoute -count=1` | router symbols undefined | PASS | Given omni call + draft; Then zero say frames, inject frames carry text |
| T2 | Mode precedence: config voice.omni_inject_mode default; employee_leg row override; per-turn override seam from the loop reply path (if present) — table-driven, mirrors profile.go chain | Test | `go test ./internal/config/ ./internal/voice/ -run 'OmniMode' -count=1` | fields undefined | PASS | Given row=verbatim, global=paraphrase; Then verbatim on wire |
| T3 | Transcript integrity: inject turn still writes the assistant row (same text as injected) + user row from hosted final — existing AppendTranscript deps harness | Test | `go test ./internal/voice/ -run TestOmniTranscripts -count=1` | routing absent | PASS | Given omni turn; Then user+assistant rows, roles correct |
| T4 | Scripted lanes: greeting/filler/silence/farewell on an omni call become inject frames (paraphrase) or splice (verbatim, hybrid) per mode; RecordSpokenLine rows kept | Test | `go test ./internal/voice/ -run TestOmniScriptedLanes -count=1` | lanes cascade-only | PASS | Given omni call greeting; Then inject not say; transcript row present |
| T5 | Legacy table: with no omni config, ALL existing talkloop/binding tests green untouched (assert compile-level: add nothing to existing files) | Test: (meta) | `go test ./internal/voice/ -count=1` | — | PASS | Given legacy config; Then zero behavior change |

## Self-Verification Checklist

- [ ] RED only on missing router/config symbols; no existing test file diffs
- [ ] Wire asserts use frame structs + raw JSON key names byte-exact
- [ ] Doubles: reuse existing TalkDeps fake-daemon harness, not new sockets

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED tail; 3. ambiguities reported (esp. per-turn override seam shape).

## Review Checklist (For Review Agent)

- [ ] T1 truly reuses the existing harness (no parallel universe TalkLoop)
- [ ] T2 precedence table matches tts_voice's documented chain
- [ ] Mode wire values == C-O1 InjectMode strings exactly

## Notes

- Per-turn override: if implementing it inside loopTurnRunner (a reply
  prefix/marker protocol) is too invasive, the gate pins config-only
  mode + an exported router param; record the delta — root decides
  (lesser artifact updated).
- Amendment A3 (2026-11-28, pre-dispatch so no freeze broken): gate gains
  T6 router rows — C-O7 outcome table (native default / director / auto
  classifier YES⇒director; timeout⇒fail-open native; classifier error⇒
  fail-open native; zero loopTurnRunner calls on NATIVE; ToolCall event
  ⇒ tool-lane once + toolResponse back, no loop). Matrix row F15.
  Router input = the omni-leg last:true prompt frame (C-O4 unchanged).
- Amendment A8 (2026-11-28, pre-dispatch so no freeze broken): gate gains
  a T7 stale-inject row — DIRECTOR dispatch followed by interrupt/newer
  turn-final before inject send ⇒ zero inject frames, assistant row
  still appended (source omni-injected). Gate contract C-O3 turn_seq;
  impl task 04/01 T4; e2e coverage rides S4's barge-in scenario
  (DIRECTOR-mid-run variant).
