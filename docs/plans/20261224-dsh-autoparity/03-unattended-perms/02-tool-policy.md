# Executor Unattended Tool Policy - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Write the RED pin tests first (they
> are this leaf's own gate), then make them pass. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and
> stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Enforce the unattended permission posture at the ONE existing
  executor tool-dispatch gate: read-only refusals, workspace-write fence
  jail, scheduler-turn approval fail-closed. Consumes leaf 01's stamping.
- **Dependencies:** 01-posture-plumbing COMMITTED (same hot files:
  internal/agent/executor.go; branch 02/03's C7 delegated-agent guard may
  already sit in the same region — read it, add beside it, do not wrap it).
- **Estimated Context:** ~90K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none (package-scoped `go test -p 2`; one file-filtered
  e2e suite run)
- **Concurrency Group:** A→B SERIAL (runs strictly after 01 commits — executor.go overlap)

## Goal

Turn the posture data leaf 01 threads into enforcement, inside the
existing `Executor.Execute` permission flow (executor.go:1555): when the
tool context carries `UnattendedPosture{Source:"scheduler", ...}` —
- **read-only**: the pinned mutating-tool set (orchestrator Architecture
  table; names as registered: `shell`, `file_write`, `file_edit`,
  `file_delete`, `remember`, `schedule_create`, `cron_create`, `job_start`,
  `job_stop`) returns an in-result refusal
  `{Success:false, Error:"tool_not_permitted_unattended_read_only"}` —
  never a panic, never a silent drop: the refusal text must reach the
  model's transcript (non-vacuity pin);
- **workspace-write**: filesystem/shell mutation is judged against the
  job's persisted SessionRoot by arming the checker's EXISTING fence seam
  (`PermissionChecker.SetFence`, permissions.go:423 — consulted via
  CheckPathFence :488 and the `job_start` arm :828) with a production
  `agent.NewSessionFenceStage` (fence_stage.go:412) minted on that root —
  the same mint the shell-job fire-time path uses (schedule_fence_pins_test.go
  header: "The production fence mint lives in agent.NewSessionFenceStage
  ... the seam is structural");
- **posture gate placement**: the decision function runs in Execute after
  the existing `checkPermission` call (executor.go:2546) and its
  NeedsConfirm handling (executor.go:1707), immediately BEFORE the
  `!result.Allowed` deny return (executor.go:1736 region) — ONE gate
  extended, never a parallel second gate (D7).
- **no interactive approvals**: a scheduler turn must never park waiting
  for a human. Existing posture is already fail-closed WITHOUT a sink
  (`confirmRegistry == nil` → hard deny "action requires user confirmation",
  executor.go:1254-1262) — VERIFIED — but the daemon arms a sink
  manager-wide (manager.go:73-84 SetConfirmSink), so a scheduler turn on a
  fully-wired daemon CAN park. Guard: in `handleConfirmPark`, posture
  Source=="scheduler" → return the deny ExecutionResult directly (never
  ParkToolCall), error string `"action denied: unattended turn cannot await confirmation"`.

## Context

- Worktree `/Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity`
  (branch `plan/dsh-autoparity`).
- Leaf 01 landed the plumbing you consume: `tools.UnattendedPosture` +
  `tools.UnattendedPostureFromContext` (internal/tools/unattended_ctx.go,
  mirrors workdir_ctx.go), injected at loop_tools.go's executeToolCallsUngated
  site, JobConfig/AgentJobConfig fields, payload keys. This leaf adds NO
  scheduler-side or handler-side logic — if you think you need a field,
  leaf 01 missed it: report the gap instead of editing jobs.go (branch
  01's committed neighborhood).
- Employee enforcement precedent (the shape borrowed, per D7's no-new-shapes
  rule): the constitution's `ToolsAllowed`/`ToolsForbidden` lists
  (internal/employee/constitution.go:251-255) resolve to a per-call
  decision enforced by the engine's checkpoints (enforcement.go:2). The
  unattended analogue is a per-TURN list consulted at ONE checkpoint — the
  executor gate — because an unattended job has no operator to answer
  mid-turn checkpoints. Implement the read-only set as
  `map[string]bool` (`unattendedReadOnlyDeniedTools`) beside the existing
  `ToolActionMap` (executor.go:281) and `autoPassTools` map precedent in
  the same file — same file, same style, no new file for policy tables.
- Fence stage for workspace-write: mint with the POSTURE's SessionRoot.
  Where the loop/executor already mints a session fence for interactive
  turns (fence_stage.go:518/:559/:846 `clone.SetFence(stage)` sites), the
  unattended turn RE-ARMS the executor's checker clone with the job-root
  stage (PermissionChecker is shared — use the clone pattern those sites
  already establish; never SetFence on the shared daemon checker). If
  SessionRoot is empty on a workspace-write job (legacy row), fall back to
  the refusal posture for mutating fs/shell tools with reason
  "no session root recorded for this job" (fail-closed, in-result).
- pkg/security vocabulary reuse (D7): deny reasons flow through the
  existing CheckResult shape — set `RuleSource:"fence"` for fence denials
  (permissions_jobstart_alias_test.go asserts that value; mirror it) so
  audit logs classify posture denials identically to shell-job fence denies.
- Test file pin naming follows repo convention:
  `internal/agent/executor_unattended_pins_test.go` (cf. dispatcher_task_gate_test.go,
  schedule_fence_pins_test.go).

## Verified Anchors

<!-- Grep-confirmed at authoring time against debd9065c + leaf-01's
     committed shape. Re-anchor by symbol; line drift expected after 02/03. -->

- internal/agent/executor.go:1555 - `func (e *Executor) Execute(ctx,
  toolCall) *ExecutionResult` - THE tool-dispatch choke point (D7 seam).
- internal/agent/executor.go:1640-1660 - no-checker fail-closed branch
  (allowSafeTools map literal, deny Error "security system not configured
  - tool execution blocked by fail-closed policy") - shows the refusal
  ExecutionResult shape to copy: `{ToolCallID, Success:false, Error}`.
- internal/agent/executor.go:~1681-1742 - post-check flow: operator-approval
  stamp override → NeedsConfirm → handleConfirmPark (:1707) → `!result.Allowed`
  deny return logging `"Tool blocked by security"` (:~1722-1742) — insert
  the posture gate between checkPermission's NeedsConfirm handling and the
  !Allowed deny, per Goal.
- internal/agent/executor.go:2546 - `func (e *Executor) checkPermission` -
  tool name → action via ToolActionMap (:281); shell tool registers as
  name **"shell"** (shell.go:437, schema_constants.go:69 `schemaJobTypeShell
  = "shell"`) mapped to ToolShellExecute (:283) — the orchestrator's
  brief-name "shell_execute" is the ACTION constant, not the tool name;
  the policy map keys on tool NAMES.
- internal/agent/executor.go:1254 - `func (e *Executor) handleConfirmPark`
  - `confirmRegistry == nil` fail-closed deny (:1255-1262, VERIFIED as
  the no-sink posture); sink IS armed daemon-side (manager.go:68-84) —
  the park path (ParkToolCall, :1272) is what the scheduler guard must
  bypass.
- internal/agent/executor.go:1375/:1399 - SetRegistry / SetSecurityChecker -
  checker is a field (`e.security`, mu-guarded; checkPermission reads
  e.mu.RLock at :2549) — clone-and-SetFence for the job-root stage.
- internal/agent/fence_stage.go:412 - `NewSessionFenceStage` (jail
  semantics, ErrOutsideSessionRoot; :434 NewSessionFenceExtraStage twin) -
  production mint to reuse for the workspace-write root.
- pkg/security/permissions.go:423/:438/:448 - SetFence / snapshotFence /
  FenceStageSet; :488 CheckPathFence(path, op) → fence.CheckPath;
  :828 `case "job_start"` arm (working_dir + legacy `workdir` alias — the
  RG-12 pins in permissions_jobstart_alias_test.go:8-27 show the dual-key
  shape and `RuleSource=="fence"` assertion).
- pkg/security/fence.go:14-17 - `FenceStage interface { CheckPath(path, op
  string) error; CheckCommand(command, workDir string) error }` - structural
  seam (schedule_fence_pins_test.go header confirms test doubles satisfy it).
- internal/tools/unattended_ctx.go (leaf 01, NEW) -
  UnattendedPostureFromContext / ContextWithUnattendedPosture - the gate's
  input; bool=false ⇒ zero-cost pass-through.
- internal/agent/loop_tools.go:~199-210 - injection site (leaf 01 added
  the posture stamp beside ContextWithWorkingDir) - ctx reaches Execute
  through this path; verify Execute's ctx parameter carries it (if a call
  site drops ctx, that's the bug to fix HERE, minimal diff).
- e2e/suites/schedule-autoparity/unattended_perm_test.go (leaf 01, NEW) -
  suite dir + build-tag + harness bootstrap pattern to copy into this
  leaf's e2e file (same dir; append, never re-register).
- e2e/suites/approval-wait/approval_wait_test.go - hermetic assertion
  pattern for "refusal text reaches the model" (mirror for non-vacuity).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent/executor.go additions (ONE gate region, no new files):
var unattendedReadOnlyDeniedTools = map[string]bool{
    "shell": true, "file_write": true, "file_edit": true,
    "file_delete": true, "remember": true, "schedule_create": true,
    "cron_create": true, "job_start": true, "job_stop": true,
}
// func (e *Executor) checkUnattendedPosture(ctx context.Context,
//     toolName string, args map[string]any) *ExecutionResult
//   nil  => posture absent/full: fall through, behavior byte-identical
//   non-nil => in-result refusal (read-only deny / fence deny /
//              empty-root fail-closed deny)
// Refusal strings (FROZEN wire vocabulary):
//   "tool_not_permitted_unattended_read_only"
//   "permission denied: <fence reason>" (CheckResult-shaped, RuleSource fence)
//   "action denied: unattended turn cannot await confirmation" (park guard)

// internal/agent/executor.go handleConfirmPark guard clause (top):
//   if p, ok := tools.UnattendedPostureFromContext(ctx); ok && p.Source == "scheduler" {
//       return deny result (above string)   // never ParkToolCall
//   }
```

### What This Leaf Consumes

- [C6 stamping — leaf 01 committed]: `tools.UnattendedPosture{Source,
  JobID, Permission, SessionRoot}` + `UnattendedPostureFromContext(ctx) (p, ok)`;
  posture injection at loop_tools.go. Signatures pinned in
  ./orchestrator.md C6 + 01-posture-plumbing.md "What This Leaf Exposes".
- [fence mint]: `agent.NewSessionFenceStage(root string, noFence bool,
  sessionID string) security.FenceStage` family (fence_stage.go:412 — read
  the exact signature at its site; daemon wiring precedent
  components_boot_runtime2.go:365 `WithSessionFenceFactory`).
- [C7 delegated-agent guard — branch 02/03 IF already merged]: sits in the
  same Execute region; the posture gate must compose (C7 refusal takes
  precedence for scheduling tools in delegated sessions; posture refusal
  otherwise). Read executor.go at dispatch time; do not re-implement C7.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Pin tests for the whole policy (fail RED before any hook): read-only refusal set + pass-throughs, non-vacuity, workspace-write jail, empty-root fail-closed, scheduler park-guard deny, full/empty posture no-op | Test: internal/agent/executor_unattended_pins_test.go (new; tests + fake registry/fence doubles) | `go test ./internal/agent/ -run 'TestUnattended' -p 2` | compile FAIL: checkUnattendedPosture undefined (and posture-map pins fail) | all PASS | read-only pins: Given ctx posture {scheduler, read-only}; When Execute("file_write"); Then result.Success==false && result.Error=="tool_not_permitted_unattended_read_only" and the tool's Execute was NEVER called (fake counts calls); When Execute("file_read"); Then allowed |
| T2 | Implement the posture gate in Execute: call checkUnattendedPosture after checkPermission/NeedsConfirm handling, before the !Allowed deny return; read-only branch | Modify: internal/agent/executor.go (Execute region :1681-1742; policy map beside ToolActionMap :281) | `go test ./internal/agent/ -run 'TestUnattended_ReadOnly|TestUnattended_FullAndEmpty' -p 2` | n/a (makes T1 read-only pins pass) | PASS | - |
| T3 | Non-vacuity pin+proof: refusal ExecutionResult.Error flows into the tool-result message the model sees (mirror existing deny assertion shape; check how the loop serializes ExecutionResult errors into tool_result content — pin the SAME string reaching the conversation, not just the struct) | Modify: internal/agent/executor_unattended_pins_test.go; adjust loop serialization ONLY if the pin proves it drops the text | `go test ./internal/agent/ -run 'TestUnattended_ReadOnlyRefusalTextReachesModel' -p 2` | FAIL before pin lands: assertion absent | PASS | Given a stub LLM issuing one file_write call on a read-only unattended turn; When the turn runs to completion; Then the transcript's tool_result content contains "tool_not_permitted_unattended_read_only" |
| T4 | workspace-write branch: mint NewSessionFenceStage on posture.SessionRoot, clone the checker (clone precedent fence_stage.go:518), SetFence on the clone for the duration of the judged call (or pre-judge fs/shell paths via CheckPathFence/CheckCommand on the stage directly — cheaper, choose ONE, keep it structural); deny => fence-shaped refusal; empty root => fail-closed refuse | Modify: internal/agent/executor.go (T2 function body) | `go test ./internal/agent/ -run 'TestUnattended_WorkspaceWrite' -p 2` | n/a | PASS | Given posture {scheduler, workspace-write, root R}; When file_write path R/sub/file; Then allowed; When path OUTSIDE R; Then refused with RuleSource-classified fence reason; When root empty; Then refused "no session root recorded" |
| T5 | Scheduler approval guard in handleConfirmPark (top-of-func, before the confirmRegistry nil check's behavior changes for anyone else): scheduler posture + NeedsConfirm => deny, never park | Modify: internal/agent/executor.go:1254 region | `go test ./internal/agent/ -run 'TestUnattended_SchedulerTurn_ApprovalResolvesDeny' -p 2` (pin: armed confirm sink + high-risk tool + scheduler ctx ⇒ immediate deny result, registry stayed EMPTY — no pending call recorded) | FAIL: call parks (registry gets an entry) | PASS | Given scheduler ctx and e.confirmRegistry wired; When Execute hits a NeedsConfirm verdict; Then result.Error=="action denied: unattended turn cannot await confirmation" and no pending call exists; Given interactive ctx; Then unchanged park behavior (pin both sides) |
| T6 | e2e: end-to-end read-only refusal + workspace-write confinement on a fired job | Create: e2e/suites/schedule-autoparity/tool_policy_test.go (`//go:build e2e`) | `go test -tags e2e ./e2e/suites/schedule-autoparity/ -run TestToolPolicy -p 2` then `make e2e-fast-area AREA=schedule-autoparity` | FAIL before T2-T5: tool executes (file appears) | PASS | Given a fired read-only agent job whose prompt makes the fake LLM call file_write; When the daemon runs the turn; Then the transcript contains the refusal string and the target file was NOT created; Given workspace-write job: write inside creator root succeeds, outside refused |
| T7 | Doc + surface parity touch: one paragraph in docs/workflows (the scheduler doc branch 01 names — grep docs/workflows for scheduler.md; if branch 01 created it, extend; else add posture note to the closest existing scheduler doc) describing the three postures and refusal strings | Modify: docs/workflows/<scheduler doc> | `make agents-check` (if AGENTS.md pointers touched — they shouldn't be) | n/a | clean | Given an operator reads the doc; Then posture values and the two refusal strings appear verbatim |

**Worked expansion — T1/T2 (canonical RED→GREEN):**

T1 (write first, watch it fail):

```go
// internal/agent/executor_unattended_pins_test.go
func TestUnattended_ReadOnlyRefusesMutatingTools(t *testing.T) {
    for _, name := range []string{"shell", "file_write", "file_edit",
        "file_delete", "remember", "schedule_create", "cron_create",
        "job_start", "job_stop"} {
        e, calls := newUnattendedTestExecutor(t, tools.UnattendedPosture{
            Source: "scheduler", Permission: "read-only"})
        ctx := tools.ContextWithUnattendedPosture(context.Background(),
            tools.UnattendedPosture{Source: "scheduler", Permission: "read-only"})
        res := e.Execute(ctx, stubToolCall(name))
        if res.Success || res.Error != "tool_not_permitted_unattended_read_only" {
            t.Errorf("%s: got success=%v err=%q", name, res.Success, res.Error)
        }
        if *calls != 0 { t.Errorf("%s executed despite read-only posture", name) }
    }
}
```

Verify failure: `go test ./internal/agent/ -run TestUnattended_ReadOnly -p 2`
Expected: compile FAIL — `checkUnattendedPosture` referenced by T2 stub or
refusal never returned (tool executed). The test double `newUnattendedTestExecutor`
registers no-op fake tools under the pinned names + a real
`security.NewPermissionChecker(security.Config{})` (pattern:
permissions_jobstart_alias_test.go's `fakeFence` + `pc.SetFence(fence)`).

T2 (minimal implementation) in Execute, right before the `!result.Allowed`
deny block:

```go
if p, ok := tools.UnattendedPostureFromContext(ctx); ok && p.Source == "scheduler" {
    if denied := e.checkUnattendedPosture(ctx, p, toolName, args); denied != nil {
        denied.ToolCallID = toolCall.ID
        return denied
    }
}
```

with the read-only branch of checkUnattendedPosture:

```go
if p.Permission == "read-only" && unattendedReadOnlyDeniedTools[toolName] {
    return &ExecutionResult{Success: false,
        Error: "tool_not_permitted_unattended_read_only"}
}
```

`p.Permission` of `""` or `"full"` must return nil FIRST (no-op guarantee
pin: TestUnattended_FullAndEmpty_NoOp asserts every tool still executes).

## Self-Verification Checklist

- [ ] All 7 tasks implemented; every pin written RED first
- [ ] ONE gate: all policy logic reached from the single Execute insertion
      point; grep confirms no second `Unattended` check anywhere else in
      internal/agent outside test doubles
- [ ] Refusal strings byte-exact: `tool_not_permitted_unattended_read_only`,
      `action denied: unattended turn cannot await confirmation`
- [ ] Non-vacuity pin passes for real (transcript assertion, T3 — not just
      the struct field)
- [ ] Interactive turns untouched: every pin includes the
      not-stamped-counterpart assertion (ok=false => today's behavior)
- [ ] Fence denial path clones the checker — `git diff` must NOT show a
      SetFence call on a shared/daemon checker instance
- [ ] `go test ./internal/agent/ ./internal/scheduler/ -p 2` green
      (leaf 01 + branch 01 pins unbroken); existing dispatcher_task_gate_test,
      fence pins untouched
- [ ] e2e file has `//go:build e2e`, lives in schedule-autoparity dir,
      manifest untouched; `make e2e-fast-area AREA=schedule-autoparity` green
- [ ] Doc updated (T7); no debug artifacts; no line-number corruption
- [ ] No scheduler/handler-side edits (fields leaf 01 missed => report, don't fix here)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** the 7 verify commands; last 20 lines of
   `go test ./internal/agent/ -run 'TestUnattended' -v -p 2` and the
   `make e2e-fast-area AREA=schedule-autoparity` run
3. **Deviations:** none / list with rationale (esp. C7 composition decisions
   if branch 02/03 landed first, and any executor.go anchor drift)

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; pins unmodified after going green
- [ ] Contract block matches exactly (function placement, refusal strings,
      map contents — the map must be the 9 pinned names, no category sweep,
      no IsReadOnly() call as the predicate: shell `IsReadOnly` is
      input-dependent and read-only posture must hard-deny the TOOL,
      orchestrator pinned this)
- [ ] Fence reuse is the EXISTING seam (SetFence on a clone +
      NewSessionFenceStage) — zero new subsystem, zero new interface
      (D7; diff should show no new type implementing FenceStage)
- [ ] Park guard: deny returns BEFORE ParkToolCall; interactive park
      behavior byte-identical (both sides pinned in T5)
- [ ] Empty-root workspace-write fails CLOSED (refusal, not allowance)
- [ ] Deny log line includes tool+reason like the existing
      "Tool blocked by security" block (:1722 region) — auditability parity
- [ ] No scope creep into leaf 01 files; conventions followed; no artifacts
- [ ] Line-number corruption grep clean

Output: APPROVED or specific gaps with file + line references.

## Notes

- Anchor corrections vs the authoring brief: (1) the brief claimed
  `dispatcher_task_gate_test.go` pins "an existing scheduler gate" whose
  production func should be extended — VERIFIED it pins
  `dispatchConsumesTask` (dispatcher.go:2956), the TASK-creation lane
  (quickplan/orphan-task regression), NOT the tool-dispatch choke point.
  The real, existing tool-dispatch choke point is `Executor.Execute`
  (executor.go:1555) with its checkPermission/NeedsConfirm/deny flow —
  this leaf extends THAT (still one gate, no new subsystem; D7 intent
  preserved, literal instruction re-anchored). Orchestrator adjudicated
  this in its Open Questions #1. (2) The shell tool's registered NAME is
  "shell" (schema_constants.go:69), not "shell_execute" ("shell_execute"
  / ToolShellExecute is the pkg/security ACTION constant, executor.go:283
  ToolActionMap entry). (3) `agent.NewSessionFenceStage` was brief-claimed
  "in internal/agent — anchor it": confirmed at internal/agent/fence_stage.go:412
  (NOT at any jobs.go line).
- Approval fail-closed verification result (brief asked "verify"): PARTIALLY
  true today — hard-deny only when no sink is wired (executor.go:1255);
  the daemon wires one manager-wide (manager.go:73-84), so scheduler turns
  on a normal daemon CAN park forever waiting for an operator who never
  comes. T5's guard is therefore REQUIRED, not speculative.
- The mutating set deliberately includes `schedule_create`/`cron_create`
  (a read-only automation must not spawn more automation) and `job_start`
  (unattended shell spawn escapes the whole point), matching the brief.
  `git_commit`, `github_pr_*`, `delegate_task` are NOT in the pinned set
  (dsh core posture covers write-class tools; extending to those is a
  posture-v2 question — Open Questions #3 territory, do not add silently).
- If branch 02/03's C7 delegated-agent guard is present in Execute at
  dispatch time, place the posture gate AFTER it (identity refusal beats
  posture refusal) and cross-reference both pins in one table comment.
