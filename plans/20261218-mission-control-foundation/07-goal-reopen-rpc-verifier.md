# Leaf 07: Goal Reopen RPC + Verifier Default - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> from gate-reopen exist — make F7 green. Do NOT weaken gate tests.
> Do NOT commit. Explore with search_files/terminal cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C4 client half — `goal.reopen` RPC (completed task under a goal
  -> Reopen + revision step carrying the reviewer reason) + the verifier
  EffectiveModel tier default.
- **Dependencies:** 04, 05, 06 (all REVIEWED — touches internal/rpc after
  them; consumes Task.Reopen and registration co-location)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** C

## Goal

Two small closes:

1. RPC `goal.reopen` with C3 control JSON shape: params
   `{"goal_id","task_id","reason"}` (reason required). Behavior: load task,
   call `Task.Reopen(reason)` (leaf 06), then create a revision step via
   the existing rejected-step path `CreateRevisionWithContext`
   (internal/task/step.go:348-378) seeded with the reopen reason as the
   reviewer feedback, DependsOn left empty (task-level reopen, not a step
   chain) — follow how ReviewManager rejection calls it (:981-1010 region)
   and mirror the minimal fields. If CreateRevisionWithContext requires a
   step id, target the LAST terminal step of the task and record that
   choice in the report.
2. `VerificationConfig.EffectiveModel(agentModel string)`
   (internal/agent/verification_config.go): resolution order becomes
   `v.Model` (explicit) -> supervisor/judge tier alias when configured ->
   agentModel. The supervisor tier source: AgentSpec.SupervisorModel
   (internal/agent/spec.go:104-140 region) passed by callers — add an
   optional second arg via a new func `EffectiveModelWithTier(agentModel,
   supervisorModel string) string` and have existing
   EffectiveModel delegate with "" so all current callers compile
   unchanged; update the verification spawn site (internal/agent/
   verification_hook.go:601-627 region) to call the tier-aware form.

## Context

- internal/task/step.go:348-378 — CreateRevisionWithContext (rejected ->
  revision step w/ DependsOn)
- internal/agent/review_manager.go:981-1010 — how rejection uses it
- internal/rpc/goal_control.go — leaf 04 registration site to extend
- internal/agent/verification_config.go — Enabled/Model fields; Default
  (:31-36 region)

## Verified Anchors

- internal/task/step.go:348-378 — CreateRevisionWithContext
- internal/agent/verification_config.go — EffectiveModel
- internal/agent/verification_hook.go:521-627 — verifier spawn + model pick

## Interface Contracts (From Parent)

### What This Leaf Exposes

- RPC `goal.reopen` (C3 control JSON, extra param task_id)
- `EffectiveModelWithTier(agentModel, supervisorModel string) string`

### What This Leaf Consumes

- [C4] Task.Reopen (owner 06)
- [C3] control JSON envelope (owner 04)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | goal.reopen handler | Modify: internal/rpc/goal_control.go (or new file co-located) | `go test ./internal/rpc -run TestGoalReopen -count=1` | undefined | gate F7 GREEN | Given completed task under goal; When reopen w/ reason; Then executing + revision step w/ reason |
| T2 | Illegal state (executing task) -> typed error, no step created | same | gate | — | gate GREEN | Given executing; Then error, step count unchanged |
| T3 | EffectiveModelWithTier order + delegation; verification spawn uses tier-aware form | Modify: internal/agent/verification_config.go, internal/agent/verification_hook.go | `go test ./internal/agent -run 'TestEffectiveModel' -count=1` | wrong order today | gate F7 GREEN | Given empty v.Model + supervisor "sup"; Then "sup"; no supervisor -> agentModel |

## Self-Verification Checklist

- [ ] Gate F6+F7 GREEN; existing agent verification tests green
      (verification_spawn_test.go, verification_escalation_test.go)
- [ ] No change to DefaultVerificationConfig semantics beyond model order
- [ ] rpc registration compiles alongside 04/05 files (no duplicate names)
- [ ] fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list — incl. which step the revision targeted]

## Review Checklist (For Review Agent)

- [ ] Reopen creates ONE revision step, reason preserved verbatim
- [ ] Supervisor fallback is strictly opt-in (unconfigured = old behavior)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
