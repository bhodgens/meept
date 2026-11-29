# 03 — Score Sheet: Voice-Identity A/B (Q-D) — Haru vs qwen3-TTS, voice `vc_ce7d47c6`

> **⚠️ INVALID-FOR-GO FLAG (per orchestrator ruling, 2026-11-29):** the real
> `vc_ce7d47c6` reference audio is NOT extractable in this session (socrates
> lookups consent-blocked). Per leaf 03's T5 rule, the Haru side of this A/B
> uses the SUBSTITUTE clip `voice/me.wav` (sha256
> `f8710aaccd21dacb39839fafe039b75cab023202705100b72ceee3541cf710fe`,
> 15.0 s, 24 kHz mono s16). The qwen3-TTS side IS the real server-side clone
> (voice id `vc_ce7d47c6` rides the request; no reference audio is sent per
> Contract CD). **The two sides do NOT share the same reference clip, so any
> listener verdict on this sheet CANNOT support a GO decision.** Re-run with
> the real reference before GO. Asymmetry: Haru = substitute ref, qwen3 =
> real clone.

## Clip inventory (all 24 kHz mono s16, peak-normalized, afinfo-verified)

Utterances (fixed sentences):

| # | Sentence |
|---|----------|
| s1 | "Hello, and welcome back to the show." |
| s2 | "The weather today is sunny with a chance of rain." |
| s3 | "I will be here all week, so come on down and say hello." |

| File | Side | Duration | Notes |
|---|---|---|---|
| `sessions/03-ab-haru-s1.wav` | Haru (`--add-voice me=me.wav`) | 1.77 s | ASR-verified verbatim |
| `sessions/03-ab-haru-s2.wav` | Haru | 2.40 s | ASR-verified verbatim |
| `sessions/03-ab-haru-s3.wav` | Haru | 6.75 s | ASR: "…so come on down today and say hello" (one inserted word) |
| `sessions/03-ab-qwen3-s1.wav` | qwen3-TTS (`vc_ce7d47c6`) | 2.14 s | |
| `sessions/03-ab-qwen3-s2.wav` | qwen3-TTS | 2.94 s | |
| `sessions/03-ab-qwen3-s3.wav` | qwen3-TTS | 3.21 s | |
| `sessions/03-ab-pair-s1.wav` | interleave pair haru→qwen3 | 4.7 s | 0.35 s gap |
| `sessions/03-ab-pair-s2.wav` | interleave pair | 5.7 s | |
| `sessions/03-ab-pair-s3.wav` | interleave pair | 10.3 s | |

Source config: Haru side spoken by the Haru-4B dialogue model under a
repeat-exactly persona card (voice `me`; temperature default; one sentence
per take, take sliced from a longer session by speech-segment boundaries;
see findings.md T8 footer for the exact server command + hashes). qwen3
side: `POST http://socrates:8001/v1/audio/speech/pcm-stream`
`{"text": <sentence>, "voice": "vc_ce7d47c6", "chunk_size": 4}`. No seed
either side (Haru dialogue seed unset; qwen3 endpoint takes no seed param).

## Verdict scale

| Verdict | Meaning |
|---|---|
| same | Cannot tell them apart |
| near-same | Same voice, small prosody/recording-quality differences |
| distinguishable | Same speaker "ish", but clearly different takes/voices |
| obviously-different | Two different people |

## Pairs (listen blind: A then B, in order)

| Pair | A | B | Listener | Verdict | Free note |
|---|---|---|---|---|---|
| 1 | `03-ab-pair-s1.wav` | — | _PENDING-LISTENERS_ | | |
| 2 | `03-ab-pair-s2.wav` | — | _PENDING-LISTENERS_ | | |
| 3 | `03-ab-pair-s3.wav` | — | _PENDING-LISTENERS_ | | |

Instructions to the listener: for each pair file you hear the SAME sentence
spoken twice — first by Haru (the duplex front-end), then by the qwen3-TTS
brain voice. Answer: (a) verdict from the scale; (b) free note (what differs:
pitch, timbre, cadence, recording quality, accent).

## Results

**PENDING-LISTENERS.** The orchestrator administers the listening session
(owner + ≥ 2 listeners per leaf 03 T6; if fewer than 2 extra listeners are
available, owner-only + note here). **Fill verdicts above, then copy the
agreed Q-D verdict into findings.md.** Until that happens, and until the
real `vc_ce7d47c6` reference replaces the substitute, Q-D has no GO-quality
evidence.

## Bonus row (optional, labeled ESTIMATE)

Optional embedding-distance check via any speaker-verification model:
*not run in this spike* (no SV model wired into the rig). If run later,
record model, cosine distance, and the ESTIMATE label here.
