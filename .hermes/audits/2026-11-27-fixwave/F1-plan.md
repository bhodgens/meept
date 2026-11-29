# F1 — internal/plan + dispatcher quickplan-contract fix wave (2026-11-27)

Branch `main` at start: `437197b6` (audit window HEAD `70c79cff`). All findings
re-verified at HEAD before fixing — no sibling had landed any of H1/M1/L4/L5.
Two siblings were live in the tree during the wave (an unresolved merge in
`internal/agent/review_manager.go` early on; later untracked WIP probes
`zz_f2_probe_test.go`, `zzf2probe/`, `skill_context_jail_coupling_test.go`,
`planner_interview_scangate_test.go` that transiently broke the agent test
build). None of their files were touched; final gates were run after the
sibling's compile break cleared.

## Commits

| Concern | Commit | Files (owned paths only) |
|---|---|---|
| H1 + M1 + L4 + pins | `cd49e62f2` fix(plan,agent): quickplan contract rollup + re-drive integrity | `internal/plan/manager.go`, `internal/plan/plan_ruling_b_177_test.go`, `internal/agent/dispatcher.go`, `internal/agent/plan_approve_resume.go`, `internal/agent/dispatcher_quickplan_plan_contract_test.go` |
| L5 docs regen | `e724af0af` docs(reference): regenerate gomarkdoc output | `docs/reference/generated/{agent,config,llm,memory,security,tools}.md` |

Both commits passed the full 20-check pre-commit hook suite (no `--no-verify`).

## Findings -> fixes

| Finding | Fix site | What changed | Pin |
|---|---|---|---|
| **H1** failed task completes plan | `internal/plan/manager.go` `OnTaskCompleted` parent-task tail | `if failed { return m.failPlan(ctx, planID) }` before the `completePlan` call (guarded by the existing `plan.State == StateExecuting` check). `failPlan` verified safe for the zero-phase shape: the `executing -> failed` CAS edge + `plan.failed` publish need no `PhaseFailed` phase; the phase-less reason default applies. Doc comment updated. | `TestRouteToPlan_QuickPlanFailedTaskFailsPlan` (dispatcher_quickplan_plan_contract_test.go): `OnTaskCompleted(task, "failed")` -> `StateFailed`, explicitly never `StateCompleted` |
| **M1** no re-drive for approved/executing quick_plan rows | (a) `internal/agent/plan_approve_resume.go` (b) `internal/plan/manager.go` `runSynthesisReclaimPass` (c) `internal/plan/manager.go` `stalledExecutingReason` | (a) `taskRegistry`/`Bus()` nil checks moved ABOVE `createTask`/`AdoptTask` — fail before any state change (tail checks kept as defensive last line). No forbidden file needed. (b) The `QuickPlanKind` reclaimer skip became a re-drive arm: `Kind==QuickPlanKind && TaskID=="" && !carriesAdoptFailure && resumer wired` -> invoke `planExecResumer` idempotently (it nils out on already-bound rows); adopt-failure-stamped C-5 rows and unwired-resumer rigs keep the skip. (c) A quick_plan row whose parent task sits in `pending` past the stall window is now stalled (the phase consult can't see zero-phase contracts). | `TestReclaimerReDrivesApprovedUnboundQuickPlanViaResumer` (plan_ruling_b_177_test.go): resumer-failure strand -> pass re-invokes resumer exactly once via the resumer (creator calls 0); stamped row skipped; unwired pass no-ops |
| **L4** draft-row mislabel | `internal/agent/dispatcher.go` `routeToPlanWithOverride` | Submit-failure branch now skips `AdoptTask`/retry/`MarkAdoptFailure` entirely, logs a distinct `"quick_plan contract never approved"` Warn (plan id + error), executes the task with the row left draft, and returns via the shared `quickPlanDispatchResult` helper. Stale "re-drivable by the approval/reclaim paths" comment corrected to the two real postures. | `TestRouteToPlan_QuickPlanSubmitFailureLeavesDraftNoAdoptStamp` (same file): a `submitFailPlanStore` wrapper fails the pending-approval CAS, then `routeToPlan` still returns a task, the row stays `StateDraft`, and `SynthesisError` is empty (no adopt-prefixed stamp) |
| **L5** docs drift (AutoSeal) | `make docs-generate` (mage docsGenerate) | `PlanAutoSealFromIntent`/`AutoSeal`: 8 hits -> **0** in `agent.md`. `make docs-check` green afterwards. | CI gate `generated-artifacts` (make docs-check) passes |

## Notes / deviations

- **M1 resumer-nil nuance:** the fix shape asked for the re-drive arm to invoke
  the resumer; a rig with NO resumer wired keeps the approved-unbound wait
  (counted skipped) — same as before, since there is nothing to re-drive with.
  Pinned as leg (3) of the M1 test.
- **L5 sweep scope:** the regen also refreshed `config.md`, `llm.md`,
  `memory.md`, `security.md`, `tools.md` (drift from sibling commits already on
  main: StreamAbortedError.NonRetryable, messaging-skew comment updates, etc.).
  Kept: the wired CI gate (`make docs-check`) checks the whole directory, so a
  partial commit would leave the gate red.
- **Shared-tree interference (no action taken, foreign files):**
  - An unresolved merge (`internal/agent/review_manager.go`, both-modified) existed
    at wave start and blocked `git commit -- <paths>` (refuses during a merge);
    a sibling resolved/committed it mid-wave and the commits then succeeded.
  - Untracked sibling probe files (`zz_f2_probe_test.go`, `zzf2probe/`,
    `zz_dbg_test.go` since removed, `planner_interview_scangate_test.go`,
    `skill_context_jail_coupling_test.go`) transiently broke the agent test
    build twice. The final full `go test -count=1 ./internal/agent/` run was
    executed after the sibling fixed their file: **ok, full suite green**.
  - A transient go build-cache corruption (missing cache entries, likely from a
    sibling's parallel `go` invocations) required one `go clean -cache`.

## Verification (real runs)

- `go test -count=1 ./internal/plan/` -> ok (2.3s), includes the new M1 pin and
  all pre-existing ruling-B/C-5/H1-adjacent pins.
- `go test -count=1 ./internal/agent/` -> ok (~122s, FULL suite, post-sibling-fix).
- `go build ./cmd/meept-daemon/` -> ok.
- `gofmt -l` on all five committed .go files -> clean.
- `make docs-check` -> "All generated docs are up-to-date."
- Pre-commit hooks: all 20 checks passed on both commits.
