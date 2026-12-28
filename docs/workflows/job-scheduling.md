# Job Scheduling

## Overview
Meept provides cron-based job scheduling for automated task execution, including agent tasks, shell commands, and reminders. The scheduler supports pause/resume operations and human-friendly cron expressions.

## Problem
Manual task execution lacks automation and reliability. Job scheduling enables:
- Automated task execution at specified intervals
- Reliable job management with failure handling
- Flexible scheduling with cron expressions
- Centralized job monitoring and control

## Behavior

### Job Types
- **Agent Jobs**: Execute agent prompts automatically
- **Shell Jobs**: Run shell commands on schedule
- **Reminder Jobs**: Send notification messages

### Scheduling Tools
| Tool | Description |
|------|-------------|
| `schedule_create` | Create scheduled jobs |
| `schedule_list` | List existing jobs |
| `schedule_get` | Get job details |
| `schedule_pause` / `schedule_resume` | Control job execution |
| `schedule_run_now` | Trigger immediate execution |
| `schedule_delete` | Remove jobs |
| `cron_create` | Human-friendly cron expressions |
| `job_start` | Start a one-shot or recurring shell job; returns an opaque `job-` handle |
| `job_status` | Read a settled result and a limited output window from the job's spill file |
| `job_stop` | Cancel an in-flight run by handle (does not delete a recurring schedule — use `schedule_delete`) |

`job_start` accepts a shell `command` and optional `at` / `every` / `cron` /
`timeout_seconds`. With no schedule argument it fires an immediate one-shot;
other arguments create a `TimingAt` one-shot or a recurring job. Every job runs
under a hard **30-minute timeout cap** — a `timeout_seconds` above 30 minutes
is silently reduced to 30 minutes (the scheduler's `executeJob` dispatch
context is capped at three sites).

Handles are opaque scheduler job ids with a frozen **`job-` prefix** (distinct
from the `sched-` ids used by `schedule_create`). One handle maps to one
execution attempt; a re-run mints a new handle. `job_status` returns the
settled `status`, `exit_code`, and a bounded output window read back from an
on-disk spill file (output is never buffered unbounded in memory). `job_stop`
cancels only the in-flight run and reports `cancelled` with a unix-style exit
code of `137` (SIGKILL-equivalent group kill) or `143` (SIGTERM-equivalent
grace kill); it does **not** delete a recurring schedule — use
`schedule_delete` for that.

### Cron Expression Support
- **Standard Cron**: `0 2 * * *` (2 AM daily)
- **Human-Friendly**: `every day at 2am`, `every monday at 9am`
- **Validation**: Syntax and semantics checked
- **Time Zone Support**: Configurable timezone handling

### Job Management
- **Status Tracking**: Running, paused, completed, failed, dead-letter
- **Execution History**: Track job runs and outcomes
- **Error Handling**: Multi-layer retry logic (per-tool, job-level, agent-loop)
- **Resource Limits**: Global and per-agent concurrency semaphores
- **Dead-Letter Recovery**: Recover unrecoverable jobs via `RecoverFromDeadLetter(jobID)` API

### Claim Ordering (Interactive-First)

Pending jobs are claimed in the order
`interactive DESC, priority DESC, created_at ASC` (DECISIONS.md D11):

1. **Interactive** — work enqueued while its originating session was
   "interactive" (a user message within `queue.interactive_window`, default
   5m, OR the client holds the session foreground via
   `session.set_foreground`) claims ahead of all background work.
2. **Priority** — among equally-interactive jobs, higher priority first.
3. **FIFO** — equal priority claims oldest-first.

For agent-targeted claims the agent-affinity CASE (jobs targeted at the
claiming agent) still precedes priority, but interactive leads affinity:
a job from another session's interactive work can beat a job targeted at
this agent. This is intentional (user-first, D11).

Semantics note: the flag is **stamped once at enqueue time** and never
re-classified. A job enqueued while the session was interactive keeps its
priority for its whole life even if the user walks away, and a job enqueued
during quiet never upgrades if the user returns. This matches "the work was
user-adjacent when created." Origin recovery: project-task step jobs carry
their originating session in the step payload (populated from the task's
linked sessions); scheduler/system and one-off jobs enqueued without a
session stamp `interactive = false` by construction. Chat turns bypass the
queue entirely (direct dispatch), so this ordering covers queued work only.
Constant interactivity can starve background work — acceptable per D11's
user-first intent; scheduler/system jobs remain fairness-bounded by their
own retry/due mechanics.

### Claim Mechanics (fast path, slow path, paging)

`Claim` has two paths:

- **fast path** — when no task-cancellation filter is installed, a single
  atomic transaction (`Store.ClaimNextForAgent`) selects and claims the
  next job. Production always installs the interrupt-aware cancellation
  callback, so this path effectively only runs in tests.
- **slow path** — the production path. Because cancellation must be
  checked per candidate, `Claim` pages through pending jobs in
  claim-order windows of 50 (keyset pagination via
  `Store.ListByStateAfter`, hard bound 500 rows per claim attempt) and
  skips future-`due_at`, future-`next_retry_at`, other-agent, cancelled,
  and caps-mismatched jobs. Keyset pagination is why a wall of parked
  pending jobs (e.g. quota-deferred steps with a future `next_retry_at`)
  cannot starve claimable work behind the first window; hitting the
  500-row bound logs a Warn because claimable work may exist past it.

A job with `agent_id` set is a soft preference (its pinned workers sort it
first), not exclusivity — see `ClaimNextForAgent` in
`internal/queue/store.go`.

### Retry Logic Integration

Jobs benefit from the multi-layer retry system:

| Layer | Location | Retry Policy |
|-------|----------|--------------|
| Per-Tool | `tools/registry.go` | Tool-specific (0-2 retries), exponential backoff for network |
| Job-Level | `queue/store.go` | Rate limit + transient errors, 2s/4s/8s backoff |
| Agent-Loop | `agent/loop.go` | Model failover, 5 attempts max, 2s-32s backoff |

### Dead-Letter Queue

Jobs that exhaust all retries are moved to the dead-letter queue:

- **Automatic**: Moved after `max_retries` exhausted
- **Recoverable**: Use `RecoverFromDeadLetter(jobID)` API
- **Queryable**: `ListDeadLetter(limit)` to inspect dead jobs
- **Statistics**: `DeadLetterStats()` for monitoring

### Persistence: two SQLite stores in the scheduler data directory

Scheduled jobs use TWO separate databases, both in the scheduler's data
directory (`<dataDir>`, default `~/.meept`; `NewStore` creates it mode 0700):

| File | Owner | Schema | Holds |
|---|---|---|---|
| `scheduler_jobs.db` | `internal/scheduler/persistence.go` | `jobs(key, value)`, `results(key, seq, value)`, `meta(version, updated_at, migrated_at)` on the `internal/migrate` registry | Job CONFIGURATION: one JSON `JobConfig` per `jobs` row, plus the bounded result lane (`results`; `seq` preserves insertion order) |
| `scheduler_claims.db` | `internal/scheduler/claims.go` | `scheduler_claimed_ticks(job_id, tick_time)`, `UNIQUE(job_id, tick_time)` (applied inline, not through `internal/migrate`) | DELIVERY BOOKKEEPING only: which tick of which job has already been claimed and delivered |

`internal/migrate` owns `scheduler_jobs.db`: baseline version 1 is the frozen
three-table schema above, forward-only, one transaction per step, and a
down-level database fails loud with `migrate.ErrDownLevel`. The in-memory
`jobs` map is a read-side CACHE — `Get`/`List`/`Count` never touch the db, and
every mutation goes through a `Store` method that then syncs the whole map plus
the result lane to rows in one transaction (the old full-snapshot file rewrite,
now transactional).

The legacy `jobs.json` is only the one-time backlog source. On first open, when
`meta.migrated_at` is absent, `migrateLegacyBacklog` loads the file, inserts the
rows and the marker in one transaction, then renames the file aside to
`jobs.json.migrated-<ts>`. An unparseable file is quarantined to
`jobs.json.corrupt-<ts>` and the store starts from the empty schema-only db; a
file that parses but contains an undecodable row fails CLOSED (db unchanged,
legacy file untouched, error naming the offending job ids) so a repair can be
retried. Nothing is ever deleted.

The two files are not interchangeable: claims are pruned by retention
(`claim_retention_days`, default 7) while job rows live until the job is
deleted, so dropping `scheduler_claims.db` loses only at-most-once bookkeeping
(a tick already delivered can be delivered again) and dropping
`scheduler_jobs.db` loses the job definitions themselves.

### Crash Safety (Claim + Coalesce)

> **Behavior change:** catch-up after downtime now delivers at most ONE run
> per job (the latest due tick) instead of one run per missed tick. An
> every-5-minute job down for 6 hours wakes to 1 run, not 72.

Every scheduled delivery claims its tick atomically in a SQLite store
(`scheduler_claims.db`, table `scheduler_claimed_ticks` with
`UNIQUE(job_id, tick_time)`) **before** dispatch:

- **Claim-before-deliver**: `ClaimTick(jobID, tick)` inserts the claim row; a
  constraint violation means the tick was already delivered (possibly by a
  platform instance that crashed after claiming), so dispatch is skipped. Work
  is never duplicated across crashes.
- **Missed-tick coalescing**: on wake (platform startup), due ticks since the
  last wake are grouped per job and only `MAX(tick)` is enqueued, once, with
  `missed_count` metadata on the job events (`missed_count` = number of ticks
  skipped). Disabled mode enqueues every due tick individually.
- **Retention**: claims older than the retention window (default 7 days) are
  pruned on startup.

Tuning is via scheduler options: `WithCoalesceMissed(bool)` (default `true`,
equivalent to `[scheduler] coalesce_missed = true`) and
`WithClaimRetentionDays(int)` (default 7, equivalent to
`[scheduler] claim_retention_days = 7`). Claim-store failures fail closed:
the tick is skipped rather than risk duplicate delivery.

## Configuration

```toml
[scheduler]
enabled = true
timezone = "UTC"
max_concurrent_jobs = 5
retry_attempts = 3
retry_delay_seconds = 60

# One-shot catch-up window, applied to BOTH one-shot kinds: the absolute
# "at <RFC3339>" (TimingAt) and the relative "after <duration>"
# (TimingAfter, whose target is COMMITTED to now+d at parse time).
# "Run at T" means "run as soon as possible after T": a one-shot overdue
# by less than this window fires on boot or the next tick. Overdue by more
# than the window = marked failed (re-runnable via RunNow), never fired.
# Scheduling a one-shot further than the window in the FUTURE is rejected
# at schedule time (use cron for later triggers) — the relative form is
# NOT an escape hatch: with the default 2h window, "after 3h" is refused
# with one_shot_beyond_horizon. Default: 2h; zero/empty/unparseable =
# default.
one_shot_window = "2h"

[scheduler.jobs]
history_retention_days = 30
max_job_duration_minutes = 60

[scheduler.cron]
allow_human_expressions = true
validation_strictness = "standard"

# Retry configuration
[retry]
max_retries = 3
retry_delay_base = "2s"
transient_error_patterns = ["timeout", "connection refused", "network"]

# Dead-letter configuration
[dead_letter]
enable_recovery_api = true
max_dead_letter_retention_days = 7
```

## Observability

### Logging
- Job creation and modification
- Execution start/complete events
- Failure and retry events (with retry_count, backoff)
- Dead-letter events (job moved, recovered)
- Schedule changes

### Metrics
- Job execution success rate
- Average job duration
- Concurrent job count
- Schedule accuracy
- Retry success rate
- Dead-letter count

### Debug Info
- Current job queue status
- Active schedules
- Execution history
- Resource utilization
- Dead-letter queue contents

## Edge Cases

### Job Execution Failure
- Automatic retry with exponential backoff
- Failure notification to user
- Root cause analysis logging
- Dead-letter after max retries exhausted

### Schedule Conflict
- Concurrent job limits enforced via semaphores
- Queue management for overload
- User notification of delays

### Cron Expression Error
- Validation prevents invalid schedules
- Clear error messages for correction
- Human-friendly alternatives suggested

### System Resource Limits
- Job throttling under high load
- Priority-based execution
- Resource monitoring and alerts

### Dead-Letter Recovery
- Use `RecoverFromDeadLetter(jobID)` API
- Job reset to pending state with retry_count = 0
- Audit log records recovery event

## Unattended permission postures (dsh-autoparity tree)

Every job type persists an optional `permission` posture (`schedule_create`
/ `schedule_update` params, `""|full|workspace-write|read-only`; `""`/
`full` = today's unrestricted behavior). The posture rides the fired
scheduler delivery onto the turn context and is enforced at the single
executor tool-dispatch gate. The stamp covers ALL THREE execution lanes
(the RequestModel dual-lane pattern, multi-lane follow-up): the handler's
direct loop arm (multiagent off / direct mode), the dispatcher's SYNC
`RouteToAgent` lane (posture rides the dispatch ctx onto the
DispatchResult, armed on the executing loop one-shot, surviving
report-router handoff hops), and the ASYNC task lane (posture rides the
plan request onto the task's `unattended_posture` metadata beside
`model_override`/`turn_difficulty`, and the step-job processor arms each
task-scoped loop one-shot before the step's tools run), and the
APPROVAL-RESUME lane (issue #324: a quick_plan contract parked at the
approval gate records its stamp block — posture, per-request model,
derived difficulty — keyed by plan id at park time, and the approve
resumer pops it onto the re-published plan request, so a job parked
behind an approval keeps enforcement through the deferred run; a daemon
restart between park and approve degrades to the derived-difficulty
shape, never to wrong values). An interactive
turn never stamps: every lane behaves exactly as before.

- **read-only**: mutating tools — `shell`, `file_write`, `file_edit`,
  `file_delete`, `remember`, `schedule_create`, `cron_create`, `job_start`,
  `job_stop` — refuse in-result with the error
  `tool_not_permitted_unattended_read_only`. The tool never runs; the
  refusal text reaches the model's transcript.
- **workspace-write**: filesystem/shell mutation is jailed to the job's
  persisted creator SessionRoot through the existing session-fence seam;
  an outside-root call refuses with the fence-shaped
  `permission denied: …` error. A legacy row with no persisted root fails
  closed (`no session root recorded for this job`).
- **No interactive approvals**: a scheduler turn never parks on a
  confirmation prompt — a NeedsConfirm verdict denies in-result with
  `action denied: unattended turn cannot await confirmation`
  (reply_to_user-class auto-pass tools still auto-pass).

Postures are enforced for agent jobs (master A1 R14); shell/reminder rows
persist the field for the follow-up enforcement issue. A delegated
subagent (delegate depth > 0) cannot use any scheduling-category tool at
all: the executor refuses with `not_available_for_delegated_agents` —
scheduled tasks are a parent-session capability. The read side of the
manage surface is `schedule_history` (newest-first delivery paging,
Store-only, `task_read`).
