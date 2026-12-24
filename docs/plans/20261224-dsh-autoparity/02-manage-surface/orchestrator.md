# Branch 02 — Manage Surface (schedule_update / schedule_history / delegated guard)

## Meta

- Parent: ../master.md
- Tree: `dsh-autoparity`, branch dir `docs/plans/20261224-dsh-autoparity/02-manage-surface/`
- Worktree: `.hermes/worktrees/dsh-autoparity` (branch `plan/dsh-autoparity`, D9)
- Branch dependencies (master.md Branch Index row 03): 05/02-updated-at
  (`JobConfig.UpdatedAt` primitive) and 01/01-target-kind (`ScheduleTarget`,
  C1) must be merged before leaf 01 dispatch (Wave 2 gate).
- Deliverables: dsh-parity manage surface — PATCH-style `schedule_update`
  with optimistic concurrency, read-only `schedule_history`, and a
  delegated-agent refusal of the whole scheduling tool category.

## Goal

Close master.md R-rows F4/F5/F6:

1. **F4 update tool** — `Scheduler.UpdateJob(id, JobPatch, *expectedUpdatedAt)`
   (C3) + model-facing `schedule_update` tool registered in the scheduler
   provider; conflict sentinel `ErrScheduleConflict`; every accepted update
   advances `JobConfig.UpdatedAt`; live-cron Timing change re-registers via
   the Resume path.
2. **F5 history tool** — `schedule_history` paging over the already-persisted
   bounded `JobConfig.DeliveryHistory` (receipts.go). Reads only; never
   executes or activates anything (dsh parity line: reads never activate a
   Session).
3. **F6 subagent guard** — a delegated/child agent session cannot use any
   scheduling-category tool (dsh parity: "A delegated subagent cannot use
   scheduled tasks"). Refusal text: `not_available_for_delegated_agents`.

## Architecture

**Where the manage surface lives.** The scheduler tool group is populated by
the `toolprov` provider seam: `schedule_register.go:75 Discover()` returns
the current 11 tools (7 schedule/cron + `job_start/status/stop`),
`PermissionClass()` is `RiskMutating` (`schedule_register.go:94-95`), and the
live `*scheduler.Scheduler` is bound via `SetSchedulerProvider`
(`schedule_register.go:56`, daemon site
`internal/daemon/components_boot_runtime2.go:576`). New tools ride the same
seam: one new tool file each + one `Discover()` append.

**Update semantics (C3).** `UpdateJob` is a scheduler-package method (new
file `internal/scheduler/update_job.go`) that mutates the live `Job`'s
`JobConfig` through `Store.Update` (`persistence.go:243`) under the
`s.mu` discipline the existing pause/resume paths use
(`scheduler.go:631/654`). Optimistic concurrency: non-nil
`expectedUpdatedAt` differing from the stored `UpdatedAt`
(05/02 primitive) returns `ErrScheduleConflict`. `JobPatch` nil = keep;
Schedule↔Timing remain mutually exclusive (mirrors the create-tool
validation at `tool_schedule_create.go:155-167`); a Timing change on a live
entry re-registers via `registerJobEntry` (`scheduler.go:697`, Timing→
`RegisterTimingVia` `timing.go:1081`); name/prompt-only edits never touch
the committed cron entry (dsh "equivalent edits keep committed occurrence").

**History.** `DeliveryHistory.Records` is chronologically ascending (oldest
first; `Append` at `receipts.go:94-95` appends to the tail and evicts from
the head). "Most-recent-first-kept" in the type comment
(`receipts.go:59`) is the RETENTION policy, not slice order — verified
2026-12-24. The tool pages newest-first by walking the slice from its tail;
`before` is a MessageID cursor; `earlier_records_unavailable` mirrors
`EarlierRecordsPruned`. Source of truth: `Scheduler.Store().Get(jobID)`
(`scheduler.go:1067`, `persistence.go:212`) — store read, no live-job
dependency, so history survives a paused/deleted-from-cron-but-persisted job.

**Guard.** Verified: there is NO existing "scheduler tool gate" in
`internal/agent` (the brief's pointer was wrong —
`dispatcher_task_gate_test.go` pins `dispatchConsumesTask`, an
orphan-task-creation regression at :29-50 — see Verified Anchors in leaf 03
for the full correction). The honest delta is a NEW hard gate at the
executor dispatch choke point `Executor.Execute` (`executor.go:1555`),
directly beside the precedent exposure-plan hard refusal
(`executor.go:1596-1606`), keyed on `tools.GetCategory(tool) ==
"scheduling"` (`interface.go:192`) so it covers all current 11+2 tools AND
future additions (update/history) without touching `schedule_register.go`
— which is exactly the file-collision constraint (leaves 01 and 02 both
edit `Discover()`). The delegated-session predicate reuses the existing
delegate-depth context stamp: `delegateDepthFromContext(ctx)`
(`internal/agent/delegate.go:56`), stamped on the child's run ctx beside
`contextWithDelegateDepth` at `delegate.go:739`; the stamp provably reaches
tool-execution ctx (the delegate_task tool itself reads it at `:637`), and
the child ctx's `WithoutCancel` (`delegate.go:716`) keeps the value chain.
No new ctx key, no import-cycle exposure.

## Dispatch Protocol

Serial chain **A → B → C**: `01-update-tool` → `02-history-tool` →
`03-subagent-guard`. Never parallel inside this branch.

- After each leaf reports COMPLETE, the control agent (this orchestrator,
  in-session, main model) reviews against the per-leaf Review Checklist,
  re-runs the leaf's verify commands, and commits. **Never delegate review.**
- Leaf 02 consumes leaf 01's merged tree (both edit
  `schedule_register.go` Discover() and `toolproviders_wiring_test.go`
  `schedulerToolsViaProvider`; the count-equality pin at line 85 is exact,
  so each leaf updates the list for its own registration).
- Leaf 03 consumes the merged tree after 02 so its refusal-count tests see
  all 13 scheduling-category tools.
- If a leaf reports a contract mismatch, STOP dispatch, resolve at the
  greater-artifact (this doc / master.md C3), update, then resume.

## Interface Contracts

Frozen contract sources: master.md C3 (this branch owns the conflict
compare; 05/02 owns the `UpdatedAt` advance primitive), C1 (branch 01),
C2 (branch 01), D4 (verbatim user decision).

- **C3 (consumed shape, verbatim from master.md §C3):**
  `func (s *Scheduler) UpdateJob(id string, patch JobPatch, expectedUpdatedAt *time.Time) (JobConfig, error)`
  with `type JobPatch struct { Name *string; Schedule *string; Timing *TimingSpec; Enabled *bool; Prompt *string; Command *string; WorkingDir *string; Target *ScheduleTarget; FloorSeconds *int }`,
  `var ErrScheduleConflict = errors.New("schedule_conflict")`, and
  `JobConfig.UpdatedAt *time.Time` (`json:"updated_at,omitempty"`, UTC).
  Rules: nil patch field = keep; Schedule XOR Timing (setting one clears
  the other); accepted update advances `UpdatedAt`; expectation mismatch
  (incl. nil row + non-nil expectation) ⇒ `ErrScheduleConflict`; Timing
  change on a live entry re-registers (Resume logic mirror); name/prompt-only
  edits keep the committed occurrence.
  ⚠ master.md line 120 says `UpdatedAt` is "advanced ONLY by
  UpdateJob/Store.Update/SetEnabled" while the dispatch brief pins
  "SetEnabled/UpdateLastRun leave it alone except UpdateJob." See Open
  Questions Q1 — leaf 01 implements the BRIEF rule and pins it.
- **schedule_update (01 exposes):** tool name `schedule_update`; params
  `job_id` (required) + optional `name`, `schedule`, `timing` (string,
  parsed with `scheduler.ParseTiming`, `timing.go:142`), `prompt`,
  `command`, `working_dir`, `target_kind` (enum session/new_once/new),
  `target_session_id`, `floor_seconds`, `expected_updated_at`, `enabled`
  (bool). Result `{success, job, error}` where `job` is the EXACT
  `ScheduledJobInfo` struct (`tool_schedule_list.go:52-63`) — note
  `schedule_get` returns that struct bare, not a wrapper (verified
  `tool_schedule_list.go:158-196`).
- **schedule_history (02 exposes):** tool name `schedule_history`; params
  `job_id` (required), `limit` (int, default 20, max 100), `before`
  (MessageID cursor). Result `{success, job_id, deliveries
  []{scheduled_at, occurrence_at, delivered_at, message_id,
  target_session_id, status, recovery_note, prompt},
  earlier_records_unavailable, error}`. Reads `Store` only.
- **D4 (frozen, verbatim):** "Full consolidation into create/list/get/
  update/delete/pause/resume/run (cron_create absorbed, hidden-compat shim
  kept) so existing skills/tests that name cron_create keep working."
  Implementation pinned: `cron_create` file stays registered unchanged;
  `schedule_update` + `schedule_history` appended to `Discover()`. The
  "BOTH create tools' Descriptions" pointer sentence is NOT assigned to a
  leaf (file-budget collision) — see Open Questions Q2.
- **Guard (03 exposes):** verified delta (see leaf 03 Context): NO shared
  ctx key needed — the existing delegation stamp
  `delegateDepthFromContext(ctx) > 0` (`internal/agent/delegate.go:56`,
  stamped at `:739`, proven ctx-reachable by the delegate_task tool's own
  read at `:637`) is the delegated-session predicate. A new hard gate in
  `Executor.Execute` (`executor.go:1555`, inserted beside the exposure-
  plan gate :1596-1606) refuses any tool whose
  `tools.GetCategory(tool) == "scheduling"` (`interface.go:192`) with an
  `ExecutionResult` error containing the literal token
  `not_available_for_delegated_agents`. Parent-session behavior is
  byte-identical (no stamp = gate unreachable). This replaces the
  dispatch brief's `IsDelegatedSession(ctx)`/`schedule_guard.go`
  suggestions — both were pre-verification sketches; the brief itself
  allowed the executor-gate route.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|--------------|--------------|-------------|
| 01 | ./01-update-tool.md | leaf | 05/02 (UpdatedAt), 01/01 (ScheduleTarget) | 90K | Group A (first) |
| 02 | ./02-history-tool.md | leaf | 01 (merged tree: schedule_register.go) | 55K | Group B (after A) |
| 03 | ./03-subagent-guard.md | leaf | 01, 02 (merged: covers 13 tools) | 65K | Group C (after B) |

Serial A→B→C justification: all three leaves work in one another's file
neighborhoods. 01 and 02 both edit `schedule_register.go:Discover()` and the
exact-count list in `toolproviders_wiring_test.go:34`; 01 and 03 both edit
`internal/agent/executor.go` (`ToolActionMap` block at :281+ vs the `Execute`
dispatch gate at :1596 — same hot file, sibling-session-safe only serial);
02 and 03 both touch builtin scheduler tool surface. No wave-level
parallelism is available inside this branch (master.md Wave 2 runs branch 02
in parallel only with branch 03/01, which is file-disjoint).

## Review Checklist

Per leaf, the control agent verifies (never delegated):

- [ ] Verify commands actually re-run in the worktree with `-p 2` and pass.
- [ ] C3 semantics pinned by RED→GREEN evidence in the completion report
      (conflict, nil-keep, XOR clearing, UpdatedAt advance, occurrence keep).
- [ ] No `git add`/`git commit` by the leaf (commit gate is the control
      agent's).
- [ ] `schedule_register.go` Discover() diff is append-only (order:
      …cron_create, [schedule_update], [schedule_history], job_*).
- [ ] `toolproviders_wiring_test.go` list + count stay self-consistent.
- [ ] No new unit test FILES for feature behavior (in-package pins are
      appended to EXISTING test files; hermetic e2e is the feature tier —
      docs/workflows/e2e-testing.md).
- [ ] No I/O under a new mutex beyond the store call already made under
      `s.mu` by the mirrored Pause/Resume precedent.
- [ ] Guard: refusal message carries the exact token
      `not_available_for_delegated_agents`; parent-session scheduler tools
      byte-identical (no-op when ctx flag absent).
- [ ] Unacted observations surfaced with `file:line` in the leaf report.

## Coding Conventions

- Go only. All `go test` invocations use `-p 2` (macOS ephemeral-port rule,
  root AGENTS.md + owner override). GOTOOLCHAIN from go.mod — never pinned
  by hand.
- IDs: `pkg/id.Generate()`, never `time.Now().UnixNano()`/`math/rand`.
- Nil-guard every `Set*`; no `os.Getwd()` fallback; two-value map
  assertions; no ignored errors.
- Time values on the wire are UTC RFC3339 (mirror
  `tool_schedule_list.go:108-115` formatting).
- Follow the existing pause/resume lock discipline (`scheduler.go:631-683`):
  mutate live job + entryIDs + store under one `s.mu` section.
- Registering a new model-facing tool REQUIRES a `ToolActionMap` row in
  `internal/agent/executor.go:281+` (pattern at :397-400/:607-618) or the
  daemon registry-parity gate fails it as registered-but-inert
  (`registry_parity_completeness_test.go:1-40`).

## Completion Tracking Table

| Leaf | Doc | Status | Commits | Gate evidence | Notes |
|------|-----|--------|---------|---------------|-------|
| 01 | ./01-update-tool.md | PENDING | — | — | C3 conflict compare |
| 02 | ./02-history-tool.md | PENDING | — | — | tail-paging verified |
| 03 | ./03-subagent-guard.md | PENDING | — | — | new gate, not extension |

Statuses: PENDING | DELTA | VALIDATED (control agent sets after review;
branch gate row in master.md flips when all three are VALIDATED).

## Integration Test Plan

Run after leaf 03 commits, before the branch is marked COMPLETE
(worktree root):

1. `go build ./...` and `make agents-check`.
2. `go test ./internal/scheduler/ ./internal/agent/ ./internal/daemon/ -p 2`
   — pins + registry-parity gates green.
3. `go test -tags toolprov_gate ./internal/daemon/ -run MigratedGroups -p 2`
   — the exact-count provider pin with 13 scheduler tools.
4. `make e2e-fast-area AREA=schedule-autoparity` — the F4/F5 rows ride on
   branch 01's suite dir + manifest entry (created in Wave 1; master.md
   dispatch says branch 02 starts only after 01 COMPLETE). If the dir does
   not exist at dispatch time, that is a dependency violation: STOP.
5. Guard regression: existing delegate-family tests untouched and green —
   `go test ./internal/agent/ -run 'Delegate|Dispatcher' -p 2`.
6. `git diff --stat` audit: only files from the three leaf file sets changed.

## Test Gate

| # | Feature | RED gate test (in-package pin) | Leaf | E2E row (branch-01 suite) |
|---|---------|--------------------------------|------|---------------------------|
| F1 | update tool | `TestUpdateJob_ConflictDetectsStaleExpectation`, `TestUpdateJob_EquivalentEditKeepsCommittedOccurrence` (append to `internal/scheduler/scheduler_test.go`) | 01 | schedule-autoparity update flow |
| F2 | history tool | `TestScheduleHistory_PagesNewestFirstWithCursor` (append to `internal/tools/builtin/tool_schedule_create_test.go`) | 02 | records paging |
| F3 | subagent guard | `TestDelegatedSession_RefusesSchedulingCategory` (append to `internal/agent/delegate_test.go`) | 03 | n/a (unit-level refusal, master.md F6) |

**No standalone 00T leaf for this branch — deliberate (master.md Phase 0:
"Branches 02-05 carry per-leaf gate tests in their first task").**
Rationale: the three leaves are a serial same-file chain
(`schedule_register.go`/`executor.go` hot-file overlap), so a separate
gate-test leaf would just add a fourth commit hop on the same files; each
leaf's Task 1 is its own RED test, committed within the leaf's own change
set. Serial 01→02→03 means gates ride with each leaf's first task and are
validated at that leaf's review, never batched to the branch end.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-update-tool | 25m | 120 | full | none |
| 02-history-tool | 20m | 90 | low | none |
| 03-subagent-guard | 20m | 90 | full | none |

(Wall values are the master.md Execution Budgets rows 02/01-02/03; the
children actually run under the no-progress stall watchdog, not a
wall-clock cap.)

## Open Questions

- **Q1 (C3 contradiction, blocking for leaf 01 Task 1):** master.md:120
  advances `UpdatedAt` on `Store.Update`/`SetEnabled` too; the dispatch
  brief pins "SetEnabled/UpdateLastRun leave it alone except UpdateJob."
  Resolution default: implement the BRIEF rule (UpdateJob-only advance) and
  pin it in `update_job_test` scope; the control agent must get an explicit
  owner ruling before leaf 01 commits, and master.md amended to match
  (plan-doc-amendments protocol).
- **Q2 (D4 sentence placement):** "add to BOTH create tools' Descriptions
  one pointer sentence … on schedule_create" is internally ambiguous
  (both tools vs. schedule_create only) and the owning files
  (`tool_schedule_create.go`, `tool_cron_create.go`) would blow leaf 01's
  file budget. Default: NOT assigned to any leaf — the control agent applies
  the one-line Description edit after leaf 01 commits (owner ruling
  requested).
- **Q3 (floor_seconds in JobPatch):** C3 names `FloorSeconds *int`, but
  branch 01's C4 materializes as `FloorEndsAt *time.Time` on JobConfig
  (master.md:139-146) and there is no `FloorSeconds` field today
  (`grep -rn FloorSeconds internal/` → zero hits, verified). Leaf 01 maps a
  `floor_seconds` patch to writing the C4 config source field as branch 01
  merges it; if C4 exposes no durable seconds field, the patch keeps the
  field but returns a visible "unsupported patch field" error — pinned in
  leaf 01 T1 step 4.

## Frozen Documents

- ../master.md — D1-D9 decisions, C1/C2/C3/C4 contract texts, Wave plan.
- Dispatch-brief pinned contracts (C3 verbatim, tool param/result shapes,
  D4 verbatim, guard refusal token) — reproduced above in Interface
  Contracts; they are the authority over any drift in this doc's prose.

## Notes

- Anchor-corrected facts vs. the dispatch brief are listed in each leaf's
  Verified Anchors section; the two load-bearing corrections are (a) no
  pre-existing scheduler tool gate to "extend" (03 writes a new gate) and
  (b) DeliveryHistory slice order is chronological, paging starts at the
  tail (02).
- File-budget interpretation: the ≤4-changed-files rule counts
  implementation files; test-append edits to existing test files
  (pins, parity list) ride on top and are enumerated in each leaf's Tasks.
  This deviation is surfaced, not silent.
- `always_full_tools_registry_test.go` needs NO change: it checks
  `config.DefaultAlwaysFullTools()` (`internal/config/schema_agent.go:234`),
  which lists the job tools but no schedule_* names — verified.
