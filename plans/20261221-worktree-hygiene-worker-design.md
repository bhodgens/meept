# Hygiene Worker Design (Option C) — Dedicated Scheduled Reconciler

> Status: DESIGN SPECIFICATION. This doc seeds a FUTURE plan tree (ruling 2c
> of plans/20261221-worktree-hygiene/master.md). It contains no code and
> changes no behavior. Every anchor is either grep-verified against the
> worktree at time of writing or explicitly marked **[PROPOSAL]** (a contract
> of THIS doc that the future tree must implement).

## Meta

- **Seed:** plans/20261221-worktree-hygiene/08-worker-design.md (leaf of tree
  `20261221-worktree-hygiene`), Option C section of
  plans/20261221-worktree-hygiene-enforcement.md.
- **Extends (never redefines):** [C1] hygiene config block, [C4] audit
  classes, [C5] prune predicate — all in
  plans/20261221-worktree-hygiene/master.md. Where this doc names a class,
  predicate, or config key, the master contract is authoritative; this doc
  only says how the worker CONSUMES it.
- **Sibling docs:** this file lives OUTSIDE the tree directory on purpose
  (the structural checker treats every .md inside the tree dir as a leaf).

---

## 1. What the worker is

A single daemon-owned subsystem (one goroutine, not a spawned process) whose
only job is repo hygiene: on a schedule and at defined lifecycle points it

1. audits the linked worktrees of each configured project root — the same
   violation classes as [C4]: `merged-present`, `stale`, `dirty-merged`,
   `live-merged`;
2. prunes only what the [C5] predicate admits (merged + clean + not-live +
   gate satisfied) — everything else is reported, never touched;
3. reclaims stale scratch entries under the configured scratch roots, using
   the age / liveness / protected classification absorbed from
   `scripts/meept-tmp-audit.py` (see §5);
4. publishes what it did and, more importantly, what it REFUSED to do, to a
   bus topic, an RPC status row, and a TUI panel row (§6).

Pattern precedent: `internal/selfimprove` — a scheduled, config-gated,
status-publishing controller with a circuit breaker. The worker copies that
shape, not that package (it must NOT import selfimprove; see §8 non-goals).

---

## 2. [W1] Worker config block — extension of [C1], frozen

**[PROPOSAL]** (the [C1] block itself is frozen in master.md; this sub-block
is this doc's contract for the future tree):

```go
// internal/config/schema_hygiene.go — EXTENDS HygieneConfig from [C1].
// JSON5: "hygiene": { "worker": { ... } }. NO new top-level config key.
type HygieneWorkerConfig struct {
    Enabled                bool   `json:"enabled"                  json5:"enabled"`
    Interval               string `json:"interval"                 json5:"interval"`       // Go duration, min 15m
    RunOnStart             bool   `json:"run_on_start"             json5:"run_on_start"`
    ScratchPrune           bool   `json:"scratch_prune"            json5:"scratch_prune"`  // master delete switch for scratch
    MaxConsecutiveFailures int    `json:"max_consecutive_failures" json5:"max_consecutive_failures"`
    ProtectedFragments     []string `json:"protected_fragments"    json5:"protected_fragments"`
}
```

Field on `HygieneConfig`: `Worker HygieneWorkerConfig \`json:"worker" ...\``
([PROPOSAL]; `HygieneConfig` itself is [C1]'s, untouched).

Defaults (ships with `Enabled: false` — opt-in, matching the repo's
opt-in-defaults posture, docs/agents/opt-in-defaults.md):

| Field | Default | Rationale |
|---|---|---|
| `enabled` | `false` | destructive-capable subsystem is never on silently |
| `interval` | `"6h"` | reconcile cadence; floor 15m, ceil 24h at validation |
| `run_on_start` | `true` | cheap when disabled-deletion; startup audit is report-heavy by design |
| `scratch_prune` | `false` | fail-closed: scratch DELETION needs two switches (`enabled` AND `scratch_prune`); reporting always runs |
| `max_consecutive_failures` | `3` | circuit breaker threshold (§7) |
| `protected_fragments` | `["meept-head-check"]` | seed of the protected-name classifier; suffixes `.log`/`.txt` stay hardcoded-protected (scripts/meept-tmp-audit.py:23-24) |

Validation: `interval` must parse as a Go duration within [15m, 24h];
`max_consecutive_failures >= 1`; `protected_fragments` entries non-empty.
Worktree pruning is gated by the EXISTING [C1] key
`prune_merged_worktrees` (plus the [C5] `--apply`-equivalent below) — the
worker adds NO second worktree-prune switch.

---

## 3. [W2] Reconcile cycle — trigger points, frozen

The worker runs its reconcile cycle at exactly three trigger points:

1. **Interval tick.** A `time.Ticker` armed at `hygiene.worker.interval`
   when the daemon starts (if `enabled`). One cycle per tick, never
   overlapping (§4 single-flight).
2. **Post-merge-back.** **[PROPOSAL]** the worktree teardown path publishes
   an internal bus event `worktree.merged_back` (payload: project path,
   worktree path) when a worktree is closed/merged back — the natural
   producer is the workspace Manager `Close` path
   (internal/workspace/manager.go:342, grep-verified) and/or the phase
   worktree provisioner's merge-back
   (internal/daemon/phase_worktree.go:29, grep-verified). The worker
   subscribes and schedules an immediate cycle (coalesced: a cycle already
   running absorbs the trigger; triggers arriving DURING a cycle are
   collapsed to one follow-up, not queued per event).
3. **Daemon startup.** After components start and after the startup orphan
   sweep (internal/daemon/AGENTS.md ordering: sweep before spawn — the
   worker never spawns children, but it must not race the sweep either;
   first cycle waits for `StartupOrphanSweep` completion), when
   `run_on_start` is true.

Cycle order is fixed: worktree audit → worktree prune (gated) → scratch
reclamation (gated) → status publish. One cycle = one status publication
(§6), even if every stage is a no-op.

---

## 4. [W3] Safety posture — fail-closed destructive subset, frozen

The controlling rule, from the research doc: *automatic deletion is
destructive; every destructive action is fail-closed; anything ambiguous is
report-only.* Concretely:

### Worktree pruning

The worker prunes a worktree ONLY when the [C5] predicate holds in full, and
ONLY when the [C1] gate `hygiene.prune_merged_worktrees` is true. There is
no worker-side `--apply` bypass: `enabled=false` or
`prune_merged_worktrees=false` means audit-only, forever.

The report-only classes are report-only **in every mode, permanently**:

- `dirty-merged` (HEAD merged, `git status --porcelain` non-empty) — NEVER
  auto-pruned. Uncommitted work in a merged worktree is someone's unsaved
  decision, not hygiene debt.
- `live-merged` (a process holds cwd inside) — NEVER auto-pruned, and the
  liveness check re-runs immediately before any removal, not at audit time
  (a "clean by git" tree may host a running build).

Any check error (git fails, stat fails, permission denied) makes that
worktree REPORT-ONLY for this cycle — fail-closed means an errored check is
treated as unsafe, never as pass.

After any removal the worker performs the [C5] tail steps:
`git worktree prune` then `git branch -d` (never `-D`).

### Scratch reclamation

Classification is absorbed verbatim from `collect()`
(scripts/meept-tmp-audit.py:82-120, grep-verified): per entry, age via
`st_mtime` (`age_days`), liveness via the running-command-lines scan
(`live`), protected via name fragment/suffix (`protected` at :104); an
entry is eligible only when `age >= ScratchMaxAgeDays && !live &&
!protected` (the script's `eligible` computation at :116, with the age
threshold from [C1] `scratch_max_age_days` replacing the script's constant
`MIN_AGE_DAYS`). Deletion additionally requires BOTH `hygiene.worker.enabled`
AND `hygiene.worker.scratch_prune` ([W1]). Live and protected entries are
listed in status output forever, never deleted. Symlinks are never followed
(`os.lstat` semantics as the script does); a symlink entry is reported, and
only the link itself — never the target — is a deletion candidate.

### Roots are closed

The worker deletes ONLY under roots configured in [C1]:
`worktree_root` (or the per-project default `<project>/.git-worktrees`),
`scratch_roots`, `big_scratch_root`, and the derived per-project
`.scratch`/override path ([C2] resolution). A candidate path that resolves
outside every configured root is dropped with a Warn — this is a
bug-indicator, not a judgment call.

### Single-flight

**[PROPOSAL]** one hygiene run at a time across ALL entry points (worker
tick, post-merge-back trigger, manual `meept worktree prune --apply` in
another process):

- In-daemon: `sync.Mutex` TryLock; a trigger arriving mid-cycle collapses
  into one follow-up (§3).
- Cross-process: an advisory lock file `<MEEPT_HOME>/hygiene.lock`
  (pid + timestamp) taken before any destructive stage by BOTH the worker
  and the CLI prune command. Lock unavailable → skip the destructive stage
  this cycle, report `skipped: lock-held`, stay report-only. The lock is
  advisory and stale-detectable (pid liveness check before honoring), never
  a correctness primitive — the [C5] re-verification immediately before
  each removal remains the actual safety boundary.

---

## 5. [W4] Scratch classifier — absorbed, frozen semantics

The future tree ports `collect()`'s classification (not its I/O) into the
worker package as the single scratch-entry classifier, preserving:

| Class | Source anchor | Semantics (frozen) |
|---|---|---|
| age | scripts/meept-tmp-audit.py:100 (`age_days`) | `mtime`-based days; threshold = [C1] `scratch_max_age_days` |
| liveness | scripts/meept-tmp-audit.py:103 (`live`) | absolute path appears in any live process command line |
| protected | scripts/meept-tmp-audit.py:104 | name contains a `protected_fragments` entry OR ends in `.log`/`.txt` |
| eligible | scripts/meept-tmp-audit.py:116 | `age ≥ threshold && !live && !protected` (plus the [W1] deletion switches) |

Glob scope: the script's `PATTERN` (scripts/meept-tmp-audit.py:21) is
`/tmp/meept*`; the worker instead enumerates the [C1]-configured roots
(`scratch_roots`, `big_scratch_root`, derived `.scratch`) — `/tmp` itself is
NOT a configured root and is only swept if the operator lists it in
`scratch_roots` explicitly. Protected-name defaults come from [W1].

---

## 6. [W5] Status surface — bus + RPC + TUI, frozen shapes

Mirrors the selfimprove controller's publishing pattern
(internal/selfimprove/controller.go:25 `statusTopic`, :780-791
`bus.Publish` of a structured status message, :656-675 `GetStatus`,
grep-verified):

### Bus topic

**[PROPOSAL]** topic `hygiene.status`, published once per cycle:

```json
{
  "cycle_id": "<id>",           // pkg/id.Generate(), never time-based
  "trigger": "interval|merge_back|startup",
  "started_at": ..., "duration_ms": ...,
  "audited": {"worktrees": N, "scratch_entries": N},
  "pruned": [{"path": "...", "reason": "c5-predicate"}],
  "reclaimed": [{"path": "...", "age_days": 12.4}],
  "skipped": [{"path": "...", "class": "dirty-merged|live-merged|lock-held|check-error"}],
  "protected": [{"path": "..."}],
  "circuit_open": false
}
```

`skipped[].class` values are exactly the report-only classes plus the two
refusal reasons (`lock-held`, `check-error`); a cycle with an empty
`pruned`+`reclaimed` and non-empty `skipped` is a SUCCESSFUL cycle (the
worker's job is discipline, not deletion volume).

### RPC row

**[PROPOSAL]** `hygiene.status` (params: none) returning the last cycle
record plus `next_run_at`, `circuit_open`, `consecutive_failures`.
Registration follows the existing handler pattern
(internal/rpc/selfimprove.go:28-36 `RegisterSelfImproveMethods`,
grep-verified) as `RegisterHygieneMethods`. When `enabled=false` the RPC
returns the named not-enabled error, same posture as
`internal/rpc/selfimprove.go:39-44`.

### TUI panel row

**[PROPOSAL]** one row in the existing status/attention surface (not a new
panel): `hygiene: last run 6h ago · pruned 2 · blocked 1 (dirty-merged)` —
clickable into a detail view modeled on `SelfImprovePanel`
(internal/tui/selfimprove.go, grep-verified) only if the future tree finds
detail demand; the ROW itself is the shipped v1 surface. Every feature
needs a user surface (root AGENTS.md) — bus+RPC+TUI row satisfies it.

---

## 7. Circuit breaker

Copies the selfimprove posture exactly: consecutive cycle failures counted
(internal/selfimprove/controller.go:739-745 increment, :744-745 reset on
success, :754-757 `checkCircuitBreaker`, grep-verified). When
`consecutive_failures >= max_consecutive_failures` ([W1], default 3):

- destructive stages (worktree prune, scratch deletion) are DISABLED —
  the worker degrades to report-only;
- interval cycles keep running and keep publishing, with `circuit_open:
  true`, so the operator still sees findings;
- the breaker resets on one fully successful cycle (checks pass; deletions
  are not required for success).

Note the inversion from selfimprove: there the breaker stops ANALYSIS;
here it stops only the destructive subset, because a broken hygiene worker
that stops reporting is worse than one that reports without deleting.

---

## 8. NON-GOALS — explicit, frozen

The worker NEVER:

1. **Touches non-hygiene state.** No session rows, no kanban jobs, no
   employee/agent state, no config writes, no LLM calls, no imports of
   selfimprove/scheduler/queue. It reads git state and the filesystem; it
   writes only its lock file, its status, and deletions within configured
   roots.
2. **Deletes outside configured roots.** Only [C1] `worktree_root` /
   per-project default, `scratch_roots`, `big_scratch_root`, and the [C2]
   resolved per-project scratch path are eligible; anything else is dropped
   with a Warn (§4).
3. **Prunes dirty-merged or live-merged worktrees.** Ever, under any flag,
   config value, or future "force" option. These classes are report-only
   permanently ([C4]/[C5]; restated here because the worker is the one
   future component most tempted to widen them).
4. **Runs concurrently with a sibling hygiene run.** Single-flight per §4;
   lock contention means skip-and-report, never queue-and-thunder.
5. **Commits, pushes, adds, or force-deletes.** No `git add/commit/push`,
   no `git branch -D`, no `rm -rf` outside the [C5] removal procedure
   (`git worktree remove` / `worktree prune` / `branch -d`).
6. **Spawns long-lived children.** All `git` invocations are short-lived
   execs under `exec.CommandContext`; the worker creates no supervisor
   pairs, no PID files, no listeners (internal/daemon/AGENTS.md
   child-lifecycle rules: long-lived daemon children only, ownership
   tokens, startup sweep — none of which apply to a stateless goroutine,
   and the design must keep it that way).
7. **Becomes the merge decision-maker.** It reports "needs human merge
   decision"; it never resolves, rebases, or discards uncommitted work
   (contrast internal/selfimprove/applier.go:662 `discardWorktree`, which
   is a selfimprove-lane action the worker must not reuse).
8. **Syncs anything.** Per-install posture per master.md ruling 3a: no
   hygiene state (including the per-project scratch override) joins any
   cluster sync payload.

---

## 9. Daemon child-lifecycle compliance (internal/daemon/AGENTS.md)

Verified invariants and how the design complies:

- **"Runtime: long-lived daemon children only"** — the worker is an
  in-daemon goroutine, not a child process; it spawns nothing persistent
  (§8.6). It introduces no new spawn path, so no supervisor, PID token, or
  sweep widening is needed.
- **Shutdown is two-sided and automatic** — `Daemon.Stop` stops owned
  children via `ContainerManager.StopAll(ctx)`
  (internal/daemon/daemon.go:3266, grep-verified). The worker needs no
  entry here: its goroutine halts on daemon context cancellation; a cycle
  interrupted mid-deletion leaves at most one worktree/scratch entry
  un-pruned, which the next cycle re-evaluates from scratch (cycles are
  idempotent full reconciles, never incremental).
- **Sweep-before-spawn ordering** — the worker's startup trigger fires
  after `StartupOrphanSweep` completes (§3.3) so its first audit never
  races orphan reaping.
- **No I/O under mutex; typed-nil guards** — future tree implementation
  rules carried forward: status reads under `RWMutex` copy out; every
  optional `Set*` seam (e.g. an injected clock or liveness prober for
  tests) nil-guards.

---

## 10. Future-tree sketch (not contracts)

Suggested leaf decomposition for the implementing tree (each leaf inherits
the standing rules: tests-first gate leaves, no scope creep, docs updated
in the leaf that changes config):

| Leaf | Scope |
|---|---|
| config | [W1] schema + defaults + validation (extends [C1] file) |
| classifier | [W4] Go port of the scratch classifier + unit tests pinning the :82-120 semantics |
| worker | [W2] triggers + cycle + [W3] posture + single-flight |
| status | [W5] bus topic + RPC handler + TUI row |
| e2e | hermetic suite: dirty-merged refusal, live-merged refusal, lock-held skip, circuit-open degradation |

---

## Cross-reference check (performed at writing time)

- internal/selfimprove/controller.go:22-25, 44-119, 656-675, 739-745,
  754-757, 780-791 — grep-verified.
- scripts/meept-tmp-audit.py:21-24, 82-120 (incl. :100, :103, :104, :116) —
  grep-verified.
- internal/rpc/selfimprove.go:28-36, 39-44 — grep-verified.
- internal/tui/selfimprove.go (`SelfImprovePanel`) — grep-verified.
- internal/workspace/manager.go:342, internal/daemon/phase_worktree.go:29,
  internal/daemon/daemon.go:3266,
  internal/selfimprove/applier.go:662 (anchor from the research doc's
  evidence index, re-confirmed present) — grep-verified or cited via
  evidence index.
- internal/daemon/AGENTS.md — present, read; rules cited in §9.
- [C1]/[C4]/[C5]/[C2] — quoted from
  plans/20261221-worktree-hygiene/master.md, not redefined.
- All `hygiene.worker.*` keys, topic `hygiene.status`, RPC `hygiene.status`,
  the `worktree.merged_back` event, and the lock file are **[PROPOSAL]**s
  of this doc (§2-§6).
