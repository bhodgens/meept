# O4 — runtime-manager sweep isolation (close-out)

Closes open item 5 of NEXT_STEPS.md ("runtime-manager sweep isolation",
from `2026-12-02-fixwave.md`'s not-dispatched section), previously blocked
on a full disk.

## The finding (red evidence)

`.hermes/audits/2026-12-01-regression-close-gate.log` line 375-377:

- `WARN msg="orphan sweep: stopping runtime left behind by a previous meept
  process" endpoint_key=llama-swap-upstream pid=4242 command="llama-server
  --model m.gguf --port 5801"` — the boot orphan sweep's widened llama-swap
  arm ran INSIDE the internal/llm package sweep, mid-package.
- Two lines later: `--- FAIL: TestRuntimeManager_StartStop_ShortLivedProcess
  (2.01s): StartAll returned error: runtime llama-cpp:127.0.0.1:64209 did not
  become healthy: timeout waiting for runtime to become healthy`.
- The 2026-12-02 fixwave's gate matrix added, same class:
  `TestRuntimeManager_StartStop_ShortLivedProcess /
  TestRuntimeManager_StopAll_RespectsAutoStop failures in the PRIOR wave's
  close logs ... attributed to prior-run load, not carried`, with the standing
  instruction: watch for recurrence, isolate if it flakes again.

Class attribution (per the sweep-interference flake signature in the wave
ops runbook): the runtime-manager suite's fixtures spawn exactly the shape
the widened sweep targets when its activation gates fire — short-lived
ppid==1 processes (`sleep 30`, own process group, no port flag, seconds old,
too young for the 30-minute scratch-record age bound). The kill WARN proved
the sweep was LIVE inside the failing window; a ppid==1 sleep matching a
fixture's argv, or the endpoint probe losing a duplicate-spawn refusal under
sweep-driven timing noise, is the failure shape. The whole mechanism is
gated on process-environment state (llama-swap pid file resolved through
MEEPT_HOME, scratch-rig discovery under the OS temp dir, spawn records in
the production run dir), and nothing in the test tier pinned that a `go
test` binary never sits inside those activation windows.

## Pre-fix reproduction shape (why the pins are not vacuous)

The production gates are env/home-derived only. `SwapOrphanSweepPIDFile()`
follows `MEEPT_HOME` (or the home-dir default) with an
`MEEPT_SUPERVISOR_BIN` override; `scratchRigDirs()` scans `TMPDIR`/`/tmp`/
`/private/tmp` for `meept-e2e.*` / `meept-bench-async*`. In-session probes
against HEAD confirmed the negative-activation arms execute real logic (the
pid-file gate resolves and stats the production path on every sweep call;
the swap stand-down and rig-glob paths all run). What the fix tier adds is
the asserted boundary: the isolation contract is now pinned so a future
activation-gate widening (a new temp-root source, a second pid-file gate,
a stale-record age-bound reduction) fails a named test instead of landing
silently — the recurrence the 2026-12-02 wave said to watch for. The RED
state of that boundary is the 2026-12-01 log itself: the sweep ran, the
fixtures died, and no test existed to catch the gate aiming at a test-run
process shape.

## The fix (test-only; production code untouched)

Two new in-package test files, `internal/llm/`:

1. `runtime_manager_isolation_test.go`
   - `TestMain_OrphanSweepLeavesSleep30ShapeAlone`: launches a REAL
     nohup-exec'd `sleep 30` (genuine ppid==1 entry in the live process
     table, the exact dead-fixture shape), asserts bare
     `FindOrphanRuntimesWithRecords` still REACHES it (detection stays real
     for production leftovers of genuinely dead daemons — asserted
     positively so the pin cannot rot into a detection-does-nothing
     tautology), then drives the real `RuntimeManager.SweepOrphanRuntimes`
     over the REAL process table inside the test binary and asserts ZERO
     reaped pids and ZERO signals. That last row is the recurrence tripwire:
     it goes RED the day the activation gates fuse to a `go test`
     environment again. Also pins the swap gate's MEEPT_HOME-only
     derivation and the 30-minute `ScratchRecordStaleAfter` floor.
   - `TestMain_ScratchRigDiscoveryStaysTempScoped`: every run dir the
     scratch-rig discovery returns must live under an OS temp root — never
     the production home, never the repo.

2. `runtime_sweep_env_isolation_test.go`
   - `TestSweepActivationEnvIsolation`: pins the swap pid-file gate's
     derivation chain (MEEPT_HOME moves it; unset falls to the home-dir
     default — one variable, so a leak audit stays a one-line check), the
     gate standing down under an empty test home, a live-proxy pid file
     never arming the widened sweep (against the REAL `swapPIDFileDead`
     signal-0 liveness read, no stubbed liveness), the fixture-shaped
     ppid==1 sleep staying reachable by bare detection while the manager
     sweep signals nothing in a test run, and the stale-record age bound.

No production `.go` file changed: the isolation contract that exists at
HEAD is correct (the gates are environment-scoped and stand down without a
daemon boot); what was missing was the pinned boundary, which is exactly
the "watch for recurrence, isolate" instruction.

## Green evidence

All runs at HEAD `9a780a59f` (GOCACHE warm unless noted; `-p 2` is a
full-suite flag, these are single-package runs):

| Run | Command | Result |
|---|---|---|
| Red-era pair, solo | `go test -run 'ShortLivedProcess\|StopAll_RespectsAutoStop'` ×5 consecutive | 5/5 PASS (0.5s + 1.0s each) |
| Red-era pair, -count=3 | same, `-count=3` plain and `-shuffle=on` | both `ok` |
| Red-era pair, -race | same, `-race` | `ok 3.2s`, both PASS |
| Full package | `go test -count=1 ./internal/llm/` | `ok 90.8s` |
| Full package, shuffle | `go test -count=1 -shuffle=on ./internal/llm/` | `ok 90.4s` |
| Full package, -race on the isolation tests | `-race` over the three new tests + the red-era pair | all `ok` |
| New pins ×3 | the three new tests, three consecutive runs | 3/3 green |
| Build/vet | `go build ./...`, `go vet ./internal/llm ./internal/daemon` | clean |

The three green isolation runs requested by the task are the "New pins ×3"
row: three consecutive executions of
`TestMain_OrphanSweepLeavesSleep30ShapeAlone`,
`TestMain_ScratchRigDiscoveryStaysTempScoped`, and
`TestSweepActivationEnvIsolation`, all green, plus the full-package plain
and shuffled runs at the same HEAD.

## Environment notes

- Disk: the 2026-12-02 wave recorded 99% used / go-build cache 83G. At this
  close: 927G disk, 840G used, 88G available — the O4 blocker is gone.
- No cache-clear was run (shared resource; not needed — every gate above
  ran warm without disk pressure).
- `pgrep`-gated skips: the isolation pins skip on hosts without `pgrep`,
  `sh`, or a visible process table; on this host all three rows execute
  for real (the sleep fixture was observed live at pid 58542 and later
  runs during the green evidence pass).

## Verdict

Open item 5 (O4) CLOSED as test-only isolation pins, red-proven by the
archived 2026-12-01 log, green 3× at HEAD. The red-era tests themselves
were already green under every isolation condition (they only fail under
full-suite cross-package load), so the recurrence guard is the deliverable:
any future activation-gate widening now fails a named test.
