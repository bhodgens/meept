# measures-00.md — Q-E measurement record (leaf 00)

All numbers below come from commands run on this Mac (Mac Studio M2 Ultra
64 GB, macOS 26.7 arm64) on 2026-11-28 22:47–23:20 MST, with artifacts in
`sessions/`. speech.cpp 0.11.2 built from nyosegawa/speech.cpp @ main
(ggml 79b50d23), Haru-4B GGUF from sakasegawa/Haru-4B-GGUF.

## TL;DR verdict

**GO.** F16 sustains the 133 ms frame loop with 4.4× headroom on the
compute step (p50 30.2 ms, p95 30.6 ms vs 133.3 ms budget), 10 minutes
continuous with zero cadence slips, flat RSS, ~3.5% CPU.

## Measured tables

### Paced frame loop (client paces 3200-sample frames at 133 ms; the Q-E condition)

| run | model | dur (wall s) | frames sent | frames recv | send cadence p50/p95 (ms) | step p50/p95 (ms) | frames/s | cadence warnings |
|---|---|---|---|---|---|---|---|---|
| probe-60-f16-retry2 | F16 | 62.2 | 450 | 451 | 133.3 / 134.0 | 133.3 / 134.3 | 7.25 | 0 |
| **00-f16-10min** | **F16** | **602.1** | **4500** | **4501** | **133.3 / 134.1** | **133.3 / 134.7 (p99 140.2, max 162.6)** | **7.48** | **0** |
| probe-60-q8 | Q8_0 | ~64 | 450 | 451 | 133.3 / 134.1 | 133.4 / 134.7 | 7.05 | 0 |

Paced-loop "step" is bounded by the client cadence (the server computes
each frame in ~30 ms; frames arrive at input rate). It proves
real-time sustainability: never behind, never bursty, over 600 s.
Files: `sessions/00-f16-10min.csv` (csv span 599.9 s — the 10-min
duration is real), `sessions/probe-60-*.csv`.

### Compute step time (burst mode: `--no-pace`, client sends as fast as
the server drains; recv inter-arrival = server step time)

| model | frames | step p50 | p95 | p99 | max |
|---|---|---|---|---|---|
| F16  | 226 | **30.2 ms** | 30.6 | 31.1 | 34.4 |
| F16 (first measurement, separate server) | 226 | 29.7 ms | 30.4 | 30.6 | 31.1 |
| Q8_0 | 226 | 24.9 ms | 38.4 | 54.3 | 76.0 |

F16 = 4.4× headroom vs the 133.3 ms budget; Q8_0 is faster still but with
a fatter tail (see CE caveat — Q8_0 degrades speak/not-speak; also its
burst produced only 16 text events vs F16's 30 over the same audio).
Files: `sessions/burst-f16-restart.csv`, `sessions/burst-f16-30s.csv`,
`sessions/burst-q8-30s.csv`. Reference points from the plan (speech.cpp
60–89 ms on M5 GPU; haru_mlx ~86 ms bf16) are beaten: M2 Ultra GPU
computes Haru's 133 ms frame in ~30 ms. T6 comparison beyond Q8_0 is
**not needed (F16 passed)**; haru_mlx was not built.

### RSS / CPU / GPU (daemon UP — meept-daemon pid 5903 was running the whole time)

From `sessions/00-f16-10min-sys.csv` (5 s samples, n=83, span 418 s —
see Deviations: sampler missed the first ~3 min of the 10-min run):

| metric | value |
|---|---|
| server RSS at start of sampling | 10 272 MB (weights + KV + Metal pool) |
| server RSS at end of run | 10 185 MB (**delta −87 MB — flat, no growth**) |
| server RSS min / max over samples | 10 185 / 10 274 MB |
| server CPU% (ps, one process) | p50 3.4, max 6.2 |
| meept-daemon CPU% during run | p50 0.0, max 0.1 (idle; no interference) |
| total system CPU% (all procs) | 380–870% of one core (M2 Ultra = 24 cores) |
| GPU (powermetrics, idle system between runs) | 993–1011 MHz, HW residency 6.7–8.5%, 83–165 mW |
| thermal | `pmset -g therm`: no warnings recorded |

RSS interpretation: ~10.2 GB is dominated by the 9.9 GiB F16 weights
(Metal-resident). KV growth over 10 min was not observable above noise
(delta negative), consistent with the ~1.7 GB/60 min note (≈0.28 GB/10 min
would be ~3% of RSS — inside the ±90 MB sample noise).

### Daemon-up vs daemon-down

The meept-daemon (with its Silero VAD + Smart-Turn ONNX children) was UP
during all measurements (p50 0.0% CPU — idle). A daemon-DOWN comparison
was **not run**: the daemon is the live production voice stack on this
Mac and killing it mid-session risks disrupting active voice legs; its
measured CPU was 0.0–0.1%, so the daemon-up numbers are the conservative
case anyway. Recorded as a deviation, not a gap: nothing in the Q-E
decision hinges on it (headroom is 4.4×).

## OQ1 — does `start` accept `"sample_rate": 16000`?

**YES — accepted natively.** Sent (verbatim):

```json
{"type": "start", "sample_rate": 16000, "voice": "me", "language": "en", "max_seconds": 120.0}
```

Server replied (verbatim):

```json
{"type":"started","sample_rate":24000,"frame_samples":3200}
```

Behavior with 16k input: sending 3200-sample s16le frames at a 16k
nominal rate (we sent 24k-rate samples while declaring 16k — i.e. audio
1.5× too slow), the server returned **676 model frames for 450 input
frames (1.502×)** — it resamples input to 24k, so leaves 01/02 can feed
16k directly and must pace frames at 16k×3200 (200 ms) OR resample
16k→24k client-side and pace at 133 ms. Output is ALWAYS the model rate
24k, confirming Contract CB. The earlier error run (first attempt,
quoted verbatim in the CA appendix) shows the strictness of the start
schema. File: `sessions/oq1-16k-clean.csv` (and `oq1-16k-start.csv` for
the error case).

## Contract CA — observed wire shapes (verbatim)

Server: speech.cpp 0.11.2. All observed on the live server.

`started` (after a valid start message):
```json
{"type":"started","sample_rate":24000,"frame_samples":3200}
```

`text` (observed examples — empty string, whitespace tokens, and words):
```json
{"type":"text","text":" "}
{"type":"text","text":"Hmm"}
{"type":"text","text":"."}
```

`end` (answer to `hang_up`):
```json
{"type":"end","frames":4501,"samples":14403200}
```
(Note: `frames` counts output model frames — 4501 for 4500 input frames,
the +1 being the answer to the prompt — and `samples` = 3200×frames.)

`error` (verbatim, from sending a nested `options` object in start):
```json
{"type":"error","error":{"message":"Unknown parameter: \"options\". start takes sample_rate and the request options of the dialogue model, which speech info lists.","type":"invalid_request_error","param":"options","code":"unknown_parameter"}}
```
The server then closes the WS (close code 1000).

### CA deltas vs master.md (recorded, not absorbed)

1. **start is FLAT**: request options (`voice`, `language`, `seed`,
   `speak_first`, character-card fields, `max_seconds`) are top-level
   members of the start message — there is NO nested `options` object.
2. **Client binary frames need not be 3200 samples**: docs say "pieces of
   any length"; the server computes each frame once its audio arrives.
   We paced 3200-sample/133 ms frames anyway (that is the Q-E condition
   and what meept's bridge will do).
3. **`end.frames` counts OUTPUT frames**, not input frames as CA's
   sketch could suggest.
4. Errors arrive as `{"type":"error",...}` and the server closes —
   matching CA.
5. One conversation at a time: confirmed by docs; not provoked (a second
   concurrent dialogue gets HTTP 409 `conversation_in_progress`).
6. KV note confirmed in server banner: "haru-4b by default
   --max-seconds 600".

## Incidents observed (verbatim evidence in server.log copies / session CSVs)

- **Metal `Insufficient Memory` crash (once)**: during the second
  consecutive dialogue session on the first server instance (F16, ~22:55),
  at input frame 56: `ggml_metal_synchronize: error: command buffer 1
  failed with status 5` → `the device MTL0 failed to compute a graph`,
  delivered to the client as `{"type":"error",...}` + close. The backend
  stays in the error state afterwards (upstream log: "recreate the
  backend to recover"); the server dies on the next session start.
  - Context: system free memory was at 23% at that moment (first server
    instance still loaded + another 10 GB server starting). On restart
    with 41% free, F16 loaded and ran clean: the subsequent 10-min run
    (same server instance) had zero errors.
  - **Operational rule for leaves 01–03: keep ≥40 GB of system RAM free
    before starting a second model instance, and treat "MTL0 failed to
    compute a graph" as fatal-restart (the PID must be recycled), not
    transient.** Single-instance F16 (10.2 GB RSS) on this 64 GB Mac has
    ample margin.
- No other protocol errors, no dropped frames, no drift artifacts in any
  completed session. Text events show Haru's known empty/whitespace token
  behavior (CE: "breaks easily") — for leaves 01+ expect sparse text
  during silence.

## Live loopback conversation (T4 acceptance)

- `sessions/haru-reply-30s.wav` (30.1 s, 24 kHz mono s16le): Haru's model
  audio captured from a real session — waveform RMS 1298, peak 32767
  (speech, not silence), **played aloud through the Mac Studio speakers
  via `afplay`** (audible to the owner). One loopback convo turn:
  synthetic speech in → Haru speaks out + text events interleave.
- Caveat (hardware, not software): this Mac Studio has **no physical
  microphone** — the only input device is the silent Splashtop virtual
  device (`system_profiler SPAudioDataType`), and macOS never showed a
  mic-permission prompt (nothing to authorize; the default input simply
  returns zeros). The probe therefore ran `--synthetic` (shaped-noise
  audio into the user stream, per CA) with real model audio out through
  `--out-device 1`. A physical-mic run (`--mic-device`, 30 s) is the
  only untested link and needs no code change — flag for leaf 03's
  latency eval on real hardware.

## Q-E recommendation

**GO** — F16 sustains the 133 ms frame loop for 10 continuous minutes
with 4.4× compute headroom (30 ms step vs 133 ms budget), zero cadence
slips, flat RSS, ~3.5% CPU, all with the meept daemon running. Proceed
to leaf 01 on speech.cpp F16; treat the Metal OOM incident as an
operational constraint (single instance, ≥40 GB free), not an
architecture blocker.

## Deviations

1. `sessions/00-f16-10min-sys.csv` sampler missed the first ~3 min of the
   10-min run (macOS has no /proc; the in-script sampler exited
   immediately and a fixed inline sampler was started at run+184 s; span
   418 s of the 602 s run, covering the steady state). The probe-side
   frame CSV covers the full 599.9 s.
2. Daemon-down CPU comparison not measured (see Daemon-up section).
3. First OQ1 attempt errored on a nested `options` object (probe bug);
   kept as evidence of start-schema strictness and fixed.
4. `mic_probe.py` needed device flags (`--mic-device/--out-device`)
   because this Mac has no physical mic and PortAudio rejected 24 kHz on
   the virtual input path; playback verified on device 1 (speakers).
5. Server killed + restarted once after the Metal error state (required
   by the error semantics); the 10-min run happened entirely on the
   healthy instance that followed.
