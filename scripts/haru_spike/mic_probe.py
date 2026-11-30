#!/usr/bin/env python3
"""mic_probe.py — Haru-4B duplex loopback probe (leaf 00, Contract CA).

Connects to ws://127.0.0.1:8091/v1/dialogue, sends mic audio as s16le PCM
frames on a 133 ms cadence (3200 samples @ 24 kHz), plays model audio to the
speaker, prints text events live, and logs per-frame send/recv timestamps +
server step-time estimates to a CSV.

Contract CA (master.md) + observed deltas (docs/server.md, speech.cpp 0.11.2):
  client -> {"type":"start", "sample_rate": <rate>, ...options}  (first msg)
  client -> binary s16le mono PCM at sample_rate, pieces of any length
            (we pace at 3200-sample 133 ms frames to measure the frame loop)
  client -> {"type":"hang_up"}
  server -> {"type":"started","sample_rate":24000,"frame_samples":3200}
  server -> binary model-audio frames + {"type":"text","text":...}
  server -> {"type":"end","frames":N,"samples":M}   (after hang_up)
  server -> {"type":"error", ...} then close

Mic capture uses sounddevice at the device's native rate (default 16000,
override with --mic-rate); audio is resampled to 24 kHz (linear interpolation,
adequate for speech probing) unless the mic already runs at 24000.
Model audio is played at 24 kHz through sounddevice.

Usage:
  python3 mic_probe.py --duration 60 --csv sessions/probe-60.csv
  python3 mic_probe.py --duration 600 --csv sessions/00-f16-10min.csv
  python3 mic_probe.py --start-16k            # OQ1 test
  python3 mic_probe.py --synthetic            # no mic; send shaped noise
"""
import argparse
import array
import asyncio
import json
import os
import queue
import signal
import statistics
import sys
import time

import numpy as np
import sounddevice as sd

try:
    import websockets
except ImportError:
    sys.exit("pip install websockets sounddevice numpy into .venv-spike first")

FRAME_SAMPLES = 3200          # 24 kHz * 133 ms
FRAME_BYTES = FRAME_SAMPLES * 2
FRAME_SECS = FRAME_SAMPLES / 24000.0  # 0.13333
MODEL_RATE = 24000
OUT_CHUNK = 3200              # play model audio in frame-sized chunks


def resample_linear(x: np.ndarray, src: int, dst: int) -> np.ndarray:
    """Linear-interp resample (spike-grade; bridge leaves 01+ may use a
    polyphase filter; the measured metric is the frame loop, not SNR)."""
    if src == dst or x.size == 0:
        return x.astype(np.int16, copy=False)
    n_out = int(round(x.size * dst / src))
    t = np.linspace(0.0, 1.0, x.size, endpoint=False)
    t_out = np.linspace(0.0, 1.0, n_out, endpoint=False)
    return np.interp(t_out, t, x.astype(np.float64)).astype(np.int16)


class MicSource:
    """Continuous mic capture at the device native rate."""

    def __init__(self, rate: int, device=None):
        self.rate = rate
        self.device = device
        self.q: queue.Queue[bytes] = queue.Queue(maxsize=512)

    def _cb(self, indata, frames, t, status):
        if status:
            print(f"[mic status] {status}", file=sys.stderr)
        try:
            self.q.put_nowait(indata.tobytes())
        except queue.Full:
            pass  # drop; cadence is measured, not audio quality

    def start(self):
        self.stream = sd.InputStream(
            samplerate=self.rate, channels=1, dtype="int16",
            device=self.device,
            blocksize=int(self.rate * 0.02), callback=self._cb)
        self.stream.start()


    def stop(self):
        try:
            self.stream.stop(); self.stream.close()
        except Exception:
            pass

    def read_frame(self) -> bytes:
        """Read exactly FRAME_SAMPLES@24k worth of mic audio (blocking)."""
        need = FRAME_SAMPLES
        acc = array.array("h")
        deadline = time.monotonic() + 2.0
        while len(acc) < need:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                # mic starved: emit silence rather than break cadence
                return array.array("h", [0] * need).tobytes()
            try:
                chunk = self.q.get(timeout=min(0.2, remaining))
                acc.frombytes(chunk)
            except queue.Empty:
                continue
        raw = acc[:need].tobytes()
        # leftover samples stay in acc; simple approach: push remainder back
        rest = acc[need:].tobytes()
        if rest:
            try:
                self.q.queue.appendleft(rest)
            except Exception:
                pass
        return raw


class SyntheticSource:
    """Shaped-noise 'speech' for unattended runs (no mic needed)."""

    def __init__(self):
        self.phase = 0.0

    def start(self): pass
    def stop(self): pass

    def read_frame(self) -> bytes:
        t = time.monotonic()
        # syllable-ish bursts: speak ~1.6 s, pause ~0.8 s
        cycle = t % 2.4
        amp = 3000 if cycle < 1.6 else 0
        ts = (np.arange(FRAME_SAMPLES) / MODEL_RATE) + self.phase
        x = (amp * np.sin(2 * np.pi * 180 * ts)
             * (1 + 0.5 * np.sin(2 * np.pi * 4.5 * ts))).astype(np.int16)
        self.phase += FRAME_SAMPLES / MODEL_RATE
        return x.tobytes()


async def run(opts):
    url = f"ws://127.0.0.1:{opts.port}/v1/dialogue"
    sessions_dir = os.path.dirname(opts.csv) or "."
    os.makedirs(sessions_dir, exist_ok=True)

    csv_f = open(opts.csv, "w", buffering=1)
    csv_f.write("kind,t_send_ms,t_recv_ms,frame_idx,bytes,samples,"
                "gap_ms,step_est_ms,note\n")
    t0 = time.monotonic()
    ms = lambda: (time.monotonic() - t0) * 1000.0

    src = (SyntheticSource() if opts.synthetic
           else MicSource(opts.mic_rate, device=opts.mic_device))
    src.start()
    audio_q: queue.Queue[bytes] = queue.Queue()
    audio_log = (open(opts.save_audio + ".raw", "wb")
                 if opts.save_audio else None)
    out_errors = 0

    out_kwargs = {}
    if opts.out_device is not None:
        out_kwargs["device"] = opts.out_device
    out = sd.OutputStream(samplerate=MODEL_RATE, channels=1, dtype="int16",
                          blocksize=OUT_CHUNK, **out_kwargs)
    out.start()

    def player():
        nonlocal out_errors
        while True:
            b = audio_q.get()
            if b is None:
                return
            if audio_log:
                audio_log.write(b)
            try:
                out.write(np.frombuffer(b, dtype=np.int16))
            except Exception as e:
                out_errors += 1
                if out_errors <= 3:
                    print(f"[out err] {e}", file=sys.stderr)


    import threading
    th = threading.Thread(target=player, daemon=True)
    th.start()

    send_times: list[float] = []
    recv_times: list[float] = []
    gap_send: list[float] = []
    text_events = 0
    audio_frames = 0
    started_sample_rate = None
    started_frame_samples = None
    wire_frames = []          # exact binary-message sizes from server
    warnings = []

    async with websockets.connect(url, max_size=2 ** 22) as ws:
        start_msg = {"type": "start",
                     "sample_rate": 16000 if opts.start_16k else MODEL_RATE,
                     "voice": "me", "language": "en",
                     "max_seconds": opts.duration + 60}
        await ws.send(json.dumps(start_msg))
        print(f">>> start: {json.dumps(start_msg)}")

        # reader task: classify incoming messages
        async def reader():
            nonlocal started_sample_rate, started_frame_samples, text_events
            nonlocal audio_frames, wire_frames, recv_times
            async for msg in ws:
                if isinstance(msg, bytes):
                    audio_frames += 1
                    wire_frames.append(len(msg))
                    audio_q.put(msg)
                    recv_times.append(ms())
                    csv_f.write(f"recv,{ms():.1f},,{len(recv_times)},"
                                f"{len(msg)},,{(recv_times[-1]-recv_times[-2]):.1f}"
                                f",,\n" if len(recv_times) > 1 else
                                f"recv,{ms():.1f},,{len(recv_times)},{len(msg)},,0,,\n")
                else:
                    ev = json.loads(msg)
                    et = ev.get("type")
                    if et == "started":
                        started_sample_rate = ev.get("sample_rate")
                        started_frame_samples = ev.get("frame_samples")
                        print(f"<<< started: {msg}")
                    elif et == "text":
                        text_events += 1
                        print(f"<<< text: {ev.get('text','')}")
                    elif et in ("end", "error"):
                        print(f"<<< {et}: {msg}")
                        return
                    else:
                        print(f"<<< {et}: {msg}")

        rt = asyncio.ensure_future(reader())

        # sender loop: 133 ms cadence
        next_t = time.monotonic()
        n_frames = int(opts.duration / FRAME_SECS)
        sent_samples = 0
        dropped = 0
        for i in range(n_frames):
            raw = src.read_frame()
            if opts.mic_rate != MODEL_RATE and not opts.synthetic:
                x = np.frombuffer(raw, dtype=np.int16)
                raw = resample_linear(x, opts.mic_rate, MODEL_RATE).tobytes()
            now = time.monotonic()
            if not opts.no_pace:
                if now < next_t:
                    await asyncio.sleep(next_t - now)
                elif now - next_t > 0.05:
                    warnings.append(f"frame {i}: cadence slipped "
                                    f"{(now-next_t)*1000:.0f} ms")
                next_t += FRAME_SECS
            await ws.send(raw)
            sent_samples += len(raw) // 2
            send_times.append(ms())
            csv_f.write(f"send,{ms():.1f},,{i},{len(raw)},{len(raw)//2},"
                        f"{(send_times[-1]-send_times[-2]):.1f},,\n"
                        if i > 0 else
                        f"send,{ms():.1f},,{i},{len(raw)},{len(raw)//2},0,,\n")
        print(f"--- sent {n_frames} frames ({sent_samples} samples)")

        # drain replies ~2 s beyond the last frame, then hang up
        await asyncio.sleep(2.0)
        await ws.send(json.dumps({"type": "hang_up"}))
        try:
            await asyncio.wait_for(rt, timeout=5.0)
        except asyncio.TimeoutError:
            pass

    src.stop()
    audio_q.put(None)
    th.join(timeout=3)
    out.stop(); out.close()
    if audio_log:
        audio_log.close()
    csv_f.close()

    # summary
    dur = time.monotonic() - t0
    print(f"\n=== summary ===")
    print(f"wall seconds        : {dur:.1f}")
    print(f"frames sent         : {len(send_times)}")
    print(f"audio frames recv   : {audio_frames}")
    print(f"text events         : {text_events}")
    if started_sample_rate:
        print(f"server sample_rate  : {started_sample_rate} "
              f"(frame_samples={started_frame_samples})")
    if len(send_times) > 1:
        s_gaps = np.diff(send_times) * 1000
        print(f"send cadence ms     : p50 {np.percentile(s_gaps,50):.1f} "
              f"p95 {np.percentile(s_gaps,95):.1f}")
    if len(recv_times) > 1:
        # inter-arrival gap of model-audio frames ≈ server step time once the
        # pipeline is primed (each recv answers one 133 ms input frame)
        r_gaps = np.diff(recv_times)
        # drop the first 20 frames (prompt priming transient)
        tail = r_gaps[20:] if len(r_gaps) > 40 else r_gaps
        print(f"recv step ms        : p50 {np.percentile(tail,50):.1f} "
              f"p95 {np.percentile(tail,95):.1f} "
              f"mean {tail.mean():.1f} (server step-time estimate, "
              f"after frame 20)")
    if wire_frames:
        uniq = sorted(set(wire_frames))
        print(f"server frame sizes  : {len(wire_frames)} msgs, "
              f"sizes {uniq[:5]}{'...' if len(uniq) > 5 else ''}")
    for w in warnings[:20]:
        print(f"[cadence warn] {w}")
    print(f"dropped-cadence warnings: {len(warnings)}")
    print(f"speaker output errors: {out_errors}")
    if opts.save_audio and audio_frames:
        import wave
        with wave.open(opts.save_audio, "wb") as w:
            w.setnchannels(1); w.setsampwidth(2); w.setframerate(MODEL_RATE)
            with open(opts.save_audio + ".raw", "rb") as r:
                w.writeframes(r.read())
        os.remove(opts.save_audio + ".raw")
        print(f"model audio saved    : {opts.save_audio}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8091)
    ap.add_argument("--duration", type=float, default=60.0)
    ap.add_argument("--csv", default="sessions/probe.csv")
    ap.add_argument("--mic-rate", type=int, default=16000)
    ap.add_argument("--mic-device", type=int, default=None,
                    help="sounddevice input index (see sd.query_devices())")
    ap.add_argument("--out-device", type=int, default=None,
                    help="sounddevice output index (see sd.query_devices())")
    ap.add_argument("--start-16k", action="store_true",
                    help="send start with sample_rate 16000 (OQ1)")
    ap.add_argument("--synthetic", action="store_true",
                    help="no mic; send synthetic audio")
    ap.add_argument("--save-audio", default=None,
                    help="save model audio to a 24k mono s16le WAV")
    ap.add_argument("--no-pace", action="store_true",
                    help="send frames as fast as possible (burst mode: "
                         "recv inter-arrival = server compute step time)")

    opts = ap.parse_args()

    if opts.mic_rate not in (16000, 24000, 44100, 48000):
        print("--mic-rate must be a rate sounddevice supports", file=sys.stderr)

    asyncio.run(run(opts))


if __name__ == "__main__":
    main()
