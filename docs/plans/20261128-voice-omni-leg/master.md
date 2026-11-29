# Hosted Omni-Model Voice Leg (Provider-Agnostic Core + Gemini Live) — Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.
> This tree runs in the isolation worktree `.hermes/worktrees/20261128-voice-omni-leg`
> (branch `plan/20261128-voice-omni-leg`), created before wave 1.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 6 branch directories + 1 top-level research leaf (see Child Document Index)
- **Scope:** Add a hosted omni-model (speech-to-speech realtime) leg to the
  voice sidecar: a provider-agnostic Go session core, a Gemini Live adapter
  as the first implementation, the existing employee agent loop as the
  voice director, two content-injection modes (PARAPHRASE / VERBATIM), and
  hosted server-VAD as the authoritative turn-taking mechanism.

## Goal

Today the voice child runs a cascade: cloud/local STT → daemon employee
loop → TTS (qwen3/openai/piper). This tree adds an ALTERNATIVE leg: a
hosted realtime omni-model WebSocket session (Gemini Live first) carries
both directions of audio, provides server-side VAD turn boundaries and
native barge-in, while the daemon's existing employee loop keeps
directing content — tools, sessions, memory, transcripts, reflection all
stay exactly where they are (owner decision R2). The loop's reply is
injected into the hosted conversation in one of two per-turn modes
(owner decision R3): PARAPHRASE (append the direction as a text turn and
let the omni model voice it in its own words) or VERBATIM (the reply must
be spoken exactly — mechanism resolved by the research leaf, candidate
mechanisms pinned below). The existing cascade leg must remain
byte-identical when no omni selectors are present.

## Architecture

Provider-agnostic core package `internal/voice/omni` (stdlib-only: session
interface, event types, adapter registry — R1). Vendor adapters live in
subpackages (`internal/voice/omni/gemini`), registering through the
registry so a later OpenAI-Realtime adapter slots in without touching the
child pipeline. The child process (`cmd/meept-voice`,
`internal/voicechild`) gains a leg-strategy switch: per call it runs
EITHER the cascade providers (stt+tts, today's path) OR one omni session.
Hosted VAD finals are pushed into the child's EXISTING final-prompt
emission (pipeline.go `dispatchAggregated`, internal/voicechild/pipeline.go:1274)
so the daemon's whole dispatch machinery (turn_confirm aggregation, echo
guards, transcript rows, event ring) runs unchanged (R5). The daemon
routes prompt frames to `binding.Run`/`loopTurnRunner.Run`
(internal/daemon/voice_employee.go:703) exactly as today; on an omni-leg
call the TalkLoop reply is sent as a new C1 `inject` frame instead of
say-frame TTS. Auth/posture: the Gemini key resolves through the existing
provider registry (`config/models.json5` "google" provider,
GOOGLE_API_KEY expansion) and the llm `data_posture` admission chain —
NO new env var, NO new config gate (R4).

## Interface Contracts

Frozen values below are OUR-DEFINED (new seams in this repo). Gemini Live
WIRE values (field names, rates, setup JSON, VAD config keys, function-call
round-trip) are deliberately NOT frozen here — they are produced by the
research leaf into `docs/research/gemini-live-wire.md` and any contract
marked FROZEN-BY-RESEARCH may not be written into code until that doc
lands and master.md marks CONTRACT_FROZEN (Pitfall 21: do not quote vendor
field names from memory or from this brief).

### C-O1: omni.Session (provider-agnostic core)

```go
// package omni (internal/voice/omni) — stdlib-only, zero vendor imports.
type InjectMode string
const (
    InjectParaphrase InjectMode = "paraphrase" // append text turn; model voices it in its own words
    InjectVerbatim   InjectMode = "verbatim"   // reply must be spoken exactly (mechanism per frozen research contract)
)
type EventKind string
const (
    EventReady                EventKind = "ready"                  // session usable
    EventAudioChunk           EventKind = "audio_chunk"            // model output audio (native rate; see FROZEN-BY-RESEARCH)
    EventTurnStart            EventKind = "turn_start"             // hosted VAD detected user speech
    EventTranscript           EventKind = "transcript"             // Role+Text, Final flag; either side
    EventTurnEnd              EventKind = "turn_end"               // hosted VAD closed the user turn (=> emit last:true prompt)
    EventInterrupted          EventKind = "interrupted"            // user barge-in; adapter already flushed pending output
    EventError                EventKind = "error"
    EventClosed               EventKind = "closed"
)
type Event struct {
    Kind   EventKind
    Role   string // "user" | "assistant" | ""
    Text   string
    Final  bool
    Audio  []byte // s16le PCM at adapter.NegotiatedOutputRate() when Kind==EventAudioChunk
    Err    error
}
type SessionConfig struct {
    Vendor, Model, BaseURL, APIKey string
    SystemInstruction              string
    VoiceID                        string // FROZEN-BY-RESEARCH (Gemini voice name)
}
type Session interface {
    Start(ctx context.Context, cfg SessionConfig) error
    SendAudio(pcm []byte) error // 16kHz s16le mono, 640-byte/20ms chunks (child's native mic framing)
    InjectText(text string, mode InjectMode) error
    Interrupt() error
    Close() error
    NegotiatedOutputRate() int // Hz, set after Start (Gemini Live expected 24000 — confirm in research)
}
type Adapter interface {
    Name() string // registry key, == keysWire omni_vendor value
    NewSession() (Session, error)
}
func Register(a Adapter)            // panics on duplicate name (init-time only)
func Lookup(vendor string) (Adapter, bool)
// Owner: 01-omni-core/01-omni-session-interface.md
// Consumers: 02-gemini-live-adapter/*, 03-child-omni-leg/*
```

### C-O2: C1 keys-line additive omni selectors

Following the `turn_confirm_ms` precedent (internal/daemon/voice_keys.go —
sent always, no omitempty; old child ignores extra fields; an old daemon
line leaves the child on legacy defaults):

```json
{"call_id":"<ccid>","event":"keys", ...,
 "omni_key":"...", "omni_vendor":"gemini", "omni_model":"<live model id>",
 "omni_base_url":"wss://...", "omni_inject_mode":"paraphrase|verbatim",
 "omni_voice_id":"...", "omni_system_instruction":"..."}
```

Empty `omni_vendor` ⇒ cascade leg (today's behavior, byte-identical legacy
when the four new keys carry zero values). Exact model id + base URL come
from the frozen research contract (FROZEN-BY-RESEARCH); OUR-DEFINED field
names above are binding for keysWire (internal/daemon/voice_keys.go:40)
and the child decoder (internal/voicechild/keys.go:33 region).
// Owner: 03-child-omni-leg/01-leg-strategy-switch.md (+01-omni-core/02 for the
// daemon emit side). Consumers: 02-*, 03-*, 06-*

### C-O3: C1 inject frame (daemon → child, director reply on an omni leg)

```json
{"call_id":"<ccid>","event":"inject","text":"<director reply>","mode":"paraphrase"}
```

New `voiceframe` event kind `EventInject = "inject"` + a `Mode` field
(`json:"mode,omitempty"`, additive omitempty convention, Frame struct
internal/voiceframe/frame.go:26-34). An old child ignores the unknown
event; an old daemon never sends it. On an omni-leg call the TalkLoop
emits `inject` INSTEAD of say frames; `Text` remains the transcript
source (R6-of-fillers precedent: audio optimization never forks the
transcript path).
// Owner: 04-director-lane/01-dispatch-to-loop.md
// Consumers: 03-child-omni-leg/02, 06-e2e-suites

### C-O4: hosted-turn → existing prompt-dispatch seam

The child's omni leg converts `EventTurnEnd` + last final user
`EventTranscript` into the SAME `emitPrompt(..., last:true)` path
(pipeline.go:1274 dispatchAggregated / :1340 emitPrompt) that STT finals
use today. No new frame kind for transcripts; turn_confirm aggregation
and the short-final word gate apply to hosted finals UNCHANGED unless the
research contract shows the hosted VAD already aggregates turns (then the
leg sets an already-final flag; decided in 03-child-omni-leg).
// Owner: 03-child-omni-leg/02-prompt-frame-from-hosted-vad.md
// Consumers: daemon (zero changes required), 06-e2e-suites

### C-O5: verbatim injection mechanism (FROZEN-BY-RESEARCH)

Two candidate mechanisms, both to be evaluated by the research leaf,
which MUST quote official Gemini Live docs verbatim (function-declaration
/ toolResponse support, and whether assistant text or audio can be forced):

1. **Native forced-function-call:** declare a tool like
   `read_verbatim(text)` on the Live session; in VERBATIM mode the child
   appends the director text and the model is steered to invoke the tool,
   speaking the argument exactly. Feasibility = open question Q-V1/Q-V2.
2. **Hybrid duck + local TTS:** VERBATIM audio is rendered by the
   existing local qwen3-TTS lane (internal/voicechild/providers
   TTSVendorQwen3 "qwen3" + pcm-stream route, providers/pcmstream.go) and
   injected into the child's audio-out splice while the hosted output is
   ducked/muted (the existing clear/interrupt + played-edge machinery,
   internal/voice/talkloop.go say/clear lanes). Requires an assistant-
   audio-injection or output-ducking primitive — feasibility = Q-V3.

The chosen mechanism (or both, paraphrase-native + verbatim-hybrid)
becomes contract C-O5 in an amendment to this master after CONTRACT_FROZEN.
// Owner: 00-research-gemini-live.md (decision), 02-gemini-live-adapter/03 (impl),
// 03-child-omni-leg/03 (duck path), 04-director-lane/05 (scripted lanes)

### C-O6: audio transport invariants (unchanged, asserted not invented)

- Child mic chunks are ALWAYS L16@16k s16le, 640 bytes / 20 ms regardless
  of leg (internal/voice/AGENTS.md "Sockets (C2)" line 186 region) —
  omni `SendAudio` consumes them verbatim IF the research confirms 16k
  input (expected; else an input resampler hop is added in 02/02).
- Omni output at its native rate (expected 24k) is resampled to the
  child's 16k splice using the injected `Resampler` seam
  (internal/voicechild/clips.go:84 `type Resampler func(src io.Reader,
  inRate, outRate int) (io.ReadCloser, error)`; providers/resample.go:69).
- The playback recorder tee that feeds `$MEEPT_HOME/voice_recordings/*.raw`
  (cmd/meept/voice.go:186, scripts/voice-omni-analyze.py) sees omni audio
  automatically via the existing path — no new recording hook.
// Owner: (existing) — every 03-* leaf asserts these; violation = NEEDS_FIXES.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00-research-gemini-live.md | leaf (GATE) | none | 60K | R (alone) |
| 01 | 01-omni-core/orchestrator.md | branch | 00 (soft: only 01-02 needs posture answers) | — | A |
| 02 | 02-gemini-live-adapter/orchestrator.md | branch | 00 HARD (CONTRACT_FROZEN) | — | B |
| 03 | 03-child-omni-leg/orchestrator.md | branch | 01, 02 | — | B |
| 04 | 04-director-lane/orchestrator.md | branch | 01 (C-O1/C-O3), 00 for mode mechanics | — | C |
| 06 | 06-e2e-suites/orchestrator.md | branch | 01, 02, 03, 04 | — | D |

Branches 05 intentionally not created: telemetry is carried inside the
03 leaves (child.log INFO lines) and 06 gate tests (see Deviations).

## Dispatch Protocol

### Phase 0: Research gate (MANDATORY, before ANY impl dispatch)

Dispatch `00-research-gemini-live.md` (read-only + one doc write). The
leaf must land `docs/research/gemini-live-wire.md` quoting official
docs, and answer Q-V1..Q-V6. Review in-session; then append to master.md:
`CONTRACT_FROZEN: <date> <commit>` and amend C-O5 with the chosen verbatim
mechanism. NO leaf in 02/03/04/06 that codes against Live wire fields may
dispatch before this (TESTS_VALIDATED-style gate).

### Phase 1: Test gates per branch (code branches, before implementation)

Each branch's `00T-gate-tests.md` dispatches first: tests only, RED for
missing implementation. Control agent (orchestrator, main model,
IN-SESSION) validates against the branch's Test Gate matrix; delta
protocol (lesser artifact updated to reflect greater); orchestrator
commits gate tests; branch → TESTS_VALIDATED. Branch 01 may dispatch its
gate in parallel with Phase 0 (its tests only need C-O1, our-defined);
branches 02/03/06 gates wait for CONTRACT_FROZEN.

### Phase 2: Implementation waves

- Wave 1 (parallel): 01-omni-core/01 (interface) + 01/02 (posture hook) —
  file-disjoint.
- Wave 2 (after 01 REVIEWED + FROZEN): 02-adapter/01 → 02 → 03 (sequential
  within branch: all edit internal/voice/omni/gemini).
- Wave 3 (after 02 + gates): 03-child/01 → 02 → 03 (sequential: shared
  hot files internal/voicechild/pipeline.go + omni_leg.go).
- Wave 3b (parallel with wave 3, different files): 04-director/01 → 02 →
  05 (04 leaves share talkloop.go internally — serialize within branch;
  disjoint from 03 except 04/05's duck hook, which consumes 03/03's
  exported seam — dispatch 04/05 after 03/03 is REVIEWED).
- Wave 4: 06-e2e-suites (gate + suite) after 01–04 COMPLETE.

**External-dependency serialization override (sibling tree):**
`docs/plans/20261128-voice-turn-streaming/` (authored same day, sibling
session; dir may not exist yet at authoring time — verify before merge)
edits internal/voicechild/pipeline.go dispatch sites and
internal/voice/talkloop.go say sites — the SAME hot files as 03/01-03 and
04/01/05. Execution-order rule (binding): before dispatching any leaf
that writes pipeline.go or talkloop.go, the worktree must be rebased onto
(or have merged) the turn-streaming tree's landed commits. Composability
guarantee: this tree touches those files ONLY through (a) the leg-strategy
switch (a new dispatch seam in the child — an audio-leg strategy value
selected at keys time, NOT inline `if omni` conditionals threaded through
cascade code paths) and (b) the inject-vs-say routing in the TalkLoop
(reuses the say-emit chokepoint, internal/voice/talkloop.go:799/841). If
turn-streaming moves those sites, the rebase fixes call sites only — no
contract changes.

### Phase 3: Review and commit each child

Review in-session (main model — never a delegated reviewer). Check leaf
spec, contracts, Review Checklist; run tests (`go test -p 2` for full
sweeps; targeted package runs otherwise); the gate-test diff must be
empty (a leaf modifying a committed gate test = automatic NEEDS_FIXES).
Pass: commit leaf files + status REVIEWED. Gaps: re-dispatch with
findings, max 3 cycles, then escalate.

### Phase 4: Integration review

After ALL children REVIEWED: `make build`, `make test` (-p 2), the 06
suite, legacy-parity check (keys line without omni fields byte-identical;
existing voice e2e suites green). Run the line-number corruption grep.
Commit integration changes; set children COMPLETE; merge worktree to main
per the isolation-worktree rule (re-resolve sibling drift at merge).

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (C-O1..C-O6 signatures/shapes exact;
      vendor wire fields only ever taken from docs/research/gemini-live-wire.md)
- [ ] All specified files created/modified at exact paths; ≤3 changed files per leaf
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] Legacy cascade path byte-identical when omni selectors absent
      (keys-line golden + C1 frame golden checks present)
- [ ] Code follows project conventions (pkg/id.Generate, no I/O under
      mutex, nil-guard Set*, wrapped errors, two-value map asserts)
- [ ] No scope creep; no obvious bugs or security issues (API key never
      logged — keys.go redact() pattern reused)
- [ ] No debug artifacts (no prints/TODOs/placeholders)
- [ ] No line-number corruption (`^\s+[0-9]+\|` prefixes) — incl. *.md glob (Pitfall 18)

## Coding Conventions

- **Language/Framework:** Go (repo module `github.com/bhodgens/meept`);
  `github.com/coder/websocket` for client WS (existing precedent,
  providers/stt_deepgram.go:13); JSON5 config; stdlib-only core package.
- **Naming:** exported symbols only at package seams (omni.Session,
  Register/Lookup); unexported elsewhere; vendor strings match
  `providers.TTSVendor*`-style const convention (`omni.VendorGemini = "gemini"`).
- **Imports:** no grouping games; `internal/voice/omni` must NOT import
  internal/llm, internal/config, or any vendor SDK (registry inversion).
- **Error handling:** wrap with `fmt.Errorf("...: %w", err)`; session
  errors surface as EventError (never a panic path); adapter reconnect is
  bounded, then EventClosed with Err.
- **Testing:** new feature e2e in hermetic e2e tier (`//go:build e2e`,
  full sweeps `-p 2` on macOS); unit gate tests allowed where the repo
  precedent exists (voicechild/providers fake-server suites); fakes live
  in `_test.go` fixtures.
- **IDs/time:** `pkg/id.Generate()`, never UnixNano/rand for ids.
- **Formatting tool:** gofmt (pre-commit hooks enforce; run before reporting).

## Requirement Traceability

| Req | Source (owner decision 2026-11-28, verbatim gist) | Plan element (leaf/task/contract) | Verified by |
|-----|----------------------------------------------------|-----------------------------------|-------------|
| R1 | Provider-agnostic core + Gemini Live as FIRST adapter; later OpenAI-Realtime slots in without touching the child pipeline | C-O1 core (01/01), registry Register/Lookup; 02 branch = gemini adapter only | 01/00T registry tests (zero vendor imports in core = build constraint via import whitelist test); 06 suite runs leg through registry |
| R2 | Voice-direction brain = EXISTING employee agent loop (loopTurnRunner / binding.Run); no new director model | 04/01 dispatch-to-loop (unchanged TurnRunner seam, internal/voice/binding.go:110) | 04/00T asserts loopTurnRunner called for omni-leg prompt frames; 06 e2e transcript rows |
| R3 | Two per-turn injection modes: PARAPHRASE (append text) / VERBATIM (spoken exactly); verbatim mechanism resolved by research gate (forced function-call vs hybrid duck+qwen3-TTS); research quotes official docs (Pitfall 21) | C-O3 mode field, C-O5 candidates; 00 leaf Q-V1..V3; 02/03 impl chosen mechanism; 04/02 per-turn config | 00 doc review (verbatim quotes + citations); 02/03 unit tests vs fake Live server; 06 e2e both modes |
| R4 | No extra privacy gate: existing llm data_posture chain applies unchanged; omni leg wires INTO the posture check | 01/02 posture-routing-hook (internal/daemon/voice_keys.go emit + internal/llm/posture.go reuse) | 01/00T posture test doubles: sensitive turn ⇒ omni selectors omitted ⇒ cascade fallback |
| R5 | Hosted server VAD + native interruption authoritative; child RMS gate stays fallback/latency-guard, never double-fires; echo roster RecordSpoken + silence AudioActive keep working | C-O4 (hosted finals), 03/02 prompt-frame, 03/03 duck/interrupt/played edge, rmsRun demotion | 03/00T unit (RMS gate suppressed on omni leg; one interrupt per barge-in); 06 e2e fake-VAD barge-in |
| O1 | (owner shape) keysWire additive omni selectors, byte-identical legacy when absent | C-O2; 03/01 | 03/00T byte-golden of keys line with zero omni values |
| O2 | (owner shape) transcript + telemetry surfaces carry the omni leg (voice.local.transcript rows, event ring kinds, child.log INFO, .raw recordings usable by scripts/voice-omni-analyze.py) | C-O4/C-O6; 03/02/03 INFO lines; 06/01 asserts | 06 e2e: user+assistant transcript rows, EventKindHeard/Said/Daily equivalents present, interrupt latency ms log line |
| O3 | (owner shape) composable with sibling turn-streaming tree via a NEW seam, not inline conditionals | master Dispatch Protocol Phase 2 override; 03/01 strategy switch | Phase-4 integration review + rebase gate in tracking notes |

Silent omission is a defect (canon C1-Trace): every row above has a
plan element AND a verification.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00-research-gemini-live | PENDING | 0 | gate: CONTRACT_FROZEN not yet marked |
| 01-omni-core | PENDING | 0 | |
| 02-gemini-live-adapter | PENDING | 0 | |
| 03-child-omni-leg | PENDING | 0 | pipeline.go hot file — rebase gate vs turn-streaming |
| 04-director-lane | PENDING | 0 | talkloop.go hot file — rebase gate vs turn-streaming |
| 06-e2e-suites | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their branch's
test-gate leaf reaches TESTS_VALIDATED; branches 02/03/04/06 additionally
stay PENDING until master records CONTRACT_FROZEN.

## Integration Test Plan

Commands (isolation worktree, `export MEEPT_HOME=$(mktemp -d)` style
hermetic env as the voice suites already do):

```
go test ./internal/voice/omni/... -count=1                 # core + gemini adapter vs fake Live WS server
go test ./internal/voicechild/... -count=1                 # leg strategy switch + legacy byte-identity goldens
go test ./internal/daemon/ -run 'VoiceKeys|Posture' -count=1
go test -p 2 -tags e2e ./e2e/suites/voice-omni/...         # full omni call lifecycle both modes + barge-in
go test -p 2 -tags e2e ./e2e/suites/voice-local/... ./e2e/suites/voice-bargein/... # cascade regression: MUST stay green
```

Expected: all PASS. Cross-boundary proofs: (1) 06 suite drives a real
child against a fake Live server and a real daemon loop — prompt frames
produce binding.Run turns and inject frames come back; (2) transcript RPC
`voice.local.transcript` shows user+assistant rows for the omni call;
(3) with omni selectors removed, the keys-line golden and cascade suites
are untouched — the legacy leg is byte-identical.

## Test Gate

Per Step 5.5: every code branch carries a 00T gate leaf (01, 02, 03, 04,
06); the 00 research leaf IS the wire-contract gate for vendor fields.
Branch matrices live in each orchestrator's `## Test Gate` section.

| # | Feature (from plan) | Source | Unit gate | E2E gate | Status |
|---|---------------------|--------|-----------|----------|--------|
| F1 | omni core types/registry, zero vendor imports | 01/01 | 01/00T | n/a (covered by F3-F6 e2e) | PENDING |
| F2 | posture admission on omni selectors | 01/02 | 01/00T | 06 suite negative case | PENDING |
| F3 | Gemini Live lifecycle/auth/reconnect | 02/01 | 02/00T | 06 happy path | PENDING |
| F4 | audio in/out + VAD→transcript events | 02/02 | 02/00T | 06 full call | PENDING |
| F5 | injection modes (paraphrase + chosen verbatim) | 02/03 | 02/00T | 06 both modes | PENDING |
| F6 | child leg strategy switch + legacy byte-identity | 03/01 | 03/00T | cascade regression suites | PENDING |
| F7 | hosted finals → last:true prompt frames unchanged | 03/02 | 03/00T | 06 dispatch + transcript rows | PENDING |
| F8 | duck/interrupt/played edge + RMS fallback demotion | 03/03 | 03/00T | 06 fake-VAD barge-in | PENDING |
| F9 | director dispatch to existing loop, mode routing | 04/01 | 04/00T | 06 loop-turn assertions | PENDING |
| F10 | voice config: omni fields, mode default + per-turn override, employee_leg row | 04/02 | 04/00T | 06 config-driven case | PENDING |
| F11 | greeting/filler/silence scripted lines on omni leg | 04/05 | 04/00T | 06 farewell case | PENDING |

Delta protocol on mismatch: update the LESSER artifact (plan vs tests);
coverage converges upward; test deletion needs written rationale.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution —
EXCEPT this master, which is amended once at CONTRACT_FROZEN time to pin
C-O5's chosen mechanism and any research-corrected rates/paths.

## Deviations (from the owner-provided expected tree shape, with reasons)

1. `00-research-gemini-live/` authored as a TOP-LEVEL leaf instead of a
   branch dir: a single-leaf branch doubles docs for no benefit
   (Pitfall 1: don't split what doesn't need splitting).
2. Added `00T-gate-tests.md` to branches 01 and 04 (owner shape listed it
   only for 02/03/06): Step 5.5 makes a test gate mandatory for EVERY
   code branch; 01 and 04 ship Go production code.
3. No `05-telemetry` branch: the owner's telemetry items (child.log INFO
   lines, event-ring kinds, .raw recording usability) are each a few
   lines inside the 03/02, 03/03 leaves that already own those code paths
   (avoids a fourth writer for internal/voicechild/pipeline.go — file
   serialization is the scarcer resource).
4. Number gap 05 kept inside branch 04 (`05-farewell-silence-lane.md`)
   exactly as briefed.

## External Dependencies

- **Sibling tree (coordination, binding):** `docs/plans/20261128-voice-
  turn-streaming/` — same repo, authored 2026-11-28, edits
  internal/voicechild/pipeline.go dispatch sites and internal/voice/
  talkloop.go say sites. Land or rebase against it before dispatching
  03/01-03 or 04/01-05; omni dispatch stays a NEW seam (leg-strategy
  switch + say-chokepoint routing) so the two trees compose (see Dispatch
  Protocol Phase 2 override).
- **Gemini Live API** (google-genai realtime/live): wire contract owned by
  00-research-gemini-live.md → docs/research/gemini-live-wire.md.
- **GOOGLE_API_KEY** via config/models.json5 "google" provider (line 581
  region) — resolved through internal/config expansion + llm provider
  registry conventions; NO new env var (R4/owner fact sheet).

## Open Questions

- Q-V1/Q-V2/Q-V3 (verbatim mechanism) — owned by 00; recorded there,
  answered into C-O5 at CONTRACT_FROZEN.
- Does hosted VAD already aggregate multi-final turns (affects whether
  turn_confirm_ms re-applies child-side on the omni leg)? 00 answers;
  03/02 implements the resolution.
- Gemini Live session validity/idle timeout and reconnect budget — 00
  answers from official docs; 02/01 implements the pinned numbers.

## Notes

- Sizing: 3 files max per leaf, one language each; hot files (pipeline.go,
  talkloop.go, keys.go, frame.go, schema.go) each have exactly ONE owning
  leaf per wave — serialization is encoded in the branch dispatch order.
- Risky integration areas: the played-edge/clear interplay when the
  hybrid-duck verbatim path is chosen (03/03 owns it); the echo roster
  (internal/voice/echo_roster.go:164 RecordSpoken) must be fed from
  HOSTED assistant transcripts, else self-answer loops appear (R5).
- docs/workflows/voice-sidecar.md + internal/voice/AGENTS.md +
  docs/agents/voice-invariants.md must gain an omni-leg section (owned by
  03/01 task 3 + 04/02 doc task) — make agents-check enforces pointers.
