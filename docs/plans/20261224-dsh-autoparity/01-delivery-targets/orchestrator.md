# Delivery Targets - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaf documents (01-target-kind, 02-agentjob-mint, 03-fences-notify)
- **Scope:** Give scheduled agent jobs dsh-style delivery targets: existing
  session, one reused new session (new_once), fresh session per run (new),
  plus the 60s delivery floor and its run-now refusal path.

## Goal

Today a scheduled agent job publishes `chat.request` into the general
agent lane with no conversation identity (`internal/scheduler/jobs.go`
deliver :395-407; the `TargetSessionID` field :109 exists but no model or
HTTP surface sets it). This branch makes delivery TARGETS first-class:
the job carries a `ScheduleTarget` (C1), the scheduler mints sessions
through a `SessionMinter` seam (C2) wired daemon-side, and every accepted
delivery respects a persisted floor (C4). The X-post feature — "each task
run is its own chat entry" — lands here; the GUI consumes it in branch
04.

## Architecture

`JobConfig.Target` routes `AgentJob.Execute`: kind `""` = legacy broadcast
(byte-identical, D2); `session` = existing pinned lane (receipts already
support it, 20261102 tree); `new_once` = id reserved at Create when a
minter is bound, else lazily at first fire, then reused; `new` = mint
before each publish, minted id recorded on the receipt (receipt field
`TargetSessionID`, receipts.go:42) and back into
`JobConfig.LastRunSessionID`. Minting goes through the
`services.SessionService.CreateSession` seam (internal/services/
session_service.go:67; RPC `session.create` resolves through
Handler.handleCreate internal/session/session.go:2108 — the adapter, not
either handler, is what branch 01 builds). Floor refusal inserts in
RunNow after the lockless overlap check (scheduler.go:460-462; the
re-check at :509-513 stays as-is). Reminder notification surface =
NotificationEmitter seam (scheduler.go:24-37, emitter use :883-891) —
verified there is NO `notifications.send` topic; ReminderJob publishes
`reminder.<channel>` (jobs.go:943) and `scheduler.reminder` (:953).

## Interface Contracts

### C1: ScheduleTarget (Owner: this branch, leaf 01)

```go
// internal/scheduler/jobs.go
type ScheduleTarget struct {
    Kind         string `json:"kind,omitempty"`          // ""|session|new_once|new
    SessionID    string `json:"session_id,omitempty"`
    WorkspaceCwd string `json:"workspace_cwd,omitempty"`
    AgentPreset  string `json:"agent_preset,omitempty"`   // accepted, unconsumed (D1 ruling)
}
// JobConfig gains: Target *ScheduleTarget `json:"target,omitempty"`
//                  LastRunSessionID string `json:"last_run_session_id,omitempty"`
```

### C2: SessionMinter (Owner: this branch, leaf 02)

```go
// internal/scheduler/session_mint.go
type MintOptions struct { Cwd, Preset, Title, Origin string }
type SessionMinter interface {
    MintSession(ctx context.Context, opts MintOptions) (sessionID string, err error)
}
func (s *Scheduler) SetSessionMinter(m SessionMinter)
// Daemon wiring: components_boot_runtime2.go:576 neighborhood
// (stageS22JobProcessor, func starts :356). Components.SessionStore is
// components.go:178; the services registry (daemon.go:1298) is NOT
// reachable from Components — construct
// services.NewSessionService(c.SessionStore) locally in the adapter.
// nil minter + creating target => delivery fails visibly (receipt status
// stays pending + LastError), never silent broadcast fallback.
```

### C4: Delivery floor (Owner: this branch, leaf 03)

```go
// internal/scheduler: const DefaultDeliveryFloorSeconds = 60 (constants.go)
// JobConfig gains: FloorEndsAt *time.Time `json:"floor_ends_at,omitempty"`
// Stamp on SUCCESSFUL accepted delivery only (failed Execute leaves the
// floor untouched — retry unblocked; master ruling 2026-12-24).
// Config knob [scheduler] delivery_floor_seconds -> internal/config/
// schema_scheduler.go:14 (leaf 03 owns that edit; amended ownership).
```

Consumed from parent: none (this branch owns C1/C2/C4). Branches 02/03/04
consume them.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-target-kind.md | leaf | none | 60K | serial A (wave 1 first) |
| 02 | 02-agentjob-mint.md | leaf | 01 (C1 fields exist) | 85K | serial B |
| 03 | 03-fences-notify.md | leaf | 01, 02 (dispatch path) | 80K | serial C |

Serial because all three edit `internal/scheduler/jobs.go` /
`scheduler.go` neighborhoods (same-file rule). Parallel across branches:
01 runs alongside branch 05/01 (disjoint files).

## Dispatch Protocol

### Phase 0: Test Gate

Per-leaf embedded gates (no standalone 00T file — the T1 task of each
leaf authors its failing test first; rationale in Test Gate below).
Control agent (this orchestrator, main model, in-session) validates each
returned RED test against the matrix before implementation task approval.

### Phase 1: Dispatch (serial 01 -> 02 -> 03)

`delegate_task`, one leaf per call, context = full leaf text + C1/C2/C4
verbatim + conventions block + worktree absolute path
`/Users/caimlas/git/meept/.hermes/worktrees/dsh-autoparity`. Include the
no-commit, no-read_file-on-existing-source, write-once rules.

### Phase 2: Review and Commit Each Child

In-session review against the leaf's Review Checklist + master Review
Checklist (incl. D2 byte-identity pin). Run `go test ./internal/
scheduler/ -p 2`. Gate-test diff empty. Pass -> commit naming the leaf,
status REVIEWED. Gaps -> re-dispatch with findings, max 3 cycles.

### Phase 3: Integration Review

All three REVIEWED: `go build ./...`, full scheduler + http + agent
package tests, `make e2e-fast-area AREA=schedule-autoparity`, grep for
line-number corruption and TODO artifacts, then report COMPLETE to root.

## Review Checklist

- [ ] All tasks implemented; contracts C1/C2/C4 exactly as pinned
- [ ] All files at exact paths; no cross-branch file writes
- [ ] Gate tests GREEN; gate-test diff empty
- [ ] D2: empty Target produces byte-identical payload vs debd9065c (pinned)
- [ ] nil minter + new_once/new fails visibly (no silent fallback)
- [ ] Floor stamps on accepted-successful deliveries only (retry rule)
- [ ] No scope creep; no debug artifacts; no line-number corruption
- [ ] e2e suite dir created once + registered in e2e/manifest.json

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

- Go; no imports from internal/session into internal/scheduler (minter
  interface keeps the layer — precedent scheduler.go:23 NotificationEmitter).
- New JSON fields snake_case omitempty additive; old rows load unchanged.
- IDs via pkg/id.Generate; no time.Now().UnixNano() IDs.
- Errors wrapped %w; typed sentinels; no I/O under s.mu (mutexio rule —
  store I/O outside the lock, RunNow pattern).
- Tests: in-package RED pin per feature + hermetic e2e in
  e2e/suites/schedule-autoparity/ (//go:build e2e).
- gofmt / make lint clean before reporting.

## Requirement Traceability

See master table R1, R2, R4 (this branch owns their backend half).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-target-kind | PENDING | 0 | |
| 02-agentjob-mint | PENDING | 0 | |
| 03-fences-notify | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-target-kind | 25m | 110 | full | none |
| 02-agentjob-mint | 25m | 120 | full | none |
| 03-fences-notify | 25m | 110 | full | suite registration (e2e/manifest.json edit, cross-package grant noted in leaf 03) |

Dispatch policy: serial chain inside the branch; one `delegate_task`
call per leaf; children run under the no-progress stall watchdog.

## Integration Test Plan

1. `go test ./internal/scheduler/ -p 2` green.
2. `go test ./internal/daemon/ -run 'Scheduler|Tool.*Registry' -p 2` —
   wiring/parity tests unaffected or updated in-leaf.
3. `make e2e-fast-area AREA=schedule-autoparity` — target kinds + floor
   + mint failure visibility.
4. Manual RPC smoke (optional, owner rig): `scheduler.add_job` with
   target new_once -> first fire links a daemon-origin session.

## Test Gate

Test leaves: embedded per-leaf T1 (serial chain makes a standalone 00T
leaf a serialization liability here; same rationale recorded in branches
02-05).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | ScheduleTarget + validation | 01 T1 | target_kind_test | targets scenario | PENDING |
| F2 | Session minting new_once/new | 02 T1 | agentjob_mint_test | mint scenario | PENDING |
| F3 | Delivery floor + run-now refusal | 03 T1 | floor pins | floor scenario | PENDING |

Statuses: PENDING | DELTA | VALIDATED

## Open Questions

- Q1 (resolved 2026-12-24, owner ruling): `AgentPreset` stays
  accepted-but-unconsumed (no session-schema changes; D1 core parity).
  Preset application = future issue if ever needed.
- Q2 (resolved): floor config knob ownership moved to leaf 03 +
  internal/config/schema_scheduler.go (amended above).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Author-time anchor verification (2026-12-24) corrected the dispatch
  brief on: reminder topics (no notifications.send), runningJobs decl
  (:55), RunNow double-check (:460/:509), IntervalJob (:257), tool AgentConfig
  build lines, session.create seam, suite manifest location
  (e2e/manifest.json, `suites[]` from :1115, path_map :108-112; gate cmd
  Makefile:1820).
- The 20261102 convergence tree already shipped receipts — do not rebuild
  recordDelivery (:167) or history pruning; consume them.
- Rewake broadcast semantics untouched (master Notes).
