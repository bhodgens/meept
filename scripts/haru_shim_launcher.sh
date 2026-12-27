#!/bin/bash
# haru_shim_launcher — meept haru-leg engine adapter for the socrates:8998
# python haru.server. The pool spawns: <binary> serve <model> --host H
# --port N --temperature T --max-seconds S --add-voice me=R. This wrapper
# extracts --port N and execs the Contract-CA shim on that port (the
# socrates model address is baked into haru_ca_shim.py's UP_HOST/UP_PORT).
set -euo pipefail
PORT=8100
prev=""
for a in "$@"; do
  if [[ "$prev" == "--port" ]]; then PORT="$a"; fi
  prev="$a"
done
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec "$HOME/.hermes/hermes-agent/venv/bin/python" \
  "$SCRIPT_DIR/haru_ca_shim.py" --port "$PORT" \
  --reference "$SCRIPT_DIR/haru_shim_reference.wav"
