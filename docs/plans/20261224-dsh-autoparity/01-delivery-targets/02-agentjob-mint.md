# AgentJob Mint Dispatch (C2) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD: write the failing test first, run it,
> watch it fail for the documented RED reason, then implement minimally.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat/grep. After writing a file, do NOT read it back - write
> once and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Declare the C2 `SessionMinter` seam (`internal/scheduler/session_mint.go`), route `AgentJob.Execute`/`deliver` through mint/resume dispatch for `Target.Kind` in {session, new_once, new}, implement D9 new_once reservation-at-create, and wire the daemon-side minter next to `SetSchedulerProvider`.
- **Dependencies:** 01-target-kind (REVIEWED + committed — it added `ScheduleTarget`, `JobConfig.Target`, `LastRunSessionID` and its validation; same file `internal/scheduler/jobs.go`, group A precedes group B)
- **Estimated Context:** 70K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Concurrency Group:** B (runs only after group A commits; group C starts after this leaf commits)

## Goal

Make a schedule actually deliver INTO conversations. When an agent job's
`Target.Kind` is `session`, `new_once`, or `new`, the fire path resolves a
target session id — an existing one, a reserved one (created once and reused
from then on), or a freshly minted one per run — and pins the `chat.request`
publish to that session by setting `AgentConfig.TargetSessionID`-equivalent
behavior for the delivery. The mint itself goes through the C2
`SessionMinter` seam; the scheduler package must NOT import
`internal/session` or `internal/services` (the seam keeps layering clean —
the daemon supplies the implementation).

Failure posture (frozen): a creating target (`new`/`new_once` with no
reserved id) with a nil minter fails VISIBLY — the error is recorded in the
delivery receipt path and the job's `LastError`, and delivery never silently
degrades to the legacy broadcast. Rewake broadcast semantics
(`publishRewake`, empty session_id) are UNTOUCHED (pinned decision).

## Context

- Leaf 01 shipped `ScheduleTarget` + validation; this leaf gives the fields a
  runtime meaning inside `AgentJob`.
- The existing pinned-delivery lane already does everything this needs once a
  session id is known: `AgentJob.Execute` records pending/in_flight/delivered
  receipts keyed on `TargetSessionID`, and `deliver` sets
  `payload["session_id"]` when the id is non-empty. Mint dispatch therefore
  reduces to: resolve id -> set id for this run -> run the existing receipt
  + publish path.
- `new_once` D9: reservation happens at Create time when a minter is
  available (GUI can link the "Pending creation" conversation before first
  fire), else lazily at first fire. The reserved id persists in
  `JobConfig.Target.SessionID` via the scheduler store.
- `new`: mint BEFORE publish each fire; record the minted id on the receipt
  (existing `ScheduleDeliveryReceipt.TargetSessionID` field, receipts.go:42)
  and persist it to `JobConfig.LastRunSessionID` so the GUI shows the latest
  run's conversation.
- The real session minter on the daemon side is
  `services.SessionService.CreateSession` (origin-stamping built in,
  session_service.go:67) — but the scheduler seam is a plain
  `MintSession` func; leaf 03's e2e suite exercises the daemon-wired
  adapter. This leaf declares the seam, implements the dispatch + a daemon
  adapter + wiring, and pins everything with in-package tests using a fake
  minter.

## Verified Anchors

All grep-confirmed on `plan/dsh-autoparity` @ this worktree 2026-12-24 (line
numbers re-verified against leaf 01's PRE-edit file — insertions there shift
`AgentJobConfig` and `JobConfig` closes downward by ~15 lines; anchors listed
as pre-01 numbers with drift note):

- `internal/scheduler/jobs.go:294-305` - `type AgentJob struct` - `deliveryScheduler *Scheduler` field at :305; add `minter SessionMinter` here (back-reference pattern mirrors :1023 in scheduler.go).
- `internal/scheduler/jobs.go:308-328` - `func NewAgentJob(cfg JobConfig, msgBus *bus.MessageBus) (*AgentJob, error)` - reads `cfg.AgentConfig.{Prompt,Context,Model}`; no target handling today.
- `internal/scheduler/jobs.go:330-388` - `func (j *AgentJob) Execute(ctx context.Context) error` - :333 early-returns to `j.deliver(ctx, id.Generate("turn-"))` when `TargetSessionID == ""`; receipt block builds `ScheduleDeliveryReceipt` with `TargetSessionID: j.config.AgentConfig.TargetSessionID` at :356 and :381; `j.deliveryScheduler.recordDelivery` at :359/:365/:413 (`recordDelivery` = receipts.go:167).
- `internal/scheduler/jobs.go:395-441` - `func (j *AgentJob) deliver(ctx context.Context, turnID string) error` - payload keys `message`/`prompt`/`source:"scheduler"`/`job_id`/`job_name`/`turn_id` (:402-408); `payload["session_id"] = target` at :421-423; publishes `chat.request` at :434.
- `internal/scheduler/jobs.go:110` - `TargetSessionID string \`json:"target_session_id,omitempty"\`` in `AgentJobConfig` (pre-01 line; the field itself is NOT changed by leaf 01 — leaf 01 adds fields to `JobConfig`, after this line; `AgentJobConfig` shifts ~+14).
- `internal/scheduler/scheduler.go:43-56` - `type Scheduler struct` - `runningJobs` map :55; add `sessionMinter SessionMinter` field (near `notifEmitter` :60 area).
- `internal/scheduler/scheduler.go:99-103` - `WithJobDependencies` Option pattern (constructor-option precedent; `SetSessionMinter` is a plain setter per the C2 contract, nil-guarded).
- `internal/scheduler/scheduler.go:1023` - `aj.deliveryScheduler = s` in `createJob` - the back-reference site; wire `aj.minter = s.sessionMinter` beside it.
- `internal/scheduler/scheduler.go:397-411` - `func (s *Scheduler) ScheduleConfig(cfg JobConfig) (string, error)` - validates then `createJob` then `Schedule(job)`; D9 create-time reservation hooks here AFTER `s.Schedule(job)` succeeds (the job is registered + persisted by `Schedule`, scheduler.go:347-393, `s.store.Add(cfg)` at :387).
- `internal/scheduler/persistence.go:243` - `func (s *Store) Update(job JobConfig) error` - persisting the reserved id / LastRunSessionID (Store also reachable via `s.Store()` scheduler.go:1067).
- `internal/scheduler/receipts.go:36-51` - `ScheduleDeliveryReceipt` - `TargetSessionID` :42; minted ids ride this field unchanged; `recordDelivery` :167.
- `internal/scheduler/receipts.go:24-31` - `DeliveryPending`/`DeliveryInFlight`/`DeliveryDelivered` status consts.
- `internal/services/session_service.go:55-63` - `type CreateSessionRequest struct` (`Name`, `DetectionContext`, `OwnerID`, `Origin` fields)
- `internal/services/session_service.go:67` - `func (s *SessionService) CreateSession(ctx context.Context, req CreateSessionRequest) (*session.Session, error)` - the real mint seam behind the daemon adapter; stamps Origin when non-empty (:72-99 SetOrigin lane) and persists `DetectionContext.CWD` (:110-118).
- `internal/session/session.go:46` - `OriginDaemon = "daemon"` (valid, session.go:62 in `validOrigins` map :52).
- `internal/session/store.go:108` - `Store.Create(name string)`; `:200` `SetDetectionContext`; `:217` `SetOrigin` - the store surface SessionService wraps (do NOT import internal/session from internal/scheduler).
- `internal/daemon/components.go:178` - `SessionStore session.Store` field on `Components`; `internal/daemon/components.go:783` - `ProjectManager *project.ProjectManager`.
- `internal/daemon/components_boot_runtime2.go:542` - `sched, err := scheduler.NewScheduler(...)` inside `stageS22JobProcessor` (func starts :356); `:576` - `builtin.SetSchedulerProvider(c.Scheduler, c.SecretBroker)` - the C2 daemon wiring site.
- `internal/daemon/daemon.go:1298-1329` - `services.NewRegistry(services.Config{... SessionStore: nilSafeSessionStore(components) ...})` in `Run` — runs AFTER `NewComponents` (daemon.go:311), so `svcRegistry.Session` is not on `Components`; the daemon-side minter adapter must use `components.SessionStore` directly (components_boot_runtime2.go has `c`), constructing the mint via the same primitives SessionService uses, OR cache a `services.NewSessionService(c.SessionStore)` locally at the wiring site. (Both legal; the local-service option preserves project binding + origin stamping — prefer it. NOTE: `NewSessionService` requires no project manager for an unbound mint; `SetProjectManager` stays unwired so the session is UNBOUND unless `WorkspaceCwd` resolution is added — see Notes.)
- `internal/agent/AGENTS.md` (rewake section) + `docs/reference/generated/scheduler.md:11` - empty-session_id rewake broadcast is deliberate; `publishRewake` (internal/scheduler/rewake.go:69) is NOT touched by this leaf.
- Tests: `internal/scheduler/receipts_test.go` (in-package fake-bus + scheduler fixture pattern), `e2e/suites/scheduler/delivery_test.go:1` (`//go:build e2e`).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/session_mint.go  (new file)
package scheduler

import "context"

// MintOptions carries the C2 mint hints (values come from ScheduleTarget).
// Title is set by the scheduler to the job name; Origin to "daemon".
type MintOptions struct {
    Cwd    string
    Preset string
    Title  string
    Origin string
}

// SessionMinter creates a backing conversation/session and returns its id.
// Implemented daemon-side over the services.SessionStore surface; the
// scheduler package never imports internal/session.
type SessionMinter interface {
    MintSession(ctx context.Context, opts MintOptions) (sessionID string, err error)
}

// internal/scheduler/scheduler.go
func (s *Scheduler) SetSessionMinter(m SessionMinter) // nil-safe setter per repo guard rule

// internal/daemon: schedulerMinter adapter type implementing
// scheduler.SessionMinter over a services.SessionService built from
// Components.SessionStore; Origin hard-coded "daemon", Title = opts.Title.
```

Behavioral contract this leaf ships:
- `Execute` dispatch: `Target.Kind == "session"` -> use
  `Target.SessionID` (fall back to `AgentConfig.TargetSessionID` when
  SessionID empty — validation guaranteed one exists).
  `"new_once"` -> use `Target.SessionID` if reserved, else mint lazily and
  persist the id into `cfg.Target.SessionID` (store Update) before publish.
  `"new"` -> mint fresh BEFORE publish every fire; receipt
  `TargetSessionID` = minted id; persist minted id into
  `cfg.LastRunSessionID` after a successful delivery.
- `Kind == ""`/nil Target -> today's byte-identical path (D2), including the
  :333 empty-TargetSessionID early return.
- Nil minter + creating target -> `Execute` returns an error naming
  "no session minter"; the in_flight receipt (if the deliveryScheduler
  back-ref exists) is recorded with the minted-id field empty and the job's
  LastError picks the failure up via `Store.UpdateLastRun`
  (persistence.go:284) — same mechanics as any Execute error today; NEVER
  falls back to broadcast.

### What This Leaf Consumes

- [C1 ScheduleTarget] - struct + `JobConfig.Target`/`LastRunSessionID` (owner: 01/01-target-kind) - shapes frozen in master.md ### C1.
- [C2 SessionMinter - SELF, verbatim from master.md ### C2] - `MintOptions{Cwd, Preset, Title, Origin}`, `MintSession(ctx, opts) (sessionID string, err error)`, `SetSessionMinter`, nil-minter fail-visibly rule.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Failing dispatch tests with a fake minter | Test: Create `internal/scheduler/agentjob_mint_test.go` | `go test ./internal/scheduler/ -run 'TestAgentJobMint' -p 2` | Build failure: `undefined: SessionMinter` | All TestAgentJobMint* pass | Given AgentJob cfg Target{Kind:"new"} + fake minter; When Execute on a bus with a chat.request subscriber; Then published payload session_id == fake-minted id and receipt TargetSessionID == that id |
| T2 | Declare the seam | Create: `internal/scheduler/session_mint.go` | `go build ./internal/scheduler/` | (T1 red) file absent | compiles; types match C2 verbatim | Given the scheduler package; When built; Then it imports neither internal/session nor internal/services |
| T3 | Mint/resume dispatch in AgentJob.Execute + minter back-ref | Modify: `internal/scheduler/jobs.go` (AgentJob struct ~:294-305, Execute ~:330-388, createJob back-ref scheduler.go ~:1023); Modify: `internal/scheduler/scheduler.go` (struct field + `SetSessionMinter`) | `go test ./internal/scheduler/ -run 'TestAgentJobMint|TestSessionMinterNil' -p 2` | new/new_once still broadcast without id | new -> fresh mint per fire (two Executes, two distinct ids, LastRunSessionID updated); new_once -> second fire reuses first minted id (store row shows Target.SessionID); nil minter + new -> error, no chat.request published | Given Target{Kind:"new_once"}; When Execute twice; Then minter called exactly once, both deliveries pinned to the same session_id |
| T4 | D9 create-time reservation in ScheduleConfig | Modify: `internal/scheduler/scheduler.go:397-411` (post-Schedule block) | `go test ./internal/scheduler/ -run 'TestNewOnceReserveAtCreate' -p 2` | Target.SessionID empty after ScheduleConfig with minter | row persisted with Target.SessionID set before any fire; minter.Title == job name, minter.Origin == "daemon" | Given ScheduleConfig with Target{Kind:"new_once"} + minter; When it returns; Then s.Store().Get(id).Target.SessionID != "" and exactly one mint happened |
| T5 | Daemon-side minter adapter + wiring | Modify: `internal/daemon/components_boot_runtime2.go` (~:576, beside SetSchedulerProvider) | `go build ./internal/daemon/ && go vet ./internal/daemon/ ./internal/scheduler/` | n/a (wiring; behavior pinned in leaf 03 e2e) | boot wires minter whenever c.SessionStore != nil AND c.Scheduler != nil; typed-nil guarded | Given daemon boot with session store present; When scheduler exists; Then SetSessionMinter is called with a non-nil adapter (guard `if minter != nil` — repo typed-nil rule) |

**T1 worked expansion (failing test first):**

1. Write `internal/scheduler/agentjob_mint_test.go` (package `scheduler`;
   build the fixture the way `receipts_test.go` does — in-package
   `NewScheduler` over a temp dataDir + real `bus.MessageBus`; copy that
   harness shape). Fake:

```go
type fakeMinter struct {
    calls []MintOptions
    ids   []string
}

func (f *fakeMinter) MintSession(_ context.Context, opts MintOptions) (string, error) {
    id := fmt.Sprintf("session-minted-%d", len(f.calls))
    f.calls = append(f.calls, opts)
    f.ids = append(f.ids, id)
    return id, nil
}
```

   Pin matrix (one Test per behavior, subtests ok):
   - `TestAgentJobMint_NewPerRun`: Target{Kind:"new"}; two Execute calls;
     assert 2 mints, distinct session_id payloads on chat.request (subscribe
     on the bus, capture `msg.Payload["session_id"]`), receipts carry the
     minted ids, `store.Get(id).LastRunSessionID` == second minted id.
   - `TestAgentJobMint_NewOnceReuse`: Target{Kind:"new_once"}; two Execute
     calls; assert 1 mint, same session_id both fires, Target.SessionID
     persisted after first fire.
   - `TestAgentJobMint_SessionKindUsesPinnedID`: Target{Kind:"session",
     SessionID:"session-pinned"}; assert payload session_id == "session-pinned",
     zero mints.
   - `TestAgentJobMint_NilMinterFailsVisibly`: Target{Kind:"new"}, no
     SetSessionMinter; Execute returns error containing "no session minter";
     NO chat.request subscriber saw a message (legacy broadcast must not
     happen).
   - `TestAgentJobMint_LegacyNilTargetUnchanged`: no Target, no
     TargetSessionID; Execute publishes chat.request with NO session_id key
     (guard for D2).
2. Verify failure: `go test ./internal/scheduler/ -run 'TestAgentJobMint' -p 2`
   Expected RED: build error `undefined: SessionMinter`.
3. Implement T2-T4. Dispatch helper shape (keep `deliver` signature stable):

```go
// resolveTargetSession returns the session id this fire must pin to, or ""
// for the legacy broadcast path. It persists reservation/last-run ids via
// the deliveryScheduler store back-reference.
func (j *AgentJob) resolveTargetSession(ctx context.Context) (string, error) {
    tgt := j.config.Target
    if tgt == nil || tgt.Kind == "" {
        // legacy: honor AgentConfig.TargetSessionID exactly as today
        return j.config.AgentConfig.TargetSessionID, nil
    }
    switch tgt.Kind {
    case TargetKindSession:
        if tgt.SessionID != "" { return tgt.SessionID, nil }
        return j.config.AgentConfig.TargetSessionID, nil // validation ensured non-empty
    case TargetKindNewOnce:
        if tgt.SessionID != "" { return tgt.SessionID, nil }
        if j.minter == nil { return "", fmt.Errorf("scheduler job %s: new_once target has no reserved session and no session minter is wired", j.id) }
        sid, err := j.minter.MintSession(ctx, MintOptions{Cwd: tgt.WorkspaceCwd, Preset: tgt.AgentPreset, Title: j.name, Origin: "daemon"})
        if err != nil { return "", fmt.Errorf("scheduler job %s: mint new_once session: %w", j.id, err) }
        // persist reservation (D9 lazy branch) then use it
        cfg, ok := j.deliveryScheduler.store.Get(j.id)
        if ok && cfg.Target != nil { cfg.Target.SessionID = sid; _ = j.deliveryScheduler.store.Update(cfg) }
        j.config.Target.SessionID = sid
        return sid, nil
    case TargetKindNew:
        if j.minter == nil { return "", fmt.Errorf("scheduler job %s: new target requires a session minter", j.id) }
        sid, err := j.minter.MintSession(ctx, MintOptions{Cwd: tgt.WorkspaceCwd, Preset: tgt.AgentPreset, Title: j.name, Origin: "daemon"})
        if err != nil { return "", fmt.Errorf("scheduler job %s: mint new session: %w", j.id, err) }
        return sid, nil
    }
    return "", fmt.Errorf("scheduler job %s: unknown target kind %q", j.id, tgt.Kind)
}
```

   In `Execute`: call `resolveTargetSession` FIRST; on error return it
   (receipt path unchanged — an unresolvable target never reaches
   `recordDelivery`). On success treat the resolved id exactly as
   `TargetSessionID` is treated today (set a local `targetSessionID` used in
   receipt construction and passed to `deliver`; `deliver` takes it via the
   job's in-memory resolved value — minimal edit: add a param or set
   `j.config.AgentConfig.TargetSessionID` on the LOCAL config copy ONLY, never
   persisting a `new`-kind minted id into AgentConfig). For kind `new`, after
   successful delivery also store `cfg.LastRunSessionID = mintedID` via
   `store.Get`/`Update` (the existing `recordDelivery` -> `store.Update` lane
   already proves the pattern, receipts.go:167).
4. Verify: `go test ./internal/scheduler/ -run 'TestAgentJobMint|TestNewOnceReserveAtCreate' -p 2` then full
   `go test ./internal/scheduler/ -p 2` — `no_target_recovery_pin_test.go`,
   `recovery_pins_test.go`, `receipts_test.go` MUST stay green unchanged (the
   D2 guard).

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] C2 seam matches master contract verbatim (file `session_mint.go`, names `MintOptions`, `SessionMinter`, `MintSession`, `SetSessionMinter`)
- [ ] `internal/scheduler` imports unchanged (no internal/session / internal/services)
- [ ] Nil-minter + creating target fails visibly; no broadcast fallback (test-pinned)
- [ ] Rewake / `publishRewake` / `hook.async_rewake` untouched
- [ ] Kind==""/nil Target path byte-identical (legacy pin tests green)
- [ ] Daemon wiring nil-guarded (typed-nil rule from internal/daemon/AGENTS.md)
- [ ] Only owned files touched: `internal/scheduler/session_mint.go` (create), `internal/scheduler/agentjob_mint_test.go` (create), `internal/scheduler/jobs.go` + `internal/scheduler/scheduler.go` (modify Execute/dispatch/SetSessionMinter/createJob back-ref/ScheduleConfig reservation only), `internal/daemon/components_boot_runtime2.go` (modify wiring)
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** go test commands; last 20 lines
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Receipt semantics preserved: minted id rides `ScheduleDeliveryReceipt.TargetSessionID`; pending->in_flight->delivered transitions unmodified
- [ ] `new` minted ids NEVER persisted into AgentConfig.TargetSessionID (only `new_once` reserves into Target.SessionID); `LastRunSessionID` only for `new`
- [ ] D9 create-time reservation runs after `s.Schedule(job)` succeeded (job durable in store first), best-effort: a mint failure at create leaves the job scheduled for lazy fire-time mint, logged — matching the master's "deferred when no minter" rule
- [ ] Store I/O happens outside `s.mu` (mutexio rule, see scheduler.go:470 comment precedent)
- [ ] No behavior change for reminder/shell/interval jobs; existing package tests green unmodified
- [ ] Do NOT commit happened — tree left dirty

Output: APPROVED or specific gaps with file + line references.

## Notes

- `deliveryScheduler` can be nil (standalone AgentJob in some tests); mint
  persistence must skip silently (nil check) but the MINT itself must still
  succeed — reservation persistence is best-effort at fire time (D9's lazy
  branch), the authoritative reservation is create-time.
- If `resolveTargetSession` mints for `new_once` at fire time and the store
  Update fails, still deliver with the minted id and warn — losing the
  reservation means a second mint next fire (dsh accepts this; at-least-once
  on conversation creation, never a lost delivery).
- The daemon adapter (T5) constructs `services.NewSessionService(c.SessionStore)`
  once at the wiring site and closes over it; set
  `Origin: "daemon"` always, `Title` from MintOptions -> CreateSessionRequest.Name,
  `WorkspaceCwd` -> `DetectionContext{CWD: opts.Cwd}` when non-empty (the
  service persists detection context, session_service.go:110). AgentPreset
  has no SessionService surface today — thread it as-is into a session Name
  prefix only if trivial; otherwise record it unused for now and note it in
  the completion report (do NOT invent a new session column in this tree —
  D1 core parity).
- MintOptions.Preset intentionally has no wired consumer at this leaf; if
  review wants visible behavior, that belongs in branch 03 (unattended
  perms) or 05 — flag, don't expand scope.
