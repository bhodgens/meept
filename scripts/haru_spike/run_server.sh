#!/bin/bash
# run_server.sh — launch `speech serve haru-4b` bound to loopback only.
# Owns the server PID: writes scripts/haru_spike/speech.pid, kills on 'stop'.
# Usage: run_server.sh [start|stop|status] [model.gguf path]
#   model path defaults to $HARU_GGUF/Haru-4B-F16.gguf (HARU_GGUF env or ~/.cache/haru-gguf)
set -u
SPIKE_DIR="$(cd "$(dirname "$0")" && pwd)"
PID_FILE="$SPIKE_DIR/speech.pid"
LOG_FILE="$SPIKE_DIR/server.log"
PORT=8091
SPEECH_BIN="${SPEECH_BIN:-$HOME/git/speech.cpp/build/speech}"
MODEL="${2:-${HARU_GGUF:-$HOME/.cache/haru-gguf}/Haru-4B-F16.gguf}"
VOICE="$SPIKE_DIR/voice/me.wav"

server_pids() {
    if [ -f "$PID_FILE" ]; then
        local p; p=$(cat "$PID_FILE")
        if kill -0 "$p" 2>/dev/null; then echo "$p"; return; fi
    fi
    pgrep -f "speech.*serve.*$PORT" 2>/dev/null || true
}

case "${1:-start}" in
  start)
    if [ -n "$(server_pids)" ]; then echo "already running: pid $(server_pids)"; exit 0; fi
    if [ ! -x "$SPEECH_BIN" ]; then echo "speech binary not found: $SPEECH_BIN" >&2; exit 1; fi
    if [ ! -f "$MODEL" ]; then echo "model not found: $MODEL" >&2; exit 1; fi
    # Loopback only: --host 127.0.0.1 (speech.cpp has no auth/TLS).
    nohup "$SPEECH_BIN" serve "$MODEL" \
        --host 127.0.0.1 --port "$PORT" \
        --add-voice "me=$VOICE" \
        --max-seconds 600 \
        > "$LOG_FILE" 2>&1 &
    echo $! > "$PID_FILE"
    echo "started pid $(cat "$PID_FILE") model=$MODEL port=$PORT"
    ;;
  stop)
    for p in $(server_pids); do kill "$p" 2>/dev/null && echo "killed $p"; done
    rm -f "$PID_FILE"
    ;;
  status)
    local_pids=$(server_pids)
    if [ -n "$local_pids" ]; then
        echo "running: $local_pids"
        curl -s --max-time 3 "http://127.0.0.1:$PORT/health" || true
        echo
    else
        echo "not running"
    fi
    ;;
  *) echo "usage: $0 [start|stop|status] [model.gguf]" >&2; exit 2;;
esac
