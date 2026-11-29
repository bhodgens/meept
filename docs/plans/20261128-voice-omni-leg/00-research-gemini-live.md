# Gemini Live Wire-Protocol Research Contract — Research Gate Leaf

> **For the implementing agent:** You are the research leaf for this tree.
> Produce ONE document (`docs/research/gemini-live-wire.md`) from official
> Gemini Live API documentation. Write NO Go code, NO tests. Every wire
> field, rate, URL, JSON key, and threshold in your output MUST be a
> verbatim quote from official docs with a URL citation (Pitfall 21 —
> paraphrase-drift is the tree's top risk; this doc is the frozen source
> every other leaf cites). **Do NOT commit** — no `git commit`, no
> `git add`; the orchestrator commits after review.

## Meta

- **Parent:** ../master.md
- **Scope:** The frozen wire contract for Gemini Live (BidiGenerateContent)
  that branches 02/03/04/06 code against; plus the R3 verbatim-mode
  feasibility decision.
- **Dependencies:** none (this leaf gates everything else)
- **Estimated Context:** 60K
- **Concurrency Group:** R (dispatched alone, first)

## Goal

Deliver `docs/research/gemini-live-wire.md` — the single authoritative
source for Gemini Live wire shapes in this repo — and answer Q-V1..Q-V6
so the orchestrator can mark `CONTRACT_FROZEN` in master.md and amend
contract C-O5 with the chosen verbatim mechanism.

## Context

- The repo's WS-client precedent: `internal/voicechild/providers/stt_deepgram.go:13`
  (`github.com/coder/websocket`) — the adapter leaf will use the same lib;
  your job is protocol facts, not code.
- The existing Gemini text-lane config precedent: `config/models.json5:581`
  region (`"google"` provider, `apiKey: ${GOOGLE_API_KEY}`,
  baseURL `https://generativelanguage.googleapis.com/v1beta`). Note in the
  doc whether the Live endpoint derives from the same key/base (it is a
  wss:// endpoint — pin the exact URL format).
- Contracts this feeds: master C-O1 (`NegotiatedOutputRate`), C-O2
  (`omni_model`/`omni_base_url` values), C-O5 (verbatim), C-O6 (rates).

## Verified Anchors

- [docs/plans/20261128-voice-omni-leg/master.md §Interface Contracts] — C-O1..C-O6, FROZEN-BY-RESEARCH markers
- [internal/voicechild/providers/stt_deepgram.go:13] - coder/websocket import - client lib precedent
- [config/models.json5:581-596] - "google" provider block - key resolution precedent

## Interface Contracts (From Parent)

### What This Leaf Exposes

`docs/research/gemini-live-wire.md` containing, each section with verbatim
doc quotes + source URLs:

1. **Endpoint + auth:** exact WSS URL format, API-key transport (query vs
   header), region/version pinning.
2. **Setup turn:** the `setup` message shape (model resource name,
   `generationConfig`/`responseModalities`, `systemInstruction`,
   voice selection field + valid voice id list).
3. **Audio in:** accepted encoding, sample rate, bit depth, chunking
   constraints (`realtime_input` message shape, `media_resolution` if any).
   Confirm 16 kHz s16le mono matches the child's native mic framing
   (master C-O6).
4. **Audio out:** output encoding + sample rate (expected 24 kHz — CONFIRM),
   where it appears in the response message.
5. **Server VAD config surface:** the `realtimeInputConfig`/
   `automaticActivityDetection` field tree — thresholds,
   `speechStartTimeoutMs`/`silenceDurationMs` (quote actual names), and
   `initialSensitivity` if present.
6. **Interruption semantics:** how a user barge-in flushes pending model
   audio (`activityUpdates`/`beforeTurn INTERRUPT`/`turnComplete` —
   quote actual), what the client must do, and whether an explicit client
   interrupt message exists (maps to C-O1 `Interrupt()`).
7. **Transcription events:** `inputTranscription`/`outputTranscription`
   config + where user/assistant transcript deltas land; final vs partial
   semantics.
8. **Function declarations & tool round-trip:** declaring tools in setup,
   receiving `functionCall(s)`, sending `functionResponse` — the exact
   message shapes. REQUIRED for Q-V1/Q-V2.
9. **Context/history:** whether arbitrary text turns can be appended
   mid-session (`clientContent` turns) — REQUIRED for paraphrase mode;
   whether `systemInstruction` can be updated mid-session.
10. **Session lifecycle:** setupComplete signal, keepalive/idle limits,
    error/close codes, reconnect guidance, max session length. BASELINE
    (amendment A4, verified 2026-11-28 — re-verify + quote fully):
    128k context ⇒ ~15 min audio-only sessions, ~10 min connection
    length, goAway notification ~60 s before termination, context
    compression (auto above window, default 80% — recall+latency side
    effects) and session resumption (`SessionResumptionUpdate` handle,
    token valid 2 h, state kept ~10 min after drop) are the vendor's
    documented mitigations
    (https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs,
    https://aistudio.google.com/docs/live-api/best-practices). Master
    C-O8 already pins these; your doc adds the exact field names
    (`goAway`/`timeLeft`, resumption-update shape, compression config
    keys) so leaf 02/04 codes from quotes, not this brief.
11. **Rate limits + cost:** published free/paid RPM & audio-seconds pricing
    for the Live model tier(s); which model id(s) support Live today.
12. **Verbatim answers:** Q-V1..Q-V3 with quotes.

### What This Leaf Consumes

- [C-O1 omni.Session] - the AMENDED (2026-11-28, A1) protocol-agnostic
  event set: EventTurnStart/EventInterimTranscript/EventTurnFinal/
  EventAssistantTranscript/EventInterrupted/EventToolCall/
  EventToolCallCancelled/EventGoAway/EventError + methods Connect, Close,
  SendAudio(pcm16le), AppendTurn(role,text,interrupt), SetVADMode,
  Duck(bool) — the abstraction your facts must be mappable onto; where
  Gemini lacks a semantic, say so (ErrUnsupported degradation).
- [C-O5 candidates] - forced-function-call vs hybrid duck+qwen3-TTS.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Collect official-doc excerpts for sections 1-4, 10-11 | Create: docs/research/gemini-live-wire.md | `grep -c 'https://' docs/research/gemini-live-wire.md` ≥ 8 | n/a (research) | every section has ≥1 quoted block + URL | Given official Gemini Live docs; When extracting endpoint/audio/lifecycle facts; Then each is a verbatim quote with citation |
| T2 | Extract VAD config + interruption + transcription surfaces (sections 5-7) | Modify: docs/research/gemini-live-wire.md | `grep -n 'activityDetection\|INTERRUPT' docs/research/gemini-live-wire.md` | n/a | field names appear in quotes, not paraphrase | Given the realtimeInputConfig docs; When quoting the field tree; Then C-O1 EventTurnStart/End/Interrupted map 1:1 to named fields |
| T3 | Answer Q-V1..Q-V6 in a `## Decisions` section | Modify: docs/research/gemini-live-wire.md | `grep -n 'Q-V' docs/research/gemini-live-wire.md` | n/a | each Q has VERDICT: YES/NO/PARTIAL + quote evidence | Given function-declaration docs; When judging "can the model be forced to speak text EXACTLY"; Then a mechanism verdict with the exact declared schema shape to use |
| T4 | Write the C-O2 pin table: model resource name, output rate, VAD knob defaults | Modify: docs/research/gemini-live-wire.md | `grep -n 'pins for C-O' docs/research/gemini-live-wire.md` | n/a | table exists | Given all sections; When summarizing; Then master.md can amend contracts using ONLY this table |

### Open questions this leaf MUST answer (quote for the finish report):

- **Q-V1:** Can a Gemini Live function declaration force the model to
  speak a given string verbatim (e.g. a `read_aloud(text)` tool whose
  invocation audio reproduces the argument exactly)? Evidence?
- **Q-V2:** If PARTIAL: does function calling interrupt the model's
  natural audio cleanly (no "let me read that:" preamble before the tool
  speech)? What does the docs' interruption/tool flow imply?
- **Q-V3:** Absent native verbatim: is a HYBRID feasible — mute/duck the
  hosted output stream child-side while local qwen3-TTS audio is spliced
  into the same outbound lane (does the protocol require continuous
  `realtime_input` audio or tolerate silence)? Evidence for silence
  tolerance in VAD docs.
- **Q-V4:** Can arbitrary assistant/user text turns be appended mid-session
  (clientContent) so PARAPHRASE mode needs no reconnect?
- **Q-V5:** Does hosted VAD emit one final turn per pause (making child
  turn_confirm aggregation redundant or complementary)?
- **Q-V6:** Which model ids support Live today, at what audio-second price,
  and does the text-lane GOOGLE_API_KEY authorize the Live endpoint?

## Self-Verification Checklist

- [ ] Every wire field name in the doc is inside a blockquote with URL —
      zero invented names (reviewer spot-checks 5 random fields)
- [ ] Sections 1-12 all present; Q-V1..Q-V6 each have a VERDICT line
- [ ] The pin table is sufficient to fill C-O2 `omni_model`/`omni_base_url`
      and C-O6 output rate without re-reading raw docs
- [ ] No Go code, no config edits, no files outside docs/research/
- [ ] Doc cites retrieval date (2026-11-28+) and doc-version notes

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [docs/research/gemini-live-wire.md]
2. **Verdicts:** Q-V1..Q-V6 one-line each + strongest quote per verdict
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Spot-check ≥5 quoted field names against the live official docs URLs
- [ ] Q-V1/Q-V3 verdicts are actionable (a named mechanism for C-O5)
- [ ] Nothing in the doc contradicts master C-O1..C-O6 abstractions; if
      reality forces a change (e.g. input rate ≠ 16k), the doc says so and
      the orchestrator amends master, not this leaf

## Notes

- Docs-only tree role for THIS leaf: cross-reference resolution replaces
  tests. The "integration test" is the orchestrator diffing this doc's pin
  table against master.md FROZEN-BY-RESEARCH markers before writing
  CONTRACT_FROZEN.
- If official docs are paywalled/unfetchable, use the google.ai/gemini-api
  live docs + the google-genai SDK reference docs; NEVER substitute blog
  or third-party paraphrase for a frozen field name.
