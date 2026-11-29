# 02 — Duck + Inject Pin-In-Between Bridge (Q-A, Q-B) — Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf —
> the heart of the spike. Do ALL tasks below. Do NOT commit — the
> orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files — explore with search_files or
> terminal cat. After writing a file, do NOT read it back — write once and
> stop. Report what you built, files touched, recordings produced, and any
> deviations. Acceptance is recorded sessions + traces, not unit tests.

## Meta

- **Parent:** ../master.md (Contracts CA–CE, Decision D1; Open Questions OQ2–OQ4)
- **Scope:** Extend the 01 bridge into the full pin-in-between rig: a
  phatic-mode Haru character card, ducking (mute N frames + optional
  zero-input frames), content injection from a tool-capable background
  brain via qwen3-TTS — delivered through BOTH candidate paths (user-side
  stream vs separate speaker mix) — and answer Q-A (feasibility of each
  leg) and Q-B (echo/mis-attribution) with named recordings.
- **Dependencies:** 00 + 01 COMPLETE (bridge.py with CC tracing, Rumble
  partials, skew known)
- **Estimated Context:** ~110K
- **Concurrency Group:** C

## Goal

The owner's verbatim question: *"We want to know if we can pin inbetween
the haru streams and use another model w/ tools for thinking/conversational
direction/content."* Haru has NO context-append API (master Goal/CE), so
content injection has exactly two candidate mechanics, and this leaf
measures both plus the persona-card third:

1. **Inject into user stream (mode `user_stream`):** feed pre-synthesized
   qwen3-TTS audio (CD) INTO the frames Haru receives as "user" audio, so
   Haru hears the answer as if from the environment.
2. **Speaker mix (mode `speaker_mix`):** skip Haru entirely for content —
   mix the TTS audio straight to the user's speaker while Haru is ducked.
3. **Phatic card (mode `card`, always on with 1 or 2):** a Haru character
   card instructing phatic-only turns ("you acknowledge, react, and defer
   facts to [other_name]'s voice"), `backchannel: high`, tuned `eop_bias`
   (OQ3), so Haru covers the wait with "mm-hmm / got it / let me think"
   while the brain runs.

Each mode is combined to answer: does the loop stay coherent (Q-A.2 duck
cleanly? Q-A.3 inject usable?) and does Haru echo injected TTS back as if
the user said it (Q-B)?

## Context

- Ducking premise (master Goal Q-A.2): Haru keeps listening every frame by
  design; duck = client-side mute of model audio frames (+ optionally stop
  feeding real user audio, feeding silence/zero frames instead — OQ2 tests
  whether feed-stop alone silences it). Haru is a stateful KV stream, so
  the measurement is: after un-duck, does speech resume cleanly, or drift/
  repeat/silence (CE: breaks easily)?
- Background brain: SPIKE-LEVEL — any OpenAI-compatible endpoint with tool
  calling (reuse meept's own daemon chat API if up, or a plain endpoint
  the owner has). The spike validates the SEAM, not the brain's quality.
  The brain receives: recent merged trace lines (user partials + Haru
  text) as conversation context; returns answer text (+ tool use).
- qwen3-TTS client per CD: `POST <tts>/v1/audio/speech/pcm-stream`, body
  `{"text","voice":"vc_ce7d47c6","chunk_size":4}`, length-prefixed
  `[4B BE len][s16le PCM]`, zero-len EOF, 24 kHz out. Streaming matters:
  first audio not gated on whole utterance.
- Echo protocol (Q-B): injected audio in the user stream will ALSO reach
  Rumble STT (it rides the mic fan-out) — distinguish "STT heard it"
  (expected) from "Haru repeats/confirms it as user speech" (the mis-
  attribution under test). Judge from `haru_text` + model audio.

## Verified Anchors

- `scripts/haru_spike/bridge.py`, `trace.py` - leaf 01 artifacts to extend (exist at dispatch)
- `sessions/01-session-*.jsonl` - reference trace format (01 artifact)
- `internal/voice/AGENTS.md` - "QWEN3 TTS WIRE CONTRACT" (CD shape, read-only)
- external: speech.cpp `docs/server.md` - hang_up/restart semantics (one conversation at a time; a bridge restart = reconnect, KV state resets — note this when comparing duck vs restart)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/haru_spike/bridge.py           # --mode card+user_stream|card+speaker_mix|duck-only
scripts/haru_spike/phatic_card.txt     # the Haru character card (system turn fields)
scripts/haru_spike/brain.py            # OpenAI-compatible client w/ tool loop (probe-level)
scripts/haru_spike/tts_client.py       # CD streaming client
sessions/02-*.jsonl + sessions/02-*.wav # named recorded sessions per mode (Q-A/Q-B evidence)
scripts/haru_spike/02-answers.md       # Q-A.1–3 / Q-B answer table, each row citing a session file
```

### What This Leaf Consumes

- [CA /v1/dialogue protocol] - master.md + 00 appendix
- [CB resample contract] - user_stream injection must arrive at Haru as 24k frames
- [CC turn-trace schema] - add kinds `duck`, `inject`, `brain_start`, `brain_done`, `content_first` (exact keys from master CC)
- [CD qwen3-TTS client] - `POST …/v1/audio/speech/pcm-stream` `{"text","voice","chunk_size":4}` - master.md
- [CE limitations] - no tool calling in Haru; phatic behavior is card-shaped, not instruction-following (verify empirically)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Streaming TTS client per CD (incremental length-prefix parse, 24k PCM chunks, cancel/abort on barge-in) | Create: `scripts/haru_spike/tts_client.py` | synth one sentence, save wav, `afinfo` = 24k mono s16; first-chunk latency printed | module absent | wav plays, first chunk < 1 s from request (record number) | Given text; When streamed; Then chunks arrive incrementally |
| T2 | Probe brain client: OpenAI-compatible chat + tool loop (any 1 trivial tool, e.g. time or echo "search") + conversation-context builder from CC trace lines | Create: `scripts/haru_spike/brain.py` | scripted prompt returns tool call + final text, logged | module absent | request/response pair in trace (`brain_start`/`brain_done`) | Given merged recent turns; When asked a factual q; Then brain answers w/ tool evidence + ms timing |
| T3 | Phatic card: author card fields (name/persona/backchannel:high/other_name="Meept"/relationship/situation, language) instructing Haru to acknowledge and DEFER content to other_name's voice; sweep `eop_bias` × backchannel over 3 short sessions (OQ3); pick one shipped card | Create: `scripts/haru_spike/phatic_card.txt` | server accepts card via start options (per 00 appendix); 3 sweep sessions logged | card absent | shipped card + sweep notes: does Haru stay phatic without degenerating to pure echo | Given card; When user asks a fact; Then Haru acks/defers rather than fact-stuffing (or records failure honestly = Q-A.3ii answer) |
| T4 | Duck primitive: mute model-audio frames for N frames (client-side) AND feed zero-input frames; measure OQ2 (feed-stop-only effect) and post-duck resume quality; log CC `duck` kind | Modify: `scripts/haru_spike/bridge.py` | scripted duck of 30 frames mid-sentence; inspect trace + wavs | not implemented | clean resume in ≥ 2/3 trials, drift/repeat/silence events counted per trial (CE says expect breakage — measuring is passing) | Given Haru talking; When duck fires + content plays + un-duck; Then resume coherent or failure mode named |
| T5 | Injection mode `user_stream`: on brain answer done, stream TTS chunks as IF user audio into Haru's input frames (24k, CB), Haru muted meanwhile; log `inject` + CC order | Modify: `scripts/haru_spike/bridge.py` | run 3 scripted questions end-to-end; sessions recorded | mode absent | 3 sessions `02-us-*.jsonl/wav`; Haru hears the answer (observable: reacts to it / doesn't contradict) | Given fact question; When brain+TTS inject via user stream; Then content reaches the USER (speaker heard it) and Haru's next turns reflect it |
| T6 | Injection mode `speaker_mix`: TTS to speaker only, Haru ducked (zero-input frames), nothing fed back into Haru | Modify: `scripts/haru_spike/bridge.py` | 3 sessions `02-sm-*.jsonl/wav` | mode absent | 3 sessions; Haru unaware of content (no echo possible — contrast group for Q-B) | Given same questions; When speaker-mixed; Then baseline for what user_stream's echo risk costs |
| T7 | Q-B echo protocol: replay TTS-injected answers, then in the trace search Haru's following ~10 s for (i) verbatim/near-verbatim re-speak of the injected answer, (ii) user-attribution ("you said X"). Count per mode over ≥ 6 sessions (3 us + 3 sm from T5/T6, top up if short); include one adversarial case: injection starts MID-word of user speech | Modify: `scripts/haru_spike/bridge.py` (analysis script ok) + `02-answers.md` | grep/analysis of `haru_text` windows around `inject` kinds | uncounted | echo rate table per mode with session-file citations | Given injections; When counting Haru echoes; Then Q-B answered with numbers + the worst recording named |
| T8 | Write `02-answers.md`: Q-A.1/Q-A.2/Q-A.3i/Q-A.3ii/Q-B answer table, each row: verdict (works/works-with-caveats/broken), evidence session(s), one-paragraph why. Raw findings only — Q-C/Q-D numbers belong to 03. | Create: `scripts/haru_spike/02-answers.md` | every row cites ≥ 1 file in `sessions/` | absent | table complete | Given a reader who skipped everything; When reading; Then Q-A/Q-B verdicts are auditable |

## Self-Verification Checklist

- [ ] All 8 tasks done; each mode has ≥ 3 recorded sessions with paired wav + JSONL
- [ ] CC kinds `duck`,`inject`,`brain_start`,`brain_done`,`content_first` appear in traces with exact master key names
- [ ] OQ2/OQ3/OQ4 each have a recorded one-line answer in 02-answers.md Notes
- [ ] Q-B counts are reproducible: the analysis is a script or a quoted grep, not eyeballing
- [ ] Nothing under `internal/` or `cmd/` changed; bridge + brain + tts client live only in `scripts/haru_spike/`
- [ ] speech.cpp server loopback-only; brain/TTS endpoints carry no keys written to files (socrates TTS is keyless; if an external brain endpoint is used, its URL/key stay in env, not code)
- [ ] Deviations documented in the completion report

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** one `inject → content_first` sequence quoted from a trace (10 lines)
3. **Q-A/Q-B table:** same rows as 02-answers.md, inline in the report
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; sessions exist on disk and open (audio non-silent, trace parses)
- [ ] LISTEN CHECK (orchestrator, in-session): play back one user_stream session — confirm duck gap, injected voice, Haru resume, and Haru's attribution of the injected content; record impression in tracking notes
- [ ] 02-answers.md rows all cite real files; no verdict without evidence
- [ ] Q-B methodology distinguishes STT-heard vs Haru-echoed per the Context note
- [ ] Contracts CA/CB/CD respected (frame size, 24k injection path, TTS body shape byte-exact)
- [ ] No scope creep into Q-C/Q-D numbers (03's job)
- [ ] No debug artifacts or line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Order matters for sanity: T1→T2→T3→T4→T5→T6→T7→T8 (T5/T6 share the duck primitive).
- A NO-GO at this leaf (duck shatters Haru / injection unusable both ways) is a VALID spike outcome — findings only, skip 03, master records verdict.
- Keep every session's `session_start` trace line (device list, rates, card text hash, eop_bias) so 03 can reproduce.
- If Haru in user_stream mode starts "conversing with itself" (self-echo loop), that IS the Q-B answer for that mode — bound injections to hang_up-safe windows or note mode unusable; do not hide it.
- KV growth (CA: ~1.7 GB/60 min, `--max-seconds 600`): restart the server between session groups; a restart mid-sweep invalidates card sweeps — note restarts in traces.
