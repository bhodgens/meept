# leaf 02/02 — schedule_history tool (read-only delivery paging)

## DISPATCH

Implement every task below with TDD. **DO NOT COMMIT. DO NOT run
`git add`.** The control agent reviews, verifies, and commits. Worktree:
`.hermes/worktrees/dsh-autoparity` (branch `plan/dsh-autoparity`). All
`go test` commands take `-p 2`. Mechanical-adjacent leaf: contracts are
fully pinned below; do not re-derive them.

## Meta

- Parent: ./orchestrator.md (Interface Contracts → "schedule_history")
- **Budget:** wall 20m | tool calls 90 | thinking low
- **Estimated Context:** 55K
- **Concurrency Group:** B (dispatch only after leaf 01's commit — both
  edit `schedule_register.go` Discover() and the exact-count list in
  `toolproviders_wiring_test.go`)

## Goal

Ship the dsh-parity history surface: model-facing `schedule_history` tool
paging a job's persisted delivery receipts newest-first with a MessageID
cursor. Read-only: reads `Store` only, never executes, activates, mints,
or wakes a Session (dsh parity line: "reads never activate a Session").

## Context

Delivery receipts already exist and persist: every session-targeted
delivery appends a `ScheduleDeliveryReceipt` to
`JobConfig.DeliveryHistory` (`internal/scheduler/jobs.go:87-88` —
`LastDelivery *ScheduleDeliveryReceipt`, `DeliveryHistory
*DeliveryHistory`; both populated on the tick/recovery paths). No tool
exposes them today — dsh has a history read, meept's manage surface has
only list/get. This leaf is pure read + slice paging; no scheduler
mutation, no lock discipline beyond the store's own.

**Record order (pinned by reading `receipts.go`, brief was ambiguous).**
`DeliveryHistory.Records` is stored CHRONOLOGICAL ASCENDING (oldest
first): `Append` does `h.Records = append(h.Records, r)`
(`receipts.go:94-95`) and both prune passes keep slice order while
evicting from the HEAD (`receipts.go:104-152`). The struct comment
"bounded, most-recent-first-kept" (`receipts.go:59-60`) describes the
RETENTION policy (the most recent 200 survive), NOT slice order. So
newest-first paging walks the slice FROM THE TAIL backwards. The
`earlier_records_unavailable` result field mirrors
`DeliveryHistory.EarlierRecordsPruned` (`receipts.go:63`, set by any
drop). Bound constants: `MaxDeliveryHistoryRecords = 200` (:54),
`DeliveryHistoryRetentionDays = 30` (:57).

Source of truth = `Scheduler.Store().Get(jobID)` (`scheduler.go:1067` →
`persistence.go:212` returns the stored `JobConfig`), NOT `GetJob` —
`GetJob` (`scheduler.go:594`) returns a live `JobInfo` without delivery
history and misses persisted-but-unloaded rows. Store read is safe for
paused jobs (rows persist — PauseJob only removes the cron entry).

## Verified Anchors (grep-confirmed 2026-12-24, trust over the brief)

- `internal/scheduler/receipts.go` — `ScheduleDeliveryReceipt` struct
  :34-49 (`ScheduleID, ScheduledAt, OccurrenceAt, DeliveredAt,
  MessageID, TargetSessionID, Prompt, Status DeliveryStatus,
  RecoveryNote`; wire tags `scheduled_at, occurrence_at, delivered_at,
  message_id, target_session_id, status, recovery_note, prompt` +
  `schedule_id`). `DeliveryStatus` values :23-31: `pending`,
  `in_flight`, `delivered`. `DeliveryHistory` :61-71. `Append` order
  evidence :94-152 (above).
- `internal/scheduler/jobs.go` — `JobConfig.DeliveryHistory` :88,
  `LastDelivery` :87.
- `internal/scheduler/persistence.go:212` `Store.Get(id) (JobConfig,
  bool)`; `Scheduler.Store()` accessor `scheduler.go:1067`.
- Tool shape precedent: `tool_schedule_list.go` —
  `ScheduleGetTool.Execute` :158-196 (nil-sched guard, job_id required
  guard, store/sched lookup, RFC3339 `*string` formatting :108-115),
  `TerminateHint`/`IsReadOnly`/`IsConcurrencySafe` tails :198-224 (a
  history tool is read-only + concurrency-safe: mirror
  `ScheduleGetTool.IsReadOnly` :217 / `IsConcurrencySafe` :220).
- Error/param constants: `errSchedulerNotAvailable`, `errJobIDRequired`
  (`schema_constants.go:59-60`), `schemaPropJobID` (:21).
- Leaf 01's merged registration state: `schedule_register.go` Discover()
  now has 12 entries ending `schedule_update`, then job tools;
  `toolproviders_wiring_test.go:34` list carries `"schedule_update"` and
  the exact-count check is at :85.
- Registration gates to extend (verified enumerations, same sites leaf 01
  changed): `toolproviders_wiring_test.go:34` (list) + :85 (count —
  self-consistent automatically), `internal/agent/executor.go:281`
  ToolActionMap (pattern :398-399 `schedule_list/get → "task_read"` —
  history is a READ: map to **`task_read`**),
  `internal/agent/tool_action_completeness_test.go:161` pinned list.
  `registry_parity_completeness_test.go` needs no hand-edit — it walks
  the live provider (doc comment :1-40); its REVERSE assertion (every
  ToolActionMap key registrable) is satisfied by the Discover() append.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- **schedule_history tool** (verbatim from parent): name
  `schedule_history`; params `job_id` (required), `limit` (int, default
  20, max 100, clamp silently to [1,100]), `before` (string MessageID
  cursor, newest-first paging). Result envelope
  `{success, job_id, deliveries [], earlier_records_unavailable,
  error}`; each delivery = `{scheduled_at, occurrence_at, delivered_at,
  message_id, target_session_id, status, recovery_note, prompt}`
  (receipt wire tags, times RFC3339 strings; zero times → empty/omit —
  follow the receipt's `omitzero` posture by emitting `""` in the tool
  DTO, matching `ScheduledJobInfo.NextRun *string` precedent).
- Read-only posture: `IsReadOnly` true, `IsConcurrencySafe` true,
  `TerminateHint` true. Category `"scheduling"`, ToolActionMap
  `task_read`.

### What This Leaf Consumes

- `Store.Get` + `JobConfig.DeliveryHistory` (branch 01 receipts, already
  merged).
- Leaf 01's registration pattern in `schedule_register.go` /
  `toolproviders_wiring_test.go` (append after `"schedule_update"`,
  before the `job_*` constructors).
- No C1/C3 types — this leaf does not touch UpdateJob or targets.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | RED pin: paging + cursor + envelope | `internal/tools/builtin/tool_schedule_create_test.go` (append; existing file, scheduler-tool test home) | `go test ./internal/tools/builtin/ -run TestScheduleHistory -p 2` | `NewScheduleHistoryTool` undefined | 4 pins green | Given 30-record history, when limit=20 no cursor, then 20 newest-first starting at tail; when before=<tail msgID>, then next 19 oldest-side; when job has no history, then empty deliveries + pruned flag false; when pruned, then earlier_records_unavailable true |
| T2 | `schedule_history` tool | `internal/tools/builtin/tool_schedule_history.go` (NEW) | `go test ./internal/tools/builtin/ -run TestScheduleHistory -p 2` | — (T1 fails until here) | T1 green | Given scheduler nil → `{success:false,error:errSchedulerNotAvailable}`; unknown job → visible `job not found: <id>` error, no activation attempt |
| T3 | Registration + permission rows | `internal/tools/builtin/schedule_register.go`, `internal/agent/executor.go` | `go test -tags toolprov_gate ./internal/daemon/ -run MigratedGroups -p 2` && `go test ./internal/daemon/ ./internal/agent/ -run 'MigratedGroups|ToolResolves|PinnedGranted|Completeness' -p 2` | count pin 12≠13 | 13 scheduler tools; `schedule_history→task_read` resolves | Given RegisterAll(scheduler), when Discover walks, then history registered |
| T4 | Completeness-list sync | `internal/daemon/toolproviders_wiring_test.go`, `internal/agent/tool_action_completeness_test.go` | included in T3 command | name absent from pinned lists | both green | H7-class gates enumerate the new read tool |

(Impl files = 2 new/edited code files + `schedule_register.go` +
`executor.go` = 4; test appends ride as pins. Within budget.)

### TDD steps

**T1.** Append `TestScheduleHistory_*` funcs to the existing
`tool_schedule_create_test.go` (check first how existing scheduler-tool
tests build a Scheduler+Store over `t.TempDir()` — grep
`scheduler.NewScheduler\|NewStore` in that file and mirror; the daemon-
free construction precedent must already exist because create-tool tests
run against a real Scheduler with a temp store). Seed a job with a
1..N-record `DeliveryHistory` via the store + `ScheduleConfig`, then
drive the tool. The tail-walk assertion is the anti-brief pin: with
records appended r1…r30, first page returns r30..r11.

**T2.** New file mirroring `ScheduleGetTool` structure:

```go
type ScheduleHistoryTool struct { tools.ToolDefaults; sched *scheduler.Scheduler }
func NewScheduleHistoryTool(sched *scheduler.Scheduler) *ScheduleHistoryTool
func (t *ScheduleHistoryTool) Name() string { return "schedule_history" }
func (t *ScheduleHistoryTool) Category() string { return "scheduling" }
// Description: "Read a scheduled job's delivery history (newest first).
// Read-only: never triggers or activates anything."
// Parameters: job_id (required), limit (number), before (string)
type ScheduleDeliveryInfo struct { ScheduledAt, OccurrenceAt,
    DeliveredAt, MessageID, TargetSessionID, Status, RecoveryNote,
    Prompt string ... } // json tags exactly per parent contract
type ScheduleHistoryResult struct { Success bool; JobID string;
    Deliveries []ScheduleDeliveryInfo; EarlierRecordsUnavailable bool;
    Error string }
```

Execute: guards → `cfg, ok := t.sched.Store().Get(jobID)`; not-ok →
`{Success:false, Error:"job not found: "+jobID}`; `h :=
cfg.DeliveryHistory`; nil history → empty non-nil `Deliveries` slice;
limit clamp; `before`: find index of that MessageID walking from tail,
start page strictly older-side; if MessageID unknown, treat as "everything
newer than nothing" → start at tail and set no error (pin this choice in
T1 — document it in the report); iterate backwards, format times RFC3339
UTC (`Format(time.RFC3339)`, zero → `""`), append; `EarlierRecords-
Unavailable = h.EarlierRecordsPruned`. NO other scheduler call.

**T3/T4.** Append `NewScheduleHistoryTool(p.sched)` in `Discover()`
immediately after the `schedule_update` line leaf 01 added (before
`NewJobStartTool`); add `"schedule_history": "task_read"` in
executor.go's schedule family block (:397-400 area); add the name to
`schedulerToolsViaProvider` (:34 list, after `"schedule_update"`) and to
`tool_action_completeness_test.go:161` pinned list next to
`schedule_get`.

## Self-Verification Checklist

**DO NOT COMMIT.**

- [ ] `go build ./...` clean.
- [ ] `go test ./internal/tools/builtin/ -run 'TestScheduleHistory|TestScheduleCreate' -p 2` green; RED evidence pasted in report.
- [ ] `go test -tags toolprov_gate ./internal/daemon/ -run MigratedGroups -p 2` green; `go test ./internal/daemon/ -run 'Completeness|Parity' -p 2` green; `go test ./internal/agent/ -run ToolResolves -p 2` green.
- [ ] Tool file contains zero calls into anything that could execute/activate a job (grep own diff for `RunNow\|Resume\|Schedule(` → only doc-comment mentions allowed).
- [ ] Newest-first page 1 = tail of `Records` (verified against receipts.go order, not the comment).
- [ ] `git status`: only the 4 enumerated files + 2 test-pin appends.

## Completion Report Format

```
LEAF 02/02 — schedule_history
STATUS: COMPLETE | DELTA | BLOCKED
Files changed: <paths + line deltas>
RED evidence: <pre-T2 failing output>
GREEN evidence: <one line per verify command>
Contract notes: unknown-`before` behavior chosen; zero-time wire
  posture chosen ("" vs omitted)
Unacted observations: <file:line, what, why>
```

## Review Checklist (For Review Agent)

- [ ] Paging cannot panic on empty history, unknown cursor, limit 0/101/negative (clamp), or duplicate MessageIDs (cursor picks the NEWEST match).
- [ ] Result tags byte-match the parent contract (`scheduled_at`… `recovery_note`, `prompt`).
- [ ] `task_read` mapping (not task_write) and IsReadOnly/IsConcurrencySafe true — a history write path would be a contract violation.
- [ ] Store-only read; a job with receipts but absent from live `s.jobs` (paused) still returns history (the `Store().Get` choice).
- [ ] Discover() order: create/list/get/delete/pause/resume/run_now/cron_create/schedule_update/**schedule_history**/job_*.

## Notes

- The brief's "newest-first paging over DeliveryHistory.Records which are
  stored most-recent-first-kept" nearly implies reverse slice order;
  receipts.go proves the slice is chronological (append + head eviction).
  The pin in T1 exists so a future reader cannot "fix" it backwards.
- No e2e here: the records-paging e2e row (master.md F5) rides branch 01's
  `schedule-autoparity` suite dir; this leaf's gate is the in-package pin
  (established scheduler-tool pattern — Test Gate matrix F2 row).
