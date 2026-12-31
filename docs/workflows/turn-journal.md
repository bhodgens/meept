# Turn-Level Durable Journal

`internal/agent/turnjournal` is meept's turn-scoped durable-execution ledger:
an append-only SQLite journal of step boundaries per turn, so a daemon killed
mid-turn (`kill -9`) resumes at the **next unexecuted step** instead of
re-running the job from step 1. Plan tree: `docs/plans/20261031-turn-journal/`;
research findings: `docs/research/turn-journal-findings.md` (the DBOS/
Persistasaurus DB-embedded family over the external-workflow-server family —
the daemon is a single-node process over local SQLite stores, so Temporal/
Restate is the wrong shape).

## Problem

Without the journal, `ResetStaleClaimsAtStartup` (internal/daemon/daemon.go)
re-queues a dead daemon's in-flight job and the worker re-runs it from step 1,
re-invoking the LLM for every already-completed step: cost, latency, and
divergence risk on a non-deterministic model. The journal records what already
happened so the resume path can skip it.

## What gets journaled

A dedicated SQLite store over `<DataDir>/turnjournal.db`, constructed beside
`parks.db` with the same best-effort posture (internal/daemon/components.go —
own WAL handle, own file, Warn on open failure, journal disabled when nil).
DSN pragmas: `journal_mode(WAL)`, `busy_timeout(5000)`,
`synchronous(NORMAL)`.

Table `turn_journal` rows are one of four kinds per turn+step:

| Kind | Written when |
|------|--------------|
| `run_started` | the turn's first step starts (carries the class payload) |
| `step_started` | each step boundary begins |
| `step_completed` | each step finishes (with the opaque JSON result blob) |
| `run_closed` | the TASK terminalizes — completed or failed-terminal (terminal write) |

The writer (`writer.go`) is wired at agent-loop step boundaries through the
`agent.NewTurnJournalHooks` seam (`internal/agent/turn_journal_hooks.go`);
every method is best-effort — logged at Warn, op-timeout bounded, it never
blocks or fails a turn. The RUN maps 1:1 to a TURN (task), never to a
step-job round: `run_started` is once-per-writer-instance, and the single
`run_closed` lands at task terminalization via `TacticalScheduler`
`closeTurnRun` (issue #257). A parked turn (awaiting_approval /
needs_info / quota) never closes — an interrupted task leaves a dangling
open run, which is exactly what rehydrate resumes.

**Quarantine of side effects (finding F4):** the journal records step
boundaries; it does not replay LLM outputs into new executions. A step whose
`step_completed` row exists is SKIPPED — its recorded result restores the
step's transcript state only, and the remaining work executes live. The
skip/restore seam is `PlanResume` (`replay.go`), consulted by the executor via
`TurnJournalHooks.PlanResume` before dispatching each step.

## Config

`daemon { turn_journal_enabled: false }` — `TurnJournalEnabled` in
`internal/config/schema_daemon.go`. Ships ON (default **true**) since
2026-12-21 (owner ruling, docs/agents/opt-in-defaults.md: flipping a
default is a product decision); an explicit `false` is the escape hatch.
When false the store is never opened, no writer exists, no rows are written,
boot logs one Info line, and the rehydrate pass is skipped — legacy behaviour
is byte-identical.

```json5
"daemon": {
  "turn_journal_enabled": true, // durable step ledger over <DataDir>/turnjournal.db; set false for legacy full-rerun boots
}
```

## Boot rehydrate and kill -9 resume semantics

On boot, AFTER the queue's `ResetStaleClaimsAtStartup` and before
`status=running`, `Daemon.rehydrateTurnJournal` (internal/daemon/daemon.go)
scans open journal runs (`OpenRuns`) and requeues each interrupted turn
through the EXISTING worker path (`Rehydrate` in `rehydrate.go`). It never
executes turns itself and never creates a second park path. The resume
sequence after `kill -9` mid-turn:

1. The claim reset re-queues (or the rehydrate pass resets) the original job.
2. The worker picks the turn up; `PlanResume` consults the journal and the
   executor skips steps whose `step_completed` row exists, restoring their
   journaled payloads without any LLM re-invocation.
3. Execution continues at the first step with no journal record.
4. On completion the run closes (`run_closed`); a boot-time retention sweep
   (`PruneClosedRuns`, 7-day window) prunes closed runs.

**Live-claim guard (issue #569):** the worker pool starts inside
`Components.Start`, before the boot recovery block, so after the claim reset
re-pends a pre-boot claim a worker of THIS boot can claim the turn's job
before `rehydrateTurnJournal` reaches its requeue closure. The closure
therefore resets a claimed/processing job to pending ONLY when its
`updated_at` predates the daemon start time (the same pre-boot predicate
`ResetStaleClaimsAtStartup` applies); a claim stamped at/after start is live
work of this boot and is left alone. Resetting it re-pended a running job,
a second worker claimed the same job, and the step executed twice
concurrently — the duplicate's completion carried none of the first
attempt's tool evidence, which drove the ralph replanner into a re-plan
storm and wrote a `run_closed` row per re-terminalized round. Pinned by
`TestBootRehydrateLeavesThisBootsClaimAlone` /
`TestBootRehydrateResetsStalePreBootClaim` (internal/daemon).

Quota errors during a replayed turn PARK via the existing TurnParker
(`agent.quota_wait` surface) — never short-retry (internal/llm/AGENTS.md).

## Replay dedup interlock

Two reuse-only invariants bound the design — no second mechanism anywhere:

- **Original job IDs.** The rehydrate requeue looks up the turn's ORIGINAL
  queue job by task ID and resets it to pending; it never enqueues a new row,
  because `Enqueue` would mint a new job ID and break the dedup. Jobs keep
  their ID across requeue/claim — that IS the interlock.
- **Queue-owned completion dedup.** Terminal completion dedup stays on the
  queue's `CompleteAttempt`/`CompletionIsFresh` claim tokens
  (internal/queue/queue.go). Nothing in `internal/agent` or `turnjournal`
  re-implements it. A resumed turn completing twice cannot double-publish.

## Tests

Hermetic e2e suite `e2e/suites/turn-journal/` (manifest entry in
`e2e/manifest.json`; `make e2e-fast-area AREA=turn-journal`), the tree's
acceptance gate. Four scenarios: true SIGKILL mid-turn → restart over the
SAME data dir → resume at the next step with a fake-LLM call counter proving
no re-invocation; no-duplicate-completion; quota-park-on-replay; and a
flag-off legacy control (full job re-run, `turnjournal.db` never created).
Package unit tests live in `internal/agent/turnjournal/`.

## RecoverStaleTasks and journaled in-flight steps

Recorded in the e2e manifest suite note. `RecoverStaleTasks` no longer
force-fails a turn the journal will resume: an open run (`OpenRuns`) whose
first non-terminal `project_task` job is still pending, claimed,
processing, or failed is left non-terminal so boot reclaim can finish it.
A nil journal (flag off, or the store failed to open) and a nil queue still
sweep every non-terminal row. A task with every job terminal, a missing
job, or a job already completed/dead stays in the sweep (`daemon_shutdown`).

Issue #257 closed the last shape still open here: the run close used to be
per STEP-JOB round, so a multi-round turn carried a `run_closed` after its
first completed job and `OpenRuns()` went blind for the rest of the turn —
a crash between rounds was invisible to rehydrate, the queue reclaim
re-ran the whole job, and the boot sweep could force-fail the task (the
checkpoint-spike K2 kill point, seed 1). The close now lands once, at task
terminalization (`TacticalScheduler.closeTurnRun`, wired from
`Components.TurnJournal`), and both the boot requeue and the sweep select
the first NON-TERMINAL `project_task` job of the turn. A pre-#257 journal
(that carries extra close rows) stays readable: `OpenRuns` keeps excluding
any turn with a close row, and duplicate `run_started` rows still group by
newest payload.

Issue #312 closed the durability half of that residual: journals written by
a PRE-#257 daemon are migrated ONCE at journal open (`migrations.go`,
gated on `PRAGMA user_version`). The migration deletes `run_closed` rows
that are provably per-round closes — a step row follows them within the
same turn and the turn carries >= 2 distinct step_ids — so a crashed
multi-round turn becomes `OpenRuns`-visible and the boot rehydrate
checkpoint applies again. Terminalized turns' close rows survive (a
turn-terminal close is the turn's last row, so no later activity ever
follows it), the migration is idempotent (second open = zero changes),
and post-#257 databases are untouched (the DELETE matches nothing on the
turn-terminal shape; already-versioned databases run no write statement
at all). The boot-time retention prune (`PruneClosedRuns`) then re-runs
over the migrated rows on the same boot, per the issue's fix shape.
Pinned by `migration_312_test.go`.

## See also

- `docs/plans/20261031-turn-journal/master.md` — contracts C1-C6 and the
  completion table (issue #80 tree)
- `docs/research/turn-journal-findings.md` — durable-execution findings F1-F6
- `docs/workflows/job-scheduling.md` — the PersistentQueue the journal reuses
- `docs/agents/opt-in-defaults.md` — the flag ships ON since 2026-12-21
  (owner ruling, issue #259 seed 3b); the journal is THE checkpoint
  mechanism, and an explicit `false` restores legacy full-rerun boots
