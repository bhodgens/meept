"""observability_probe.py — leaf-01 rig skeleton (pre-authored).

Dual-stream text observability per 01-text-observability.md + Contracts
CA (Haru /v1/dialogue WS), CB (rates), CC (turn-trace). Sends 3200-sample
s16le 24 kHz frames on the 133 ms cadence from a WAV FILE SOURCE (never the
mic — headless), logs every ``haru_text`` event verbatim as CC
``haru_text`` (with the CA-lookahead frame index), and offers a pluggable
STT hook that logs CC ``user_partial`` events. Each CC line goes to stdout
AND to the trace file.

This is the leaf-01 SKELETON: wire shape ambiguities are isolated behind
small, named functions the implementer can adjust in one pass after
reading leaf-00's CA appendix (see PREP-NOTES.md for the list).

Modes:
  (default)  live: WS client to ws://127.0.0.1:8091/v1/dialogue
  --simulate offline: replays a WAV fixture through the same frame-pace +
             observer pipeline against a local echo of the CA server
             semantics — no network, no server needed. (Still touches NO
             audio device: "playback" is the trace.)

Usage:
  python3 observability_probe.py --wav fixtures/speech-16k.wav \
      --duration 30 --trace sessions/probe.jsonl
  python3 observability_probe.py --simulate --wav fixtures/speech-16k.wav
  python3 observability_probe.py --selftest        # offline pipeline check
"""

from __future__ import annotations

import argparse
import asyncio
import json
import sys
import time
from collections.abc import Callable

import numpy as np

try:
    import websockets
except ImportError:
    sys.exit("install websockets into the venv first (.venv-prep or .venv-spike)")

from trace_logger import FRAME_MS, FRAME_SAMPLES, MODEL_RATE, TraceLogger, validate_trace_file

# Contract CA constants (master.md; re-verify against 00's observed-shapes
# appendix at implementation time — PREP-NOTES.md §1).
WS_PATH = "/v1/dialogue"
DEFAULT_PORT = 8091
START_MSG_FIELDS = ("type", "sample_rate", "voice", "language", "max_seconds")
END_DRAIN_S = 2.0  # drain server replies after last frame
HANGUP_TIMEOUT_S = 5.0

# STT hook type: called with (text, trace) per partial; return value ignored.
SttHook = Callable[[str, TraceLogger], None]

SttHookFactory = Callable[[argparse.Namespace], "SttHook | None"]


# ---------------------------------------------------------------------------
# WAV fixture loading (stdlib wave module; s16 mono -> any rate via linear)
# ---------------------------------------------------------------------------


def load_wav_mono(path: str) -> tuple[np.ndarray, int]:
    """Load a WAV as float64 mono in [-1, 1] + its sample rate."""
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
    """Linear-interp resample (same spike-grade algorithm as mic_probe.py)."""
    if src == dst or x.size == 0:
        return x
    n_out = int(round(x.size * dst / src))
    t = np.linspace(0.0, 1.0, x.size, endpoint=False)
    t_out = np.linspace(0.0, 1.0, n_out, endpoint=False)
    return np.interp(t_out, t, x)


class WavFrameSource:
    """Yields 3200-sample 24 kHz s16le frames from a WAV file, looping until
    stopped. Resamples to 24k if the fixture is 16k (Contract CB). Zero-pads
    past EOF, then (optionally) loops — mirrors a user sitting quietly."""

    def __init__(self, wav_path: str, loop: bool = False):
        x, rate = load_wav_mono(wav_path)
        if rate != MODEL_RATE:
            x = resample_linear(x, rate, MODEL_RATE)
        self.samples = (np.clip(x, -1.0, 1.0) * 32767.0).astype(np.int16)
        self.loop = loop
        self._pos = 0
        self.exhausted = False

    def read_frame(self) -> bytes:
        out = np.zeros(FRAME_SAMPLES, dtype=np.int16)
        n = min(FRAME_SAMPLES, self.samples.size - self._pos)
        if n <= 0:
            if self.loop:
                self._pos = 0
                n = min(FRAME_SAMPLES, self.samples.size)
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
        return int(np.ceil(self.samples.size / FRAME_SAMPLES))


def make_fixture(path: str, seconds: float = 6.0, rate: int = 16000) -> None:
    """Write a synthetic speech-shaped WAV (tone bursts), 16-bit PCM mono."""
    import wave

    rng = np.random.default_rng(20261128)
    n = int(seconds * rate)
    t = np.arange(n) / rate
    env = (np.sin(2 * np.pi * 1.3 * t) > -0.3).astype(np.float64)  # ~bursty
    x = 0.4 * env * np.sin(2 * np.pi * 220 * t)
    x += 0.15 * env * rng.standard_normal(n)
    pcm = (np.clip(x, -1.0, 1.0) * 32767.0).astype(np.int16)
    with wave.open(path, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(pcm.tobytes())


# ---------------------------------------------------------------------------
# STT hooks (pluggable). The live hook is intentionally isolated: the exact
# Rumble transport is a PREP-NOTES.md §2 open question for the implementer.
# ---------------------------------------------------------------------------


class NullStt:
    """No-op hook (--stt none). Trace still gets user-side frame markers."""

    name = "none"

    def start(self) -> None: ...
    def feed(self, pcm24k: bytes) -> None: ...
    async def stop(self) -> None: ...


class RumbleStt:
    """Skeleton Rumble :8000 hook. Wire shape UNVERIFIED — leaf-01
    implementer must fill the minimal client in after reading
    internal/voicechild's provider factory (read-only) or mark the
    whisper-final downgrade in the trace. Kept as a seam so bridge.py grows
    without re-plumbing."""

    name = "rumble"

    def __init__(self, base_url: str):
        self.base_url = base_url
        self.trace: TraceLogger | None = None
        self._partial_count = 0

    def start(self) -> None:
        # Wire-up happens at leaf-01 implementation time (see PREP-NOTES §2).
        print(f"[stt] rumble skeleton active (base_url={self.base_url})")

    def feed(self, pcm24k: bytes) -> None:
        # Real impl: resample 24k->16k, forward to Rumble, and for each
        # partial call self.trace.user_partial(text, stt="rumble").
        # The skeleton only counts frames so the probe prints fan-out stats.
        self._partial_count += 1

    async def stop(self) -> None: ...

    @property
    def frames_fanned(self) -> int:
        return self._partial_count


def make_stt_hook(opts) -> RumbleStt | NullStt:
    if opts.stt == "rumble":
        return RumbleStt(opts.stt_url)  # trace wired by caller
    return NullStt()


# ---------------------------------------------------------------------------
# Observers: every CC event goes to stdout + trace. Single choke point.
# ---------------------------------------------------------------------------


class ProbeObservers:
    """Central observer for both text streams. Leaf 02 replaces the print
    side with duck/inject actions; the trace calls must keep working."""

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
# CA server semantics (shared by live client and the simulate loop)
# ---------------------------------------------------------------------------


def build_start_message(opts) -> dict:
    """CA client->server start message. NOTE (from 00's live server.log):
    the server REJECTS an ``options`` key ('Unknown parameter: "options"'),
    so fields ride top-level. Confirm against 00's CA appendix before
    dispatch — if 00 observed a different shape, change it HERE only."""
    return {
        "type": "start",
        "sample_rate": MODEL_RATE,
        "voice": opts.voice,
        "language": opts.language,
        "max_seconds": int(opts.duration + 60),
    }


async def run_simulate(opts, obs: ProbeObservers, stt) -> dict:
    """Offline validation: replay the WAV through the frame pacing +
    observer pipeline with a scripted echo of the CA server semantics
    (started -> text-per-frame alternating with audio -> end). No sockets,
    no audio devices."""
    src = WavFrameSource(opts.wav, loop=False)
    trace = obs.trace
    trace.session_start(
        {"mode": "simulate", "wav": opts.wav, "rate": MODEL_RATE, "frame_samples": FRAME_SAMPLES}
    )
    print(f"[simulate] fixture: {opts.wav} ({src.total_frames} frames @ {FRAME_MS} ms)")

    async def fake_server(frame_idx: int) -> None:
        # CA: one text event per frame, describing the NEXT frame's audio.
        trace.haru_audio_frame(frame_idx, FRAME_SAMPLES * 2, gap_ms=FRAME_MS)
        obs.on_haru_text(f"sim-token-{frame_idx} ", frame_idx)
        if frame_idx % 7 == 3:
            # exercise the STT seam exactly as a live partial would arrive
            obs.on_user_partial(
                f"sim partial at frame {frame_idx}",
                stt=stt.name if stt.name != "none" else "rumble",
            )

    sent = 0
    next_t = time.monotonic()
    for i in range(min(src.total_frames, int(opts.duration * 1000 / FRAME_MS))):
        raw = src.read_frame()
        await asyncio.sleep(max(0.0, next_t - time.monotonic()))
        next_t += FRAME_MS / 1000.0
        stt.feed(raw)  # fan-out seam (skeleton: counts only)
        sent += 1
        # server replies land between our sends in real life; fake it here
        await fake_server(i)
    trace.duck(0, "simulate: no duck in leaf 01 (02 owns ducking)")
    await asyncio.sleep(0.01)
    return {
        "frames_sent": sent,
        "haru_text": obs.haru_text_events,
        "user_partials": obs.user_partial_events,
    }


async def run_live(opts, obs: ProbeObservers, stt) -> dict:
    """Live WS client per Contract CA. WAV file source (NOT the mic)."""
    url = f"ws://{opts.host}:{opts.port}{WS_PATH}"
    trace = obs.trace
    trace.session_start(
        {
            "mode": "live",
            "url": url,
            "wav": opts.wav,
            "rate": MODEL_RATE,
            "frame_samples": FRAME_SAMPLES,
        }
    )
    src = WavFrameSource(opts.wav, loop=opts.loop_wav)
    sent = 0
    recv_audio = 0
    text_frame_idx = 0  # frame counter for CA-lookahead bookkeeping

    async with websockets.connect(url, max_size=2**22) as ws:
        start_msg = build_start_message(opts)
        await ws.send(json.dumps(start_msg))
        print(f">>> start: {json.dumps(start_msg)}")

        done = asyncio.Event()

        async def reader() -> None:
            """CA server->client: started / binary audio / text / end / error.
            Binary and text events alternate per frame (CA); text describes
            the NEXT frame's audio, so we stamp the frame index the text
            arrived WITH — the implementer's skew analysis (01 T6) aligns it
            against audio at frame+1."""
            nonlocal recv_audio, text_frame_idx
            async for msg in ws:
                if isinstance(msg, bytes):
                    recv_audio += 1
                    trace.haru_audio_frame(recv_audio - 1, len(msg), gap_ms=0.0)
                else:
                    ev = json.loads(msg)
                    et = ev.get("type")
                    if et == "started":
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
        n_frames = int(opts.duration * 1000 / FRAME_MS)
        for i in range(n_frames):
            if src.exhausted and not opts.loop_wav:
                print(
                    f"[probe] fixture exhausted after {sent} frames; sending silence for the rest"
                )
            raw = src.read_frame()
            await asyncio.sleep(max(0.0, next_t - time.monotonic()))
            next_t += FRAME_MS / 1000.0
            await ws.send(raw)
            stt.feed(raw)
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
    }


# ---------------------------------------------------------------------------
# --selftest: full offline pipeline (fixture -> frames -> observers -> trace)
# ---------------------------------------------------------------------------


def _selftest(prep_dir: str) -> int:
    import os

    fixture = os.path.join(prep_dir, "fixtures", "selftest.wav")
    make_fixture(fixture, seconds=2.0, rate=16000)
    trace_path = os.path.join(prep_dir, "sessions", "selftest-probe.jsonl")
    # deterministic: a previous selftest's file must not be appended to (the
    # trace clock would restart at 0 and monotonicity validation would fail)
    if os.path.exists(trace_path):
        os.remove(trace_path)
    opts = argparse.Namespace(
        simulate=True,
        wav=fixture,
        duration=2.0,
        stt="none",
        stt_url="http://127.0.0.1:8000",
        voice="me",
        language="en",
        loop_wav=False,
        host="127.0.0.1",
        port=DEFAULT_PORT,
        quiet=True,
    )
    trace = TraceLogger(trace_path, fsync=False)
    obs = ProbeObservers(trace, quiet=True)
    stt = make_stt_hook(opts)
    if isinstance(stt, RumbleStt):
        stt.trace = trace
    stats = asyncio.run(run_simulate(opts, obs, stt))
    trace.close()
    recs = validate_trace_file(trace_path)
    kinds = [r["kind"] for r in recs]
    ok = (
        stats["frames_sent"] > 0
        and kinds.count("haru_text") == stats["frames_sent"]
        and kinds.count("user_partial") > 0
        and kinds[0] == "session_start"
    )
    print(f"selftest fixture : {fixture}")
    print(f"selftest trace   : {trace_path}")
    print(f"stats            : {stats}")
    print(f"trace lines      : {len(recs)} kinds={sorted(set(kinds))}")
    print("selftest: PASS" if ok else "selftest: FAIL")
    return 0 if ok else 1


def main() -> int:
    import os

    prep_dir = os.path.dirname(os.path.abspath(__file__))
    ap = argparse.ArgumentParser(description="leaf-01 observability probe")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=DEFAULT_PORT)
    ap.add_argument("--wav", default=os.path.join(prep_dir, "fixtures", "speech-16k.wav"))
    ap.add_argument("--duration", type=float, default=30.0)
    ap.add_argument(
        "--loop-wav", action="store_true", help="loop the fixture instead of silence after EOF"
    )
    ap.add_argument("--voice", default="me")
    ap.add_argument("--language", default="en")
    ap.add_argument("--stt", choices=("none", "rumble"), default="none")
    ap.add_argument("--stt-url", default="http://127.0.0.1:8000")
    ap.add_argument(
        "--trace", default=None, help="trace path (default sessions/<utc-stamp>-01-1.jsonl)"
    )
    ap.add_argument("--quiet", action="store_true")
    ap.add_argument(
        "--simulate", action="store_true", help="offline: replay WAV against scripted CA semantics"
    )
    ap.add_argument(
        "--make-fixture", action="store_true", help="write fixtures/speech-16k.wav and exit"
    )
    ap.add_argument(
        "--selftest", action="store_true", help="offline end-to-end pipeline check (no WS/mic)"
    )
    opts = ap.parse_args()

    if opts.make_fixture:
        path = os.path.join(prep_dir, "fixtures", "speech-16k.wav")
        make_fixture(path)
        print(f"wrote {path}")
        return 0

    if opts.selftest:
        return _selftest(prep_dir)

    trace_path = opts.trace or os.path.join(
        prep_dir, "sessions", f"{__import__('trace_logger').utc_stamp()}-01-1.jsonl"
    )
    trace = TraceLogger(trace_path)
    obs = ProbeObservers(trace, quiet=opts.quiet)
    stt = make_stt_hook(opts)
    if isinstance(stt, RumbleStt):
        stt.trace = trace
    try:
        stats = asyncio.run(
            run_simulate(opts, obs, stt) if opts.simulate else run_live(opts, obs, stt)
        )
    finally:
        trace.close()
    print("=== summary ===")
    for k, v in stats.items():
        print(f"{k:<20}: {v}")
    print(f"trace: {trace_path} ({trace.lines} lines)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
