# 03 Unattended Permissions - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Your job: (1) dispatch implementation agents, (2) review their work
> in-session (main model, never delegated), (3) re-dispatch if incomplete,
> (4) track completion. Do NOT implement code yourself. Full operational
> detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch (W2/W3 wave per master)
- **Parent:** ../master.md
- **Children:** 2 leaves (01-posture-plumbing, 02-tool-policy) — SERIAL A→B
  (shared hot file `internal/agent/executor.go`, same e2e suite dir)
- **Scope:** Per-job unattended permission posture for scheduled agent runs:
  `Permission` on JobConfig, threaded to the turn through the EXISTING
  source stamp, enforced at the EXISTING executor tool gate. No new
  subsystem (D7), interactive posture byte-identical (D2).

## Goal

dsh's schedule service runs unattended jobs under a declared permission
posture; meept's scheduler currently delivers `chat.request` with
`"source": "scheduler"` (internal/scheduler/jobs.go:403) but the agent side
never consumes it — every scheduled turn runs with the full interactive
tool posture, approvals and all. This branch closes that gap at meept
shape: a job carries one of three postures; an unattended turn threads the
posture via the existing context-carrier pattern and enforces it at the
one existing tool-dispatch gate. `''`/`full` reproduces today's behavior
byte-identically; `read-only` refuses mutating tools in-result;
`workspace-write` jails filesystem and shell to the job's persisted
session root using the production fence mint already used by shell jobs.

## Architecture

```
schedule_create (tool) ──persists──► JobConfig.Permission ('' | full |
    |                                    workspace-write | read-only)
    | deliver() (jobs.go:395)         validated in ValidateJobConfig (:1251)
    └── payload gains "permission" when set; "source":"scheduler" exists (:403)
          ▼
chat.request ──► agent handler (handler.go:952 unmarshal; ChatRequest :312
          gains Source/JobID/Permission fields)
          ▼
AgentLoop identity fields ──► tools.ContextWith… injection at the EXISTING
          site (loop_tools.go:199-205, the WorkingDirFromContext shape)
          ▼
Executor.Execute (executor.go:1555) — ONE gate: unattended posture check
          extended into the existing checkPermission/deny flow (:2546,
          deny return :1736). read-only refusal + workspace-write fence
          (agent.NewSessionFenceStage, fence_stage.go:412) + scheduler-
          turn approval fail-closed guard in handleConfirmPark (:1254).
```

Existing shapes reused, none invented:
- **Context carrier**: `internal/tools/workdir_ctx.go:63-77`
  (WorkingDirFromContext / ContextWithWorkingDir; session/agent twins at
  :16-56). New `unattended_ctx.go` mirrors it exactly.
- **Fence seam**: `pkg/security.PermissionChecker.SetFence` (:423) +
  `CheckPathFence` (:488) + `FenceStage` interface
  (`pkg/security/fence.go:14-17`); production mint
  `agent.NewSessionFenceStage` (internal/agent/fence_stage.go:412), the
  same stage the shell-job path arms via `scheduler.JobFence`
  (internal/scheduler/run_result.go:141; header comment of
  internal/scheduler/schedule_fence_pins_test.go confirms this is the
  production mint and the seam is structural).
- **Tool mutability predicate**: `tools.Tool.IsReadOnly(input)`
  (internal/tools/interface.go:47) + `Category()` (:188; "scheduling"
  confirmed at tool_schedule_create.go:40). No risk field exists on Tool;
  the executor's `ToolActionMap` (executor.go:281) is the name→action
  vocabulary to key refusals on.
- **Employee precedent** (the borrow-shape for a posture consulted at
  dispatch): constitution tool gating — `ToolsAllowed`/`ToolsForbidden`
  allow/deny lists resolved against the registry and enforced by the
  enforcement engine (internal/employee/constitution.go:251-255,
  enforcement.go header :2 "three-checkpoint enforcement engine"). The
  unattended posture is the same list-driven idea scoped to a turn,
  enforced once at the executor seam instead of three checkpoints.
- **Config knob home**: `[scheduler]` section —
  `internal/config/schema_scheduler.go:14` (SchedulerConfig: Enabled,
  Timezone, OneShotWindow :26). `default_permission` is added there with
  an `Effective…` getter following the EffectiveOneShotWindow pattern (:32).

## Frozen Documents

User decisions frozen 2026-12-24 (master.md, verbatim authority):

| # | Decision | Effect on this branch |
|---|----------|----------------------|
| D1 | stop at dsh CORE parity; plugin-grade sandbox DEFERRED | No fresh-root-agent / no-inherited-grants sandbox. Three postures only. |
| D2 | augment, never replace | Permission unset ⇒ payload bytes and dispatch behavior identical to debd9065c, proven by a pinned legacy-path test. Interactive turns never see a posture. |
| D7 | enforce at the existing dispatcher/executor seam keyed on the source stamp; extend pkg/security permission classes, no new subsystem | Enforcement extends `Executor.Execute`'s existing gate flow. No second gate, no new package. |

Frozen posture vocabulary (pin exactly; values are wire strings on
`JobConfig.Permission`, chat.request `"permission"`, schedule_create
param enum, and `[scheduler] default_permission`):

| Posture | Wire value | Behavior |
|---------|-----------|----------|
| full (default when unset) | `""` or `"full"` | Today's behavior byte-identical — no gate change fires. |
| workspace-write | `"workspace-write"` | Reads unrestricted; filesystem+shell writes judged against the job's persisted SessionRoot via the existing fence stage (CheckPath/CheckCommand); mutating OUTSIDE root refused. |
| read-only | `"read-only"` | Mutating tools refuse in-result with error `tool_not_permitted_unattended_read_only`. |

Mutating-tool set for `read-only` (pinned; key on `Tool.Name()` values as
they actually are — the shell tool's Name() returns **"shell"**,
shell.go:437 / schema_constants.go:69, NOT "shell_execute"):
`shell`, `file_write`, `file_edit`, `file_delete`, `remember`,
`schedule_create`, `cron_create`, `job_start`, `job_stop`. Read-only
counterparts (`file_read`, `list_directory`, `file_grep`, `file_find`,
`schedule_list`, `schedule_get`, `job_status`) stay allowed. The set is a
`map[string]bool` literal in the policy code — an allow-by-default posture,
never a category sweep that could silently capture future tools.

Pinned mechanism for carrying the posture to the turn (choose ONE —
pinned): **the deliver() payload gains `"permission": cfg.Permission`
when non-empty** (jobs.go:401-407 map extension); the handler puts it on
`ChatRequest`; the loop stamps a `tools.UnattendedPosture` value on the
tool context. The job_id join-back alternative is REJECTED — the payload
is the single source, and `Source`/`JobID` fields on ChatRequest ride
along for attribution/logging only.

## Dispatch Protocol

Execute in the isolation worktree `/Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity`
(branch `plan/dsh-autoparity`) — master D9.

1. **Gate first (per-leaf, serial chain — no standalone 00T):** each leaf's
   T1 writes its RED pin/e2e tests before implementation, per the leaf doc.
   Control agent (this orchestrator, main model, in-session) validates
   returned tests against the branch Test Gate matrix below; delta protocol:
   lesser artifact updates to the greater. Commit gate tests, mark VALIDATED.
2. **Dispatch 01-posture-plumbing** via `delegate_task` with the full leaf
   document as context. Include: "Do NOT commit. Do NOT run git add. Write
   code, run tests, report results only." + the corruption rule (no
   read_file on existing sources; explore via search_files/terminal cat;
   write once, never read back).
3. **Review in-session** (main model): read the changed files, verify the
   C6 contract exactly, run the leaf's verify commands, `git diff` must show
   zero gate-test modification, D2 byte-identity pin must be present.
4. **Dispatch 02-tool-policy** ONLY after 01 is committed (same hot file
   `internal/agent/executor.go` — strict serialization, never parallel).
5. Re-dispatch loop on gaps, max 3 iterations (reset status to IN_PROGRESS
   on every re-dispatch).
6. Commit per leaf after review passes: `git add <exact leaf files>` +
   `git commit -m "feat(scheduler): unattended permission posture plumbing (03/01)"`
   / `feat(agent): executor unattended tool policy (03/02)`.
7. Report branch status up to master; parent determines COMPLETE.

**External dependencies (hard):**
- Branch **01 must be COMPLETE** before 03/01 dispatches: (a)
  `internal/scheduler/jobs.go` — branch 01 leaf 01 owns the JobConfig
  field neighborhood this leaf appends `Permission` to (same-file
  serialization, master W2 note); (b) branch 01 leaf 03 CREATES the e2e
  suite dir `e2e/suites/schedule-autoparity/` and registers it ONCE in
  `e2e/manifest.json` (`"suites"` array). **This branch ADDS files to that
  same suite dir — never a second suite dir, never a second manifest
  registration.** Dispatch after wave B / master W2.
- Branch **02 leaf 01 committed** before 03/01 touches
  `internal/tools/builtin/tool_schedule_create.go` (02/01 edits the same
  tool file; master W3 serialization). If 02/01 has not landed when 03/01
  is ready, the schedule_create `permission` param task (01/T4) waits;
  plumbing tasks T1-T3 proceed only if jobs.go is also clear — in practice
  dispatch 03/01 after branch 02 has COMMITTED leaf 01.

## Interface Contracts

### C6 (owns — matches master C6 block, anchors corrected)

```go
// internal/scheduler/jobs.go — JobConfig (struct at :52, after Metadata :63):
Permission string `json:"permission,omitempty"` // ""|full|workspace-write|read-only

// internal/scheduler/jobs.go — deliver() payload map (:401-407), additive:
if j.config.Permission != "" && j.config.Permission != "full" {
    payload["permission"] = j.config.Permission
}

// internal/agent/handler.go — ChatRequest (struct at :312; NO Source/JobID
// field exists today — verified; leaf 01 ADDS all three):
Source     string `json:"source,omitempty"`     // "scheduler" from deliver()
JobID      string `json:"job_id,omitempty"`     // SchedulerKeyJobID (constants.go:5)
Permission string `json:"permission,omitempty"` // posture; "" = full

// internal/tools (new file unattended_ctx.go, mirroring workdir_ctx.go:63-77):
type UnattendedPosture struct { Source, JobID, Permission, SessionRoot string }
func UnattendedPostureFromContext(ctx context.Context) (UnattendedPosture, bool)
func ContextWithUnattendedPosture(ctx context.Context, p UnattendedPosture) context.Context
// zero-value / empty Permission => not stamped (ok=false) => legacy posture.

// internal/agent — AgentLoop carries the posture identity (set from
// ChatRequest in the handler, like SetWorkingDir handler.go:4503);
// injection at the EXISTING site loop_tools.go:199-205.

// internal/agent/executor.go — Execute (:1555) gate extension (leaf 02):
// ONE decision func consulted immediately after the existing
// checkPermission result handling, BEFORE the !result.Allowed deny return
// (:1736): posture read-only => refuse mutating names; workspace-write =>
// fence-judge via PermissionChecker armed with NewSessionFenceStage
// (fence_stage.go:412) rooted at the job SessionRoot; refusal result:
ExecutionResult{Success:false, Error: "tool_not_permitted_unattended_read_only"}
// in-result refuse, NEVER panic (master error-handling rule).

// Consumed from C1: no direct field, but 03/01's deliver() edit sits in
// the payload map that 01's target-session pinning also extends — land on
// top of 01's committed shape, don't re-cut it.
```

### C4 floor note

`FloorSeconds`/`FloorEndsAt` (C4) are branch 01's; this branch neither
consumes nor modifies the floor logic — the delivery payload extension
happens in the same function after 01's committed version.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-posture-plumbing.md | leaf | branch 01 COMPLETE (jobs.go + suite dir), branch 02/01 committed (tool_schedule_create.go) | ~85K | A (first, alone) |
| 02 | 02-tool-policy.md | leaf | 01 committed (executor.go hot file + posture ctx) | ~90K | A→B SERIAL with 01 |

Both leaves edit `internal/agent/executor.go` (01: minimal stamp-adjacent
context wiring ONLY; 02: the policy hook) — file-disjointness FAILS, so the
group encodes ORDER: dispatch 01, review+commit, then dispatch 02. The
e2e suite dir `e2e/suites/schedule-autoparity/` is shared (created by
branch 01 leaf 03): append `unattended_perm_test.go` (01) and
`tool_policy_test.go` (02), never re-register the suite.

## Review Checklist

Per leaf, in-session (main model), before commit:

- [ ] All leaf tasks implemented; RED tests existed and failed for the
      pinned RED reason before implementation; gate tests unmodified after
- [ ] C6 contract exact: field names, JSON tags, wire values
      (`''`|full|workspace-write|read-only), refusal string
      `tool_not_permitted_unattended_read_only`
- [ ] D2 byte-identity: with Permission unset, deliver() payload map
      produces the same keys as debd9065c (pinned test present, not argued)
- [ ] Interactive turns never stamped: Source!="" only ever arrives from
      scheduler payloads; no interactive path sets posture
- [ ] No second gate: the refusal/fence logic lives inside Execute's
      existing permission flow (executor.go:1555-1742 region), NOT a new
      wrapper or sibling check elsewhere; dispatcher_task_gate_test.go's
      production func (dispatchConsumesTask, dispatcher.go:2956) is the
      TASK-LANE gate — untouched by this branch (see anchor note, Open
      Questions)
- [ ] Refusals are in-result errors; no panic path; non-vacuity test proves
      refusal text reaches the model (mirror existing guard assertions)
- [ ] Scheduler-turn approval guard: source=="scheduler" resolves
      NeedsConfirm as DENY, never parks (handleConfirmPark, executor.go:1254)
- [ ] Conventions: snake_case JSON tags, pkg/id.Generate (no new IDs needed
      here), no I/O under mutex, gofmt/lint clean, `make agents-check` if
      docs touched
- [ ] e2e files carry `//go:build e2e`, live in the SHARED suite dir, hermetic
- [ ] No debug artifacts; no line-number corruption (`^\s+[0-9]+\|` grep)
- [ ] Deviations reported and adjudicated against master C6

Output: APPROVED or specific gaps with file+line references.

## Coding Conventions

- **Language:** Go only (branch 04 owns Dart).
- **Posture strings:** define once — `scheduler.PermissionFull/WorkspaceWrite/ReadOnly`
  consts next to SchedulerKeyJobID (internal/scheduler/constants.go:3-9) or in
  jobs.go; agent-side compares against literal wire strings via the
  `tools.UnattendedPosture` value (no scheduler import from internal/tools —
  layer guard precedent: scheduler must not import internal/session,
  scheduler.go:23 note in master conventions).
- **Error/refusal values:** in-result `ExecutionResult.Error` strings pinned
  verbatim; wrap internal errors with `%w`; typed sentinel in scheduler for
  invalid permission at ValidateJobConfig (jobs.go:1251) message
  `invalid permission posture %q`.
- **Tests:** hermetic e2e tier in the SHARED
  `e2e/suites/schedule-autoparity/` dir + in-package pin files only where
  the scheduler/agent neighborhood convention already exists
  (permission_test.go, executor_unattended_pins_test.go — pin-file naming
  follows schedule_fence_pins_test.go / dispatcher_task_gate_test.go).
  Any full sweep uses `-p 2`.
- **Context keys:** unexported `struct{}` keys exactly like workdir_ctx.go;
  empty posture stores nothing (no stamp = legacy behavior).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 01-posture-plumbing | PENDING | 0 | blocked until branch 01 COMPLETE + 02/01 committed |
| 02-tool-policy | PENDING | 0 | serial after 01 commit (executor.go) |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED. Parent determines completion;
update this table after every transition (report both rows GREEN to master).

## Integration Test Plan

1. `go test ./internal/scheduler/ ./internal/agent/ ./internal/tools/ -p 2` —
   branch pin files included, all green.
2. `make e2e-fast-area AREA=schedule-autoparity` — the branch's two files
   (`unattended_perm_test.go`, `tool_policy_test.go`) pass alongside branch
   01's suite members (proves same-suite-dir reuse, single registration).
3. D2 regression: `go test ./internal/scheduler/ -run 'Deliver.*ByteIdent|Legacy' -p 2`
   green; then with a seeded config create a job WITHOUT permission, fire,
   and diff the captured chat.request payload against the debd9065c shape
   (pinned, not manual).
4. Interactive non-regression: run the existing approval-wait suite —
   `make e2e-fast-area AREA=approval-wait` — behavior unchanged (posture
   never stamped on interactive turns; the scheduler DENY guard must not
   alter the interactive park path).
5. `make build` + `make lint` clean in the worktree before branch report-up.

## Test Gate

Coverage matrix for this branch (rows F1/F2; per-leaf serial gate, no
standalone 00T — chain rationale: same-file serialization on
executor.go/jobs.go makes a separate gate leaf a dispatch hazard, master
Test Gate note):

| # | Feature | Unit/pin tests | E2E tests | Status |
|---|---------|----------------|-----------|--------|
| F1 | Posture plumbing (JobConfig.Permission, validation, deliver payload, ChatRequest fields, ctx carrier, schedule_create param) | `internal/scheduler/permission_test.go`: TestValidateJobConfig_PermissionEnum, TestAgentJobDeliver_PermissionStamped, TestAgentJobDeliver_UnsetByteIdentical | `e2e/suites/schedule-autoparity/unattended_perm_test.go`: TestUnattendedPerm_ScheduleCreatePersists, TestUnattendedPerm_DeliveredPayloadCarriesPermission | PENDING |
| F2 | Executor tool policy (read-only refusal, workspace-write fence, scheduler approval DENY) | `internal/agent/executor_unattended_pins_test.go`: TestUnattended_ReadOnlyRefusesMutatingTools, TestUnattended_ReadOnlyRefusalTextReachesModel, TestUnattended_WorkspaceWrite_JailsToSessionRoot, TestUnattended_SchedulerTurn_ApprovalResolvesDeny, TestUnattended_FullAndEmpty_NoOp | `e2e/suites/schedule-autoparity/tool_policy_test.go`: TestToolPolicy_ReadOnlyJobRefusesWriteEndToEnd, TestToolPolicy_WorkspaceWriteConfinesToRoot | PENDING |

RED names for the gate validation: F1 pins fail with "undefined:
Permission"/unknown field before implementation; F2 pins fail on missing
posture gate (mutating tool executes where refusal pinned). Control agent
validates against the C6 block above; never delegate review.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-posture-plumbing | 25m | 110 | full | none |
| 02-tool-policy | 25m | 120 | full | none |

Dispatch policy: one leaf at a time (serial group A→B, shared hot files);
children run under the no-progress stall watchdog, not a wall-clock cap;
steer at ~1.5x wall, audit at 2x declared tool calls. No embedded long
sweeps — leaf verify commands are package-scoped `go test -p 2` runs
(seconds each). Matches master Execution Budgets rows 03/01 and 03/02.

## Open Questions

1. **Master C6 wording vs reality (anchor correction, adjudicate with
   master):** C6 says enforcement extends "the production func
   internal/agent/dispatcher_task_gate_test.go pins" — that test pins
   `dispatchConsumesTask` (dispatcher.go:2956), the TASK-creation lane, not
   the tool-dispatch permission gate. Verified seam: `Executor.Execute`
   (executor.go:1555) with its existing checkPermission (:2546) / deny
   (:1736) / confirm-park (:1254) flow. This branch documents and enforces
   at the Execute seam (still ONE gate, extended — D7 intact). Master
   should amend C6's parenthetical at next reconciliation; no action in
   this branch.
2. **`default_permission` scope:** the `[scheduler]` knob sets the daemon
   default when a job's Permission is `""`. Pinned semantics for this
   branch: default applies ONLY when non-`""` AND a delivered turn carries
   no explicit payload permission — i.e. unset job + unset knob = today,
   byte-identical (D2). If the owner wants the knob to retro-apply to
   existing jobs without re-persuading each payload, that is a master-level
   decision (would break the D2 payload pin) — default: NO retro-apply.
3. **Shell-job (non-agent) jobs and Permission:** this branch enforces on
   AGENT turns only. Shell jobs already carry the JobFence
   (run_result.go:141) + guard execution-time judgment; applying
   `read-only` to a shell job's command is a plausible follow-up, NOT in
   scope (D1 core parity). ValidateJobConfig must therefore ACCEPT
   Permission on any job type (persist it) but the deliverable ENFORCEMENT
   surface is the agent turn. Record as a future GitHub issue if the
   orchestrator wants it tracked.
4. **C7 interaction:** branch 02's delegated-agent guard also lands on the
   Execute seam; 03/02 must not duplicate the refusal plumbing — read both
   branches' committed code at dispatch time and add the posture check
   beside C7's guard, not wrapping it.

## Notes

- Author-time verification pass done 2026-12-24 against the worktree at
  debd9065c; every Verified Anchor line number below was grep-confirmed
  then. Drift after branches 01/02 land is EXPECTED (jobs.go,
  tool_schedule_create.go, executor.go are all edited upstream in this
  tree) — leaves re-anchor by symbol name, not line number.
- The three hot files this branch touches are multi-branch files in this
  tree: jobs.go (01/01, 05/02), tool_schedule_create.go (01, 02/01, 03/01),
  executor.go (02/03 C7, 03/01, 03/02). Master's serial chain 03:
  01-posture-plumbing → 02-tool-policy is the in-branch leg; the cross-
  branch legs are the wave dependencies in the Child Index.
- Non-vacuity is a first-class requirement here: a refusal that never
  reaches the model's transcript is indistinguishable from no refusal
  (repo pitfall pattern; the e2e tier assertion mirrors how existing
  guards assert in e2e/suites/approval-wait/approval_wait_test.go).
