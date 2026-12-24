# Unattended Posture Plumbing - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Write the RED pin/e2e tests first
> (they are this leaf's own gate), then make them pass. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and
> stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Persist a per-job permission posture, carry it from the
  scheduler's chat.request payload onto the agent turn's tool context via
  the existing context-carrier pattern. NO enforcement logic here — that is
  leaf 02.
- **Dependencies:** branch 01 COMPLETE (owns jobs.go field neighborhood +
  creates/registers `e2e/suites/schedule-autoparity/`), branch 02/01
  committed (schedule_create file edit neighbor). Serialized BEFORE 02-tool-policy.
- **Estimated Context:** ~85K
- **Budget:** wall [25m] | tool calls [110] | thinking [full]
- **Budget exceptions:** none (package-scoped `go test -p 2` runs only)
- **Concurrency Group:** A (runs alone; 02-tool-policy follows commit)

## Goal

Give a scheduled job a declared permission posture and make it visible on
the delivered turn. Concretely: `JobConfig.Permission` (`""|full|
workspace-write|read-only`) persisted + validated; `deliver()` stamps
`"permission"` into the chat.request payload when the posture is
non-default; `ChatRequest` gains `Source`/`JobID`/`Permission` (verified:
NO such fields exist today at handler.go:312 — the handler currently
unmarshals `source` into nothing); the AgentLoop threads a
`tools.UnattendedPosture` value onto the tool context at the existing
injection site, shaped exactly like `tools.WorkingDirFromContext`. When
Permission is unset/`full`, every payload byte and behavior is identical
to today (D2) — a pinned test proves it.

## Context

- Repo: Go monorepo `/Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity`
  (branch `plan/dsh-autoparity`). Run all commands there.
- The scheduler's `AgentJob.deliver` publishes chat.request to the bus;
  the agent handler consumes it. The stamp `'source': 'scheduler'` is
  already in the payload but never read on the agent side — this leaf
  closes exactly that gap (D7's "keyed on the source stamp").
- The context-carrier pattern to mirror (do not invent a new shape):
  `internal/tools/workdir_ctx.go` — unexported `struct{}` ctx key,
  `XFromContext(ctx)`, `ContextWithX(ctx, v)`, empty value stores nothing.
  The injection site is `AgentLoop.executeToolCallsUngated`
  (`internal/agent/loop_tools.go:199-205`) which already stamps working
  dir, session id, agent id on the same ctx.
- Owner ruling 3b precedent for "the creator jailed the root":
  `ShellJobConfig.SessionRoot` (jobs.go:139) persisted by schedule_create
  from `tools.WorkingDirFromContext(ctx)` (tool_schedule_create.go:230).
  For an AGENT job with `workspace-write`, the same creator-root is
  captured — pinned location: `AgentJobConfig.SessionRoot`
  `json:"session_root,omitempty"`, stamped in schedule_create the same
  one-liner the shell case already uses. Leaf 02 consumes it; this leaf
  persists and delivers it (payload `"session_root"` alongside
  `"permission"` when posture is workspace-write and root non-empty).
- `[scheduler] default_permission`: optional config knob (schema_scheduler.go)
  — resolved by the SCHEDULER at deliver time: when `cfg.Permission == ""`
  and the knob is `full`/empty, payload unchanged (no key). The knob value
  only materializes as a payload `permission` when it is non-default.
  Interactive turns are NEVER affected (the knob lives in [scheduler]).
- e2e conventions: `docs/workflows/e2e-testing.md` — suite dir already
  exists from branch 01 (`e2e/suites/schedule-autoparity/`, manifest-
  registered ONCE); ADD a file to it, do not create a new suite, do not
  touch the manifest registration (a path_map entry under
  `"internal/scheduler/": [... "scheduler" ...]` in e2e/manifest.json
  already routes scheduler changes; if branch 01's registration included
  `schedule-autoparity`, leave it byte-identical).

## Verified Anchors

<!-- Grep-confirmed at authoring time against debd9065c in the worktree.
     Re-anchor by SYMBOL after branches 01/02 land (same files edited upstream). -->

- internal/scheduler/jobs.go:52 - `type JobConfig struct` (Tags :62,
  Metadata :63) - add `Permission` after the Metadata neighborhood.
- internal/scheduler/jobs.go:97 - `type AgentJobConfig struct` (Prompt :98,
  TargetSessionID :109) - add `SessionRoot string json:"session_root,omitempty"`.
- internal/scheduler/jobs.go:395 - `func (j *AgentJob) deliver` - payload
  map literal :401-407 already has `"source": "scheduler"` (:403) and
  `SchedulerKeyJobID: j.id` (:404) - extend the map, keep unset-key
  byte-identity.
- internal/scheduler/jobs.go:1251 - `func ValidateJobConfig(cfg JobConfig) error`
  - call sites: scheduler.go:399, rpc.go:104 (Create path — validation
  fires automatically for schedule_create AND RPC creates).
- internal/scheduler/constants.go:5 - `SchedulerKeyJobID = "job_id"` - add
  posture constants in this const block.
- internal/agent/handler.go:312 - `type ChatRequest struct` - fields
  Message/ConversationID/SessionID/AgentID/SourceClient(:317)/Model/
  TurnID/ThreadSessionID. VERIFIED: no `Source`, no `JobID`, no
  `Permission` field exists. Unmarshal site: handler.go:952-953.
- internal/tools/workdir_ctx.go:63-77 - `WorkingDirFromContext` /
  `ContextWithWorkingDir` - THE shape to mirror for the posture carrier.
- internal/agent/loop_tools.go:196-205 - `executeToolCallsUngated` ctx
  injection site (ContextWithWorkingDir :199, ContextWithSessionID,
  ContextWithAgentID) - add the posture injection here.
- internal/tools/builtin/tool_schedule_create.go:38/:40 - `Name() ==
  "schedule_create"`, `Category() == "scheduling"`; :46 `Parameters()`
  schema map - add the `permission` enum property; :230 - existing
  `shellCfg.SessionRoot = tools.WorkingDirFromContext(ctx)` one-liner
  precedent to mirror for the agent case.
- internal/config/schema_scheduler.go:14 - `type SchedulerConfig struct`
  (Enabled, Timezone, OneShotWindow :26) + `EffectiveOneShotWindow` (:32) -
  add `DefaultPermission string json:"default_permission"` +
  `EffectiveDefaultPermission()` following that getter's zero-value pattern.
- internal/agent/handler.go:4503 - `h.loop.SetWorkingDir(workingPath)` -
  loop-identity setter precedent; add `SetUnattendedPosture` twin on the
  loop (grep the loop type for where `GetWorkingDir` lives and add beside it).
- e2e/suites/approval-wait/approval_wait_test.go - existing hermetic
  pattern for asserting daemon-visible refusal text reaches the model
  (leaf 02 leans on it; this leaf's e2e asserts payload persistence).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/constants.go (const block :3-9):
PermissionFull          = "full"
PermissionWorkspaceWrite = "workspace-write"
PermissionReadOnly      = "read-only"
// plus SchedulerKeyPermission = "permission" (payload key, matches
// constants.go:5 SchedulerKeyJobID style).

// internal/scheduler/jobs.go:
Permission string `json:"permission,omitempty"`           // JobConfig
SessionRoot string `json:"session_root,omitempty"`        // AgentJobConfig
// deliver(): payload gains "permission" (and, for workspace-write with a
// non-empty root, "session_root") ONLY when the resolved posture is
// non-empty and != "full". Unset => map byte-identical to today.
// ValidateJobConfig: rejects any value outside {"",full,workspace-write,
// read-only}: fmt.Errorf("invalid permission posture %q", cfg.Permission).

// internal/tools/unattended_ctx.go (NEW; mirrors workdir_ctx.go):
type UnattendedPosture struct {
    Source      string // "scheduler" | "" ("" = not unattended)
    JobID       string
    Permission  string // full|workspace-write|read-only ("" = full)
    SessionRoot string // jail root for workspace-write (may be "")
}
func UnattendedPostureFromContext(ctx context.Context) (UnattendedPosture, bool)
func ContextWithUnattendedPosture(ctx context.Context, p UnattendedPosture) context.Context
// bool=false (zero value) for any non-scheduler turn => every consumer
// keeps today's behavior exactly.

// internal/agent/handler.go ChatRequest additions:
Source     string `json:"source,omitempty"`
JobID      string `json:"job_id,omitempty"`
Permission string `json:"permission,omitempty"`
SessionRoot string `json:"session_root,omitempty"`

// internal/agent loop: SetUnattendedPosture(p tools.UnattendedPosture)
// (no-op identity setter; consumed by loop_tools.go injection) — and the
// handler populates it from ChatRequest when req.Source == "scheduler",
// applying cfg scheduler default when req.Permission == "".
```

### What This Leaf Consumes

- [C1 ScheduleTarget / C4 floor — jobs.go neighborhood] branch 01 — land
  `Permission` on TOP of branch 01's committed JobConfig/deliver shape;
  do not re-cut their fields.
- [suite registration] branch 01 leaf 03 — `e2e/suites/schedule-autoparity/`
  exists + manifest-registered; this leaf only adds a file.
- [C6 Unattended posture stamp] owner: THIS leaf (03/01) — you are the
  implementing owner; the block above is the frozen contract.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Pin tests for JobConfig.Permission enum validation + posture consts | Test: internal/scheduler/permission_test.go | `go test ./internal/scheduler/ -run 'TestValidateJobConfig_Permission' -p 2` | compile FAIL: `cfg.Permission undefined` | all subtests PASS | Given a JobConfig with Permission "bogus"; When ValidateJobConfig runs; Then error contains `invalid permission posture "bogus"`; valid values incl. "" return nil |
| T2 | Add Permission field + validation; stamp posture consts + payload key | Modify: internal/scheduler/jobs.go:52-63 (field), :1251+ (validation), internal/scheduler/constants.go | `go test ./internal/scheduler/ -run 'TestValidateJobConfig_Permission' -p 2` | n/a (makes T1 pass) | PASS | - |
| T3 | deliver() payload stamp tests: non-empty posture adds `permission` (+`session_root` for workspace-write); unset/`full` payload map byte-identical to today | Test+Modify: internal/scheduler/permission_test.go, internal/scheduler/jobs.go:395-410 | `go test ./internal/scheduler/ -run 'TestAgentJobDeliver' -p 2` | FAIL: payload map lacks the key (assertion on captured publish) | both pins PASS | Given an agent job with Permission "read-only"; When deliver publishes chat.request; Then payload["permission"]=="read-only"; Given Permission ""; Then payload keys/values identical to the pinned pre-change snapshot (D2) |
| T4 | ChatRequest fields + loop identity: Source/JobID/Permission/SessionRoot parsed at handler.go:952 unmarshal; `SetUnattendedPosture` on the loop populated when Source=="scheduler"; scheduler-default fallback from config | Modify: internal/agent/handler.go:312 (struct), loop identity file (grep SetWorkingDir twin near :4503), internal/config/schema_scheduler.go:14 (DefaultPermission + EffectiveDefaultPermission) | `go test ./internal/agent/ -run 'TestChatRequest_UnattendedStampParsed' -p 2` (new pin in a NEW file internal/agent/handler_unattended_stamp_test.go; ./internal/config/ -run 'TestSchedulerDefaultPermission' -p 2) | FAIL: unknown field / setter undefined | PASS | Given a chat.request payload with source+permission; When the handler builds the turn; Then the loop's posture getter returns {Source:"scheduler", Permission:"read-only"}; Given source absent; Then posture ok=false and no behavior change |
| T5 | tools.UnattendedPosture context carrier mirroring workdir_ctx.go, injected at loop_tools.go:199-205 | Create: internal/tools/unattended_ctx.go; Test: internal/tools/unattended_ctx_test.go; Modify: internal/agent/loop_tools.go | `go test ./internal/tools/ -run 'TestUnattendedPostureContext' -p 2` | FAIL: package symbols undefined | PASS | Given ContextWithUnattendedPosture(ctx,p); When UnattendedPostureFromContext reads it; Then (p,true); Given untouched ctx; Then (zero,false) |
| T6 | schedule_create `permission` param (enum, default "") + agent-case SessionRoot stamp; persist into cfg | Modify: internal/tools/builtin/tool_schedule_create.go:46+ (Parameters), agent case (mirror :230) | `go test ./internal/tools/builtin/ -run 'TestScheduleCreate_PermissionParam' -p 2` | FAIL: schema has no property / cfg.Permission empty | PASS | Given schedule_create args permission:"workspace-write"; When Execute runs; Then the persisted JobConfig has Permission=="workspace-write" and AgentConfig.SessionRoot==WorkingDirFromContext(ctx); Given invalid enum value; Then in-result refusal `invalid permission posture ...` |
| T7 | e2e: schedule a read-only job via CLI/bus, observe persisted cfg + delivered payload carries permission | Create: e2e/suites/schedule-autoparity/unattended_perm_test.go (`//go:build e2e`) | `make e2e-fast-area AREA=schedule-autoparity` (file-filtered run OK during dev: `go test -tags e2e ./e2e/suites/schedule-autoparity/ -run TestUnattendedPerm -p 2`) | FAIL before T2-T6: job cfg round-trips without permission | PASS | Given a read-only scheduled one-shot fired by the harness clock; When the chat.request is captured; Then it carries `"permission":"read-only"` and `"source":"scheduler"` |

**Worked expansion — T1/T3 (canonical RED→GREEN):**

T1: write failing pins FIRST:

```go
// internal/scheduler/permission_test.go
func TestValidateJobConfig_PermissionEnum(t *testing.T) {
    base := func(p string) JobConfig {
        c := validAgentJobFixture() // reuse existing fixture in this package's tests
        c.Permission = p
        return c
    }
    for _, ok := range []string{"", "full", "workspace-write", "read-only"} {
        if err := ValidateJobConfig(base(ok)); err != nil {
            t.Errorf("permission %q rejected: %v", ok, err)
        }
    }
    err := ValidateJobConfig(base("sudo-mode"))
    if err == nil || !strings.Contains(err.Error(), `invalid permission posture "sudo-mode"`) {
        t.Fatalf("bad posture accepted/misreported: %v", err)
    }
}
```

Verify failure: `go test ./internal/scheduler/ -run TestValidateJobConfig_Permission -p 2`
Expected: compile FAIL — `cfg.Permission undefined`.

T3: minimal implementation in deliver() after jobs.go:404:

```go
if p := j.config.ResolvedPermission(); p != "" && p != PermissionFull {
    payload[SchedulerKeyPermission] = p
    if p == PermissionWorkspaceWrite && j.config.AgentConfig != nil &&
        j.config.AgentConfig.SessionRoot != "" {
        payload["session_root"] = j.config.AgentConfig.SessionRoot
    }
}
```

(`ResolvedPermission` = the cfg value verbatim here; the scheduler-config
default resolution stays in the handler so deliver's unset path remains
byte-identical. The D2 pin asserts the payload map with Permission==""
equals the frozen legacy map — same keys, same values, same insertion
order-independent equality.)

Verify pass: same command, PASS. Then run the whole package:
`go test ./internal/scheduler/ -p 2` — existing pins (schedule_fence_pins,
delivery receipts) must stay green.

## Self-Verification Checklist

- [ ] All 7 tasks implemented; T1/T3/T4/T5/T6 pins written RED first, then green
- [ ] Exposed contract matches the block above EXACTLY (field names, JSON
      tags, const values, error strings, ctx function signatures)
- [ ] D2: payload with Permission unset is byte-identical (pinned test, not argued)
- [ ] Interactive turns: no path sets Source/Permission except a payload
      that carries `source` — and only the scheduler publishes that key
- [ ] All files at the exact paths listed; no new suite dir; manifest untouched
- [ ] gofmt clean; `go test ./internal/scheduler/ ./internal/agent/ ./internal/tools/... -p 2` green
- [ ] No scope creep: NO enforcement/refusal logic in this leaf (that is 02) —
      if you felt the urge, it belongs in executor_unattended_pins territory
- [ ] No debug artifacts, no TODOs, no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** the 7 verify commands; last 20 lines of the
   final green run of `go test ./internal/scheduler/ ./internal/agent/ ./internal/tools/ -p 2`
   and the file-filtered e2e run
3. **Deviations:** none / list with rationale (esp. anchor-line drift after
   branch 01/02 merges — report the re-anchored line numbers)

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate pins present and unmodified after green
- [ ] C6 block matches exactly; posture string values only ever
      ""|full|workspace-write|read-only on the wire
- [ ] unattended_ctx.go is a faithful mirror of workdir_ctx.go (unexported
      struct{} key, empty-stores-nothing); no new mutable shared state
- [ ] deliver() change is additive-inside-a-guard: `permission` key absent
      when posture unset/full (diff the payload literal to confirm)
- [ ] ValidateJobConfig rejection fires on Create (scheduler.go:399) — and
      check whether Update paths re-validate (if branch 02's UpdateJob
      bypasses ValidateJobConfig for Permission, note it for 02/03 gate)
- [ ] schedule_create refuses invalid enum IN-RESULT (Success:false), never
      panics, never writes a job
- [ ] Conventions followed (no os.Getwd, pkg/id.Generate untouched here, no
      I/O under mutex); no security holes opened (this leaf only stamps
      data; enforcement stays closed until leaf 02)
- [ ] No scope creep into executor policy; no debug artifacts

Output: APPROVED or specific gaps with file + line references.

## Notes

- Anchor corrections vs the authoring brief: deliver() payload block is
  jobs.go:401-407 (brief said ~396-406); PermissionChecker type at
  pkg/security/permissions.go:292-293 (brief :293 — confirmed);
  `JobFence` interface lives at **internal/scheduler/run_result.go:141**,
  NOT jobs.go:141 as the brief claimed (jobs.go:141 is shellWrapperScript);
  `ShellJobConfig.SessionRoot` at jobs.go:139 with the schedule_create
  stamp at tool_schedule_create.go:**230** (brief said ~223).
- The brief's "working_dir fence seam reused at fire time" is real: the
  fence stage set via `PermissionChecker.SetFence` (permissions.go:423) is
  consulted by CheckPathFence (:488) and the job_start arm
  (permissions.go:828 + the jobstart alias pins in
  permissions_jobstart_alias_test.go) — vocabulary `job_start`/`working_dir`
  + legacy `workdir` alias. Leaf 02 arms the stage; this leaf only moves
  the root string.
- `coalesce_missed` exists as a scheduler Option (scheduler.go:115-121,
  claims.go) but NOT as a SchedulerConfig JSON field — the brief's claim
  that it "already exists" in [scheduler] config is wrong; only
  `one_shot_window` is a config field (schema_scheduler.go:26).
  `default_permission` therefore joins as the section's second behavior
  knob — follow the A3-11 registration lesson (json5_loader.go duration/
  value rewrites) by keeping it a plain string (no parsing hazards).
