"""voice-omni-analyze.py — analyze a `meept voice local --record` capture
with a local qwen3-omni server (default http://localhost:1234).

Input: the recording DIR (default $MEEPT_HOME/voice_recordings) and a
call id. Reads <call>.raw (agent playback, what you HEARD) and
<call>-mic.raw (your voice, what was SENT to STT), both raw s16le mono
16 kHz. Muxes the two channels into one stereo WAV (left = you, right =
agent), sends it as base64 input_audio to the omni chat-completions
endpoint, and prints the model's latency-focused analysis.

Usage:
  python3 scripts/voice-omni-analyze.py local-9b2b7e4bdcf29778
  python3 scripts/voice-omni-analyze.py --dir /tmp/local-rec --base http://localhost:1234 <call-id>
  python3 scripts/voice-omni-analyze.py --list
"""

import argparse
import base64
import json
import os
import struct
import sys
import urllib.request

PROMPT = (
    "You are auditing a voice assistant call. Channel 1 (left) is the "
    "USER's microphone; channel 2 (right) is the ASSISTANT's speaker "
    "playback. Report, with timestamps in seconds: (1) every user "
    "utterance and what the assistant said, (2) the delay from the end "
    "of each user utterance to the start of the next assistant audio "
    "(this is the felt latency - flag any over 1.5 s), (3) any dead-air "
    "gap, clipped/truncated speech start, double-talk overlap, or "
    "stutter, and (4) where the latency is: before assistant audio "
    "starts (thinking/TTS) vs between assistant sentence chunks "
    "(synthesis starvation). Be terse and numeric."
)


def wav_header(n_data, rate=16000, channels=2):
    byte_rate = rate * channels * 2
    return (b"RIFF" + struct.pack("<I", 36 + n_data) + b"WAVEfmt "
            + struct.pack("<IHHIIHH", 16, 1, channels, rate, byte_rate,
                          channels * 2, 16)
            + b"data" + struct.pack("<I", n_data))


def mux_stereo(left_path, right_path):
    """Interleave two raw s16le mono streams into one stereo WAV in memory."""
    with open(left_path, "rb") as f:
        a = f.read()
    with open(right_path, "rb") as f:
        b = f.read()
    n = min(len(a), len(b))
    out = bytearray(2 * n)  # n frames x 2 channels x 2 bytes
    for i in range(n // 2):
        out[4 * i:4 * i + 2] = a[2 * i:2 * i + 2]
        out[4 * i + 2:4 * i + 4] = b[2 * i:2 * i + 2]
    # pad the longer stream's tail so both channels keep full duration
    if len(a) > n:
        tail = a[n:]
        extra = bytearray(2 * len(tail))
        for i in range(len(tail) // 2):
            extra[4 * i:4 * i + 2] = tail[2 * i:2 * i + 2]
        out += extra
    if len(b) > n:
        tail = b[n:]
        extra = bytearray(2 * len(tail))
        for i in range(len(tail) // 2):
            extra[4 * i + 2:4 * i + 4] = tail[2 * i:2 * i + 2]
        out += extra
    return wav_header(len(out)) + bytes(out)


def main():
    home = os.environ.get("MEEPT_HOME") or os.path.expanduser("~/.meept")
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("call_id", nargs="?", help="call id, e.g. local-9b2b7e4bdcf29778")
    ap.add_argument("--dir", default=os.path.join(home, "voice_recordings"))
    ap.add_argument("--base", default="http://localhost:1234")
    ap.add_argument("--model", default="qwen3-omni-30b-a3b-instruct")
    ap.add_argument("--list", action="store_true", help="list recordings in DIR")
    args = ap.parse_args()

    if args.list or not args.call_id:
        for f in sorted(os.listdir(args.dir)) if os.path.isdir(args.dir) else []:
            if f.endswith(".raw"):
                print(f)
        return 0

    call = args.call_id
    mic = os.path.join(args.dir, call + "-mic.raw")
    spk = os.path.join(args.dir, call + ".raw")
    for p in (mic, spk):
        if not os.path.exists(p):
            print(f"missing {p} (this call predates default recording, "
                  f"or ran with --no-record)", file=sys.stderr)
            return 1

    wav = mux_stereo(mic, spk)
    print(f"analyzing {call}: mic {os.path.getsize(mic)/32000:.1f}s + "
          f"agent {os.path.getsize(spk)/32000:.1f}s @16k -> "
          f"{len(wav)/1024:.0f} KiB WAV via {args.model}", file=sys.stderr)

    body = {
        "model": args.model,
        "messages": [{"role": "user", "content": [
            {"type": "text", "text": PROMPT},
            {"type": "input_audio", "input_audio": {
                "data": base64.b64encode(wav).decode(), "format": "wav"}},
        ]}],
        "max_tokens": 1200,
    }
    req = urllib.request.Request(
        args.base.rstrip("/") + "/v1/chat/completions",
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=600) as r:
        reply = json.load(r)["choices"][0]["message"]["content"]
    print(reply)
    return 0


if __name__ == "__main__":
    sys.exit(main())
