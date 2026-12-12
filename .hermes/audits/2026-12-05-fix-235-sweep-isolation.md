# Fix #235 — per-suite isolation for the e2e load-flake family (retry wave)

Date: 2026-12-05 · Owner: fixer subagent · Issue: bhodgens/meept#235

## Mechanism (with file:line evidence)

The flake-retry in `scripts/e2e-affected.sh` re-runs failing suites in a
parallel PASS 2 (cap `RETRY_PARALLEL=2`, `scripts/e2e-affected.sh:269-286`
pre-fix), promising an "isolated re-run" (comment at `:243-244`). Reading the
code against the issue's four candidate mechanisms:

- **(a) retry overlaps PASS 1 later suites — DISPROVEN.** PASS 1 is fully
  serial (`:252-267`): the for-loop completes before any retry job is
  spawned; there is no overlap window.
- **(d) same suite retried concurrently with itself — DISPROVEN.** Each dir
  appears once in `$retry_dirs`; the parallel cap governs DIFFERENT suites
  only.
- **(b) retry inherits daemon-port collisions from a not-yet-reaped suite —
  CONFIRMED.** The e2e harness runs every suite's daemon from a per-process
  scratch bin dir guarded by a DETACHED `/bin/sh` watchdog
  (`e2e/harness/daemon.go:460-486`). The watchdog polls at
  `binReaperPollInterval=2s` (`daemon.go:501`), waits `binReaperGrace=3s`
  after owner exit (`daemon.go:507`), then escalates to SIGKILL after
  `daemonKillGrace=10` seconds (`daemon.go:511`). The old script started the
  retry wave IMMEDIATELY after PASS 1's loop (`:269`), i.e. mid-kill: a
  failed suite's orphaned scratch daemons were still holding loopback ports
  while the retry's daemons tried to bind them.
- **(c) hot shared TMPDIR slows boot past the internal wall — CONFIRMED
  (measured).** The harness sandbox, daemon Unix socket, and CLI scratch all
  live under `$TMPDIR` (`e2e/harness/daemon.go:213-215`,
  `os.MkdirTemp("", "meept-e2e-*")`). On this host right now:
  **37 `meept-e2e-*` dirs, 21G** in `/var/folders/.../T` (issue reports
  55+ / 20G). A retry inheriting the same hot scratch boots its sandbox
  against the identical directory pressure that failed PASS 1 — so a load
  flake "fails twice" and blocks, exactly as the issue describes.

Combined mechanism: the retry was isolated from CPU contention (parallel cap)
but NOT from the two host-level residues a failing PASS 1 leaves behind:
in-flight reaper kills on the ports it needs, and the shared scratch dir its
sandbox must boot inside.

## Fix (gate-infrastructure, no test-file or production-.go changes)

`scripts/e2e-affected.sh` — before the retry wave spawns:

1. **Bounded settle delay**: `RETRY_SETTLE_SECS` (named constant, default 5,
   env `MEEPT_E2E_RETRY_SETTLE_SECS`) — chosen > `binReaperPollInterval +
   binReaperGrace` (2s+3s) so PASS 1's watchdogs finish releasing ports.
2. **Fresh isolated TMPDIR**: unless `MEEPT_E2E_RETRY_ISOLATED_TMPDIR=0`, a
   new `e2e-affected-retry-tmp.XXXXXX` dir is minted and exported as
   `TMPDIR` inside each retry subshell, so the retry's `go test` AND every
   daemon/CLI subprocess it spawns inherit empty scratch. The dir is reaped
   by the script's EXIT trap.

Both knobs are documented in the script header and in a new "Retry isolation
(issue #235)" section of `.githooks/README.md` (after the flake-retry
paragraph).

## Selftest pin + red-proof

`scripts/gates-speedup-selftest.sh` [3] extended:

- `flake_retry_recovers` — now additionally asserts the
  `RETRY(isolation): settling` and `retry wave TMPDIR=...` markers.
- `retry_isolation_fresh_tmpdir` (new) — proves: retry runner (a stub via
  `MEEPT_E2E_GO_TEST_CMD`, reporting its inherited TMPDIR through
  `STUB_TMPFILE` because retry stdout goes to the per-suite log file) saw
  EXACTLY the isolated dir (not the ambient one, trailing-slash-normalized
  for macOS); settle wall >= the override (1s); the dir is reaped by the
  EXIT trap.
- `retry_isolation_optout_ambient_tmpdir` (new) — with
  `MEEPT_E2E_RETRY_ISOLATED_TMPDIR=0`: no isolated dir minted, settle still
  applies, runner sees the ambient TMPDIR (proves the dir in [3b] comes from
  the script's new logic, not the stub/env — the red-proof partner).

**Red-proof**: with `scripts/e2e-affected.sh` reverted to HEAD
(`git show HEAD:...`), the selftest fails 3/27 (`flake_retry_recovers`,
`retry_isolation_fresh_tmpdir`, `retry_isolation_optout_ambient_tmpdir`);
with the fix restored: **27/27 OK**. The pins are non-vacuous.

## Validation

1. `bash -n scripts/e2e-affected.sh` and
   `bash -n scripts/gates-speedup-selftest.sh` — pass.
2. `bash scripts/gates-speedup-selftest.sh` — **27/27 OK** (was 24/27
   against the reverted script).
3. Spot-run of a previously-flaky suite in isolation:
   `go test -tags e2e -count=1 -run TestT5_StructuredScanBlockAllow
   ./e2e/suites/inter-agent-coord/` — **ok 64.1s** (green, well inside the
   widened window). Full sweep NOT run, per instructions.

## Commits

See `git log --oneline -3` at tip; explicit-path commits only, no
`--no-verify`, no stash.

- `scripts/e2e-affected.sh` — settle delay + fresh isolated retry TMPDIR
- `scripts/gates-speedup-selftest.sh` — isolation pins + red-proof partners
- `.githooks/README.md` — Retry isolation (issue #235) section

## Not done / out of scope

- The harness's in-repo stale-scratch sweep (`binSweepAge=24h`) already
  cleans old `meept-e2e-*` dirs eventually; shrinking that floor is a
  harness change (production .go — out of scope for this fixer).
- Suites sharing a daemon port RANGE during the serial PASS 1 (issue item 1)
  is a manifest-level concern, untouched here.
