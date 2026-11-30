#!/usr/bin/env python3
"""Contract-CA <-> haru.server protocol shim for meept's haru voice leg.

Front (what meept's internal/voice/haru adapter dials, Contract CA /
speech.cpp shape):
  ws://127.0.0.1:<port>/v1/dialogue
  client -> {\"type\":\"start\", sample_rate, voice, language, ...} FLAT
            (options object tolerated but ignored)
  client -> binary s16le mono frames (16k or 24k auto-detected by rate
            from the start message), paced by the caller
  server -> {\"type\":\"started\",...} then binary s16le 24k model frames
            paced one-per-user-frame, {\"type\":\"text\"} when the model
            emits text, {\"type\":\"end\"} on close.

Back (the real model): socrates:8998 haru.server
  POST /api/session {system_prompt, reference_audio_id, guidance_scale}
  ws :8998 /api/chat?session_id=... binary [kind][payload]:
  0x00 handshake, 0x01 ogg-opus pages (24k mono), 0x02 utf8 text, 0x06 ping.

Also serves GET /api/reference_audio-style upload emulation:
  POST http://<shim>/reference  body: raw wav bytes  -> {\"id\": ...}
  (uploaded upstream once; the id is cached and reused for sessions)

Run:
  python3 haru_ca_shim.py --reference /path/to/me_real.wav [--port 8100]
"""
from __future__ import annotations

import argparse
import asyncio
import io
import json
import logging
import urllib.request
import wave

import sphn
import websockets
from aiohttp import web

log = logging.getLogger("haru-ca-shim")
logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")

UP_HOST = "socrates"
UP_PORT = 8998
KIND_HANDSHAKE, KIND_AUDIO, KIND_TEXT, KIND_PING = 0x00, 0x01, 0x02, 0x06


def http_json(url: str, payload: dict, timeout: int = 30) -> dict:
    req = urllib.request.Request(url, method="POST",
                                 data=json.dumps(payload).encode(),
                                 headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read())


def wav_to_f32_24k(data: bytes) -> "np.ndarray":
    import numpy as np
    w = wave.open(io.BytesIO(data), "rb")
    rate, n, ch = w.getframerate(), w.getnframes(), w.getnchannels()
    raw = w.readframes(n)
    w.close()
    import numpy as np
    pcm = np.frombuffer(raw, dtype=np.int16).astype("float32") / 32768.0
    if ch > 1:
        pcm = pcm.reshape(-1, ch).mean(axis=1)
    if rate != 24000:
        # naive decim/interp by ratio
        import math
        g = math.gcd(rate, 24000)
        idx = np.round(np.linspace(0, len(pcm) - 1, int(len(pcm) * 24000 / rate))).astype(int)
        pcm = pcm[idx]
    return pcm


class Shim:
    def __init__(self, reference_path: str, system_prompt: str, guidance_scale: float):
        self.reference_path = reference_path
        self.system_prompt = system_prompt
        self.guidance_scale = guidance_scale
        self.reference_id: str | None = None

    def ensure_reference(self) -> str:
        if self.reference_id:
            return self.reference_id
        data = open(self.reference_path, "rb").read()
        req = urllib.request.Request(
            f"http://{UP_HOST}:{UP_PORT}/api/reference_audio", method="POST",
            data=data, headers={"Content-Type": "application/octet-stream"})
        with urllib.request.urlopen(req, timeout=60) as r:
            body = json.loads(r.read())
        self.reference_id = body["id"]
        log.info("reference uploaded: id=%s seconds=%s", self.reference_id, body.get("seconds"))
        return self.reference_id

    def new_upstream_session(self) -> str:
        ref = self.ensure_reference()
        body = http_json(f"http://{UP_HOST}:{UP_PORT}/api/session", {
            "system_prompt": self.system_prompt,
            "reference_audio_id": ref,
            "guidance_scale": self.guidance_scale,
        })
        log.info("upstream session: %s", body.get("id"))
        return body["id"]


async def relay_client_to_up(ws_down, ws_up: websockets.WebSocketClientProtocol,
                             writer, up_sample_rate, started: asyncio.Event, ref: Shim):
    """Contract-CA client frames -> upstream ogg-opus frames. 16k in is
    resampled to 24k (the CA 16k-native posture: the shim owns the
    resample, upstream always answers 24k)."""
    import numpy as np

    async for raw in ws_down:
        if isinstance(raw, str):
            try:
                msg = json.loads(raw)
            except ValueError:
                continue
            t = msg.get("type")
            if t == "start":
                started.set()
            elif t == "hang_up":
                try:
                    await ws_up.send(encode(KIND_TEXT_BYPASS := 2, b"") if False else encode(2, b""))
                except Exception:
                    pass
                return
            continue
        if not raw:
            continue
        # CA frame: raw s16le. Detect rate by expected chunk: 16k->640B(20ms) or 24k->960B? meept sends
        # L16@16k 640B chunks; the adapter relays as-is (Contract CA allows any length).
        pcm = np.frombuffer(raw, dtype=np.int16).astype("float32") / 32768.0
        # rate detect: start message carries sample_rate; pass through the writer configured for it
        pages = writer.append_pcm(pcm)
        if pages:
            try:
                await ws_up.send(encode(1, pages))
            except Exception as e:
                log.info("upstream closed during feed: %r", e)
                return


def encode(kind: int, payload: bytes = b"") -> bytes:
    return bytes([kind]) + payload


async def relay_up_to_client(ws_up, ws_down, writer_down, text_side_channel: asyncio.Queue):
    """Upstream ogg-opus reply frames -> s16le 24k CA frames + text events."""
    import numpy as np
    reader = sphn.OpusStreamReader(24000)
    try:
        while True:
            msg = await ws_up.recv()
            if not isinstance(msg, bytes) or not msg:
                continue
            k = msg[0]
            if k == KIND_AUDIO:
                pcm = reader.append_bytes(msg[1:])
                if pcm is not None and pcm.size:
                    s16 = (np.clip(pcm, -1, 1) * 32767).astype("<i2").tobytes()
                    await ws_down.send_bytes(s16)
            elif k == KIND_TEXT:
                await ws_down.send_str(json.dumps({"type": "text", "text": msg[1:].decode(errors="replace")}))
            # KIND_PING / handshake: ignore
    except websockets.ConnectionClosed:
        pass
    except Exception as e:
        log.info("upstream relay ended: %r", e)


async def handle_dialogue(request: web.Request) -> web.WebSocketResponse:
    ws_down = web.WebSocketResponse()
    await ws_down.prepare(request)
    ref: Shim = request.app["shim"]

    session_id = ref.new_upstream_session()
    uri = f"ws://{UP_HOST}:{UP_PORT}/api/chat?session_id={session_id}"
    log.info("dialing upstream: %s", uri)
    try:
        ws_up = await websockets.connect(uri, max_size=None)
    except Exception as e:
        log.error("upstream dial failed: %r", e)
        await ws_down.close()
        return ws_down

    started = asyncio.Event()
    # upstream writer for client PCM (rate decided by the start message)
    import sphn as _s
    state = {"writer": None}

    async def client_reader():
        import numpy as np
        writer = None
        async for msg in ws_down:
            # aiohttp yields WSMessage objects (not raw str/bytes)
            if msg.type == web.WSMsgType.TEXT:
                try:
                    parsed = json.loads(msg.data)
                except ValueError:
                    continue
                if parsed.get("type") == "start":
                    rate = int(parsed.get("sample_rate") or 24000)
                    writer = _s.OpusStreamWriter(rate)
                    state["writer"] = writer
                    started.set()
                    # Contract CA: the server answers start with {"type":"started"}
                    # before any audio (speech.cpp shape — meept's adapter waits for it).
                    await ws_down.send_str(json.dumps({
                        "type": "started", "sample_rate": 24000, "frame_samples": 3200}))
                elif parsed.get("type") == "hang_up":
                    return
            elif msg.type == web.WSMsgType.BINARY:
                if writer is None or not msg.data:
                    continue
                pcm = np.frombuffer(msg.data, dtype=np.int16).astype("float32") / 32768.0
                pages = writer.append_pcm(pcm)
                if pages:
                    await ws_up.send(encode(1, pages))
            elif msg.type in (web.WSMsgType.CLOSE, web.WSMsgType.ERROR):
                return

    up_task = asyncio.create_task(relay_up_to_client(ws_up, ws_down, None, asyncio.Queue()))
    cr_task = asyncio.create_task(client_reader())
    done, pending = await asyncio.wait({cr_task, up_task}, return_when=asyncio.FIRST_COMPLETED)
    for t in pending:
        t.cancel()
    try:
        await ws_up.close()
    except Exception:
        pass
    return ws_down


async def handle_reference(request: web.Request) -> web.Response:
    data = await request.read()
    ref: Shim = request.app["shim"]
    # stash to disk then upload upstream
    path = f"/tmp/haru_shim_ref_{abs(hash(data[:2048])) % 10**10}.wav"
    open(path, "wb").write(data)
    old = ref.reference_path
    ref.reference_path = path
    ref.reference_id = None
    try:
        ref.ensure_reference()
    except Exception as e:
        ref.reference_path = old
        return web.json_response({"error": str(e)}, status=502)
    return web.json_response({"id": ref.reference_id})


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=8100)
    ap.add_argument("--reference", required=True, help="clone reference wav (owner voice)")
    ap.add_argument("--system-prompt", default="You are Haru, a warm conversational companion. Listen carefully and answer the user's questions directly and completely.")
    ap.add_argument("--guidance-scale", type=float, default=1.0)
    args = ap.parse_args()

    shim = Shim(args.reference, args.system_prompt, args.guidance_scale)

    app = web.Application()
    app["shim"] = shim
    app.router.add_get(r"/{path:.*}", handle_dialogue)  # CA dial: any path (meept dials addr verbatim)
    app.router.add_post("/reference", handle_reference)
    log.info("Contract-CA shim listening on 127.0.0.1:%d (upstream %s:%d)", args.port, UP_HOST, UP_PORT)
    web.run_app(app, host="127.0.0.1", port=args.port, print=None)


if __name__ == "__main__":
    main()
