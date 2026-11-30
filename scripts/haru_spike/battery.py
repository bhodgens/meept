"""battery.py — leaf-03 latency battery (Q-C) + Q-D export driver.

For each question in questions.txt (one numbered question per line):

    1. one dialogue session with the phatic card (arm) active or plain,
    2. the scripted question text is TTS-rendered (vc_ce7d47c6) and fed as
       USER AUDIO (the rig has no mic; per the standing STT ruling the
       question arrival is marked by a user_partial trace line logged when
       the question audio finishes — "question end"),
    3. question-end triggers brain -> TTS -> inject (speaker_mix = best mode
       from 02-answers.md: Haru never hears the answer, so it cannot echo
       it; Q-A.3ii "works"),
    4. per-question CC trace + per-question wav bundle:
           sessions/03-battery-<arm>-N.jsonl
           sessions/03-battery-<arm>-N.wav   (everything played to the user)

Latency intervals (methodology, used consistently in findings.md):

    trigger_gap        = brain_start.t - question_end.t   (dispatch path)
    brain_ttfb         = content_first.t - brain_start.t  (brain+TTS first chunk)
    total (Q-C metric) = content_first.t - question_end.t (the felt latency)

content_first here = first TTS chunk STAGED for playback (speaker_mix plays
staged chunks immediately), which is when content audio reaches the user
path. Question-end is when the user's question audio finished reaching the
rig — the earliest moment a real listener would expect an answer.

Usage:
    python3 battery.py --arm phatic --questions questions.txt --card phatic_card_battery.json
    python3 battery.py --arm plain  --questions questions.txt --no-card
    python3 battery.py --selftest
"""
from __future__ import annotations

import argparse
import asyncio
import json
import os
import struct
import sys
import time
import urllib.request
import wave

import numpy as np

try:
    import websockets
except ImportError:
    sys.exit("install websockets into .venv-spike first")

from brain_client import BrainClient, GET_TIME_TOOL, context_from_trace_lines, get_time_impl
from trace_logger import (
    MODEL_RATE,
    FRAME_MS,
    FRAME_SAMPLES,
    TraceLogger,
    validate_trace_file,
)
from tts_client import TtsClient

WS_PATH = "/v1/dialogue"
SPIKE_DIR = os.path.dirname(os.path.abspath(__file__))
SESSIONS = os.path.join(SPIKE_DIR, "sessions")


def render24(sentence: str) -> bytes:
    """qwen3-TTS (CD endpoint) renders the question as 24k s16le PCM."""
    req = urllib.request.Request(
        "http://socrates:8001/v1/audio/speech/pcm-stream",
        data=json.dumps(
            {"text": sentence, "voice": "vc_ce7d47c6", "chunk_size": 4}
        ).encode("utf-8"),
        headers={"Content-Type": "application/json"},
    )
    pcm = bytearray()
    with urllib.request.urlopen(req, timeout=30) as r:
        while True:
            hdr = r.read(4)
            if len(hdr) < 4:
                break
            n = struct.unpack(">I", hdr)[0]
            if n == 0:
                break
            pcm.extend(r.read(n))
    return bytes(pcm)


def load_card(path: str | None) -> dict | None:
    if path is None:
        return None
    with open(path, encoding="utf-8") as f:
        return json.load(f)


class BatteryRun:
    """One question = one session. Pacing loop per bridge.py semantics."""

    def __init__(self, opts, trace: TraceLogger):
        self.opts = opts
        self.trace = trace
        self.sink: list[bytes] = []  # everything the user would hear
        self.brain: BrainClient | None = None
        self.tts = TtsClient(opts.tts_url) if opts.tts_url else None
        if opts.brain:
            self.brain = BrainClient(opts.brain_url, model=opts.brain_model)
            self.brain.register_tool(GET_TIME_TOOL, get_time_impl)
        self.question_end_t: int | None = None
        self.injecting = False
        self.buf = bytearray()  # staged TTS pcm (speaker_mix path)
        self.duck_active = False
        self.frames_muted = 0
        self.content_first_logged = False

    # -- pipeline (worker thread body) ------------------------------------
    def pipeline(self, question: str) -> None:
        t_qe = self.question_end_t
        t_brain_start = self.trace.brain_start(question)
        answer = ""
        if self.brain is not None:
            try:
                msgs = context_from_trace_lines(
                    [],
                    system_prompt=(
                        "You are the factual brain behind a spoken front-end "
                        "(Haru). Answer in 1-3 short spoken sentences. "
                        "Use tools when they help."
                    ),
                )
                msgs.append({"role": "user", "content": question})
                res = self.brain.complete(msgs)
                answer = res["text"].strip()
            except Exception as e:  # noqa: BLE001
                print(f"[brain] FAILED: {e}", file=sys.stderr)
        self.trace.brain_done(a_chars=len(answer), ms=self.trace.now_ms() - t_brain_start)
        if not answer or self.tts is None:
            return
        # duck: model audio muted while the answer is staged/played
        self.duck_active = True
        try:
            with self.tts.stream(answer) as s:
                first = True
                for pcm in s.chunks():
                    self.buf.extend(pcm)
                    if first:
                        first = False
                        self.trace.content_first(
                            ms_since_brain_start=self.trace.now_ms() - t_brain_start
                        )
                        self.content_first_logged = True
                self.trace.inject(src="qwen3-tts", into="speaker_mix", chars=len(answer))
        except Exception as e:  # noqa: BLE001
            print(f"[tts] FAILED: {e}", file=sys.stderr)
        finally:
            self.duck_active = False

    # -- session -----------------------------------------------------------
    async def run(self, question: str) -> bool:
        opts = self.opts
        url = f"ws://{opts.host}:{opts.port}{WS_PATH}"
        q_pcm = render24(question)
        n_q_frames = (len(q_pcm) + FRAME_SAMPLES * 2 - 1) // (FRAME_SAMPLES * 2)
        q_padded = q_pcm + b"\x00" * (n_q_frames * FRAME_SAMPLES * 2 - len(q_pcm))
        lead_frames = int(opts.lead_silence * 1000 / FRAME_MS)
        tail_frames = int(opts.tail_silence * 1000 / FRAME_MS)
        total = lead_frames + n_q_frames + tail_frames + int(18 * 1000 / FRAME_MS)
        started = threading_evt = None
        async with websockets.connect(url, max_size=2**22) as ws:
            start = {
                "type": "start",
                "sample_rate": MODEL_RATE,
                "voice": opts.voice,
                "language": opts.language,
                "max_seconds": int(total * FRAME_MS / 1000) + 60,
            }
            card = load_card(opts.card)
            if card:
                start["name"] = card.get("name", "Haru")
                start["persona"] = card.get("persona", "")
                start["backchannel"] = card.get("backchannel", "high")
                start["other_name"] = card.get("other_name", "Meept")
                start["relationship"] = card.get("relationship", "colleague")
                start["situation"] = card.get("situation", "")
                start["eop_bias"] = float(card.get("eop_bias", 0.0))
            await ws.send(json.dumps(start))
            while True:
                m = await asyncio.wait_for(ws.recv(), timeout=15)
                if isinstance(m, str) and json.loads(m).get("type") == "started":
                    break

            text_buf: list[str] = []
            async def reader() -> None:
                async for msg in ws:
                    if isinstance(msg, bytes):
                        if self.duck_active:
                            self.frames_muted += 1  # counted, not played
                        else:
                            self.sink.append(msg)
                        continue
                    ev = json.loads(msg)
                    if ev.get("type") == "text":
                        text_buf.append(ev.get("text", ""))
                        self.trace.haru_text(ev.get("text", ""), frame=i)
                    elif ev.get("type") in ("end", "error"):
                        return

            rd = asyncio.ensure_future(reader())

            zero = np.zeros(FRAME_SAMPLES, dtype=np.int16).tobytes()
            next_t = time.monotonic()
            import threading

            trig_fired = False
            q_end_i = lead_frames + n_q_frames  # pacing tick index of question end
            for i in range(1, total + 1):
                await asyncio.sleep(max(0.0, next_t - time.monotonic()))
                next_t += FRAME_MS / 1000.0
                if i <= lead_frames:
                    await ws.send(zero)
                elif i <= q_end_i:
                    await ws.send(q_padded[(i - lead_frames - 1) * FRAME_SAMPLES * 2:
                                           (i - lead_frames) * FRAME_SAMPLES * 2])
                else:
                    await ws.send(zero)
                if not trig_fired and i >= q_end_i:
                    trig_fired = True
                    self.question_end_t = self.trace.user_partial(question, stt="rumble-synth-fixture")
                    import threading as _th
                    _th.Thread(target=self.pipeline, args=(question,), daemon=True).start()
                # drain staged TTS to the sink (speaker_mix: play as staged)
                if self.buf:
                    take = bytes(self.buf)
                    self.buf.clear()
                    self.sink.extend(take[i:i + FRAME_SAMPLES * 2]
                                     for i in range(0, len(take) - len(take) % (FRAME_SAMPLES * 2),
                                                    FRAME_SAMPLES * 2))
            await asyncio.sleep(0.3)
            try:
                await ws.send(json.dumps({"type": "hang_up"}))
            except Exception:
                pass
            try:
                await asyncio.wait_for(rd, timeout=6.0)
            except Exception:
                rd.cancel()
        return self.content_first_logged

    def save_wav(self, path: str) -> None:
        if not self.sink:
            return
        with wave.open(path, "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(MODEL_RATE)
            w.writeframes(b"".join(self.sink))


def run_one(opts, question: str, idx: int, arm: str) -> dict:
    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    trace_path = os.path.join(SESSIONS, f"{stamp}-03-battery-{arm}-{idx}.jsonl")
    wav_path = os.path.join(SESSIONS, f"{stamp}-03-battery-{arm}-{idx}.wav")
    trace = TraceLogger(trace_path)
    card = load_card(opts.card) if opts.card else None
    trace.session_start({
        "mode": "battery",
        "arm": arm,
        "inject_mode": "speaker_mix",
        "url": f"ws://{opts.host}:{opts.port}{WS_PATH}",
        "user_rate": 16000,
        "model_rate": MODEL_RATE,
        "frame_samples": FRAME_SAMPLES,
        "card": card,
        "brain": opts.brain_url if opts.brain else None,
        "tts": opts.tts_url,
        "question": question,
        "stt": "rumble-synth-fixture",
    })
    run = BatteryRun(opts, trace)
    ok = asyncio.run(run.run(question))
    run.save_wav(wav_path)
    trace.close()
    recs = validate_trace_file(trace_path)
    return {"trace": trace_path, "wav": wav_path, "ok": ok, "records": recs}


def compute_intervals(recs: list[dict]) -> dict | None:
    qe = next((r["t"] for r in recs if r["kind"] == "user_partial"), None)
    bs = next((r["t"] for r in recs if r["kind"] == "brain_start"), None)
    cf = next((r["t"] for r in recs if r["kind"] == "content_first"), None)
    bd = next((r for r in recs if r["kind"] == "brain_done"), None)
    if qe is None or bs is None or cf is None:
        return None
    brain_done_ms = (bd["t"] - bs) if bd else None
    return {
        "trigger_gap": bs - qe,
        "brain_ttfb": cf - bs,
        "total": cf - qe,
        "brain_done_ms": brain_done_ms,
    }


def _selftest() -> int:
    # offline: questions file parses; interval math on a synthetic trace
    tmp = "/tmp/03-battery-selftest.jsonl"
    tr = TraceLogger(tmp, fsync=False)
    qe = tr.user_partial("what time is it?", stt="rumble-synth-fixture")
    bs = tr.brain_start("what time is it?")
    tr.brain_done(a_chars=30, ms=tr.now_ms() - bs)
    tr.inject(src="qwen3-tts", into="speaker_mix", chars=30)
    tr.content_first(ms_since_brain_start=tr.now_ms() - bs)
    tr.close()
    recs = validate_trace_file(tmp)
    iv = compute_intervals(recs)
    assert iv and iv["trigger_gap"] >= 0 and iv["total"] >= iv["brain_ttfb"], iv
    print("battery selftest: PASS", iv)
    return 0


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="leaf-03 latency battery")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8091)
    ap.add_argument("--arm", choices=("phatic", "plain"), default=None)
    ap.add_argument("--card", default=None, help="phatic card JSON (phatic arm)")
    ap.add_argument("--questions", default=os.path.join(SPIKE_DIR, "questions.txt"))
    ap.add_argument("--voice", default="me")
    ap.add_argument("--language", default="en")
    ap.add_argument("--brain", action="store_true", default=True)
    ap.add_argument("--no-brain", dest="brain", action="store_false")
    ap.add_argument("--brain-url", default="http://127.0.0.1:8080")
    ap.add_argument("--brain-model", default="default")
    ap.add_argument("--tts-url", default="http://socrates:8001")
    ap.add_argument("--lead-silence", type=float, default=1.5,
                    help="silence before the question (session settle)")
    ap.add_argument("--tail-silence", type=float, default=1.0)
    ap.add_argument("--only", type=int, nargs="*", default=None,
                    help="run only these 1-based question numbers (debug)")
    ap.add_argument("--selftest", action="store_true")
    opts = ap.parse_args(argv)

    if opts.selftest:
        return _selftest()

    questions = [l.strip() for l in open(opts.questions, encoding="utf-8") if l.strip()]
    wanted = opts.only or range(1, len(questions) + 1)
    results = []
    for n in wanted:
        q = questions[n - 1]
        print(f"=== Q{n} ({opts.arm}): {q[:60]}...")
        try:
            r = run_one(opts, q, n, opts.arm)
        except Exception as e:  # noqa: BLE001
            print(f"  RUN FAILED: {e!r}")
            results.append({"n": n, "ok": False, "err": repr(e)})
            continue
        iv = compute_intervals(r["records"])
        print(f"  ok={r['ok']} intervals={iv}")
        results.append({"n": n, "ok": r["ok"], "intervals": iv,
                        "trace": r["trace"], "wav": r["wav"]})
    out = os.path.join(SPIKE_DIR, f"battery-results-{opts.arm}.json")
    with open(out, "w", encoding="utf-8") as f:
        json.dump(results, f, indent=2)
    print(f"wrote {out}")
    return 0 if all(r["ok"] for r in results) else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
