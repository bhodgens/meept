# Better-models scan per meept voice leg class — research report (leaf 03)

> Research output artifact, not a dispatchable leaf. **Budget:** inherited from its brief. Do NOT commit - the orchestrator handles all git operations.


**Date:** 2026-12-15 · **Status:** research only — no code changes, no commits · **Parent:** `01-research/master.md` (leaf `03-model-scan.md`)
**Citation style:** every external claim carries a URL. Latency numbers from model vendors/HF cards are labeled **vendor-claimed**; independent-benchmark numbers cite the bench; repo-local measured numbers cite the repo doc. Nothing here was reproduced on meept audio or hardware. Unverifiable facts carry a literal `OPEN QUESTION:` marker. SSM-family models are sibling leaf 02's scope and are NOT covered here.

---

## 1. Known table — repo verdicts already on disk (M1, read first; not re-litigated)

| Doc | Subject | Verdict (abbreviated) | Key numbers (provenance as labeled in the doc) |
|---|---|---|---|
| `docs/research/parakeet-tdt-v3-seam-review.md` | Parakeet TDT 0.6B v3 | **No true streaming/partials path anywhere** (NeMo, NIM, parakeet.cpp, NeMo-Speech.cpp all reject it for live streaming); excellent offline accuracy only. Use via `voicechild.STTProvider` clone of `WhisperSTT`, finals-only. | 6.34% avg WER Open ASR Leaderboard; chunk-adapted streaming WER 9.22–12.83% (arXiv:2604.14493); ~5.1 GB VRAM (E2E L4 bench) |
| `docs/research/qwen3-asr-06b-review.md` | Qwen3-ASR-0.6B | Accuracy peer of Rumble (5.1% vs 4.8% TypeWhisper); "streaming" is vLLM-only 2 s-chunk O(n²) re-feed, **slower than meept's 500 ms endpointing**. Second-source value only. | TypeWhisper 4,649 clips: Qwen3-ASR-0.6B 5.1% / 315 ms/clip; whisper base 11.6% / 590 ms |
| `docs/research/nemotron-35-asr-review.md` | Nemotron 0.6B streaming family | **Best balance for the local STT slot**: true cache-aware incremental streaming (80 ms–1.12 s chunks), partials + `input_audio_buffer.clear` over `nemo-speech serve` realtime WS, ~0.7–1.5 GB — but middling independent English accuracy (11.7% TypeWhisper) and no semantic EOU. | 24 ms median time-to-final (vendor-claimed, H100 dev blog); WER 6.93 avg (English-only ckpt, Open ASR sets, vendor-claimed) |
| `docs/research/rumble2flash-review.md` (+ addendum) | Rumble-2-Flash | Shipped as `stt_rumble.go` **native WS streaming** (FastAPI + transformers server, partial/final/end frames) — the review body's "no streaming" verdict is historical. Best English accuracy of the open sub-1B group (4.8% TypeWhisper, 6.60% Open ASR English). | — |
| `docs/research/realtime-tts-options.md` | TTS options (clone-constrained) | Clone `vc_ce7d47c6` does NOT port across engines; staying on Qwen3-TTS is the only zero-re-clone path. **Rank-1 (route to `/v1/audio/speech/pcm-stream`) has since SHIPPED** — see below. Alternates: ZONOS3-Mini (MLX, vendor-claimed <150 ms M3 Air), Kyutai Pocket TTS (~35 ms first chunk, independent, Apple Silicon, CPU-only). | [LIVE] pcm-stream first audio ~0.37 s vs ~2.0 s buffered route (measured 2026-11-18 on socrates:8001) |
| `internal/voice/AGENTS.md` (QWEN3 TTS WIRE CONTRACT) | as-built TTS | Vendor `qwen3` posts to `<tts_base_url>/v1/audio/speech/pcm-stream` (the buffering route measured ~1.2 s first byte), length-prefixed frame stream, clone resolves server-side by voice id. | — |
| `docs/research/qwen-omni-realtime-wire.md` | Qwen omni realtime | Wire contract FROZEN (DashScope WS, `qwen3.8-omni-flash-realtime`, workspace domain, semantic_vad, 24 kHz PCM out, no goAway/resume). Gaps: no AppendTurn, no tool_call_cancelled, no go_away. Clone needs re-enrollment via `qwen-voice-enrollment` (`vc_ce7d47c6` does not carry over). Repo's own latency anchor: **Qwen3-Omni-30B-A3B fully local ≈145.7 s time-to-first-audio; only cloud DashScope realtime (~702 ms) is fast** (`docs/research/2026-10-28-uptractor-unified-speech-to-speech.md`). | — |
| `docs/research/gemini-live-wire.md` | Gemini Live | Wire contract FROZEN (`gemini-3.8-live` pinned, 16 kHz in / 24 kHz out, goAway + sessionResumption, transcription carriers). $0.005/min audio in, $0.018/min audio out. | — |
| `docs/workflows/haru-leg.md` + `internal/voice/AGENTS.md` (haru section) | Duplex leg | Haru-4B via speech.cpp engine pool, phatic front-end ON TOP of cascade (cascade authoritative), duck cap 130 frames (≥130-frame ducks → repetition loops), ~10.2 GB RSS per F16 instance, L16@16k only, speaker_mix inject only. | spike-measured (branch `plan/haru-duplex-spike`) |

**Deployed today (grep of repo + docs):** STT — Deepgram cloud (phone leg, partials) + whisper.cpp local (finals-only, 500 ms energy endpointing; optional persistent whisper.cpp server via `WhisperServerAddr`) + Rumble native-WS opt-in; TTS — qwen3 pcm-stream local clone (socrates:8001, ~0.37 s first audio [LIVE]) + openai cloud; omni — Gemini Live (`gemini-3.8-live`) + Qwen omni realtime (both wire-frozen); duplex — Haru-4B speech.cpp.

---

## 2. Streaming STT leg (M2)

### 2.1 Local candidates

| Model | Latency evidence (URL) | Quality evidence | Hardware fit | License | Seam fit |
|---|---|---|---|---|---|
| **Nemotron speech streaming 0.6B** (en-only ckpt preferred) | True incremental chunks 80 ms–1.12 s configurable at inference; 24 ms median post-endpoint finalization (**vendor-claimed**, H100): https://huggingface.co/blog/nvidia/nemotron-speech-asr-scaling-voice-agents | 6.93% avg Open ASR sets @1.12 s chunk (vendor-claimed, English-only ckpt): https://huggingface.co/nvidia/nemotron-speech-streaming-en-0.6b ; only 11.7% on independent TypeWhisper dictation bench: https://typewhisper.github.io/typewhisper-benchmark | ~0.7–1.5 GB Q8 GGUF, ggml process, CUDA Turing+ → fits RTX 3060 alongside qwen3-tts, tiny on borg, MLX build exists for Mac: https://huggingface.co/mlx-community/nemotron-3.5-asr-streaming-0.6b | OpenMDW-1.1 / NVIDIA OMLA weights + Apache-2.0 runtime (fine as subprocess dep) | **Best seam fit of the group**: `nemo-speech serve` realtime WS partials/finals/clear map 1:1 onto `Transcript{Final}`/`FlushNow()` |
| **Voxtral Mini 4B Realtime 2602** | Natively streaming, configurable transcription delay 80 ms–2.4 s in 80 ms steps; recommended 480 ms "sweet spot" (**vendor-claimed**): https://huggingface.co/mistralai/Voxtral-Mini-4B-Realtime-2602 | At 480 ms delay, English Fleurs 4.90%, near offline parity (same card, vendor-claimed); hosted "Voxtral Mini Transcribe Realtime 3" on Speko: EOT p50 1.28 s / TTFT 978 ms: https://speko.com/benchmarks/stt | 4B BF16 ≈ 8 GB weights + vLLM → tight-but-possible on V100 32G (fp16), too big for the 3060's 5.6 GB free; not MLX-native | Apache-2.0 (HF card) | Hosted Mistral realtime WS exists (https://docs.mistral.ai/studio/audio/speech-to-text/transcribe-in-realtime) — new adapter; local = vLLM + new WS client |
| Kyutai STT 1B | Native streaming, words ~500 ms after spoken, semantic VAD, ~125 ms flush (vendor-claimed): https://kyutai.org/stt/ | 14.4% TypeWhisper (worst of group): https://typewhisper.github.io/typewhisper-benchmark | ~1–2 GB BF16; Rust moshi-server; MLX/Candle builds | CC BY 4.0 weights (attribution) | Rust WS server → new adapter (medium); en/fr only |
| Parakeet TDT v3 / Rumble / Qwen3-ASR | — settled — | see known table | — | — | covered by repo reviews; no new evidence found |

### 2.2 Hosted candidates (drop-in upgrades to the Deepgram-shaped seam or new vendors)

| Provider/model | End-of-turn + TTFT evidence (independent, Speko p50/p90, https://speko.com/benchmarks/stt) | Notes | Seam |
|---|---|---|---|
| **Deepgram Flux** (current vendor) | EOT 773 ms/1.48 s; TTFT 641 ms/1.19 s. Vendor-claimed "~260 ms end-of-turn detection (p50 at defaults)" + EagerEndOfTurn saves 100–500 ms: https://developers.deepgram.com/docs/flux/nova-3-migration , https://developers.deepgram.com/docs/flux/voice-agent-eager-eot | Speko's EOT number disagrees with the vendor's 260 ms claim by ~3× — treat vendor number as best-case. Model-integrated turn events (`StartOfTurn/EagerEndOfTurn/EndOfTurn/TurnResumed`). | **Existing deepgram-shaped seam** — cheapest integration of any option (meept already ships the adapter; `DeepgramEndpointMs` selector exists but defaults 0) |
| Soniox stt-rt-v6 | EOT 555 ms/2.48 s; TTFT 1.11 s. Semantic endpointing: https://docs.soniox.com/stt/rt/endpoint-detection | High p90 tail on EOT (2.48 s) is a turn-taking risk. | new WS adapter (deepgram-ish shape) |
| AssemblyAI 3.7 Realtime Agent | EOT 478 ms/1.02 s; TTFT 348 ms/450 ms — best hosted p50 combo on Speko | Nov 2026 agent-tuned model: https://www.assemblyai.com/blog/introducing-universal-streaming | new WS adapter |
| Meta Muse Voice Transcribe | EOT 301 ms/584 ms — lowest EOT p50 on Speko | TTFT 728 ms is mid-pack | new adapter |
| Azure MAI-Transcribe-2 Streaming | lowest streaming WER (6.2%) + lowest TTFT p50 (241 ms) on Speko | EOT row not published on the Speko list → `OPEN QUESTION:` Azure EOT latency on Speko | new adapter |

Cross-check source: Artificial Analysis streaming STT leaderboard (same metric family, 55 models): https://artificialanalysis.ai/speech-to-text/streaming

### 2.3 STT ranking (top 2)

**Current baseline (local leg):** whisper.cpp finals-only — 500 ms energy endpoint + cold/warm decode; **no partials** (repo: `stt_whisper.go`, `internal/voice/AGENTS.md`).

1. **Deepgram Flux on the existing phone-leg seam, with `DeepgramEndpointMs` + eager EOT wired** — expected delta: replaces the 500 ms fixed energy wait with model-integrated EOT (vendor-claimed ~260 ms p50; independent 773 ms p50 — expect roughly 0–500 ms saved per turn plus speculative-reply priming); integration cost **lowest** (same vendor, same adapter shape; the selector already exists, default 0 = byte-identical). Caveat: accuracy on Speko is mid-pack (12.8% streaming WER) — an accuracy regression risk vs Nova-3 that must be A/B'd.
2. **Nemotron 0.6B streaming (en) via `nemo-speech serve` on socrates/3060** — expected delta vs whisper.cpp: removes cold start (~0.5–2 s) AND adds partials (feeds `context_warm` + partial-driven barge-in, which whisper cannot); endpointing still external (Silero VAD/`endpointing_ms`), so net time-to-`heard` gain must be measured. Integration cost medium (Go WS client + sidecar, per repo review §8). Accuracy parity-ish with whisper base (11.7% vs 11.6% TypeWhisper).

Not picked: Voxtral Realtime (strong architecture but 4B doesn't fit the 3060 headroom; hosted row slower than the model's own delay config); Soniox/AssemblyAI/Meta (best hosted EOT numbers but each needs a brand-new vendor adapter — only justified if the Deepgram A/B fails). Kyutai STT 1B remains the accuracy-worst option per the repo reviews; unchanged verdict.

`OPEN QUESTION:` Does Flux's EagerEndOfTurn gap (`EagerEndOfTurn` → `EndOfTurn`, vendor docs) hold on meept's telephony audio, and is Nova-3→Flux WER regression acceptable? (vendor claims 200–600 ms saved; independent Speko Flux WER 12.8% streaming vs Nova-3 11.0%)
`OPEN QUESTION:` Nemotron VRAM coexistence with qwen3-tts on the 3060 was never load-tested (repo review §9.5).

---

## 3. Streaming/low-latency TTS leg (M3)

**Current state:** the rank-1 fix from `realtime-tts-options.md` (route to `/v1/audio/speech/pcm-stream`) has **shipped** — `internal/voice/AGENTS.md` QWEN3 TTS WIRE CONTRACT pins vendor `qwen3` to pcm-stream with length-prefixed frames; measured [LIVE] ~0.37 s first audio (2026-11-18, socrates:8001). The clone `vc_ce7d47c6` resolves server-side.

### 3.1 Candidates (clone constraint = decisive filter, per repo doc)

| Model | First-audio evidence (URL) | Quality/clone | Hardware fit | License | Seam fit |
|---|---|---|---|---|---|
| Qwen3-TTS pcm-stream (current) | ~0.37 s [LIVE measured]; faster-qwen3-tts TTFA 156–241 ms on 4090/H100 (**vendor-claimed**): https://github.com/andimarafioti/faster-qwen3-tts | keeps `vc_ce7d47c6` zero-re-clone | socrates 3060 (resident) | Apache-2.0 | shipped |
| **ZONOS3-Mini** (Zyphra) | TTFC 80 ms H100, <150 ms M3 Air (**all vendor-claimed**, no independent local measurement): https://huggingface.co/blog/Zyphra/zonos3-mini ; native MLX server streams progressive prefix chunks: https://github.com/Zyphra/ZONOS3-Mini/blob/main/servers/mlx/README.md | #1 open-weight on ZTTS2-Eval (arXiv:2611.16525); **re-clone required** (ID does not port) | M2 Ultra via MLX server (owner Mac :8003 box); 44.1 kHz → resample | Apache-2.0 weights / MIT runtime | v2 API ≠ `/v1/audio/speech` → thin adapter |
| **Kyutai Pocket TTS** | ~35 ms first chunk, RTF ≈8.9× (independent, Apple Silicon): https://github.com/mewc/pocket-tts-lab ; ~200 ms vendor-claimed on 2 CPU cores: https://kyutai-labs.github.io/pocket-tts/ | zero-shot 5 s ref, exportable `.safetensors` voice; **re-clone required**; gated weights | CPU-only — runs on Mac or socrates CPU, no GPU contention | MIT code / CC-BY-4.0 weights (some bundled voices CC-BY-NC — check per voice) | `pocket-tts serve` "OpenAI-compatible-ish" `/v1/audio/speech` + `/v1/audio/voice-clone` → thin adapter |
| Higgs Audio v2 (MLX/vLLM) | vLLM TTFB ~650 ms community-measured, open issue: https://github.com/boson-ai/higgs-audio/issues/37 | zero-shot clone; MLX streaming via overlap-add (merged PR): https://github.com/Blaizzy/mlx-audio/pull/669 | 3B → Mac or 3060-tight | Apache-2.0 (Boson card) | new adapter; **~650 ms is worse than current [LIVE] 0.37 s** → not a win |
| Cartesia Sonic 3.6 (cloud) | ~291 ms TTFA independent-measured, sub-90 ms vendor-claimed: https://apibenchmarks.com/tts/cartesia , https://docs.cartesia.ai/build-with-cartesia/capability-guides/clone-voices | IVC from 10 s ref; clone reference leaves the box | cloud | proprietary | WS-first → new adapter; sends clone ref off-box |
| ElevenLabs Flash v2.5/v4 Turbo (cloud) | ~194–198 ms TTFA independent-measured (Coval): https://www.coval.ai/blog/time-to-first-audio-ttfa-benchmark/ | IVC; **clones cannot be exported** | cloud | proprietary | WS + flush; off-box clone ref |
| Kokoro / Piper / Kyutai TTS 1.6B / VibeVoice / LinnetTTS / F5 / Spark / IndexTTS-2 | fast but **cannot clone a new speaker** (disqualified, per repo doc §4.5 with URLs) | — | — | several license traps | — |

### 3.2 TTS ranking (top 2)

1. **Stay on qwen3 pcm-stream; stack the remaining server-side tuning** (cache `vc_ce7d47c6` reference latents, re-benchmark `chunk_size` 1/2 on an idle box — `Qwen3ChunkSize` selector already exists default 4, local 1/2 measurements were noisy per `internal/voice/AGENTS.md`). Expected delta: 0.37 s → ~0.15–0.25 s plausible (upstream 240 ms chunk_size=1 on Jetson, faster-qwen3-tts 156–241 ms on 4090/H100 — vendor-claimed upper bounds). Integration cost: near-zero.
2. **ZONOS3-Mini on the owner Mac's MLX server** — expected delta: vendor-claimed <150 ms TTFC (unproven locally) vs 0.37 s current, i.e. potentially ~2–3×; integration cost medium (new adapter + re-clone + A/B voice fidelity). Preserves the pipeline shape (`TTSProvider` returns streaming ReadCloser).

Only if both stall: Kyutai Pocket TTS (best *measured* sub-100 ms, CPU-only, exportable voice) — same re-clone + adapter cost class as ZONOS3.

`OPEN QUESTION:` No independent first-audio measurement of ZONOS3-Mini on Apple Silicon exists; the <150 ms M3 Air figure is vendor-claimed and M2 Ultra behavior is unmeasured.
`OPEN QUESTION:` Whether the ZONOS3 re-clone (and Pocket re-clone) reproduces `vc_ce7d47c6`'s speaker identity acceptably — requires the preserved reference WAV + A/B (repo doc §2.2 flagged locating it).

---

## 4. Hosted omni leg (M4a)

**Current state:** Gemini Live (`gemini-3.8-live`, frozen wire contract) + Qwen omni realtime (`qwen3.8-omni-flash-realtime`, frozen wire contract, ~702 ms repo-measured cloud TTFA). Repo's own local-omni anchor: Qwen3-Omni-30B-A3B local ≈145.7 s TTFA — local omni via that family is a non-starter.

| Candidate | Latency evidence (URL) | Quality / notes | Hardware | License | Seam fit |
|---|---|---|---|---|---|
| **OpenAI gpt-realtime** (`gpt-realtime-2.1` et al.) | No official latency number published; third-party WebRTC measurement of the 2025 Realtime API exists (https://webrtchacks.com/measuring-the-response-latency-of-openais-webrtc-based-real-time-api/ , gpt-4o-realtime era) | speech-to-speech + tools + server/semantic VAD; docs: https://developers.openai.com/api/docs/guides/realtime-conversations | hosted | proprietary | Realtime WS/WebRTC — same event family as the frozen Qwen contract (session.update/append/commit/cancel), so a third adapter is incremental |
| **Ultravox Realtime** (fixie/Inworld) | No published ms number in docs (`OPEN QUESTION:` independent hosted latency): https://docs.ultravox.ai/overview ; positioned as open-weight alternative to GPT-4o Realtime: https://www.ultravox.ai/blog/ultravox-an-open-weight-alternative-to-gpt-4o-realtime | open-weight model (v0.7, Dec 2025) + hosted realtime; 26 languages, tools, voice cloning; **acquired by Inworld** (platform-continuity risk): https://www.ultravox.ai/ | hosted, or self-host the open weights (GPU size `OPEN QUESTION:` per version) | open weights (per HF org; exact per-checkpoint license `OPEN QUESTION:`) | hosted realtime WS; also the only candidate self-hostable at moderate size |
| GLM-4-Voice (9B) | No published TTFA; local deployment community threads exist: https://github.com/zai-org/GLM-4-Voice/issues/25 | end-to-end spoken chatbot, zh/en (arXiv:2412.02612): https://arxiv.org/abs/2412.02612 | 9B + int4 community quant: https://huggingface.co/cydxg/glm-4-voice-9b-int4 | per HF card (`OPEN QUESTION:` current license terms) | no realtime-WS server shipped — DIY streaming loop; 2024-era model |
| Step-Audio 2 mini | vLLM streaming backend recommended; no published TTFA (`OPEN QUESTION:`): https://github.com/stepfun-ai/Step-Audio2 ; vLLM-Omni online serving: https://docs.vllm.ai/projects/vllm-omni/en/latest/user_guide/examples/online_serving/step_audio2/ | strong open omni (arXiv:2507.16632); VRAM Q&A in HF discussion unanswered in fetched page: https://huggingface.co/stepfun-ai/Step-Audio-2-mini/discussions/2 | large (`OPEN QUESTION:` measured VRAM) — exceeds the 3060, V100 32G marginal | Apache-2.0 (repo) | vLLM-Omni speech API → same `initial_codec_chunk_frames` TTFA lever the TTS doc cites (https://github.com/vllm-project/vllm-omni/pull/1583) |
| MiniCPM-o 2.6 | Duplex TTFS **unresolved in open issue** (no number): https://github.com/OpenBMB/MiniCPM-o-Demo/issues/3 | GPT-4o-class claim is vendor-claimed: https://openbmb.vercel.app/minicpm-o-2-6-en | 8B class | per repo (Apache family, `OPEN QUESTION:`) | web-demo server only — not a production seam |
| Sophon-Realtime v2 | **See §5 — better classified as local duplex**, but also offers a hosted-API trial + OpenAI-GPT-Live-compatible protocol: https://github.com/adventists-ai/sophon-realtime | — | — | Apache-2.0 | OpenAI Realtime/GPT-Live-compatible wire — near-drop-in for the omni adapter family |

### 4.1 Omni ranking (top 2)

1. **OpenAI gpt-realtime as a third hosted omni vendor** — expected delta vs Gemini/Qwen legs: unknown until measured (no official number; `OPEN QUESTION:`), but it is the only major hosted omni meept does NOT yet cover, its wire family matches the frozen adapter contract, and it hedges the Gemini/Qwen outage + posture scenarios the omni router handles. Integration cost: low-medium (new adapter row + keys; router pattern already vendor-agnostic per `internal/voice/AGENTS.md` omni section).
2. **Ultravox Realtime** — the only candidate that is BOTH hosted and open-weight (escape hatch from hosted lock-in; posture story: self-host on socrates V100 32G if the checkpoint fits). Integration cost medium; platform continuity (Inworld acquisition) is a real risk.

Not picked: Step-Audio 2 mini / GLM-4-Voice / MiniCPM-o (no realtime wire, no published latency, local VRAM unknown — none beats the frozen Qwen/Gemini legs on evidence); local Qwen3-Omni is refuted by the repo's own 145.7 s measurement.

`OPEN QUESTION:` gpt-realtime voice-to-first-audio on a US-West → Denver path (no official number; needs a probe or third-party 2026-era measurement).
`OPEN QUESTION:` Ultravox per-checkpoint license + self-host VRAM for v0.7.

---

## 5. Local duplex leg (M4b)

**Current state:** Haru-4B via speech.cpp — phatic social audio over an authoritative cascade, ~10.2 GB RSS/F16, L16@16k only, duck cap 130 frames (repetition loops beyond), inject speaker_mix only (repo docs). Its *role* is narrow (backchannels + deferrals), so any replacement must be judged on the same phatic + duck choreography.

| Model | Latency evidence (URL) | Quality/duplex behavior | Hardware fit | License | Seam fit |
|---|---|---|---|---|---|
| **Sophon-Realtime v2** (adventists-ai) | "As fast as 0.25 s from end of your sentence to first word, one H100" (**vendor-claimed**, self-run); Mac build ~1.1 s after a short question (M1 Ultra, vendor-quoted): https://github.com/adventists-ai/sophon-realtime | Full-duplex (listens+speaks simultaneously), never takes over on "mm-hm" (0% vs v1 34.5%), stops for 100% of interruptions, parallel thinking stream, zero-shot voice cloning, LiveKit/Pipecat integrations; Big Bench Audio 97.1 — self-run, ahead of OpenAI realtime per the same README (**vendor-run benchmarks**) | 29B: 80 GB fp / 32 GB 4-bit / ~23 GB Apple-silicon Mac → **fits the owner Mac (64 GB)**; socrates V100 32G marginal; borg VRAM `OPEN QUESTION:` | Apache-2.0 | **OpenAI Realtime / GPT-Live-compatible protocol** + vLLM-Omni or MLX offline — closest thing to a drop-in for the hosted-omni adapter family while running local |
| Moshi / moshika checkpoints (Kyutai) | full-duplex by architecture; ~200 ms theoretical latency class (no current first-party ms number fetched — `OPEN QUESTION:`): https://github.com/kyutai-labs/moshi , checkpoints: https://huggingface.co/collections/kyutai/moshi | 7B speech-text foundation, full-duplex dialogue; MLX/BF16 + candle builds; dated quality vs 2026 models | 7B BF16 ≈ 14 GB → Mac or V100; candle quant smaller | per-checkpoint (moshika cards; `OPEN QUESTION:` exact license per ckpt) | Rust moshi-server (same runtime class as Kyutai STT) → new adapter |
| Kyutai Unmute (cascade wrapper) | "reads back latency numbers" doc: https://unmute.ai/optimization/latency ; STT semantic VAD + TTS streaming wrap any text LLM: https://kyutai.org/blog/2025-05-22-unmute/ | NOT full-duplex — it is a better cascade; competes with Haru's *role* (instant backchannels) rather than its architecture | = Kyutai STT + TTS hosts | mixed (CC BY weights) | would replace Haru's duck/inject choreography with STT-EOT-driven fillers — larger contract change |
| Haru-4B (current) | spike-measured (repo); repetition-loop duck cap 130 frames | proven phatic posture, cascade-authoritative | Mac (10.2 GB RSS) | per higurashi-ai (`OPEN QUESTION:` license) | shipped |

### 5.1 Duplex ranking (top 2)

1. **Sophon-Realtime v2 on the owner Mac (MLX offline build)** — expected delta vs Haru-4B: strictly more capable (full reasoning answers, not just phatics; 0.25 s stop→first-word vendor-claimed vs Haru's spike-class phatic latency), zero-shot cloning could eventually retire the `vc_ce7d47c6`-porting problem on THIS leg, and the OpenAI-GPT-Live-compatible protocol means the omni adapter family could serve it. Expected end-to-end on Mac ≈1.1 s (vendor-quoted M1 Ultra) — slower than the H100 number; still far faster than the current cascade's 2–10 s first-answer problem documented in `voice-audio-path-standards.md` §3. Integration cost: **high** (29B serving, new leg semantics, duck/played contracts would need a Sophon variant of the haru adapter).
2. **Keep Haru-4B; borrow Sophon's ideas instead** (backchannel suppression: never take over on "mm-hm"; interruption-stop guarantee) — zero integration cost; addresses the known phatic-quality gaps without touching the frozen CH contracts.

Not picked: Moshi (older, no better evidence, extra runtime), Unmute (re-architecture to cascade, not duplex), MiniCPM-o duplex (TTFS unresolved).

`OPEN QUESTION:` Sophon-Realtime v2 latency on the owner's M2 Ultra specifically (vendor quotes M1 Ultra ~1.1 s) and VRAM/RSS headroom next to the MLX :8003 clone server.
`OPEN QUESTION:` borg R9700 VRAM size (determines whether the 32 GB 4-bit build fits there); `OPEN QUESTION:` Haru-4B and moshika checkpoint licenses.

---

## 6. Cross-leg summary for the orchestrator

| Leg | Top pick | Expected delta vs current | Integration cost |
|---|---|---|---|
| STT (hosted upgrade) | Deepgram Flux eager-EOT on existing seam | −0 to −500 ms/turn (vendor-claimed ~260 ms EOT vs 500 ms fixed) | lowest (selector exists) |
| STT (local streaming) | Nemotron 0.6B en via nemo-speech serve | kills cold start (~0.5–2 s) + adds partials | medium |
| TTS | stay qwen3 pcm-stream + latent caching + chunk_size A/B | 0.37 s → ~0.15–0.25 s (vendor-claimed bounds) | near-zero |
| TTS (alternate engine) | ZONOS3-Mini MLX on Mac | <150 ms vendor-claimed (unproven) | medium + re-clone |
| Omni (hosted) | gpt-realtime third vendor | unknown until probed | low-medium |
| Omni (open/self-host hedge) | Ultravox Realtime | unknown | medium |
| Duplex local | Sophon-Realtime v2 (Mac MLX) as *evaluation*, else keep Haru-4B | ~1.1 s first answer on Mac (vendor-quoted) vs cascade 2–10 s | high |

**Highest-confidence, lowest-risk actions in order:** (1) wire `DeepgramEndpointMs` + Flux eager EOT with paired fixtures; (2) TTS latent caching + idle-box chunk_size A/B; (3) pilot Sophon-Realtime v2 offline on the Mac; (4) Nemotron pilot per the existing repo review's §8 plan. Every numeric claim above is vendor-claimed, benchmark-reported, repo-measured, or explicitly `OPEN QUESTION` — nothing was reproduced locally for this leaf.
