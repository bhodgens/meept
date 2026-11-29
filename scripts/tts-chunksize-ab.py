"""A/B the qwen3 pcm-stream TTS first-byte time vs chunk_size.

Usage: python3 scripts/tts-chunksize-ab.py [--base http://socrates:8001]
        [--voice vc_ce7d47c6] [--model caimlas] [--reps 3]
Measures TTFB + total for short/long sentences at chunk_size 4/2/1.
"""
import argparse
import json
import time
import urllib.request


def probe(base, voice, text, chunk, timeout=60):
    url = base.rstrip("/") + "/v1/audio/speech/pcm-stream"
    body = json.dumps({"text": text, "voice": voice, "chunk_size": chunk}).encode()
    req = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
    t0 = time.time()
    first = None
    total = 0
    with urllib.request.urlopen(req, timeout=timeout) as r:
        while True:
            b = r.read(512)
            if not b:
                break
            if first is None:
                first = time.time() - t0
            total += len(b)
    return first, time.time() - t0, total


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://socrates:8001")
    ap.add_argument("--voice", default="vc_ce7d47c6")
    ap.add_argument("--reps", type=int, default=3)
    args = ap.parse_args()

    short = "How can I help you today?"
    long6 = ("Sure, I can look that up for you. The report you asked about "
             "is ready and waiting in your drafts folder, so you can review "
             "it whenever you like today.")
    print(f"{'chunk':>5} {'rep':>4}  {'short ttfb':>10} {'short tot':>9}  {'long ttfb':>9} {'long tot':>8}")
    for chunk in (4, 2, 1):
        for rep in range(args.reps):
            try:
                s = probe(args.base, args.voice, short, chunk)
                l = probe(args.base, args.voice, long6, chunk)
                print(f"{chunk:>5} {rep:>4}  {s[0]:>10.2f} {s[1]:>9.2f}  {l[0]:>9.2f} {l[1]:>8.2f}  ({s[2]}/{l[2]} B)")
            except Exception as e:
                print(f"{chunk:>5} {rep:>4}  ERROR {e!r}")
            time.sleep(0.5)


if __name__ == "__main__":
    main()
