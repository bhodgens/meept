#!/usr/bin/env bash
# fake_llama_swap.sh — hermetic llama-swap proxy double for the llama-swap
# e2e suite (plans/llama-swap-runtime/02-daemon-integration/00T-tests.md T8).
#
# A tiny python3 http.server that mimics the documented llama-swap control
# surface:
#   GET  /health                      -> 200 {"status":"ok"}
#   GET  /running                     -> 200 JSON object keyed by model id
#   POST /api/models/unload/<model>   -> 200 {}
#   POST /api/models/unload           -> 200 {} (unload-all)
#   POST /upstream/<model>/...        -> 200 (passthrough erase target)
# Every request is appended to a request log file the test reads.
#
# Interface (all via env, no fixed ports):
#   LLAMA_SWAP_FAKE_PORT   port to listen on (required; caller picks an
#                          ephemeral port)
#   LLAMA_SWAP_FAKE_LOG    request log path (required)
#   LLAMA_SWAP_FAKE_MODELS comma-separated model ids to report in /running
#                          (optional; default "lfm-classifier,lfm2-extract")
#
# The script runs in the FOREGROUND (it IS the spawned "llama-swap" process
# under the supervisor) and cleans up on SIGTERM/SIGINT.
set -euo pipefail

: "${LLAMA_SWAP_FAKE_PORT:?LLAMA_SWAP_FAKE_PORT is required}"
: "${LLAMA_SWAP_FAKE_LOG:?LLAMA_SWAP_FAKE_LOG is required}"
MODELS="${LLAMA_SWAP_FAKE_MODELS:-lfm-classifier,lfm2-extract}"

export LLAMA_SWAP_FAKE_PORT LLAMA_SWAP_FAKE_LOG MODELS

exec python3 - "$@" <<'PYEOF'
import json
import os
import signal
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ["LLAMA_SWAP_FAKE_PORT"])
LOG = os.environ["LLAMA_SWAP_FAKE_LOG"]
MODELS = [m for m in os.environ.get("MODELS", "").split(",") if m]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):  # silence stderr noise
        pass

    def _record(self):
        line = json.dumps({
            "method": self.command,
            "path": self.path,
        })
        with open(LOG, "a") as f:
            f.write(line + "\n")

    def _json(self, code, payload):
        body = json.dumps(payload).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        self._record()
        if self.path == "/health":
            self._json(200, {"status": "ok"})
        elif self.path == "/running":
            running = {m: {"state": "ready"} for m in MODELS}
            self._json(200, running)
        else:
            self._json(404, {"error": "not found"})

    def do_POST(self):
        self._record()
        # drain any body
        length = int(self.headers.get("Content-Length") or 0)
        if length:
            self.rfile.read(length)
        path = self.path
        if path.startswith("/api/models/unload") or path.startswith("/upstream/"):
            self._json(200, {})
        else:
            self._json(404, {"error": "not found"})


server = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)


def shutdown(signum, frame):
    # Single-threaded-enough teardown: close the listening socket, exit.
    # In-flight handler threads are daemonized by ThreadingHTTPServer's
    # daemon_threads default being False -- force it before serving to keep
    # exit prompt.
    try:
        server.server_close()
    finally:
        sys.exit(0)


server.daemon_threads = True
signal.signal(signal.SIGTERM, shutdown)
signal.signal(signal.SIGINT, shutdown)
server.serve_forever(poll_interval=0.2)
PYEOF
