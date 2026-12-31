#!/usr/bin/env bash
# ci-shard-selftest.sh — S1..S6 gate for scripts/ci-shard.py (C1/C2/C5).
# MEEPT_SELFTEST_REQUIRE_GO=1 -> missing go FAILS S3/S6 instead of [skip].
# Runs every assertion, prints PASS/FAIL/[skip] lines, exits 0 iff none failed.
set -euo pipefail

cd "$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SHARD_PY="scripts/ci-shard.py"
WEIGHTS="scripts/ci-shard-weights.json"
REQUIRE_GO="${MEEPT_SELFTEST_REQUIRE_GO:-}"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/ci-shard-selftest.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT
PASSED=0; FAILED=0; SKIPPED=0
pass() { PASSED=$((PASSED+1)); printf 'PASS: %s %s\n' "$1" "$2"; }
fail() { FAILED=$((FAILED+1)); printf 'FAIL: %s %s\n' "$1" "$2"; }
skip() { SKIPPED=$((SKIPPED+1)); printf '[skip]: %s %s\n' "$1" "$2"; }

SHARD_RC=0; SHARD_ERR=""
run_shard_to() {  # OUT_FILE ARGS... -> rc in SHARD_RC, stderr in SHARD_ERR
    local out="$1" err="$tmp/stderr.txt"; shift
    SHARD_RC=0; SHARD_ERR=""
    if [ ! -f "$SHARD_PY" ]; then SHARD_RC=127; SHARD_ERR="scripts/ci-shard.py missing"; : >"$out"; return 0; fi
    if python3 "$SHARD_PY" "$@" >"$out" 2>"$err"; then SHARD_RC=0; else SHARD_RC=$?; fi
    SHARD_ERR="$(tr '\n' ' ' <"$err")"
    return 0
}
cat >"$tmp/fixture-packages.txt" <<'EOF'
example.com/m/pkg01
example.com/m/pkg02
example.com/m/pkg03
example.com/m/pkg04
example.com/m/pkg05
example.com/m/pkg06
example.com/m/pkg07
example.com/m/pkg08
example.com/m/pkg09
example.com/m/pkg10
example.com/m/pkg11
example.com/m/pkg12
EOF
cat >"$tmp/fixture-weights.json" <<'EOF'
{"version": 1, "source": "S1 ci-shard-selftest fixture", "default": 1,
 "weights": {"example.com/m/pkg01": 30, "example.com/m/pkg02": 28,
             "example.com/m/pkg03": 25, "example.com/m/pkg04": 20}}
EOF
python3 -c 'import sys; L=[l.strip() for l in open(sys.argv[1],encoding="utf-8") if l.strip()]; open(sys.argv[2],"w",encoding="utf-8").write("\n".join(reversed(L))+"\n")' "$tmp/fixture-packages.txt" "$tmp/fixture-reversed.txt"
printf 'example.com/m/pkg01\nexample.com/m/pkg02\n' >"$tmp/two-packages.txt"
cat >"$tmp/helper.py" <<'PY'
import json, os, re, sys
def die(e):
    if e: print("; ".join(e)); sys.exit(1)
    print("OK")
def load(p):
    try: return json.load(open(p, encoding="utf-8"))
    except Exception as x: print("invalid JSON (%s): %s" % (p, x)); sys.exit(1)
def partition(a):
    d, n, b, e = load(a[0]), int(a[2]), len(a) > 3 and a[3] == "1.5x", []
    sh = d.get("shards") if isinstance(d, dict) else None
    if not isinstance(d, dict): e.append("not a JSON object")
    elif d.get("total") != n: e.append("total %r != %d" % (d.get("total"), n))
    if not isinstance(sh, list) or len(sh) != n: e.append("shards length != %d" % n)
    sh = sh if isinstance(sh, list) else []
    if [s.get("index") for s in sh if isinstance(s, dict)] != list(range(1, n + 1)): e.append("indices not 1..%d" % n)
    uni = sorted({l.strip() for l in open(a[1], encoding="utf-8") if l.strip()})
    flat, ws = [], []
    for s in sh:
        if not isinstance(s, dict): e.append("shard not an object"); continue
        pk, w = s.get("packages"), s.get("weight")
        if not isinstance(pk, list) or not pk: e.append("shard %r empty/non-list" % s.get("index"))
        pk = pk if isinstance(pk, list) else []
        if isinstance(w, bool) or not isinstance(w, (int, float)): e.append("shard %r weight not numeric" % s.get("index")); w = 0.0
        flat += pk; ws.append(float(w))
    if len(flat) != len(set(flat)): e.append("overlap/duplicate %d vs %d unique" % (len(flat), len(set(flat))))
    if sorted(flat) != uni: e.append("union != input (missing=%r extra=%r)" % (sorted(set(uni) - set(flat))[:3], sorted(set(flat) - set(uni))[:3]))
    if b and ws and max(ws) > 1.5 * sum(ws) / n: e.append("max weight %.3f > bound %.3f" % (max(ws), 1.5 * sum(ws) / n))
    die(e)
def weights(a):
    d, e = load(a[0]), []
    if not isinstance(d, dict): die(["weights top-level is not an object"])
    num = lambda x: not isinstance(x, bool) and isinstance(x, (int, float))
    if isinstance(d.get("version"), bool) or d.get("version") != 1: e.append("version != 1")
    if not num(d.get("default")) or d.get("default") <= 0: e.append("default not numeric > 0")
    w = d.get("weights")
    if not isinstance(w, dict) or not w: e.append("weights not a non-empty object")
    else:
        for k, v in w.items():
            if not isinstance(k, str) or not k.startswith("github.com/bhodgens/meept/"): e.append("bad key %r" % (k,))
            if not num(v) or v <= 0: e.append("bad weight %r: %r" % (k, v))
    if not isinstance(d.get("source"), str) or not d.get("source").strip(): e.append("source missing/empty")
    die(e)
def imports(a):
    ok = {"argparse", "json", "sys", "pathlib", "typing", "os", "io", "collections"}
    bad = []
    for n, line in enumerate(open(a[0], encoding="utf-8"), 1):
        s = line.strip()
        if s.startswith("from ."): bad.append("%d: %s" % (n, s)); continue
        m = re.match(r"from\s+([A-Za-z_][\w.]*)\s+import\b", s)
        if m:
            if m.group(1).split(".")[0] not in ok: bad.append("%d: %s" % (n, s))
        elif re.match(r"import\s+", s):
            for part in s[7:].split(","):
                mod = part.strip().split(" as ")[0].strip().split(".")[0]
                if mod and mod not in ok: bad.append("%d: %s" % (n, s))
    die(["non-stdlib imports: " + ", ".join(bad)] if bad else [])
def stale(a):
    d = load(a[0]); uni = {l.strip() for l in open(a[1], encoding="utf-8") if l.strip()}
    keys = list((d.get("weights") or {}).keys()) if isinstance(d, dict) else []
    bad = sorted(k for k in keys if k not in uni)
    die(["stale weights keys: " + ", ".join(bad)] if bad else [])
def select_agree(a):
    d = load(a[0]); sh = d.get("shards") if isinstance(d, dict) else None
    if not isinstance(sh, list) or len(sh) != 6: die(["partition shards length != 6"])
    bad = []
    for i in range(1, 7):
        pk = sorted(sh[i - 1].get("packages", []))
        sel = sorted(l.strip() for l in open(os.path.join(a[1], "s6-select-%d.txt" % i), encoding="utf-8") if l.strip())
        if sel != pk: bad.append("index %d: select %d pkgs vs partition %d" % (i, len(sel), len(pk)))
    die(bad)
{"partition": partition, "weights": weights, "imports": imports, "stale": stale, "select": select_agree}[sys.argv[1]](sys.argv[2:])
PY
GO_FOUND=0; if command -v go >/dev/null 2>&1; then GO_FOUND=1; fi
E2E_OK=0; UNIT_OK=0; RACE_OK=0; RACE_PATTERNS=""
if [ "$GO_FOUND" = "1" ]; then
    if go list -tags e2e ./e2e/... >"$tmp/e2e.txt" 2>"$tmp/e2e.err"; then E2E_OK=1; fi
    if go list ./... >"$tmp/unit.txt" 2>"$tmp/unit.err"; then UNIT_OK=1; fi
    RACE_PATTERNS="$(sed -n 's/^RACE_PACKAGE_PATTERNS *:= *//p' Makefile 2>/dev/null || true)"
    RACE_PATTERNS="${RACE_PATTERNS%%$'\n'*}"
    # RACE_PACKAGE_PATTERNS is a Go pattern list: intentional word splitting.
    if [ -n "$RACE_PATTERNS" ]; then if go list $RACE_PATTERNS >"$tmp/race.txt" 2>"$tmp/race.err"; then RACE_OK=1; fi; fi
fi

# ---- S1: embedded 12-path fixture, total 3 ---------------------------------
assert_s1() {
    [ -f "$SHARD_PY" ] || { fail S1 "scripts/ci-shard.py missing"; return 0; }
    run_shard_to "$tmp/s1-a.json" partition --total 3 --packages "$tmp/fixture-packages.txt" --weights "$tmp/fixture-weights.json"
    [ "$SHARD_RC" = "0" ] || { fail S1 "partition run 1 exit=$SHARD_RC ($SHARD_ERR)"; return 0; }
    run_shard_to "$tmp/s1-b.json" partition --total 3 --packages "$tmp/fixture-packages.txt" --weights "$tmp/fixture-weights.json"
    [ "$SHARD_RC" = "0" ] || { fail S1 "partition run 2 exit=$SHARD_RC ($SHARD_ERR)"; return 0; }
    cmp -s "$tmp/s1-a.json" "$tmp/s1-b.json" || { fail S1 "output differs across two runs"; return 0; }
    run_shard_to "$tmp/s1-reversed.json" partition --total 3 --packages "$tmp/fixture-reversed.txt" --weights "$tmp/fixture-weights.json"
    [ "$SHARD_RC" = "0" ] || { fail S1 "reversed-input partition exit=$SHARD_RC ($SHARD_ERR)"; return 0; }
    cmp -s "$tmp/s1-a.json" "$tmp/s1-reversed.json" || { fail S1 "output differs on reversed input order"; return 0; }
    local out
    out="$(python3 "$tmp/helper.py" partition "$tmp/s1-a.json" "$tmp/fixture-packages.txt" 3 1.5x 2>&1)" || { fail S1 "fixture check: $(printf '%s' "$out" | tr '\n' ' ')"; return 0; }
    pass S1 "12-path fixture total 3: union==input, disjoint, non-empty, deterministic (repeat+reversed), max weight <= 1.5x(total/3)"
}

# ---- S2: CLI exit codes -----------------------------------------------------
assert_s2() {
    [ -f "$SHARD_PY" ] || { fail S2 "scripts/ci-shard.py missing"; return 0; }
    local e="" p="$tmp/fixture-packages.txt" w="$tmp/fixture-weights.json"
    run_shard_to "$tmp/s2.out" select --total 3 --index 0 --packages "$p" --weights "$w"
    [ "$SHARD_RC" = "2" ] || e="$e; --index 0 exit=$SHARD_RC (want 2)"
    run_shard_to "$tmp/s2.out" select --total 3 --index 4 --packages "$p" --weights "$w"
    [ "$SHARD_RC" = "2" ] || e="$e; --index 4 --total 3 exit=$SHARD_RC (want 2)"
    run_shard_to "$tmp/s2.out" select --total 0 --index 1 --packages "$p" --weights "$w"
    [ "$SHARD_RC" = "2" ] || e="$e; --total 0 exit=$SHARD_RC (want 2)"
    run_shard_to "$tmp/s2.out" select --total 3 --index 1 --weights "$w"
    [ "$SHARD_RC" = "2" ] || e="$e; missing --packages exit=$SHARD_RC (want 2)"
    run_shard_to "$tmp/s2.empty" select --total 6 --index 6 --packages "$tmp/two-packages.txt" --weights "$w"
    [ "$SHARD_RC" = "4" ] || e="$e; empty shard exit=$SHARD_RC (want 4)"
    [ ! -s "$tmp/s2.empty" ] || e="$e; empty shard printed stdout"
    [ -z "$e" ] || { fail S2 "CLI exit codes:$e"; return 0; }
    pass S2 "CLI exit codes: index 0/out-of-range/total 0/missing --packages -> 2; empty shard -> 4 with empty stdout"
}

# ---- S3: real-tree partition per tier ---------------------------------------
TIER_ERRS=""
check_tier() {  # NAME TOTAL PACKAGES_FILE
    local t="$1" n="$2" pk="$3" out
    run_shard_to "$tmp/s3-$t-a.json" partition --total "$n" --packages "$pk" --weights "$WEIGHTS"
    [ "$SHARD_RC" = "0" ] || { TIER_ERRS="${TIER_ERRS:+$TIER_ERRS; }$t partition exit=$SHARD_RC ($SHARD_ERR)"; return 0; }
    run_shard_to "$tmp/s3-$t-b.json" partition --total "$n" --packages "$pk" --weights "$WEIGHTS"
    [ "$SHARD_RC" = "0" ] || { TIER_ERRS="${TIER_ERRS:+$TIER_ERRS; }$t repeat exit=$SHARD_RC ($SHARD_ERR)"; return 0; }
    cmp -s "$tmp/s3-$t-a.json" "$tmp/s3-$t-b.json" || TIER_ERRS="${TIER_ERRS:+$TIER_ERRS; }$t repeat differs"
    out="$(python3 "$tmp/helper.py" partition "$tmp/s3-$t-a.json" "$pk" "$n" 2>&1)" || TIER_ERRS="${TIER_ERRS:+$TIER_ERRS; }$t check: $(printf '%s' "$out" | tr '\n' ' ')"
    return 0
}
assert_s3() {
    if [ "$GO_FOUND" != "1" ]; then
        if [ "$REQUIRE_GO" = "1" ]; then fail S3 "go not on PATH and MEEPT_SELFTEST_REQUIRE_GO=1"; else skip S3 "go not on PATH"; fi
        return 0
    fi
    [ -n "$RACE_PATTERNS" ] || { fail S3 "RACE_PACKAGE_PATTERNS missing from Makefile"; return 0; }
    if [ "$E2E_OK" != "1" ] || [ "$UNIT_OK" != "1" ] || [ "$RACE_OK" != "1" ]; then
        local m=""
        [ "$E2E_OK" = "1" ] || m="$m; e2e: $(tr '\n' ' ' <"$tmp/e2e.err")"
        [ "$UNIT_OK" = "1" ] || m="$m; unit: $(tr '\n' ' ' <"$tmp/unit.err")"
        [ "$RACE_OK" = "1" ] || m="$m; race: $(tr '\n' ' ' <"$tmp/race.err")"
        fail S3 "go list failed:$m"; return 0
    fi
    [ -f "$SHARD_PY" ] || { fail S3 "scripts/ci-shard.py missing"; return 0; }
    [ -f "$WEIGHTS" ] || { fail S3 "scripts/ci-shard-weights.json missing"; return 0; }
    TIER_ERRS=""
    check_tier e2e 6 "$tmp/e2e.txt"; check_tier unit 4 "$tmp/unit.txt"; check_tier race 3 "$tmp/race.txt"
    [ -z "$TIER_ERRS" ] || { fail S3 "$TIER_ERRS"; return 0; }
    cat "$tmp/e2e.txt" "$tmp/unit.txt" "$tmp/race.txt" >"$tmp/union.txt"
    local out
    out="$(python3 "$tmp/helper.py" stale "$WEIGHTS" "$tmp/union.txt" 2>&1)" || { fail S3 "$(printf '%s' "$out" | tr '\n' ' ')"; return 0; }
    pass S3 "real-tree e2e/6 unit/4 race/3: cover, disjoint, non-empty, deterministic; weights keys all in union"
}

# ---- S4: weights schema ------------------------------------------------------
assert_s4() {
    [ -f "$WEIGHTS" ] || { fail S4 "scripts/ci-shard-weights.json missing"; return 0; }
    local out
    out="$(python3 "$tmp/helper.py" weights "$WEIGHTS" 2>&1)" || { fail S4 "weights schema: $(printf '%s' "$out" | tr '\n' ' ')"; return 0; }
    pass S4 "weights schema: valid JSON, version==1, default>0, positive weights with meept prefix, non-empty source"
}

# ---- S5: ci-shard.py hygiene -------------------------------------------------
assert_s5() {
    [ -f "$SHARD_PY" ] || { fail S5 "scripts/ci-shard.py missing"; return 0; }
    local out err=""
    PYTHONPYCACHEPREFIX="$tmp/pycache" python3 -m py_compile "$SHARD_PY" >"$tmp/pyc.out" 2>&1 || err="py_compile failed: $(tr '\n' ' ' <"$tmp/pyc.out")"
    out="$(python3 "$tmp/helper.py" imports "$SHARD_PY" 2>&1)" || err="${err:+$err; }$(printf '%s' "$out" | tr '\n' ' ')"
    [ -z "$err" ] || { fail S5 "hygiene: $err"; return 0; }
    pass S5 "ci-shard.py hygiene: py_compile clean, imports within stdlib allowlist"
}

# ---- S6: select == partition (e2e total 6) -----------------------------------
assert_s6() {
    if [ "$GO_FOUND" != "1" ]; then
        if [ "$REQUIRE_GO" = "1" ]; then fail S6 "go not on PATH and MEEPT_SELFTEST_REQUIRE_GO=1"; else skip S6 "go not on PATH"; fi
        return 0
    fi
    [ -f "$SHARD_PY" ] || { fail S6 "scripts/ci-shard.py missing"; return 0; }
    [ -f "$WEIGHTS" ] || { fail S6 "scripts/ci-shard-weights.json missing"; return 0; }
    [ "$E2E_OK" = "1" ] || { fail S6 "go list -tags e2e ./e2e/... failed: $(tr '\n' ' ' <"$tmp/e2e.err")"; return 0; }
    run_shard_to "$tmp/s6-part.json" partition --total 6 --packages "$tmp/e2e.txt" --weights "$WEIGHTS"
    [ "$SHARD_RC" = "0" ] || { fail S6 "partition exit=$SHARD_RC ($SHARD_ERR)"; return 0; }
    local e="" i=1 out
    while [ "$i" -le 6 ]; do
        run_shard_to "$tmp/s6-select-$i.txt" select --total 6 --index "$i" --packages "$tmp/e2e.txt" --weights "$WEIGHTS"
        [ "$SHARD_RC" = "0" ] || e="${e:+$e; }select --index $i exit=$SHARD_RC ($SHARD_ERR)"
        i=$((i + 1))
    done
    [ -z "$e" ] || { fail S6 "select failed: $e"; return 0; }
    out="$(python3 "$tmp/helper.py" select "$tmp/s6-part.json" "$tmp" 2>&1)" || { fail S6 "select vs partition: $(printf '%s' "$out" | tr '\n' ' ')"; return 0; }
    pass S6 "e2e total 6: select --index I equals partition.shards[I-1].packages sorted for I=1..6"
}
assert_s1
assert_s2
assert_s3
assert_s4
assert_s5
assert_s6
printf 'ci-shard-selftest: passed=%d failed=%d skipped=%d\n' "$PASSED" "$FAILED" "$SKIPPED"
[ "$FAILED" -eq 0 ] || exit 1
exit 0
