"""tts_client.py — CD-shaped qwen3-TTS streaming client (pre-authored for leaf 02).

Contract CD (master.md, byte-verified live by lane B — PREP-FINDINGS.md):

    POST http://<socrates>:8001/v1/audio/speech/pcm-stream
    body: {"text": str, "voice": "vc_ce7d47c6", "chunk_size": 4}
          # NO stream / response_format fields — the live server is exact-shape
    resp: length-prefixed frames [4-byte BE uint32 len][s16le PCM]
          zero-length frame = EOF
    output: 24 kHz mono s16le

Streaming matters for Q-C: first audio must NOT be gated on the whole
utterance. ``TtsStream.chunks()`` yields PCM payloads as they arrive; the
caller reads ``first_chunk_ms`` after the first yield to populate CC
``content_first``. Barge-in abort = close the stream (context manager) —
the underlying socket is shut down immediately, no drain.

Usage:

    tts = TtsClient("http://socrates:8001")
    with tts.stream("Hello there.") as s:
        for pcm24k in s.chunks():          # bytes, s16le mono @ 24 kHz
            play(pcm24k)
    print(s.first_chunk_ms, s.total_bytes)

Offline selftest (no network — parses a synthetic length-prefixed stream):

    python3 tts_client.py --selftest
"""

from __future__ import annotations

import argparse
import json
import struct
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Iterator

TTS_RATE = 24000  # CD: output is always 24 kHz
DEFAULT_VOICE = "vc_ce7d47c6"
DEFAULT_CHUNK_SIZE = 4
DEFAULT_TIMEOUT_S = 30.0
LEN_PREFIX_BYTES = 4


class TtsError(RuntimeError):
    """Synthesis request failed (transport or malformed frame stream)."""


class TtsStream:
    """One pcm-stream request. Iterate ``chunks()`` for s16le 24k PCM.

    Frames are parsed incrementally: this class never buffers the whole
    utterance before yielding (CD streaming requirement). ``close()`` (or
    leaving the context manager) aborts mid-stream — this is the barge-in
    path: the caller drops the generator, the socket closes, the server
    sees the zero-read.
    """

    def __init__(
        self,
        base_url: str,
        text: str,
        voice: str = DEFAULT_VOICE,
        chunk_size: int = DEFAULT_CHUNK_SIZE,
        timeout_s: float = DEFAULT_TIMEOUT_S,
    ):
        self.base_url = base_url.rstrip("/")
        self.text = text
        self.voice = voice
        self.chunk_size = chunk_size
        self.timeout_s = timeout_s
        self.first_chunk_ms: float | None = None
        self.total_bytes = 0
        self.frames = 0
        self.closed = False
        self._resp = None
        self._t_request = 0.0

    # -- context management ---------------------------------------------------

    def __enter__(self) -> TtsStream:
        self.open()
        return self

    def __exit__(self, *exc) -> None:
        self.close()

    def open(self) -> None:
        if self._resp is not None:
            return
        url = f"{self.base_url}/v1/audio/speech/pcm-stream"
        body = json.dumps(
            {"text": self.text, "voice": self.voice, "chunk_size": self.chunk_size}
        ).encode("utf-8")
        req = urllib.request.Request(
            url,
            data=body,
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        self._t_request = time.monotonic()
        try:
            self._resp = urllib.request.urlopen(req, timeout=self.timeout_s)
        except (urllib.error.URLError, TimeoutError, OSError) as e:
            raise TtsError(f"TTS request failed ({url}): {e}") from e

    def close(self) -> None:
        """Abort the stream (barge-in path). Safe to call twice."""
        self.closed = True
        if self._resp is not None:
            try:
                self._resp.close()
            except OSError:
                pass
            self._resp = None

    # -- frame reading ---------------------------------------------------------

    def chunks(self) -> Iterator[bytes]:
        """Yield raw PCM payload bytes per length-prefixed frame (24k s16le).

        Zero-length frame = EOF per CD. Raises TtsError on truncated or
        absurd framing. Sets ``first_chunk_ms`` on the first payload.
        """
        self.open()
        assert self._resp is not None
        try:
            while not self.closed:
                hdr = self._resp.read(LEN_PREFIX_BYTES)
                if len(hdr) < LEN_PREFIX_BYTES:
                    if not hdr:
                        return  # clean EOF without a zero-length frame
                    raise TtsError("truncated length prefix from TTS stream")
                (n,) = struct.unpack(">I", hdr)
                if n == 0:
                    return  # CD: zero-length frame = EOF
                if n > 64 * 1024 * 1024:
                    raise TtsError(f"absurd TTS frame length {n}")
                payload = bytearray()
                while len(payload) < n:
                    piece = self._resp.read(n - len(payload))
                    if not piece:
                        raise TtsError("truncated PCM frame from TTS stream")
                    payload.extend(piece)
                if self.first_chunk_ms is None:
                    self.first_chunk_ms = (time.monotonic() - self._t_request) * 1000.0
                self.frames += 1
                self.total_bytes += n
                yield bytes(payload)
        finally:
            self.close()


class TtsClient:
    """Thin factory for CD pcm-stream requests."""

    def __init__(
        self,
        base_url: str,
        voice: str = DEFAULT_VOICE,
        chunk_size: int = DEFAULT_CHUNK_SIZE,
        timeout_s: float = DEFAULT_TIMEOUT_S,
    ):
        self.base_url = base_url.rstrip("/")
        self.voice = voice
        self.chunk_size = chunk_size
        self.timeout_s = timeout_s

    def stream(self, text: str) -> TtsStream:
        return TtsStream(
            self.base_url,
            text,
            voice=self.voice,
            chunk_size=self.chunk_size,
            timeout_s=self.timeout_s,
        )

    def synth_to_wav(self, text: str, path: str) -> dict:
        """Blocking convenience: synthesize the full utterance to a 24k mono
        s16 WAV. Returns stats (frames, bytes, seconds, first_chunk_ms)."""
        import wave

        pieces: list[bytes] = []
        with self.stream(text) as s:
            for pcm in s.chunks():
                pieces.append(pcm)
            stats = {
                "frames": s.frames,
                "bytes": s.total_bytes,
                "first_chunk_ms": s.first_chunk_ms,
            }
        raw = b"".join(pieces)
        samples = len(raw) // 2
        with wave.open(path, "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(TTS_RATE)
            w.writeframes(raw)
        stats["samples"] = samples
        stats["seconds"] = samples / TTS_RATE
        stats["path"] = path
        return stats


# ---------------------------------------------------------------------------
# --selftest: synthetic length-prefixed stream through the exact parser used
# by chunks(), minus the socket. No network, no endpoint.
# ---------------------------------------------------------------------------


def _encode_frames(payloads: list[bytes]) -> bytes:
    out = bytearray()
    for p in payloads:
        out += struct.pack(">I", len(p)) + p
    out += struct.pack(">I", 0)  # CD EOF marker
    return bytes(out)


class _FakeResponse:
    """Minimal read(n) stand-in for urllib's HTTPResponse."""

    def __init__(self, data: bytes, piece: int = 3):
        self._buf = memoryview(data)
        self._pos = 0
        self._piece = piece

    def read(self, n: int) -> bytes:
        if self._pos >= len(self._buf):
            return b""
        end = min(len(self._buf), self._pos + max(1, min(n, self._piece)))
        out = bytes(self._buf[self._pos : end])
        self._pos = end
        return out

    def close(self) -> None:
        self._pos = len(self._buf)


def _selftest() -> int:
    payloads = [(bytes([(i * 7 + j) % 256 for j in range(300)])) for i in range(5)]
    wire = _encode_frames(payloads)
    s = TtsStream("http://invalid.invalid:1", "unused")
    s._resp = _FakeResponse(wire, piece=7)  # odd piece size: exercise partial reads
    got: list[bytes] = []
    for pcm in s.chunks():
        got.append(pcm)
    ok = True
    if got != payloads:
        print(f"FAIL: payload mismatch ({len(got)} chunks vs {len(payloads)})")
        ok = False
    if s.frames != len(payloads) or s.total_bytes != sum(map(len, payloads)):
        print("FAIL: frame/byte accounting wrong")
        ok = False
    if s.first_chunk_ms is None or s.first_chunk_ms < 0:
        print("FAIL: first_chunk_ms not stamped")
        ok = False

    # abort path: close mid-stream must stop iteration without EOF marker
    s2 = TtsStream("http://invalid.invalid:1", "unused")
    s2._resp = _FakeResponse(wire, piece=4)
    it = s2.chunks()
    first = next(it)
    s2.close()
    rest = list(it)
    if first != payloads[0] or rest:
        print(f"FAIL: abort path yielded {len(rest)} extra chunks")
        ok = False

    # truncated-frame error path
    s3 = TtsStream("http://invalid.invalid:1", "unused")
    s3._resp = _FakeResponse(struct.pack(">I", 9999) + b"xy", piece=2)
    try:
        list(s3.chunks())
        print("FAIL: truncated stream did not raise TtsError")
        ok = False
    except TtsError:
        pass

    # EOF without zero-length frame must terminate cleanly
    s4 = TtsStream("http://invalid.invalid:1", "unused")
    s4._resp = _FakeResponse(_encode_frames([b"\x01\x02"])[:-4], piece=5)
    if list(s4.chunks()) != [b"\x01\x02"]:
        print("FAIL: clean-EOF-without-marker path broke")
        ok = False

    print("tts_client selftest:", "PASS" if ok else "FAIL")
    return 0 if ok else 1


def main() -> int:
    ap = argparse.ArgumentParser(description="CD qwen3-TTS pcm-stream client")
    ap.add_argument("--base-url", default="http://socrates:8001")
    ap.add_argument("--voice", default=DEFAULT_VOICE)
    ap.add_argument("--chunk-size", type=int, default=DEFAULT_CHUNK_SIZE)
    ap.add_argument("--synth", default=None, help="synthesize TEXT to --out wav and exit")
    ap.add_argument("--out", default="tts_sample.wav")
    ap.add_argument(
        "--selftest",
        action="store_true",
        help="offline parser check (synthetic frames; no network)",
    )
    args = ap.parse_args()
    if args.selftest:
        return _selftest()
    if args.synth is not None:
        client = TtsClient(args.base_url, voice=args.voice, chunk_size=args.chunk_size)
        stats = client.synth_to_wav(args.synth, args.out)
        for k, v in stats.items():
            print(f"{k}: {v}")
        return 0
    ap.print_help()
    return 2


if __name__ == "__main__":
    sys.exit(main())
