# leaf 02/01 — schedule_update tool + UpdateJob patch/conflict (C3)

## DISPATCH

Implement every task below with TDD. **DO NOT COMMIT. DO NOT run
`git add`.** The control agent reviews, verifies, and commits. Worktree:
`.hermes/worktrees/dsh-autoparity` (branch `plan/dsh-autoparity`). All
`go test` commands take `-p 2` (macOS ephemeral-port rule).

## Meta

- Parent: ./orchestrator.md (read Interface Contracts + Open Questions
  first; also ../master.md §C3)
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Estimated Context:** 90K
- **Concurrency Group:** A (first; 02 and 03 dispatch only after this
  leaf's commit)

## Goal

Ship dsh-parity schedule editing: the scheduler-package entry point
`Scheduler.UpdateJob` implementing contract C3 (patch semantics,
optimistic-concurrency conflict, UpdatedAt advance, live re-register on
Timing change, committed-occurrence preservation on equivalent edits), and
the model-facing `schedule_update` tool registered through the scheduler
provider.

## Context

dsh's schedule `edit` is a PATCH with optimistic concurrency. meept today
has no update tool at all: the lifecycle primitives are `PauseJob`
(`internal/scheduler/scheduler.go:631`), `ResumeJob` (`:654`),
`Unschedule` (`:413`), `RunNow` (`:440`) and `Store.Update(job JobConfig)`
(`internal/scheduler/persistence.go:243`) — no field-level patch, no
conflict notion, and `ExpectedUpdatedAt` appears nowhere in
`internal/scheduler` (absence pin: verified 2026-12-24, `grep -rn
ExpectedUpdatedAt internal/scheduler internal/tools` → zero hits; this leaf
introduces the concept via the `expected_updated_at` param + `*time.Time`
arg). Prerequisite merged from branch 05/02: `JobConfig.UpdatedAt
*time.Time` (`json:"updated_at,omitempty"`, UTC). Prerequisite merged from
branch 01/01: `ScheduleTarget` (C1) on `JobConfig` — this leaf's `Target
*ScheduleTarget` patch field consumes it.

The 05/02 `UpdatedAt` advance rule contradicts the brief (orchestrator
Open Questions Q1). Default pinned here: **UpdateJob-only advance** —
`Store.SetEnabled` / `Store.UpdateLastRun` leave `UpdatedAt` alone; only
`UpdateJob` writes it (and `Store.Update` persists whatever UpdateJob set).
Pin this behavior in Task 1's tests; flag it OPEN-QUESTION in the
completion report so the control agent collects the owner ruling before
merge.

## Verified Anchors (grep-confirmed 2026-12-24, trust over the brief)

- `internal/tools/builtin/schedule_register.go` — `SetSchedulerProvider`
  **:56** (brief said ~57), `Discover()` **:75** returns **11** tools
  **:76-88**, `PermissionClass()` `RiskMutating` **:94-95**.
- `internal/tools/builtin/tool_schedule_create.go` — `Name()`
  `schedule_create` **:38**, `Category()` `"scheduling"` **:40**,
  `Parameters()` **:46** (schedule :56-58 with the 6-field-seconds claim;
  timing :59-61; required `[name, job_type]` :99), `ScheduleCreateResult`
  **:96-101** `{Success, JobID, Name, Error}`, `Execute` **:104**,
  `cfg := scheduler.JobConfig{` **:146**, `ParseTiming` call **:163**,
  `t.sched.ScheduleConfig(cfg)` **:273** (`ScheduleConfig` at
  `scheduler.go:397`).
- `internal/tools/builtin/tool_cron_create.go` — `Name()` :29,
  interval enum :47-48, `cron_expr` "sec min hour dom month dow" :52.
  No `tool_schedule_get.go` file exists — **`ScheduleGetTool` lives in
  `tool_schedule_list.go`**: struct :128, `Name()` :137, `Execute()`
  :158, and its result is the bare **`ScheduledJobInfo`** struct
  (:52-63: `ID, Name, Type, Schedule, Enabled, NextRun *string,
  LastRun *string, LastError, RunCount, IsRunning`), NOT a wrapper with
  `{success,...}`. Mirror THAT shape (brief's "job mirrors the
  schedule_get result shape" + `{success, job, error}` envelope).
- `internal/tools/builtin/tool_schedule_delete.go` — hosts
  delete/pause/resume/run-now tools: `Name()` :24/:95/:166/:237; pause
  calls `sched.PauseJob` :139, resume `sched.ResumeJob` :210, delete
  `sched.Unschedule` :68, run-now `sched.RunNow` :281. Result structs
  `SchedulePauseResult` :123 / `ScheduleResumeResult` :196
  `{Success, JobID, Error}`. Error string constants
  `errSchedulerNotAvailable` / `errJobIDRequired` at
  `internal/tools/builtin/schema_constants.go:59-60`; param name consts
  `schemaPropJobID` :21, `schemaPropName` :32, `schemaPropPrompt` :48,
  `schemaPropCommand` :13.
- Re-register mirror: `Scheduler.registerJobEntry` `scheduler.go:697`
  (Timing→`RegisterTimingVia` `timing.go:1081`, else `cron.AddFunc`),
  used by ResumeJob :669; entry map `s.entryIDs`, live jobs `s.jobs`.
  `Scheduler.Store()` accessor `scheduler.go:1067`.
- `JobConfig` fields (jobs.go :52-90): `Schedule`, `Timing *TimingSpec`
  (:77), `Enabled`, `RunCount int64`, `LastRunAt *time.Time`,
  `LastError`, `OneShotFailed`, `OneShotFiredAt`, `LastDelivery`,
  `DeliveryHistory`. Type-specific payloads: `AgentConfig`
  (`AgentJobConfig.Prompt`, jobs.go :98+), `ShellConfig` (command +
  working dir — read the struct before patching), `ReminderConfig`.
- `tools.Tool` interface `internal/tools/interface.go:24` (Name,
  Description, Parameters, Execute, IsReadOnly, IsConcurrencySafe,
  TimeoutMs; `Category()` via Categorizer :188, `tools.GetCategory` :192;
  embed `tools.ToolDefaults`, `tools.TerminatingTool` precedent
  `tool_schedule_list.go:193-199`).
- Registration gates that MUST see the new name (verified enumerations):
  - `internal/daemon/toolproviders_wiring_test.go:34`
    `schedulerToolsViaProvider` list (7 names) + exact count check :85 —
    add `"schedule_update"` here (build tag `toolprov_gate`, :1).
  - `internal/agent/executor.go:281` `ToolActionMap` — add
    `"schedule_update": "task_write"` next to the schedule family
    (:397-400, :607-610); without it the tool is registered-but-inert
    per `internal/daemon/registry_parity_completeness_test.go:1-40`.
  - `internal/agent/tool_action_completeness_test.go:161` pinned-granted
    list — add the name.
  - `internal/config/schema_agent.go:234` `DefaultAlwaysFullTools()`:
    contains no schedule_* names (verified) — add `"schedule_update"`
    ONLY if you want indexed-mode schema guarantee; decision: add it
    (edit surface must never ship stubbed under indexed mode; the file
    budget counts this as one of the four).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- **C3-impl** `Scheduler.UpdateJob(id, JobPatch, *expectedUpdatedAt)` +
  `JobPatch` + `ErrScheduleConflict` (verbatim C3 text in parent).
  Consumers: branch 04 HTTP PATCH surface, test leaf F4 e2e.
- **schedule_update tool** (params/result shape in parent Interface
  Contracts; `job` = `ScheduledJobInfo`).
- Registration deltas: `schedulerToolsViaProvider` + ToolActionMap +
  pinned-granted list (anchors above).

### What This Leaf Consumes

- C1 `ScheduleTarget` (01/01) — patch `Target` field.
- C3 `UpdatedAt` primitive (05/02) — conflict compare + advance.
- `scheduler.ParseTiming` (`timing.go:142`) — string→`TimingSpec` for the
  `timing` param (same as create tool :163).
- `Scheduler.ValidateSchedule` (`scheduler.go:1042`) — cron validation.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | `UpdateJob` + `JobPatch` + `ErrScheduleConflict` with C3 semantics | `internal/scheduler/update_job.go` (NEW) | `go test ./internal/scheduler/ -run TestUpdateJob -p 2` | `UpdateJob` undefined (compile fail) | 5 pins green | Given a persisted job, when UpdateJob patches name only with stale expectation, then ErrScheduleConflict; when expectation nil or matching, then patch applied, UpdatedAt advanced UTC, entryID unchanged |
| T2 | `schedule_update` tool | `internal/tools/builtin/tool_schedule_update.go` (NEW) | `go test ./internal/tools/builtin/ -run TestScheduleUpdate -p 2` | tool file absent | params + envelope + get-shape job green | Given scheduler nil → `{success:false,error:"scheduler not available"}`; given unknown id → job-not-found error string; given valid patch → `{success:true, job:{...ScheduledJobInfo}}` |
| T3 | Provider + permission registration | `internal/tools/builtin/schedule_register.go`, `internal/agent/executor.go`, `internal/config/schema_agent.go` | `go test -tags toolprov_gate ./internal/daemon/ -run MigratedGroups -p 2` | count pin 11≠12 | list contains `schedule_update` after cron_create; ToolActionMap resolves task_write | Given RegisterAll(scheduler), when Discover walks, then 12 tools incl. schedule_update |
| T4 | Completeness-list sync | `internal/daemon/toolproviders_wiring_test.go`, `internal/agent/tool_action_completeness_test.go` | `go test ./internal/daemon/ ./internal/agent/ -run 'MigratedGroups|RegisteredToolResolves|PinnedGranted' -p 2` | name missing from pinned lists | both green | Given the H7-class gates, when enumerating, then schedule_update resolves end-to-end |

(Enumerated files = 5 code + 2 test-pin appends, exceeding the ≤4
changed-files convention. Surfaced deviation, not silent: the two
test-file appends ride as pins per the parent Notes convention
(impl ≤4: update_job.go, tool_schedule_update.go, schedule_register.go,
executor.go), and `internal/config/schema_agent.go` (T3) is the
designated drop-first file if the control agent enforces the cap hard —
it only affects indexed-mode schema stub policy for the new tool.)

### TDD steps

**T1.** Append to `internal/scheduler/scheduler_test.go` (existing file —
in-package pins are the established scheduler pattern; no new unit test
file):

```go
func TestUpdateJob_PatchNilKeepsAndAdvancesUpdatedAt(t *testing.T) { /* store-backed sched; ScheduleConfig a job; UpdateJob(id, JobPatch{Name: ptr("n2")}, nil); assert name changed, other fields byte-identical, res.UpdatedAt != nil && UTC, second call advances strictly */ }
func TestUpdateJob_ConflictDetectsStaleExpectation(t *testing.T) { /* stale := earlier UpdatedAt; UpdateJob(..., &stale) errors Is ErrScheduleConflict; job unchanged */ }
func TestUpdateJob_NilRowExpectationConflicts(t *testing.T) { /* pre-05/02 row (UpdatedAt nil) + non-nil expectation => ErrScheduleConflict */ }
func TestUpdateJob_ScheduleTimingMutuallyExclusive(t *testing.T) { /* patch{Schedule:ptr(cron)} clears cfg.Timing; patch{Timing:&spec} clears cfg.Schedule (normalized string present) */ }
func TestUpdateJob_EquivalentEditKeepsCommittedOccurrence(t *testing.T) { /* live cron entry; name/prompt-only patch; entryIDs[id] identical before/after */ }
```

Run RED (compile failure is the honest RED here — `UpdateJob`
undefined). Implement `update_job.go`:

```go
var ErrScheduleConflict = errors.New("schedule_conflict")

type JobPatch struct {
    Name         *string
    Schedule     *string
    Timing       *TimingSpec
    Enabled      *bool
    Prompt       *string
    Command      *string
    WorkingDir   *string
    Target       *ScheduleTarget
    FloorSeconds *int
}

func (s *Scheduler) UpdateJob(id string, patch JobPatch, expectedUpdatedAt *time.Time) (JobConfig, error)
```

Algorithm (mirror `PauseJob`/`ResumeJob` lock discipline, s.mu + no I/O
outside store call): look up live `s.jobs[id]` (fall back
`s.store.Get(id)` for a persisted-but-unloaded/paused job — decide and
document; paused jobs are NOT in `s.jobs`? verify against
`PauseJob` :631-650 which only removes the CRON entry, job stays in
`s.jobs`); read stored cfg; conflict compare on `cfg.UpdatedAt`; apply
non-nil fields onto cfg (prompt→`cfg.AgentConfig.Prompt` guarded
nil-config, command/working_dir→`cfg.ShellConfig` — READ `jobs.go:92-140`
for exact field names first); schedule/timing XOR normalization exactly
as the create tool does (copy `tool_schedule_create.go:155-172` logic:
`ParseTiming` / `ValidateSchedule`, normalized cron string stays in
`Schedule`); set `cfg.UpdatedAt = ptr(time.Now().UTC())`; persist via
`s.store.Update(cfg)`; if timing/schedule changed AND id in `s.entryIDs`:
`s.cron.Remove(old)`, `s.registerJobEntry(job)`, reinsert entryID; else
leave entry untouched. Return cfg.

**T2.** New `tool_schedule_update.go` following the create-tool file
shape exactly (struct embeds `tools.ToolDefaults`, `Name()
"schedule_update"`, `Category() "scheduling"`, `TerminateHint true`,
`IsReadOnly` false, `IsConcurrencySafe` false). `Parameters()`:
`job_id` required + optional `name`, `schedule`, `timing`, `prompt`,
`command`, `working_dir`, `target_kind` (enum `session,new_once,new`),
`target_session_id`, `floor_seconds` (number), `expected_updated_at`
(string RFC3339 — REQUIRED-by-convention passthrough; empty = no
precondition), `enabled` (boolean). Execute: nil-sched guard →
`errSchedulerNotAvailable`; parse `expected_updated_at` (RFC3339 error →
visible error result); build `JobPatch` (target: only when `target_kind`
present — assemble C1 `ScheduleTarget` exactly like branch 01's create
path); call `UpdateJob`; `errors.Is(err, scheduler.ErrScheduleConflict)`
→ result `error:"schedule_conflict"` verbatim token so the model can
react (re-get + retry); success → `ScheduleUpdateResult{Success:true,
Job: scheduledJobInfoFrom(cfg-or-GetJob)}` — factor a tiny helper building
`ScheduledJobInfo` (it is duplicated in list/get today at
`tool_schedule_list.go:96-115/176-195`; do NOT refactor those, just
replicate the mapping in the new file). Append to
`internal/tools/builtin/tool_schedule_create_test.go` (existing test
file): conflict token, unknown id, XOR rejection at tool level.

**T3.** `Discover()` append `"schedule_update"` constructor after
`NewCronCreateTool` line (`schedule_register.go:83` neighborhood);
`ToolActionMap` row in `executor.go` next to `schedule_pause` family
(:608 block); `DefaultAlwaysFullTools()` entry in
`internal/config/schema_agent.go` list body (read :234+ first; one line).

**T4.** Add `"schedule_update"` to `schedulerToolsViaProvider`
(`toolproviders_wiring_test.go:34-42`) and to
`tool_action_completeness_test.go:161` pinned list. Run T3/T4 verify
commands; the count check at :85 follows automatically.

## Self-Verification Checklist

**DO NOT COMMIT.**

- [ ] `go build ./... && go vet ./internal/scheduler/ ./internal/tools/builtin/ ./internal/agent/` clean.
- [ ] `go test ./internal/scheduler/ ./internal/tools/builtin/ -p 2` green (RED→GREEN evidence in report: paste the pre-impl failing output and post-impl pass).
- [ ] `go test -tags toolprov_gate ./internal/daemon/ -run MigratedGroups -p 2` green.
- [ ] `go test ./internal/daemon/ -run 'RegistryParity|Completeness' -p 2` and `go test ./internal/agent/ -run ToolResolves -p 2` green.
- [ ] C3 rules each have a named test (nil-keep, XOR, conflict incl. nil-row, UpdatedAt advance, occurrence-keep).
- [ ] No changes to `tool_cron_create.go` / `tool_schedule_create.go` (description sentence is the control agent's, Q2).
- [ ] `git status`: only the enumerated files.

## Completion Report Format

```
LEAF 02/01 — schedule_update
STATUS: COMPLETE | DELTA | BLOCKED
Files changed: <paths + line deltas>
RED evidence: <pre-impl failing command output, 5 lines max>
GREEN evidence: <passing command lines, one per verify command>
Contract notes: Q1 ruling status (UpdateJob-only advance pinned);
  FloorSeconds mapping decision taken for Q3;
  paused-job fallback behavior chosen (live-only vs store-fallback)
Unacted observations: <file:line, what, why>
```

## Review Checklist (For Review Agent)

- [ ] UpdateJob holds `s.mu` for the whole mutation and makes no network/LLM call.
- [ ] Conflict path can never half-apply (compare before any mutation).
- [ ] Timing re-register mirrors ResumeJob error handling (`already running` / entry cleanup on AddFunc failure — check :664-674 for the exact guard and copy it).
- [ ] Tool result JSON keys snake_case; `error` on conflict is exactly `schedule_conflict`.
- [ ] `expected_updated_at` present but unparseable ⇒ visible error, NOT silent nil-expectation (fail-open would defeat C3).
- [ ] ToolActionMap + both completeness lists updated (H7 inert-tool class).
- [ ] Report's RED evidence is real compile/test failure output.

## Notes

- Budget honesty: five code files if `schema_agent.go` included; drop it
  first under pressure (it only affects indexed-schema stub policy for the
  new tool; report the drop).
- Do NOT register `schedule_history` here — that is leaf 02's append to
  the same `Discover()` list (serial chain resolves the collision).
- The create tool persists `Timing` normalized at
  `tool_schedule_create.go:146-172`; copy that normalization into
  UpdateJob's schedule/timing branch rather than trusting raw strings.
