#!/usr/bin/env bash
# utf8-audit-selftest.sh - gate test for scripts/audit-utf8-byte-arithmetic.py.
# Assertions U1..U5 are frozen in master.md (docs/plans/20261230-ci-immediate-wins, ### C5).
# Asserts on exit codes only (plus the literal [OK] marker for U1); runs all
# assertions before exiting and exits non-zero iff any assertion failed.
set -euo pipefail
cd "$(dirname "$0")/.."

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

AUDIT="scripts/audit-utf8-byte-arithmetic.py"
fail=0
pass() { echo "PASS: $1 $2"; }
bad()  { echo "FAIL: $1 $2"; fail=1; }

# run_audit [path] - run the audit, capture combined output and exit code
# without tripping `set -e`; results land in RUN_RC / RUN_OUT.
run_audit() {
  local out rc
  set +e
  if [ "$#" -gt 0 ] && [ -n "${1:-}" ]; then
    out="$(python3 "$AUDIT" "$1" 2>&1)"
    rc=$?
  else
    out="$(python3 "$AUDIT" 2>&1)"
    rc=$?
  fi
  set -e
  RUN_RC="$rc"
  RUN_OUT="$out"
}

# ---- U1: repo-root scan is clean (exit 0 + [OK]) ---------------------------
run_audit
if [ "$RUN_RC" -eq 0 ] && printf '%s\n' "$RUN_OUT" | grep -q '\[OK\]'; then
  pass U1 "audit on repo root exits 0 with [OK]"
else
  bad U1 "audit on repo root: exit=$RUN_RC, expected exit 0 and [OK] on stdout"
fi

# ---- U2: genuine byte arithmetic is still red ------------------------------
cat >"$tmp/u2.go" <<'EOF'
package fixture

func toLowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c = c + 'a' - 'A'
	}
	return c
}
EOF
run_audit "$tmp/u2.go"
if [ "$RUN_RC" -eq 1 ]; then
  pass U2 "byte-arithmetic fixture exits 1"
else
  bad U2 "byte-arithmetic fixture: exit=$RUN_RC, expected 1"
fi

# ---- U3: pure identifier range check is green (clean _isIdentStart shape) --
cat >"$tmp/u3.dart" <<'EOF'
bool _isIdentStart(String c) {
  final code = c.codeUnitAt(0);
  return (code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A);
}
EOF
run_audit "$tmp/u3.dart"
if [ "$RUN_RC" -eq 0 ]; then
  pass U3 "clean identifier range-check fixture exits 0"
else
  bad U3 "clean identifier range-check fixture: exit=$RUN_RC, expected 0"
fi

# ---- U4: range check plus arithmetic evidence is red -----------------------
cat >"$tmp/u4.c" <<'EOF'
int lower(int code) {
    if (code >= 0x41 && code <= 0x5A) {
        return code | 0x20;
    }
    return code;
}
EOF
run_audit "$tmp/u4.c"
if [ "$RUN_RC" -eq 1 ]; then
  pass U4 "range-check + arithmetic-evidence fixture exits 1"
else
  bad U4 "range-check + arithmetic-evidence fixture: exit=$RUN_RC, expected 1"
fi

# ---- U5: range check inside a case-conversion-named function is red --------
cat >"$tmp/u5.go" <<'EOF'
package fixture

func toLowerAscii(c byte) byte {
	code := int(c)
	if code >= 0x41 && code <= 0x5A {
		return c
	}
	return c
}
EOF
run_audit "$tmp/u5.go"
if [ "$RUN_RC" -eq 1 ]; then
  pass U5 "range-check in toLowerAscii-named function (no arithmetic) exits 1"
else
  bad U5 "range-check in toLowerAscii-named function: exit=$RUN_RC, expected 1"
fi

exit "$fail"
