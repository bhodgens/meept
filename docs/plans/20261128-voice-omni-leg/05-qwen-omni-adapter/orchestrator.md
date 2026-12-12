# Qwen-Omni Realtime Adapter — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit after review. Do NOT implement yourself. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (00T, 01, 02, 03)
- **Scope:** The second omni adapter (amendment A1, owner co-target
  2026-11-28): a DashScope Qwen-Omni realtime implementation of the
  protocol-agnostic C-O1 `omni.Session`, gated on the 00b research
  contract (`CONTRACT_FROZEN_QWEN`), hermetically tested against a local
  fake DashScope WS server double. Voice cloning is this vendor's reason
  to exist (Q-O1); the clone hook leaf 03 is BLOCKED-parked if Q-O1
  comes back NO/PARTIAL until the owner rules.

## Goal

Prove A1: the core seam is genuinely protocol-agnostic — a vendor whose
event names are OpenAI-Realtime-shaped (`session.update`,
`input_audio_buffer.append`, `response.function_call_arguments.delta`)
implements the SAME C-O1 surface as Gemini, registers under its own
`omni_vendor` value, and the child (branch 03) + router (branch 04) never
learn a vendor's JSON names. Deliver lifecycle, audio/events, and (if Q-O1
permits) the clone-voice hook.

## Architecture

Adapter implementation placement per A2: EITHER `internal/voicechild/
providers/omni_qwen.go` (child-side factory, the STT/TTS precedent —
providers imports voicechild types, never the reverse, internal/voice/
AGENTS.md) OR a sibling subpackage; leaf 05/01 states the final choice
with the import-cycle check (same decision as branch 02 — the two adapter
branches MUST land the same placement shape; root arbitrates if they
diverge). ALL wire field names come from
`docs/research/qwen-omni-realtime-wire.md` (FROZEN-BY-RESEARCH-QWEN; hard
gate below). The fake DashScope server is a `net/http` WS endpoint in
`_test.go` fixtures replaying scripted session.created/updated,
speech_started/stopped/committed, function-call and error sequences at
the SAME field names — fake parity is verified BEFORE any leaf blames
timeouts (repo rule, hermetic-e2e-double-parity).

## Interface Contracts

Consumes: C-O1 (implements the PROTOCOL-AGNOSTIC event set — the adapter
boundary must NOT presume Gemini's JSON message names, A1), C-O2 (its own
`omni_vendor`/`omni_model`/`omni_base_url` values from the 00b pin table),
C-O7 (vendor-native ToolCall round-trip route), C-O8 (lifecycle: Q-O5
answer decides which degradation paths exist — if Qwen has no GoAway
equivalent, the adapter emits GoAway-equivalent semantics only on its own
reconnect budget), C-O9 (server-side transcription events feed
AssistantTranscript/UserTurnFinal), C-O6 (16k s16le input passthrough if
the pin table confirms it — Qwen's default sample_rate IS 16000 per the
pre-research quote in 00b; verify). Exposes: `qwen.New()` adapter
registering under the `omni_vendor` string pinned in the 00b doc
(candidate `"qwen"` — FINAL value frozen there);
`func init() { omni.Register(&adapter{}) }`. No new cross-branch
contracts beyond master's amended set.

Capability-gap clause (A1): where the protocol lacks a C-O1 method
semantic (e.g. `SetVADMode(semantic)` when the model tier doesn't support
`semantic_vad`, or ducking), the adapter returns
`omni.ErrUnsupported` (01-omni-core defines) and callers degrade — NEVER
a silent no-op that pretends the capability ran.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | CONTRACT_FROZEN_QWEN + 01 branch's C-O1 package committed | 70K | A |
| 01 | 01-adapter-session-lifecycle.md | leaf | 00T VALIDATED | 60K | A-seq |
| 02 | 02-audio-and-events.md | leaf | 01 | 65K | A-seq |
| 03 | 03-voice-clone-hook.md | leaf | 02 + Q-O1 verdict YES (else BLOCKED-parked) | 60K | A-seq |

01→02→03 share files (one adapter source file) — serialized by design.

## Dispatch Protocol

### Phase 0: Research + core gate (mirrors branch 02 for the qwen lane)

HARD PREREQUISITES before dispatching 00T: (a) master records
CONTRACT_FROZEN_QWEN (leaf 00b reviewed + committed — independent of
Gemini's CONTRACT_FROZEN); (b) branch 01 (omni-core) 01-leaf is
REVIEWED+committed (the fake + gate compile against omni.Session).
Dispatch 00T: tests + fake-DashScope fixture ONLY, RED. Validate matrix
in-session; commit; → TESTS_VALIDATED.

### Phase 1: Implementation (sequential within branch — same package files)

01 → review/commit → 02 → review/commit → 03 → review/commit (03 only if
Q-O1 YES; if NO/PARTIAL, 03 stays BLOCKED in the tracking table with the
owner-decision note — do NOT delete the leaf, do NOT dispatch a substitute).
Each brief: the 00b frozen pin table INLINED, contracts, no-commit rule.

### Phase 2: Review and Commit Each Child

Per master checklist; run the adapter package tests after each. Gate diff
must be empty EXCEPT fixture additions explicitly allowed by the gate doc
(fake grows scripted scenarios; scripted assertions never weaken).

### Phase 3: Integration Review

Full package green; adapter registers under exactly the frozen vendor
string; the 06 parity suite (dual-double scenario) is the branch's proof
that C-O1 stayed protocol-agnostic. Report COMPLETE to root.

## Review Checklist

- [ ] Every wire field in production code exists verbatim in qwen-omni-realtime-wire.md (reviewer greps 3 random field names into the doc; help.aliyun.com URLs only)
- [ ] ZERO Gemini message-name leakage: grep the qwen adapter for setup/setupComplete/server_content — a Gemini name inside the qwen adapter = the vendor boundary leaked (A1 hard rule)
- [ ] Fake parity: fake accepts/asserts the same field names the impl sends (a mismatch is a fake bug, fix the fake, not the impl)
- [ ] Reconnect bounded + Error/Closed semantics per C-O8 mapping; no goroutine leak
- [ ] API key only in the handshake header the frozen doc pins (`Authorization: Bearer`); never logged
- [ ] ≤3 files changed per leaf; gate GREEN

## Coding Conventions

Master conventions; plus: one WS read pump goroutine per Session; write
path mutex-guarded, no I/O under it beyond the socket write; chunk pacing
is the CALLER's job (child sends 20ms frames) — adapter never re-timers
audio; `github.com/coder/websocket` (repo precedent stt_deepgram.go:13).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R6 | A1 dual-adapter target: Qwen-Omni realtime co-target alongside Gemini, core stays protocol-agnostic, cloning retained | 05/01-03 + 00b gate | 00T fake tests + 06 dual-double parity suite |
| R1 | (unchanged) adapter slots in without touching the child pipeline | 05 branch = qwen pkg files only | registry test + C1 frame goldens unchanged |
| R3 | injection modes ride the frozen qwen shapes (AppendTurn via conversation.item.create if Q-O2 YES) | 05/02 | 00T injection-table cases |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | COMPLETE | 1 | @ 46154ad01 (CONTRACT_FROZEN_QWEN @ 75414a7bb) |
| 01-adapter-session-lifecycle | COMPLETE | 1 | @ 9827e6b96 |
| 02-audio-and-events | COMPLETE | 1 | @ 6d08f58ed; reopened by 2026-12-11 omni audit (H12 tool round-trip broken: auto-ack placeholder, no RespondToolResult; feeds M2 silent-call trap) |
| 03-voice-clone-hook | COMPLETE | 1 | @ e9c539196 (Q-O1 verdict YES ⇒ unblocked; clone passthrough + loud degrade + capability marker; OPEN caveat: vc_ce7d47c6 enrollment is an operator/config action, non-transferable per A9) |

## Integration Test Plan

`go test` the adapter package vs fake (race once); the fake's scripted
scenarios replayed inside 06's dual-adapter parity suite unchanged —
integration = branch 03 mounts this adapter by registry name only, and
the router's ToolCall route (C-O7) is exercised against THIS fake in
05/02's gate (function_call_arguments round-trip).

## Test Gate

Test leaf: 00T-gate-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F12 | qwen lifecycle/auth/reconnect vs frozen qwen shapes | 05/01 | fake session.created/updated handshake, error frame, bounded retry | via 06 parity | COMPLETE (@ 9827e6b96) |
| F13 | audio in/out + VAD→C-O1 events + AppendTurn + ToolCall route | 05/02 | 16k passthrough, out-rate event, speech_started/stopped mapping, function_call_arguments round-trip | via 06 parity | COMPLETE (@ 6d08f58ed; reopened by 2026-12-11 omni audit H12) |
| F14 | clone-voice hook (gated Q-O1) | 05/03 | voice value plumbing + ErrUnsupported when unenrolled | owner decision | COMPLETE (@ e9c539196) |

Delta protocol: on mismatch update lesser artifact; fake-fixture growth
allowed, assertion weakening not.

## Frozen Documents

Leaves freeze at dispatch. The QWEN WIRE contract is frozen in
docs/research/qwen-omni-realtime-wire.md — a leaf finding a doc error
STOPs and reports; the orchestrator amends research + master, then
re-issues a dated addendum.

## Open Questions

- Q-O1 verdict (clone in realtime) — decides 05/03 dispatch vs owner-decision park.
- Q-O3 output rate — decides whether the child resampler hop (C-O6) applies to this vendor (00b answers; 05/02 implements).
- Final `omni_vendor` registry string ("qwen" proposed; frozen by 00b).

## Notes

- If 06's parity suite needs the fake, the promotion rule mirrors branch
  02's note: the orchestrator promotes it to a `qwentest` fixture package
  as a reviewed follow-up owned by 06/00T.
- Region/workspace endpoint (Beijing vs Singapore, workspace-specific
  domain for 3.8) arrives via `omni_base_url` (C-O2) — the adapter dials
  whatever base URL the keys line carries; NO endpoint guessing in code.
