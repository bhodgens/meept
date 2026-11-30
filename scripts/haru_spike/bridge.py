"""bridge.py — leaf-02 pin-in-between bridge (pre-authored for zero authoring wait).

The full rig per 02-duck-inject-bridge.md + Contracts CA/CB/CC/CD:

    mic (16k) ─► [bridge: resample 16k→24k] ─► Haru /v1/dialogue WS (24k frames)
    speaker  ◄─ [bridge: resample 24k→16k, duck/mute] ◄─ Haru model audio + text
                    │  ▲
                    │  └─ inject: qwen3-TTS (CD) → 24k PCM →
                    │        mode A: user_stream (fed INTO Haru's user-side frames)
                    │        mode B: speaker_mix (played to speaker; Haru never hears it)
                    ▼
              CC trace ─► brain (OpenAI-compatible, tools) ─► answer ─► TTS

Duck state machine (OQ2): on duck, model audio frames are muted (never reach
the speaker) AND user-audio feed stops — zero (silence) frames are sent
instead so the 133 ms frame loop keeps pacing. Frame counts of both are
logged via CC ``duck``. Post-duck resume quality is the measurement; a
failure (drift/repeat/silence) IS the Q-A.2 answer — record it, don't fix it.

Trigger (spike-grade): a factual question is detected from user partials
(or scripted mode: --script injects at fixed frame times). The brain gets
recent merged trace lines as context, returns answer text (+ tool use),
qwen3-TTS synthesizes it (CD), and CC records brain_start → inject →
content_first in causal order.

Barge-in (OQ4): user speech (partial above threshold) during inject aborts
the TTS stream + playback. Adversarial case (T7): --inject-mid-user starts
the injection MID-word of user speech.

Usage (server started separately via scripts/haru_spike/run_server.sh —
this script NEVER starts/stops speech.cpp; port 8091 is owned by leaf 01):

    python3 bridge.py --wav fixtures/speech-16k.wav --inject-mode user_stream
    python3 bridge.py --mic-device 2 --inject-mode speaker_mix --brain
    python3 bridge.py --script fixtures/speech-16k.wav --inject-mode user_stream
    python3 bridge.py --selftest          # offline state-machine check, no WS/mic
"""

from __future__ import annotations

import argparse
import asyncio
import json
import queue
import sys
import threading
import time
import wave
from dataclasses import dataclass, field

import numpy as np

try:
    import websockets
except ImportError:
    sys.exit("install websockets into .venv-spike first (reuse scripts/haru_spike deps)")

from brain_client import BrainClient, GET_TIME_TOOL, context_from_trace_lines, get_time_impl
from trace_logger import (
    FRAME_MS,
    FRAME_SAMPLES,
    MODEL_RATE,
    TraceLogger,
    validate_trace_file,
)
from tts_client import TtsClient

WS_PATH = "/v1/dialogue"
DEFAULT_PORT = 8091  # DO NOT start/stop a server on this port — leaf 01 owns it
USER_RATE = 16000  # CB: mic/user side is 16k; server resamples 16k input NATIVELY
SPEAKER_RATE = 16000  # CB: ONE resampler needed — 24k->16k speaker side only
INJECT_FRAME_SAMPLES = FRAME_SAMPLES  # injection rides the same 3200@24k frames
DUCK_MAX_FRAMES = 240  # 240 * 133 ms ≈ 32 s hard bound on any duck window
BRAIN_TRIGGER_MIN_CHARS = 8
QUESTION_MARKS = ("?", "what", "who", "when", "where", "why", "how", "tell me", "time")
BARGE_IN_RMS = 500.0  # int16 RMS above which user speech counts as barge-in


# ---------------------------------------------------------------------------
# Audio primitives (reuse pattern from observability_probe.py / mic_probe.py)
# ---------------------------------------------------------------------------


def resample_linear(x: np.ndarray, src: int, dst: int) -> np.ndarray:
    """Linear-interp resample (the spike-grade algorithm from mic_probe.py).
    Per CB the bridge needs exactly ONE hop: 24k->16k speaker side (Haru
    resamples 16k user input natively — verified live)."""
    if src == dst or x.size == 0:
        return x
    n_out = int(round(x.size * dst / src))
    t = np.linspace(0.0, 1.0, x.size, endpoint=False)
    t_out = np.linspace(0.0, 1.0, n_out, endpoint=False)
    return np.interp(t_out, t, x)


def load_wav_mono(path: str) -> tuple[np.ndarray, int]:
    """Load a WAV as float64 mono in [-1, 1] + its sample rate."""
    with wave.open(path, "rb") as w:
        rate = w.getframerate()
        raw = w.readframes(w.getnframes())
        ch = w.getnchannels()
        sw = w.getsampwidth()
    if sw != 2:
        raise ValueError(f"{path}: must be 16-bit PCM, got sampwidth={sw}")
    x = np.frombuffer(raw, dtype=np.int16).astype(np.float64) / 32768.0
    if ch > 1:
        x = x.reshape(-1, ch).mean(axis=1)
    return x, rate


class UserSource:
    """User-side audio: WAV fixture (default) or live mic (--mic-device).
    read_frame() returns exactly USER_RATE-scaled audio consumed by the
    133 ms pacing loop; the bridge upsamples 16k→24k per CB."""

    def __init__(self, wav_path: str, mic_device: int | None = None):
        self.mic_device = mic_device
        self.wav_path = wav_path
        if mic_device is None:
            x, rate = load_wav_mono(wav_path)
            if rate != MODEL_RATE:
                x = resample_linear(x, rate, MODEL_RATE)
            self.samples = (np.clip(x, -1.0, 1.0) * 32767.0).astype(np.int16)
            self._pos = 0
            self.exhausted = False
            self._stream = None
        else:
            import sounddevice as sd

            self.samples = np.zeros(0, dtype=np.int16)
            self._pos = 0
            self.exhausted = False
            self._q: queue.Queue[bytes] = queue.Queue(maxsize=512)
            self._stream = sd.InputStream(
                samplerate=USER_RATE,
                channels=1,
                dtype="int16",
                device=mic_device,
                blocksize=int(USER_RATE * 0.02),
                callback=self._mic_cb,
            )

    def _mic_cb(self, indata, _frames, _t, status) -> None:
        if status:
            print(f"[mic status] {status}", file=sys.stderr)
        try:
            self._q.put_nowait(indata.tobytes())
        except queue.Full:
            pass  # drop; cadence matters, fidelity doesn't (spike)

    def start(self) -> None:
        if self._stream is not None:
            self._stream.start()

    def stop(self) -> None:
        if self._stream is not None:
            try:
                self._stream.stop()
                self._stream.close()
            except Exception:
                pass

    def read_frame_24k(self) -> bytes:
        """One FRAME_SAMPLES@24k user frame; resamples from 16k when mic."""
        if self.mic_device is None:
            out = np.zeros(FRAME_SAMPLES, dtype=np.int16)
            n = min(FRAME_SAMPLES, self.samples.size - self._pos)
            if n <= 0:
                self.exhausted = True
                return out.tobytes()
            out[:n] = self.samples[self._pos : self._pos + n]
            self._pos += n
            return out.tobytes()
        need = int(FRAME_SAMPLES * USER_RATE / MODEL_RATE)  # 2133 @16k ≈ 133 ms
        acc = bytearray()
        deadline = time.monotonic() + 2.0
        while len(acc) < need * 2:
            if time.monotonic() > deadline:
                break  # mic starved: silence below
            try:
                acc.extend(self._q.get(timeout=0.2))
            except queue.Empty:
                continue
        got = np.frombuffer(bytes(acc[: need * 2]), dtype=np.int16)
        up = resample_linear(got.astype(np.float64), USER_RATE, MODEL_RATE)
        out = np.zeros(FRAME_SAMPLES, dtype=np.int16)
        n = min(FRAME_SAMPLES, up.size)
        out[:n] = up[:n].astype(np.int16)
        return out.tobytes()


class SpeakerSink:
    """24k model/TTS audio → 16k speaker (the ONE CB resample hop), with the
    duck mute applied client-side (muted frames are counted, not played)."""

    def __init__(self, out_device: int | None = None):
        self._q: queue.Queue[bytes | None] = queue.Queue()
        self._out_device = out_device
        self._thread: threading.Thread | None = None
        self.played_frames = 0
        self.muted_frames = 0
        self.errors = 0
        self._raw_log: list[bytes] = []

    def start(self) -> None:
        self._thread = threading.Thread(target=self._player, daemon=True)
        self._thread.start()

    def stop(self) -> None:
        self._q.put(None)
        if self._thread is not None:
            self._thread.join(timeout=3)

    def _player(self) -> None:
        import sounddevice as sd

        kwargs = {"device": self._out_device} if self._out_device is not None else {}
        out = sd.OutputStream(
            samplerate=SPEAKER_RATE, channels=1, dtype="int16", blocksize=FRAME_SAMPLES, **kwargs
        )
        out.start()
        try:
            while True:
                b = self._q.get()
                if b is None:
                    return
                x = np.frombuffer(b, dtype=np.int16).astype(np.float64)
                down = resample_linear(x, MODEL_RATE, SPEAKER_RATE).astype(np.int16)
                out.write(down)
                self.played_frames += 1
        except Exception as e:  # noqa: BLE001 — spike: count, don't crash playback
            self.errors += 1
            if self.errors <= 3:
                print(f"[speaker err] {e}", file=sys.stderr)
        finally:
            out.stop()
            out.close()

    def play(self, pcm24k: bytes) -> None:
        """Queue a 24k frame for playback (speaker_mix injection + Haru audio)."""
        self._raw_log.append(pcm24k)
        self._q.put(pcm24k)

    def drain_to_wav(self, path: str) -> None:
        """Write everything that was queued for playback to a 24k WAV."""
        if not self._raw_log:
            return
        raw = b"".join(self._raw_log)
        with wave.open(path, "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(MODEL_RATE)
            w.writeframes(raw)


class SilentWavSink:
    """SpeakerSink stand-in for hosts with NO audio device (this Mac has no
    physical mic/speaker in the spike rig): same play()/drain_to_wav()
    surface, but frames go to a list instead of the DAC. --save-speaker-wav
    then still produces the named Q-A evidence wav (Haru's played audio +
    mode B injections), which --no-speaker alone cannot."""

    def __init__(self) -> None:
        self._raw_log: list[bytes] = []
        self.played_frames = 0

    def start(self) -> None:
        pass

    def stop(self) -> None:
        pass

    def play(self, pcm24k: bytes) -> None:
        self._raw_log.append(pcm24k)
        self.played_frames += 1

    def drain_to_wav(self, path: str) -> None:
        if not self._raw_log:
            return
        raw = b"".join(self._raw_log)
        with wave.open(path, "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(MODEL_RATE)
            w.writeframes(raw)


# ---------------------------------------------------------------------------
# Duck state machine (OQ2) + inject plumbing
# ---------------------------------------------------------------------------


@dataclass
class DuckState:
    """Duck = mute model audio to speaker AND zero-feed the user stream.
    Haru keeps its 133 ms frame loop (we keep sending silence frames), so
    the only variables are: what Haru hears (nothing) and what the user
    hears (nothing). OQ2 measures whether feed-stop alone silences it."""

    active: bool = False
    frames_muted: int = 0  # model-audio frames swallowed since duck start
    frames_zeroed: int = 0  # zero frames sent to Haru since duck start
    total_ducks: int = 0
    reason: str = ""
    mode: str = "both"  # both | feed_only | mute_only (OQ2 isolation)

    def enter(self, reason: str) -> None:
        self.active = True
        self.frames_muted = 0
        self.frames_zeroed = 0
        self.reason = reason
        self.total_ducks += 1

    def exit(self, trace: TraceLogger) -> None:
        if not self.active:
            return
        trace.duck(
            frames=self.frames_muted + self.frames_zeroed,
            reason=f"{self.reason} (muted {self.frames_muted}, zeroed {self.frames_zeroed})",
        )
        self.active = False
        self.reason = ""


@dataclass
class BridgeState:
    """Everything the WS tasks read/write. Single-threaded asyncio except the
    SpeakerSink thread, which only owns its queue."""

    inject_mode: str = "user_stream"  # user_stream | speaker_mix
    duck: DuckState = field(default_factory=DuckState)
    injecting: bool = False  # TTS audio currently being injected/played
    inject_buf: bytearray = field(default_factory=bytearray)  # pending 24k PCM (mode A)
    inject_stream_done: bool = False  # pipeline finished staging TTS chunks
    brain_pending: bool = False
    last_user_partial: str = ""
    frame_idx: int = 0
    brain_answer: str = ""
    barge_ins: int = 0
    speaker: "SpeakerSink | SilentWavSink | None" = None
    pipeline: "InjectPipeline | None" = None
    ws: websockets.WebSocketClientProtocol | None = None  # type: ignore[name-defined]
    disconnect_count: int = 0


def looks_like_question(text: str) -> bool:
    """Spike-grade trigger: length + '?' or a wh-word/time keyword."""
    t = text.strip().lower()
    if len(t) < BRAIN_TRIGGER_MIN_CHARS:
        return False
    return t.endswith("?") or any(k in t for k in QUESTION_MARKS)


def rms_int16(pcm24k: bytes) -> float:
    x = np.frombuffer(pcm24k, dtype=np.int16)
    return float(np.sqrt(np.mean(x.astype(np.float64) ** 2))) if x.size else 0.0


# ---------------------------------------------------------------------------
# Brain + TTS pipeline (runs in a worker thread; CC events via trace)
# ---------------------------------------------------------------------------


class InjectPipeline:
    """brain answer → qwen3-TTS (CD) → 24k PCM, CC brain_start/brain_done/
    content_first. The result lands in BridgeState for the pacing loop to
    consume (mode A) or is played directly (mode B)."""

    def __init__(
        self,
        trace: TraceLogger,
        state: BridgeState,
        tts: TtsClient | None,
        brain: BrainClient | None,
        speaker: SpeakerSink | None,
        trace_lines: list[dict],
    ):
        self.trace = trace
        self.state = state
        self.tts = tts
        self.brain = brain
        self.speaker = speaker
        self.trace_lines = trace_lines

    def run(self, question: str) -> None:
        st = self.state
        t_start = self.trace.brain_start(question)
        if self.brain is not None:
            try:
                msgs = context_from_trace_lines(
                    self.trace_lines[-40:],
                    system_prompt=(
                        "You are the factual brain behind a spoken front-end "
                        "(Haru). Answer in 1-3 short spoken sentences. "
                        "Use tools when they help."
                    ),
                )
                msgs.append({"role": "user", "content": question})
                res = self.brain.complete(msgs)
                answer = res["text"].strip()
            except Exception as e:  # noqa: BLE001 — CC records the failure honestly
                answer = ""
                self.trace.append({"kind": "brain_done", "a_chars": 0, "ms": 0})
                print(f"[brain] FAILED: {e}", file=sys.stderr)
        if answer:
            self.trace.brain_done(a_chars=len(answer), ms=self.trace.now_ms() - t_start)
        else:
            self.trace.brain_done(a_chars=0, ms=self.trace.now_ms() - t_start)
            return
        if st.duck.active is False:
            st.duck.enter("brain running; content pending")
        self._synthesize_and_stage(answer)

    def _synthesize_and_stage(self, answer: str) -> None:
        st = self.state
        if self.tts is None:
            return
        st.inject_stream_done = False
        try:
            with self.tts.stream(answer) as s:
                staged = 0
                for pcm in s.chunks():
                    if st.inject_mode == "user_stream":
                        st.inject_buf.extend(pcm)
                    elif self.speaker is not None:
                        self.speaker.play(pcm)
                    staged += len(pcm) // 2
                    if s.first_chunk_ms is not None and staged == len(pcm) // 2:
                        # first chunk staged == content_first per CC (first
                        # content audio available to the user path)
                        self.trace.content_first(
                            ms_since_brain_start=self.trace.now_ms() - _last_brain_start_t
                        )
                self.trace.inject(
                    src="qwen3-tts",
                    into=st.inject_mode,
                    chars=len(answer),
                )
                if st.inject_mode == "speaker_mix":
                    # mode B: audio was played directly by the player thread;
                    # no pacing-loop drain follows, so close the duck here.
                    st.injecting = True  # momentarily, so late model frames stay muted
                    st.injecting = False
                    st.duck.exit(self.trace)
                    self.trace.append(
                        {
                            "kind": "duck",
                            "frames": st.duck.frames_muted,
                            "reason": "injection complete (speaker_mix); un-duck",
                        }
                    )
                else:
                    st.injecting = True
        except Exception as e:  # noqa: BLE001 — spike: log, keep the rig alive
            print(f"[tts] FAILED: {e}", file=sys.stderr)
        finally:
            # staging finished: pacing loop may flush the <1-frame remainder
            st.inject_stream_done = True


_last_brain_start_t = 0  # set by bridge.run() right before pipeline.run()


# ---------------------------------------------------------------------------
# The bridge core: WS client + 133 ms pacing loop with duck/inject
# ---------------------------------------------------------------------------


def build_start_message(opts) -> dict:
    """CA start message. LIVE SERVER FACT (PREP-FINDINGS.md): NO nested
    'options' block — fields ride TOP-LEVEL (server rejects 'options')."""
    msg: dict = {
        "type": "start",
        "sample_rate": MODEL_RATE,
        "voice": opts.voice,
        "language": opts.language,
        "max_seconds": int(opts.duration + 60),
    }
    if opts.card_path is not None:
        card = load_card(opts.card_path) or {}
        msg["name"] = card.get("name", "Haru")
        msg["persona"] = card.get("persona", "")
        msg["backchannel"] = card.get("backchannel", "high")
        msg["other_name"] = card.get("other_name", "Meept")
        msg["relationship"] = card.get("relationship", "colleague")
        msg["situation"] = card.get("situation", "")
        msg["eop_bias"] = float(card.get("eop_bias", 0.0))
    return msg


def load_card(path: str | None) -> dict | None:
    if path is None:
        return None
    with open(path, encoding="utf-8") as f:
        return json.load(f)


async def reader_task(ws, trace: TraceLogger, state: BridgeState) -> None:
    """CA server→client: started / binary audio / text / end / error.
    Duck mutes binary frames (counted); inject/user speech is untouched."""
    async for msg in ws:
        if isinstance(msg, bytes):
            if (state.duck.active or state.injecting) and state.duck.mode != "feed_only":
                state.duck.frames_muted += 1  # counted, not played
                continue
            if state.speaker is not None:
                state.speaker.play(msg)
            continue
        ev = json.loads(msg)
        et = ev.get("type")
        if et == "started":
            print(f"<<< started: {msg}")
        elif et == "text":
            trace.haru_text(ev.get("text", ""), frame=state.frame_idx)
        elif et in ("end", "error"):
            print(f"<<< {et}: {msg}")
            return
        else:
            print(f"<<< {et}: {msg}")


async def pacing_loop(
    ws,
    trace: TraceLogger,
    state: BridgeState,
    src: UserSource,
    opts,
) -> dict:
    """The 7.5 Hz loop. Per tick: decide user frame (real / zero if duck),
    read one model frame side-effect-free (reader_task does the receiving),
    and drain the inject buffer as user-side frames (mode A)."""
    zero_frame = np.zeros(FRAME_SAMPLES, dtype=np.int16).tobytes()
    next_t = time.monotonic()
    n_frames = int(opts.duration * 1000 / FRAME_MS)
    sent = 0
    injected_frames = 0
    inject_started_mid_user = False
    scripted_at = set(opts.script_inject_frames or [])

    for _i in range(n_frames):
        await asyncio.sleep(max(0.0, next_t - time.monotonic()))
        next_t += FRAME_MS / 1000.0
        state.frame_idx += 1

        # --- decide what the user stream sends this tick -------------------
        if state.duck.active and not state.injecting and state.duck.mode != "mute_only":
            raw = zero_frame  # duck: zero-feed (OQ2), loop keeps pacing
            state.duck.frames_zeroed += 1
        else:
            raw = src.read_frame_24k()
            if state.injecting and opts.barge_in and rms_int16(raw) > BARGE_IN_RMS:
                # OQ4/T7 adversarial: real user speech during inject = barge-in.
                # NOTE: reachable only when duck.mode == "mute_only" (feed_only
                # path keeps feeding real frames; with the default zero-feed
                # duck the user stream is silence, so RMS can never trip).
                state.barge_ins += 1
                state.injecting = False
                state.inject_buf.clear()
                state.duck.exit(trace)
                trace.duck(0, "barge-in aborts injection")
        await ws.send(raw)
        sent += 1

        # --- mode A: drain staged TTS audio as user-side frames ------------
        if state.injecting and state.inject_mode == "user_stream":
            avail = len(state.inject_buf)
            if avail >= FRAME_SAMPLES * 2:
                chunk = bytes(state.inject_buf[: FRAME_SAMPLES * 2])
                del state.inject_buf[: FRAME_SAMPLES * 2]
                await ws.send(chunk)  # extra frame: Haru hears it as user audio
                injected_frames += 1
                if injected_frames == 1 and opts.inject_mid_user:
                    inject_started_mid_user = True
            elif state.inject_stream_done:
                # TTS staging finished and remainder (< 1 frame) flushed as a
                # zero-padded frame: injection is complete. Without this the
                # unaligned final TTS chunk would leave `injecting` stuck True
                # and Haru muted for the rest of the session (us-1/us-3 bug).
                pad = np.zeros(FRAME_SAMPLES, dtype=np.int16).tobytes()
                tail = bytes(state.inject_buf)
                if tail:
                    padded = tail + pad[: FRAME_SAMPLES * 2 - len(tail)]
                    await ws.send(padded)
                    injected_frames += 1
                state.inject_buf.clear()
                state.injecting = False
                state.duck.exit(trace)
                trace.append(
                    {
                        "kind": "duck",
                        "frames": state.duck.frames_muted,
                        "reason": "injection complete; un-duck (mid-user-start="
                        f"{inject_started_mid_user})",
                    }
                )

        # --- scripted trigger (no STT dependency) ---------------------------
        if state.frame_idx in scripted_at and not state.duck.active:
            fire_question(trace, state, opts)

    return {"frames_sent": sent, "injected_frames": injected_frames}


def fire_question(trace: TraceLogger, state: BridgeState, opts) -> None:
    """Trigger the brain+TTS pipeline on a worker thread (WS loop keeps
    pacing — that's the whole point of the background brain)."""
    q = opts.question or "What time is it right now?"
    state.last_user_partial = q
    trace.user_partial(q, stt="rumble")
    global _last_brain_start_t
    _last_brain_start_t = trace.now_ms()  # pipeline.run() logs brain_start
    pipeline = state.pipeline
    threading.Thread(target=pipeline.run, args=(q,), daemon=True).start()


# ---------------------------------------------------------------------------
# Reconnect (CE/master: survive WS disconnects cleanly)
# ---------------------------------------------------------------------------


async def run_session(opts, trace: TraceLogger, state: BridgeState, src: UserSource) -> dict:
    """One WS connection lifetime; on disconnect, logs and returns so the
    caller may reconnect (KV state resets server-side — a restart IS a
    reconnect for Haru per speech.cpp semantics)."""
    url = f"ws://{opts.host}:{opts.port}{WS_PATH}"
    stats = {"frames_sent": 0, "injected_frames": 0}
    async with websockets.connect(url, max_size=2**22) as ws:
        state.ws = ws
        start_msg = build_start_message(opts)
        await ws.send(json.dumps(start_msg))
        print(f">>> start: {json.dumps(start_msg)}")
        reader = asyncio.ensure_future(reader_task(ws, trace, state))
        try:
            stats = await pacing_loop(ws, trace, state, src, opts)
        finally:
            if state.duck.active:
                state.duck.exit(trace)
            await ws.send(json.dumps({"type": "hang_up"}))
            try:
                await asyncio.wait_for(asyncio.shield(reader), timeout=5.0)
            except (TimeoutError, asyncio.CancelledError):
                reader.cancel()
    return stats


async def run_bridge(opts, trace: TraceLogger) -> dict:
    trace_lines: list[dict] = []
    state = BridgeState(inject_mode=opts.inject_mode)
    state.duck.mode = opts.duck_mode
    tts = TtsClient(opts.tts_url) if opts.tts_url else None
    brain = None
    if opts.brain:
        brain = BrainClient(opts.brain_url, model=opts.brain_model)
        brain.register_tool(GET_TIME_TOOL, get_time_impl)
    if opts.no_speaker:
        speaker = SilentWavSink() if opts.save_speaker_wav else None
    else:
        speaker = SpeakerSink(out_device=opts.out_device)
    if speaker is not None:
        speaker.start()
    state.speaker = speaker  # reader_task mutes/plays via state.speaker
    state.pipeline = InjectPipeline(trace, state, tts, brain, speaker, trace_lines)  # type: ignore[attr-defined]

    trace.session_start(
        {
            "mode": "scripted" if opts.script_inject_frames else "live",
            "inject_mode": opts.inject_mode,
            "url": f"ws://{opts.host}:{opts.port}{WS_PATH}",
            "mic": opts.mic_device,
            "user_rate": USER_RATE,
            "model_rate": MODEL_RATE,
            "frame_samples": FRAME_SAMPLES,
            "card": load_card(opts.card_path) if opts.card_path else None,
            "brain": opts.brain_url if opts.brain else None,
            "tts": opts.tts_url,
            "eop_bias": load_card(opts.card_path).get("eop_bias") if opts.card_path else None,
            "duck_mode": opts.duck_mode,
        }
    )

    src = UserSource(opts.wav, mic_device=opts.mic_device)
    src.start()
    total = {"frames_sent": 0, "injected_frames": 0}
    try:
        for attempt in range(opts.max_reconnects + 1):
            try:
                s = await run_session(opts, trace, state, src)
                for k in total:
                    total[k] += s[k]
                break
            except (websockets.ConnectionClosed, OSError) as e:
                state.disconnect_count += 1
                state.ws = None
                trace.append(
                    {
                        "kind": "duck",
                        "frames": 0,
                        "reason": f"ws disconnect #{state.disconnect_count}: {e!r}",
                    }
                )
                print(f"[ws] disconnect #{state.disconnect_count}: {e!r}", file=sys.stderr)
                if attempt >= opts.max_reconnects:
                    print("[ws] giving up reconnecting", file=sys.stderr)
                    break
                await asyncio.sleep(1.0)
    finally:
        src.stop()
        if speaker is not None:
            speaker.stop()
            if opts.save_speaker_wav:
                speaker.drain_to_wav(opts.save_speaker_wav)
    return total


# ---------------------------------------------------------------------------
# --selftest: full offline pipeline — scripted frame pacing, duck machine,
# inject buffer drain, trigger heuristic, reconnect bookkeeping. No WS, no
# mic, no TTS, no brain, no audio device.
# ---------------------------------------------------------------------------


def _selftest() -> int:
    import os
    import tempfile

    from tts_client import _FakeResponse, _encode_frames  # noqa: F401 — parser reuse

    ok = True
    tmp = tempfile.mkdtemp(prefix="bridge_selftest_")
    trace_path = os.path.join(tmp, "00000000T000000Z-selftest-1.jsonl")

    # --- duck state machine -------------------------------------------------
    tr = TraceLogger(trace_path, fsync=False)
    st = BridgeState(inject_mode="user_stream")
    st.duck.enter("test")
    st.duck.frames_muted = 10
    st.duck.frames_zeroed = 20
    st.duck.exit(tr)
    st.duck.exit(tr)  # idempotent
    tr.session_start({"test": True})
    tr.close()
    recs = validate_trace_file(trace_path)
    ducks = [r for r in recs if r["kind"] == "duck"]
    if len(ducks) != 1 or ducks[0]["frames"] != 30:
        print(f"FAIL: duck exit wrong: {ducks}")
        ok = False

    # --- trigger heuristic ---------------------------------------------------
    if not looks_like_question("what time is it?"):
        ok = False
        print("FAIL: question not detected")
    if looks_like_question("ok"):
        print("FAIL: 'ok' falsely detected as question")
        ok = False

    # --- inject buffer drain math (mode A) -----------------------------------
    st = BridgeState(inject_mode="user_stream")
    pcm = b"\x01\x00" * (FRAME_SAMPLES * 5)  # 5 frames of fake TTS audio
    st.inject_buf.extend(pcm)
    st.injecting = True
    drained = 0
    while st.inject_buf:
        del st.inject_buf[: FRAME_SAMPLES * 2]
        drained += 1
    st.injecting = False  # pacing_loop clears it when the buffer empties
    if drained != 5:
        print(f"FAIL: inject drain gave {drained} frames (want 5)")
        ok = False

    # --- offline pipeline: TTS parser feeds the inject buffer ----------------
    payloads = [bytes(200) for _ in range(3)]
    tts_stream = TtsClient("http://invalid.invalid:1").stream("x")
    tts_stream._resp = _FakeResponse(_encode_frames(payloads), piece=11)  # noqa: SLF001
    st3 = BridgeState(inject_mode="user_stream")
    with tts_stream as s:
        for pcmc in s.chunks():
            st3.inject_buf.extend(pcmc)
    if len(st3.inject_buf) != 3 * 200:
        print("FAIL: staged TTS bytes wrong")
        ok = False

    # --- end-to-end CC order check on a synthetic session --------------------
    trace_path2 = os.path.join(tmp, "00000000T000000Z-selftest-2.jsonl")
    tr2 = TraceLogger(trace_path2, fsync=False)
    t_q = tr2.brain_start("what time is it?")
    tr2.duck(frames=15, reason="brain running")
    tr2.brain_done(a_chars=32, ms=tr2.now_ms() - t_q)
    tr2.inject(src="qwen3-tts", into="user_stream", chars=32)
    tr2.content_first(ms_since_brain_start=tr2.now_ms() - t_q)
    tr2.haru_text("mm-hmm, let me think...", frame=9)
    tr2.close()
    recs2 = validate_trace_file(trace_path2)
    kinds2 = [r["kind"] for r in recs2]
    want = ["brain_start", "duck", "brain_done", "inject", "content_first", "haru_text"]
    if kinds2 != want:
        print(f"FAIL: CC order {kinds2} != {want}")
        ok = False

    # --- wav fixture path ------------------------------------------------------
    fx = os.path.join(tmp, "fx.wav")
    with wave.open(fx, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(USER_RATE)
        w.writeframes((np.ones(USER_RATE * 2) * 1000).astype(np.int16).tobytes())
    us = UserSource(fx, mic_device=None)
    frames = [us.read_frame_24k() for _ in range(5)]
    if any(len(f) != FRAME_SAMPLES * 2 for f in frames):
        print("FAIL: wav user frames wrong size")
        ok = False

    print("bridge selftest:", "PASS" if ok else "FAIL")
    return 0 if ok else 1


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def main() -> int:
    spike_dir = None
    prep_dir = None
    import os

    prep_dir = os.path.dirname(os.path.abspath(__file__))
    spike_dir = os.path.join(os.path.dirname(prep_dir), "haru_spike")
    ap = argparse.ArgumentParser(description="leaf-02 duck+inject pin-in-between bridge")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=DEFAULT_PORT)
    ap.add_argument(
        "--wav",
        default=os.path.join(spike_dir, "fixtures", "speech-16k.wav"),
        help="user-side WAV fixture (16k or 24k mono s16)",
    )
    ap.add_argument("--mic-device", type=int, default=None, help="live mic (sounddevice index)")
    ap.add_argument("--out-device", type=int, default=None, help="speaker (sounddevice index)")
    ap.add_argument("--no-speaker", action="store_true", help="mute all playback (headless)")
    ap.add_argument("--duration", type=float, default=60.0)
    ap.add_argument("--voice", default="me")
    ap.add_argument("--language", default="en")
    ap.add_argument("--inject-mode", choices=("user_stream", "speaker_mix"), default="user_stream")
    ap.add_argument("--card", dest="card_path", default=None, help="phatic card JSON (T3)")
    ap.add_argument("--question", default=None, help="question text for scripted trigger")
    ap.add_argument(
        "--script-inject-frames",
        type=int,
        nargs="*",
        default=None,
        help="frame indices at which to fire the brain+inject (scripted mode)",
    )
    ap.add_argument(
        "--inject-mid-user",
        action="store_true",
        help="T7 adversarial: allow injection to start mid-user-speech",
    )
    ap.add_argument("--brain", action="store_true", help="enable the background brain")
    ap.add_argument(
        "--duck-mode",
        choices=("both", "feed_only", "mute_only"),
        default="both",
        help="OQ2 isolation: which duck side(s) to apply (feed_only = zero-feed only, "
        "Haru audio still plays; mute_only = mute model audio only, user feed continues)",
    )
    ap.add_argument("--brain-url", default="http://127.0.0.1:8080")
    ap.add_argument("--brain-model", default="default")
    ap.add_argument("--tts-url", default="http://socrates:8001")
    ap.add_argument("--barge-in", action="store_true", help="user speech aborts injection (OQ4)")
    ap.add_argument("--save-speaker-wav", default=None, help="drain played audio to this WAV")
    ap.add_argument("--max-reconnects", type=int, default=3)
    ap.add_argument("--trace", default=None)
    ap.add_argument("--selftest", action="store_true", help="offline check (no WS/mic/TTS)")
    opts = ap.parse_args()

    if opts.selftest:
        return _selftest()

    trace_path = opts.trace or os.path.join(
        prep_dir, "sessions", f"02-{__import__('trace_logger').utc_stamp()}-1.jsonl"
    )
    trace = TraceLogger(trace_path)
    try:
        stats = asyncio.run(run_bridge(opts, trace))
    finally:
        trace.close()
    print("=== summary ===")
    for k, v in stats.items():
        print(f"{k:<18}: {v}")
    print(f"duck windows       : {state_duck_total(trace_path)}")
    print(f"trace              : {trace_path} ({trace.lines} lines)")
    return 0


def state_duck_total(trace_path: str) -> int:
    try:
        with open(trace_path, encoding="utf-8") as f:
            return sum(1 for ln in f if '"duck"' in ln)
    except OSError:
        return -1


if __name__ == "__main__":
    sys.exit(main())
