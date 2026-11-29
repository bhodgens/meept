# 00T — Qwen-Omni Adapter Gate Tests (test gate)

> **For the implementing agent:** Write TESTS + the fake DashScope
> Qwen-Omni realtime WS server fixture ONLY. No production qwen code.
> Tests must be RED for missing-implementation reasons. **Do NOT commit**
> — no `git commit`, no `git add`.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Hermetic unit gate for the qwen adapter against a scripted
  fake DashScope realtime WebSocket server (net/http + coder/websocket)
  speaking the 00b-frozen event names.
- **Dependencies:** master CONTRACT_FROZEN_QWEN; 01-omni-core/01 committed
- **Estimated Context:** 70K
- **Concurrency Group:** A

## Goal

Freeze adapter behavior BEFORE implementation: session handshake, audio
passthrough + rate negotiation, VAD event mapping onto the C-O1
protocol-agnostic set, interruption, AppendTurn + the C-O7 vendor-native
ToolCall round-trip, and the clone-voice hook SHAPE — all against the
fake, whose scripted JSON uses ONLY event/field names quoted in
docs/research/qwen-omni-realtime-wire.md.

## Context

- Fake-server precedent: internal/voicechild/providers/stt_deepgram_test.go
  (local WS upgrade + scripted frames); branch 02's fakelive_test.go
  shows the shape to mirror for a SECOND vendor (do not import gemini's
  fake — different wire names).
- The parity rule: if a fake message shape ever disagrees with the 00b
  research doc, fix the FAKE (or stop and report a research-doc error) —
  never bend the impl to a wrong fake.

## Verified Anchors

- [docs/research/qwen-omni-realtime-wire.md §pins for C-O] - frozen event names (read at dispatch; INLINE the pin table into the brief)
- [internal/voicechild/providers/stt_deepgram_test.go] - in-repo fake WS style

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/voicechild/providers/qwen_gate_test.go` +
`internal/voicechild/providers/fakedashscope_test.go` (fake server,
test-only) — final paths follow 05/01's placement decision; orchestrator
pins the path at gate validation (delta protocol).

### What This Leaf Consumes

- [C-O1] omni.Session/Adapter/Event kinds (the fake drives them via the
  adapter's public API only — NO qwen-specific types in assertions; this
  is what makes it a protocol-agnosticism proof)
- [C-O7] the vendor-native ToolCall route (function_call_arguments.done →
  conversation.item.create(tool result) → response.create)
- [C-O8] lifecycle degradation rows (Q-O5 answer)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | fake server: accepts WS w/ Authorization: Bearer header assert, replies session.created, honors session.update ⇒ session.updated, serves scripted scenario tables (setup_ok, audio_out_stream, vad_turn, interrupt_flush, function_call, transcription, error_close) | Create: fakedashscope_test.go | `go test ./internal/voicechild/providers/ -run TestFakeDashScopeSelf -count=1` | fixture absent | PASS | Given a scripted scenario; When fake dialback; Then fake emits the exact frozen JSON lines |
| T2 | Lifecycle: New+Start reaches ready; error event ⇒ EventError wrapped; Close idempotent; reconnect budget exhausted ⇒ closed | Create: qwen_gate_test.go | `go test ./internal/voicechild/providers/ -run TestQwenLifecycle -count=1` | undefined constructor | PASS | Given fake closes on session.update; When Start; Then EventError, channel drained |
| T3 | Audio/events: SendAudio(640B s16le) arrives as frozen input_audio_buffer.append; out-audio deltas ⇒ audio-chunk events with NegotiatedOutputRate==frozen Q-O3 rate; scripted speech_started/stopped/committed ⇒ turn_start/…/turn_end in C-O1 terms; interruption scenario ⇒ interrupted event once + pending output stops | Test: qwen_gate_test.go | `go test ... -run TestQwenAudioEvents -count=1` | undefined | PASS | Given scenario vad_turn; When Start+SendAudio; Then event ORDER pinned: turn_start, transcript..., turn_end |
| T4 | AppendTurn + ToolCall: AppendTurn(role,text) emits frozen conversation.item.create shape; scripted response.function_call_arguments.delta/.done ⇒ adapter surfaces the C-O1 tool-call event (id/name/args); sending the result round-trips per the frozen doc | Test: qwen_gate_test.go | `go test ... -run TestQwenInjectionTools -count=1` | undefined | PASS | Given function_call scenario; Then adapter yields one ToolCall event with parsed args; result accepted via the frozen shape |
| T5 | Registry name pin: adapter registers under exactly the frozen omni_vendor string (00b pin table) | Test: qwen_gate_test.go | `go test ... -run TestQwenRegistration -count=1` | init not run | PASS | Given omni.Lookup("<frozen>"); Then ok==true |

## Self-Verification Checklist

- [ ] Every JSON key literal in the fixture traces to a quoted line in the 00b research doc (reviewer spot-checks 5)
- [ ] Tests compile-fail ONLY on qwen production symbols
- [ ] Zero Gemini wire names anywhere in this fixture (the vendors' fakes must not contaminate each other — A1)
- [ ] No sleeps-as-sync; scripted scenarios drive timing via channels
- [ ] `-race` clean on the fake self-test

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. RED output; 3. any field in the research doc that
looked ambiguous (feed back to orchestrator BEFORE impl leaves start).

## Review Checklist (For Review Agent)

- [ ] Fake parity vs 00b doc verified field-by-field (this is THE gate of gates — a wrong fake poisons branch 05 + 06's parity suite)
- [ ] Event-order assertions (T3) match master C-O1 semantics, not DashScope's raw names
- [ ] Fixture scenario tables are extensible for 06's dual-double reuse

## Notes

- Keep the fake exported-free (test package only). 06 promotion follows
  branch 02's note pattern (owned by 06/00T, reviewed follow-up).
