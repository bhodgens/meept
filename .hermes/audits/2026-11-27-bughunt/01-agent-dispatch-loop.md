# 01 — agent dispatch / loop / review / park-resume regression audit (window 944b0f48..70c79cff)

Read-only audit. HEAD read at `70c79cff` (2026-11-27 14:25). Tree untouched: the two
probe tests were compiled in via `go test -overlay` (files live in /tmp/audit01, nothing
added to the repo; `git status --short internal/agent` clean after each run).

Severity key: HIGH = user-visible wrong behaviour or a fix that is dead on its production
path; MED = incomplete fix / stranded state with a recovery gap; LOW = drift, hygiene,
observability.

## Findings

### A-1 - HIGH - A failed quick_plan task rolls its plan to `completed`
- **Where:** `internal/plan/manager.go:2276-2290` (`OnTaskCompleted`, parent-task tail)
- **Evidence:**
  ```go
  // :2178
  failed := status == "failed"
  ...
  // :2276 (parent-task path — reached when the task has NO phaseTaskMap entry)
  if !hasPlan { return nil }
  plan, err := m.store.GetPlan(ctx, planID)
  ...
  if plan.State != StateExecuting { return nil }
  return m.completePlan(ctx, planID)          // :2290 — `failed` never consulted
  ```
  `completePlan` (:2302-2350) only fails the plan when a phase row is `PhaseFailed`;
  an adopted quick_plan row has ZERO phases, so a failed completion transitions
  `executing -> completed` and publishes `plan.completed`.
- **Why it's a bug:** `OnTaskCompleted` is status-aware ONLY in the `isPhase` branch
  (bughunt B1). Before this window every plan's parent task came from `Synthesize`
  (phases exist, so a failed child flipped a phase and `completePlan` failed the plan).
  7d9ace7d (+ a9a37dcf, 97f48d0f) introduced the first production shape where the
  plan's bound task is a zero-phase adopted task: the parent-task tail is the ONLY path,
  and it ignores `"failed"`. The tactical scheduler publishes
  `task.completed{status:"failed"}` with the step error as result (tactical.go:2518-2529),
  `plan/handler.go:163` passes the status through, and the plan is marked done.
  The only pin for the adopted-task rollup
  (`dispatcher_quickplan_plan_contract_test.go:130`) calls `OnTaskCompleted(..., "completed")`.
- **Introduced by:** 7d9ace7d (`feat(agent): quick_plan dispatch through the plan contract`),
  extended by a9a37dcf and 97f48d0f (approve-resume lane binds tasks the same way).
- **Fix shape:** in the `hasPlan && !isPhase` tail: `if failed { return m.failPlan(ctx, planID) }`
  before the executing check (mirror `stalledExecutingReason`'s `StateFailed` arm), and pin
  `OnTaskCompleted(adoptedTask, "failed")` -> `StateFailed` + `plan.failed` in both
  `dispatcher_quickplan_plan_contract_test.go` and `plan_ruling_b_177_test.go`.

### A-2 - MED - Approved/executing quick_plan rows have no re-drive path; a resumer failure stalls the plan forever
- **Where:** `internal/plan/manager.go:381-384` (reclaimer skip), `:1258-1262` (stall sweep
  zero-step bail), `:1484-1504` (`resumeQuickPlanExecution`, fire-once goroutine);
  `internal/agent/plan_approve_resume.go:167-177` (publish failure AFTER createTask+AdoptTask)
- **Evidence:**
  ```go
  // manager.go:381 — reclaimer explicitly refuses quick-plan rows
  if p.Kind == QuickPlanKind { counts.skipped++; continue }
  // manager.go:1260 — stall sweep ignores zero-phase plans
  if totalSteps > 0 && allTerminal { ... }   // quick_plan rows have totalSteps == 0
  // plan_approve_resume.go:175 — resumer defers to a sweep that cannot act
  // "Return the error so the resumer log records the degraded shape; the
  //  stall sweep / re-drive paths own recovery."
  ```
- **Why it's a bug:** the resumer is invoked from exactly one site (`ApprovePlan`'s tagged
  branch, manager.go:691-692) on a detached goroutine with no retry. The dispatcher's own
  comment (dispatcher.go:2432-2434, "the plan row stays re-drivable by the approval/reclaim
  paths") is false for this shape: the reclaimer skips `QuickPlanKind`, the stall sweep
  bails on `totalSteps == 0`, and `ApprovePlan` requires `pending_approval`. Any transient
  failure (createTask error, `taskRegistry == nil`, `Bus() == nil`, `orchestrator.plan`
  delivered to 0 subscribers) strands the row: approved-unbound forever (resumer before
  AdoptTask) or executing-with-a-pending-task forever (resumer after AdoptTask — the
  publish-failure branch runs AFTER the row is already `executing`).
- **Introduced by:** 97f48d0f (`feat(plan,agent): approve routes parked quick_plan briefs to
  execution`); the same gap exists on 7d9ace7d's dispatch lane (chat handler's
  `publishPlanRequest` also warns on 0 subscribers and returns).
- **Fix shape:** (a) move the `taskRegistry`/`Bus()` nil checks in `planApproveResumer`
  ABOVE `createTask`/`AdoptTask` so a rig without a bus never binds the row; (b) give the
  reclaimer a quick-plan arm: `StateApproved && TaskID == "" && Kind == QuickPlanKind &&
  !carriesAdoptFailure` -> invoke `planExecResumer` (idempotent: it already returns nil on
  a bound row) instead of `continue`; (c) in `stalledExecutingReason`, treat a quick-plan
  row whose parent task has sat in `pending` past the window as stalled.

### A-3 - HIGH - Default (index-only) skill context points the model at `file_read <SKILL.md>` paths the per-session jail now refuses
- **Where:** `internal/agent/loop.go:5308-5319` (`buildSkillContextSection` index-only
  default) vs `internal/security/fence.go:279-291` (jail short-circuit) armed by
  `internal/agent/fence_stage.go:102-114` (`NewSessionFenceStage`) and
  `config/meept.json5:634` (`"fence_enabled": true`, default-on since e3a8a3e8)
- **Evidence (loop.go):**
  ```go
  if !l.config.SkillContextEagerBodies {
      sb.WriteString("The following skills are relevant to this request. Their bodies are NOT loaded; ")
      sb.WriteString("read one with file_read at the [load:] path before following it.\n\n")
  ```
  **Evidence (fence.go:279):**
  ```go
  if jailRoot != "" {
      ...
      if pathWithin(abs, jail) { return nil }
      return fmt.Errorf("fence: %w: %q is %s access outside the session root %q", ...)
  }
  ```
  **Probe (overlay test, `NewSessionFenceStage(t.TempDir(), [/usr /bin /sbin /etc], false, logger)`
  against every `skills.DefaultTiers()` path):**
  ```
  tier=".meept/skills"                 read-err=fence: outside the session worktree
  tier="/Users/caimlas/.meept/skills"  read-err=fence: outside the session worktree
  tier="/Users/caimlas/.config/meept/skills" read-err=...
  tier="/Users/caimlas/.hermes/skills" read-err=...
  in-jail read err=<nil>
  ```
- **Why it's a bug:** fd53adcb (13:25) removed eager skill bodies from the prompt by default
  and replaced them with a `file_read` pointer to the skill's absolute SKILL.md path.
  Before the window the body arrived via the skill LOADER (`loadSkillContext` ->
  `loader.Load`, no fence), so the fence never mattered. e3a8a3e8 (14:22, one hour later)
  turned `security.fence_enabled` on by default and engaged the #138 jail on every lane;
  the jail refuses EVERY out-of-worktree read regardless of `AllowRead` ("wins over the
  rig-wide allowlist in both directions"). All user/system/hermes skill tiers
  (`skills.DefaultTiers()`, discovery.go:31-53) live under `$HOME`, outside every
  session worktree, so the instruction the prompt gives is unexecutable on every
  jailed lane; the `.meept/skills` project tier is also relative to the daemon CWD.
  No test in `prompt_ambient_context_test.go` covers the fence interaction.
- **Introduced by:** composition of fd53adcb (`fix(agent): bound eager ambient dumps`) and
  e3a8a3e8 (`fix(agent,daemon): #137 engage the per-session worktree jail on every lane`).
- **Fix shape:** pick one: (a) keep bodies eager by default for skills that matched
  (revert the default flip, keep the flag as the opt-OUT), or (b) teach the central fence
  stage / `checkPermission` to admit reads of files that resolve under a discovered skill
  tier root (an explicit read-only skill-root allowlist that the jail honours, distinct
  from `AllowRead`), or (c) add a `skill_load` tool that reads through the loader (no fence).
  Pin: jailed loop + surfaced skill -> the model's `file_read(SKILL.md)` is allowed OR the
  body is in the prompt.

### A-4 - MED - M8 typed-error relay restore is dead for the production relay shape
- **Where:** `internal/agent/relay_error_1126.go:67-86` (`relayCause` prefix match) fed by
  `internal/agent/handler.go:2543-2552`
- **Evidence:**
  ```go
  // relay_error_1126.go:68
  case strings.HasPrefix(text, llm.ErrContextTooSmall.Error()):
  // daemon/components.go:11891 — the ONLY step-job producer wraps first
  return nil, fmt.Errorf("agent execution failed: %w", err)
  // tactical.go:2528 — task.completed.result = firstLine(failedSteps[0].Result)
  ```
  **Probe (overlay test):**
  ```
  prod text = "agent execution failed: llm: request does not fit the model context: provider=openai model=gpt-x est_input=90000 ..."
  relayCause(prod) typed? IsContextTooSmall=false sentence="agent execution failed: llm: request does not fit ..."
  validation-block typed? IsContextTooSmall=false sentence="step stp-1 has validation error: llm: ..."
  bare typed? IsContextTooSmall=true sentence="conversation too long for this model; start a new session or ask me to summarize"
  ```
- **Why it's a bug:** every production producer of a failed task's `result` prefixes the
  sentinel (`agent execution failed: `, `planning failed: `, `step X has validation error: `,
  `reviewer error: `), so `HasPrefix` never fires and the user still receives the raw
  machine text M8 set out to replace. The M8 pin (`bughunt_1126_relay_errortyping_test.go`)
  fabricates the bare `.Error()` as the relay text — a shape production never produces at
  this seam (class 10/51: the test pins a seam the caller does not use).
- **Introduced by:** d1549036 (`fix(agent): preserve typed errors across the task-relay boundary`).
- **Fix shape:** match on `strings.Contains` for the constant sentinel + the structured
  `provider=... model=... est_input=...` tail (the sentinels are unique constants), or
  strip known producer prefixes before `HasPrefix`; pin with the real wrapped shapes
  (`agent execution failed: <verdict>`, `step <id> has validation error: <verdict>`).

### A-5 - LOW - L6 producer emissions inflate the legacy `review.*` counter metrics
- **Where:** `internal/metrics/collector.go:447` (`RecordReviewResult` has no
  `is_final` / `review_source` filter); producers at `internal/agent/pair_manager.go:322,337,352`
  and `internal/agent/verification_hook.go:332,338,351`
- **Evidence:**
  ```go
  // collector.go:447 — runs for EVERY step.review_completed / task.review_completed
  c.RecordReviewResult(payload.Status, payload.Reviewer, payload.Confidence)
  // :397-404  approved -> review.pass_rate, rejected -> review.revision_rate ...
  ```
- **Why it's a bug:** 713b26e4 routes pair rounds (one per round, including non-final)
  and adversarial hook verdicts (one per PrepareNextTurn fire) onto the same bus lane
  with `is_final=false`; the L7 SQL rollups honour `is_final` (review_verdicts.go:298-355)
  but the counter lane does not read it, so `review.pass_rate`/`review.revision_rate`/
  `review.escalation_rate`/`review.revision_cycles` now count superseded rounds and
  re-verifications as reviews. The collector does not decode `review_source` at all.
- **Introduced by:** 713b26e4 (`feat(agent): L6 verdict emission from pair + verification-hook lanes`).
- **Fix shape:** decode `is_final`/`review_source` in `recordReviewMetrics` and either skip
  `RecordReviewResult` for `is_final == false` or tag the counters with `review_source`.

### A-6 - LOW - Restart-miss interview lookup runs a planning-task table scan on every ordinary chat turn
- **Where:** `internal/agent/planner_interview.go:327-329` (`waiter == nil -> deliverColdInterviewAnswer`),
  `:349-375`, `:31` (`coldInterviewClaims sync.Map`)
- **Evidence:**
  ```go
  if waiter == nil { sp.mu.Unlock(); return sp.deliverColdInterviewAnswer(sessionID, answer) }
  // :362
  tasks, err := sp.taskStore.List(&planning, coldInterviewScanLimit)   // + GetByID per row
  ```
- **Why it's a bug:** `DeliverInterviewAnswer` is called from `handleRequest` on EVERY
  chat turn BEFORE classification (handler.go:1073); the waiter miss is the common case
  (no interview pending), so each ordinary turn now pays a `SELECT ... WHERE state='planning'
  LIMIT 200` plus N `GetByID` + metadata decode synchronously on the dispatch path. The
  claims map is package-level and never pruned (bounded only by task count).
- **Introduced by:** e31ebb29 (`fix(agent): L8 — planner interview answer survives daemon restart`).
- **Fix shape:** gate the cold scan on a cheap precondition (planner wired + a
  process-local "restart happened / any interview ever armed" flag, or an in-memory set of
  interview task ids rebuilt once at boot from `List(planning)`), and delete the claim entry
  when the resume completes.

### A-7 - LOW - Approval adjudication side-send skips the analyzer's scope/affinity options
- **Where:** `internal/agent/intent_analyzer.go:386` (`adjudicateApproval` -> `ia.client.Chat(ctx, messages, ...)`)
  vs `:294` (primary -> `resolveCallScope(ctx, ia.scopeProvider, ...)`)
- **Evidence:**
  ```go
  // :294 primary
  opts := resolveCallScope(ctx, ia.scopeProvider, []llm.ChatOption{...})
  // :386 adjudication — no resolveCallScope, no awaitBootReadiness, no chatWithFailover
  resp, err := ia.client.Chat(ctx, messages, llm.WithMaxTokens(64), llm.WithTemperature(0.0), noThinkingOpt())
  ```
- **Why it's a bug:** the second classifier call carries no session scope, so per the
  affinity contract ("headers default on; empty scope sends NO header") the adjudication
  request is sent WITHOUT the session-affinity header the primary call carried. Bypassing
  `chatWithFailover` also means an adjudication failure is never recorded as an alias
  failure — correct for a best-effort lane, but it also never clears one. Low impact (64
  tokens, bounded 5s).
- **Introduced by:** 1ef546fa (`feat(agent): approval_requested adjudication replaces the veto regex`).
- **Fix shape:** build opts with `resolveCallScope(ctx, ia.scopeProvider, ...)` exactly like
  the primary call.

### A-8 - LOW - Dispatcher comment claims a reclaim path the submit-failure shape cannot reach
- **Where:** `internal/agent/dispatcher.go:2432-2434`, `:2463-2501`
- **Evidence:**
  ```go
  // A submit/approve/adopt failure never fails the dispatch: the task
  // (false branch) still executes and the plan row stays re-drivable by
  // the approval/reclaim paths.
  if err := d.planManager.SubmitAndApproveNoSynthesis(ctx, p.ID); err != nil { ...Warn only... }
  created := d.createTask(...)            // task runs
  adoptErr := d.planManager.AdoptTask(...)  // refused: plan is still draft
  d.planManager.MarkAdoptFailure(ctx, p.ID, adoptErr) // stamps a DRAFT row
  ```
- **Why it's a bug:** when `SubmitAndApproveNoSynthesis` fails the row stays `draft`;
  `AdoptTask` refuses (`needs an approved unbound plan`, manager.go:1597), the retry fails
  the same way, and `MarkAdoptFailure` writes an adopt-prefixed `SynthesisError` onto a
  draft row that no scanner revisits (reclaimer: approved only; stall sweep: executing
  only). The task executes with a permanently unlinked draft plan row — the documented
  "degraded" posture, but the comment's "re-drivable" claim is false for this branch and
  the adopt-failure stamp mislabels the cause (submit failed, not adopt).
- **Introduced by:** 41981f76 (`fix(agent,plan): C-5 adopt-failure retry+stamp`) on the lane
  7d9ace7d wrote.
- **Fix shape:** when the submit fails, skip `AdoptTask`/`MarkAdoptFailure` and log a
  distinct "contract never approved" warning (or retry the submit once before adopting);
  correct the comment.

### A-9 - INFO - AutoSeal deletion leaves stale generated docs and a dangling comment block
- **Where:** `docs/reference/generated/agent.md:104,3226-3231,14578-14587` (still documents
  `PlanAutoSealFromIntent` and `PlanRequest.AutoSeal`); `internal/agent/handler.go:2183-2198`
- **Evidence:** `grep -rn PlanAutoSealFromIntent docs/reference/generated/agent.md` -> 3 hits;
  handler.go's `if result.Intent.Type == string(IntentCompound) { ... // M6/D3 follow-up: the
  dead AutoSeal producer is deleted ... }` now contains only the live IsCompound/CompoundType
  assignments plus the orphaned comment.
- **Fix shape:** regenerate gomarkdoc (`make docs` / the CI doc job); drop the orphaned comment.

## Verified clean (evidence)
1. **3fc7fff4 deferred review emit** — `ReviewStep` (`review_manager.go:247-256`) publishes on
   every `(result != nil, err == nil)` return; all 10 terminal returns enumerated (error gate
   x3, evidence gate, no-review auto-approve, low-risk auto-approve, needs-human, heuristic
   reject x2, heuristic approve, reviewer tail) set `result` or return it literally with nil
   err; the two `(nil, err)` infrastructure returns intentionally stay silent; no double
   publish (tail publish removed, `TestReviewStepGatePublishesVerdict` asserts exactly one).
2. **a15a63a3 `*bool` success flag** — absent key keeps pass, explicit false fails; 5-case pin
   covers both directions.
3. **9f7a02fd value-only evidence classifier** — `fileEvidenceOutcome` reads `e.Value` only;
   pin table has 4 path-named successes + 2 real failure values.
4. **713b26e4 hook finality arithmetic** — emit's `h.fixCount+1 > maxLoops` (verification_hook.go:351)
   matches `handleFail`'s post-increment `fixCount > maxLoops` (:368-370); the emit precedes
   the mutation. `VerdictUnknown` never emits. `PrepareNextTurn` runs with `loop.mu` released
   (loop.go:5913-5934 snapshot under RLock then call), so `SetTaskIDSource`'s RLock cannot
   deadlock. Verifier children do not inherit `WithReviewVerdictEmitter` (no nested emission).
5. **Pair lane vs step lane double-emit** — pair-managed steps bypass `ReviewStep`
   (tactical.go:714-720, 1646-1683), so one step has exactly one review producer.
6. **7d9ace7d / 97f48d0f approve-resume does not double-create tasks** — `planApproveResumer`
   creates the task itself and publishes the same `orchestrator.plan` shape
   `publishPlanRequest` does (TaskID carried; `handlePlanRequest` never creates one);
   `AdoptTask` is idempotent on `plan.TaskID == taskID` and CAS-guarded.
7. **Reclaimer skips QuickPlanKind** (manager.go:381) — the M11 zero-phase-completion trap is
   not reachable from the reclaim pass for tagged rows.
8. **0f9658c7 A5-5** — both payload types stamp `turn_id` (`quotaTurnPayload.TurnID`,
   `throttledTurnPayload.TurnID`), the throttle re-park copies `rec.TurnPayload`, empty-id
   rows fall back to the conversation test (over-match, never a hang).
9. **836d9ed8 L14** — stamp happens in `reArm` before the rows enter `p.parked`; drain cap
   split is unconditional (parked_turn.go:651); constants agree (5 == 5).
10. **bf97438e** — `GetOrCreateWired` now routes through `closeStaleScopedLoop`; all four
    stale-close sites (handler 4312, dispatcher 4164/4213, manager 140) use the helper; no
    other inline `.Close()` on a possibly-active loop remains in `internal/agent`.
11. **d05327e7 M16** — re-anchor `k = len(s)-1` + outer `continue` is correct; both twins
    (`report.go`, `task/envelope_prose.go`) carry the identical hunk.
12. **b30e1ca8** — `turnCounter atomic.Int64`; `l.wg` is a `sync.WaitGroup` and `wg.Go` is
    the Go 1.25+ method (go.mod `go 1.27.0`, toolchain 1.27.3); `Stop()`/`Close()` wait on it.
13. **0ddd0042 L2** — `ResetConversation("")` keeps the whole-map posture; prune runs before
    the write so the bound is cap+1; `-race` churn pin present.
14. **5793e15f chain scoping** — `FindProjectRoot` accepts a `.git` file (linked worktrees);
    `LoadAgentsMDChain` degrades to root+ancestors when no marker; 8KB cap applied.
15. **a61b54ee A2-7** — `closedRuns` marked only after `CloseRun` succeeds, I/O outside
    `runStartedMu`; **A2-9** — `EventQueuePersisted` after `tx.Commit`, timer lazily created,
    `Stop()` locks; **A2-11** — per-dir builder, no I/O under `am.mu`, `err != nil`
    short-circuits before `artifacts.Available`.
16. **9d9eaa1b** — `composeLoopFence` evaluated on the template's group record and installed
    unconditionally when non-nil; the dead `else if` is gone.
17. **e3a8a3e8 executor normalization** — `checkPermission` joins relative `path`/`file_path`
    against `tools.WorkingDirFromContext` before the fence check (executor.go:2237-2241), so
    the judged root and the written root agree.

## Files read (line level at HEAD)
internal/agent: review_manager.go (236-965, 1013-1051, 1281+), review_evidence_gate.go,
review_verdicts_producers.go, verification_hook.go (255-360, 515-700), pair_manager.go (30-470),
pair_session.go (grep), tactical.go (700-730, 1630-1700, 2225-2300, 2518-2540, 2670-2720),
dispatcher.go (1425-1500, 2365-2600), plan_approve_resume.go, handler.go (1055-1085, 1697-1760,
2127-2230, 2490-2560, 4126-4370), intent_analyzer.go (240-310, 355-480), loop.go (5141-5330,
5895-5960, 8840-8935, 9960-10270 grep, 11764+), fence_stage.go, manager.go, parked_turn.go
(455-530, 625-700, 826-940), loop_park.go (39-90, 453-485, 655-700), quota_resume.go (80-115,
280-315), relay_error_1126.go, planner_interview.go (150-480), report.go (215-268),
artifact_integration.go (68-200), queue_persister.go (diff), plan_critique_loop.go (diff),
strategic.go (135-160, 2334-2353), hooks.go (160-185, 297-320), executor.go (2196-2300),
errors_user.go (40-80), loop_scope.go (82-89).
internal/plan: manager.go (331-410, 593-720, 1134-1265, 1285-1675, 2160-2350, 2485-2541),
handler.go (140-175), bughunt_b1_b5_test.go (30-110).
internal/metrics: collector.go (370-505), review_verdicts.go (150-250).
internal/security: fence.go (36-60, 254-330). internal/daemon: components.go (5215-5275,
11515-11915 grep). internal/skills: discovery.go (31-53, 200-245), index.go (29-41),
lazy_loader.go (73-87). internal/project: agents_loader.go (90-180). internal/task: store.go
(437-457). internal/llm: admission.go (39-64), errors_tier.go (15-50).
config/meept.json5 (626-640). docs/reference/generated/agent.md (grep).

## Commits fully diffed (non-test hunks read end to end; test hunks skimmed)
3fc7fff4 9f7a02fd a15a63a3 bf97438e d05327e7 1ef546fa 7d9ace7d a83f6185 bac3e89e a9a37dcf
0ddd0042 41981f76 (dispatcher side) 836d9ed8 e31ebb29 d78f34dc 713b26e4 97f48d0f 0f9658c7
9d9eaa1b b30e1ca8 5793e15f fd53adcb d1549036 a61b54ee e3a8a3e8.

## Not read / not verified
- a3d3f156 (`fix(tools,employee): goal authority rides the round context`) — employee/tools
  packages, outside the agent dispatch/loop scope; **not audited**.
- 8af54fe5 — predates the window (ancestor of 944b0f48); read only as context for bf97438e.
- Test-file bodies beyond what was needed to grade a pin (most `_test.go` hunks skimmed).
- `internal/plan` beyond the quick-plan adoption/approve/reclaim/stall surfaces above
  (Synthesize body, evolver sink manager, kanban edge table).
- No full `go test ./internal/agent` run (shared tree; only the two overlay probes +
  `go build ./internal/agent/` exit 0 were executed). Test names cited are from source reads,
  not from a green run.
- Whether the live daemon config (`~/.meept/meept.json5`) overrides `fence_enabled` —
  A-3 assumes the shipped default; an operator `false` would mask it.
- The e2e suites under `e2e/suites/` touched by the window were not executed.
