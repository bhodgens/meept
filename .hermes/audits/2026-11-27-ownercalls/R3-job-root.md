# R3 — Owner ruling 3b: job-level SessionRoot + execution-time fence wiring

Status: **LANDED** — three concern-split commits, all gates green, integration
pins through the REAL daemon boot. Branch main, HEAD at landing: 9eec24651.

## Commits

| Commit | Concern | Files |
|---|---|---|
| `cc590b659` | (a) scheduler: SessionRoot field + persistence + FenceFactory arming | `internal/scheduler/jobs.go`, `internal/scheduler/session_root_pins_test.go` |
| `fdea8c095` | (b) creation-side stamping | `internal/tools/builtin/tool_schedule_create.go`, `tool_cron_create.go`, `session_root_stamp_pins_test.go` |
| `9eec24651` | (c+d) daemon FenceFactory closure + integration pins | `internal/daemon/components.go`, `internal/daemon/r3b_job_session_fence_pins_test.go` |

## What landed

### (a) Scheduler (`cc590b659`)

- `ShellJobConfig.SessionRoot` (`json:"session_root,omitempty"`): the creating
  session's resolved working directory, persisted with the row. Empty on every
  pre-existing row = legacy posture byte-identical.
- `JobDependencies.FenceFactory func(sessionRoot string) JobFence` (the F15
  handoff item 1): consulted by `NewShellJobWithDeps` ONLY when `deps.Fence`
  is nil and the row carries a non-empty `SessionRoot`. A non-nil mint arms
  BOTH the job's fence and its `fenceRoot` — the judged root AND the `cmd.Dir`
  spawn root (c25b3d1ec's `effectiveWorkDir` posture). Precedence: fixed
  `Fence` wins over the factory; nil mint (fence-disabled boot) keeps legacy;
  whitespace-only root is refused.
- Recovery rides for free: `loadPersistedJobs → createJob → CreateJobWithDeps
  → NewShellJobWithDeps`, so restored rows arm identically with no separate
  wiring (F15 handoff item 4 — verified by the daemon pin).
- Pins (`session_root_pins_test.go`): factory arms from the persisted root and
  the child spawns IN it; `session_root` JSON key round-trips the real Store;
  empty SessionRoot = factory never consulted + caller-CWD execution;
  nil-mint = unfenced; fixed Fence wins.

### (b) Creation tools (`fdea8c095`)

- Both tools stamp `tools.WorkingDirFromContext(ctx)` — the creator's
  session-bound working directory, the SAME context-injected source the
  creation-time fence arm resolves (06fb3b657) — into
  `ShellJobConfig.SessionRoot`. cron_create has no working_dir schema key, so
  the injected turn dir IS the root. Sessionless caller stamps empty (legacy).
- Pins: both tools' persisted rows carry the creator's root (read back through
  the real scheduler store); sessionless creation stamps empty.

### (c+d) Daemon (`9eec24651`)

- components.go scheduler block (~:5373): when `cfg.Security.FenceEnabled`,
  `jobDeps.FenceFactory` chains a closure minting
  `agent.NewSessionFenceStage(sessionRoot, cfg.Security.FenceAllowRead, false,
  "", logger)` — the same per-session stage the chat/dispatch lanes use, jail
  semantics included. Empty-session-id mint: scheduler-fired children get no
  session scratch root. Fence-disabled boot: factory unset, legacy posture.
- Integration pins (`r3b_job_session_fence_pins_test.go`) — through the REAL
  boot (`NewComponents` with fence_enabled + Scheduler.Enabled,
  `Components.Start`, the `ScheduleConfig` creation path, `RunNow`, the
  settled result lane):
  - out-of-root command (`cat /etc/hosts`) settles FAILED with the
    "session fence" identity, child NOT spawned (F15's daemon-lane pin);
  - pre-existing row (empty SessionRoot) stays legacy-unfenced through the
    same wired boot: succeeds in the caller CWD.

## Editable-later note (per ruling: noted, not built)

Job tools (job_status / job_* family) may later edit a row's SessionRoot via
`sched.Store().Update(cfg)`. No trivial amendment path exists today: job
tools resolve jobs by handle through the result lane, and the in-memory
`*ShellJob` built at creation (or recovery) holds its armed `jobFence`/
`fenceRoot` — a store-only edit would NOT re-arm live jobs, so a correct
path needs store-update + job-rebuild (Unschedule+ScheduleConfig) in one
operation. Deferred as future work; the ruling explicitly scoped it out.

## Shared-tree incidents (both resolved)

1. First landing of (a) swept two sibling-staged files (`config/meept.json5`,
   `internal/config/schema.go` — owner ruling 2a content) through the index:
   a sibling staged into the shared index between my `git add` and the hook's
   commit. Repair per the F15 precedent: `git reset --soft HEAD^` on my own
   tip, `git restore --staged` the sibling files (left as their working-tree
   modifications), re-commit with explicit pathspec. Their content was never
   lost — verified still present as worktree modifications after repair, and
   the sibling lane landed them later themselves (visible in history).
2. Multiple index.lock / HEAD-race retries (sibling lanes actively landing);
   every final commit verified via `git show --name-only` to contain ONLY the
   owned paths.

## Gates at final state

- `go test -count=1 ./internal/scheduler/ ./internal/daemon/ ./internal/tools/`
  — all ok (22s / 44s / 0.3s). One transient daemon test-package breakage
  mid-wave was a sibling's in-flight edit (contact_two_client_pins_test.go +
  their two-client wiring), not mine; it went green after they settled.
- go build / go vet / gofmt clean on all touched packages.
- Pre-commit hook suite (22 checks incl. deadcode gate, agents-check, gosec)
  green on all three commits.
- No edits to `internal/security/*`, `pkg/security/*`, `internal/agent/*`
  (NewSessionFenceStage consumed as-is, per ownership).
