#!/bin/bash
# Foundation tree integration gates. Run from the mcf worktree root.
# Each check echoes PASS/FAIL + evidence; exit code = number of failures.
set -u
export TMPDIR=/tmp GOTMPDIR=/tmp
R=0
echo "== 1. make build =="
make build >/tmp/int-build.log 2>&1 && { echo PASS; } || { echo FAIL; tail -5 /tmp/int-build.log; R=$((R+1)); }

echo "== 2. e2e suites, plain tags (all four gates green) =="
for s in mission-cost mission-goals mission-reopen mission-wiring; do
  if go test -tags e2e ./e2e/suites/$s -count=1 >/tmp/int-$s.log 2>&1; then
    echo "PASS $s"
  else
    echo "FAIL $s"; tail -8 /tmp/int-$s.log; R=$((R+1))
  fi
done

echo "== 3. pitfall-49 caller grep =="
HITS=$(grep -rn 'ExecuteWithRetry\|recordRetryError\|RecordError(' internal/llm internal/agent --include='*.go' | grep -v '_test.go' | grep -v 'func ' | wc -l | tr -d ' ')
CS=$(grep -rn 'TopicCompressSaved\|compress.saved' internal/agent --include='*.go' | grep -v '_test.go' | wc -l | tr -d ' ')
RT=$(grep -rn 'ExecuteWithRetry' internal/agent --include='*.go' | grep -v '_test.go' | wc -l | tr -d ' ')
echo "retry-callers:$RT compress-pubs:$CS record-error-sites:$HITS"
[ "$RT" -ge 1 ] && [ "$CS" -ge 1 ] && [ "$HITS" -ge 1 ] && echo PASS || { echo FAIL; R=$((R+1)); }

echo "== 4. residual pending tags (expect NONE after lifts) =="
# Only actual build directives count; prose mentions in doc comments are fine.
if grep -rn '^//go:build.*pending' e2e/suites/ internal/ 2>/dev/null | grep -v 'e2e/suites/scratch' | head -5 | grep -q .; then
  echo "FAIL residual tags:"; grep -rn '^//go:build.*pending' e2e/suites/ internal/ 2>/dev/null | grep -v 'e2e/suites/scratch'; R=$((R+1))
else
  echo PASS
fi

echo "== 5. manifest statuses =="
python3 - <<'PY'
import json
m=json.load(open('e2e/manifest.json'))
bad=[s['name'] for s in m['suites'] if s['name'].startswith('mission-') and s.get('status')!='implemented']
print('FAIL' if bad else 'PASS', bad or 'all mission-* implemented')
PY

echo "== RESULT: $R failure(s) =="
exit $R
