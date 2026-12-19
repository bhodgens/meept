#!/usr/bin/env bash
# Smoke-test an HTML file in headless Chrome: dump the DOM after scripts run and
# grep for evidence that the boot path executed. A JS error during boot leaves
# the dynamic containers empty, so the markers are absent.
set -uo pipefail
CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
file="$1"; shift
markers=("$@")
out=$(mktemp)
"$CHROME" --headless=new --disable-gpu --no-sandbox \
  --user-data-dir="$(mktemp -d)" \
  --virtual-time-budget=4000 \
  --dump-dom "file://$PWD/$file" > "$out" 2>/dev/null
rc=0
for m in "${markers[@]}"; do
  if grep -q -- "$m" "$out"; then
    echo "  ok: rendered marker '$m'"
  else
    echo "  FAIL: marker '$m' absent -> boot likely threw"
    rc=1
  fi
done
echo "dom bytes: $(wc -c < "$out" | tr -d ' ')"
if [ $rc -ne 0 ]; then
  echo "--- first 40 lines of rendered body ---"
  grep -oE '<body.*' "$out" | head -c 1200
fi
rm -f "$out"
exit $rc
