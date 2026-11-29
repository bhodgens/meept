# notes-01-live-run.md — leaf-01 live-run record, handoff notes for leaf 02

Written by the leaf-01 implementing agent (2026-11-29 UTC). Two live sessions
were run against a locally-started Haru speech.cpp server (loopback :8091,
F16, PID-owned via run_server.sh; stopped after). Traces:

- `sessions/20261129T080120Z-01-1.jsonl` — 30 s session (352 lines)
- `sessions/20261129T080155Z-01-1.jsonl` — 60 s session (588 lines)

## STT downgrade statement (verbatim, per orchestrator ruling)

> Live Rumble WS route (`ws://socrates:8000/v1/audio/transcriptions/stream`)
> is UNVERIFIED on this deployment; the batch route
> (`POST /v1/audio/transcriptions`) is verified finals-only (wav in →
> verbatim text out, PREP-FINDINGS.md). The Rumble host (10.9.8.72 /
> socrates) was ruled out of probe scope entirely by the orchestrator
> ruling, so NO network probe of it was made in leaf 01. All `user_partial`
> events in the leaf-01 traces are therefore SYNTHESIZED from the timing of
> the WAV fixture (the rig's `SynthFixtureStt` hook), each carrying
> `"stt":"rumble-synth-fixture"`.

The `session_start` line of each trace carries the same `downgrade` string.

## Start message shape that worked (verbatim)

```json
{"type": "start", "sample_rate": 16000, "voice": "me", "language": "en", "max_seconds": 90}
```

FLAT fields, no nested `options` (server rejects it — measures-00.md).
`sample_rate: 16000` accepted natively (OQ1): server replied
`{"type":"started","sample_rate":24000,"frame_samples":3200}` and returns
output frames at 24k regardless. We fed 3200-sample s16le 16k frames paced
at 200 ms (`input_frame_ms: 200` in `session_start`) — one resampler hop
only, client does NO resampling (fixture is 16k). `max_seconds` was sent as
int (duration + 60); worked fine.

Observed end: `{"type":"end","frames":226,"samples":723200}` for 150 input
frames @30 s and `{"type":"end","frames":451,"samples":1443200}` for 300
input frames @60 s. Output frames are 24k-rate (226 × 133 ms ≈ 30 s; 451 ×
133 ms ≈ 60 s) — consistent with measures-00.md: input frames are consumed
at input pacing, output produced at model rate.

## Text-event cadence (haru_text)

- Text arrives as one token-ish event per output frame (~7.5/s while
  speaking), matching CA's per-frame alternation. Arrival `t` gaps inside a
  burst: ~170–330 ms (some pairs arrive back-to-back, e.g. 30 ms apart —
  bursts of 2 happen).
- Known empty/whitespace tokens confirmed live (`"text": " "` lines —
  7 blank/whitespace events in the 30 s trace, 8 in the 60 s). Leaf 02
  reconstructing dialogue text should join tokens with no added spaces
  (tokens carry their own leading spaces) and should skip pure-whitespace
  events except as timing markers.
- Speech starts almost immediately: first non-blank token at t≈470 ms in
  both sessions ("Hello everybody…" — Haru opens as a podcast host; the
  tone fixture apparently reads as an audience/greeting).
- Long silence gaps produce NO text events (t=3326→14496 ms gap in the
  first run with zero events in between) — text is a reliable speech
  activity signal for ducking.

## Server quirks observed

- `end.frames` counts OUTPUT frames (226 for a 30 s session), not input
  (150 sent) — matches measures-00.md delta #3.
- Output binary frames were 6400 B each (haru_audio_frame.bytes constant
  6400 in both traces) — no variable chunking observed.
- No errors, no protocol violations, both sessions clean start→end on one
  server instance. RAM was 42% free pre-start (rule: ≥40 GB).
- One command was consent-denied during the run (the first live-run
  invocation with an inline `$(...)` stamp expansion); routed around by
  letting the rig default its own trace filename — no impact on evidence.

## Wiring notes for leaf 02

- `bridge.py` (renamed from prep `observability_probe.py`) keeps the
  observer choke point (`BridgeObservers`) — duck/inject actions plug in
  there; trace calls must keep working unchanged.
- `trace_logger.STT_BACKENDS` now includes `"rumble-synth-fixture"` (the
  downgrade marker). If 02 re-verifies the live WS route and gets real
  partials, log them with `stt:"rumble"` and record that the synth flag
  was leaf-01-only.
- Frame index semantics: `haru_text.frame` counts text events in ARRIVAL
  order (not server frame numbers). CA lookahead: text describes the NEXT
  frame's audio — align against `haru_audio_frame` at frame+1.
- Synth STT cadence: one partial per ~5×100 ms window inside a fixture
  burst (≈5 partials per 6 s fixture, spanning 0.0–4.8 s). If 02 needs
  denser partials for duck-triggering tests, lower the `self._win_idx % 5`
  modulus in `SynthFixtureStt.feed_frame`.
- Server supervision/reconnect is still out of scope (02 owns the
  `--mode observe|duckinject` seam; this bridge is observe-only).
