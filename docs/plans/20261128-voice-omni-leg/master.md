# Hosted Omni-Model Voice Leg (Provider-Agnostic Core + Gemini Live + Qwen-Omni) — Implementation Orchestrator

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
- **Children:** 6 branch directories + 2 top-level research leaves (see
  Child Document Index; branch 05 + leaf 00b added by amendment A1)
- **Scope:** Add a hosted omni-model (speech-to-speech realtime) leg to the
  voice sidecar: a provider-agnostic Go session core, a Gemini Live adapter
  as the first implementation PLUS a DashScope Qwen-Omni realtime co-target
  (amendment A1, voice cloning), a daemon-side director ROUTER (amendment
  A3), the existing employee agent loop as the
  voice director, two content-injection modes (PARAPHRASE / VERBATIM), and
  hosted server-VAD as the authoritative turn-taking mechanism.

## Goal

Today the voice child runs a cascade: cloud/local STT → daemon employee
loop → TTS (qwen3/openai/piper). This tree adds an ALTERNATIVE leg: a
hosted realtime omni-model WebSocket session carries both directions of
audio, provides server-side VAD turn boundaries and native barge-in,
while the daemon's existing employee agent loop keeps directing content —
tools, sessions, memory, transcripts, reflection all stay exactly where
they are (owner decision R2). TWO vendors are targeted (amendment A1,
2026-11-28): Gemini Live FIRST (R1 unchanged), DashScope Qwen-Omni
realtime as CO-TARGET (voice-cloning retention; `qwen*-omni-flash-
realtime`). The loop's reply is injected into the hosted conversation in
one of two per-turn modes (owner decision R3): PARAPHRASE (append the
direction as a text turn and let the omni model voice it in its own
words) or VERBATIM (the reply must be spoken exactly — mechanism resolved
by the research leaf, candidate mechanisms pinned below). Per hosted
turn-final the daemon-side C-O7 ROUTER (amendment A3) first decides
NATIVE (the hosted model already answered — no loop run) vs DIRECTOR
(run the loop, inject) with a fail-open-to-native classifier default.
Text transcripts are unconditional (C-O9); raw audio retention is config
(C-O10, local default-on preserved). The existing cascade leg must remain
byte-identical when no omni selectors are present.

## Architecture

Provider-agnostic core package `internal/voice/omni` (stdlib-only: session
interface, event types, adapter registry — R1; the event set is
protocol-agnostic per amendment A1, it must NOT presume Gemini's JSON
message names). ADAPTER LOCATION PIN (amendment A2, owner decision
2026-11-28): the OmniSession adapters live CHILD-SIDE —
`cmd/meept-voice` builds them from the keys line via provider factories,
the exact precedent being the STT/TTS factories
(`internal/voicechild/providers`, cmd/meept-voice/main.go:91-103
construction closures, coder/websocket precedent
internal/voicechild/providers/stt_deepgram.go:13). Rationale: the PCM
lanes + resampler seam + clear/gen playback machinery all live in the
child; a daemon-side adapter would need a NEW audio IPC lane. Shared
interface types live in `internal/voice/omni` (importable by child AND
daemon; stdlib-only, the internal/voiceframe posture); adapter
implementations land under `internal/voicechild/providers/` (same import
rules: providers imports voicechild, never the reverse — internal/voice/
AGENTS.md) OR as cmd/meept-voice factory closures — leaf 01/01 states the
final choice with the import-cycle check; branch 02 and 05 land the SAME
placement shape (root arbitrates divergence). The ROUTER and director
stay DAEMON-SIDE (branch 04, C-O7). The child process
(`cmd/meept-voice`, `internal/voicechild`) gains a leg-strategy switch:
per call it runs EITHER the cascade providers (stt+tts, today's path) OR
one omni session (Gemini Live or Qwen-Omni realtime — A1 co-target).
Hosted VAD finals are pushed into the child's EXISTING final-prompt
emission (pipeline.go `dispatchAggregated`, internal/voicechild/pipeline.go:1278)
so the daemon's whole dispatch machinery (turn_confirm aggregation, echo
guards, transcript rows, event ring) runs unchanged (R5). The daemon
routes prompt frames through the C-O7 DIRECTOR ROUTER (amendment A3):
NATIVE outcome = no loop run, bookkeeping only; DIRECTOR outcome = the
existing employee loop `binding.Run`/`loopTurnRunner.Run`
(internal/daemon/voice_employee.go:703) runs and its reply is sent as a
new C1 `inject` frame instead of say-frame TTS. Auth/posture: the vendor
key resolves through the existing provider registry (`config/models.json5`
"google" provider :581, GOOGLE_API_KEY-style expansion; a "dashscope"
row added by 04/02+05 per 00b Q-O7, DASHSCOPE_API_KEY env convention) and
the llm `data_posture` admission chain — NO new env var, NO new config
gate. POSTURE EVALUATION POINT (amendment A5): data_posture clearance is
evaluated at LEG SELECTION (dialing a hosted omni leg at all) and at
DIRECTOR model selection — NOT per spoken turn; hosted models receive
continuous realtime_input, so audio cannot be un-streamed per turn (R10).

## Interface Contracts

Frozen values below are OUR-DEFINED (new seams in this repo). Gemini Live
WIRE values (field names, rates, setup JSON, VAD config keys, function-call
round-trip) are deliberately NOT frozen here — they are produced by the
research leaf into `docs/research/gemini-live-wire.md` and any contract
marked FROZEN-BY-RESEARCH may not be written into code until that doc
lands and master.md marks CONTRACT_FROZEN (Pitfall 21: do not quote vendor
field names from memory or from this brief).

### C-O1: omni.Session (provider-agnostic core) — AMENDED by A1 (2026-11-28)

Amendment A1 (owner decision 2026-11-28, Qwen-Omni co-target): the core
interface must NOT presume Gemini's JSON message names. The event set is
re-pinned as SEMANTIC events; each adapter maps its vendor protocol onto
them (Gemini: `server_content` VAD/activity updates; Qwen:
`input_audio_buffer.speech_started/stopped/committed` — each vendor's
mapping table is frozen in its research doc). The pre-amendment kind
names used in older leaf briefs (EventTurnStart/EventTranscript/
EventTurnEnd) resolve through this table — a dispatched-leaf errata
addendum, never a silent re-read.

```go
// package omni (internal/voice/omni) — stdlib-only, zero vendor imports.
type InjectMode string
const (
    InjectParaphrase InjectMode = "paraphrase" // append text turn; model voices it in its own words
    InjectVerbatim   InjectMode = "verbatim"   // reply must be spoken exactly (mechanism per frozen research contract)
)
type VADMode string
const (
    VADServer    VADMode = "server"    // vendor automatic VAD
    VADSemantic  VADMode = "semantic"  // qwen3.8 semantic_vad class, when the tier supports it
    VADManual    VADMode = "manual"    // push-to-talk: caller commits turns (qwen turn_detection:null)
)
var ErrUnsupported = errors.New("omni: capability not supported by this adapter")
type EventKind string
const (
    EventReady               EventKind = "ready"                // session usable; re-emitted after each successful auto-resume (C-O8)
    EventAudioChunk          EventKind = "audio_chunk"          // model output audio (native rate; see FROZEN-BY-RESEARCH)
    EventTurnStart           EventKind = "turn_start"           // hosted VAD detected user speech
    EventInterimTranscript   EventKind = "interim_transcript"   // streaming user partial (Role user, Final=false)
    EventTurnFinal           EventKind = "turn_final"           // user turn text FINAL (Role user, Text, Final=true) — closes the user turn
    EventAssistantTranscript EventKind = "assistant_transcript" // assistant-side transcript segment (Role assistant; Final=finished per C-O9)
    EventInterrupted         EventKind = "interrupted"          // user barge-in; adapter already flushed pending output
    EventToolCall            EventKind = "tool_call"            // hosted model requests a tool (ID+Name+parsed Args) — C-O7 vendor-native route
    EventToolCallCancelled   EventKind = "tool_call_cancelled"  // vendor cancelled pending tool calls (CancelledIDs)
    EventGoAway              EventKind = "go_away"              // vendor plans to drop the connection; ReconnectBy deadline (C-O8)
    EventError               EventKind = "error"
    EventClosed              EventKind = "closed"
)
type Event struct {
    Kind        EventKind
    Role        string    // "user" | "assistant" | ""
    Text        string
    Final       bool
    Audio       []byte    // s16le PCM at adapter.NegotiatedOutputRate() when Kind==EventAudioChunk
    ID          string    // ToolCall id
    Name        string    // ToolCall tool name
    Args        []byte    // ToolCall arguments (raw JSON; parse is the caller's)
    CancelledIDs []string // ToolCallCancelled
    ReconnectBy int64     // GoAway: unix ms deadline the vendor gave (0 = unknown)
    Err         error
}
type SessionConfig struct {
    Vendor, Model, BaseURL, APIKey string
    SystemInstruction              string
    VoiceID                        string // vendor voice/clone id — FROZEN-BY-RESEARCH per vendor (Gemini preset; qwen clone per Q-O1)
}
type Session interface {
    Connect(ctx context.Context, cfg SessionConfig) error // was Start; same semantics
    SendAudio(pcm16le []byte) error // 16kHz s16le mono, 640-byte/20ms chunks (child's native mic framing); the ADAPTER resamples to its own input rate if its vendor differs (A1)
    AppendTurn(role, text string, interrupt bool) error // mid-session text turn append (paraphrase director line; role explicit per vendor, interrupt=barge-in-now flag where the vendor supports turn_complete semantics)
    InjectText(text string, mode InjectMode) error      // director reply entry (was the pre-amendment single method; each adapter maps mode -> its own frozen shape: paraphrase=AppendTurn-shaped append, verbatim=C-O5 mechanism)
    Interrupt() error
    SetVADMode(m VADMode) error // ErrUnsupported when the tier lacks the mode (graceful-degradation clause)
    Duck(muted bool) error      // output-duck control (hybrid C-O5 path); ErrUnsupported where the vendor has no equivalent — caller degrades to Interrupt()+splice per C-O5
    Close() error
    NegotiatedOutputRate() int // Hz, set after Connect (Gemini Live 24000 confirmed-by-docs; qwen rate frozen by 00b Q-O3)
}
type Adapter interface {
    Name() string // registry key, == keysWire omni_vendor value
    NewSession() (Session, error)
}
func Register(a Adapter)            // panics on duplicate name (init-time only)
func Lookup(vendor string) (Adapter, bool)
// Owner: 01-omni-core/01-omni-session-interface.md
// Consumers: 02-gemini-live-adapter/*, 05-qwen-omni-adapter/*, 03-child-omni-leg/*
// Graceful degradation (A1): a missing capability is ALWAYS ErrUnsupported —
// never a silent no-op. Callers (child leg) probe once post-Connect and log
// `omni capability duck=<bool> semantic_vad=<bool>` (O2 telemetry); behavior
// forks only at the leg seam, never mid-stream.
```

### C-O2: C1 keys-line additive omni selectors — AMENDED by A2/A6 (2026-11-28)

Following the `turn_confirm_ms` precedent (internal/daemon/voice_keys.go —
sent always, no omitempty; old child ignores extra fields; an old daemon
line leaves the child on legacy defaults). The struct's home is verified:
`type keysWire struct` at internal/daemon/voice_keys.go:40 with
`STTKey string json:"stt_key"` / `TTSKey ... json:"tts_key"` at
:43-44 — `omni_key` rides the SAME key-material pattern (A2).

```json
{"call_id":"<ccid>","event":"keys", ...,"stt_key":"...","tts_key":"...",
 "omni_key":"...", "omni_vendor":"gemini|qwen", "omni_model":"<model id>",
 "omni_base_url":"wss://...", "omni_voice":"<preset or clone voice id>",
 "omni_inject_mode":"paraphrase|verbatim",
 "omni_record_audio":false, "omni_system_instruction":"..."}
```

Empty `omni_vendor` ⇒ cascade leg (today's behavior, byte-identical legacy
when the new keys carry zero values). All eight `omni_*` keysWire fields
carry `omitempty` (A8) — a legacy keys line omits them entirely. `omni_record_audio` is the A6
retention flag (hosted-leg default FALSE; the resolved per-employee value
computed daemon-side per C-O10). Field names `omni_vendor/omni_model/
omni_base_url/omni_voice` follow the existing `tts_vendor/...` convention
(voice_keys.go keysWire). Exact model id + base URL come from each
vendor's frozen research contract (Gemini: FROZEN-BY-RESEARCH; Qwen:
FROZEN-BY-RESEARCH-QWEN); OUR-DEFINED field names above are binding for
keysWire (internal/daemon/voice_keys.go:40) and the child decoder
(internal/voicechild/keys.go KeysFrame :32 region).
// Owner: 03-child-omni-leg/01-leg-strategy-switch.md (+01-omni-core/02 for the
// daemon emit side). Consumers: 02-*, 05-*, 03-*, 04-*, 06-*

### C-O7: Director Router (daemon-side) — NEW by A3 (2026-11-28)

Per hosted TURN-FINAL (the C-O4 prompt frame arriving on an omni-leg
call), the daemon decides an OUTCOME before touching the employee loop:

```go
// internal/daemon (voice wiring; owner 04-director-lane/03-router.md)
type omniOutcome int
const (
    omniNative   omniOutcome = iota // DEFAULT: hosted model already answered the user;
                                     // daemon runs NO employee loop for this turn —
                                     // records bookkeeping rows only (transcript user
                                     // row per C-O9, event-ring kinds) and lets the
                                     // hosted session keep the floor.
    omniDirector                   // run the existing employee loop (binding.Run /
                                     // loopTurnRunner.Run, internal/daemon/voice_employee.go:703)
                                     // with the hosted user text, then inject the reply
                                     // per R3 modes (C-O3 inject frame).
)
// config (voice.* — additive VoiceConfig fields, internal/config/schema.go
// VoiceConfig struct :5988; defaults block :5440 region next to
// TurnConfirmMs: 900 at :5446):
//   omni_router: "native" | "director" | "auto"   // default "auto"
//     "director" = always run the loop = pre-amendment tree-3 behavior
//     "auto"     = cheap classifier-first per turn (below)
//   omni_router_timeout_ms: 400                   // hard budget; default 400
// Classifier lane: reuse the existing classifier alias lane
// (internal/config/schema.go:3012 ClassifierModel `classifier_model`,
// agent classifier patterns) with prompt: "does answering this turn
// require tools, memory, or facts the voice model cannot answer?"
// FAIL-OPEN TO NATIVE on timeout OR classifier error — the conversation
// must never stall on the router (mirrors the supervisor fail-open
// posture documented at internal/daemon/voice_keys.go:24).
```

Second route (vendor-native path — STATE it plainly, it is not the
DIRECTOR outcome): when the hosted model itself issues a ToolCall (C-O1
`EventToolCall`), that turn is DIRECTOR-ADJACENT: the daemon executes the
call through the existing tool lane and feeds the result back as a
`toolResponse` to the hosted session via the adapter's frozen vendor
round-trip (Gemini functionResponse / Qwen
`conversation.item.create` + `response.create` — both frozen per vendor).
The employee loop does NOT run for that turn; the hosted model continues
speaking natively with the tool result in-context.

Transcript bookkeeping runs for BOTH outcomes per C-O9/C-O10.
// Owner: 04-director-lane/03-router.md (+ 04/01 flow rewrite)
// Consumers: 03-child-omni-leg (echo/AudioActive R9 clause), 06-e2e-suites

### C-O8: Hosted session-lifecycle contract — NEW by A4 (2026-11-28)

Vendor facts (Gemini side VERIFIED 2026-11-28 from official docs; quoted
verbatim into 02/04's brief):

- https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs —
  "Session context window is limited to 128k tokens."; "Audio-only input
  sessions are limited to 15 minutes."; "Connection length is limited to
  about 10 minutes."; "You'll receive a going away notification about 60
  seconds before the connection ends."; mitigations: "Compress the
  session context window so that the server automatically maintains the
  context size within the limit." / "Resume a session to prevent losing
  conversation context during brief network disconnects or after
  receiving a going away notification."
- https://aistudio.google.com/docs/live-api/best-practices — "Audio
  tokens accumulate at approximately 25 tokens per second."; "Enable
  context window compression ... to extend sessions to an unlimited
  duration."; "Retain the latest resumption token from
  `SessionResumptionUpdate` messages and pass it as the handle when
  reconnecting. Resumption tokens are valid for 2 hours after the last
  session terminates."; "The server sends a GoAway message before
  terminating a connection. Listen for this message and use the
  `timeLeft` field to gracefully wrap up or reconnect before the
  connection closes."; "Use the `generationComplete` message to know
  when the model has finished generating a response."
- Compression side effects (vendor-documented): context compression is
  automatic above the configured window (default trigger 80% per the
  00 pin table), changes verbatim recall of older content, and causes a
  latency spike at the compression point; resumption state is kept
  server-side ~10 min after a drop (00 doc confirms the exact number).

Repo collision (pin it): `voice.max_call_minutes` defaults to 15
(internal/config/schema.go defaults `MaxCallMinutes: 15` at :5431) — an
omni call would hit the vendor wall at the SAME minute. Adapter contract:
(a) enable compression at setup; (b) surface GoAway as C-O1
`EventGoAway(ReconnectBy)` ~60 s ahead; (c) AUTO-RESUME on goAway —
dial a new WS with the retained resumption handle, transparent to the
child (no event-gap, mic audio keeps streaming into the new session);
(d) when resumption is impossible (token expired/invalid): compress-or-
reconnect decision per the vendor docs; fall back to a FRESH session
seeded via `send_client_content` history replay — mid-session
clientContent support is documented for the 3.x tiers
(https://aistudio.google.com/docs/live-api/capabilities: "`send_client_content`
is supported throughout the entire session lifecycle with explicit roles
(`user` or `model`)"); (e) retain only the LATEST resumption token
(valid 2 h per best-practices). Qwen-side equivalents frozen by 00b
Q-O5 (no native goAway/resume mechanism per the WebSocket-access doc —
the adapter implements (b) on its OWN budget and (d)'s fresh-session
replay).
// Owner: 02-gemini-live-adapter/04-session-lifecycle.md (Gemini), 05/01 (qwen mapping)
// Consumers: 03-child-omni-leg (resumed-session continuity), 06 (goAway fake-clock test)

### C-O9: hosted turns ALWAYS produce TEXT transcripts — NEW by A6 (2026-11-28)

Owner clarification 2026-11-28: text transcripts are unconditional for
every hosted turn, both roles, regardless of router outcome (C-O7) and
audio retention (C-O10).

- USER rows: hosted `EventTurnFinal` text rides the existing
  prompt-frame → `AppendTranscript` path (internal/voice/binding.go:313
  — `b.deps.Calls.AppendTranscript(ctx, ccid, TranscriptLine{Role:
  "user", ...})`; interface at internal/voice/binding.go:146). C-O4's
  last:true prompt frame stays the carrier — zero new transcript plumbing.
- ASSISTANT rows: adapter `EventAssistantTranscript` finished-segments
  (Final=true) append the row. Gemini side VERIFIED: output transcription
  is supported — setup config `output_audio_transcription`
  (https://aistudio.google.com/docs/live-api/capabilities: "To enable
  transcription of the model's audio output, send
  `output_audio_transcription` in the setup config."; input side: "To
  enable transcription of the model's audio input, send
  `input_audio_transcription` in setup config."). Ordering rule: the last
  transcript segment arrives BEFORE the generation-complete/interrupted
  signal (https://aistudio.google.com/api-reference/live) — so the
  assistant row commits on the final segment, and an interrupted
  generation commits its partial row suffixed per the flush policy pinned
  in 02/02 (never dropped; the transcript must reflect what the caller
  HEARD). Injected-director turns: the existing Run-turn row (binding.go
  assistant write) is already the source — source field distinguishes.
- Storage shape: `TranscriptLine` (internal/voice/callstore.go:83-87 —
  verified 2026-11-28: `Role string json:"role"` :84, `Text` :85,
  `At time.Time json:"at"` :86) gains an additive `source` json field:

```go
type TranscriptLine struct {
    Role   string    `json:"role"`   // "user" | "assistant"
    Text   string    `json:"text"`
    At     time.Time `json:"at"`
    Source string    `json:"source,omitempty"` // "" = legacy cascade | "cascade" | "omni-native" | "omni-injected"
}
```

  omitempty so existing rows/consumers are byte-identical (old JSON has
  no field; new writes on cascade path may stamp "cascade" or leave ""
  during rollout — leaves choose per-file minimal diff, "" is always
  valid). The CLI transcript mirror `voiceLocalTranscriptResult`
  (cmd/meept/voice.go:2835 — verified) surfaces the field (optional
  print suffix; all UI text lowercase per repo rule).
// Owner: 04-director-lane/03-router.md (both outcomes) + 02/04 + 03/02/03
// Consumers: 06-e2e-suites (row assertions), cmd/meept print

### C-O10: AUDIO retention is CONFIG — NEW by A6 (2026-11-28)

Owner words (2026-11-28): "we don't necessarily want to retain all
audio, only the text transcripts... configurable at the agent level
and/or for local audio". Context: the repo ALREADY records local-leg
calls BY DEFAULT to `~/.meept/voice_recordings` (commit 85bf112bb,
owner-requested that day — cmd/meept/voice.go:172/:179
`localFlags.resolvedRecordDir`, `setupLiveSpeaker` :997 playback tee +
`micTee` :1223). That shipped default-on LOCAL behavior is PRESERVED
(default TRUE); hosted-leg audio defaults OFF.

```json5
// voice.local.record_audio (bool, DEFAULT true): local CLI .raw
//   recording (playback + mic tees) — gates resolvedRecordDir's default;
//   --record DIR / --no-record CLI flags keep precedence (record >
//   resolvedRecordDir > "").
// voice.hosted.record_audio (bool, DEFAULT false): raw audio retention
//   for hosted legs (phone/signal/omni media audio).
// AGENT.md frontmatter: voice_audio_retention: "" | "on" | "off"
//   per-employee override, resolved with the existing row precedence
//   shape (internal/voice/profile.go:90 ResolveProfile — verified:
//   "ttsVoiceOverride > voice.employee_leg[employeeID] > per-leg config
//   (voice.local.*) > provider default"; the retention resolution
//   mirrors this chain; the EmployeeLegConfig pointer-override style is
//   internal/config/schema.go:6497, e.g. `TurnConfirmMs *int` precedent).
```

The resolved boolean rides the keys line as `omni_record_audio` (C-O2,
additive); the recording lane (localsplice/CLI recorder side) reads the
local flag config-side (no wire change for the local leg — it's the CLI
process itself). Text transcripts stay UNCONDITIONAL (C-O9) — retention
gates AUDIO FILES ONLY, never rows.
// Owner: 03-child-omni-leg/04-retention-gate.md (hosted lane) + 04/02 config fields
// Consumers: 06-e2e-suites (retention-off scenario asserts NO .raw + complete rows)

### C-O3: C1 inject frame (daemon → child, director reply on an omni leg)

```json
{"call_id":"<ccid>","event":"inject","text":"<director reply>","mode":"paraphrase","turn_seq":7}
```

New `voiceframe` event kind `EventInject = "inject"` + a `Mode` field
(`json:"mode,omitempty"`, additive omitempty convention, Frame struct
internal/voiceframe/frame.go:26-34) + a `TurnSeq` field (`json:"turn_seq,omitempty"`
— A8 stale-guard, below). An old child ignores the unknown
frame; an old daemon never sends it. STALE-INJECT GUARD (A8, review
finding — closes the double-answer window the router's DIRECTOR verdict
re-opens): a DIRECTOR dispatch runs `binding.Run` for seconds (tools,
memory). If the caller barges in mid-run (C-O1 `EventInterrupted`) or a
newer turn-final arrives, the loop's reply is STALE — speaking it
duplicates the hosted model's fresh answer. Every DIRECTOR dispatch
stamps a monotonically increasing per-call `turn_seq` on its inject
frame; the TalkLoop (daemon-side, 04/01) drops the inject (append the
assistant transcript row anyway, source "omni-injected" — the caller
did not HEAR it, but the transcript must reflect what was generated)
when an interrupt or a newer turn-final superseded the dispatch. The
cascade path's existing clear-latch drop is the precedent; verify the
06 suite's barge-in scenario covers the DIRECTOR-mid-run case.

On an omni-leg call the TalkLoop
emits `inject` INSTEAD of say frames; `Text` remains the transcript
source (R6-of-fillers precedent: audio optimization never forks the
transcript path).

AMENDED by A8 (2026-11-28, review finding): the REVERSE direction needs
the same convention. C-O1 `EventAssistantTranscript` (hosted assistant
speech) must reach the daemon as spoken-text bookkeeping — echo roster
RecordSpoken (internal/voice/echo_roster.go:164) and the C-O9 assistant
transcript row have NO daemon say frame to read on router-NATIVE turns,
and today's frame set (frame.go: setup|prompt|interrupt|end|say|clear|
played|open) carries no child→daemon spoken-text frame. New additive
event kind `EventSaid = "said"`:

```json
{"call_id":"<ccid>","event":"said","text":"<hosted assistant transcript segment>","final":true}
```

`text` = the hosted assistant transcript text; `final:false` permitted
for mid-segment updates (bookkeeping may skip non-final). The child
emits `said` for EVERY hosted assistant finished segment — both router
outcomes (NATIVE: the said-marker IS the spoken record; DIRECTOR: the
inject row already covers the transcript, the said frame feeds only the
echo roster/AudioActive). It rides the same additive omitempty rule as
`inject`: an old daemon ignores the unknown event, a cascade child
never sends it. No new transport — same C1 text socket (the `inject`
precedent).
// Owner: 04-director-lane/01-dispatch-to-loop.md
// Consumers: 03-child-omni-leg/02, 03-child-omni-leg/03 (echo feed), 06-e2e-suites

### C-O4: hosted-turn → existing prompt-dispatch seam

The child's omni leg converts the user-turn closure (amended C-O1:
`EventTurnFinal` — the vendor's turn-end/final-transcript mapping is
frozen per vendor; Gemini `turnEnd`/activityUpdates, Qwen
`input_audio_buffer.committed` + transcription) into the SAME
`emitPrompt(..., last:true)` path (pipeline.go:1278 dispatchAggregated /
keys.go:308 emitPrompt) that STT finals use today. No new frame kind for
transcripts; turn_confirm aggregation and the short-final word gate apply
to hosted finals UNCHANGED unless the research contract shows the hosted
VAD already aggregates turns (then the leg sets an already-final flag;
decided in 03-child-omni-leg). Router hook (A3): the last:true prompt
frame is ALSO the C-O7 router's decision input on omni legs — hosted
finals still ride the C1 prompt frame so echo guards + transcripts + the
router all see them.
// Owner: 03-child-omni-leg/02-prompt-frame-from-hosted-vad.md
// Consumers: daemon router (04/03), 06-e2e-suites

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

**C-O5 RESOLVED by research (amendment A9, 2026-11-29): VERBATIM =
candidate B (hybrid duck + local qwen3-TTS splice).** Q-V1 verdict NO
(no documented mechanism forces verbatim speech; the only "VERBATIM" in
official docs is a transcription mode). Q-V3 verdict YES (realtime
input "can be sent continuously without interruption"; silence excluded
from activity under `TURN_INCLUDES_ONLY_ACTIVITY`). Paraphrase stays
Gemini `send_client_content` native (Q-V4 YES, mid-session, explicit
roles; `systemInstruction` NOT updatable mid-session).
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
  (cmd/meept/voice.go:179, scripts/voice-omni-analyze.py) sees omni audio
  automatically via the existing path — no new recording hook. AMENDED by
  A6: the tee's FILE WRITES become config-gated (C-O10
  voice.hosted.record_audio default false on hosted legs; local CLI
  default stays on) — the PATH and format are unchanged, only the
  gate-condition is new; text transcripts stay unconditional (C-O9).
// Owner: (existing) — every 03-* leaf asserts these; violation = NEEDS_FIXES.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00-research-gemini-live.md | leaf (GATE) | none | 60K | R (with 00b) |
| 00b | 00b-research-qwen-omni.md | leaf (GATE, A1) | none | 60K | R (with 00) |
| 01 | 01-omni-core/orchestrator.md | branch | 00 (soft: only 01-02 needs posture answers) | — | A |
| 02 | 02-gemini-live-adapter/orchestrator.md | branch | 00 HARD (CONTRACT_FROZEN) | — | B |
| 03 | 03-child-omni-leg/orchestrator.md | branch | 01, 02 | — | B |
| 04 | 04-director-lane/orchestrator.md | branch | 01 (C-O1/C-O3/C-O7), 00 for mode mechanics | — | C |
| 05 | 05-qwen-omni-adapter/orchestrator.md | branch (A1) | 00b HARD (CONTRACT_FROZEN_QWEN) + 01 | — | B (parallel with 02) |
| 06 | 06-e2e-suites/orchestrator.md | branch | 01, 02, 03, 04, 05 | — | D |

Branch 05 was "intentionally not created" pre-amendment (telemetry stays
inside the 03 leaves); amendment A1 (2026-11-28) reassigns the number to
the Qwen-Omni adapter co-target.

## Dispatch Protocol

### Phase 0: Research gates (MANDATORY, before ANY impl dispatch)

Dispatch `00-research-gemini-live.md` AND `00b-research-qwen-omni.md`
CONCURRENTLY (A1/A7: disjoint vendors, disjoint docs). Each is read-only
+ one doc write. Leaf 00 must land `docs/research/gemini-live-wire.md`
answering Q-V1..Q-V6; leaf 00b must land
`docs/research/qwen-omni-realtime-wire.md` answering Q-O1..Q-O7. Review
in-session; then append to master.md: `CONTRACT_FROZEN: <date> <commit>`
(00) and `CONTRACT_FROZEN_QWEN: <date> <commit>` (00b) and amend C-O5
with the chosen verbatim mechanism. NO leaf in 02/03/04/06 that codes
against Live wire fields may dispatch before CONTRACT_FROZEN; branch 05
gates on CONTRACT_FROZEN_QWEN ALONE (it needs neither Gemini's contract
nor branch 02 — dispatches after 00b like 02 after 00, A7).

**CONTRACT_FROZEN: 2026-11-29 commit 75414a7bb (leaf 00 reviewed
in-session 2026-11-29: pin table spot-checked against live
ai.google.dev/aistudio.google.com/docs — `gemini-3.8-live` GA confirmed,
16k in / 24k out raw PCM, VAD knob names verified).**
**CONTRACT_FROZEN_QWEN: 2026-11-29 commit 75414a7bb (leaf 00b reviewed
in-session 2026-11-29: pin table spot-checked against live
help.aliyun.com/en/model-studio — `qwen3.8-omni-flash-realtime`,
workspace WSS endpoint, Bearer auth, `semantic_vad`, default voice
`Tina` verified).**

### Phase 1: Test gates per branch (code branches, before implementation)

Each branch's `00T-gate-tests.md` dispatches first: tests only, RED for
missing implementation. Control agent (orchestrator, main model,
IN-SESSION) validates against the branch's Test Gate matrix; delta
protocol (lesser artifact updated to reflect greater); orchestrator
commits gate tests; branch → TESTS_VALIDATED. Branch 01 may dispatch its
gate in parallel with Phase 0 (its tests only need C-O1, our-defined);
branches 02/03/06 gates wait for CONTRACT_FROZEN; branch 05's gate waits
for CONTRACT_FROZEN_QWEN + 01/01 committed (A1/A7).

### Phase 2: Implementation waves

- Wave 1 (parallel): 01-omni-core/01 (interface) + 01/02 (posture hook) —
  file-disjoint.
- Wave 2 (after 01 REVIEWED + FROZEN): 02-adapter/01 → 02 → 03 → 04
  (sequential within branch: all edit the gemini adapter files).
- Wave 2b (parallel with wave 2; after 01 REVIEWED + FROZEN_QWEN):
  05-qwen/01 → 02 → 03 (sequential within branch; 03 BLOCKED-parked
  unless Q-O1 YES). Files disjoint from branch 02 (different vendor
  files; placement pinned A2 — root arbitrates the one shared decision).
- Wave 3 (after 02 + gates): 03-child/01 → 02 → 03 → 04 (sequential:
  shared hot files internal/voicechild/pipeline.go + omni_leg.go; 04 =
  retention gate, A6).
- Wave 3b (parallel with wave 3, different files): 04-director/01 → 02 →
  03 → 05 (04 leaves share talkloop.go internally — serialize within
  branch; 03 = router, A3, dispatches after 04/01 per A7; disjoint from
  03 except 04/05's duck hook, which consumes 03/03's exported seam —
  dispatch 04/05 after 03/03 is REVIEWED).
- Wave 4: 06-e2e-suites (gate + suite) after 01–05 COMPLETE (05
  optional-blocked tolerated ONLY if 05/03 is the sole parked leaf and
  the parity suite runs its gemini-vs-fake-qwen protocol-parity row with
  the clone-hook cases marked SKIPPED-pending — root records it).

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
- [ ] Interface contracts satisfied (C-O1..C-O10 signatures/shapes exact;
      vendor wire fields only ever taken from the owning research doc —
      gemini-live-wire.md / qwen-omni-realtime-wire.md; a qwen adapter
      containing a Gemini field name = boundary leak = NEEDS_FIXES, A1)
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
| R4 | No extra privacy gate: existing llm data_posture chain applies unchanged; omni leg wires INTO the posture check — AMENDED by A5: clearance evaluated at LEG SELECTION + DIRECTOR model selection, NOT per spoken turn (R10) | 01/02 posture-routing-hook (internal/daemon/voice_keys.go emit + internal/llm/posture.go reuse) | 01/00T posture test doubles: sensitive turn ⇒ omni selectors omitted ⇒ cascade fallback |
| R5 | Hosted server VAD + native interruption authoritative; child RMS gate stays fallback/latency-guard, never double-fires; echo roster RecordSpoken + silence AudioActive keep working | C-O4 (hosted finals), 03/02 prompt-frame, 03/03 duck/interrupt/played edge, rmsRun demotion | 03/00T unit (RMS gate suppressed on omni leg; one interrupt per barge-in); 06 e2e fake-VAD barge-in |
| R6 | (A1, owner 2026-11-28) Qwen-Omni realtime is a CO-TARGET alongside Gemini (voice-cloning retention); C-O1 stays protocol-agnostic — the adapter boundary must not presume Gemini JSON names | 00b research leaf, C-O1 amended event set, 05 branch (00T/01/02/03), C-O2 `omni_vendor:"qwen"` value | 05/00T fake-DashScope suite + 06 dual-double protocol-parity row + grep-boundary check (05 orchestrator review) |
| R7 | (A2) adapters live CHILD-SIDE (cmd/meept-voice builds from keys line via provider factories — STT/TTS precedent stt_deepgram.go:13, main.go:91-103); shared types internal/voice/omni (stdlib-only, voiceframe posture); router+director stay daemon-side (04) | master Architecture §ADAPTER LOCATION PIN; 01/01 placement decision + import-cycle check; 03/01 keys decode (omni_key additive, stt_key/tts_key pattern voice_keys.go:43-44) | 01/00T import-whitelist + conformance tests; 05/01 + 02/01 placement statements (root arbitrates divergence); keys byte-golden 03/00T |
| R8 | (A3) per-turn director ROUTER, daemon-side: NATIVE (default; no loop run, bookkeeping only) vs DIRECTOR (run binding.Run, inject per R3) vs config "auto" (classifier-first, 400 ms budget, FAIL-OPEN to NATIVE); hosted ToolCall = vendor-native second route (tool lane + toolResponse back, no loop) | C-O7; 04/03-router.md; 04/01 flow rewrite (dispatch ONLY on DIRECTOR verdicts); config voice.omni_router + voice.omni_router_timeout_ms (schema.go VoiceConfig :5988, defaults :5440 region) | 04/00T router table (native/director/auto/fail-open on timeout+error, ToolCall route); 06 router fail-open test |
| R9 | (A3) a NATIVE outcome produces NO daemon say/inject: the AudioActive silence seam + nudge-timer semantics must stay correct — the child emits a said-equivalent marker for hosted assistant speech so echo_roster RecordSpoken records hosted speech (else echo self-triggering returns); no loop reply awaited to release audio — AMENDED by A8: the marker is the C-O3 `said` frame (EventSaid), pinned, no longer confirm-at-dispatch | C-O1 EventAssistantTranscript → C-O3 said frame → 03/03 echo feed; internal/voice/talkloop.go AudioActive (:291 deps seam, :745 silenceAudioActive) + internal/voice/echo_roster.go:164 RecordSpoken (verified anchors); 03/02 prompt-frame note | 03/00T marker test (hosted assistant final ⇒ said frame emitted, roster gains line, silence nudge deferred during hosted speech); 06 native-turn e2e row |
| R10 | (A5) posture clearance at LEG SELECTION + DIRECTOR model selection, never per spoken turn (continuous realtime_input cannot be un-streamed); mid-call sensitive escalation = OWNER-OPEN-QUESTION (ignore / switch-legs-to-cascade [FUTURE leaf, undefined mid-call handoff] / hangup-with-notice) — NOT frozen | C-O1 amended text + 01/02 brief note; §Open Questions; retention (C-O9/C-O10) is the mitigation of record | 01/00T leg-selection posture case (unchanged R4 table); escalation policy has NO impl leaf by design (owner decision pending) |
| R11 | (A6, owner words: "only the text transcripts... configurable at the agent level and/or for local audio") hosted turns ALWAYS produce TEXT transcripts (user rows via prompt-frame→AppendTranscript; assistant rows via adapter finished-segment transcripts — Gemini output_audio_transcription verified supported); raw AUDIO is config: voice.local.record_audio DEFAULT TRUE (preserves shipped default-on local recording, commit 85bf112bb), voice.hosted.record_audio DEFAULT FALSE; AGENT.md voice_audio_retention ""/on/off per-employee override (ResolveProfile row precedence shape, profile.go:90) | C-O9 (TranscriptLine additive `source` json field, callstore.go:83-87; voiceLocalTranscriptResult mirror cmd/meept/voice.go:2835), C-O10; 03/04-retention-gate.md; 04/02 config tasks | 06 e2e: retention-off hosted-leg scenario asserts NO .raw files + complete transcripts (source values correct); 04/00T rows for both outcomes |
| O1 | (owner shape) keysWire additive omni selectors, byte-identical legacy when absent — AMENDED: `omni_voice` replaces `omni_voice_id` naming to follow tts_voice (A2); `omni_record_audio` additive (A6) | C-O2; 03/01 | 03/00T byte-golden of keys line with zero omni values |
| O2 | (owner shape) transcript + telemetry surfaces carry the omni leg (voice.local.transcript rows, event ring kinds, child.log INFO; .raw recordings usable by scripts/voice-omni-analyze.py WHEN retention enabled per C-O10 — hosted default off, local default on) | C-O4/C-O6/C-O9; 03/02/03 INFO lines; 06/01 asserts | 06 e2e: user+assistant transcript rows (source values), EventKindHeard/Said/Daily equivalents present, interrupt latency ms log line |
| O3 | (owner shape) composable with sibling turn-streaming tree via a NEW seam, not inline conditionals | master Dispatch Protocol Phase 2 override; 03/01 strategy switch | Phase-4 integration review + rebase gate in tracking notes |

Silent omission is a defect (canon C1-Trace): every row above has a
plan element AND a verification.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00-research-gemini-live | REVIEWED | 1 | REVIEWED in-session 2026-11-29 (pin table spot-checked live); CONTRACT_FROZEN @ 75414a7bb; 8 discovered issues recorded (2h-vs-24h token contradiction pinned conservative; no dedicated interrupt msg → Interrupt() = clientContent synthesis) |
| 00b-research-qwen-omni | REVIEWED | 1 | REVIEWED in-session 2026-11-29; CONTRACT_FROZEN_QWEN @ 75414a7bb; Q-O1 YES ⇒ 05/03 UNBLOCKED (caveat: vc_ce7d47c6 non-transferable, enrollment step required); Q-O2 NO ⇒ paraphrase ErrUnsupported on qwen (A9 clause iv) |
| 01-omni-core | REVIEWED | 1 | COMPLETE branch review: 00T @ b5c01ea24, 01/01 @ 72c59e550, 01/02 @ 824066746 (posture gate 5/5 GREEN after orchestrator delta: injectable omniModelRef/omniProvidersConfig/omniSensitiveScanner seams — 04/02 owns the real config source; dead omniLeg/omniDebugPresence removed per U1000; legacy keys goldens byte-identical; full daemon suite green) |
| 02-gemini-live-adapter | REVIEWED | 2 | COMPLETE branch review: 00T @ 8edaa6094; 02/01 @ bd42441e8 (fix cycle 1, 13/13 GREEN + race); 02/02 @ 359de90b0 (assistant-transcript coverage); 02/03 @ 7649d9bea (observation line + independence pins); 02/04 @ 42fa6c023 (doc completion; gate-covers-brief verdict) |
| 03-child-omni-leg | REVIEWED | 2 | COMPLETE branch review: 00T @ 411f9f06d; 03/01 @ 52a3a5810; 03/02 @ f8709d8aa; 03/03 @ 08d0bd4d6 (interrupt/said/inject/splice; session-log repair; ALL 6 gate rows GREEN race-clean); 03/04 @ 3be3d9bc4 (retention gate: tee flag-gated default-off, CLI config gate, F17 rows; T1/T3 audit-verified landed) |
| 04-director-lane | REVIEWED | 2 | COMPLETE branch review: 00T @ 8c5b4ae80; 04/01 @ 16a9cdd5c; 04/02 @ a455c6357; 04/03 @ 9e5c9a4e7; 04/05 @ f82edf68f (farewell drain 2s timer/ctx; T1 routing audit-verified landed; T3 safe-by-construction w/ 03/03 dependency documented; DISCOVERED-06: e2e may want configurable drain window — additive TalkLoopConfig field if needed) |
| 05-qwen-omni-adapter | REVIEWED | 1 | COMPLETE branch review: 00T @ 46154ad01, 05/01 @ 9827e6b96, 05/02 @ 6d08f58ed, 05/03 @ e9c539196 (clone passthrough + loud degrade + capability marker; qwen gate green x2 race-clean; enrollment documented as operator/config action — vc_ce7d47c6 non-transfer caveat recorded) |
| 06-e2e-suites | REVIEWED | 2 | 00T @ 8f7555245; RPC source @ 67be7cace; 06/01 partial @ 8f9176871 (S1-S3+S5); 06/02 partial @ da98a87c2 (S7+S8; tool_response lane end-to-end). MERGED @ b6490fded. POST-MERGE FIX @ 624d9d372: the streaming-say path (landed on main mid-campaign by the turn-streaming tree) bypassed playVerdict, so omni replies never went out as injects — streamSayTurn now routes streamed sentences to sendInject on OmniLeg (every sentence non-final per contract; completion path owns last=true); Run-turn source stamps registered on BOTH legs; omniDedupeSink + suppression runner RETIRED (they dropped the only DIRECTOR row). Core scenarios S1-S3+S5+S7+S8 GREEN on merged main. POST-MERGE GREEN @ this fix: S4 (caller-PCM barge-in) now logs `omni interrupt latency_ms=` at the flush point even when the vendor cancels mid-output with no preceding ACTIVITY_START (fallback origin = interrupted output chain's open time); S6 (dual-boot parity) fixed in three layers — (i) the qwen fake speaks frozen DashScope framing for the same C-O1 scenario, (ii) the parity diff compares C-O1-semantic transcript rows (user final + omni-injected reply), excluding the vendor-capability-gated paraphrase greeting per A9/Q-O2, and (iii) the child omni pump latches the event channel and re-latches only on close (qwen rotates turn-scoped channels; the old `!ok → return` stranded a turn-final or killed the leg — the actual event-ring race). Assertions kept armed; S4/S6 non-vacuity shown by reverting each fix and re-running RED. `MEEPT_E2E_SUITES=voice-omni go test -tags e2e -count=1 ./e2e/suites/voice-omni/` GREEN (~112s, well under 10m). |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their branch's
test-gate leaf reaches TESTS_VALIDATED; branches 02/03/04/06 additionally
stay PENDING until master records CONTRACT_FROZEN; branch 05 stays
PENDING until master records CONTRACT_FROZEN_QWEN (A1 — the two freeze
marks are independent).

## Integration Test Plan

Commands (isolation worktree, `export MEEPT_HOME=$(mktemp -d)` style
hermetic env as the voice suites already do):

```
go test ./internal/voice/omni/... ./internal/voicechild/providers/ -count=1   # core types + gemini adapter (A2 child-side placement) vs fake Live WS server
go test ./internal/voicechild/providers/ -run 'Qwen|FakeDashScope' -count=1  # A1: qwen adapter vs fake DashScope WS
go test ./internal/voicechild/... -count=1                 # leg strategy switch + legacy byte-identity goldens
go test ./internal/daemon/ -run 'VoiceKeys|Posture|OmniRouter' -count=1
go test -p 2 -tags e2e ./e2e/suites/voice-omni/...         # full omni call lifecycle both modes + barge-in + router + retention
go test -p 2 -tags e2e ./e2e/suites/voice-local/... ./e2e/suites/voice-bargein/... # cascade regression: MUST stay green
```

Expected: all PASS. Cross-boundary proofs: (1) 06 suite drives a real
child against a fake Live server and a real daemon loop — prompt frames
reach the C-O7 router; DIRECTOR verdicts produce binding.Run turns and
inject frames come back, NATIVE verdicts produce bookkeeping only;
(2) transcript RPC `voice.local.transcript` shows user+assistant rows
with correct `source` values for the omni call (C-O9); (3) with omni
selectors removed, the keys-line golden and cascade suites are untouched
— the legacy leg is byte-identical; (4) AMENDMENT rows (A7): DUAL-ADAPTER
PARITY — the same scripted scenario runs against BOTH fakes (Gemini +
DashScope) through the identical C-O1 event sequence (protocol
agnosticism proof); ROUTER FAIL-OPEN — classifier timeout/error ⇒ NATIVE,
call never stalls; GOAWAY-RESUME — fake clock advances past goAway →
resumption-handle reconnect observed child-side with no event gap
(02/04); RETENTION-OFF — hosted leg with voice.hosted.record_audio=false
produces NO .raw files while transcripts stay complete (03/04 + 06).

## Test Gate

**Gate CLOSED 2026-12-02 (reconcile closer R-C):** every row below is
COMPLETE. Evidence: the omni core is live (`internal/voice/omni/`); the
voice-omni e2e suite is implemented and green (158 s run verified twice
this campaign; S4/S6 fixed at e09615e1c with red-proofs; the manifest is
registered with 8 scenario rows at 33cbb02f5); the tree merged to main
@ b6490fded; the post-merge streaming-say fix 624d9d372 is recorded in
branch 06's row above. Known caveats stay honest-OPEN in-tree: F14's
clone enrollment is an operator/config action (vc_ce7d47c6 does not
transfer to realtime sessions — A9); paraphrase on qwen legs is
ErrUnsupported per the A9/Q-O2 degradation clause; the A5 mid-call
sensitive-escalation decision remains an owner-open question by design.

Per Step 5.5: every code branch carries a 00T gate leaf (01, 02, 03, 04,
05, 06); the 00 + 00b research leaves ARE the wire-contract gates for
vendor fields (CONTRACT_FROZEN / CONTRACT_FROZEN_QWEN). Branch matrices
live in each orchestrator's `## Test Gate` section.

| # | Feature (from plan) | Source | Unit gate | E2E gate | Status |
|---|---------------------|--------|-----------|----------|--------|
| F1 | omni core types/registry, zero vendor imports | 01/01 | 01/00T | n/a (covered by F3-F6 e2e) | COMPLETE (@ b5c01ea24 gate; live in internal/voice/omni/) |
| F2 | posture admission on omni selectors | 01/02 | 01/00T | 06 suite negative case | COMPLETE (@ 824066746; posture 5/5 GREEN) |
| F3 | Gemini Live lifecycle/auth/reconnect | 02/01 | 02/00T | 06 happy path | COMPLETE (@ bd42441e8; 13/13 + race) |
| F4 | audio in/out + VAD→transcript events | 02/02 | 02/00T | 06 full call | COMPLETE (@ 359de90b0) |
| F5 | injection modes (paraphrase + chosen verbatim) | 02/03 | 02/00T | 06 both modes | COMPLETE (@ 7649d9bea) |
| F6 | child leg strategy switch + legacy byte-identity | 03/01 | 03/00T | cascade regression suites | COMPLETE (@ 52a3a5810; legacy goldens byte-identical) |
| F7 | hosted finals → last:true prompt frames unchanged | 03/02 | 03/00T | 06 dispatch + transcript rows | COMPLETE (@ f8709d8aa) |
| F8 | duck/interrupt/played edge + RMS fallback demotion | 03/03 | 03/00T | 06 fake-VAD barge-in | COMPLETE (@ 08d0bd4d6; 6/6 gate rows GREEN race-clean) |
| F9 | director dispatch to existing loop, mode routing | 04/01 | 04/00T | 06 loop-turn assertions | COMPLETE (@ 16a9cdd5c) |
| F10 | voice config: omni fields, mode default + per-turn override, employee_leg row | 04/02 | 04/00T | 06 config-driven case | COMPLETE (@ a455c6357) |
| F11 | greeting/filler/silence scripted lines on omni leg | 04/05 | 04/00T | 06 farewell case | COMPLETE (@ f82edf68f) |
| F12 | qwen adapter lifecycle/auth/reconnect vs frozen qwen shapes (A1) | 05/01 | 05/00T | 06 dual-double parity | COMPLETE (@ 9827e6b96) |
| F13 | qwen audio/VAD/AppendTurn/ToolCall→C-O1 events (A1/A3) | 05/02 | 05/00T | 06 dual-double parity | COMPLETE (@ 6d08f58ed) |
| F14 | clone-voice hook, gated Q-O1 (A1) | 05/03 | 05/00T clone cases | owner decision | COMPLETE (@ e9c539196; OPEN caveat: enrollment is an operator/config action — vc_ce7d47c6 non-transfer per A9) |
| F15 | director router: native/director/auto + fail-open + ToolCall route (A3) | 04/03 | 04/00T router table | 06 fail-open + native-turn cases | COMPLETE (@ 9e5c9a4e7) |
| F16 | goAway auto-resume + compression + resumption token (A4) | 02/04 | 02/00T lifecycle rows | 06 fake-clock resume test | COMPLETE (@ 42fa6c023) |
| F17 | transcript `source` field + audio retention gates (A6) | 03/04, 04/02 | 03/00T + 04/00T rows | 06 retention-off case (no .raw, rows complete) | COMPLETE (@ 3be3d9bc4) |

Suite-level green: S1-S3+S5+S7+S8 GREEN at the merge (b6490fded) and
again post-fix; S4/S6 GREEN at e09615e1c with non-vacuity red-proofs
(each fix reverted → RED → re-applied → GREEN); manifest registered with
8 scenario rows at 33cbb02f5; post-merge streaming-say interplay fixed
at 624d9d372. `MEEPT_E2E_SUITES=voice-omni go test -tags e2e -count=1
./e2e/suites/voice-omni/` GREEN (~158 s runs, verified twice this
campaign).

Delta protocol on mismatch: update the LESSER artifact (plan vs tests);
coverage converges upward; test deletion needs written rationale.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution —
EXCEPT this master, which is amended at CONTRACT_FROZEN time to pin
C-O5's chosen mechanism and any research-corrected rates/paths (and at
CONTRACT_FROZEN_QWEN time for the qwen equivalents, A1). This tree
carries a standing AMENDED state as of 2026-11-28 (A1-A7) — no impl leaf
has dispatched yet (tracking table: all PENDING), so no dispatched-leaf
freeze was broken by this amendment.

## Requirement Traceability Notes

Silent omission is a defect (canon C1-Trace): every R/O row has a plan
element AND a verification. R6-R11 arrive with amendment A1-A7 (2026-11-28).

## Amendment Changelog

> Pre-dispatch review amendment A8 (2026-11-28) rides the changelog below.
> A1's original row carried a `sha: (this commit)` placeholder; backfilled
> 2026-11-29: A8 landed as main commit `78f86bcd9`.

| # | Date | Amendment | Docs touched |
|---|------|-----------|--------------|
| A1 | 2026-11-28 | DUAL ADAPTER TARGET: DashScope Qwen-Omni realtime (`qwen*-omni-flash-realtime` family; owner words "e.g. qwen 3.8 omni flash realtime") becomes a CO-TARGET alongside Gemini Live, specifically to retain voice cloning; Gemini stays FIRST adapter (R1 unchanged). New research gate leaf 00b (docs/research/qwen-omni-realtime-wire.md, CONTRACT_FROZEN_QWEN mark, Q-O1 clone verdict gates 05/03 — NO/PARTIAL ⇒ BLOCKED-park with owner options preset/hybrid-clone-vc_ce7d47c6/Gemini-only, never a silent pick); C-O1 re-pinned protocol-agnostic (semantic event set, ErrUnsupported degradation clause); new branch 05-qwen-omni-adapter (orchestrator + 00T/01/02/03); 06 gains the dual-double protocol-parity scenario. sha: (this commit) | master, 00b (new), 05/* (new), 06/* |
| A2 | 2026-11-28 | ADAPTER LOCATION PIN: adapters are CHILD-SIDE (cmd/meept-voice provider-factory construction from the keys line — STT/TTS precedent internal/voicechild/providers + main.go:91-103, stt_deepgram.go:13; PCM lanes/resampler/playback live in the child — a daemon-side adapter would need a new audio IPC lane). Router + director stay daemon-side (04). Shared types internal/voice/omni stdlib-only (voiceframe posture); impl placement providers/ vs cmd factories decided in 01/01 with import-cycle check (providers imports voicechild, never the reverse — internal/voice/AGENTS.md). keysWire additive omni selectors incl. new omni_key (stt_key/tts_key pattern, voice_keys.go:43-44); omni_voice follows tts_voice naming. | master, 01/01, 03/01 |
| A3 | 2026-11-28 | DIRECTOR ROUTER (C-O7, daemon-side, per hosted turn-final): outcomes NATIVE (default — hosted model answered; NO loop run; bookkeeping rows only) vs DIRECTOR (existing binding.Run with hosted text, inject per R3). config voice.omni_router "native"/"director"/"auto"(default) + voice.omni_router_timeout_ms default 400; auto = classifier-first (existing classifier alias lane, schema.go:3012 ClassifierModel) FAIL-OPEN to NATIVE on timeout/error (supervisor fail-open posture, voice_keys.go:24). Hosted ToolCall = vendor-native second route (tool lane + toolResponse back, no loop). New leaf 04/03-router.md; 04/01 flow rewrite (dispatch ONLY on DIRECTOR); R9: NATIVE turn emits no say — child said-equivalent marker feeds echo_roster RecordSpoken (echo_roster.go:164) + AudioActive seam (talkloop.go:291/:745) so nudge semantics hold. | master, 04/* , 03/02, 03/03 |
| A4 | 2026-11-28 | SESSION LIFECYCLE CONTRACT (C-O8) with VERIFIED Gemini facts (firebase limits-and-specs: 128k ctx ≈ 15 min audio-only, ~10 min connection, goAway ~60 s ahead; aistudio best-practices: ~25 audio tokens/s, compression auto ≥80% window w/ recall+latency effects, SessionResumptionUpdate token valid 2 h, ~10 min server-side resume state): adapter auto-resumes on goAway; fresh-session fallback seeded via send_client_content history (capabilities doc, 3.x tiers). Repo collision pinned: voice.max_call_minutes default 15 (schema.go:5431) == vendor wall. New leaf 02/04-session-lifecycle.md + 02/00T coverage rows. | master, 02/* |
| A5 | 2026-11-28 | POSTURE AT LEG SELECTION (R10): data_posture clearance evaluated at LEG SELECTION + DIRECTOR model selection, NOT per spoken turn (continuous realtime_input — audio cannot be un-streamed per turn). Mid-call sensitive escalation = OWNER-OPEN-QUESTION (ignore / switch-legs-to-cascade [FUTURE leaf — mid-call handoff undefined] / hangup-with-notice) — NOT frozen; retention (A6) is the mitigation of record. Note in 01/02 brief + master Open Questions. | master, 01/02 |
| A6 | 2026-11-28 | TRANSCRIPTS ALWAYS TEXT + AUDIO RETENTION CONFIG (C-O9/C-O10): hosted turns always append transcript rows (user via prompt-frame→AppendTranscript binding.go:313; assistant via adapter finished transcript segments — Gemini output_audio_transcription verified supported, capabilities doc; segment-before-generationComplete ordering per api-reference/live; TranscriptLine gains additive `source` omitempty json field, callstore.go:83-87, voiceLocalTranscriptResult mirror cmd/meept/voice.go:2835). Raw audio: voice.local.record_audio DEFAULT TRUE (preserves shipped default-on local recording, commit 85bf112bb, cmd/meept/voice.go:172/:179), voice.hosted.record_audio DEFAULT FALSE; AGENT.md voice_audio_retention ""/on/off per-employee (ResolveProfile row-precedence shape, profile.go:90). New leaf 03/04-retention-gate.md; 04/02 config tasks. Owner words: "we don't necessarily want to retain all audio, only the text transcripts... configurable at the agent level and/or for local audio". | master, 03/04 (new), 04/02, 06/* |
| A7 | 2026-11-28 | TRACEABILITY/BOOKKEEPING: master Requirement Traceability gains R6-R11 rows; Completion Tracking Table gains 00b + branch 05 + new leaves (all PENDING); Dispatch Protocol waves updated (00 ∥ 00b gates; 05 after 00b like 02 after 00; 04/03 after 04/01); Integration Test Plan gains dual-adapter parity, router fail-open, goAway-resume (fake clock), retention-off rows; Test Gate matrix gains F12-F17. | master, all tracking tables |
| A8 | 2026-11-28 | PRE-DISPATCH REVIEW CORRECTIONS (plan review, no leaf dispatched, no freeze broken): (1) C-O3 gains the additive child→daemon `said` frame (EventSaid) — the R9 said-equivalent marker previously said "confirm exact frame at dispatch", but no existing frame carries spoken text child→daemon; NATIVE turns need it for RecordSpoken + the C-O9 assistant row (03/03 brief + checklist reworded to the inject additive-frame precedent). (2) C-O3 inject gains `turn_seq` + the STALE-INJECT GUARD — a barge-in or newer turn-final during an in-flight DIRECTOR `binding.Run` must drop the stale reply (transcript row still appended, source omni-injected); 04/01 task + 06 barge-in coverage. (3) C-O2 pins all eight omni_* keysWire fields `omitempty`. (4) Integration Test Plan gemini-adapter test path corrected to include internal/voicechild/providers/ (A2 child-side placement; internal/voice/omni is stdlib-only shared types). (5) 06/01 T1 + 06/00T T2 `.raw` non-empty assertions scoped to a harness config with voice.hosted.record_audio=true (C-O10 default false made them red at integration as written). (6) C-O1 EventReady re-emits after auto-resume (C-O8 interlock). (7) Line-pin drift fixed: pipeline.go dispatchAggregated :1274→:1278, schema.go TurnConfirmMs default :5447→:5446, voice.go resolvedRecordDir :175/:186→:172/:179 (verified 2026-11-28). (8) Meta children count 7→6 branch dirs. | master, 03/03, 04/01, 06/00T, 06/01 |
| A9 | 2026-11-29 | RESEARCH GATES FROZEN + C-O5 RESOLVED: both research leaves REVIEWED in-session (spot-checked against live official docs; contracts committed 75414a7bb). CONTRACT_FROZEN + CONTRACT_FROZEN_QWEN marked in Dispatch Protocol Phase 0. Pin tables: gemini-3.8-live (16k in / 24k out raw PCM, VAD knobs start/end_of_speech_sensitivity + prefix_padding_ms + silence_duration_ms; the brief's guessed speechStartTimeoutMs/initialSensitivity DO NOT EXIST), qwen3.8-omni-flash-realtime (24k PCM out, workspace-scoped Beijing WSS, Bearer DASHSCOPE_API_KEY, semantic_vad, ASR qwen3-asr-flash-realtime on by default). CONTRACT CONSEQUENCES (binding): (i) C-O5 VERBATIM = hybrid duck + qwen3-TTS splice (Q-V1 NO — no verbatim speech mechanism); paraphrase = send_client_content native (Q-V4 YES; systemInstruction NOT updatable mid-session). (ii) C-O1 Interrupt() on Gemini = adapter synthesis via clientContent turn_complete:true (no dedicated interrupt message; turn_complete=true unconditionally interrupts generation per capabilities doc). (iii) Assistant transcript bookkeeping keys on generationComplete/outputTranscription (discovered issue 5: turnComplete divergence under async reasoning). (iv) QWEN DEGRADATION CLAUSE (Q-O2 NO): conversation.item.create is documented ONLY for function_call_output/mcp_approval_response — AppendTurn paraphrase is ErrUnsupported on qwen legs; router must never emit DIRECTOR+paraphrase on a qwen leg (config error at leg selection); tool_call_cancelled + go_away are Gemini-only semantics (adapter returns ErrUnsupported; C-O8 auto-resume on qwen = reconnect-by-rebuild per 00b Q-O5). (v) Q-O1 VERDICT YES: realtime sessions accept enrolled clone voices (enroll via qwen-voice-enrollment with target_model, pass as voice in session.update) — leaf 05/03 UNBLOCKED; CRITICAL CAVEAT: existing qwen3-TTS clone vc_ce7d47c6 does NOT transfer to realtime sessions; 05/03 must add an enrollment/config-provision step. Resumption-token validity pinned conservative 2h (official-vs-official contradiction 2h vs 24h, discovered issue 1). | master, docs/research/gemini-live-wire.md, docs/research/qwen-omni-realtime-wire.md |

## Deviations (from the owner-provided expected tree shape, with reasons)

1. `00-research-gemini-live/` authored as a TOP-LEVEL leaf instead of a
   branch dir: a single-leaf branch doubles docs for no benefit
   (Pitfall 1: don't split what doesn't need splitting). `00b-research-
   qwen-omni.md` follows the same shape (A1).
2. Added `00T-gate-tests.md` to branches 01 and 04 (owner shape listed it
   only for 02/03/06): Step 5.5 makes a test gate mandatory for EVERY
   code branch; 01 and 04 ship Go production code.
3. (Pre-amendment, SUPERSEDED by A1:) No `05-telemetry` branch was
   created — telemetry items ride the 03 leaves. Amendment A1
   (2026-11-28) reassigns number 05 to `05-qwen-omni-adapter/`; telemetry
   still rides the 03 leaves.
4. Number gap inside branch 04 (`05-farewell-silence-lane.md`) kept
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
- **Qwen-Omni Realtime API** (Alibaba Cloud Model Studio / DashScope,
  amendment A1): wire contract owned by 00b-research-qwen-omni.md →
  docs/research/qwen-omni-realtime-wire.md; prior repo measurement:
  docs/research/2026-10-28-uptractor-unified-speech-to-speech.md:14-16
  ("only the cloud DashScope Realtime API (~702ms) is fast").
- **GOOGLE_API_KEY** via config/models.json5 "google" provider (line 581
  region) — resolved through internal/config expansion + llm provider
  registry conventions; NO new env var (R4/owner fact sheet).
- **DASHSCOPE_API_KEY** (A1): the vendor's own documented env convention
  (help.aliyun.com realtime access docs); a "dashscope" provider row is
  ADDED to config/models.json5 by 04/02 + 05 following the existing
  ${ENV}-expansion style ("openai" :569 / "google" :581) — no bespoke
  key plumbing.

## Open Questions

- Q-V1/Q-V2/Q-V3 (verbatim mechanism) — owned by 00; recorded there,
  answered into C-O5 at CONTRACT_FROZEN.
- Q-O1 (A1, OWNER DECISION REQUIRED if 00b verdict ≠ YES): can a
  Qwen-Omni realtime conversation use a CLONE voice enrolled via
  DashScope voice cloning? Options on the table: preset voice (Tina et
  al.) / hybrid-clone via the existing local qwen3-TTS `vc_ce7d47c6`
  lane (C-O5 candidate B machinery) / Gemini-only for clone work. Leaf
  05/03 is BLOCKED-parked until the owner rules — do NOT silently pick.
- Q-O2..Q-O7 (qwen protocol facts) — owned by 00b, answered into
  C-O1/C-O7/C-O8/C-O9 mappings at CONTRACT_FROZEN_QWEN.
- Does hosted VAD already aggregate multi-final turns (affects whether
  turn_confirm_ms re-applies child-side on the omni leg)? 00 answers;
  03/02 implements the resolution.
- Gemini Live session validity/idle timeout and reconnect budget — 00
  answers from official docs; 02/01 + 02/04 implement the pinned numbers
  (A4 baseline verified: 128k ctx / 15 min / ~10 min conn / 60 s goAway).
- A5 MID-CALL SENSITIVE ESCALATION (owner decision pending, do NOT
  freeze): when a sensitive utterance arrives mid-call on an admitted
  hosted leg, options are (a) ignore — accept the exposure window,
  (b) switch-legs to cascade mid-call — needs a defined handoff, marked
  FUTURE leaf, (c) hangup-with-notice. C-O10 retention is the mitigation
  of record.
- Adapter placement final choice (A2): internal/voicechild/providers/ vs
  cmd/meept-voice factory closures — 01/01 decides with the import-cycle
  check; branches 02 and 05 must land the SAME shape (root arbitrates).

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
