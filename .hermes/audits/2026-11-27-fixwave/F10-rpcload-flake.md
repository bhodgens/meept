# F10 — TestRPCLoadTest bind→listen dial flake (fix wave 2026-11-27)

## Finding (bughunt L19)

`TestRPCLoadTest` (internal/daemon/daemon_test.go) waited for the RPC socket
FILE to exist via `os.Stat`, then dialed. `net.Listen` creates the unix socket
file at bind, before listen; a dial in that gap gets `connection refused`.
Under full-suite load 11 of the 20 worker dials landed in the gap
(220 = 11 × 20 ping failures recorded 2026-11-27).

## Fix — commit 7c1fcfe0 (test-only, 1 file, +18/−4)

Mirrors 1d52b8f8 ("fix(daemon): retry fake-child dial across the
bind/listen gap") exactly:

- Removed the file-existence wait as the readiness signal; kept the existing
  2s deadline budget but spent it on the DIAL, not the stat.
- Each of the 20 workers retries `net.Dial("unix", cfg.SocketPath)` with a
  5ms backoff until the listener accepts or the 2s dial deadline passes; a
  still-refused dial after the deadline records the old per-worker failure
  (`failCount.Add(numRequests/concurrency)`), same as before.
- Ping loop, counts, and the throughput assertion are byte-unchanged — no
  assertion weakened.

Scope: `internal/daemon/daemon_test.go` only (TestRPCLoadTest dial loop).
No production file or other test touched.

## Gates

Note: the shared tree carried mid-flight sibling edits while this ran; two
early gate attempts failed on sibling build breakage (transient — other
lanes' in-progress edits), not on this change. Final gates, all green:

- `go test -count=1 -run TestRPCLoadTest ./internal/daemon/` ×3 consecutive:
  PASS (ok ~1.1s / 2.0s / 1.6s)
- `go test -count=1 ./internal/daemon/` full package: PASS (71.1s, ok)
- gofmt clean; pre-commit hook suite (22 checks) passed on commit, no
  --no-verify.

## Observation (unacted)

`git status` at handoff still shows ~30 modified/untracked paths from sibling
lanes (sms, llm, metrics, rpc, agent). Untouched per shared-tree rules;
committed `-- internal/daemon/daemon_test.go` path-limited so only the owned
file landed.
