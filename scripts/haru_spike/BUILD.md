# BUILD.md — Haru-4B duplex spike rig (leaf 00)

Everything here was executed and verified on this Mac (Mac14,14 = Mac Studio
M2 Ultra, 64 GB, macOS 26.7 arm64) on 2026-11-28.

## T1 — speech.cpp build (macOS arm64, Metal)

```sh
git clone --recurse-submodules --depth 1 https://github.com/nyosegawa/speech.cpp.git ~/git/speech.cpp
cd ~/git/speech.cpp
cmake -B build              # Metal on macOS (ggml submodule pins nyosegawa/ggml 79b50d23)
cmake --build build --config Release -j 8
```

- Produces `build/speech` (12 MB) + `build/libspeech.4.dylib`.
- Version at build time: **speech.cpp 0.11.2** (VERSION file).
- Verify: `./build/speech --help` lists `serve` (plus `worker`, …).
- Build wall time: ~10 min (8 threads). No Gatekeeper quarantine prompt
  (locally compiled binaries are not quarantined).

Delta vs. plan: the plan's `make -j8` line does not exist upstream; the
upstream documented path is cmake (used above). `speech serve` does NOT take
`--talk.max-seconds`; the flag is plain `--max-seconds` (a request option
that doubles as a serve default).

## T2 — Haru-4B GGUF weights (stay OUTSIDE the repo)

Disk check before download: `df -h /` → 151 GB available (84% used) — OK.

```sh
hf download sakasegawa/Haru-4B-GGUF Haru-4B-F16.gguf  --local-dir ~/.cache/haru-gguf
hf download sakasegawa/Haru-4B-GGUF Haru-4B-Q8_0.gguf --local-dir ~/.cache/haru-gguf
```

Measured files (`ls -lh ~/.cache/haru-gguf`):

| file | size on disk | HF-listed |
|---|---|---|
| Haru-4B-F16.gguf  | 9.9 GiB | 10.6 GB |
| Haru-4B-Q8_0.gguf | 6.2 GiB | 6.62 GB |

F16 download took ~9 min; Q8_0 ~7 min (hf/xet, no resume needed). The repo
also publishes Q6_K/Q5_K/Q4_K (5.61/5.05/4.52 GB) — not downloaded.

## T3 — reference voice clip

```sh
ffmpeg -y -i ~/git/rebellion-the-game/training/tts_pipeline/refs/scottish_ref_3a_15s.wav \
    -ar 24000 -ac 1 -c:a pcm_s16le scripts/haru_spike/voice/me.wav
```

`afinfo`: 1 ch, 24000 Hz, Int16, 15.0 s — meets the 3 s–3 min mono PCM bar.
**FLAG for leaf 03 (Q-D):** this is NOT the `vc_ce7d47c6` clone reference.
`vc_ce7d47c6` lives only on socrates (qwen3-TTS voice id; referenced in
`~/.meept/meept.json5` `employee_leg[].tts_voice`); no clip with that name
exists anywhere on this Mac (searched ~/.meept, voice_clips (JSON payloads
only), mdfind, /Volumes/LLMs). Leaf 03 must re-run voice identity with the
real reference exported from socrates.

## Running the server (loopback only)

```sh
scripts/haru_spike/run_server.sh start                 # F16, port 8091
scripts/haru_spike/run_server.sh start /path/to/Haru-4B-Q8_0.gguf
scripts/haru_spike/run_server.sh status                # + GET /health
scripts/haru_spike/run_server.sh stop                  # kills PID, removes pidfile
```

Flags pinned by run_server.sh: `--host 127.0.0.1 --port 8091
--add-voice me=voice/me.wav --max-seconds 600`. Startup to "Ready" ≈ 40 s
(weights load + Metal warm-up; haru-4b loads in ~9.6 s per server log).

## Probing (mic_probe.py)

Python deps (gitignored venv, never the repo's toolchain):

```sh
python3 -m venv .venv-spike
.venv-spike/bin/pip install websockets numpy sounddevice
```

```sh
.venv-spike/bin/python mic_probe.py --duration 60  --csv sessions/probe.csv --synthetic
.venv-spike/bin/python mic_probe.py --duration 600 --csv sessions/00-f16-10min.csv --synthetic --save-audio sessions/reply.wav
.venv-spike/bin/python mic_probe.py --duration 60  --csv sessions/real-mic.csv   # real mic: --mic-device N if needed
.venv-spike/bin/python mic_probe.py --duration 30  --csv sessions/burst.csv --no-pace  # server max-speed step time
.venv-spike/bin/python mic_probe.py --duration 60  --csv sessions/oq1.csv --start-16k     # OQ1
```

Percentile tools: `analyze_run.py <probe.csv> <sys.csv> <wall_s>` and
`burst_stats.py <probe.csv>`; sampler embedded in `measure_10min.sh`.
