# RX1 regression-wave fixes — 2026-11-27

Scope: RG-1 (HIGH), RG-4, RG-5, RG-12 from `.hermes/audits/2026-11-27-regression/01-plan-agent-fence.md` (R1, R3, R3-2/R3-3, R8/R9) and `.hermes/audits/2026-11-27-fixwave.md`.

Base anchor: findings re-verified live at HEAD `ead9ebd86` (the tree had moved past the audit's 37e50f597; all four findings still present at the new HEAD, none closed-by-sibling). All four fixed on `main`.

## Commits (concern-split, exact pathspecs, all pre-commit gates passed, no --no-verify)

| Commit | Finding | Content |
|---|---|---|
| 17aafc5dc | RG-1 HIGH | components.go goal-loop block chains `.WithEmployeeFenceFactory` behind the same `FenceEnabled` gate + identical `agent.NewSessionFenceStage` mint the five sibling sites use; new pin `internal/daemon/rg1_fence_wiring_test.go` (production-shaped adapter carries the factory; fence-off posture stays nil) |
| 9903c3bb1 | RG-4 MED | relay_error_1126.go: TierFloor / ErrAllModelsQuotaBlocked / ErrEmptyResponse cases converted HasPrefix→strings.Contains with the producer-prefix uniqueness argument documented (PM pool-exhaustion names "credentials", not the alias sentinel — no cross-sentinel embedding); new pin `TestRelayCauseRestoresWrappedSiblingSentinels` covers all four sentinels through the real "agent execution failed:" / "step X has validation error:" / "reviewer error:" / "planning failed:" prefixes |
| fbafe6c0a | RG-5 MED | SteerEmployee: fail-closed isRetired ENTRY check under the invoke mutex + drain-window re-check immediately BEFORE the re-entered Decide (this lane dispatches Decide itself, so pre-dispatch is the only effective suppression point, unlike the trigger lane's post-Decide check); two pins in goal_loop_steer_test.go |
| f1badb88b | RG-12 LOW | failPlan reason branches on shape: "plan failed: bound task failed" for zero-phase quickplan rows, old text kept for phase-bearing plans (log + plan.failed event both fixed); NewStoreFromDB closes the handle on its own error returns via named-return defer (2-line fix per brief) |

## Pin non-vacuity (probe-verified, evidence recorded in commit messages)

- RG-1: with the chained setter gated off at the production construction,
  `TestAdapterFactoryWiredAtProductionConstruction` FAILS ("carries NO fence
  factory"); restored → passes. (Probe edit done via patch tool in-place, not a
  detached worktree — tree was otherwise quiet at that moment; probe artifact
  fully reverted, `git diff` confirmed before staging.)
- RG-5: with the drain-window re-check removed, `TestSteerEmployee_RacedRetire_
  DrainWindow_RecheckBeforeDecide` FAILS (resume Decide ran 1 reflector call
  against the retired employee); restored → passes.

## Gates (all re-run with -count=1 at final HEAD f1badb88b)

- `go test -count=1 ./internal/daemon/ ./internal/agent/` → ok / ok (46s + 104s)
- `go test -count=1 ./internal/employee/ ./internal/plan/ ./internal/task/` → ok / ok / ok
- `go build ./...`, `go vet` on all five touched packages → clean
- `make agents-check` → OK

## Disclosed limitation (RG-5, recorded in the commit message as instructed)

Retire→re-hire race NOT fixed by a second locking scheme: `clearRetired` in
Hire can flip the marker while an in-flight round is mid-Decide; side effects
Decide already published are NOT rolled back (same disclosed posture as the
trigger lane). A generation counter was evaluated and rejected — the marker is
keyed by employee id, not bot instance, so a counter needs a new identity seam
(cheap-guard exception in the brief did not hold). The invoke mutex already
bounds the common case.

## Environment / shared-tree notes

- LSP diagnostics initially flagged `cfg`/`logger` undefined at the inserted
  closure: `Components.Start` has no `cfg`/`logger` locals (those belong to
  `NewComponents`); the closure uses `c.Config`/`c.Logger` behind a nil-config
  guard per the repo's typed-nil/nil-guard rule.
- A sibling session held uncommitted WIP in internal/daemon (sms_reply_glue*,
  contact_wiring.go — RG-2 consent-dedupe lane) and internal/rpc + telnyx for
  the full run. My commits carry explicit pathspecs only; none of the sibling
  WIP was staged or absorbed. One transient build failure of the sibling's
  half-written test file (unused imports) resolved itself ~45s later without
  any action from this session.
- One user-gated probe (python heredoc) was denied; re-ran via the patch tool
  per the fix-wave rule, no re-routing beyond that.

## Not done (out of RX1 scope, unchanged at HEAD)

- R2 (conversationID-as-sessionID in employeeTurnClone) — MED, adjacent to
  RG-1 but not in this scope's fix list.
- RG-2/3 HIGHs and RG-6..15 — sibling scopes; the daemon WIP above appears to
  be the RG-2 lane in flight.
- e2e suites and Flutter/Dart not run (consistent with prior waves).
