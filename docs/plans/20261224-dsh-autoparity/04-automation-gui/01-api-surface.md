# Leaf 04/01 — Scheduler HTTP API Surface (Go)

Do NOT commit - the orchestrator handles all git operations.

## Meta

- **Parent:** ./orchestrator.md
- **Budget:** wall [20m] | tool calls [90] | thinking [low]
- **Estimated Context:** ~35K tokens (3 Go files read + 1 test write + 1 handler file edit)
- **Concurrency Group:** solo (serial head of branch 04; no other leaf runs during you)
- **Language:** Go ONLY. Touch no Dart.

## Goal

Add the three missing scheduler HTTP routes the Automations GUI consumes —
`GET /api/v1/scheduler/jobs/{id}`, `POST /api/v1/scheduler/jobs/{id}/run`,
`GET /api/v1/scheduler/jobs/{id}/history?limit=&before=` — and extend the
list/detail JSON with the branch-01/02/03 `JobConfig` fields
(`target`, `floor_ends_at`, `permission`, `updated_at`,
`last_run_session_id`) so the GUI has one source of truth. Existing six
routes stay byte-identical in behavior.

## Context

The GUI leaf (04/02) needs run-now + history + richer job JSON. The RPC
surface already has run/get (`internal/scheduler/rpc.go:33-34`); HTTP does
NOT proxy RPC — it goes through `internal/services.SchedulerService`
(verified below). Wire the new routes to the SAME underlying Scheduler
methods the RPC handlers call (`RunNow`, `GetJob`, `Store().Get` for the
config incl. `DeliveryHistory`). No new Scheduler methods, no new RPC
methods.

## Verified Anchors

All re-verified 2026-12-24 in `.hermes/worktrees/dsh-autoparity`
(commit tree of branch `plan/dsh-autoparity`). Corrections vs the dispatch
brief are marked.

- Routes block: `internal/comm/http/server.go:1925-1930` — exactly six
  `scheduler/jobs` routes registered via Go 1.22 pattern mux
  (`mux.HandleFunc("GET /api/v1/scheduler/jobs/{id}/pause", ...)`); the
  `{id}` path value is read with `r.PathValue("id")`
  (`api_handlers.go:1339`). NEW lines append after :1930.
- Handlers: `internal/comm/http/api_handlers.go` — section header
  `// ===== Scheduler Endpoints =====` at :1292;
  `handleSchedulerListJobs` :1294 (brief said ~1293 — corrected to 1294,
  the func line); `handleSchedulerAddJob` :1313;
  `handleSchedulerRemoveJob` :1334; `handleSchedulerEnableJob` :1355;
  `handleSchedulerPauseJob` :1386; `handleSchedulerResumeJob` :1407;
  section ends :1421 (next section `// ===== Model Endpoints =====` :1423).
  New handlers append within the section, before the Model header.
  - **CORRECTED (brief assumption):** HTTP does NOT proxy RPC.
    `handleSchedulerListJobs` calls
    `s.services.Scheduler.ListJobs(r.Context())` (`api_handlers.go:1301`)
    — a direct service call. `s.services.Scheduler` is a
    `*services.SchedulerService` (`internal/comm/http` server wiring;
    daemon injects at `internal/daemon/daemon.go:1312` via
    `nilSafeScheduler`).
- Serialization today (the delta you close):
  `SchedulerService.ListJobs` (`internal/services/scheduler_service.go:34`)
  maps `[]scheduler.JobInfo` (`internal/scheduler/jobs.go:230-241`:
  id, name, type, schedule, enabled, next_run, last_run, last_error,
  run_count, is_running) into `[]services.ListJobsResponse`
  (`scheduler_service.go:21-31`) which DROPS `type`. The list JSON has NO
  target/floor/permission/updated_at/last_run_session_id. `JobConfig`
  (`internal/scheduler/jobs.go:52-93`) carries
  `Timing *TimingSpec` (:77), `OneShotFailed`/`OneShotFiredAt` (:87-88),
  `LastDelivery` (:92), `DeliveryHistory *DeliveryHistory` (:93) — the
  C1/C3/C4/posture fields (`Target`, `LastRunSessionID`, `UpdatedAt`,
  `FloorEndsAt`, `Permission`) land from branches 01/02/03; read
  `internal/scheduler/jobs.go` at dispatch time and include exactly the
  ones present, omitting (never inventing) absent ones.
- Scheduler methods (wire to these, nothing else):
  - `RunNow(jobID string) error` — `internal/scheduler/scheduler.go:440`
    (guards: not-running, job-not-found, already-running; C4 floor check
    lands here via branch 01 — you do not re-implement it).
  - `GetJob(jobID string) (JobInfo, bool)` — `scheduler.go:594`.
  - `Store() *Store` — `scheduler.go:1067`; `Store().Get(id)` ->
    `(JobConfig, bool)` — `internal/scheduler/persistence.go:212`.
  - RPC precedents for the same wiring: `RPCHandler.RunJob`
    (`internal/scheduler/rpc.go:212`, calls `h.scheduler.RunNow(p.JobID)`
    :221), `RPCHandler.GetJob` (`rpc.go:239`, returns `{"job": info}` +
    `{"config": cfg}` from `Store().Get`, :257-261).
  - History getter: **CORRECTED (brief asked to confirm):** no dedicated
    `Scheduler.DeliveryHistory(jobID)` method exists. The getter IS
    `Store().Get(jobID)` -> `cfg.DeliveryHistory` (`jobs.go:93`), a
    `*DeliveryHistory` (`internal/scheduler/receipts.go:59-61`, struct
    with `Records []ScheduleDeliveryReceipt`, most-recent-first kept,
    bounded `MaxDeliveryHistoryRecords = 200` / 30 days, receipts.go:54-57).
    Receipt JSON fields (`receipts.go:36-51`): `schedule_id`,
    `scheduled_at`, `occurrence_at`, `delivered_at`, `message_id`,
    `target_session_id`, `prompt`, `status`, `recovery_note`.
- **Missing today (verified):** `grep -n '/run\|/history' server.go` finds
  NO scheduler run/history route; no single-job GET. All three are yours.
- Test precedent (hermetic): `internal/comm/http/intake_handlers_test.go`
  — handler-direct: `s := &Server{}` + `httptest.NewRequest` +
  `httptest.NewRecorder` + assert code/body (:15-27 nil seam 503 pin);
  `fakeRPCCall` seam defined `activity_handlers_test.go:14-21`. For a
  LIVE scheduler fixture: daemon-side precedent
  `internal/daemon/intake_wiring_gate_test.go:54-66` builds a real
  `scheduler.NewScheduler(...)` in-test; NewScheduler is
  `internal/scheduler/scheduler.go:141`, `NewStore(dataDir)`
  `persistence.go:40` — use `t.TempDir()`. There is NO existing
  scheduler-adjacent HTTP test file (verified via
  `ls internal/comm/http/*_test.go`) — you create
  `internal/comm/http/scheduler_api_test.go`.
- Envelope helpers: `s.writeJSON(w, code, v)`, `s.writeError(w, code,
  msg)`, `s.readJSON(w, r, &req)`, `s.handleServiceError(w, err)` — all
  used by the six existing handlers (see :1301-1310).
- Service error shape: `wrapError("scheduler", "ListJobs",
  ErrUnavailable)` (`scheduler_service.go:35-37`); error codes in
  `internal/services/errors.go`.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Consumed by 04/02 (tab/list/run button) and 04/03 (detail/records). These
exact shapes are FROZEN for those leaves:

1. `POST /api/v1/scheduler/jobs/{id}/run`
   - 200 `{"success": true, "job_id": "<id>"}`
   - 404 `{"success": false, "job_id": "<id>", "error": "job not found: <id>"}`
   - 409/500 on other `RunNow` errors:
     `{"success": false, "job_id": "<id>", "error": "<RunNow error>"}`
     (C4 floor refusal and "job already running" surface here as the
     error string; use 409 when the error mentions already running or
     floor refusal, else 500).
2. `GET /api/v1/scheduler/jobs/{id}/history?limit=<int>&before=<RFC3339>`
   - 200 `{"success": true, "job_id": "<id>", "deliveries": [ ...up to
     limit most-recent-first, each the ScheduleDeliveryReceipt JSON
     verbatim... ], "error": ""}`; `limit` default 50 max 200
     (`MaxDeliveryHistoryRecords`); `before` filters
     `scheduled_at < before`. Unknown id -> 404
     `{"success": false, ..., "error": "job not found: <id>"}`.
3. `GET /api/v1/scheduler/jobs/{id}`
   - 200 `{"job": <ListJobsResponse shape>, "config": <JobConfig>}` —
     same envelope as RPC `scheduler.get_job` (rpc.go:257-261); 404
     `{"error": "job not found: <id>"}`.
4. List/detail JSON gains: extend `services.ListJobsResponse` with
   additive omitempty fields mirroring `JobConfig`: `type` (restore the
   dropped one), `timing` (`*scheduler.TimingSpec` passthrough),
   `one_shot_failed` (bool, omitempty), and — ONLY if present in
   `JobConfig` in this tree at dispatch time — `target`,
   `last_run_session_id`, `floor_ends_at`, `updated_at`, `permission`.
   Populate from `Store().List()` merged with `Scheduler.ListJobs()`
   runtime state (next_run/is_running come from the engine, the rest from
   config). Additive only: existing six keys unchanged
   (D2 "augment, nothing breaks").

### What This Leaf Consumes (IDs + signatures only)

- C1: `Target *ScheduleTarget` / `LastRunSessionID string` on JobConfig
  (branch 01).
- C3: `UpdatedAt *time.Time` on JobConfig (branch 05/02).
- C4: `FloorEndsAt *time.Time`; `func (s *Scheduler) RunNow(jobID string)
  error` refuses inside floor (branch 01/03).
- C6-permission: `Permission string` on JobConfig (branch 03).
- Existing: `func (s *Scheduler) ListJobs() []JobInfo` (scheduler.go:555),
  `func (s *Scheduler) GetJob(jobID string) (JobInfo, bool)`
  (scheduler.go:594), `func (st *Store) Get(id string) (JobConfig, bool)`
  (persistence.go:212 — receiver name verify at dispatch; the grep shows
  the method set on `*Store`).

If a consumed field is not yet in `JobConfig` (sibling branches may land
after you), serialize WITHOUT it and add a
`// TODO(04/branch01): include <field> once JobConfig gains it` marker —
the orchestrator closes it at branch integration. Never add the field to
`internal/scheduler` yourself; that file is not yours.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| 01a | Register 3 routes | internal/comm/http/server.go (:1930 block ONLY) | `go build ./internal/comm/http/` | handlers undefined -> compile fail | 3 lines added, build green | Given existing 6 routes, when appending 3, then mux compiles and routes dispatch |
| 01b | Run-now handler | api_handlers.go (append after :1421), services/scheduler_service.go (`RunJob`) | `go test ./internal/comm/http/ -run TestSchedulerRunJobHTTP -p 2` | no handler func | 200/404/409 matrix passes | Given a job in a real Scheduler, when POST run, then RunNow was reached (job RunCount/last_run moved or fake asserts call) |
| 01c | History handler + service method | api_handlers.go, scheduler_service.go | `go test ./internal/comm/http/ -run TestSchedulerHistoryHTTP -p 2` | no handler | limit/before honored, receipts verbatim | Given Store().Get cfg with 3 receipts, when GET history?limit=2, then 2 deliveries, most recent first |
| 01d | Single-job GET handler | api_handlers.go, scheduler_service.go | `go test ./internal/comm/http/ -run TestSchedulerGetJobHTTP -p 2` | no handler | `{job, config}` envelope, 404 on unknown | Given job id, when GET /jobs/{id}, then config.delivery_history/target keys per Task 01e |
| 01e | List/detail field gains | scheduler_service.go structs + mapping | `go test ./internal/comm/http/ -run TestSchedulerListFields -p 2` | ListJobsResponse lacks type/target | additive keys present, old keys byte-stable | Given a job with Target set, when GET /jobs, then item has `target.kind` |
| 01f | Test file | internal/comm/http/scheduler_api_test.go (NEW) | `go test ./internal/comm/http/ -run TestScheduler -p 2` | n/a (this IS the gate) | all above green | hermetic: temp store, no daemon, no network |

Steps (exact commands):

```bash
cd /Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity
# 1. read current JobConfig field set before writing serializers
sed -n '52,100p' internal/scheduler/jobs.go
# 2. edit: append 3 mux lines after server.go:1930; append handlers after
#    api_handlers.go:1421 (before '// ===== Model Endpoints =====');
#    extend SchedulerService with RunJob/GetJob/JobHistory methods that
#    call s.scheduler.RunNow / GetJob+Store().Get / Store().Get->DeliveryHistory
go build ./internal/comm/http/ ./internal/services/
# 3. write scheduler_api_test.go: fixture =
#    real scheduler.NewScheduler(config.SchedulerConfig{...}, bus) +
#    Store at t.TempDir() (pattern: internal/daemon/
#    intake_wiring_gate_test.go:54; services.NewSchedulerService(sched))
#    + &Server{services: <registry>} — the registry type is
#    services.ServiceRegistry with field `Scheduler *SchedulerService`
#    (internal/services/service.go:44; built from
#    `cfg.Scheduler != nil` -> `NewSchedulerService(cfg.Scheduler)` at
#    service.go:164-165; daemon injection: internal/daemon/daemon.go:1312).
#    Handler-direct calls, httptest.NewRequest/Recorder
#    (pattern: intake_handlers_test.go:15-27).
go test ./internal/comm/http/ -run TestScheduler -p 2
# 4. regression on the six untouched routes + endpoint count gates:
go test ./internal/comm/http/ -p 2
```

Service-layer additions go in `internal/services/scheduler_service.go`
(append methods after :239 `ResumeJob`) — allowed: the file is part of
your HTTP-surface ownership per the orchestrator's Field-level ownership
("may extend response structs / service methods; services layer is part of
the Go HTTP surface").

## Self-Verification Checklist

- [ ] `git diff --stat` touches ONLY: server.go (3 lines), api_handlers.go,
      scheduler_service.go, scheduler_api_test.go. Nothing else — NOT
      internal/scheduler/*, NOT ui/**.
- [ ] Existing six routes: their handler funcs unchanged (`git diff
      api_handlers.go` shows additions only below line 1421).
- [ ] Run route calls `Scheduler.RunNow` exactly (no re-implementing the
      floor/overlap guards).
- [ ] History never returns more than `MaxDeliveryHistoryRecords`;
      `limit` clamped; receipts passed through verbatim (no field
      renaming — the Dart leaves parse these keys literally).
- [ ] Additive JSON only: no existing key renamed/removed; `omitempty` on
      all new pointer fields.
- [ ] `go vet ./internal/comm/http/ ./internal/services/` clean.
- [ ] Tests hermetic: `t.TempDir()` store, no daemon spawn, no clock
      sleeps beyond instant RunNow error paths (RunNow against a stopped
      scheduler returns "scheduler not running" — Start it in the fixture
      or assert the error path; prefer `sched.Start(ctx)` + defer Stop).
- [ ] **DO NOT COMMIT.**

## Completion Report Format

```
STATUS: complete|blocked
files: <path:line-count-delta list>
routes_added: [GET .../jobs/{id}, POST .../jobs/{id}/run, GET .../jobs/{id}/history]
fields_added: <which of target/floor_ends_at/permission/updated_at/last_run_session_id existed in JobConfig at dispatch and were serialized; which were absent -> TODO markers>
test_output: <tail of `go test ./internal/comm/http/ -run TestScheduler -p 2`>
deviations: <any anchor drift found while working>
```

## Review Checklist (For Review Agent)

- [ ] Every Verified Anchors line still matches the tree (spot-check 3).
- [ ] No edits outside owned files; `git diff` line-count for server.go == +3.
- [ ] Envelope shapes match "What This Leaf Exposes" character-for-character
      (04/02/03 hard-code these keys).
- [ ] 404 vs 503 posture: nil-service -> 503 "scheduler service not
      available" (same as existing handlers); unknown id -> 404.
- [ ] Test genuinely exercises limit/before, not just happy path.
- [ ] `go test ./internal/comm/http/ -p 2` full-package green (no collateral).

## Notes

- Brief drift corrections (also in orchestrator Notes): HTTP proxies RPC
  is FALSE (direct service call); `handleSchedulerListJobs` at :1294 not
  ~1293; no Scheduler-level history getter exists — `Store().Get` +
  `JobConfig.DeliveryHistory` IS the getter; RPC run_job/get_job exist at
  rpc.go:33-34 with handler funcs at :212/:239.
- Do not add OpenAPI/docs JSON unless the repo's route-count gate demands
  it (none found: reviews_endpoint_count_test.go is about review verdicts,
  not routes — verified).
