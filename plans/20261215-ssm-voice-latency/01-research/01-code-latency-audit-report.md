# Code latency audit — voice sidecar (01-code-latency-audit)

> Research output artifact, not a dispatchable leaf. **Budget:** inherited from its brief. Do NOT commit - the orchestrator handles all git operations.


Research leaf: plans/20261215-ssm-voice-latency/01-research/01-code-latency-audit.md
Date: 2026-12-15. Method: read-only grep/read of the tree at HEAD; every
file:line below was re-grepped today. Measured ms numbers carry their
in-repo source; everything else is labeled **estimate**. Leg classes:
**cascade** (turn-based: mic→STT final→dispatch→LLM→say synth→PCM),
**omni** (hosted session), **haru** (duplex speech.cpp leg).

---

## 1. Measured-seam table

"Dead-but-built" = the selector/transport exists, compiles, and is
gated off at its default; flipping it on is config-only.

| # | Seam | file:line | Current behavior | Cost ms | Leg class |
|---|------|-----------|------------------|---------|-----------|
| 1 | Whisper endpoint wait (energy gate) | internal/voicechild/providers/stt_whisper.go:35 (`whisperSilenceMs = 500`), :47 (`whisperWallIdleMs = 500`) | utterance closes only after 500 ms trailing silence OR 500 ms wall-idle; 10 s cap (:50) | ≥500 **measured** (docs/research/voice-audio-path-standards.md:73 "≥500 ms") | cascade |
| 2 | whisper-cli exec per utterance | stt_whisper.go:420 (`exec.CommandContext(segCtx, s.bin, args...)`), :67 (15 s per-segment timeout) | fresh subprocess per segment: spawn + model load + whole-utterance decode, serial AFTER the endpoint wait | ~350 **measured** cold start (stt_whisper_server.go:7, docs/workflows/voice-sidecar.md:769) | cascade |
| 3 | Persistent whisper server (dead-but-built) | stt_whisper.go:159 (`if cfg.WhisperServerAddr != ""`), stt_whisper_server.go:1-170 | resident whisper.cpp HTTP server, model stays loaded; wired end-to-end, default "" | removes ~350 (row 2); adds loopback POST + decode **estimate** 50-250 | cascade |
| 4 | Deepgram endpoint fast path (dead-but-built) | stt_deepgram.go:317-319 (`utterance_end_ms=`), :54 (`speech_final`), :146-149 (UtteranceEnd latch) | 0 = endpoint ignored, fixed `turn_confirm_ms` timer only; >0 dispatches accumulated finals immediately at speech_final/UtteranceEnd (consumed pipeline.go:1786) | saves up to the confirm window (row 6) on phone legs; default 0 | cascade (phone) |
| 5 | SmartTurn verdict — no production caller (dead-but-built) | pipeline.go:1375-1380 (`if mode == 2 { ... AnalyzeEndOfTurn()`), mode default 0 at keys.go:121 | mode 0: analyzer installed AND fed, verdict never consulted; mode 2 consults at confirm expiry (pipeline.go:1416-1425) | potential turn-completeness saving of one defer re-arm (row 8); default 0 = unused | cascade |
| 6 | turn-confirm aggregation window | pipeline.go:1164 (`defaultTurnConfirmMs = 900`), :1294 (`time.AfterFunc(p.turnConfirm, ...)`) | finals inside the window aggregate into ONE turn; dispatch waits for window expiry. Config default 900 (config/meept.json5:1457, internal/config/schema.go:5757) | +900 per turn **measured** default value (config/meept.json5:1457) | cascade + omni |
| 7 | Mic-hold re-arm | pipeline.go:1180-1188 (`micLoudHoldWindow = 400ms`, `micHoldRecheckExtra = 50ms`, `maxMicHoldRearms = 2`), :1352-1358 | if mic was loud <400 ms before expiry, window re-arms up to TWO times | +450 per re-arm, up to +900 **estimate** (constants measured, frequency not) | cascade |
| 8 | Smart-turn mode-2 defer | pipeline.go:1416-1425 (`deferDispatch`, one bounded re-arm `window+micHoldRecheckExtra`) | incomplete-verdict defers dispatch by exactly ONE extra window | +window (900 default) when mode 2 on and verdict incomplete | cascade |
| 9 | Aggregation age cap | pipeline.go:1176 (`turnAggregationMaxAge = 8s`) | buffer force-dispatches at 8 s of speech | tail-only, not first-audio | cascade + omni |
| 10 | Qwen3 pcm-stream TTS route | tts_openai.go:39 (`qwen3PCMRoute`), :43 (`qwen3PCMChunkSize = 4`), :275-282 (chunkSize override) | token-level streaming route; headers ~7 ms, first audio ~0.37 s | ~370 first audio **measured** (docs/research/realtime-tts-options.md:67; docs/workflows/voice.md:126) | cascade + omni (director verbatim) |
| 11 | Cloud OpenAI TTS route (legacy vendor) | tts_openai.go:38 (`openAISpeechRoute`), :244 comment (vendor split) | `stream=true` is fully buffered server-side: whole utterance arrives in one burst | TTFB 1610-2770 **measured** (docs/research/realtime-tts-options.md:57); "~1.2 s first byte" (docs/workflows/voice.md:125); field 0.7-5.5 s/sentence (docs/research/voice-audio-path-standards.md:76) | cascade (cloud vendor only) |
| 12 | qwen3 chunk_size override (dead-but-built) | keys.go:132 (`Qwen3ChunkSize`), tts_openai.go:275-277 (0 ⇒ 4) | 0 sends `chunk_size: 4`; probe showed cs=1/2 noisy under contention (384-10691 ms, server contended) | keep 4; A/B only on idle server (realtime-tts-options.md:69) **measured-noisy** | cascade |
| 13 | TTS fresh dial per utterance | tts_openai.go:60 (`DisableKeepAlives: true`), :53-71 (rationale: uvicorn drops idle keep-alives ~5 s) | every Speak POST dials fresh — deliberate (dead-greeting fix), so no pooling latency but TCP setup per sentence | **estimate** ~1-5 ms loopback, more over network | cascade |
| 14 | Say prefetch depth | pipeline.go:2328 (`prefetchDepth = 2`), :2517 `tryLaunchPrefetch`, :2103 | sentence N+1 synth overlaps N's playback; protects sentences 2+ ONLY, never sentence 1 | first-sentence gap = full synth time (row 10/11) | cascade |
| 15 | Per-sentence supervisor gate | internal/voice/talkloop.go:2646 (`Supervisor.Check` per sentence), :33 (pipelined one-ahead); installed timeout 400 ms (config/meept.json5:1479; fallback default 1500 internal/config/config.go:752) | when enabled, sentence 1 speaks only after its check; when disabled the loop uses ConnectSentences whole-draft say (talkloop.go:187-199) | 0 if disabled (installed config has it enabled: 400 **measured** value, voice-audio-path-standards.md:75) | cascade |
| 16 | Per-sentence TTS split under supervisor | talkloop.go:2574-2581 (with no gate, whole draft goes as ONE say; comment: per-sentence split exists ONLY for the gate) | gate-on forces N independent synth requests; historical 400-760 ms artificial gaps (talkloop.go:192) | **estimate** 400-760 per extra sentence (talkloop.go:192, measured live-call baseline) | cascade |
| 17 | LLM first token | talkloop.go (dispatch → reply stream) | pinned voice endpoint, no number in code | **estimate** 300-600 (docs/research/voice-audio-path-standards.md:75 "on-par in principle") | cascade |
| 18 | Omni router classify (auto) | talkloop.go:1046-1085 (budget = `OmniRouterTimeoutMs`, default 400 at :1003; fail-open NATIVE on timeout/error); schema clamp internal/config/schema.go:7205-7209 | DIRECTOR verdict adds the full classify RTT before the loop runs; NATIVE verdict waits up to the budget then fails open | 0-f classify RTT, worst case +400 **measured** budget (talkloop.go:1003) | omni (director/auto only) |
| 19 | Hosted-final aggregation | omni_leg.go:505-513 (omniFinal accumulates under the same `confirmWindow()`) | hosted model's own turn detection is ALREADY a final; the child re-aggregates hosted finals behind turn_confirm_ms anyway | +900 stacked on top of vendor endpointing **estimate** (stacking is code-confirmed; vendor endpointing cost is vendor-side) | omni |
| 20 | Hosted vendor first-chunk | internal/voicechild/omni_leg.go:309-378 (omniPump), :800-818 (omniAudioChunk → segment pipe) | hosted session does its own VAD+reply; child adds pipe + 24k→16k resample hop (omni_leg.go:993-1030) | vendor-side; repo anchor: DashScope realtime ~702 ms **measured** (docs/research/qwen-omni-realtime-wire.md:31) | omni |
| 21 | C-O5 verbatim splice duck | omni_leg.go:1223, :1361-1375 (`sess.Duck(true)` … `Duck(false)`) | director verbatim reply mutes the hosted model and renders locally through qwen3 | adds row-10 synth latency into the duck window | omni (director) |
| 22 | Haru duck window cap | internal/voicechild/haru_leg.go:492-518 (`openDuck`), :519-535 (`closeDuck` drops parked mic audio); cap 130 frames = 2.6 s (docs/workflows/haru-leg.md:133) | duck starts at attach (:388) and on every inject (:442); >2.6 s duck degrades to repetition loops so the cap re-engages unmuted | 2.6 s ceiling **measured** (haru-leg.md:133) | haru |
| 23 | Haru inject close rides the played edge | pipeline.go:2719-2720 (`haruInjectStart/End` in playbackStream), haru_leg.go:442-463 (`haruInjectEnd` only on natural drain) | resume follows the final byte of the say stream — Haru stays muted until full drain | resume = first-audio duration of the say (rows 10/11) **estimate** | haru |
| 24 | Haru engine cold acquire | providers/haru_engine.go:65-74 (spawn probe 300 ms; `haruAcquireMaxWait`), pool default MaxInstances 1 (~10.2 GB RSS) | lazy respawn on next Acquire; a dead engine = full model boot inside the call | boot **estimate** seconds-scale (10 GB GGUF); OPEN QUESTION: no boot ms number in-repo | haru |
| 25 | Haru phatic latency (reference) | docs/workflows/haru-leg.md:139 | question-end → first content audio on the spike rig | median ~850, p95 1006-1304 **measured** (haru-leg.md:139) | haru |
| 26 | Context-warm debounce (dead-but-built) | internal/voice/contextwarm.go:56 (`DefaultContextWarmWindowMs = 900`), :97; daemon wiring internal/daemon/voice_wiring_contextwarm.go:36-40 | partials warm the LLM prefix cache during the confirm window; opt-in, `voice.context_warm: false` default (config/meept.json5:1467) | turns the 900 ms wait into prefill-savings; potential TTFT reduction **estimate** (provider-dependent, unmeasured in-repo) | cascade |
| 27 | Clip prewarm gate | internal/daemon/voice_clip_planner.go:212-270 (`clipPrewarmGate`, defers render burst until first played edge + delay) | default 0 = render immediately (not on critical path); >0 moves renders off the first-audio path | 0 default = no cost; filler first-fire waits for clip_render arrival (voice_clip_planner.go:145-148) **estimate** one synth | cascade |
| 28 | played-edge drain watch | docs/workflows/voice-sidecar.md:1352 (pending==0 + 500 ms quiet window) | floor release gate, deliberately NOT a first-audio seam (leaf brief) | not on first-audio path | all |
| 29 | voice.ResolveProfile per-call | internal/voice/profile.go:91-122; call sites voice_keys.go:310, voice_wiring.go:1150/2653, voice_clip_planner.go:100 | pure config struct read once per call | **estimate** <1 ms — not a seam | all |
| 30 | Outbound 20 ms pacing | docs/workflows/voice-sidecar.md:180, :411 (one 640 B/20 ms frame per tick) | converts burst arrival into playout-time backlog; a 5 s utterance plays for 5 s regardless of synth speed | playout-side only, not first-audio | all |

Seam count: 30 (rows 5, 3, 4, 12, 26 are the dead-but-built set).

---

## 2. First-audio critical path per leg class

### 2.1 Cascade (turn-based) — mic → first PCM

```
mic bytes
  → [S1] energy endpoint wait (≥500 ms trailing silence, stt_whisper.go:35)
  → [S2] whisper-cli exec (~350 ms cold, stt_whisper.go:420)   ← serialization: STT is
      finals-only, no partials, everything after waits
  → Transcript{Final} → consumeTranscripts (pipeline.go:1786)
  → [S6] aggregation window: 900 ms AfterFunc (pipeline.go:1294)
      ↳ [S7] mic-hold re-arm: +450 ms ×≤2 (pipeline.go:1352)
      ↳ [S8] mode-2 smart-turn defer: +window (pipeline.go:1416) — currently OFF
  → dispatchAggregated → emitPrompt last:true (pipeline.go:1467-1502)
  → daemon talk loop → employee LLM TTFT [S17, est 300-600]
  → [S15] supervisor Check sentence 1 (400 ms installed budget, talkloop.go:2646) — SERIALIZES
      with TTFT before sentence-1 say when gate on
  → say frame → child sayQueue → playbackWorker (pipeline.go:2091, 2555)
  → [S13] fresh-dial POST qwen3 pcm-stream (tts_openai.go:60)
  → [S10] first audio ~370 ms measured (tts_openai.go:39-47)
  → resample 24k→16k → .out socket → daemon pacer 20 ms/frame [S30]
```

Serialization points: endpoint→exec is strictly serial (S1 then S2);
confirm timer is strictly serial after the final lands; supervisor gate
blocks sentence-1 say (S15); sentence 1 synth is never prefetched (S14).

### 2.2 Omni hosted — mic → first hosted audio

```
mic bytes → sendOmniAudio → sess.SendAudio (omni_leg.go:584-598, per 20 ms chunk, no child-side VAD)
  → hosted vendor VAD/turn detection [S20 vendor-side; anchor ~702 ms DashScope, qwen-omni-realtime-wire.md:31]
  → EventTurnFinal → omniFinal (omni_leg.go:459)
  → [S19] re-aggregation behind turn_confirm_ms 900 (omni_leg.go:505-513) ← stacked on vendor endpointing
  → dispatchAggregated → prompt to daemon
  → omni router [S18]: auto/classifier ≤400 ms budget, fail-open NATIVE (talkloop.go:1046-1085)
      ├─ NATIVE: hosted session answers in-stream → EventAudioChunk → omniAudioChunk
      │    → segment pipe → omniOutReader resample 24k→16k (omni_leg.go:993-1030) → .out
      └─ DIRECTOR: daemon loop TTFT [S17] + supervisor [S15] + qwen3 say [S10] +
           verbatim splice Duck(true)→render→Duck(false) [S21] (omni_leg.go:1361-1375)
```

Serialization points: the child re-aggregates an ALREADY-final hosted
turn (S19) — pure added wait; router classify is serial on the
director/auto path (S18); director first audio = LLM+TTS chain inside
the duck window (S21).

### 2.3 Haru duplex — inject choreography

```
say enters playback → haruInjectStart → openDuck (mute + zero-feed, haru_leg.go:492-518)
  → say PCM drains (first audio = row 10/10/11 chain) [S23: Haru muted until FULL drain,
     pipeline.go:2719-2720 — closeDuck only on natural drain, haru_leg.go:442-463]
  → closeDuck → drainMicQueue (parked audio DROPPED, haru_leg.go:521-527) → Resume
  → Haru reacts to LIVE caller audio only
  ↳ duck cap 130 frames = 2.6 s [S22]: brain latency past 2.6 s degrades (haru-leg.md:153)
  ↳ attach-time duck window from leg attach (haru_leg.go:388)
  ↳ cold acquire: engine spawn probe 300 ms + model boot [S24, est seconds]
```

Serialization points: Haru's unmute is gated on the ENTIRE say stream
draining (S23) — it inherits the cascade TTS first-audio cost plus full
utterance duration; drop-oldest mic fan-out (haru_leg.go:396-412) is not
on the critical path.

---

## 3. Ranked optimization candidates

Ranked by (expected ms saved on the affected leg's first audio) ×
(breadth of legs) − risk.

| Rank | Change | Legs | Expected ms saved | Risk | Type |
|------|--------|------|-------------------|------|------|
| 1 | **Flip `whisper_server_addr` to a resident whisper.cpp server** | cascade | ~350 per utterance **measured** saving (stt_whisper_server.go:7) — the seam is fully built and tested | low (opt-in F2; exec mode untouched byte-identical, stt_whisper.go:158) | config-only (plus running the server) |
| 2 | **Shrink `voice.turn_confirm_ms`** (900 → e.g. 300-400) once smart-turn mode 2 or Deepgram endpoint provides turn-completeness | cascade + omni | up to ~500-600 per turn (row 6); S19 stacking means omni gains too | medium — aggregation exists to kill breath-pause fragments (pipeline.go:242-244); shrinking without completeness backstop re-fragments turns | config-only |
| 3 | **Flip `smart_turn_mode: 2`** (with paired hesitation fixtures, per the default-0 gating note) | cascade | replaces part of the confirm wait with a real verdict; avoids blind re-fragmentation of rank 2; bounded to one defer re-arm (pipeline.go:1416) | medium — needs fixtures before production (docs/generated/llms-readme-full.txt:43139); ONNX analyzer load adds startup cost | config-only |
| 4 | **Flip `deepgram_endpoint_ms`** on Deepgram phone legs | cascade (phone) | dispatch at authoritative speech end instead of fixed timer; up to the full confirm window **estimate** | medium — same fixture requirement (llms-readme-full.txt:43141) | config-only |
| 5 | **Keep `omni_final` out of re-aggregation** (skip `accumulateFinal` for hosted finals that are already turn-confirmed) | omni | ~900 stacked wait per hosted turn (row 19) **estimate** | medium — changes C-O4 parity (omni_leg.go:505 comment pins "SAME branch shape"); needs a hosted-final completeness flag | code |
| 6 | **Lower `omni_router_timeout_ms`** or pin `omni_router: native` for low-risk employees | omni (director/auto) | up to 400 worst case **measured** budget (talkloop.go:1003) | low for timeout shrink (fail-open already bounds it); routing-policy change shifts tool-heavy turns | config-only |
| 7 | **Enable `context_warm: true`** | cascade | LLM TTFT reduction **estimate** (provider-dependent; unmeasured in-repo — OPEN QUESTION) | low (fail-silent, never starts a turn, config/meept.json5:1467) | config-only |
| 8 | **Sentence-1 prefetch / first-clause split**: launch synth of the first clause as soon as it exists instead of waiting for the full sentence 1 | cascade | kills the largest single term when the cloud vendor is active (~1.2-2.8 s, row 11); ~0 on qwen3 route | medium — prosody of split clauses | code |
| 9 | **Enable supervisor-off ConnectSentences everywhere the gate is off** (already the code path, talkloop.go:2574-2581) — verify installed config keeps gate off or accept the 400 ms | cascade | 0-400 per turn (row 15) | low | config-only (verify) |
| 10 | **Haru resume before full drain** (closeDuck on first-audio start + a short tail, not natural drain) | haru | unmute earlier by (utterance duration − first-audio) **estimate** seconds-scale | high — the natural-drain rule is the C1 played-edge posture (pipeline.go:2713 comment); premature resume risks Haru talking over the answer | code |

Dead-but-built free wins (already in ranks 1, 3, 4, 7): whisper server
(#1), smart-turn mode 2 (#3), Deepgram endpoint (#4), context warm (#7),
qwen3 chunk-size override (row 12 — keep at 4, re-probe only on an idle
server).

Model-swap work (NOT counted above, out of plumbing scope): Kyutai
Pocket TTS (~35 ms first chunk **measured** on Apple Silicon),
ZONOS3-Mini MLX, CosyVoice3, Fish Speech — all require re-cloning
`vc_ce7d47c6` and a new adapter (docs/research/realtime-tts-options.md
§4, §6). vLLM-Omni `initial_codec_chunk_frames` tuning is server-side
(2030 → 205 ms TTFA at ic=0→2, realtime-tts-options.md:111) but socrates
already runs the fastest documented tier (~130 ms first chunk,
realtime-tts-options.md:45).

## 3.1 No-SSM-needed wins (plumbing only)

Pure plumbing, no model swap, no SSM work:
- Rank 1 (whisper persistent server — ~350 ms **measured**)
- Rank 2 partial (turn_confirm_ms shrink on Deepgram legs once rank 4's
  endpoint is on — config)
- Rank 4 (Deepgram endpoint — config)
- Rank 6 (router timeout / native pin — config)
- Rank 7 (context warm — config; TTFT gain provider-dependent)
- Rank 9 (supervisor-gate/ConnectSentences posture — config)
- Haru cold-acquire: keep one engine instance warm (pool already
  supports MaxInstances>1, haru_engine.go:50) — avoids in-call model
  boot — config/ops

Requires model or server work (defer to the SSM/model-swap leaf):
- Rank 3 (smart-turn mode 2 needs the jargo Smart Turn ONNX model +
  paired fixtures — model already in tree, fixtures are the gap)
- Rank 5 (hosted-final completeness — vendor wire change)
- Rank 8 (first-clause split — prosody/model behavior)
- Rank 10 (haru early resume — behavioral risk)
- Any TTS vendor change (§4 of realtime-tts-options.md)

---

## 4. OPEN QUESTIONS

- OPEN QUESTION: haru engine cold-boot wall time (model load for the
  ~10.2 GB GGUF) — no ms number anywhere in-repo; spike docs record RSS
  and frame-loop rate only (haru-leg.md:288-289).
- OPEN QUESTION: LLM TTFT on the pinned voice endpoint — "300-600 ms" is
  an external-bar estimate carried in docs/research/voice-audio-path-standards.md:75,
  not a repo measurement.
- OPEN QUESTION: context-warm TTFT saving — the warmer ships with
  `voice.context_warm: false` and no before/after measurement exists in
  the tree.
- OPEN QUESTION: qwen3 pcm-stream first audio on the CURRENT server
  state — the 0.37 s number is from the 2026-11-18 live probe
  (realtime-tts-options.md:67); the chunk-size probe that day ran under
  GPU contention (realtime-tts-options.md:69), so re-measure on idle.
- OPEN QUESTION: actual frequency of mic-hold re-arms (row 7) in live
  calls — constants are in code; no telemetry aggregate was found in-repo.

## 5. Self-verification

- Every table row cites a file:line grepped today (final sweep re-ran
  the greps after drafting; see tool log).
- Measured numbers each name their in-repo source doc + line.
- Estimates are labeled **estimate** with reasoning.
- `git status --short` shows this report as the only new untracked file
  from this audit (pre-existing untracked/modified files were already
  present at session start and were not touched).
