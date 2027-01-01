#!/usr/bin/env bash
# Screenshot every variant state at 1440x900 with headless Chrome.
# Usage: bash sketches/dropdown-menus/shoot.sh
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
mkdir -p "$HERE/shots"

shot() {
  local out="$1" rel="$2" qs="${3:-}"
  local url="file://$HERE/$rel"
  [ -n "$qs" ] && url="$url#$qs"
  "$CHROME" --headless=new --disable-gpu --no-sandbox \
    --user-data-dir="$(mktemp -d)" \
    --window-size=1440,900 --hide-scrollbars \
    --virtual-time-budget=3000 \
    --screenshot="$HERE/shots/$out.png" "$url" >/dev/null 2>&1
  if [ -f "$HERE/shots/$out.png" ]; then
    echo "  shot: shots/$out.png ($(du -h "$HERE/shots/$out.png" | cut -f1))"
  else
    echo "  FAILED: $out ($url)"
  fi
}

for nn in 01-current 02-terminal-menu 03-command-menu 04-inline-controls 05-chosen-command-menu; do
  if [ "$nn" = "04-inline-controls" ]; then
    shot "$nn"           "$nn/index.html"
    shot "$nn-row"       "$nn/index.html" "open=row"
    shot "$nn-settings"  "$nn/index.html" "pane=settings"
    shot "$nn-tools"     "$nn/index.html" "pane=tools"
  else
    shot "$nn"           "$nn/index.html" "open=scope"
    shot "$nn-row"       "$nn/index.html" "open=row"
    shot "$nn-settings"  "$nn/index.html" "pane=settings&open=palette"
    shot "$nn-tools"     "$nn/index.html" "open=tools"
  fi
done

shot "index" "index.html"
