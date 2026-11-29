# 00T — Gemini Live Adapter Gate Tests (test gate)

> **For the implementing agent:** Write TESTS + the fake Live WS server
> fixture ONLY. No production gemini code. Tests must be RED for
> missing-implementation reasons. **Do NOT commit** — no `git commit`,
> no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Hermetic unit gate for internal/voice/omni/gemini against a
  scripted fake Gemini Live WebSocket server (net/http + coder/websocket).
- **Dependencies:** master CONTRACT_FROZEN; 01-omni-core/01 committed
- **Estimated Context:** 70K
- **Concurrency Group:** A

## Goal

Freeze adapter behavior BEFORE implementation: setup/lifecycle, audio
passthrough + rate negotiation, VAD event mapping, interruption flush,
both injection modes — all against the fake, whose scripted JSON uses
ONLY field names quoted in docs/research/gemini-live-wire.md.

## Context

- Fake-server precedent to imitate: internal/voicechild/providers/
  stt_deepgram_test.go (local WS upgrade + scripted frames); deepgram
  endpoint tests show the httptest pattern used in-repo.
- The parity rule: if a fake message shape ever disagrees with the
  research doc, fix the FAKE (or stop and report a research-doc error) —
  never bend the impl to a wrong fake.

## Verified Anchors

- [docs/research/gemini-live-wire.md §pins for C-O] - frozen setup/response field names (read at dispatch; INLINE the pin table into the brief)
- [internal/voicechild/providers/stt_deepgram_test.go] - in-repo fake WS style

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/voice/omni/gemini/gemini_gate_test.go` +
`internal/voice/omni/gemini/fakelive_test.go` (fake server, test-only).

### What This Leaf Consumes

- [C-O1] - omni.Session/Adapter/Event kinds (the fake drives them via the adapter's public API only)
- [C-O5] - chosen verbatim mechanism (per master amendment)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | fake server: accepts WS, replies setupComplete, serves scripted scenario tables (setup_ok, audio_out_stream, vad_turn, interrupt_flush, tool_call, error_close) | Create: internal/voice/omni/gemini/fakelive_test.go | `go test ./internal/voice/omni/gemini/ -run TestFakeLiveSelf -count=1` | package dir absent | PASS | Given a scripted scenario; When fake dialback; Then fake emits the exact frozen JSON lines |
| T2 | Lifecycle: New+Start reaches EventReady; server error frame ⇒ EventError with wrapped cause; Close idempotent; reconnect budget exhausted ⇒ EventClosed | Create: gemini_gate_test.go | `go test ./internal/voice/omni/gemini/ -run TestLifecycle -count=1` | undefined gemini.New | PASS | Given fake closes on setup; When Start; Then EventError, then nil-event channel drained |
| T3 | Audio/events: SendAudio(640B) reaches fake as frozen realtime_input shape; fake out-audio chunks ⇒ EventAudioChunk with Audio non-nil + NegotiatedOutputRate()==frozen rate; scripted VAD ⇒ EventTurnStart/Transcript(final)/EventTurnEnd; interrupt scenario ⇒ EventInterrupted AND pending EventAudioChunk stream stops | Test: gemini_gate_test.go | `go test ... -run TestAudioEvents -count=1` | undefined | PASS | Given scenario vad_turn; When Start+SendAudio; Then event ORDER pinned: turn_start, transcript..., turn_end |
| T4 | Injection: InjectText(paraphrase) emits frozen text-turn frame (no audio); InjectText(verbatim) emits C-O5-chosen mechanism (functionCall declaration in setup OR duck-control call) — table-driven, mode string in event log | Test: gemini_gate_test.go | `go test ... -run TestInjection -count=1` | undefined | PASS | Given mode verbatim; When InjectText; Then fake receives the pinned message kind, never a bare assistant-text spoof |
| T5 | Registry name pin: gemini adapter registers as exactly "gemini" (C-O2 value) | Test: gemini_gate_test.go | `go test ... -run TestRegistration -count=1` | init not run | PASS | Given omni.Lookup("gemini"); Then ok==true |
| T6 | Lifecycle-limit rows (A4): fake-clock goAway scenario ⇒ EventGoAway once + auto-resume via retained resumption handle (no EventClosed, audio chunks continue); resume-reject scenario ⇒ fresh session with clientContent history replay; setup message carries the frozen compression config | Test: gemini_gate_test.go (+ fake scenarios `goaway_resume`, `resume_reject`) | `go test ... -run TestGoAwayResume -count=1` | undefined | PASS | Given fake goAway timeLeft=60s at t; Then EventGoAway@t, resume before t+60s; Given bad handle; Then replayed history turns |

## Self-Verification Checklist

- [ ] Every JSON key literal in the fixture traces to a quoted line in the research doc (reviewer spot-checks 5)
- [ ] Tests compile-fail ONLY on gemini production symbols
- [ ] No sleeps-as-sync; scripted scenarios drive timing via channels
- [ ] `-race` clean on the fake self-test

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED output; 3. any field in the research doc that
looked ambiguous (feed back to orchestrator BEFORE impl leaves start).

## Review Checklist (For Review Agent)

- [ ] Fake parity vs research doc verified field-by-field (this is THE gate of gates — a wrong fake poisons branch 02/03/06; fake-provider double parity MUST be verified before blaming any later timeout)
- [ ] Event-order assertions (T3) match master C-O1 semantics
- [ ] Fixture scenario tables are extensible for 06's reuse

## Notes

- Keep the fake exported-free (test package only). If branch 06 needs the
  fake, the orchestrator promotes it to `internal/voice/omni/gemini/
  geminitest/fake.go` as a deliberate, reviewed follow-up (that edit
  belongs to 06/00T, not here).
