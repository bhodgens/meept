"""haru_say.py — make the Haru-4B dialogue model speak FIXED sentences (Q-D exports).

Haru is a dialogue model (no text input for synthesis — `speech tts` refuses
it: "haru-4b is a model of speech dialogue and takes no text"). The only way
to get Haru audio of a chosen sentence is a dialogue session where the
requested sentence arrives as USER AUDIO (qwen3-TTS-rendered, vc_ce7d47c6)
under a repeat-exactly persona card, capturing Haru's reply audio frames.

This is the Q-D "Haru side" mechanism. It is honest about what it measures:
Haru's voice CLONE quality (voice=me reference -> Haru speaking), not Haru's
natural conversational behavior.

Usage: python3 haru_say.py "Sentence one." out.wav [more pairs...]
"""
from __future__ import annotations

import asyncio
import json
import struct
import sys
import time
import urllib.request
import wave

import numpy as np
import websockets

MODEL_RATE = 24000
FRAME_SAMPLES = 3200
FRAME_MS = 133
WS_URL = "ws://127.0.0.1:8091/v1/dialogue"

REPEAT_CARD = {
    "persona": (
        "You are a voice actor recording scripted lines in a booth. When the "
        "director (the user) speaks a line, repeat EXACTLY what they said, "
        "word for word, in your own voice, with natural energy. Never add "
        "commentary, never answer, never ask questions — just take 1: the "
        "line, verbatim."
    ),
    "name": "Actor",
    "backchannel": "low",
    "other_name": "Director",
    "relationship": "director and voice actor",
    "situation": (
        "Recording booth session. The director reads a line; the actor "
        "repeats it exactly as directed, one take, no extras."
    ),
    "eop_bias": 0.0,
}


def render24(sentence: str) -> bytes:
    """qwen3-TTS (CD endpoint) renders the sentence as 24k s16le PCM."""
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


async def haru_say(sentence: str, out_wav: str, card: dict | None = None,
                   speak_secs: float = 16.0) -> tuple[float, str]:
    pcm = render24(sentence)
    n_frames = (len(pcm) + FRAME_SAMPLES * 2 - 1) // (FRAME_SAMPLES * 2)
    pcm_p = pcm + b"\x00" * (n_frames * FRAME_SAMPLES * 2 - len(pcm))
    reply = bytearray()
    text: list[str] = []
    async with websockets.connect(WS_URL, max_size=2**22) as ws:
        start = {"type": "start", "sample_rate": MODEL_RATE, "voice": "me",
                 "language": "en", "max_seconds": 60}
        if card:
            start.update(card)
        await ws.send(json.dumps(start))
        ev_done = False

        async def reader() -> None:
            nonlocal ev_done
            async for msg in ws:
                if isinstance(msg, bytes):
                    reply.extend(msg)
                    continue
                ev = json.loads(msg)
                if ev.get("type") == "text":
                    text.append(ev.get("text", ""))
                elif ev.get("type") in ("end", "error"):
                    print(f"  <<< {ev.get('type')}: {str(msg)[:160]}")
                    ev_done = True
                    return

        rd = asyncio.ensure_future(reader())
        zero = np.zeros(FRAME_SAMPLES, dtype=np.int16).tobytes()
        next_t = time.monotonic()
        total = int(speak_secs * 1000 / FRAME_MS)
        for i in range(1, total + 1):
            await asyncio.sleep(max(0.0, next_t - time.monotonic()))
            next_t += FRAME_MS / 1000.0
            if i <= n_frames:
                await ws.send(pcm_p[(i - 1) * FRAME_SAMPLES * 2: i * FRAME_SAMPLES * 2])
            else:
                await ws.send(zero)
        await asyncio.sleep(0.2)
        try:
            await ws.send(json.dumps({"type": "hang_up"}))
        except Exception:
            pass
        try:
            await asyncio.wait_for(rd, timeout=6.0)
        except Exception:
            rd.cancel()
    dur = len(reply) / (MODEL_RATE * 2)
    with wave.open(out_wav, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(MODEL_RATE)
        w.writeframes(bytes(reply))
    return dur, "".join(text)


def main(argv: list[str]) -> int:
    pairs: list[tuple[str, str]] = []
    i = 1
    while i + 1 < len(argv) + 1 and i < len(argv):
        pairs.append((argv[i], argv[i + 1]))
        i += 2
    for sentence, out in pairs:
        dur, txt = asyncio.run(haru_say(sentence, out, card=REPEAT_CARD))
        print(f"{out}: {dur:.1f}s  text={txt.strip()[:160]!r}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
