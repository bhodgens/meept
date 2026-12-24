# Delivery Fences + Notification Surface + e2e Gate (C4) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD: write the failing test first, run it,
> watch it fail for the documented RED reason, then implement minimally.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat/grep. After writing a file, do NOT read it back - write
> once and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement the C4 delivery floor (constant + stamp-on-accept + refuse-while-active) in `internal/scheduler/scheduler.go` (RunNow refusal + timed-path skip), surface refusals through the existing `NotificationEmitter` seam, and land the branch's hermetic e2e gate suite `e2e/suites/schedule-autoparity/` with its `e2e/manifest.json` registration.
- **Dependencies:** 01-target-kind + 02-agentjob-mint (both REVIEWED + committed — C1 fields exist, mint dispatch exists, jobs.go/scheduler.go are this leaf's serialization turn, group C)
- **Estimated Context:** 85K
- **Budget:** wall [25m] | tool calls [140] | thinking [full]
- **Budget exceptions:** `make e2e-fast-area AREA=schedule-autoparity` (~3-5m: builds daemon/CLI binaries, throwaway MEEPT_HOME sandbox) — a declared bounded sweep, not a hang
- **Concurrency Group:** C (last leaf of this branch)

## Goal

Give target-delivering schedules dsh's 60-second delivery floor: once a
delivery is accepted (timed fire, run-now, or manual), the job cannot accept
another delivery until `FloorEndsAt` passes — a durable, cross-restart
backstop that survives the in-memory `runningJobs` overlap guard dying with a
daemon restart. `RunNow` refuses with a visible error while the floor is
active; the timed dispatch path skips a due fire of a target-kind agent job
inside the floor and publishes a `NotificationEvent` so HTTP/menubar surfaces
see WHY a schedule visibly didn't fire (today `notifEmitter` only fires on
`job_completed`, scheduler.go:883-891).

Then prove the whole branch end-to-end in the hermetic e2e tier: target
kinds deliver into minted/reused sessions across a daemon restart, and the
floor refuses fast re-runs — the branch's only e2e gate row.

## Context

- Leaf 01 added `JobConfig.FloorEndsAt *time.Time` (jobs.go, C4 field); this
  leaf is its ONLY reader/writer. Leaf 02 added mint dispatch; floor checks
  run BEFORE any mint so a floor-blocked fire creates no orphan session.
- Repo test rule (`docs/workflows/e2e-testing.md:12`): all new feature tests
  go in the hermetic e2e tier (`e2e/suites/<name>/`, `//go:build e2e`,
  fresh binaries, sandboxed `HOME`/`MEEPT_HOME`, fake LLM). The branch plan
  allows in-package pins for pure logic (this leaf: floor unit test) plus ONE
  e2e suite for the branch.
- Suite scaffolding precedent: `e2e/suites/scheduler/` (delivery_test.go
  shows the restart primitive; the harness itself has no exported Stop/Restart
  API — the suite spawns the scratch daemon binary and stops it via pidfile,
  `e2e/suites/scheduler/delivery_test.go:14-18` comment block).
- Suite REGISTRATION lives in `e2e/manifest.json` (there is no
  e2e/suites/README; the manifest's top comment is the policy doc): a
  `suites[]` entry and a `path_map` addition are both required —
  `scripts/e2e-affected.sh` maps changed paths to suites via `path_map`, and
  the pre-commit-e2e coverage hook requires every `internal/` package to map
  to at least one suite.

## Verified Anchors

All grep-confirmed on `plan/dsh-autoparity` @ this worktree 2026-12-24
(post-leaf-01/02 drift on jobs.go noted where relevant; scheduler.go lines
are stable — leaves 01/02 add fields/methods only):

- `internal/scheduler/constants.go:1-9` - whole file currently only `SchedulerKey*` consts - add `DefaultDeliveryFloorSeconds = 60` here (C4 home per master).
- `internal/scheduler/scheduler.go:43-60` - `type Scheduler struct` (`store *Store` :45, `runningJobs` :55, `notifEmitter NotificationEmitter` :60) - add `deliveryFloor time.Duration` zero-value-means-default field (test injection seam).
- `internal/scheduler/scheduler.go:99-112` - Option precedent (`WithJobDependencies` :99, `WithNotificationEmitter` :108 which sets `s.notifEmitter = emitter` :110) - add `WithDeliveryFloor(d time.Duration) Option` the same shape, nil-guarded semantics (d<=0 -> default).
- `internal/scheduler/scheduler.go:440-462` - `func (s *Scheduler) RunNow(jobID string) error` - first overlap check :460-462 (`if s.runningJobs[jobID] { ... "job already running: %s" }`); the floor refusal goes immediately after this check, still holding `s.mu` reading `job.Config().FloorEndsAt`, publishing the notification AFTER `s.mu.Unlock()` (mutexio rule — no I/O under mutex; the notif path already runs outside locks at :883).
- `internal/scheduler/scheduler.go:509-513` - second `runningJobs` re-check after store I/O (`s.runningJobs[jobID] = true` at :513) - floor re-check not needed here (single stamp point), but the ACCEPT stamp (T3) must happen where the delivery is committed: `executeJob`.
- `internal/scheduler/scheduler.go:735` - `func (s *Scheduler) executeJob(ctx context.Context, job Job, opts ExecutionOptions)` - completion bookkeeping lives here; success-side floor stamp: after `job.Execute` returns nil, write `cfg.FloorEndsAt = now + floor` via `s.store.Get`/`s.store.Update` (same best-effort pattern as RunNow's OneShotFiredAt stamp, :478-497).
- `internal/scheduler/scheduler.go:883-891` - existing `notifEmitter.Publish(&NotificationEvent{ID: generateUUID(), Timestamp: ..., Type: "job_completed", Title: "Job completed", Message: ...})` guarded by `if s.notifEmitter != nil && err == nil` - the surface pattern to mirror for `floor_blocked`.
- `internal/scheduler/scheduler.go:24-37` - `NotificationEmitter` interface (`Publish(event *NotificationEvent)`) + `NotificationEvent{ID, Timestamp, Type, Title, Message}` struct - DO NOT add fields to this struct; encode floor detail in `Type`/`Message` (comm/http has its own mirror type, `internal/comm/http/notification_handlers.go:49` — changing the shape crosses packages owned by branch 04).
- `internal/scheduler/persistence.go:243` - `func (s *Store) Update(job JobConfig) error`; `:284` `UpdateLastRun` (writes LastRunAt/LastError — the failure posture C2 relies on) - floor stamp rides `Update`.
- `internal/scheduler/jobs.go` - `JobConfig.FloorEndsAt *time.Time` field exists at the C1 insertion block (leaf 01; pre-01 anchor was :93, file shifted ~+15) - reader/only-writer is this leaf.
- `internal/comm/http/server.go:1925-1930` - scheduler routes (`GET /api/v1/scheduler/jobs` :1925, `POST` :1926, `DELETE /{id}` :1927, enable/pause/resume :1928-1930) - the e2e suite drives jobs through POST/DELETE + run via RPC `scheduler.run_now` (RegisterRPCHandlers, internal/scheduler/rpc.go — check `internal/scheduler/rpc.go` for the run-now method name before asserting it in the suite; the tool `schedule_run_now` exists at schedule_register.go:81).
- `e2e/manifest.json:1115` - `"suites": [` array starts; `:1491-1499` - the existing `scheduler` suite entry (name/dir/status/scenarios/note) - the new entry's shape.
- `e2e/manifest.json:108-112` - `path_map["internal/scheduler/"] = ["goal-loop","scheduler","tools-jobs"]` - append `"schedule-autoparity"`.
- `Makefile:1820-1826` - `e2e-fast-area` target: `go test -tags e2e -count=1 ./e2e/suites/$(AREA)/... -p 2` - the exact gate command.
- `e2e/suites/scheduler/delivery_test.go:1` - `//go:build e2e`; `:22-36` - imports + `github.com/bhodgens/meept/e2e/harness`; the fake LLM lives in the test process (comment :10-12) - reuse this harness shape verbatim.
- `docs/workflows/e2e-testing.md:35` - "MEEPT_HOME at a throwaway dir" suite contract.
- Rewake invariant: `internal/scheduler/rewake.go:69` (`publishRewake`) - untouched; the floor skips a DELIVERY, never a rewake of a completed job.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/constants.go
const DefaultDeliveryFloorSeconds = 60

// internal/scheduler/scheduler.go
func WithDeliveryFloor(d time.Duration) Option // d<=0 => DefaultDeliveryFloorSeconds; test-injection seam
// RunNow error while floor active (exact substring the e2e + unit tests pin):
//   fmt.Errorf("delivery floor active for job %s until %s", jobID, floorEndsAt.Format(time.RFC3339))
// NotificationEvent on every refusal (timed-skip or run-now-refusal):
//   Type: "floor_blocked"  (string constant floorBlockedNotificationType, unexported)
//   Title: "Job delivery blocked"
//   Message: fmt.Sprintf("Job %s is inside its %ds delivery floor until %s", jobID, floorSeconds, endsAt)
```

### What This Leaf Consumes

- [C1 ScheduleTarget] - `JobConfig.Target`, `Target.Kind` consts `TargetKindSession|NewOnce|New` (owner: 01/01-target-kind) - floor skip applies to target-kind agent jobs only.
- [C2 SessionMinter] - mint dispatch in `AgentJob.Execute` (owner: 01/02-agentjob-mint) - floor check runs BEFORE Execute so blocked fires mint nothing.
- [C4 Delivery floor - SELF, verbatim from master.md ### C4] - `const DefaultDeliveryFloorSeconds = 60`; `JobConfig.FloorEndsAt *time.Time json:"floor_ends_at,omitempty"`; every accepted delivery stamps `FloorEndsAt = now + floor`; RunNow refuses while `now < FloorEndsAt`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Failing floor unit tests (in-package, fast clock via injected floor) | Test: Create `internal/scheduler/delivery_floor_test.go` | `go test ./internal/scheduler/ -run 'TestDeliveryFloor' -p 2` | Build failure: `undefined: WithDeliveryFloor`; then RunNow accepts while floor active | All TestDeliveryFloor* pass | Given a job with FloorEndsAt = now+30s and floor=1s config-independent; When RunNow; Then error contains "delivery floor active" and the job never executed (bus saw no chat.request) |
| T2 | Constant + Option + refuse check | Modify: `internal/scheduler/constants.go`; `internal/scheduler/scheduler.go` (struct ~:43-60, Options ~:99-112, RunNow after :462) | `go test ./internal/scheduler/ -run 'TestDeliveryFloor_RunNowRefuses' -p 2` | RunNow dispatches inside floor | refusal + `floor_blocked` NotificationEvent on the emitter (fake emitter in test captures it); NO refusal when FloorEndsAt nil/past | Given FloorEndsAt in the past; When RunNow; Then dispatch proceeds exactly as today (D2) |
| T3 | Stamp on accepted delivery | Modify: `internal/scheduler/scheduler.go` (`executeJob` post-Execute success lane, ~:860-880 before the job_completed notif) | `go test ./internal/scheduler/ -run 'TestDeliveryFloor' -p 2` | FloorEndsAt never written | after a successful Execute of an agent job with Target set, `store.Get(id).FloorEndsAt` ≈ now+floor; jobs with nil Target are NOT stamped (legacy schedules keep firing at their own cadence — D2) | Given a target-kind agent job fires successfully; When the next RunNow happens 10s later with 60s floor; Then it refuses with floor error |
| T4 | Timed-path skip + notification | Modify: `internal/scheduler/scheduler.go` (`wrapJob`/`executeJob` entry, before Execute) | `go test ./internal/scheduler/ -run 'TestDeliveryFloor_TimedSkip' -p 2` | Due fire inside floor still executes | fire is skipped (no Execute, no chat.request), `floor_blocked` event published, one Warn log line | Given a new-kind job whose FloorEndsAt is future; When cron fires it; Then no mint occurred (fake minter call count unchanged) |
| T5 | Hermetic e2e gate suite | Create: `e2e/suites/schedule-autoparity/schedule_autoparity_test.go` (+ `helpers_test.go` if needed); Modify: `e2e/manifest.json` (`path_map["internal/scheduler/"]` :108-112 array + `suites[]` new entry after the `scheduler` entry at :1491-1499) | `make e2e-fast-area AREA=schedule-autoparity` | Suite absent / unregistered (`e2e-affected.sh` won't select it) | Both scenarios green: (a) new_once job delivers to a minted session, second delivery reuses same session_id, jobs.json shows target.session_id + last_run_session_id; (b) back-to-back run-now on a fresh target job hits the floor refusal and a `floor_blocked` notification appears in the menubar notifications stream OR daemon log evidence line | Given a live scratch daemon (fake LLM); When schedule_create an agent job with target kind new_once and run-now twice fast; Then one conversation receives both turns, second run-now errors with floor message |

**T1 worked expansion (failing test first):**

1. Write `internal/scheduler/delivery_floor_test.go` (package `scheduler`;
   reuse the in-package scheduler fixture from `receipts_test.go` — temp
   dataDir `t.TempDir()`, real `bus.MessageBus`). Fake emitter:

```go
type captureEmitter struct{ mu sync.Mutex; events []*NotificationEvent }
func (e *captureEmitter) Publish(ev *NotificationEvent) {
    e.mu.Lock(); defer e.mu.Unlock()
    e.events = append(e.events, ev)
}
```

   Cases:
   - `TestDeliveryFloor_RunNowRefuses`: schedule an agent job with
     `Target{Kind: TargetKindNew}` + fake minter + floor via
     `WithDeliveryFloor(60*time.Second)`; fire once (executeJob success
     stamps floor); `RunNow` again immediately -> error contains
     `"delivery floor active"`; emitter captured one event with
     `Type == "floor_blocked"`; minter call count still 1 (refusal minted
     nothing).
   - `TestDeliveryFloor_ExpiredAllows`: same, then manually
     `store.Update` with `FloorEndsAt = past`; RunNow proceeds (call count 2).
   - `TestDeliveryFloor_NilTargetNeverStamped`: legacy agent job (Target
     nil) executes; `store.Get(id).FloorEndsAt == nil`; RunNow accepts twice.
   - `TestDeliveryFloor_TimedSkip`: drive the floor window and invoke the
     timed dispatch seam (call `s.executeJob` directly with an
     `ExecutionOptions{}` tick like `claims_test.go` does, or via the
     registered wrapper — read `wrapJob` at scheduler.go:706 and pick the
     seam that lets the test hit the skip branch).
2. Verify failure: `go test ./internal/scheduler/ -run 'TestDeliveryFloor' -p 2`
   Expected RED: build error `undefined: WithDeliveryFloor`.
3. Implement T2-T4:
   - constants.go: `const DefaultDeliveryFloorSeconds = 60`.
   - scheduler.go struct: `deliveryFloor time.Duration` (zero -> default via
     a tiny `func (s *Scheduler) effectiveFloor() time.Duration` mirroring
     `EffectiveOneShotWindow` at internal/config/schema_scheduler.go:29).
   - RunNow: after the :460-462 overlap check, read
     `jobCfg := job.Config()` (already fetched at :463) and refuse when
     `jobCfg.FloorEndsAt != nil && time.Now().UTC().Before(*jobCfg.FloorEndsAt)`;
     unlock, publish `floor_blocked` event, return the pinned error.
   - executeJob success lane: if `cfg.Type == JobTypeAgent && cfg.Target !=
     nil && cfg.Target.Kind != "" && err == nil` -> `ends :=
     time.Now().UTC().Add(s.effectiveFloor())`; `cfg.FloorEndsAt = &ends`;
     `s.store.Update(cfg)` best-effort with Warn on error (no I/O under
     `s.mu` — executeJob bookkeeping already runs unlocked).
   - Timed entry: in `wrapJob`/`executeJob` BEFORE calling `job.Execute`,
     same condition family (`Target` set) + floor active -> skip Execute,
     Warn, publish `floor_blocked`. Keep the skip OUT of the no-target path
     entirely so non-target jobs (and ALL other job types) are
     byte-identical.
4. Verify: `go test ./internal/scheduler/ -run 'TestDeliveryFloor' -p 2` then
   whole package `go test ./internal/scheduler/ -p 2` (existing pins green)
   and `go build ./...`.

**T5 worked expansion (e2e):**

1. `mkdir e2e/suites/schedule-autoparity`; write the test file with
   `//go:build e2e` header; package clause `scheduleautoparity` (the dir
   precedent is package-name-matches-dir: `e2e/suites/scheduler/
   delivery_test.go:22` is `package scheduler`).
2. Scenarios (IDs pinned in manifest):
   - `autoparity-01` new_once target: create job via RPC (mirror
     delivery_test.go's daemon boot + RPC client calls; job_start tool
     unavailable — use the scheduler RPC `scheduler.add_job` / HTTP
     `POST /api/v1/scheduler/jobs`), run-now, wait for fake-LLM receipt,
     inspect `$MEEPT_HOME/scheduler/jobs.json` for
     `target.session_id` + `last_run_session_id` + delivered receipt;
     run-now a second time AFTER clearing floor via config overlay if the
     suite needs the second fire, else assert the floor refusal instead.
   - `autoparity-02` floor refusal: two fast run-nows; second returns the
     floor error at the RPC/HTTP surface; daemon log contains the skip/refuse
     line.
   - `delivery_floor_seconds` overlay: set `[scheduler]`-adjacent floor to 1s
     via `harness.WithConfigOverlay` (e2e/harness/daemon.go:149) where the
     suite wants fast repeat fires — if the overlay has no scheduler floor
     key yet (config knob deliberately NOT in this leaf, see Notes), fall
     back to `store`-level floor clearing via the delete/recreate trick and
     note it.
3. Register in `e2e/manifest.json`: add
   `"schedule-autoparity"` to `path_map["internal/scheduler/"]` (:108-112)
   and a `suites[]` entry after line :1499:
   `{"name":"schedule-autoparity","dir":"e2e/suites/schedule-autoparity","status":"implemented","scenarios":["autoparity-01 ...","autoparity-02 ..."]}`
4. Verify: `make e2e-fast-area AREA=schedule-autoparity` (full build + sandbox
   daemon; first run compiles binaries).
   Expected: PASS, <5 min.

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] C4 verbatim: `DefaultDeliveryFloorSeconds = 60` in constants.go; stamp `now+floor` on every accepted TARGET-kind delivery; RunNow refusal message pinned by both unit + e2e tests
- [ ] Nil-Target / non-agent jobs never stamped, never refused (D2 byte-identity)
- [ ] Floor check precedes the mint (no orphan sessions on blocked fires) — pinned by minter call-count assertion
- [ ] `NotificationEvent` struct unchanged; `floor_blocked` rides existing emitter surface; `NotificationEmitter` stays optional (nil-guard before every Publish)
- [ ] No store I/O under `s.mu` (mutexio rule) in stamp/refusal paths
- [ ] e2e suite green via `make e2e-fast-area AREA=schedule-autoparity`; manifest registered (path_map + suites[])
- [ ] `go test ./internal/scheduler/ -p 2` fully green; `go build ./...` clean
- [ ] Only owned files touched: `internal/scheduler/constants.go`, `internal/scheduler/scheduler.go`, `internal/scheduler/delivery_floor_test.go` (create), `e2e/suites/schedule-autoparity/*` (create), `e2e/manifest.json` (modify)
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** unit command + `make e2e-fast-area AREA=schedule-autoparity`; last 20 lines of each
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Floor applies ONLY to target-kind agent jobs; legacy path provably untouched (read the diff with D2 in mind)
- [ ] Stamp site is the SUCCESS lane only (a failed Execute must not lock the job out for 60s of retries) — cross-check against C2's failure posture: failed deliveries retry, so stamping on error would deadlock recovery; master's "every accepted delivery" means delivered, not attempted
- [ ] Timed-skip leaves the claim/watermark bookkeeping (advanceLastWake, claims.go) consistent — a skipped fire must not wedge catch-up: verify which lane owns the tick advance and confirm the skip path behaves like the existing no-subscriber posture
- [ ] `floor_blocked` events never emitted when `notifEmitter == nil`
- [ ] e2e suite uses only harness primitives that exist (no invented Stop/Restart API — restart via pidfile kill like e2e/suites/scheduler/delivery_test.go)
- [ ] manifest.json stays valid JSON (`python3 -m json.tool e2e/manifest.json`); scenarios array non-empty
- [ ] Do NOT commit happened — tree left dirty

Output: APPROVED or specific gaps with file + line references.

## Notes

- The master's C4 mentions `[scheduler] delivery_floor_seconds`
  configurability, but `SchedulerConfig`
  (internal/config/schema_scheduler.go:14-25) has no such knob and config
  files are NOT in this leaf's ownership. This leaf ships the constant +
  an unexported `WithDeliveryFloor` Option as the test seam; the config knob
  is flagged to the orchestrator as an OPEN ITEM (needs a config-owning
  leaf's group slot or a branch-05 pickup) — do NOT expand this leaf to
  edit internal/config.
- "NotificationEvent surface" was interpreted as: reuse the existing
  `notifEmitter` with a new `floor_blocked` type (no struct changes, since
  internal/comm/http/notification_handlers.go:49 mirrors the shape and
  branch 04 owns client-visible payload growth). If the orchestrator meant
  a different surface, amend this leaf before dispatch, not mid-run.
- ReminderJob publishes `reminder.<channel>` topics (jobs.go:943, default
  channel `"notification"` at jobs.go:899) and `scheduler.reminder`
  (:953) — there is NO `notifications.send` topic in the codebase (the
  brief's anchor was wrong; verified by repo-wide grep). This leaf does not
  touch ReminderJob at all.
- If `executeJob`'s success bookkeeping proves hard to hit with a target
  job without importing leaf 02's internals, write the stamp helper as
  `func (s *Scheduler) stampDeliveryFloor(jobID string)` so the unit test
  can drive it directly — keep it unexported.
- Floor is deliberately NOT applied to the rewake/hook.async_rewake lane
  (rewake.go:69) — pinned invariant; rewake stays a broadcast.
