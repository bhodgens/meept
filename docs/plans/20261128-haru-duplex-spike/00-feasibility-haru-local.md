# 00 — Haru-4B Local Feasibility Gate (Q-E) — Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf —
> the RESEARCH GATE for the whole tree. Do ALL tasks below. Do NOT commit —
> the orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files — explore with search_files or
> terminal cat. After writing a file, do NOT read it back — write once and
> stop. Report what you built, files touched, measured numbers, and any
> deviations. TDD does not apply to a research probe: every task ends in a
> *measured artifact on disk*, not a test.

## Meta

- **Parent:** ../master.md (Contracts CA, CB, CE; Decision D1; Test Gate section)
- **Scope:** Install and run Haru-4B locally on the M2 Ultra Mac via
  speech.cpp (fallback: haru_mlx), achieve ONE live loopback
  `/v1/dialogue` conversation with mic+speaker, and measure whether the
  133 ms frame loop is sustainable (Q-E). Gate for leaves 01–03.
- **Dependencies:** none (first leaf; HARD USER GATE after this one)
- **Estimated Context:** ~90K
- **Concurrency Group:** A

## Goal

Prove or disprove that this Mac can serve Haru-4B full-duplex in real time.
Deliverables: (1) a running `speech serve haru-4b` setup with F16 (and a
Q8_0 comparison if F16 fails), (2) a mic↔speaker test script that completes
one natural conversation turn, (3) a measurements table (frames/s, step
time p50/p95, CPU/GPU load, RSS/memory growth), (4) a GO/HOLD/NO-GO
recommendation for Q-E. Everything lives in the isolation worktree
`plan/haru-duplex-spike` under `scripts/haru_spike/` (new dir, untracked
until the orchestrator commits it on the branch).

## Context

- Haru-4B: full-duplex base model, 7.5 Hz frame loop (133 ms / 3200
  samples @ 24 kHz per step), consumes user audio frame → emits model audio
  + text token. Facts frozen in master.md Contract CE — cite HF
  `higurashi-ai/Haru-4B`, `nyosegawa/speech.cpp`, HF
  `sakasegawa/Haru-4B-GGUF`; do not re-derive.
- Reference timings to beat (from research 2026-11-28, estimates until
  this leaf measures): speech.cpp 60–89 ms/frame on M5 GPU; haru_mlx bf16
  ~86 ms. M2 Ultra (64 GB) is UNKNOWN — that is this leaf's headline.
- speech.cpp server protocol: master.md Contract CA (quote
  `docs/server.md` in your report and record any field-level delta).
- The Mac also runs the meept voice child's Silero VAD + Smart-Turn ONNX
  locally (`voice.onnx_runtime_lib=/opt/homebrew/lib/libonnxruntime
  .dylib`) — measure load WITH the daemon running if it is up; note the
  difference if you measure with it down.
- socrates hosts have no GPU headroom (V100 ~28/32 GB used; 3060 fully
  allocated per master Notes) — do not try to run Haru there.

## Verified Anchors

- `internal/voicechild/providers/resample.go` - existing 24k→16k resampler
  (context for CB only; do not modify anything under `internal/`)
- `internal/voice/AGENTS.md` - "QWEN3 TTS WIRE CONTRACT" + L16@16k pair
  socket rules (read-only context; confirms the 16k vs 24k mismatch CB
  states)
- external: https://github.com/nyosegawa/speech.cpp (`docs/server.md`) -
  the serve command + WS protocol this leaf exercises
- external: https://huggingface.co/sakasegawa/Haru-4B-GGUF - F16/Q8 weight
  downloads

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/haru_spike/            # all rig code (worktree branch only)
scripts/haru_spike/run_server.sh   # launches speech serve haru-4b with pinned flags
scripts/haru_spike/mic_probe.py    # WS client: mic in -> speaker out, logs per-frame timings
scripts/haru_spike/measures-00.md  # the Q-E table + GO/HOLD/NO-GO recommendation
CA appendix: observed wire shapes (started/text/end JSON verbatim samples)
recorded in measures-00.md — becomes ground truth for leaves 01/02
```

### What This Leaf Consumes

- [CA /v1/dialogue protocol] - start msg / binary s16le 24k frames /
  started/text/end events - master.md
- [CB rate contract] - mic 16k vs Haru 24k, `sample_rate` start option
  (OQ1) - master.md
- [CE limitations] - F16 recommended; Q8_0 degrades speak/not-speak - master.md

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Build/install speech.cpp with Haru support on macOS arm64 | Create: `scripts/haru_spike/BUILD.md` | `cd <speech.cpp checkout> && make -j8` (or documented cmake line) exits 0 and `speech --help` lists `serve` | binary absent | `speech serve haru-4b --help` prints options | Given a clean worktree; When building per upstream README; Then a `speech` binary runs |
| T2 | Download Haru-4B GGUF F16 (and Q8_0 as fallback) from `sakasegawa/Haru-4B-GGUF`; document exact files + sizes in BUILD.md | Modify: `scripts/haru_spike/BUILD.md` | `ls -lh` of the model dir shows F16 file present, size sane | weights absent | F16 loaded by server without OOM at startup log | Given `hf download`/curl; When loading; Then server reaches "listening" on :8091 |
| T3 | Prepare a reference-voice clip: export/copy a 3 s–3 min clip suitable for `--add-voice me=<clip>.wav` (use the `vc_ce7d47c6` clone reference if locatable in `$MEEPT_HOME`, else any clean 10 s speech clip and FLAG it for 03's Q-D re-run) | Create: `scripts/haru_spike/voice/` + BUILD.md note | `afinfo voice/me.wav` (or `ffprobe`) shows mono PCM, ≥3 s | clip missing | clip loads, server's started frame returns | Given the voice mechanic (ref clip on model audio stream, PersonaPlex-style); When `--add-voice me=…`; Then Haru speaks with that voice |
| T4 | Write `mic_probe.py`: WS client implementing CA — resample mic (16k or device-native) → 24k s16le 3200-sample frames on a 133 ms cadence, print `text` events live, play model audio; timestamp every frame send/recv | Create: `scripts/haru_spike/mic_probe.py` | `python3 scripts/haru_spike/mic_probe.py --duration 60` completes one loopback convo without dropped-cadence warnings | script absent | a ≥ 60 s session logs ≥ 450 frames each direction | Given server on :8091; When speaking into mic; Then Haru replies by voice and text events interleave |
| T5 | Measure: per-frame step time p50/p95, achieved frames/s, process RSS delta over the run, CPU% (daemon up AND down), GPU/PowerMetric core count used. 10-minute continuous run. | Create: `scripts/haru_spike/measures-00.md` | `python3 …mic_probe.py --duration 600 --csv out.csv` then `python3 - <<'PY' …percentiles… PY` (or awk) | unmeasured | table in measures-00.md: p50/p95 ≤ 133 ms sustained 10 min, RSS growth consistent with ~1.7 GB/60 h KV note (speech.cpp: 1.7 GB/60 min — expect ≤ that; note `--max-seconds 600` cap) | Given the 10-min run; When tabulating; Then Q-E has a number-backed answer |
| T6 | If F16 misses the budget: repeat T5 with Q8_0, and (if time) build `haru_mlx` (`pip install -e haru_mlx`; `HaruModel.from_pretrained` / `DuplexSession…step()`) and record its bf16 step time as the comparison column | Modify: `scripts/haru_spike/measures-00.md` | second/third table present | n/a (conditional) | explicit "not needed (F16 passed)" or comparison table | Given F16 fails; When measuring fallbacks; Then the recommendation lists every option's p50/p95 |
| T7 | Test the OQ1 input-rate question: send `{"type":"start","sample_rate":16000,…}`; record whether the server accepts 16k input natively or errors/assumes 24k | Modify: `scripts/haru_spike/measures-00.md` | curl/python snippet log appended | untested | one-line answer to OQ1 with the raw server response quoted | Given CB; When trying 16k input; Then 01/02 know how many resamplers they need |
| T8 | Write the Q-E recommendation: GO (F16 passes → use F16), HOLD (only Q8_0/MLX passes → owner decides w/ CE speak/not-speak caveat), NO-GO (nothing sustains 133 ms → tree stops, findings only) | Modify: `scripts/haru_spike/measures-00.md` | report reads standalone | n/a | recommendation section present | Given tables; When reading; Then the orchestrator can run the HARD USER GATE without extra digging |

## Self-Verification Checklist

- [ ] All applicable tasks done; every number in measures-00.md came from a command whose output is quoted or saved to `sessions/00-*.csv`
- [ ] CA appendix: verbatim `started` / `text` / `end` JSON samples pasted in measures-00.md
- [ ] Nothing under `internal/`, `cmd/`, or `docs/` modified except files inside `scripts/haru_spike/`
- [ ] Server was bound to loopback only (speech.cpp has no auth/TLS)
- [ ] Model weights NOT committed (GGUF files stay outside the repo tree; BUILD.md records the download command)
- [ ] No secrets in any file
- [ ] Deviations documented in the completion report

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify commands + output:** last 20 lines of the 10-min run summary + percentile table
3. **Measurements:** frames/s, step p50/p95 (F16, +fallbacks), RSS curve, load with daemon up/down
4. **Q-E verdict recommendation:** GO / HOLD / NO-GO with the one-line reason
5. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Every task row addressed; percentile numbers recomputable from the saved CSV
- [ ] CA observed shapes match master.md Contract CA (deltas recorded, not silently absorbed)
- [ ] The 10-min run truly ran 10 min (timestamps span ≥ 600 s in the CSV)
- [ ] No repo-code changes outside `scripts/haru_spike/`; no GGUF blobs staged
- [ ] Q-E recommendation follows the decision rule (F16 pass = GO; fallback-only = HOLD; none = NO-GO)
- [ ] No debug artifacts or line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Model download is large (multi-GB GGUF) — start it early; use
  `hf download` with resume. The parallel-range-file-download skill applies
  if the HF CDN crawls.
- speech.cpp serves ONE conversation at a time; keep the server lifecycle
  owned by run_server.sh (PID file in `scripts/haru_spike/`), kill it at
  the end of every probe.
- If `speech serve` subcommand naming differs in the checked-out revision,
  record the actual CLI in BUILD.md and note the delta against master.md
  CA — contract-verification duty (Pitfall 21).
- Kill criterion: NO-GO here stops the entire tree; leaves 01–03 are never
  dispatched (BLOCKED in the tracking table).
