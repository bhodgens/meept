# Qwen-Omni Realtime Wire-Protocol Research Contract — Research Gate Leaf (A1)

> **For the implementing agent:** You are the second research leaf for this
> tree (amendment A1, owner decision 2026-11-28: Alibaba Qwen-Omni realtime
> is a CO-TARGET alongside Gemini Live, specifically to retain voice
> cloning). Produce ONE document (`docs/research/qwen-omni-realtime-wire.md`)
> from official Alibaba Cloud Model Studio (DashScope) documentation.
> Write NO Go code, NO tests. Every wire field, rate, URL, model id, JSON
> key, and threshold in your output MUST be a verbatim quote from official
> docs with a URL citation (Pitfall 21 — this doc is the frozen source
> branch 05 codes against). **Do NOT commit** — no `git commit`, no
> `git add`; the orchestrator commits after review.

## Meta

- **Parent:** ../master.md
- **Scope:** The frozen wire contract for DashScope Qwen-Omni realtime
  (the `qwen*-omni-flash-realtime` family) that branches 05/03/06 code
  against; plus the Q-O1 voice-clone verdict that gates 05/03.
- **Dependencies:** none (sibling of 00-research-gemini-live.md;
  dispatchable CONCURRENTLY with leaf 00 — different vendor, disjoint doc)
- **Estimated Context:** 60K
- **Concurrency Group:** R (dispatched with 00, first wave)

## Goal

Deliver `docs/research/qwen-omni-realtime-wire.md` — the single
authoritative source for Qwen-Omni realtime wire shapes in this repo — and
answer Q-O1..Q-O7 so the orchestrator can mark `CONTRACT_FROZEN_QWEN` in
master.md (a SEPARATE mark from `CONTRACT_FROZEN`; branch 05's gate waits
on it) and so the Q-O1 verdict either unblocks or BLOCKED-parks leaf
05/03 (voice-clone hook).

## Context

- Why Qwen at all (owner, 2026-11-28): voice CLONING. The repo's live TTS
  clone lane is qwen3-TTS voice id `vc_ce7d47c6`
  (internal/voice/AGENTS.md:29 — "The clone reference still resolves
  server-side by voice id (`vc_ce7d47c6`)"; docs/research/realtime-tts-options.md
  §Baseline, `socrates:8001`). Gemini Live offers 30 preset HD voices and
  no clone path the tree knows of (leaf 00 confirms/denies); Qwen-Omni
  official docs advertise voice cloning explicitly — see the pre-research
  evidence below; whether a CLONE voice works IN A REALTIME session is
  exactly Q-O1.
- Pre-research evidence (recorded 2026-11-28 from official docs; your job
  is to RE-VERIFY and quote fully, not to trust this brief):
  - Model ids EXIST today (do NOT invent others):
    `https://help.aliyun.com/en/model-studio/realtime` — "Use
    Qwen3.8-Omni-Flash-Realtime for real-time audio/video conversations";
    "Voices and voice cloning: The default voice is `Tina`. See the voice
    list for available voices and previews, and Voice cloning for using a
    custom voice." The owner's phrase "qwen 3.8 omni flash realtime" maps
    to `qwen3.8-omni-flash-realtime`; `qwen3.5-omni-flash-realtime` and
    `qwen3.5-omni-plus-realtime` also exist per
    `https://help.aliyun.com/en/model-studio/omni-realtime-websocket-access`
    ("The example model is `qwen3.8-omni-flash-realtime`; configurations
    for `qwen3.5-omni-plus-realtime` and `qwen3.5-omni-flash-realtime` can
    be found in the event reference. Parameters for legacy models
    `qwen3-omni-flash-realtime-2025-09-15` are detailed in Python SDK.").
  - Transport is WebSocket (OpenAI-Realtime-shaped event names):
    same URL — "WebSocket
    `wss://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime?model=qwen3.8-omni-flash-realtime`";
    auth "Set `Authorization: Bearer <API_KEY>` in the WebSocket handshake
    request header", `DASHSCOPE_API_KEY` env-var convention per
    `https://help.aliyun.com/en/model-studio/realtime` ("`DASHSCOPE_API_KEY`
    is the API key from Model Studio").
  - Audio: `https://help.aliyun.com/en/model-studio/client-events` —
    input `format` "pcm (default, mono 16-bit raw PCM)", `sample_rate`
    "`16000` (default)"; output rate/format = your section 4 to verify.
  - Latency anchor already in-repo:
    `docs/research/2026-10-28-uptractor-unified-speech-to-speech.md:14-16`
    — "Qwen3-Omni-30B-A3B fully local: ~145.7s time-to-first-audio; only
    the cloud DashScope Realtime API (~702ms) is fast." Cite it as the
    repo's prior measurement.
- DashScope is NOT yet a provider in `config/models.json5` (verified
  2026-11-28: no `dashscope` key; qwen text entries exist under other
  providers' aliases, :510 region "qwen2.5-coder"). Whether to add a
  "dashscope" provider row (env convention `apiKey: "${DASHSCOPE_API_KEY}"`,
  mirroring "google" :581 / "openai" :569 style) is part of your
  auth-convention section; the models.json5 row itself is branch 04/02 +
  05's implementation work, not this leaf's.
- Contracts this feeds: master C-O1 (protocol-agnostic event set — map
  Qwen's real event names ONTO it and report any semantic gap), C-O2
  (`omni_vendor`/`omni_model`/`omni_base_url` values), C-O7 (router — the
  vendor-native ToolCall round-trip route), C-O8 (session lifecycle —
  Qwen duration caps / reconnect / resume equivalents), C-O9 (transcripts
  — server-side input/output transcription events), C-O10 (n/a here), and
  the Q-O1 gate for 05/03.

## Verified Anchors

- [docs/plans/20261128-voice-omni-leg/master.md §Interface Contracts] - C-O1..C-O10, CONTRACT_FROZEN_QWEN marker
- [internal/voice/AGENTS.md:29] - vc_ce7d47c6 clone voice id - the owner's reason for targeting qwen
- [docs/research/2026-10-28-uptractor-unified-speech-to-speech.md:14-16] - DashScope Realtime ~702ms prior measurement
- [config/models.json5:569,581] - apiKey env-expansion provider-row convention to mirror

## Interface Contracts (From Parent)

### What This Leaf Exposes

`docs/research/qwen-omni-realtime-wire.md` containing, each section with
verbatim doc quotes + source URLs:

1. **Endpoint + auth:** exact WSS URL formats (workspace-specific domain
   for 3.8 vs legacy dashscope.aliyuncs.com / dashscope-intl domains),
   region pinning (Beijing vs Singapore), API-key transport (handshake
   header per the brief above — confirm and quote), `X-DashScope-WorkSpace`
   / `X-DashScope-DataInspection` headers' applicability, temporary-API-key
   guidance.
2. **Session configuration:** the `session.update` shape after
   `session.created` (quote the flow: "Send `session.update` after
   establishing the connection and receiving `session.created`. Send input
   only after receiving `session.updated` confirmation"), `modalities`
   values, `voice` selection + default (`Tina`), field-level differences
   between qwen3.8 and qwen3.5 (client-events doc: "field levels" warning).
3. **Audio in:** format/`sample_rate`/`sample_format` (s16le)/channels —
   confirm the child's 16k s16le mono 640B/20ms framing passes through
   WITHOUT resampling (master C-O6); `input_audio_buffer.append` shape.
4. **Audio out:** output encoding + sample rate + where audio arrives
   (response output item events / `response.audio.delta` equivalents) —
   CONFIRM the rate (Gemini is 24k; do NOT assume symmetry).
5. **Turn detection / VAD:** `turn_detection` values (`server_vad`; 3.8's
   `semantic_vad` — "supports `semantic_vad`, which filters out
   backchannel speech and background noise"), the event sequence
   (`input_audio_buffer.speech_started` / `.speech_stopped` / `.committed`
   / `conversation.item.created` — quote), Manual mode (`turn_detection:
   null` + `input_audio_buffer.commit` + `response.create`).
6. **Interruption semantics:** how a user barge-in flushes pending model
   audio, whether an explicit client interrupt/cancel event exists (maps
   to C-O1 `Interrupt()`), and the interaction with `semantic_vad`.
7. **Transcription events:** server-side input/output transcript event
   names + final-vs-delta semantics (maps to C-O1
   `EventUserTurnFinal`/`EventAssistantTranscript`; REQUIRED for C-O9 —
   quote them).
8. **Function calling:** the full round-trip shape — `response.function_call_arguments.delta`
   / `.done`, client `conversation.item.create` (tool result) +
   `response.create` — quoted verbatim; REQUIRED for C-O7's vendor-native
   ToolCall route; also whether tool calls interleave with server VAD
   cleanly.
9. **Session lifecycle:** duration caps, token limits (client-events doc
   quotes "The total input token limit is 196608" for qwen3.8 — verify
   context), idle behavior, reconnect/resume equivalents (is there a
   goAway/resumption-token mechanism like Gemini's, or must the client
   rebuild history?) — maps to C-O8.
10. **Voice cloning (Q-O1):** DashScope voice-enrollment/voice-design/
    voice-cloning APIs: can a clone (or enrolled custom voice) be used as
    the `voice` value in a REALTIME omni session (vs only in
    non-realtime TTS)? Quote the exact enrollment API, the voice-id shape,
    and the realtime voice-list statement. This is the owner's stated
    reason for targeting Qwen — the answer decides leaf 05/03.
11. **Verdicts:** Q-O1..Q-O7 with quotes.
12. **Pin table:** "pins for C-O" section mirroring leaf 00's T4 — model
    id(s), endpoint, auth header, input/output rates, VAD defaults, tool
    round-trip names, transcription event names.

### What This Leaf Consumes

- [C-O1 omni.Session] - the PROTOCOL-AGNOSTIC event set (A1 amendment):
  your facts must be mappable onto EventUserTurnStart/InterimTranscript/
  UserTurnFinal/AssistantTranscript/Interrupted/ToolCall/
  ToolCallCancelled/GoAway/Error + AudioChunk; where Qwen lacks or
  exceeds a semantic (e.g. no GoAway equivalent), say so explicitly —
  that becomes the graceful-degradation clause in branch 05's brief, NOT
  a silent omission.
- [C-O7 router] - the vendor-native ToolCall path must be expressible on
  this protocol.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Collect official-doc excerpts for sections 1-4, 9 | Create: docs/research/qwen-omni-realtime-wire.md | `grep -c 'help.aliyun.com' docs/research/qwen-omni-realtime-wire.md` ≥ 5 | n/a (research) | every section has ≥1 quoted block + URL | Given official Model Studio docs; When extracting endpoint/audio/lifecycle facts; Then each is a verbatim quote with citation |
| T2 | Extract VAD + interruption + transcription + function-call surfaces (sections 5-8) | Modify: docs/research/qwen-omni-realtime-wire.md | `grep -n 'input_audio_buffer\\|function_call_arguments' docs/research/qwen-omni-realtime-wire.md` | n/a | event names appear in quotes, not paraphrase | Given the client/server event reference; When quoting the event tree; Then C-O1 semantic events map 1:1 or the gap is stated |
| T3 | Answer Q-O1..Q-O7 in a `## Decisions` section | Modify: docs/research/qwen-omni-realtime-wire.md | `grep -n 'Q-O' docs/research/qwen-omni-realtime-wire.md` | n/a | each Q has VERDICT: YES/NO/PARTIAL + quote evidence | Given the voice-cloning docs; When judging "can a realtime omni session speak with a cloned voice"; Then a verdict with the exact enrollment→realtime hookup quoted or its absence proven |
| T4 | Write the pin table (section 12) for C-O2/C-O5/C-O7/C-O8/C-O9 | Modify: docs/research/qwen-omni-realtime-wire.md | `grep -n 'pins for C-O' docs/research/qwen-omni-realtime-wire.md` | n/a | table exists | Given all sections; When summarizing; Then master.md + branch 05 amend using ONLY this table |

### Open questions this leaf MUST answer (quote for the finish report):

- **Q-O1 (OWNER-DECISION GATE):** Can a Qwen-Omni REALTIME conversation
  use a CLONED voice (enrolled via DashScope voice cloning/enrollment/
  design APIs) as the session `voice`? VERDICT YES/NO/PARTIAL with quoted
  official docs. If NO/PARTIAL: record it as an OWNER-DECISION open
  question — options are (a) preset voice (Tina et al.), (b) hybrid clone
  via the EXISTING local qwen3-TTS `vc_ce7d47c6` lane + duck/splice
  (C-O5-candidate-B machinery reused), (c) Gemini-only for clone work —
  do NOT silently pick one; leaf 05/03 is BLOCKED-parked until the owner
  rules.
- **Q-O2:** Does the realtime protocol support mid-session text-turn
  append with explicit roles (the C-O1 `AppendTurn(role,text,interrupt)`
  equivalent — `conversation.item.create` shapes)? Paraphrase mode depends
  on it.
- **Q-O3:** Output audio rate + encoding (do NOT assume Gemini's 24k).
- **Q-O4:** Server-side transcription events: names, delta-vs-final,
  enabled-by-default or opt-in config (C-O9 assistant/user rows).
- **Q-O5:** Session duration/token caps + reconnect semantics: is there a
  goAway/resumption equivalent (C-O8), or must history be rebuilt?
- **Q-O6:** Tool/function-calling: async support, whether tool calls can
  fire mid-VAD-turn without killing turn-taking (C-O7 vendor-native route).
- **Q-O7:** Auth conventions vs the repo: `DASHSCOPE_API_KEY` env name +
  a proposed models.json5 provider row shape (row itself implemented in
  04/02 + 05, not here); region/workspace requirements for
  `qwen3.8-omni-flash-realtime` (the workspace-specific domain).

## Self-Verification Checklist

- [ ] Every event/field name in the doc is inside a blockquote with URL —
      zero invented names (reviewer spot-checks 5 random fields)
- [ ] Model ids are ONLY ones quoted from official docs (3.8/3.5 family +
      legacy snapshot) — none invented
- [ ] Sections 1-12 all present; Q-O1..Q-O7 each have a VERDICT line
- [ ] Q-O1 verdict explicitly routes 05/03 (unblock vs BLOCKED-park with
      the owner-decision options)
- [ ] No Go code, no config edits, no files outside docs/research/
- [ ] Doc cites retrieval date (2026-11-28+) and region assumptions

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [docs/research/qwen-omni-realtime-wire.md]
2. **Verdicts:** Q-O1..Q-O7 one-line each + strongest quote per verdict
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Spot-check ≥5 quoted event names against the live help.aliyun.com
      URLs (official docs only; third-party GitHub/adaptor docs are
      CONTEXT, never a frozen field source)
- [ ] Q-O1 verdict actionable: either a named clone→realtime hookup or a
      clean owner-decision park with the three options
- [ ] Nothing contradicts master C-O1's protocol-agnostic event set; if
      reality forces a change (e.g. no GoAway equivalent), the doc says
      so and the orchestrator amends master, not this leaf
- [ ] The pin table fills C-O2 (`omni_vendor="qwen"`? — value pinned HERE
      from the model-id family) without re-reading raw docs

## Notes

- This leaf changes NOTHING about Gemini: leaf 00 and its
  `CONTRACT_FROZEN` stay exactly as they are; this leaf adds
  `CONTRACT_FROZEN_QWEN` as a parallel mark (A1). Dispatch both research
  leaves concurrently — different vendors, disjoint docs, no shared files.
- If official docs move/404, prefer the English Model Studio help center
  (`help.aliyun.com/en/model-studio/...`); NEVER substitute a blog or
  SDK-wrapper README for a frozen field name.
