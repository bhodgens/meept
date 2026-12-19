#!/usr/bin/env bash
# Screenshot each mockup at a fixed desktop size for quick visual comparison.
set -uo pipefail
CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
for f in "$@"; do
  base="${f%.html}"
  "$CHROME" --headless=new --disable-gpu --no-sandbox \
    --user-data-dir="$(mktemp -d)" \
    --window-size=1440,900 --hide-scrollbars \
    --virtual-time-budget=3500 \
    --screenshot="$PWD/shots/$base.png" \
    "file://$PWD/$f" >/dev/null 2>&1
  if [ -f "shots/$base.png" ]; then
    echo "  shot: shots/$base.png ($(du -h "shots/$base.png" | cut -f1))"
  else
    echo "  FAILED: $base"
  fi
done
