#!/opt/homebrew/bin/bash
# go-cache-prune.sh — keep the Go build cache on /Volumes/tmp from filling the
# disk. Full-disk kills builds AND any concurrently running e2e suite (the
# gate then reports phantom failures, e.g. push9 on 2026-12-21).
#
# Cron schedule: Sundays 03:17 (off-peak). Also safe to run by hand.
# Install: crontab line  "17 3 * * 0 /Users/caimlas/git/meept/scripts/go-cache-prune.sh >> /Users/caimlas/Library/Logs/go-cache-prune.log 2>&1"
#
# Strategy:
#   1. If free space on /Volumes/tmp is above the floor (default 40G), do
#      nothing. The cache is doing its job; trimming costs rebuild time.
#   2. Otherwise `go clean -cache` (drops the WHOLE cache; the Go tool has no
#      built-in LRU prune). This reclaimed 40G+ twice on 2026-12-21.
#   3. Refuse to touch anything outside GOCACHE; log the before/after free
#      space so the log shows whether pruning actually helped.

set -euo pipefail

FLOOR_GB="${GO_CACHE_FLOOR_GB:-40}"
MOUNT="${GO_CACHE_MOUNT:-/Volumes/tmp}"

GOCACHE="$(go env GOCACHE 2>/dev/null || true)"
if [ -z "$GOCACHE" ]; then
  echo "$(date '+%F %T') skip: GOCACHE unset (no go in PATH?)"
  exit 0
fi

# macOS df has no -g; parse the 512B blocks column and convert to GiB.
free_gb() {
  df -k "$MOUNT" 2>/dev/null | awk 'NR==2 {avail=$4} END {printf "%d", avail / 1048576}'
}

BEFORE="$(free_gb || echo unknown)"
if [ "$BEFORE" != "unknown" ] && [ "$BEFORE" -ge "$FLOOR_GB" ]; then
  echo "$(date '+%F %T') skip: ${BEFORE}G free >= ${FLOOR_GB}G floor"
  exit 0
fi

CACHE_SIZE="$(du -sh "$GOCACHE" 2>/dev/null | cut -f1 || echo unknown)"
go clean -cache
AFTER="$(free_gb || echo unknown)"
echo "$(date '+%F %T') pruned $GOCACHE (${CACHE_SIZE}): ${BEFORE}G -> ${AFTER}G free on $MOUNT"
