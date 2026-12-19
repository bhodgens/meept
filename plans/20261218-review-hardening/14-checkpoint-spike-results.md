# Leaf 14 spike: mid-mission checkpoint — design decision doc

> RESEARCH + DESIGN ONLY (plan tree `plans/20261218-review-hardening`,
> leaf 14, finding L). Verdict doc; the orchestrator should file this at
> `plans/20261218-review-hardening-spike-checkpoint.md` (companion-doc
> rule, outside the tree dir). Nothing in the repo was modified beyond
> this untracked file. Probe rig lives outside the repo at
> `/Volumes/tmp/leaf14-checkpoint-spike/` (scratch hard rule honored).

## 1. Inventory — what survives daemon restart TODAY

| # | Layer | Granularity | Anchor (file:line) | What it persists | Proof test |
|---|-------|-------------|--------------------|------------------|------------|
| 1 | Turn journal — boot rehydrate | turn (open run = turn w/o `run_closed`) | `internal/agent/turnjournal/rehydrate.go:40` (`Rehydrate`); `store_sqlite.go:122` (`OpenRuns`); boot call `internal/daemon/daemon.go:3000` | `run_started` row carries the full class payload blob (`TurnPayload`), so a requeued turn needs no history reconstruction | `TestRehydrateRequeuesOpenRuns` (`rehydrate_test.go:66`), `TestBootRehydrateRequeuesWithOriginalID` (`internal/daemon/daemon_turnjournal_test.go:144`), `TestBootRehydrateFailedJobActuallyRequeues` (:420), `TestBootRehydrateDeadJobDoesNotFabricateWork` (:471), `TestBootRehydrateTerminalJobClosesJournalRun` (:526) |
| 2 | Turn journal — step ledger + PlanResume | step (per `step_completed` row with result payload) | `internal/agent/turnjournal/replay.go:37` (`PlanResume`); writer hooks `internal/agent/turn_journal_hooks.go:42-82`; job-processor wiring `internal/daemon/components.go:12250-12441` | Journaled step results are replayed (skip map), execution resumes at the first un-journaled step; a journaled step is never re-executed | `TestPlanResumeSkipsCompleted` (`replay_test.go:37`), `TestPlanResumeAllCompleted` (:54), `TestPlanResumeStoreError` (:83); e2e `TestKill9ResumeMidTurn` (`e2e/suites/turn-journal/main_test.go:438`) |
| 3 | Park store (SQLite `parked_turns`) | parked-turn (quota/throttle/gate/episode wait lanes) | `internal/agent/park_store_sqlite.go:126` (schema), `:340` (Save), `:426` (LoadOwned); re-arm `internal/agent/parked_turn.go:271,284` (`Start`→`reArm`); owner scoping C-K1 | Every parked turn record (payload, class, resume_at, owner) survives; expired rows pruned at Load; one-owner-per-row rule | `TestTurnParkerPersistence_ReArmAfterRestart` (`park_store_sqlite_test.go:124`), `_ExpiredPrunedAtLoad` (:200), `_ResumeDeletesRow` (:243), `_SaveFailureStillParks` (:312), `_LoadFailureDoesNotWedgeStart` (:336) |
| 4 | Job queue — claim/lease + crash reclaim | job (per `jobs` row: state, retry_count, claim_token) | `internal/queue/store.go:1507` (`ResetStaleClaimsAtStartup`), boot call `daemon.go:2808`; cluster reclaim `internal/queue/cluster_queue.go:17-231`; sweeper `StartReclaimSweeper` | Crash-orphaned `claimed`/`processing` claims reset to `pending` at boot (single node) or reclaimed by peer sweepers (cluster); claim tokens make completion dedup attempt-exact | `TestResetStaleClaimsAtStartup` (`startup_reclaim_test.go:54`), `TestStartReclaimSweeperReclaimsStale` (`cluster_queue_sweeper_test.go:14`), `TestReclaimRemoteStaleSameSecondSubSecondLeaseNotStolen` (`cluster_lease_clock_test.go:35`), e2e `e2e/suites/cluster-reclaim/` (01–03) |
| 5 | Job queue — dead-letter | job (exhausted retries) | `internal/queue/store.go:155` (`dead_letter` schema), `queue.go:826-859` (Recover/List/Stats) | Dead-lettered jobs keep payload + due_at and can be recovered to active | `TestDeadLetter_DueAtPreservedOnDeadLetter` (`dead_letter_test.go:31`), `_DueAtRestoredOnRecover` (:72), `_MigrationWithPreExistingRows` (:110) |
| 6 | Task/step durable state | task + step rows | `internal/task/store.go:846` (`RecoverStaleTasks`), boot call `daemon.go:2786`; journal-aware sparing `store.go:948` (`journalReclaimableTasks`) | tasks.db survives (proven live in §2: step rows + states readable post-kill); at boot non-terminal tasks are force-`failed` UNLESS journal-reclaimable | `TestRecoverStaleTasks_SparesJournalReclaimableTurn` (`internal/task/store_test.go:112`), `_NilJournalSweepsJournaledTurn` (:182), `_NilQueueSweepsOpenRun` (:212) |
| 7 | Session history / context | message + session row | `internal/session` store; boot recovery `daemon.go:2767-2784` (`RecoverPendingFollowUps`, `internal/agent/queue_recovery.go:74`) | Sessions, messages, detection-context CWD, threads, pending follow-ups re-resolve from disk alone | `e2e/suites/state-restart/` `TestSessionAndMessagesSurviveRestart`, `TestDetectionContextReresolvesAfterRestart`, `TestThreadsSurviveRestartWithActivePointer`; `TestBootFollowupReenqueue_ContentSurvivesBoot` (`queue_recovery_test.go:91`) |
| 8 | Effects ledger | per-effect | `internal/effects` (`effects_ledger` table; effects startup reconcile in boot log) | Effect application state (retried/surfaced/failed counts logged at boot) | `e2e/suites/effects-ledger/` — **unproven for the crash-kill shape** (no kill-9 scenario located; startup-reconcile test names not grepped to a SIGKILL case) |

**Flag caveat:** `daemon.turn_journal_enabled` defaults **false**
(`config/meept.json5:22`, schema `internal/config/schema.go:1176`). Rows 1–2
are dark on a default install; flag-off boot = full re-run from step 0
(proven by `TestFlagOffLegacyRerun`, `e2e/suites/turn-journal/main_test.go:963`).

## 2. Kill-point matrix (real SIGKILL runs, 2026-12-19)

Rig: `/Volumes/tmp/leaf14-checkpoint-spike/probe_test.go` — a Go test
module OUTSIDE the repo (`replace github.com/caimlas/meept => /Users/caimlas/git/meept`;
the rh worktree was NOT usable for builds — see Deviations) driving real
scratch daemons through the meept e2e harness: scripted serial 3-step
mission (STEP-A file_write, STEP-B file_write+`sleep 12`, STEP-C
file_write), true `SIGKILL` on `s.Daemon.Pid()`, read-only SQL over
`{tasks,turnjournal,queue,parks}.db` around each kill, same-data-dir
reboot, evidence in `logs/k{1,2,3}-*.log`.

Commands:
```
cd /Volumes/tmp/leaf14-checkpoint-spike
MEEPT_E2E_KEEP=1 go test -run TestKillK1MidTurnPreTool -v -timeout 900s .
MEEPT_E2E_KEEP=1 go test -run TestKillK2InsideStepTool -v -timeout 900s .
MEEPT_E2E_KEEP=1 go test -run TestKillK3BetweenSteps -v -timeout 900s .
```

### K1 — kill mid-turn, inside step 1's in-flight LLM call (pre-tool)

Killed ~6 s into a 14 s held STEP-A completion; journal had
`run_started + step_started(A)` only; queue `project_task:processing:1`;
no artifact.

Post-kill disk state (0 s after kill): identical — nothing was flushed by
the dying process, and nothing needed to be.

Reboot evidence (`logs/k1-mid-turn-pre-tool`, daemon.log of
`/tmp/meept-e2e-2854118834`):
```
05:03:04 INFO "left journaled in-flight tasks for turn-journal reclaim" spared=1
05:03:04 INFO "startup reclaim: reset crash-orphaned job claims to pending" count=1
05:03:04 INFO "turn journal: resumed interrupted turn(s)" count=1
```
Final: `task=completed`, all three steps `completed`, artifacts
`[l14-step-a.txt, l14-step-b.txt]` (+c in the 04:54 run), journal grew to
10 rows. **Lost:** the in-flight LLM call itself (~6 s of un-received
completion; the step re-executes from scratch). **Recovered:** mission,
queue job (original ID), task row (spared, not force-failed).

### K2 — kill inside step 2's tool execution (half-applied effects)

Killed while STEP-B's round was running: `file_write b.txt` HAD applied,
`sleep 12` mid-flight, STEP-B NOT journaled completed. At-death rows:
```
[run_started | step_started A | step_completed A | run_closed | step_started B]
task=executing  steps: A=completed B=scheduled C=pending
queue: project_task:completed:1 project_task:processing:1
artifacts on disk: [l14-step-a.txt, l14-step-b.txt]
```
Reboot evidence (`/tmp/meept-e2e-4041255928/state/daemon.log`):
```
05:02:58 INFO "Recovered stale tasks" count=1     <- task force-FAILED, NOT spared
```
No `spared=`/`resumed=`/reclaim lines at all. Final: `task=failed`,
`STEP-B=failed`, `STEP-C=failed`, and the step-B queue job stayed
`processing` FOREVER (`updated_at 2026-12-19T11:55:37Z` never reset),
`b.txt` orphaned on disk (effect applied, step un-journaled).

Earlier K2 run (`/tmp/meept-e2e-2855189530`, kill 14 s after claim so the
claim reset DID fire: `startup reclaim … count=1`, job re-claimed,
`Executing tool sleep 12` re-ran) still ended `task=failed` with
STEP-B/C `failed` — the work re-ran but the task row was force-failed
BEFORE the reclaim re-ran the step, exactly the gap pinned in
`e2e/suites/turn-journal/main_test.go:528-536` and
`e2e/manifest.json:1140` ("REMAINING GAP: the journal writer keys
run_started/run_closed per step-job round, so a multi-round turn carries
multiple close rows and OpenRuns() can miss the parked round").

**Lost:** (a) task-level resume — `OpenRuns` saw the round-1 `run_closed`
and declared the turn not-open, so `journalReclaimableTasks` did not
spare it → `RecoverStaleTasks` force-failed the mission; (b) the
half-applied `b.txt` effect is never compensated or reconciled; (c) in the
same-second variant, the step job is stuck `processing` permanently
(claim-reset cutoff `updated_at < startTime-1s` with RFC3339
second-truncation misses a claim made in the boot's prior second —
`daemon.go:2804-2808` comment admits the backoff, the probe shows it
still loses races).

### K3 — kill at a step boundary (A+B completed, before C finalization)

`go test -run TestKillK3BetweenSteps`: the mission's boundary-to-boundary
dispatch latency in the scratch rig is <2 s (step jobs chain immediately;
`Task completed` fired at 05:03:21, same second the predicate observed
2 `step_completed` rows), so the kill landed post-completion:
```
pre-kill: task=completed, A/B/C=completed, journal rows=8, queue 3x project_task completed
post-reboot: identical, lost_steps={}, parked=0
```
**Finding:** everything observable at a step boundary is already on disk
at boundary time (K2's at-death snapshot proves it: step A's
`step_completed` + task-step row + queue job row all persisted before B's
dispatch). The between-steps window has no in-memory-only mission state
to lose — the loss surface is entirely the *in-flight* step, covered by
K1 (clean) and K2 (defective). The narrow window itself was not hit
within the 2 s poll budget (honest limitation; no separate loss class is
claimed for it).

## 3. Verdict: **ADOPT-EXISTING** (step-granular journal+queue+task IS the checkpoint system) — with 3 fix seeds

The brief's candidate gap ("generic mid-mission step checkpoint") is
**vocabulary, not architecture**: `run_started/step_started/step_completed/
run_closed` over SQLite with replay-on-boot is precisely the DBOS/
execution-log checkpoint pattern `docs/research/turn-journal-findings.md`
surveys (§"a checkpointed step is never re-executed"), already built,
already e2e-gated by a true-kill-9 suite. K1 proves the single-round shape
recovers a live mission across SIGKILL end-to-end. Building a parallel
"checkpoint" primitive would duplicate the journal and race the queue
claim-token dedup (master contracts C3/F4/F5 forbid exactly this).

Two sub-claims the matrix REJECTS as design directions:

1. **Turn-working-state snapshot (partial LLM context)** — NOT worth
   building. The re-run of one un-journaled step (K1: ~6 s of held
   completion replayed) is the industry-standard at-least-once boundary;
   the conversation store already persists message history, so "partial
   context" is reconstructible, and intra-call snapshots cannot capture a
   non-idempotent provider request anyway. Cost: a new serialization
   surface over `llm` request state for a loss class measured at one
   step's worth of tokens.
2. **REJECT the flag-off posture as the answer** — with
   `turn_journal_enabled=false` the checkpoint system is dark and boot
   does legacy full re-run (`TestFlagOffLegacyRerun`), which is the
   finding-L experience that motivated the brief. Adoption must include
   turning the flag on by default (a product decision the seeds cover).

## 4. Follow-on seeds (fix leaves under ADOPT, not a new tree)

**Complexity: S–M** (no new subsystem; three surgical fixes to existing
boot-order/keying logic, each with an existing e2e scenario to extend).

1. **Fix: multi-round OpenRuns keying.** The journal writer keys
   `run_started`/`run_closed` per step-job round, so any turn with >1
   round is invisible to rehydrate after its first close row (K2, live).
   Contract: `OpenRuns` returns turns whose MAX(round) has no matching
   `run_closed` (or write close rows only at terminal finalization); gate
   cell = `TestKillK2InsideStepTool` promoted from probe into
   `e2e/suites/turn-journal/` asserting `task=completed` post-reboot.
   Files: `internal/agent/turnjournal/{journal,store_sqlite,rehydrate}.go`,
   `internal/agent/turn_journal_hooks.go`, `components.go:12250-12441`.
2. **Fix: RecoverStaleTasks vs reclaim ordering / force-fail semantics.**
   Boot force-fails the task row before the queue reclaim re-runs the
   step, so a resumed mission's work completes under a `failed` row
   (K2 run-1; already pinned as a known gap in
   `main_test.go:528-536`). Contract: a task whose journal run OR whose
   resumable project_task job (claimed/processing, older claim) exists is
   spared with the same test, and the kill9-resume-01 assertion flips
   task-row state from log-only to fatal. Files: `internal/task/store.go`
   (`journalReclaimableTasks`, `store.go:948`), boot order
   `daemon.go:2786-2820`.
3. **Fix/decision: same-second claim-reset hole + flag default.** (a)
   `ResetStaleClaimsAtStartup`'s RFC3339-second cutoff leaves a job
   claimed in the boot's prior second stuck `processing` forever (K2
   run-2: `updated_at 2026-12-19T11:55:37Z`, never reset across two
   boots); store sub-second stamps (the cluster lane already learned
   this — `cluster_lease_clock_test.go:16`). (b) Flip
   `daemon.turn_journal_enabled` default (opt-in-defaults doc row) or
   ship an operator doc line naming the journal as THE checkpoint
   mechanism; the half-applied-effect class (orphaned `b.txt`) stays an
   at-least-once contract documented per-tool (idempotent tools, like
   `file_write`, are safe; non-idempotent ones need effect-ledger
   reconciliation, which is where row 8's unproven status needs a kill-9
   test).

## Deviations / methodology notes

- **Build source:** probes compiled against `/Users/caimlas/git/meept`
  (main @ `e2de479d9`), NOT the rh worktree: at probe time the worktree
  carried a sibling session's untracked broken WIP
  (`internal/auditlog/prune.go` — `declared and not used` compile
  failure) that blocked `go build ./cmd/meept-daemon`. (That sibling
  WIP has since been committed as `fca602b24` and the package builds;
  the probe runs predate that commit.) All eight
  persistence-path files cited above are **byte-identical** between the
  two trees (verified by shasum: daemon.go, rehydrate.go, replay.go,
  park_store_sqlite.go, task/store.go, queue/queue.go, harness,
  turn-journal suite), so the matrix measures the same code the leaf
  anchors cite.
- K1 was iterated 4× to a valid window: v1 killed sub-second-before-boot
  (claim-reset cutoff miss, logged above), v2 hit the <50-char
  short-input `direct`-mode downgrade (planner never ran — `suggestMode`
  downgrades inputs <50 chars, `dispatcher.go:2268`), v3 fixed.
- Runtime: the three final scenarios ran in ~160 s each (parallel);
  total rig time incl. iterations ≈ 25 min wall. All scratch dirs under
  /tmp + /Volumes/tmp; repo untouched (see §5).

## 5. Repo-state verification

```
$ git status --short          # in .hermes/worktrees/rh
?? CHECKPOINT-SPIKE-DESIGN.md         <- mine (this doc)
?? e2e/suites/harden-intake/          <- siblings' pre-existing WIP (present before I started)
?? e2e/suites/harden-routing/         <- siblings' pre-existing WIP
?? e2e/suites/harden-security/        <- siblings' pre-existing WIP
```
No commit, no tracked-file change, nothing deleted. (The earlier sibling
WIP set also included `internal/auditlog/prune.go`, still present and
still untracked/unmodified by me.)
