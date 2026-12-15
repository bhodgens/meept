# Better-models scan - research leaf (web)

> **For the implementing agent:** You are a read-only researcher. You
> write exactly ONE report file. Do NOT commit. You do NOT modify any
> source file, do NOT commit. Working directory: /Users/caimlas/git/meept.

## Meta

- **Parent:** ../master.md
- **Scope:** For each voice leg class - hosted omni (gemini/qwen
  speech-to-speech), local duplex (Haru-4B), turn-based cascade (STT ->
  LLM -> TTS) - find BETTER current models/providers with concrete
  latency evidence. This is the "look online for better models" half of
  the owner ask; SSM families are covered by sibling leaf 02 - do NOT
  duplicate that, but you MAY reference SSM-adjacent speech models.
- **Dependencies:** none
- **Estimated Context:** ~70K
- **Budget:** wall 30m | tool calls 60 | thinking full
- **Concurrency Group:** A

## Goal

Produce `REPORT.md` (orchestrator moves it to
`plans/20261215-ssm-voice-latency/01-research/03-model-scan-report.md`):

1. **Per-leg current state** (grep the repo + `internal/voice/AGENTS.md`
  for what is deployed today - STT: deepgram cloud + whisper.cpp local
  (finals only, no partials); TTS: qwen3 pcm-stream local clone + openai
  cloud; omni: gemini live + qwen omni realtime; duplex: Haru-4B speech.cpp;
  LLM: the daemon's configured roster incl. LFM2 variants).
2. **Candidate table per leg**: streaming STT upgrades (e.g. Parakeet
  TDT streaming, Qwen3-ASR, Nemotron ASR - note the repo already has
  review docs for these under docs/research/ - READ THEM FIRST and cite
  their verdicts rather than re-litigating), streaming/low-latency TTS
  (e.g. streaming-capable local TTS, chunked cloud TTS), omni provider
  alternatives (gpt-realtime, ultravox, GLM-4-Voice, Qwen3-Omni,
  MiniCPM-o,Step-Audio 2, hosted vs local), duplex local models
  (Moshi/Kyutai checkpoints, other speech-to-speech). Columns: model,
  first-audio/TTFT latency evidence (URL), quality evidence, hardware
  fit (Mac Studio local, socrates V100/3060, borg R9700/Strix), license,
  integration seam fit (does it drop into an existing provider seam:
  deepgram-shaped STT / openai-shaped TTS / hosted omni websocket).
3. **Recommendation ranking** per leg: top-2 candidates with expected
  latency delta vs current, integration cost, and OPEN QUESTIONs.

Every claim carries a URL. Vendor self-reported latency numbers must be
labeled `vendor-claimed`. Unverifiable -> `OPEN QUESTION:`.

## Context

- Repo latency reviews already on disk (read first, cite verdicts):
  `docs/research/parakeet-tdt-v3-seam-review.md`,
  `docs/research/qwen3-asr-06b-review.md`,
  `docs/research/nemotron-35-asr-review.md`,
  `docs/research/rumble2flash-review.md`,
  `docs/research/realtime-tts-options.md`,
  `docs/research/qwen-omni-realtime-wire.md`,
  `docs/research/gemini-live-wire.md`,
  `docs/research/voice-audio-path-standards.md`.
- Haru-4B: deployed via speech.cpp engine pool, ~10.2 GB RSS per F16
  instance, L16@16k only, duck cap 130 frames (see
  `docs/workflows/haru-leg.md`).
- Hardware for local legs: owner Mac (Apple Silicon, MLX server :8003
  for voice clones) + socrates (V100 32G, RTX 3060) + borg (R9700,
  Strix Halo iGPU) reachable via jobd.
- Owner rule: GPL/AGPL fine as subprocess deps, never linked into
  shipped binaries. NEVER install anything - this is a scan only.
- Latency definition: caller stops talking -> first agent audio out
  (with sub-terms: endpointing delay, STT final, LLM first token, TTS
  first byte).

## Tasks

| Task | Objective | Verify |
|------|-----------|--------|
| M1 | Read all listed repo research docs; extract verdicts + measured numbers into a "known" table | doc path + verdict per row |
| M2 | Web-scan STT candidates (streaming capable, endpointing quality) | URL + latency evidence per candidate |
| M3 | Web-scan TTS candidates (streaming first-byte) | URL per candidate |
| M4 | Web-scan omni/duplex candidates (hosted + local runnable) | URL per candidate |
| M5 | Per-leg ranking + expected deltas + OPEN QUESTIONs; write REPORT.md | structure matches Goal |

## Self-Verification Checklist

- [ ] Repo research docs read FIRST and cited (no re-litigating settled verdicts)
- [ ] Every candidate has URL + license + hardware-fit note
- [ ] Vendor numbers labeled vendor-claimed; no fabricated bars
- [ ] No source file modified

## Completion Report Format

1. REPORT.md absolute path
2. Top pick per leg, one line each
3. Deviations: none / list
