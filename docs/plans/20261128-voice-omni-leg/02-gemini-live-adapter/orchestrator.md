# Gemini Live Adapter — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit after review. Do NOT implement yourself. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 5 leaves (00T, 01, 02, 03, 04 — 04 added by amendment A4)
- **Scope:** `internal/voice/omni/gemini`: the first omni.Adapter
  implementing C-O1 against Gemini Live, hermetically gated by a local
  fake Live WS server double.

## Goal

Prove the core seam absorbs a real vendor: lifecycle/auth from the
provider registry, 16k audio in / native-rate out, server-VAD events,
interruption flush, and the injection mechanics (C-O5) — all testable
without Google.

## Architecture

New subpackage `internal/voice/omni/gemini` importing ONLY `internal/voice/
omni` + stdlib + `github.com/coder/websocket` (repo precedent
stt_deepgram.go:13). ALL wire field names come from
`docs/research/gemini-live-wire.md` (FROZEN-BY-RESEARCH; hard gate below).
The fake Live server is a `net/http` WS endpoint in `_test.go` fixtures
that replays scripted setup/response/interrupt sequences at the SAME field
names — fake parity is verified BEFORE any leaf blames timeouts (repo
rule, hermetic-e2e-double-parity).

## Interface Contracts

Consumes: C-O1 (implements), C-O5 (mechanism chosen at CONTRACT_FROZEN),
C-O6 (rates). Exposes: `gemini.New()` adapter registering as VendorGemini
const `gemini` (C-O2 `omni_vendor` value); `func init() { omni.Register(&adapter{}) }`.
No new cross-branch contracts.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | CONTRACT_FROZEN + 01 branch's C-O1 package existing (for the fake to compile against) | 70K | A |
| 01 | 01-adapter-session-lifecycle.md | leaf | 00T VALIDATED | 60K | A-seq |
| 02 | 02-audio-and-events.md | leaf | 01 | 65K | A-seq |
| 03 | 03-function-injection.md | leaf | 02 + C-O5 amendment | 70K | A-seq |
| 04 | 04-session-lifecycle.md | leaf (A4, 2026-11-28) | 03 | 65K | A-seq |

01→02→03→04 share files gemini.go/gemini_test.go — serialized by design.
PLACEMENT NOTE (amendment A2): the adapter package home is FINALIZED by
01-omni-core/01 (shared types stay `internal/voice/omni`, child-side
construction via cmd/meept-voice factories — providers/ vs omni/gemini
subpackage decided with the import-cycle check). Wherever it lands, the
gemini adapter is built CHILD-SIDE from the keys line; root arbitrates
any divergence with branch 05's placement note.

## Dispatch Protocol

### Phase 0: Test Gate

HARD PREREQUISITES before dispatching 00T: (a) master records
CONTRACT_FROZEN; (b) branch 01 (omni-core) 01-leaf is REVIEWED+committed
(the fake + gate compile against omni.Session). Dispatch 00T: tests +
fake-server fixture ONLY, RED. Validate matrix in-session; commit; →
TESTS_VALIDATED.

### Phase 1: Implementation (sequential within branch — same package files)

01 → review/commit → 02 → review/commit → 03 → review/commit → 04 (A4
lifecycle leaf) → review/commit. Each brief: frozen wire doc INLINED (the
pin table section), contracts, no-commit.

### Phase 2: Review and Commit Each Child

Per master checklist; run `go test ./internal/voice/omni/... -count=1`
after each. Gate diff must be empty EXCEPT fixture additions explicitly
allowed by the gate doc (fake grows its scripted scenarios; scripted
assertions never weaken).

### Phase 3: Integration Review

Full package green; adapter registers under exactly `"gemini"`; a
compile-only "second adapter skeleton" check (test declares a dummy
Adapter) proves R1's slot-in claim. Report COMPLETE to root.

## Review Checklist

- [ ] Every wire field in production code exists verbatim in gemini-live-wire.md (reviewer greps 3 random field names into the doc)
- [ ] Fake parity: fake accepts/asserts the same field names the impl sends (a mismatch is a fake bug, fix the fake, not the impl)
- [ ] Reconnect bounded + EventError/EventClosed semantics; no goroutine leak (test with goleak-style accounting or context-cancel drain)
- [ ] API key only in the URL/header the frozen doc pins; never logged
- [ ] ≤3 files changed per leaf; gate GREEN

## Coding Conventions

Master conventions; plus: one WS read pump goroutine per Session; write
path mutex-guarded, no I/O under it beyond the socket write; chunk
pacing is the CALLER's job (child sends 20ms frames) — adapter never
re-timers audio.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1 | Gemini Live implements the core interface; slot-in without touching child pipeline | 02/01-03 (gemini pkg only) | 00T fake-adapter + registration tests; Phase-3 dummy-adapter check |
| R3 | injection mechanics per frozen contract (paraphrase append-text; verbatim chosen mechanism) | 02/03 | 00T T4 table both modes |
| R5 | hosted VAD turn events + interruption event | 02/02 | 00T T3 scripted VAD/interrupt sequence |
| C-O8 | (A4) goAway→auto-resume→clientContent-replay fallback; compression on; resumption token retained (2 h validity) | 02/04 | 00T T6-series rows (fake clock); 06 goAway-resume test |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | COMPLETE | 2 | @ 8edaa6094 (CONTRACT_FROZEN @ 75414a7bb) |
| 01-adapter-session-lifecycle | COMPLETE | 2 | @ bd42441e8 (fix cycle 1, 13/13 GREEN + race); reopened by 2026-12-11 omni audit (H11 key-in-dial-URL log leak, M14 Close-nil, M15 emit-on-closed, L18 hygiene) |
| 02-audio-and-events | COMPLETE | 2 | @ 359de90b0 (assistant-transcript coverage) |
| 03-function-injection | COMPLETE | 2 | @ 7649d9bea (observation line + independence pins); reopened by 2026-12-11 omni audit (H13 tools never declared, M16 Interrupt frame vs frozen doc) |
| 04-session-lifecycle | COMPLETE | 2 | @ 42fa6c023 (doc completion; gate-covers-brief verdict; new leaf A4) |

## Integration Test Plan

`go test ./internal/voice/omni/... -count=1` (adapter vs fake server,
race detector once: `-race`); the fake binary scenarios replayed in 06's
e2e unchanged — integration = branch 03 mounts this adapter by registry
name only.

## Test Gate

Test leaf: 00T-gate-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F3 | lifecycle/auth/reconnect | 02/01 | fake setup handshake, bad-key close, bounded retry | via 06 | COMPLETE (@ bd42441e8; reopened by 2026-12-11 omni audit H11/M14/M15) |
| F4 | audio in/out, VAD→events | 02/02 | 16k passthrough, out-rate event, turn_start/end, interrupt flush | via 06 | COMPLETE (@ 359de90b0) |
| F5 | injection modes | 02/03 | paraphrase clientContent turn; verbatim per C-O5 | via 06 | COMPLETE (@ 7649d9bea; reopened by 2026-12-11 omni audit H13/M16) |
| F16 | goAway/resumption/compression (A4) | 02/04 | fake-clock goAway→resume, reject→clientContent replay, compression field pin | 06 goAway-resume test | COMPLETE (@ 42fa6c023) |

Delta protocol: on mismatch update lesser artifact; fake-fixture growth
allowed, assertion weakening not.

## Frozen Documents

Leaves freeze at dispatch. The WIRE contract is frozen in
docs/research/gemini-live-wire.md — a leaf finding a doc error STOPs and
reports; the orchestrator amends research + master, then re-issues a dated
addendum.

## Open Questions

- Q-V1..V3 outcomes decide leaf 03 T2-vs-T2b (resolved at CONTRACT_FROZEN).
- Partial-transcript policy (emit Final=false vs suppress) — leaf 02/02 pins per doc.

## Notes

- EVENT-NAME ERRATA (amendment A1, 2026-11-28): leaves 01–04 of this
  branch cite the pre-amendment C-O1 kind names (EventTranscript,
  EventTurnEnd); the amended master C-O1 re-pins the semantic set
  (EventInterimTranscript / EventTurnFinal / EventAssistantTranscript +
  ToolCall/GoAway) and InjectText survives alongside AppendTurn. At
  dispatch, brief each leaf with the mapping table (Gemini
  `server_content` fields ⇒ amended kinds); it is an errata addendum, not
  a leaf rewrite.
- If C-O5 verdict = hybrid (duck+local TTS), leaf 03 shrinks to the
  "duck control surface" (mute hosted output on command) and the verbatim
  splice lands in 03-child/03 — say so in the tracking note, don't fork
  new leaves silently.
