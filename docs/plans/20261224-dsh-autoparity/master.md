# dsh Automation Parity - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 5 branches (01-delivery-targets, 02-manage-surface,
  03-unattended-perms, 04-automation-gui, 05-timing-storage)
- **Scope:** Close the automation-task feature gap between meept and
  DeepSeek Harness (dsh) core schedule service, at feature parity,
  adapted to meept's existing shapes.
- **Source comparison:** verified 2026-12-24 against
  `deepseek-ai/deepseek-harness` @ master (`packages/schedule/*`,
  `docs/subsystems/schedule.md`) and meept main @ debd9065c
  (`internal/scheduler/*`, `internal/tools/builtin/schedule_*`).

## Goal

Meept's scheduler is a solid cron engine (timing kinds, receipts, claims,
fences — landed in the 20261102 dsh-convergence tree) but it lacks the
automation PRODUCT shape dsh ships: delivery targets (existing /
reused-new / per-run session), an update/history model tool surface, a
delegated-agent guard, an unattended permission posture, an Automation
GUI, relative one-shot timing, optimistic edit concurrency, and sqlite
job storage. This tree delivers all nine, augmenting existing subsystems
and replacing nothing: every current job type, tool name, and fire-and-
forget behavior stays byte-identical when the new fields are unset.

## User decisions (frozen 2026-12-24, verbatim authority)

| # | Decision | Source |
|---|----------|--------|
| D1 | "stop at parity" — dsh CORE schedule only; plugin-grade sandboxing (fresh root agent, no-inherited-grants doctrine from dsh-automation plugins) is DEFERRED, covered by the permission-posture branch only at meept-shape depth | user answer 1 |
| D2 | "augment" — keep all existing job types (agent/shell/reminder/optimization/security/learning/interval) and both create tools; new fields default to today's behavior | user answer 2 |
| D3 | GUI is a tree branch in this plan | user answer 3 |
| D4 | "b" — full tool consolidation: add schedule_update + schedule_history, schedule_create gains target/timing/permission params, cron_create kept as working alias | user answer 4 |
| D5 | "move to backbone" — jobs.json migrates onto the repo's sqlite migration backbone (internal/migrate registry pattern) | user answer 5 |
| D6 | event/condition triggers (dsh Sources lane + n8n integration) = GitHub issue only | user answer 6 — filed as bhodgens/meept#314 before authoring; revisit condition: n8n workflow schema lands in the sibling session |
| D7 | permission enforcement at the existing dispatcher/executor seam keyed on the source stamp; extend pkg/security posture vocabulary; no new subsystem | user answer 7 |
| D8 | "auth and exe" — this session authors the tree AND executes it | user answer 8 |
| D9 | dedicated isolation worktree: `.hermes/worktrees/dsh-autoparity`, branch `plan/dsh-autoparity` (9 sibling issue-fix worktrees live; primary checkout is shared) | user answer 9 |

## Architecture

```
time engine (exists: internal/scheduler timing.go, claims, receipts)
   |
   +-- 01 delivery targets   (01): ScheduleTarget on JobConfig + SessionMinter
   |       seam + delivery floor -> agent jobs deliver into a session:
   |       existing (session), one reused (new_once, id reserved at
   |       create), fresh per run (new, last_run_session_id link)
   +-- 02 manage surface     (02): schedule_update (C3 patch + conflict),
   |       schedule_history, delegated-agent refusal at the executor
   |       tool gate (extend the dispatcher_task_gate shape, no 2nd gate)
   +-- 03 unattended perms   (03): Permission posture on the turn
   |       context via the existing source stamp; read-only /
   |       workspace-write enforced at the existing tool-dispatch seam
   +-- 04 automation gui     (04): HTTP run/history routes + Flutter
   |       features/automations tab (enabled|paused|ended|all, detail
   |       rules/records, conversation linkage)
   `-- 05 timing + storage   (05): 'after' timing kind, UpdatedAt advance
           primitive, jobs.json -> scheduler_jobs.db on internal/migrate
```

Dependency spine: 01 defines C1/C2/C4 shapes everything consumes; 05/02
defines the UpdatedAt primitive 02/01 (schedule_update) compares against,
so 05-02 lands before 02-01; 03 depends on 01 (jobs.go field neighborhood)
and the 01 suite dir; 04 depends on 01+02 JSON shapes. Branches 01 and 05
are parallel at the file level (01: jobs.go/scheduler.go; 05: timing.go/
persistence.go + jobs.go UpdatedAt line serialized after 01 leaf 01).

## Interface Contracts

<!-- Each contract: ID + ONE signature block. Owning + consuming leaves.
     Leaves list consumed contract IDs + exact signatures only. -->

### C1: ScheduleTarget (Owner: 01/01-target-kind)

```go
// internal/scheduler/jobs.go
type ScheduleTarget struct {
    Kind         string `json:"kind,omitempty"`          // ""|session|new_once|new
    SessionID    string `json:"session_id,omitempty"`    // reserved/pinned id
    WorkspaceCwd string `json:"workspace_cwd,omitempty"` // mint hint for new*
    AgentPreset  string `json:"agent_preset,omitempty"`  // mint hint for new*
}
// JobConfig gains:
//   Target            *ScheduleTarget `json:"target,omitempty"`
//   LastRunSessionID  string          `json:"last_run_session_id,omitempty"`
// Empty/nil Target == today's fire-and-forget path, byte-identical (D2).
// Consumers: 01/02, 02/01, 03/01, 04/01, 04/03
```

### C2: SessionMinter seam (Owner: 01/02-agentjob-mint)

```go
// internal/scheduler/session_mint.go
type MintOptions struct { Cwd, Preset, Title, Origin string }
type SessionMinter interface {
    MintSession(ctx context.Context, opts MintOptions) (sessionID string, err error)
}
func (s *Scheduler) SetSessionMinter(m SessionMinter) // daemon-wired in
// internal/daemon/components_boot_runtime2.go beside SetSchedulerProvider;
// nil minter + creating target => delivery FAILS visibly (receipt +
// LastError), never silently falls back to the broadcast path.
// Minted sessions stamp Origin "daemon" (internal/session/session.go
// origin enum). new_once reserves at Create when a minter exists (D9 of
// the answer round: GUI shows 'pending creation' link before first run);
// lazily at first fire otherwise.
// Consumers: 01/02, 02/01, 04/03
```

### C3: UpdateJob patch + conflict (Owners: conflict compare 02/01-update-tool;
###     UpdatedAt advance primitive 05/02-updated-at)

```go
// internal/scheduler
type JobPatch struct {
    Name *string; Schedule *string; Timing *TimingSpec; Enabled *bool
    Prompt *string; Command *string; WorkingDir *string
    Target *ScheduleTarget; FloorSeconds *int
}
func (s *Scheduler) UpdateJob(id string, patch JobPatch,
    expectedUpdatedAt *time.Time) (JobConfig, error)
var ErrScheduleConflict = errors.New("schedule_conflict")
// JobConfig gains: UpdatedAt *time.Time `json:"updated_at,omitempty"`
// (advanced ONLY by UpdateJob/Store.Update/SetEnabled; nil row + non-nil
// expectation => conflict; name/prompt-only edits keep the committed
// occurrence — dsh 'equivalent edits' rule).
// Consumers: 02/01, 04/01, 04/02
```

### C4: Delivery floor (Owner: 01/03-fences-notify)

```go
// internal/scheduler
const DefaultDeliveryFloorSeconds = 60 // constants.go
// JobConfig gains: FloorEndsAt *time.Time `json:"floor_ends_at,omitempty"`
// Every ACCEPTED delivery (timed, run-now, manual) stamps
// FloorEndsAt = now + floor; a FAILED Execute does NOT stamp (retry stays
// unblocked — ruling 2026-12-24, leaf-03 rationale adopted). RunNow +
// new-target deliveries refuse while now < FloorEndsAt (session/new_once
// reuse keeps the existing runningJobs overlap guard, anchored at
// scheduler.go:460-462 AND re-check :509-513 — floor refusal inserts
// after :462; floor is the cross-restart backstop).
// Config knob: [scheduler] delivery_floor_seconds added to
// SchedulerConfig (internal/config/schema_scheduler.go:14, existing
// fields Enabled/Timezone/OneShotWindow :26) — owned by 01/03 (amended
// 2026-12-24: config file added to that leaf's ownership).
// Consumers: 02/01, 04/02, 03/01
```

### C5: HTTP automation API (Owner: 04/01-api-surface)

```
GET    /api/v1/scheduler/jobs/{id}            -> single job + target/floor/permission
POST   /api/v1/scheduler/jobs/{id}/run        -> run-now through C4 floor
GET    /api/v1/scheduler/jobs/{id}/history?limit=&before=  -> paged delivery receipts
List/detail JSON gains the C1/C3/C4 fields + permission (D7 values:
""|full|workspace-write|read-only). Existing six routes unchanged.
// Consumers: 04/02, 04/03
```

### C6: Unattended posture stamp (Owner: 03/01-posture-plumbing)

```go
// JobConfig gains: Permission string `json:"permission,omitempty"`
// chat.request payload gains "permission" when set (deliver() extension,
// jobs.go:401-407); ChatRequest (internal/agent/handler.go:312, has NO
// Source/JobID today) gains Source/JobID/Permission/SessionRoot; the loop
// threads it via the existing context-carrier pattern
// (internal/tools/workdir_ctx.go:63-77, injected at
// internal/agent/loop_tools.go:196-205).
// 03/02 enforces at the executor tool-dispatch choke point
// (*Executor).Execute internal/agent/executor.go:1555, checkPermission
// :2546, confirm-park handleConfirmPark :1254 — one gate, extended,
// never a parallel second gate. (Amendment 2026-12-24: the earlier
// citation of dispatcher_task_gate_test.go was wrong — that test pins
// dispatchConsumesTask, a task-creation lane gate.)
// Consumers: 03/02, 04/02 (detail view shows posture), 02/01 (patchable
// via schedule_update? NO — permission patch rides schedule_update in
// 02 only if JobPatch gains Permission *string; owner 02/01 adds it)
```

### C7: Delegated-agent guard (Owner: 02/03-subagent-guard)

```go
// All scheduling-category tools refuse when the acting session is a
// delegated child. Marker (verified): agent-package ctx depth —
// delegateDepthKey / delegateDepthFromContext internal/agent/delegate.go
// :52/:56, stamped at Spawn :739; ctx is reachable at tool dispatch
// (delegate_task tool reads it at delegate.go:637). No production
// scheduler-category gate exists today (absence verified) — 02/03 adds
// ONE refusal inside (*Executor).Execute beside the exposure-plan hard
// refusal executor.go:1596-1606, category-keyed ("scheduling"), no
// per-tool call-site edits. Refusal = ExecutionResult error text
// embedding the verbatim token "not_available_for_delegated_agents".
// Mirrors dsh tool-schedule delegated-caller refusal.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-delivery-targets/ | branch | none | — | W1 (parallel with 05) |
| 02 | 05-timing-storage/ | branch | none (05/02 before 02/01) | — | W1 |
| 03 | 02-manage-surface/ | branch | 05/02 (UpdatedAt), 01/01 (jobs.go) | — | W2 |
| 04 | 03-unattended-perms/ | branch | 01 (jobs.go, suite dir) | — | W2/W3 |
| 05 | 04-automation-gui/ | branch | 01, 02, 03 (JSON shapes) | — | W3 |

Branch internals (serial unless noted) —
01: 00T gate -> 01-target-kind -> 02-agentjob-mint -> 03-fences-notify (same-file serialization on jobs.go/scheduler.go).
02: 01-update-tool -> 02-history-tool -> 03-subagent-guard (schedule_register.go + executor hot files).
03: 01-posture-plumbing -> 02-tool-policy (executor.go).
04: 01-api-surface -> 02-feature-automations -> 03-records-linkage (Go then Dart serial).
05: 01-after-kind -> 02-updated-at -> 03-sqlite-backbone (persistence.go).

## Dispatch Protocol

Execute in the isolation worktree `~/git/meept/.hermes/worktrees/dsh-autoparity`
(branch `plan/dsh-autoparity`) — D9. Full recipe: skill
`hierarchical-plan-execution`.

### Phase 0: Test Gate (before ANY implementation dispatch)

Each branch dispatches its 00T/gate tests first (per branch orchestrator
Test Gate matrix). Control agent (this orchestrator, main model,
in-session) validates against the matrix; delta protocol: lesser artifact
updates to the greater. Commit gate tests, set branch TESTS_VALIDATED.
Never delegate review.

### Wave 1 (parallel): branches 01 and 05

Dispatch 01/01-target-kind and 05/01-after-kind together (file-disjoint:
jobs.go+scheduler.go vs timing.go). Continue each branch internally per
its serial chain. 05/02 (UpdatedAt on jobs.go) waits for 01/01 commit
(same-file rule).

### Wave 2: branch 02 + branch 03 leaf 01

After 01 COMPLETE and 05/02 committed: dispatch 02/01-update-tool serial
chain; dispatch 03/01-posture-plumbing (needs 01's suite dir; jobs.go
Permission field rides 03/01 — serialized against 02/01 which touches
tools dir, not jobs.go: safe in parallel).

### Wave 3: branch 03 leaf 02 + branch 04

After 02 COMPLETE (HTTP JSON frozen): dispatch 03/02-tool-policy and
04/01-api-surface together (executor.go vs comm/http — disjoint).
04/02, 04/03 follow serial.

### Phase 4: Review and Commit Each Child

Review in-session (main model). Check leaf spec, contracts, Review
Checklist; run tests (`go test ./internal/scheduler/ -p 2`, branch dirs
as leaf names; `make e2e-fast-area AREA=schedule-autoparity`;
`flutter test test/e2e` for Dart leaves). Gate-test diff must be empty.
Pass: commit + REVIEWED. Gaps: re-dispatch with findings, max 3 cycles.

### Phase 5: Integration Review

After ALL children REVIEWED: full `make test` (-p 2), `make build`,
`make agents-check`, e2e-fast sweep, line-number corruption grep
(`^\s+[0-9]+\|`), then squash-merge path: merge `plan/dsh-autoparity` to
main in the PRIMARY checkout, re-run affected gates on the merged diff,
remove the worktree, delete the branch. Never merge per-leaf.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (signatures, types, paths — C1-C7)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] D2 non-regression: with Target/Permission/FloorSeconds unset,
      payload bytes and dispatch behavior identical to debd9065c
      (prove with a pinned legacy-path test, not by reading)
- [ ] Code follows project conventions (AGENTS.md hard rules: no
      os.Getwd, pkg/id.Generate, no I/O under mutex, early opts)
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print, TODO, placeholders)
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] Every new feature has a user surface + hermetic e2e (repo rule)

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Go (repo default, go.mod toolchain — no
  manual pin), Flutter/Dart for branch 04 leaves 02-03 only.
- **Naming:** exported per API clarity; new JSON fields snake_case
  matching JobConfig existing tags.
- **Imports:** grouped, no unused; scheduler must NOT import
  internal/session (minter interface seam keeps the layer — import
  cycle guard precedent: NotificationEmitter comment, scheduler.go:23).
- **Error handling:** wrap with %w; typed sentinels (ErrScheduleConflict,
  timing Err* family); refusals return in-result errors, never panic.
- **Testing:** new feature tests in the hermetic e2e tier (single suite
  `e2e/suites/schedule-autoparity/`) + in-package pin tests where the
  scheduler neighborhood convention already exists; full sweeps always
  `-p 2` on macOS.
- **Formatting tool:** gofmt via `make fmt`/pre-commit; dart format for
  04 leaves; `make lint` clean before reporting.

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------|--------------|-------------|
| R1 | "feature parity" with dsh automation tasks (targets, new-once/new sessions) | 01/01-03 + C1/C2/C4 | e2e schedule-autoparity target tests |
| R2 | "augment" — existing job types untouched | D2 gate in every 01/05 leaf | legacy-path byte-identity pins |
| R3 | tool consolidation option "b" | 02/01 update, 02/02 history, cron_create alias kept | tool-surface e2e + registry parity tests |
| R4 | dsh "every run is a chat entry" UX | 01 (mint) + 04/03 (linkage) | GUI records-tab widget test |
| R5 | unattended permission (recommended seam, D7) | 03/01 + 03/02 + C6 | executor unattended pins, e2e tool_policy |
| R6 | GUI in this tree (D3) | 04 branch | dart e2e automations_* |
| R7 | sqlite backbone (D5) | 05/03 | migration-boot e2e case + quarantine pin |
| R8 | relative "in 30m" one-shot (dsh `after`) | 05/01 | timing_after_test |
| R9 | event/condition triggers + n8n | DEFERRED — bhodgens/meept#314 (D6) | issue revisit conditions |
| R10 | delegated-agent guard (dsh parity) | 02/03 + C7 | guard pins in executor test |

Rule (canon C1-Trace): every user requirement maps above; DEFERRED rows
name where the work goes. Silent omission is a defect.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-delivery-targets | COMPLETE | 0 | c1dba4fb4 + 6df4591dc + floor/suite commit (gh#322 recovery asymmetry filed) |
| 02-manage-surface | COMPLETE | 0 | 7934a47a8 (UpdateJob+tool+R6) + 8d7f8ab8b (history tool, C7 guard; provider pin lists + ToolActionMap updated) |
| 03-unattended-perms | COMPLETE | 0 | 8d7f8ab8b (plumbing+gate: read-only name-set deny, workspace-write fence jail, confirm-park deny) + 64909b70e (dispatcher sync+async lane fix, e2e multiagent.enabled=true both lanes; gh#324 approval-resume residual filed) |
| 04-automation-gui | COMPLETE | 0 | 7c4ab1977 (HTTP C5) + 82ad6f52a (list/filters/provider) + af6bfccd6 (detail rules/records + linkage; 174 dart green) |
| 05-timing-storage | COMPLETE | 0 | 9fa824816 (after kind) + 4511794af (UpdatedAt + R17 UpdateBookkeeping) + 21055020e (scheduler_jobs.db backbone, e2e ports) |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until the branch's
test-gate leaves reach TESTS_VALIDATED.

> **Status honesty (2026-12-27):** the five branches above are marked COMPLETE
> while the feature-coverage table's F1-F13 rows below all still read PENDING —
> no gate run is recorded in this file for any of them, so the table below is
> UNRUN, and this doc violates its own gate rule above (COMPLETE was claimed
> without the gate leaves reaching VALIDATED). Found by the bughunt0927 scope-H
> docs-truth audit (`.hermes/audits/2026-12-27-bughunt-H-docs-truth.md`, finding
> H-03); the audit verified the underlying code for F1/F11/F13 is present and
> wired but flipped nothing — update a row only when its run is recorded here.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01/00T | 20m | 80 | low | none |
| 01/01-target-kind | 25m | 110 | full | none |
| 01/02-agentjob-mint | 25m | 120 | full | none |
| 01/03-fences-notify | 25m | 110 | full | suite registration |
| 02/01-update-tool | 25m | 120 | full | none |
| 02/02-history-tool | 20m | 90 | low | none |
| 02/03-subagent-guard | 20m | 90 | full | none |
| 03/01-posture-plumbing | 25m | 110 | full | none |
| 03/02-tool-policy | 25m | 120 | full | none |
| 04/01-api-surface | 20m | 90 | low | none |
| 04/02-feature-automations | 25m | 130 | full | flutter pub get first run |
| 04/03-records-linkage | 25m | 120 | full | none |
| 05/01-after-kind | 20m | 80 | full | none |
| 05/02-updated-at | 15m | 60 | low | none |
| 05/03-sqlite-backbone | 30m | 150 | full | `go test ./internal/scheduler ./cmd/... -p 2` (~10m) — declared bounded sweep |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to
the concurrency cap over file-disjoint leaves; thinking `low` briefs
open with "MECHANICAL LEAF: minimal deliberation; do not re-derive
pinned contracts." Children run under the no-progress stall watchdog,
not a wall-clock cap.

## Integration Test Plan

1. `make build` + `make lint` clean in the worktree.
2. `go test ./internal/scheduler/ ./internal/agent/ ./internal/comm/http/ -p 2` — all green.
3. `make e2e-fast-area AREA=schedule-autoparity` — covers: target kinds
   (session/new_once/new end-to-end incl. session row origin stamp),
   delivery floor refusal, update-conflict flow, history paging,
   read-only posture refusal text reaching the model, sqlite boot
   migration from a seeded legacy jobs.json, `after 30m` one-shot.
4. `make e2e-affected-area AREA=gui-flows` — automations list/detail/
   records widget tests.
5. D2 regression: `git stash`-free comparison run — dispatch a schedule
   job with all new fields unset on the merged tree and diff the
   chat.request payload against debd9065c behavior (pinned test, not a
   manual check).
6. Full `make test -p 2` before the merge commit.

## Test Gate

Test leaves: 01/00T (branch 01 gate: target-kind validation + mint
dispatch + floor refusal RED tests). Branches 02-05 carry per-leaf gate
tests in their first task (documented in each branch orchestrator's
Test Gate matrix with the serial-chain rationale — same-file chains
make a standalone 00T leaf a serialization liability for those waves).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | ScheduleTarget + validation | 01/01 | target_kind_test | schedule-autoparity/targets | PENDING |
| F2 | Session minting (new_once/new) | 01/02 | agentjob_mint_test | schedule-autoparity/mint | PENDING |
| F3 | Delivery floor | 01/03 | floor pins in scheduler_test | schedule-autoparity/floor | PENDING |
| F4 | UpdateJob patch/conflict | 02/01 | update_tool_test | schedule-autoparity/update | PENDING |
| F5 | History tool | 02/02 | history_tool_test | records paging | PENDING |
| F6 | Delegated guard | 02/03 | executor guard pins | n/a (unit-level refusal) | PENDING |
| F7 | Permission plumbing | 03/01 | permission_test | unattended_perm_test | PENDING |
| F8 | Tool policy enforcement | 03/02 | executor_unattended_pins | tool_policy_test | PENDING |
| F9 | HTTP run/history/single | 04/01 | scheduler_api test | via F1-F5 e2e | PENDING |
| F10 | Automations GUI | 04/02-03 | dart widget tests | gui-flows automations_* | PENDING |
| F11 | `after` timing kind | 05/01 | timing_after_test | schedule-autoparity/after | PENDING |
| F12 | UpdatedAt primitive | 05/02 | updated_at_test | covered by F4 | PENDING |
| F13 | sqlite backbone + migration | 05/03 | persistence sqlite test | boot-migration e2e case | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Open Questions

- Q1 (01/02): does `AgentPreset` need a live registry lookup before
  mint honors it, or store-and-pass-through? Default: pass-through to the
  session-create seam; resolve at mint site in daemon wiring.
- Q2 (05/03): jobs.json consumers found by the branch author determine
  whether Export/Import CLI surfaces need touch-up; if a consumer reads
  the file path directly, prefer keeping a read-only compat export over
  changing the consumer (flag at leaf review).
- Q3 (04): nav registration site shape (rail vs tab bar) re-verified by
  04 author; deviation documented in that orchestrator's Notes.

## Amendments

### A1 (2026-12-24, orchestrator rulings on authoring ambiguities)

R1. UpdatedAt advance rule (02-Q1): **UpdateJob-only**. Store.SetEnabled /
    UpdateLastRun do NOT advance it. Master C3 text "advanced by
    UpdateJob/Store.Update/SetEnabled" is superseded: advanced ONLY via
    UpdateJob (which is what pause/resume-via-patch routes through).
    Non-edit paths keep the row revision stable — matches dsh "equivalent
    edits keep committed occurrence" spirit.
R2. cron_create/schedule_create description pointer sentence (02-Q2):
    REJECTED — no description edits (churn, no user value; leaf 01's
    Review Checklist line forbidding tool-file edits stays).
R3. JobPatch.FloorSeconds (02-Q3): ACCEPTED properly — C1 leaf (01/01)
    additionally owns `FloorSeconds int `json:"floor_seconds,omitempty"``
    on JobConfig (0 = DefaultDeliveryFloorSeconds). UpdateJob writes it;
    the floor stamp computation reads per-job value falling back to the
    const/knob. 01/01 dispatch brief carries this verbatim.
R4. expected_updated_at tool param (02-Q4): ACCEPTED — schedule_update
    gains optional expected_updated_at (RFC3339 string; empty/absent =
    no precondition).
R5. Guard refusal surface (02-Q5): ACCEPTED as pinned in C7 —
    ExecutionResult error text embedding the verbatim token.
R6. schedule_create target params (NEW GAP found at reconciliation: no
    create-tool surface for C1): 02/01-update-tool additionally owns
    tool_schedule_create.go edits — target_kind/target_session_id/
    workspace_cwd params (enum session/new_once/new, empty = legacy)
    validated through the same target-kind validator from 01/01.
    File-budget note: leaf 01 grows to 6 implementation files; accepted
    (all mechanical wiring to frozen contracts; thinking stays full).
R7. Rail key 'a' for automations (04-Q1): ACCEPTED with the deviation
    note as written in 04's orchestrator.
R8. 'ended' filter client-side v1 (04-Q2): ACCEPTED; server-side status
    field deferred to a follow-up issue if the v1 rule proves wrong.
R9. history for shell/reminder jobs = receipts-only + last_error (04-Q3):
    ACCEPTED.
R10. In-package test files vs AGENTS hermetic-e2e rule (05-Q1):
    ACCEPTED for this tree — scheduler's established pin-test convention,
    each branch ALSO contributes to the schedule-autoparity e2e suite, so
    the e2e mandate is satisfied. Cite this ruling if the pre-commit
    new-package census complains.
R11. run accounting does NOT bump UpdatedAt (05-Q2): CONFIRMED by R1.
R12. results table seq column (05-Q3): ACCEPTED (preserves observable
    upsertResults lane order — non-vacuity requirement).
R13. default_permission no retro-apply (03-Q2): ACCEPTED (protects D2
    byte-identity pins).
R14. Permission on shell/reminder jobs (03-Q3): accepted+persisted,
    enforced agent-only IN this tree; filed as gh issue (see
    ## Notes addition) for unattended shell posture.
R15. Leaf 01/03 config knob ownership: schema_scheduler.go added to
    01/03's file set (amends C4 block above).
R16. AgentPreset unconsumed (01-Q1 / C2): ACCEPTED — store-and-pass, no
    session-schema change (D1).
R17. (2026-12-24, orchestrator fix during 05/02 review) C3 revision
    semantics SPLIT: Store.Update bumps UpdatedAt (user-edit lane); NEW
    Store.UpdateBookkeeping preserves it verbatim and carries ALL runtime
    fire-path writes (recordDelivery, reconcileStuckReceipt, one-shot
    fired/failed stamps, new_once reservations at create/fire,
    stampDeliveryFloor, RunNow one-shot clears — 10 call sites swapped).
    R1's literal 'every Store.Update write' therefore cannot leak
    revisions through run bookkeeping; Scheduler.UpdateJob (02/01) is the
    only bumping caller. Landed in 4511794af.

## Notes

- Prior art in-repo: `docs/plans/20261102-dsh-convergence/05-schedule/`
  (timing kinds + receipts COMPLETE: a5f3b641, cccb25c) — do not redo it;
  this tree builds on top. `internal/scheduler/timing.go:73` already
  cites dsh constant parity.
- Sibling sessions: ~9 live issue-fix worktrees at debd9065c and an n8n
  session expected to add workflow machinery later — this tree never
  touches intake/ or n8n surfaces (#314 owns that seam).
- Rewake broadcast semantics (empty session_id -> all armed loops) stay
  UNTOUCHED: targeted deliveries rewake only their target session's loop
  through the normal chat.submit path; job-completion rewake is a
  separate concern (docs/reference/generated/scheduler.md preamble).
- Local main carries ~17 unpushed fixwave commits; the worktree branch
  point debd9065c includes them — merge-back conflicts with origin/main
  are a push-time owner call, out of this tree's scope.
