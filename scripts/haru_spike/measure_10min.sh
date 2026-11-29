#!/bin/bash
# measure_10min.sh — T5: 10-minute continuous run sampler (daemon up).
# Samples the speech server's CPU%/RSS every 5 s while mic_probe runs 600 s.
SPIKE="$(cd "$(dirname "$0")" && pwd)"
OUT="$SPIKE/sessions"
mkdir -p "$OUT"
SRV_PID=$(cat "$SPIKE/speech.pid")
TS=$OUT/00-f16-10min-sys.csv
echo "epoch_ms,server_cpu_pct,server_rss_mb,daemon_cpu_pct,total_cpu_pct" > "$TS"

# sampler in background
(
  END=$(( $(date +%s) + 660 ))
  while [ $(date +%s) -lt $END ]; do
    now=$(python3 -c 'import time; print(int(time.time()*1000))')
    ps_out=$(ps -p "$SRV_PID" -o %cpu=,rss= 2>/dev/null)
    srv_cpu=$(echo "$ps_out" | awk '{print $1}')
    srv_rss=$(echo "$ps_out" | awk '{print $2/1024}')
    dpid=$(pgrep -x meept-daemon | head -1)
    if [ -n "$dpid" ]; then
        dcpu=$(ps -p "$dpid" -o %cpu= 2>/dev/null | tr -d ' ')
    else
        dcpu=""
    fi
    tot=$(ps -Ao %cpu= | awk '{s+=$1} END {print s}')
    echo "$now,$srv_cpu,$srv_rss,$dcpu,$tot" >> "$TS"
    sleep 5
  done
) &
SAMPLER=$!

"$SPIKE/.venv-spike/bin/python" "$SPIKE/mic_probe.py" \
    --duration 600 --csv "$OUT/00-f16-10min.csv" --synthetic \
    --save-audio "$OUT/00-f16-10min-reply.wav"
kill $SAMPLER 2>/dev/null
echo "=== sampler lines: $(wc -l < "$TS")"
