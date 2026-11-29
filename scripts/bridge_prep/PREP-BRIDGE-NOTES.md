# PREP-BRIDGE-NOTES.md — integration notes for the leaf-02 implementer

Pre-authored bridge lane (2026-11-28). `bridge.py`, `tts_client.py`,
`brain_client.py`, and `trace_logger.py` (copied verbatim from
`scripts/haru_spike/`) live in `scripts/bridge_prep/`. All offline selftests
pass (`--selftest` on each module; no WS / mic / endpoint touched — leaf-01
owns the live server on 8091 and was running concurrently).

## What to do at leaf-02 dispatch

1. Copy the four `.py` files into `scripts/haru_spike/` (leaf doc's Interface
   Contract pins them there). Delete this prep dir at move time.
2. Re-verify CA field shapes against leaf-00's observed-shapes appendix; if
   anything moved, change it in ONE place: `bridge.py:build_start_message()`
   (flat top-level fields — the live server rejects nested `options`,
   verified per PREP-FINDINGS.md).
3. Run leaf-02's tasks T1–T8 against the live server. The verify commands in
   the leaf doc's Tasks table are unchanged; the modules' `--selftest` flags
   are for offline regression only.

## Reused vs written

| File | Status |
|---|---|
| `trace_logger.py` | REUSED verbatim from `scripts/haru_spike/` (leaf-01 artifact; CC kinds exact) |
| `resample_linear`, wav load, `WavFrameSource`/frame-pacing pattern | Reused pattern from `mic_probe.py` / `observability_probe.py` (same linear-interp algorithm) |
| `run_server.sh` supervision | NOT duplicated — bridge.py deliberately never spawns/stops speech.cpp (leaf-01 owns 8091); use the existing script per the leaf doc |
| `tts_client.py` | WRITTEN (CD shape byte-exact: `{"text","voice":"vc_ce7d47c6","chunk_size":4}`, `[4B BE len][s16le]`, zero-len EOF, 24k; incremental parse; abort-on-close = barge-in path) |
| `brain_client.py` | WRITTEN (chat-completions + bounded tool loop; unknown tools refused, never fabricated; key via `BRAIN_API_KEY` env only; `context_from_trace_lines` builds CC-trace conversation context) |
| `bridge.py` | WRITTEN (duck state machine, zero-feed pacing, both inject modes, CC logging incl. `duck`/`inject`/`brain_start`/`brain_done`/`content_first`, WS-disconnect survival, scripted trigger + optional mic) |

## Design decisions baked in (verify at implementation, don't re-litigate)

- **Duck = mute + zero-feed simultaneously** (both sides of OQ2). To isolate
  OQ2 (feed-stop-only), run `--inject-mode user_stream` with
  `--no-speaker`… no: the clean A/B is to comment out the `frames_zeroed`
  increment OR add a `--duck-mode feed_only|mute_only|both` flag at leaf-02
  time (one flag, two-line change; not pre-decided because OQ2's answer
  determines which variant is the control).
- **Injection rides the pacing loop, not a second sender task**: mode A
  drains `inject_buf` as EXTRA `ws.send()` frames within the same 133 ms
  tick. CA says binary frames of any length are accepted; if the live server
  turns out to require strict 1-frame-per-tick on the user side, move the
  inject chunk INTO `raw` (replace the zero/real frame that tick) — single
  edit point is the `# mode A` block in `pacing_loop()`.
- **`content_first` is stamped when the FIRST TTS chunk is staged/played**,
  not when the speaker emits it — for mode A add the drain latency
  (first-staged → first-drained frame) if leaf-03 wants hear-time. CC
  `ms_since_brain_start` semantics preserved.
- **Brain context**: last 40 CC lines → `context_from_trace_lines` → merged
  alternating turns (`[Haru]`-prefixed assistant lines). Trigger is
  spike-grade (`looks_like_question`); scripted mode
  (`--script-inject-frames N...`) is the reproducible path for the T5/T6
  session batteries — prefer it over STT triggering for all measured runs.

## Open questions for the implementer (from the leaf doc)

- **OQ2 (duck granularity)**: current code ducks both sides at once. For the
  feed-stop-only measurement, add the `--duck-mode` flag above and run 3
  trials per variant; count post-duck drift/repeat/silence from `haru_text`
  + model audio.
- **OQ3 (eop_bias/backchannel)**: `build_start_message()` already carries
  `eop_bias` + `backchannel` from a card JSON (`--card phatic_card.json`).
  The card itself (T3) is NOT pre-authored — leaf doc pins it to
  `scripts/haru_spike/phatic_card.txt` and it needs 3 sweep sessions to pick
  the shipped values. Fields expected in the card JSON: `name`, `persona`,
  `backchannel`, `other_name`, `relationship`, `situation`, `eop_bias`.
  Verify the live server actually accepts these as flat start fields (leaf
  00's appendix) before the sweep.
- **OQ4 (barge-in)**: `--barge-in` enables RMS-threshold abort of an active
  injection (`BARGE_IN_RMS = 500` int16 — re-calibrate on the real mic).
  T7's adversarial case is `--inject-mid-user` (allows injection to start
  while the user frame is non-silent).
- **TTS chunk pacing vs frame pacing**: TTS delivers faster than 7.5 fps;
  the buffer absorbs that. If a single answer exceeds `DUCK_MAX_FRAMES`
  (240 ≈ 32 s), the duck hard-bound in `pacing_loop` does not yet force an
  abort — decide at implementation whether to truncate (log it) or let it
  run and count it as a finding.

## Mode A/B test matrix (from the leaf doc's tasks T5–T7)

| Run | Mode | Card | Trigger | Adversarial | Sessions | Answers |
|---|---|---|---|---|---|---|
| 1 | `user_stream` | phatic | scripted frame | none | 3 (`02-us-*.jsonl/wav`) | Q-A.3i, Q-B |
| 2 | `speaker_mix` | phatic | scripted frame | none | 3 (`02-sm-*.jsonl/wav`) | Q-A.3ii (control for Q-B) |
| 3 | `user_stream` | none | scripted frame | none | 1–2 | Q-A.3i w/o phatic (contrast) |
| 4 | `user_stream` | phatic | scripted frame | `--inject-mid-user` | 1 (named worst-case) | Q-B worst case |
| 5 | either | phatic | scripted frame | `--barge-in` + speak during inject | 1–2 | OQ4 |
| 6 | duck-only (`--tts-url ""`, no inject) | n/a | none | none | 3 × 30-frame scripted duck | Q-A.2 / OQ2 |

Trace kinds that MUST appear per measured session: `duck`, `inject`,
`brain_start`, `brain_done`, `content_first` (+ the leaf-01 kinds). Duck
gaps ≤ 30 frames per the master integration plan; post-duck failures are
findings, not bugs — log them verbatim.

## Known limitations of the pre-authored code (honest list)

- `pacing_loop`'s duck bookkeeping writes a second `duck` trace line on
  un-duck-after-inject (reason string distinguishes it); CC validation
  accepts it, but the implementer may prefer folding it into the `exit()`
  record — one-line change.
- `fire_question` uses a module global for the brain_start timestamp (thread
  hands it to the pipeline). Works because only one question can be in
  flight (scripted triggers guard on `not state.duck.active`); if the
  implementer adds concurrent questions, pass the timestamp explicitly.
- Mic path (`--mic-device`) is untested by selftest (no mic in CI by
  design); the RMS barge-in threshold is a placeholder calibrated for
  fixture-level amplitudes.
- `speaker.drain_to_wav` writes what the sink QUEUED (played audio + mode B
  injection), not what the DAC actually emitted — good enough for Q-A
  evidence; leaf-03's latency numbers must come from trace timestamps, not
  wav boundaries.
