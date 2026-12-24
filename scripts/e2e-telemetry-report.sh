#!/usr/bin/env bash
#
# e2e-telemetry-report.sh — consumer for the scripts/e2e-affected.sh gate
# telemetry (issue #235 follow-up). Reads one or more per-run JSONL
# telemetry files and prints the ROTATING vs STABLE victim verdict:
#
#   CLEAN         no victim suites in any run.
#   STABLE        the same suite went red (victim) in >= 2 runs — real
#                 regression suspect; the report names the suite and lists
#                 its per-run rows (the JSONL equivalent of the runner's
#                 E2EATTRIBUTION line: a retry-dead row = failed twice =
#                 real red, NOT load-victim).
#   ROTATING      victim sets differ across >= 3 runs — the rolling
#                 host-load signature of issue #235; re-push at quiet load.
#   INCONCLUSIVE  fewer than 3 runs and no repeat victim yet — collect
#                 another run before calling it.
#
# REPORTER, NOT A FILER: this script never touches the tracker. The
# operator reads the verdict and files/mentions the issue themselves
# (#235 is the tracking issue):
#   ROTATING -> re-push at quiet load; do not file a regression.
#   STABLE   -> dispatch a fixer with the attribution line, mentioning #235.
#
# Usage:
#   scripts/e2e-telemetry-report.sh [file.jsonl ...]
#   scripts/e2e-telemetry-report.sh
#       With no args: the most recent N JSONL telemetry files under the
#       producer's default dir (it mints one timestamped
#       e2e-affected-telemetry.*.jsonl per run there and prints the path
#       as an E2ETELEMETRY(path): line).
# Env:
#   MEEPT_E2E_REPORT_DIR    default telemetry dir   (default ${TMPDIR:-/tmp})
#   MEEPT_E2E_REPORT_LIMIT  most-recent-N cap       (default 5)
#
# Exit codes: 0 on every successful report (CLEAN is still 0); 2 on usage
# errors (missing file arg, no telemetry files found).
#
# bash + coreutils only: no jq, no new deps. Bash 3.2-compatible.

set -u

REPORT_DIR="${MEEPT_E2E_REPORT_DIR:-${TMPDIR:-/tmp}}"
REPORT_LIMIT="${MEEPT_E2E_REPORT_LIMIT:-5}"

usage() {
    echo "usage: $0 [telemetry.jsonl ...]  # no args: most recent $REPORT_LIMIT JSONLs under $REPORT_DIR" >&2
}

FILES=()
if [ $# -gt 0 ]; then
    for f in "$@"; do
        if [ ! -f "$f" ]; then
            echo "e2e-telemetry-report: not a file: $f" >&2
            usage
            exit 2
        fi
        FILES+=("$f")
    done
else
    file_list=""
    # mtime-sorted pick of the producer's per-run files; find cannot sort.
    # shellcheck disable=SC2012
    file_list="$(ls -t "$REPORT_DIR"/e2e-affected-telemetry.*.jsonl 2>/dev/null | head -n "$REPORT_LIMIT")"
    if [ -z "$file_list" ]; then
        echo "e2e-telemetry-report: no telemetry files under $REPORT_DIR — run the gate with MEEPT_E2E_TELEMETRY=1 first (see scripts/e2e-affected.sh)." >&2
        usage
        exit 2
    fi
    while IFS= read -r f; do
        [ -n "$f" ] && FILES+=("$f")
    done <<EOF
$file_list
EOF
fi

if [ "${#FILES[@]}" -eq 0 ]; then
    echo "e2e-telemetry-report: no telemetry files to report on." >&2
    exit 2
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/e2e-telemetry-report.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

# row FILE -> one "suite tier verdict rc" line per outcome row on stdout.
# The producer's row shape (scripts/e2e-affected.sh telemetry_record):
# {"ts_epoch":N,"ts":"...","suite":"S","tier":"pass1|retry",
#  "verdict":"green|red|recovered|dead|buildfail","wall_secs":N,"rc":N}
# run_start rows (no suite/tier) do not match and are skipped.
rows_of() {
    sed -n 's/.*"suite":"\([^"]*\)","tier":"\([^"]*\)","verdict":"\([^"]*\)".*"rc":\([0-9][0-9]*\)}.*/\1 \2 \3 \4/p' "$1"
}

: > "$WORK/victims.all"
: > "$WORK/sigs"
N=0
for f in "${FILES[@]}"; do
    N=$((N + 1))
    rows="$WORK/run.$N.rows"
    rows_of "$f" > "$rows"
    victims="$(awk '$2 == "pass1" && $3 != "green" {print $1}' "$rows" | sort -u)"
    total="$(grep -c . "$rows" 2>/dev/null || true)"
    greens="$(awk '$3 == "green" {c++} END {print c + 0}' "$rows")"
    echo "== run $N: $f =="
    echo "   outcomes: $total row(s), $greens green"
    if [ -n "$victims" ]; then
        echo "   victims (pass1 red/buildfail, entered the retry wave): $(printf '%s' "$victims" | tr '\n' ' ')"
        printf '%s\n' "$victims" >> "$WORK/victims.all"
    else
        echo "   victims: none"
    fi
    awk '$2 != "pass1" {printf "   retry: %s %s rc=%s\n", $1, $3, $4}' "$rows"
    sig="$(printf '%s' "$victims" | tr '\n' ',')"
    echo "$sig" >> "$WORK/sigs"
    echo ""
done

echo "== victim appearances per suite (of $N run(s)) =="
if [ -s "$WORK/victims.all" ]; then
    sort "$WORK/victims.all" | uniq -c | sort -rn | awk '{printf "   %s: %s run(s)\n", $2, $1}'
else
    echo "   (none)"
fi
echo ""

# Verdict. STABLE wins over ROTATING: a repeat victim is the actionable,
# deterministic signal; rotation is only callable once no suite repeats.
if [ ! -s "$WORK/victims.all" ]; then
    echo "VERDICT: CLEAN — no victim suites across $N run(s). Nothing to file."
    exit 0
fi

if sort "$WORK/victims.all" | uniq -c | awk '$1 >= 2 {exit 1}'; then
    :
else
    echo "VERDICT: STABLE — real regression suspect."
    for s in $(sort "$WORK/victims.all" | uniq -c | sort -rn | awk '$1 >= 2 {print $2}'); do
        echo "  $s: victim in $(grep -cx "$s" "$WORK/victims.all") run(s); per-run rows:"
        i=1
        while [ "$i" -le "$N" ]; do
            awk -v s="$s" -v r="$i" '$1 == s {printf "    run %s: %s %s rc=%s\n", r, $2, $3, $4}' "$WORK/run.$i.rows"
            i=$((i + 1))
        done
        if awk '$2 == "retry" && $3 == "dead" {found=1} END {exit !found}' "$WORK"/run.*.rows; then
            echo "    -> failed twice (pass1 red + retry dead): real red, NOT load-victim (E2EATTRIBUTION equivalent)."
        fi
    done
    echo "  Action: dispatch a fixer with the attribution above; mention #235 yourself (this script never files)."
    exit 0
fi

sig_variants="$(sort -u "$WORK/sigs" | grep -c . || true)"
if [ "$N" -ge 3 ] && [ "$sig_variants" -gt 1 ]; then
    echo "VERDICT: ROTATING — victim sets differ across $N runs; rolling host load (issue #235 signature)."
    echo "  Action: re-push at quiet load; do not file a regression."
else
    echo "VERDICT: INCONCLUSIVE — $N run(s) with victim(s), no repeat; a STABLE vs ROTATING call needs a repeat victim or >= 3 runs with differing sets."
    echo "  Action: collect another telemetry run (MEEPT_E2E_TELEMETRY=1) and re-run this report."
fi
exit 0
