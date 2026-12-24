# Schedule Target Kind (C1) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD: write the failing test first, run it,
> watch it fail for the documented RED reason, then implement minimally.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat/grep. After writing a file, do NOT read it back - write
> once and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Declare the C1 `ScheduleTarget` struct and the three new `JobConfig` fields (`Target`, `LastRunSessionID`, `FloorEndsAt`) in `internal/scheduler/jobs.go`, plus target-kind validation inside `ValidateJobConfig`. Data + validation only — no dispatch behavior changes.
- **Dependencies:** none (first leaf of the branch; 02 and 03 serialize behind this one because they edit the same files)
- **Estimated Context:** 45K
- **Budget:** wall [25m] | tool calls [100] | thinking [full]
- **Concurrency Group:** A (serial: A -> B -> C; this leaf must be REVIEWED+committed before 02-agentjob-mint starts)

## Goal

Give meept's scheduler the delivery-target data model that dsh CORE automation
tasks have: a schedule can name where its output goes — an existing session
inbox, one session minted once and reused, or a fresh session per run — plus
the two bookkeeping fields the sibling leaves need (last-run session marker
for the GUI, delivery-floor deadline for C4). Empty/nil `Target` must remain
byte-identical legacy fire-and-forget behavior (decision D2: augment, never
replace).

This leaf ships ONLY the shapes and their validation. The mint dispatch
(leaf 02) and the floor enforcement (leaf 03) consume these fields; nothing
here changes any Execute/deliver/RunNow code path.

## Context

- Repo: meept (Go daemon). Scheduler package: `internal/scheduler`.
- `JobConfig` is the single persisted job row (JSON in `jobs.json` via the
  package `Store`); all additions are additive `omitempty` fields so old
  rows load unchanged (the established pattern — see `Timing`,
  `OneShotFailed`, `LastDelivery` neighbors already in the struct).
- `AgentJobConfig.TargetSessionID` already pins delivery to a session inbox;
  `ScheduleTarget` is the generalized successor, but `TargetSessionID` stays
  working unchanged (D2). `Target.SessionID` and `AgentConfig.TargetSessionID`
  are reconciled by leaf 02, not here.
- Validation lives in one function, `ValidateJobConfig`, called by
  `Scheduler.ScheduleConfig` and the RPC/HTTP/tool create paths — adding a
  case there covers every create surface at once.
- Test tier rule: repo rule says new feature tests go in the hermetic e2e
  tier (`docs/workflows/e2e-testing.md`), but the branch plan permits
  in-package pin tests for pure logic (precedent:
  `internal/scheduler/receipts_test.go`,
  `internal/scheduler/timing_json_contract_test.go` — copy the JSON
  round-trip style from the latter). The e2e suite gate lives in leaf 03.

## Verified Anchors

All grep/awk-confirmed against `plan/dsh-autoparity` @ this worktree on 2026-12-24:

- `internal/scheduler/jobs.go:52-94` - `type JobConfig struct` - fields end at :93 (`DeliveryHistory *DeliveryHistory`); insert the three new fields before the closing brace at :94.
- `internal/scheduler/jobs.go:97-110` - `type AgentJobConfig struct` - `TargetSessionID string \`json:"target_session_id,omitempty"\`` at :109; do not touch.
- `internal/scheduler/jobs.go:78-93` - existing additive-field precedent - `Timing *TimingSpec` (:78), `OneShotFailed` (:87), `OneShotFiredAt` (:88), `LastDelivery` (:92), `DeliveryHistory` (:93).
- `internal/scheduler/jobs.go:1251-1310` - `func ValidateJobConfig(cfg JobConfig) error` - type switch ends :1305-1309; append target validation before the final `return nil`.
- `internal/scheduler/jobs.go:41-46` - `JobType` consts (`JobTypeAgent JobType = "agent"` at :42).
- `internal/scheduler/receipts.go:24-31` - `DeliveryPending` (:26), `DeliveryInFlight` (:29), `DeliveryDelivered` (:31) - status strings for consumers.
- `internal/scheduler/receipts.go:36-51` - `type ScheduleDeliveryReceipt struct` - `TargetSessionID` field at :42; leaf 02 records minted ids there; do not change this file.
- `internal/scheduler/persistence.go:15` - `type Store struct`; `:35` `defaultFileName = "jobs.json"` - persistence shape is JSON round-trip of `JobConfig`; custom `MarshalJSON` at `internal/scheduler/jobs.go:1314` uses an `Alias` type so new fields ride automatically.
- `internal/scheduler/timing_json_contract_test.go` - in-package JSON contract test pattern to mirror for `target_kind_test.go`.
- `internal/agent/AGENTS.md` + `docs/reference/generated/scheduler.md:11` - rewake invariant: scheduler jobs carry NO conversation identity today; empty `session_id` rewake broadcast is deliberate. This leaf changes no publish path — the invariant is preserved by construction.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/jobs.go

// Target kind values (C1). Empty Kind == legacy fire-and-forget (D2).
const (
    TargetKindSession  = "session"   // deliver to an existing/reserved session inbox
    TargetKindNewOnce  = "new_once"  // mint one session, reuse it for every run
    TargetKindNew      = "new"       // mint a fresh session per run
)

type ScheduleTarget struct {
    Kind         string `json:"kind,omitempty"`          // ""|session|new_once|new
    SessionID    string `json:"session_id,omitempty"`    // reserved/pinned id
    WorkspaceCwd string `json:"workspace_cwd,omitempty"` // mint hint for new*
    AgentPreset  string `json:"agent_preset,omitempty"`  // mint hint for new*
}

// JobConfig gains (all three, before the closing brace at jobs.go:94):
//   Target           *ScheduleTarget `json:"target,omitempty"`
//   LastRunSessionID string          `json:"last_run_session_id,omitempty"`
//   FloorEndsAt      *time.Time      `json:"floor_ends_at,omitempty"`
```

Validation semantics added to `ValidateJobConfig` (exact):
- `Target == nil || Target.Kind == ""` -> valid, no other target constraints (legacy).
- `Target.Kind == "session"` -> `Target.SessionID != ""` OR
  (`cfg.AgentConfig != nil && cfg.AgentConfig.TargetSessionID != ""`);
  otherwise error `agent job with session target requires a session id`.
- `Target.Kind == "new_once" || Target.Kind == "new"` -> valid with or
  without `SessionID` (reservation happens later: at Create when a minter
  exists, else at first fire — decision D9; that logic is leaf 02's).
- Any other `Kind` -> error `unknown schedule target kind: %s`.
- Non-nil `Target` on a non-agent job type -> error
  `schedule target is only valid for agent jobs` (reminder/shell/optimization/
  security/learning keep today's behavior byte-identically).

### What This Leaf Consumes

- [C1 ScheduleTarget - SELF, verbatim from master.md ### C1] - the struct and
  JobConfig field lines quoted above are FROZEN; match them character-for-
  character including JSON tags.
- No other contract is consumed by this leaf. (`FloorEndsAt` is declared
  here because jobs.go is group-A serialized; the enforcement semantics are
  C4 / leaf 03.)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write failing pin tests for the target struct JSON contract + validation matrix | Test: Create `internal/scheduler/target_kind_test.go` | `go test ./internal/scheduler/ -run 'TestScheduleTarget' -p 2` | Compile failure: `undefined: ScheduleTarget`, `cfg.Target undefined` | All TestScheduleTarget* tests PASS | Given a JobConfig with nil Target; When marshalled and validated; Then JSON carries no "target" key and ValidateJobConfig returns nil exactly as today |
| T2 | Declare ScheduleTarget + kind consts + JobConfig fields in jobs.go | Modify: `internal/scheduler/jobs.go:52-94` (insert before `}` at :94) | `go test ./internal/scheduler/ -run 'TestScheduleTarget' -p 2` | (T1 red) fields/struct missing | T1 passes; `go build ./internal/scheduler/` clean | Given `{"target":{"kind":"new"}}` in jobs.json; When Store.Load parses the row; Then cfg.Target.Kind == "new" round-trips re-marshalled byte-identically |
| T3 | Add target validation to ValidateJobConfig | Modify: `internal/scheduler/jobs.go:1251-1310` (append before final `return nil`) | `go test ./internal/scheduler/ -run 'TestValidateJobConfig_Target\|TestValidateJobConfig_LegacyUnchanged' -p 2` | session-kind-without-id config wrongly accepted | Error returned for: bad kind; session kind without id; target on non-agent job; NO error for nil/empty target or valid kinds | Given a reminder JobConfig with Target set; When ValidateJobConfig runs; Then error `schedule target is only valid for agent jobs` |
| T4 | Prove legacy byte-identity | Test (same file): `TestScheduleTarget_LegacyBytesIdentical` | `go test ./internal/scheduler/ -run 'TestScheduleTarget_LegacyBytesIdentical' -p 2` | n/a (guard test written first, green immediately after T2) | Marshal of a Target-less JobConfig equals pre-change golden JSON (construct expected string inline; no golden files) | Given a job row persisted before this change; When loaded and re-saved by the same Store; Then bytes are stable and no `"target"` key appears |

**T1 worked expansion (failing test first):**

1. Write failing test — `internal/scheduler/target_kind_test.go`, package
   `scheduler` (in-package, mirror the header style of
   `timing_json_contract_test.go`):

```go
func TestScheduleTarget_JSONRoundTrip(t *testing.T) {
    raw := `{"id":"j1","name":"n","type":"agent","schedule":"* * * * *",` +
        `"enabled":true,"created_at":"2026-12-24T00:00:00Z","run_count":0,` +
        `"target":{"kind":"new_once","session_id":"session-x","workspace_cwd":"/tmp/w","agent_preset":"scout"}}`
    var cfg JobConfig
    if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
        t.Fatalf("unmarshal: %v", err)
    }
    if cfg.Target == nil || cfg.Target.Kind != TargetKindNewOnce ||
        cfg.Target.SessionID != "session-x" || cfg.Target.WorkspaceCwd != "/tmp/w" ||
        cfg.Target.AgentPreset != "scout" {
        t.Fatalf("target not parsed: %+v", cfg.Target)
    }
    // legacy row without target stays nil
    var legacy JobConfig
    if err := json.Unmarshal([]byte(`{"id":"j2","name":"n","type":"shell","schedule":"* * * * *","enabled":true,"created_at":"2026-12-24T00:00:00Z","run_count":0}`), &legacy); err != nil {
        t.Fatalf("legacy unmarshal: %v", err)
    }
    if legacy.Target != nil {
        t.Fatalf("legacy target must be nil, got %+v", legacy.Target)
    }
}

func TestValidateJobConfig_Target(t *testing.T) {
    base := func() JobConfig {
        return JobConfig{ID: "j", Name: "n", Type: JobTypeAgent, Schedule: "* * * * *",
            AgentConfig: &AgentJobConfig{Prompt: "p"}}
    }
    cases := []struct {
        name    string
        mutate  func(*JobConfig)
        wantErr bool
    }{
        {"nil target legacy", func(*JobConfig) {}, false},
        {"empty kind legacy", func(c *JobConfig) { c.Target = &ScheduleTarget{} }, false},
        {"session with target id", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindSession, SessionID: "session-a"} }, false},
        {"session via legacy TargetSessionID", func(c *JobConfig) { c.AgentConfig.TargetSessionID = "session-b"; c.Target = &ScheduleTarget{Kind: TargetKindSession} }, false},
        {"session without id", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindSession} }, true},
        {"new_once unpinned reserved ok", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindNewOnce} }, false},
        {"new ok", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: TargetKindNew} }, false},
        {"unknown kind", func(c *JobConfig) { c.Target = &ScheduleTarget{Kind: "always"} }, true},
        {"target on reminder", func(c *JobConfig) { c.Type = JobTypeReminder; c.ReminderConfig = &ReminderJobConfig{Message: "m"}; c.Target = &ScheduleTarget{Kind: TargetKindNew} }, true},
    }
    for _, tc := range cases {
        t.Run(tc.name, func(t *testing.T) {
            cfg := base()
            tc.mutate(&cfg)
            err := ValidateJobConfig(cfg)
            if tc.wantErr && err == nil {
                t.Fatalf("expected error, got nil")
            }
            if !tc.wantErr && err != nil {
                t.Fatalf("unexpected error: %v", err)
            }
        })
    }
}
```

2. Verify failure: `go test ./internal/scheduler/ -run 'TestScheduleTarget' -p 2`
   Expected: FAIL — build error `undefined: ScheduleTarget` /
   `cfg.Target undefined`.
3. Implement T2 exactly per the Exposed contract, then T3.
4. Verify pass: `go test ./internal/scheduler/ -run 'TestScheduleTarget|TestValidateJobConfig' -p 2` then
   the whole-package pin sweep: `go test ./internal/scheduler/ -p 2`.
   Expected: all PASS (existing receipts/timing/persistence tests must not
   move — they are the legacy-behavior guard).

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] `ScheduleTarget`, kind consts, and the three JobConfig fields match C1 verbatim (field names + JSON tags)
- [ ] Only these files touched: `internal/scheduler/jobs.go` (modify), `internal/scheduler/target_kind_test.go` (create)
- [ ] No Execute/deliver/RunNow/reminder behavior changed anywhere
- [ ] Whole-package `go test ./internal/scheduler/ -p 2` green
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep — no mint logic, no floor enforcement, no tool/UI edits

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** the two go test commands; last 20 lines
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] C1 struct/fields byte-match the master contract (tags: `kind`, `session_id`, `workspace_cwd`, `agent_preset`, `target`, `last_run_session_id`, `floor_ends_at`)
- [ ] Validation matrix implemented exactly (all 9 T1 cases green, including the two D2 legacy cases)
- [ ] Reminder/shell/optimization/security/learning paths untouched; their existing tests pass unmodified
- [ ] No debug artifacts, no TODOs; `FloorEndsAt` added but never read in this leaf
- [ ] Do NOT commit happened — working tree left dirty for the orchestrator

Output: APPROVED or specific gaps with file + line references.

## Notes

- `FloorEndsAt *time.Time` is declared here ONLY because jobs.go is
  serialized in group A; leaf 03 (group C) owns its semantics. Do not add
  any read/write of it in this leaf.
- `JobConfig.MarshalJSON` (jobs.go:1314) uses an embedded `Alias` struct, so
  the new fields serialize automatically — but `time.Time` uses the alias
  default RFC3339Nano encoding for `FloorEndsAt`; that is acceptable (it is
  scheduler-internal persistence, matching `OneShotFiredAt` which is also a
  plain `*time.Time`).
- The `TargetKind*` consts are untyped strings (not a named type) to keep
  JSON interop trivial with the tool layer's raw string args (leaf 02/04
  compare `cfg.Target.Kind == TargetKindNew`).
- Do NOT wire anything into `docs/reference/generated/scheduler.md`
  (gomarkdoc output — regenerated, never hand-edited).
