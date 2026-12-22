# sysutil

<!-- What problem does it solve? -->

Process-liveness helpers shared by the daemon, the CLI and the e2e
harness. A bare `Signal(syscall.Signal(0))` probe also succeeds on a
zombie (a spawned-but-unreaped child), so wait loops read a dead process
as alive for the whole poll deadline (issue #267).

## Behavior

`PIDAlive(pid)` and `ProcessAlive(p *os.Process)` pair the signal-0
probe with a process-table state check (`ps -o stat=`): a `Z` state or a
missing pid reports dead. Procfs-free; works on macOS and Linux.

## Configuration

None. Pure helpers, no config surface.

## Edge Cases

- `pid <= 0` reports dead.
- A foreign pid (not our child) reports by the same probe; the ps check
  is still the zombie signal.
- e2e suites should prefer `harness.PIDAlive`, which wraps this check.
