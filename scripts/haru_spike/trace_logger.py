"""trace_logger.py — CC turn-trace JSON-lines writer (pre-authored for leaf 01).

Implements Contract CC from docs/plans/20261128-haru-duplex-spike/master.md:
one append function per event kind, timestamps = wall-clock ms since session
start (monotonic clock — immune to NTP steps), files named
``sessions/<utc-stamp>-<leaf>-<n>.jsonl``.

Schema CC (exact key names, in this order per line):

    {"t":<ms>,"kind":"haru_text","text":"..."}
    {"t":<ms>,"kind":"user_partial","text":"...","stt":"rumble"}
    {"t":<ms>,"kind":"duck","frames":N,"reason":"..."}
    {"t":<ms>,"kind":"inject","src":"qwen3-tts","into":"user_stream|speaker_mix","chars":N}
    {"t":<ms>,"kind":"brain_start","q":"..."}
    {"t":<ms>,"kind":"brain_done","a_chars":N,"ms":N}
    {"t":<ms>,"kind":"content_first","ms_since_brain_start":N}

Leaf 01's Tasks table (T4) permits ONE additive key: ``frame`` on
``haru_text`` lines (the frame index the text arrived on — CA says text
describes the NEXT frame's audio). ``haru_audio_frame`` is likewise additive
for audio frames; ``session_start`` is a leaf-01-defined kind carrying
device/rate config (additive, documented). Everything else is byte-exact CC.

Usage:

    tr = TraceLogger.open("sessions", leaf="01")
    tr.haru_text("hello there", frame=42)
    tr.user_partial("i was wondering", stt="rumble")
    tr.close()

Selftest (touches no WS / mic / audio device — safe to run anywhere):

    python3 trace_logger.py --selftest
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import time
from datetime import UTC, datetime

# ---------------------------------------------------------------------------
# Constants pinned by Contract CC / Contract CA (master.md)
# ---------------------------------------------------------------------------

MODEL_RATE = 24000  # Haru wire audio rate (CB)
FRAME_SAMPLES = 3200  # 3200 samples @ 24 kHz = 133 ms frame loop (CA)
FRAME_MS = 133  # nominal frame cadence for the 7.5 Hz loop

KIND_HARU_TEXT = "haru_text"
KIND_USER_PARTIAL = "user_partial"
KIND_DUCK = "duck"
KIND_INJECT = "inject"
KIND_BRAIN_START = "brain_start"
KIND_BRAIN_DONE = "brain_done"
KIND_CONTENT_FIRST = "content_first"

# Kinds defined verbatim by CC. (session_start is an additive leaf-01 kind.)
CC_KINDS = frozenset(
    {
        KIND_HARU_TEXT,
        KIND_USER_PARTIAL,
        KIND_DUCK,
        KIND_INJECT,
        KIND_BRAIN_START,
        KIND_BRAIN_DONE,
        KIND_CONTENT_FIRST,
    }
)

INJECT_SOURCES = frozenset({"qwen3-tts"})
INJECT_TARGETS = frozenset({"user_stream", "speaker_mix"})
# "rumble-synth-fixture" = the leaf-01 downgrade per orchestrator ruling
# (2026-11-28): live Rumble WS route unverified on the deployment and the
# host is ruled out of probe scope, so user_partial events are synthesized
# from the WAV fixture timing and flagged with this marker.
STT_BACKENDS = frozenset({"rumble", "whisper-final", "rumble-synth-fixture"})


def utc_stamp() -> str:
    """UTC timestamp for trace-file names: 20261128T224900Z style."""
    return datetime.now(UTC).strftime("%Y%m%dT%H%M%SZ")


def _mono_ms() -> float:
    return time.monotonic() * 1000.0


class TraceLogger:
    """Append-only JSONL writer for CC turn traces.

    One process owns one file. ``t`` values are ms since ``TraceLogger``
    construction, from ``time.monotonic()`` so they never jump backward.
    """

    def __init__(self, path: str, fsync: bool = True):
        self.path = path
        self.fsync = fsync
        self._t0 = _mono_ms()
        self._n = 0
        d = os.path.dirname(path)
        if d:
            os.makedirs(d, exist_ok=True)
        # line-buffered; every write() is one full line
        self._f = open(path, "a", buffering=1, encoding="utf-8")
        self.closed = False

    @classmethod
    def open(cls, sessions_dir: str, leaf: str, n: int = 1, fsync: bool = True) -> TraceLogger:
        """Open sessions/<utc-stamp>-<leaf>-<n>.jsonl (n bumps on re-run)."""
        return cls(os.path.join(sessions_dir, f"{utc_stamp()}-{leaf}-{n}.jsonl"), fsync=fsync)

    def now_ms(self) -> int:
        """Current trace-clock value in whole ms (what the next line gets)."""
        return int(round(_mono_ms() - self._t0))

    # -- core ---------------------------------------------------------------

    def append(self, record: dict) -> int:
        """Write one JSON line; returns its trace timestamp t (int ms).

        ``t`` is stamped HERE, at enqueue time, so ordering matches reality
        even if the caller logs slightly late. JSON serialization preserves
        dict insertion order, so callers must build records with ``t``-then-
        ``kind`` first — the kind helpers below guarantee that.

        NOTE (leaf-02): this logger is SHARED between the leaf-01 observer
        bridge and the leaf-02 duck/inject bridge. After moving files, a
        stale ``__pycache__/trace_logger.cpython-*.pyc`` from the prep dir
        made this module resolve to a stale copy that auto-created ``t``
        (restarting the clock at 0) mid-session — traces then showed t going
        backwards and multiple t=0 ``session_start`` lines. If a session's
        trace starts with more than one t=0 line or t is non-monotonic,
        delete __pycache__ and re-run; the .py source here is authoritative.
        """
        if self.closed:
            raise RuntimeError(f"trace closed: {self.path}")
        rec = dict(record)
        t = self.now_ms()
        ordered = {"t": t}
        ordered.update(rec)
        line = json.dumps(ordered, ensure_ascii=False, separators=(",", ":"))
        self._f.write(line + "\n")
        if self.fsync:
            self._f.flush()
            os.fsync(self._f.fileno())
        self._n += 1
        return t

    @property
    def lines(self) -> int:
        return self._n

    def close(self) -> None:
        if not self.closed:
            self._f.flush()
            os.fsync(self._f.fileno())
            self._f.close()
            self.closed = True

    def __enter__(self) -> TraceLogger:
        return self

    def __exit__(self, *exc) -> None:
        self.close()

    # -- one method per CC kind ----------------------------------------------

    def haru_text(self, text: str, frame: int | None = None) -> int:
        """CC haru_text. ``frame`` = frame index the text arrived on
        (leaf-01 T4 additive key; CA lookahead: text describes the NEXT
        frame's audio, so align against audio at frame+1)."""
        rec: dict = {"kind": KIND_HARU_TEXT, "text": text}
        if frame is not None:
            rec["frame"] = frame
        return self.append(rec)

    def user_partial(self, text: str, stt: str = "rumble") -> int:
        """CC user_partial. ``stt`` must be "rumble" or the recorded
        downgrade "whisper-final" (01 leaf: fallback must be flagged)."""
        if stt not in STT_BACKENDS:
            raise ValueError(f"unknown stt backend: {stt!r}")
        return self.append({"kind": KIND_USER_PARTIAL, "text": text, "stt": stt})

    def duck(self, frames: int, reason: str) -> int:
        return self.append({"kind": KIND_DUCK, "frames": int(frames), "reason": reason})

    def inject(self, src: str, into: str, chars: int) -> int:
        if src not in INJECT_SOURCES:
            raise ValueError(f"unknown inject src: {src!r}")
        if into not in INJECT_TARGETS:
            raise ValueError(f"unknown inject target: {into!r}")
        return self.append({"kind": KIND_INJECT, "src": src, "into": into, "chars": int(chars)})

    def brain_start(self, q: str) -> int:
        """Returns t so the caller can compute ms_since_brain_start later."""
        return self.append({"kind": KIND_BRAIN_START, "q": q})

    def brain_done(self, a_chars: int, ms: int) -> int:
        """``ms`` = brain round-trip duration (brain_done.t - brain_start.t)."""
        return self.append({"kind": KIND_BRAIN_DONE, "a_chars": int(a_chars), "ms": int(ms)})

    def content_first(self, ms_since_brain_start: int) -> int:
        return self.append(
            {"kind": KIND_CONTENT_FIRST, "ms_since_brain_start": int(ms_since_brain_start)}
        )

    # -- additive (documented) kinds ------------------------------------------

    def session_start(self, config: dict) -> int:
        """Additive kind "session_start" (leaf-01 Interface Contract lists it):
        one first line with device/rate configuration for the session."""
        return self.append({"kind": "session_start", **config})

    def haru_audio_frame(self, frame_idx: int, bytes_: int, gap_ms: float) -> int:
        """Additive kind "haru_audio_frame": one line per received model-audio
        binary frame. Kept deliberately coarse (no audio data, just index /
        size / inter-arrival gap) so skew analysis (01 T6) can align
        user_partial words against sample positions without a huge trace."""
        return self.append(
            {
                "kind": "haru_audio_frame",
                "frame": int(frame_idx),
                "bytes": int(bytes_),
                "gap_ms": round(gap_ms, 1),
            }
        )


# ---------------------------------------------------------------------------
# Validation helper (shared by --selftest and the leaf-01 implementer)
# ---------------------------------------------------------------------------


def validate_trace_file(path: str) -> list[dict]:
    """Parse a JSONL trace and enforce the invariants the 01 reviewer checks:
    every line has int ``t`` and a known ``kind``; timestamps are monotonic
    non-decreasing; CC lines carry exactly the CC key sets (plus the two
    documented additive exceptions). Returns the parsed records."""
    records: list[dict] = []
    prev_t = -1
    with open(path, encoding="utf-8") as f:
        for lineno, line in enumerate(f, 1):
            line = line.strip()
            if not line:
                continue
            rec = json.loads(line)
            if not isinstance(rec.get("t"), int):
                raise ValueError(f"{path}:{lineno}: t missing/not int")
            if rec["t"] < prev_t:
                raise ValueError(f"{path}:{lineno}: t went backwards ({prev_t} -> {rec['t']})")
            prev_t = rec["t"]
            kind = rec.get("kind")
            if kind in CC_KINDS:
                _check_cc_keys(path, lineno, kind, rec)
            elif kind not in ADDITIVE_KINDS:
                raise ValueError(f"{path}:{lineno}: unknown kind {kind!r}")
            records.append(rec)
    return records


# Exact key sets per CC (t + payload keys). haru_text additionally allows the
# T4 ``frame`` key; that exception is checked inside _check_cc_keys.
_CC_KEY_SETS: dict[str, frozenset[str]] = {
    KIND_HARU_TEXT: frozenset({"t", "kind", "text"}),
    KIND_USER_PARTIAL: frozenset({"t", "kind", "text", "stt"}),
    KIND_DUCK: frozenset({"t", "kind", "frames", "reason"}),
    KIND_INJECT: frozenset({"t", "kind", "src", "into", "chars"}),
    KIND_BRAIN_START: frozenset({"t", "kind", "q"}),
    KIND_BRAIN_DONE: frozenset({"t", "kind", "a_chars", "ms"}),
    KIND_CONTENT_FIRST: frozenset({"t", "kind", "ms_since_brain_start"}),
}

ADDITIVE_KINDS = frozenset({"session_start", "haru_audio_frame"})


def _check_cc_keys(path: str, lineno: int, kind: str, rec: dict) -> None:
    allowed = set(_CC_KEY_SETS[kind])
    # T4 (leaf 01): haru_text may carry the additive "frame" key.
    if kind == KIND_HARU_TEXT:
        allowed.add("frame")
    extra = set(rec) - allowed
    if extra:
        raise ValueError(f"{path}:{lineno}: {kind} has unexpected keys {sorted(extra)}")
    missing = allowed - set(rec)
    if missing:
        raise ValueError(f"{path}:{lineno}: {kind} missing keys {sorted(missing)}")
    if kind == KIND_INJECT and rec["into"] not in INJECT_TARGETS:
        raise ValueError(f"{path}:{lineno}: inject into={rec['into']!r} not in CC")
    if kind == KIND_USER_PARTIAL and rec["stt"] not in STT_BACKENDS:
        raise ValueError(f"{path}:{lineno}: user_partial stt={rec['stt']!r} unknown")


# ---------------------------------------------------------------------------
# --selftest: synthetic trace with all 7 CC kinds + round-trip validation.
# Runs offline; touches no WebSocket, no mic, no audio device.
# ---------------------------------------------------------------------------


def _selftest() -> int:
    import tempfile

    tmpdir = tempfile.mkdtemp(prefix="trace_selftest_")
    path = os.path.join(tmpdir, "00000000T000000Z-selftest-1.jsonl")
    failures = 0

    with TraceLogger(path, fsync=True) as tr:
        tr.session_start({"device": "selftest", "rate": MODEL_RATE, "frame_samples": FRAME_SAMPLES})
        tr.haru_text("hi! how are you doing today?", frame=7)
        time.sleep(0.002)
        tr.user_partial("i'm doing great", stt="rumble")
        time.sleep(0.002)
        tr.duck(frames=12, reason="user barge-in")
        time.sleep(0.002)
        t_q = tr.brain_start("what's the weather?")
        time.sleep(0.005)
        tr.brain_done(a_chars=64, ms=tr.now_ms() - t_q)
        tr.inject(src="qwen3-tts", into="user_stream", chars=64)
        time.sleep(0.002)
        tr.content_first(ms_since_brain_start=tr.now_ms() - t_q)
        tr.haru_audio_frame(3, FRAME_SAMPLES * 2, gap_ms=FRAME_MS)
        n_lines = tr.lines

    print(f"selftest file: {path}")
    print(f"wrote {n_lines} lines (7 CC kinds + session_start + audio_frame)")

    try:
        recs = validate_trace_file(path)
    except ValueError as e:
        print(f"FAIL validate: {e}")
        return 1

    kinds = [r["kind"] for r in recs]
    for k in CC_KINDS:
        if k not in kinds:
            print(f"FAIL: CC kind missing from selftest trace: {k}")
            failures += 1

    # round-trip: re-serialize each record and byte-compare with the file
    with open(path, encoding="utf-8") as f:
        raw_lines = [ln.strip() for ln in f if ln.strip()]
    if len(raw_lines) != len(recs):
        print("FAIL: line/record count mismatch")
        failures += 1
    for i, (raw, rec) in enumerate(zip(raw_lines, recs)):
        again = json.dumps(rec, ensure_ascii=False, separators=(",", ":"))
        if again != raw:
            print(f"FAIL round-trip line {i + 1}:\n  file: {raw}\n  re-enc: {again}")
            failures += 1

    # monotonicity, explicitly
    ts = [r["t"] for r in recs]
    if any(b < a for a, b in zip(ts, ts[1:])):
        print("FAIL: timestamps not monotonic")
        failures += 1

    if failures:
        print(f"selftest: {failures} failure(s)")
        return 1
    print("round-trip parse: byte-exact OK")
    print("monotonic timestamps: OK")
    print("selftest: PASS")
    return 0


def main() -> int:
    ap = argparse.ArgumentParser(description="CC turn-trace logger selftest")
    ap.add_argument(
        "--selftest",
        action="store_true",
        help="write a synthetic trace with all 7 CC kinds and "
        "validate round-trip parsing (offline; no WS/mic)",
    )
    args = ap.parse_args()
    if args.selftest:
        return _selftest()
    ap.print_help()
    return 2


if __name__ == "__main__":
    sys.exit(main())
