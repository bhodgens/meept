"""proof.py — leaf-03 end-to-end hybrid PROOF (real-reference re-run addendum).

Shape under test (the owner's directive: "prove this path possible"):

    user question (TTS-rendered, vc_ce7d47c6, scripted — no mic)
      -> Haru-4B-F16 duplex front (voice `me` = voice/me_real.wav, phatic card)
      -> question-end trigger -> brain (LFM2.5 @ 127.0.0.1:8080, get_time tool)
      -> qwen3-TTS pcm-stream (voice vc_ce7d47c6, chunk_size 4)
      -> speaker_mix injection (duck Haru during stage/play, un-duck at end)

Per question: sessions/<utc>-proof-<n>.jsonl (Contract CC) + .wav of the
user-path audio. Post-run checks per question:
    duck_frames   <= 130
    content_first - brain_start < 2500 ms
    phatic_ack    haru_text non-empty between question_end and content_first
    echo_check    no numeric/fact token of the brain answer in any haru_text
    resume_check  Haru audio frames received after duck end

Usage: python3 proof.py --only 1 5 4 10
"""
from __future__ import annotations

import asyncio
import json
import os
import re
import struct
import sys
import threading
import time
import urllib.request
import wave

import numpy as np
import websockets

from battery import load_card, render24, SESSIONS, WS_PATH
from brain_client import BrainClient, GET_TIME_TOOL, get_time_impl
from trace_logger import MODEL_RATE, FRAME_MS, FRAME_SAMPLES, TraceLogger, validate_trace_file
from tts_client import TtsClient

SPIKE_DIR = os.path.dirname(os.path.abspath(__file__)) or "."


class ProofRun:
    def __init__(self, opts, trace: TraceLogger):
        self.opts = opts
        self.trace = trace
        self.sink: list[bytes] = []
        self.brain = BrainClient(opts.brain_url, model=opts.brain_model)
        self.brain.register_tool(GET_TIME_TOOL, get_time_impl)
        self.tts = TtsClient(opts.tts_url)
        self.question_end_t: int | None = None
        self.duck_active = False
        self.frames_muted = 0
        self.frames_after_duck = 0
        self.buf = bytearray()
        self.content_first_logged = False
        self.answer_text = ""
        self.haru_texts: list[tuple[int, str]] = []  # (t, text)
        self.inject_t: int | None = None

    def pipeline(self, question: str) -> None:
        t_brain_start = self.trace.brain_start(question)
        answer = ""
        try:
            msgs = [{"role": "system", "content": (
                "You are the factual brain behind a spoken front-end (Haru). "
                "Answer in 1-3 short spoken sentences. Use tools when they help.")}]
            msgs.append({"role": "user", "content": question})
            res = self.brain.complete(msgs)
            answer = res["text"].strip()
        except Exception as e:  # noqa: BLE001
            print(f"[brain] FAILED: {e}", file=sys.stderr)
        self.trace.brain_done(a_chars=len(answer), ms=self.trace.now_ms() - t_brain_start)
        self.answer_text = answer
        if not answer:
            return
        self.duck_active = True
        try:
            with self.tts.stream(answer) as s:
                first = True
                for pcm in s.chunks():
                    self.buf.extend(pcm)
                    if first:
                        first = False
                        self.trace.content_first(
                            ms_since_brain_start=self.trace.now_ms() - t_brain_start)
                        self.content_first_logged = True
                self.trace.duck(frames=self.frames_muted, reason="brain-tts-inject")
                self.trace.inject(src="qwen3-tts", into="speaker_mix", chars=len(answer))
                self.inject_t = self.trace.now_ms()
        except Exception as e:  # noqa: BLE001
            print(f"[tts] FAILED: {e}", file=sys.stderr)
        finally:
            self.duck_active = False

    async def run(self, question: str) -> bool:
        opts = self.opts
        url = f"ws://{opts.host}:{opts.port}{WS_PATH}"
        q_pcm = render24(question)
        n_q_frames = (len(q_pcm) + FRAME_SAMPLES * 2 - 1) // (FRAME_SAMPLES * 2)
        q_padded = q_pcm + b"\x00" * (n_q_frames * FRAME_SAMPLES * 2 - len(q_pcm))
        lead_frames = int(opts.lead_silence * 1000 / FRAME_MS)
        tail_frames = int(opts.tail_silence * 1000 / FRAME_MS)
        total = lead_frames + n_q_frames + tail_frames + int(16 * 1000 / FRAME_MS)
        async with websockets.connect(url, max_size=2**22) as ws:
            card = load_card(opts.card)
            start = {"type": "start", "sample_rate": MODEL_RATE, "voice": opts.voice,
                     "language": opts.language,
                     "max_seconds": int(total * FRAME_MS / 1000) + 60}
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

            async def reader() -> None:
                async for msg in ws:
                    if isinstance(msg, bytes):
                        if self.duck_active:
                            self.frames_muted += 1
                        elif self.inject_t is not None:
                            self.frames_after_duck += 1
                        else:
                            self.sink.append(msg)
                        continue
                    ev = json.loads(msg)
                    if ev.get("type") == "text":
                        t = self.trace.haru_text(ev.get("text", ""), frame=self._frame_i)
                        self.haru_texts.append((t, ev.get("text", "")))
                    elif ev.get("type") in ("end", "error"):
                        return

            rd = asyncio.ensure_future(reader())
            zero = np.zeros(FRAME_SAMPLES, dtype=np.int16).tobytes()
            next_t = time.monotonic()
            trig_fired = False
            self._frame_i = 0
            q_end_i = lead_frames + n_q_frames
            for i in range(1, total + 1):
                self._frame_i = i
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
                    self.question_end_t = self.trace.user_partial(
                        question, stt="rumble-synth-fixture")
                    threading.Thread(target=self.pipeline, args=(question,),
                                     daemon=True).start()
                if self.buf:
                    take = bytes(self.buf)
                    self.buf.clear()
                    self.sink.extend(take[k:k + FRAME_SAMPLES * 2]
                                     for k in range(0, len(take) - len(take) % (FRAME_SAMPLES * 2),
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


def check_run(recs, run: ProofRun) -> dict:
    qe = next((r["t"] for r in recs if r["kind"] == "user_partial"), None)
    bs = next((r["t"] for r in recs if r["kind"] == "brain_start"), None)
    cf = next((r["t"] for r in recs if r["kind"] == "content_first"), None)
    duck = next((r for r in recs if r["kind"] == "duck"), None)
    checks = {}
    checks["duck_frames"] = duck["frames"] if duck else None
    checks["duck_ok"] = duck is not None and duck["frames"] <= 130
    checks["content_first_ms"] = (cf - bs) if (bs is not None and cf is not None) else None
    checks["latency_ok"] = checks["content_first_ms"] is not None and checks["content_first_ms"] < 2500
    checks["total_ms"] = (cf - qe) if (qe is not None and cf is not None) else None
    ack = [(t, txt) for t, txt in run.haru_texts if txt.strip() and qe <= t <= cf]
    checks["phatic_ack"] = bool(ack)
    checks["phatic_ack_text"] = " ".join(txt for _t, txt in ack)[:120]
    # echo check: numeric tokens (and any 2+ digit group) from the answer
    facts = set(re.findall(r"\d[\d,\.]*", run.answer_text))
    facts = {f.strip(",.") for f in facts if len(f.strip(",.")) >= 2}
    all_haru = " ".join(txt for _, txt in run.haru_texts).lower()
    echoed = sorted(f for f in facts if f.lower() in all_haru)
    checks["echo_tokens_checked"] = sorted(facts)
    checks["echoed"] = echoed
    checks["echo_ok"] = not echoed
    checks["resume_frames"] = run.frames_after_duck
    checks["resume_ok"] = run.frames_after_duck > 0
    checks["answer_text"] = run.answer_text[:300]
    checks["all_ok"] = all(checks[k] for k in
                           ("duck_ok", "latency_ok", "phatic_ack", "echo_ok", "resume_ok"))
    return checks


def run_one(opts, question: str, idx: int) -> dict:
    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    trace_path = os.path.join(SESSIONS, f"{stamp}-proof-{idx}.jsonl")
    wav_path = os.path.join(SESSIONS, f"{stamp}-proof-{idx}.wav")
    trace = TraceLogger(trace_path)
    card = load_card(opts.card)
    trace.session_start({
        "mode": "proof",
        "inject_mode": "speaker_mix",
        "url": f"ws://{opts.host}:{opts.port}{WS_PATH}",
        "model_rate": MODEL_RATE,
        "card": card,
        "brain": opts.brain_url,
        "tts": opts.tts_url,
        "question": question,
        "stt": "rumble-synth-fixture",
        "haru_voice_ref": "voice/me_real.wav",
    })
    run = ProofRun(opts, trace)
    ok = asyncio.run(run.run(question))
    run.save_wav(wav_path)
    trace.close()
    recs = validate_trace_file(trace_path)
    checks = check_run(recs, run)
    return {"n": idx, "ok": ok, "trace": trace_path, "wav": wav_path,
            "question": question, **checks}


def main(argv):
    import argparse
    ap = argparse.ArgumentParser(description="leaf-03 end-to-end hybrid proof")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8091)
    ap.add_argument("--card", default=os.path.join(SPIKE_DIR, "phatic_card_battery.json"))
    ap.add_argument("--questions", default=os.path.join(SPIKE_DIR, "questions.txt"))
    ap.add_argument("--voice", default="me")
    ap.add_argument("--language", default="en")
    ap.add_argument("--brain-url", default="http://127.0.0.1:8090")
    ap.add_argument("--brain-model", default="lfm-8b-q4")
    ap.add_argument("--tts-url", default="http://socrates:8001")
    ap.add_argument("--lead-silence", type=float, default=1.5)
    ap.add_argument("--tail-silence", type=float, default=1.0)
    ap.add_argument("--only", type=int, nargs="+", required=True)
    ap.add_argument("--out", default=os.path.join(SPIKE_DIR, "proof-results.json"))
    opts = ap.parse_args(argv)

    questions = [l.strip() for l in open(opts.questions, encoding="utf-8") if l.strip()]
    results = []
    for n in opts.only:
        q = questions[n - 1]
        print(f"=== proof Q{n}: {q}", flush=True)
        try:
            r = run_one(opts, q, n)
        except Exception as e:  # noqa: BLE001
            print(f"  RUN FAILED: {e!r}")
            results.append({"n": n, "ok": False, "err": repr(e)})
            continue
        print(f"  duck={r['duck_frames']} cf_ms={r['content_first_ms']} "
              f"total={r['total_ms']} ack={r['phatic_ack']} echo_ok={r['echo_ok']} "
              f"resume={r['resume_frames']} ALL_OK={r['all_ok']}")
        print(f"  answer: {r['answer_text'][:140]!r}")
        results.append(r)
        with open(opts.out, "w", encoding="utf-8") as f:
            json.dump(results, f, indent=2)
    all_ok = all(r.get("all_ok") for r in results)
    print("PROOF:", "ALL GREEN" if all_ok else "SOME CHECKS RED")
    return 0 if all_ok else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
