"""bridge.py — leaf-01 observability bridge (refactored from observability_probe.py).

Runs a live Haru speech.cpp session (WS ws://127.0.0.1:8091/v1/dialogue, Contract
CA) fed from a WAV fixture, and writes the CC turn-trace (Contract CC) with:

  - haru_text   : verbatim from the LIVE server's text events, with the CA-
                  lookahead frame index (text describes the NEXT frame's audio)
  - user_partial: SYNTHESIZED from the WAV fixture timing, stt:"rumble-synth-
                  fixture" — the leaf-01 downgrade per orchestrator ruling (live
                  Rumble WS route unverified on this deployment; batch route
                  finals-only, verified; the Rumble host is ruled out of probe
                  scope entirely, so no network probe was made). Recorded in the
                  companion notes file for leaf 02.
  - session_start / haru_audio_frame : additive kinds (documented in
                  PREP-NOTES.md §4), for config and T6-style alignment.

Rates (OQ1 answer, measures-00.md): the server accepts 16k input natively and
resamples itself; this bridge sends 16k s16le frames paced at 16k*3200 = 200 ms
per frame. Output is always the model rate 24k. One resampler hop only.

Usage:
  python3 bridge.py --wav fixtures/speech-16k.wav --duration 30 \
      --trace sessions/<utc-stamp>-01-1.jsonl
  python3 bridge.py --selftest     # offline pipeline check (no WS)
"""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import sys
import time

import numpy as np

try:
    import websockets
except ImportError:
    sys.exit("install websockets into the venv first (.venv-spike)")

from trace_logger import FRAME_MS, TraceLogger, validate_trace_file

# Contract CA constants (master.md + measures-00.md observed shapes).
WS_PATH = "/v1/dialogue"
DEFAULT_PORT = 8091
INPUT_RATE = 16000  # OQ1: 16k accepted natively, server resamples (one hop)
INPUT_FRAME_MS = int(round(3200 * 1000 / INPUT_RATE))  # 200 ms at 16k
END_DRAIN_S = 2.0
HANGUP_TIMEOUT_S = 5.0

# Leaf-01 downgrade marker (orchestrator ruling; see module docstring).
SYNTH_STT = "rumble-synth-fixture"


# ---------------------------------------------------------------------------
# WAV fixture loading (16-bit PCM mono -> 16k frames)
# ---------------------------------------------------------------------------


def load_wav_mono(path: str) -> tuple[np.ndarray, int]:
    import wave

    with wave.open(path, "rb") as w:
        rate = w.getframerate()
        n = w.getnframes()
        ch = w.getnchannels()
        sw = w.getsampwidth()
        raw = w.readframes(n)
    if sw != 2:
        raise ValueError(f"fixture must be 16-bit PCM, got sampwidth={sw}")
    x = np.frombuffer(raw, dtype=np.int16).astype(np.float64) / 32768.0
    if ch > 1:
        x = x.reshape(-1, ch).mean(axis=1)
    return x, rate


def resample_linear(x: np.ndarray, src: int, dst: int) -> np.ndarray:
    if src == dst or x.size == 0:
        return x
    n_out = int(round(x.size * dst / src))
    t = np.linspace(0.0, 1.0, x.size, endpoint=False)
    t_out = np.linspace(0.0, 1.0, n_out, endpoint=False)
    return np.interp(t_out, t, x)


class WavFrameSource16k:
    """Yields 3200-sample 16 kHz s16le frames from a WAV file. Zero-pads past
    EOF (optionally loops) — mirrors a user sitting quietly after speaking."""

    FRAME_SAMPLES = 3200

    def __init__(self, wav_path: str, loop: bool = False):
        x, rate = load_wav_mono(wav_path)
        if rate != INPUT_RATE:
            x = resample_linear(x, rate, INPUT_RATE)
        self.samples = (np.clip(x, -1.0, 1.0) * 32767.0).astype(np.int16)
        self.loop = loop
        self._pos = 0
        self.exhausted = False

    def read_frame(self) -> bytes:
        out = np.zeros(self.FRAME_SAMPLES, dtype=np.int16)
        n = min(self.FRAME_SAMPLES, self.samples.size - self._pos)
        if n <= 0:
            if self.loop:
                self._pos = 0
                n = min(self.FRAME_SAMPLES, self.samples.size)
                out[:n] = self.samples[:n]
                self._pos = n
            else:
                self.exhausted = True
            return out.tobytes()
        out[:n] = self.samples[self._pos : self._pos + n]
        self._pos += n
        return out.tobytes()

    @property
    def total_frames(self) -> int:
        return int(np.ceil(self.samples.size / self.FRAME_SAMPLES))


# ---------------------------------------------------------------------------
# Synthesized STT hook (the ruled leaf-01 downgrade)
# ---------------------------------------------------------------------------


class SynthFixtureStt:
    """Produces user_partial events synthesized from the WAV fixture's own
    burst envelope, timed at the frame cadence the frames were fed. No
    network, no Rumble probe (ruled out). Each event is flagged
    stt:"rumble-synth-fixture" so leaf 02/03 consumers see the downgrade."""

    name = SYNTH_STT

    def __init__(self, trace: TraceLogger, wav_path: str, loop: bool, obs=None):
        self.trace = trace
        self.obs = obs
        self.events = 0
        x, rate = load_wav_mono(wav_path)
        if rate != INPUT_RATE:
            x = resample_linear(x, rate, INPUT_RATE)
        # burst envelope: True where the fixture is "speaking"
        n = x.size
        win = INPUT_RATE // 10  # 100 ms envelope windows
        self._n_windows = int(np.ceil(n / win))
        rms = np.array(
            [np.sqrt(np.mean(x[i * win : (i + 1) * win] ** 2)) for i in range(self._n_windows)]
        )
        thr = max(0.02, 0.35 * float(rms.max()))
        self._speaking = rms > thr
        self._loop = loop
        self._win_idx = 0

    def feed_frame(self, frame_idx: int) -> None:
        """One call per frame fed to the server (200 ms). Emits a partial when
        the fixture is inside a speech burst (with small hysteresis: fires on
        the first and every 5th window of a burst)."""
        w0 = frame_idx * 2  # 200 ms frame = two 100 ms windows
        wins = self._speaking[w0 : w0 + 2]
        if not wins.any():
            return
        in_burst = bool(wins[0])
        if in_burst and (self.events == 0 or self._win_idx % 5 == 0):
            t_s = w0 / 10.0
            if self.obs is not None:
                self.obs.on_user_partial(f"[synth-fixture partial @ {t_s:.1f}s]", stt=SYNTH_STT)
            else:
                self.trace.user_partial(f"[synth-fixture partial @ {t_s:.1f}s]", stt=SYNTH_STT)
            self.events += 1
        self._win_idx += 1


# ---------------------------------------------------------------------------
# Observers: every CC event goes to stdout + trace. Single choke point.
# ---------------------------------------------------------------------------


class BridgeObservers:
    def __init__(self, trace: TraceLogger, quiet: bool = False):
        self.trace = trace
        self.quiet = quiet
        self.haru_text_events = 0
        self.user_partial_events = 0

    def on_haru_text(self, text: str, frame_idx: int) -> None:
        self.haru_text_events += 1
        self.trace.haru_text(text, frame=frame_idx)
        if not self.quiet:
            print(f"CC  haru_text     t={self.trace.now_ms():>7} frame={frame_idx:>4}  {text!r}")

    def on_user_partial(self, text: str, stt: str) -> None:
        self.user_partial_events += 1
        self.trace.user_partial(text, stt=stt)
        if not self.quiet:
            print(f"CC  user_partial  t={self.trace.now_ms():>7} stt={stt}  {text!r}")


# ---------------------------------------------------------------------------
# Live run against the Haru server (Contract CA)
# ---------------------------------------------------------------------------


def build_start_message(opts) -> dict:
    """CA start message — FLAT fields (00's live log: server rejects 'options').
    sample_rate 16000 per the OQ1 answer (accepted natively, server resamples)."""
    return {
        "type": "start",
        "sample_rate": INPUT_RATE,
        "voice": opts.voice,
        "language": opts.language,
        "max_seconds": int(opts.duration + 60),
    }


async def run_live(opts, obs: BridgeObservers, stt: SynthFixtureStt) -> dict:
    url = f"ws://{opts.host}:{opts.port}{WS_PATH}"
    trace = obs.trace
    trace.session_start(
        {
            "mode": "live",
            "url": url,
            "wav": opts.wav,
            "input_rate": INPUT_RATE,
            "input_frame_ms": INPUT_FRAME_MS,
            "stt": SYNTH_STT,
            "downgrade": (
                "live Rumble WS route unverified on deployment; batch route "
                "finals-only (verified); host ruled out of probe scope by "
                "orchestrator ruling; partials synthesized from WAV fixture"
            ),
        }
    )
    src = WavFrameSource16k(opts.wav, loop=opts.loop_wav)
    sent = 0
    recv_audio = 0
    text_frame_idx = 0  # CA-lookahead bookkeeping (arrival order)

    async with websockets.connect(url, max_size=2**22) as ws:
        start_msg = build_start_message(opts)
        await ws.send(json.dumps(start_msg))
        print(f">>> start: {json.dumps(start_msg)}")

        done = asyncio.Event()
        started_info: dict = {}

        async def reader() -> None:
            nonlocal recv_audio, text_frame_idx
            async for msg in ws:
                if isinstance(msg, bytes):
                    recv_audio += 1
                    trace.haru_audio_frame(recv_audio - 1, len(msg), gap_ms=0.0)
                else:
                    ev = json.loads(msg)
                    et = ev.get("type")
                    if et == "started":
                        started_info.update(ev)
                        print(f"<<< started: {msg}")
                    elif et == "text":
                        obs.on_haru_text(ev.get("text", ""), text_frame_idx)
                        text_frame_idx += 1
                    elif et in ("end", "error"):
                        print(f"<<< {et}: {msg}")
                        done.set()
                        return
                    else:
                        print(f"<<< {et}: {msg}")

        rt = asyncio.ensure_future(reader())

        next_t = time.monotonic()
        n_frames = int(opts.duration * 1000 / INPUT_FRAME_MS)
        for i in range(n_frames):
            raw = src.read_frame()
            await asyncio.sleep(max(0.0, next_t - time.monotonic()))
            next_t += INPUT_FRAME_MS / 1000.0
            await ws.send(raw)
            stt.feed_frame(i)  # synthesized partial, timed to feed cadence
            sent += 1

        await asyncio.sleep(END_DRAIN_S)
        await ws.send(json.dumps({"type": "hang_up"}))
        try:
            await asyncio.wait_for(asyncio.shield(rt), timeout=HANGUP_TIMEOUT_S)
        except (TimeoutError, asyncio.CancelledError):
            pass

    return {
        "frames_sent": sent,
        "audio_frames_recv": recv_audio,
        "haru_text": obs.haru_text_events,
        "user_partials": obs.user_partial_events,
        "started": started_info,
    }


# ---------------------------------------------------------------------------
# --selftest: offline pipeline check (fixture -> frames -> synth STT -> trace)
# ---------------------------------------------------------------------------


def _selftest(spike_dir: str) -> int:
    fixture = os.path.join(spike_dir, "fixtures", "speech-16k.wav")
    trace_path = os.path.join(spike_dir, "sessions", "selftest-bridge.jsonl")
    if os.path.exists(trace_path):
        os.remove(trace_path)
    trace = TraceLogger(trace_path, fsync=False)
    obs = BridgeObservers(trace, quiet=True)
    trace.session_start({"mode": "selftest", "wav": fixture, "input_rate": INPUT_RATE})
    stt = SynthFixtureStt(trace, fixture, loop=False)
    for i in range(30):  # 30 x 200 ms = 6 s of fixture
        stt.feed_frame(i)
    trace.haru_text("selftest synthetic haru line", frame=5)
    trace.close()
    recs = validate_trace_file(trace_path)
    kinds = [r["kind"] for r in recs]
    ok = (
        kinds.count("user_partial") > 0
        and kinds.count("haru_text") == 1
        and kinds[0] == "session_start"
        and all(r["stt"] == SYNTH_STT for r in recs if r["kind"] == "user_partial")
    )
    print(f"selftest trace : {trace_path}")
    print(f"trace lines    : {len(recs)} kinds={sorted(set(kinds))}")
    print(f"user_partials  : {stt.events}")
    print("selftest: PASS" if ok else "selftest: FAIL")
    return 0 if ok else 1


def main() -> int:
    spike_dir = os.path.dirname(os.path.abspath(__file__))
    ap = argparse.ArgumentParser(description="leaf-01 observability bridge")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=DEFAULT_PORT)
    ap.add_argument("--wav", default=os.path.join(spike_dir, "fixtures", "speech-16k.wav"))
    ap.add_argument("--duration", type=float, default=30.0)
    ap.add_argument("--loop-wav", action="store_true")
    ap.add_argument("--voice", default="me")
    ap.add_argument("--language", default="en")
    ap.add_argument("--trace", default=None)
    ap.add_argument("--quiet", action="store_true")
    ap.add_argument("--selftest", action="store_true")
    opts = ap.parse_args()

    if opts.selftest:
        return _selftest(spike_dir)

    trace_path = opts.trace or os.path.join(
        spike_dir, "sessions", f"{__import__('trace_logger').utc_stamp()}-01-1.jsonl"
    )
    trace = TraceLogger(trace_path)
    obs = BridgeObservers(trace, quiet=opts.quiet)
    stt = SynthFixtureStt(trace, opts.wav, loop=opts.loop_wav, obs=obs)
    try:
        stats = asyncio.run(run_live(opts, obs, stt))
    finally:
        trace.close()
    print("=== summary ===")
    for k, v in stats.items():
        print(f"{k:<20}: {v}")
    print(f"trace: {trace_path} ({trace.lines} lines)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
