# Bughunt 2026-12-04 — Scope A: internal/agent + internal/employee

Wave: `6cf106c7b..HEAD`. Read at HEAD **14f7551601d0442584c3eaaaed0506e888499304** (two docs-only commits, 14f755160/b67ab87eb, landed after fb83d990b; every cited file's last code-touching commit predates fb83d990b, verified per finding with `git log -- <file>`). Sibling-dirty hunks excluded per instructions: `config/meept.json5`, `internal/config/schema.go` (the uncommitted `ProactiveCompression` default flip — not audited), `docs/generated/*`.

Findings ordered by severity. All quoted evidence re-verified at 14f755160.

---

## HIGH

### H1 — Supervisor `one_hop` arms a fallback pin that no retry ever consumes; the "retry" is structurally unreachable
**Severity:** HIGH (user-visible defect: the advertised retry action never retries; escalation telemetry fires for a fallback that never serves)
**Files:** `internal/agent/supervisor_actions.go:105-147`, `internal/agent/loop.go:4336-4342`, `internal/agent/loop.go:6080-6082`, `internal/agent/loop_refusal.go:162`, `internal/agent/supervisor_hook.go:341-343`

Evidence — the executor arms and returns the reply unchanged (`supervisor_actions.go:124-131`):
```go
handled, err := l.handleRefusal(synthesized)
if !handled || err != nil { ... return l.supervisorDisclose(reply, v.Category) }
...
l.logger.Info("supervisor one_hop delegated to refusal fallback", ...)
return reply
```
and the only retry consumer of the pin is the LLM-error branch mid-reasoning-cycle (`loop.go:8769-8770`):
```go
if refusalErr, ok := errors.AsType[*llm.RefusalError](err); ok {
    if retry, rerr := l.handleRefusal(refusalErr); retry {
        ... continue
```
`handleRefusal`'s `(true, nil)` contract means "re-enter the reasoning cycle now" — that loop exists only at the mid-cycle error site. From the completion hook (reply assembly, the LAST seam of `RunOnceWithParts`), `handled=true` just returns the unchanged reply; there is no re-dispatch. The pin then cannot survive to the next turn: every `RunOnceWithParts` entry (fresh *and* resumed, per the scopes-3 comment at `loop_refusal.go:338`) runs the teardown — `loop.go:6081` `if l.refusalFallbackServedModel != "" { l.ClearRefusalFallback() }` and `loop.go:4337` `l.clearRefusalFreshTurnState()` (which also clears the served marker and, on non-resumed turns, `resetRefusalHopBudgetOnFreshTurn` resets the hop counter).

**Mechanism:** when the judge returns a configured retry-shaped verdict, `runSupervisorHook` (end-of-turn) calls `supervisorOneHop` → `handleRefusal`, which pins the persistent override, consumes one unit of the *persistent* `refusalFallbackHops` budget (cap 2), bumps the stream epoch, sets the served-disclosure marker, and publishes `agent.model_escalated` (`to_model: <fallback>`) with the additive `supervisor_category` key. The turn's reply — the decline the judge flagged — ships byte-identically, nothing re-asks any model, and the next turn entry tears the pin down before its first LLM call. Net effect per firing: a lying escalation event (TUI renders a supervisor escalation element pointing at a model that never served), one permanently-consumed hop unit, epoch churn, and zero behavioral change. The e2e S3 pin (`e2e/suites/refusal-supervisor/suite_test.go:181`) asserts only `GetModelOverride()=="local/fb-model"` after the turn and that the reply is unchanged — it pins the dead shape rather than a served retry. Compare the doc's own claim (`docs/workflows/refusal-supervisor.md:172`): "the fallback serves the retry on the pinned override" — no code path makes that true.

### H2 — Per-employee `supervisor_model` / `supervisor_retry_budget` overrides have no producer: the documented AGENT.md frontmatter keys are silently inert
**Severity:** HIGH (dead seam: a documented per-employee config surface is unreachable end-to-end)
**Files:** `internal/agents/models.go:29-166` (AgentMetadata), `internal/agent/registry.go:1956-1976` (definitionToSpec), `internal/agent/registry.go:1731-1832` (mergeSpec), `docs/workflows/refusal-supervisor.md:53-55`

Evidence — the spec fields exist (`internal/agent/spec.go:146,151`):
```go
SupervisorModel string `json:"supervisor_model,omitempty" yaml:"supervisor_model,omitempty"`
SupervisorRetryBudget int `json:"supervisor_retry_budget,omitempty" yaml:"supervisor_retry_budget,omitempty"`
```
and the resolver consumes them (`supervisor_fleet.go:61` `if spec != nil && spec.SupervisorModel != ""`), but nothing ever populates them from an AGENT.md: `agents.AgentMetadata` carries `RefusalModel` (`internal/agents/models.go:75`) and **no** `SupervisorModel`/`SupervisorRetryBudget` field (grep over `internal/agents/` for `supervisor`: zero hits; `parseMetadata` in `internal/agents/parser.go` has no alt/camel variant for them either), and both spec constructors copy the refusal twin but skip the supervisor twins:
```go
// registry.go:1973 definitionToSpec
RefusalModel:    def.RefusalModel,
MemoryMaxScope:  def.MemoryMaxScope,
```
`mergeSpec` (`registry.go:1833-1841`) mirrors the same gap. A repo-wide grep finds `spec.SupervisorModel` writers only in `internal/agent` test code.

**Mechanism:** the branch-03 leaf documented "AGENT.md frontmatter keys `supervisor_model` / `supervisor_retry_budget`" as the per-employee tier of the judge-model and retry-budget precedence; the parser layer and the registry's definition→spec/merge paths were never extended. Every fleet agent (daemon template, specialists, clones) silently resolves through the global slot → classifier lane, and the per-agent budget override (`supervisor_hook.go:231` `spec.SupervisorRetryBudget > 0`) is always 0. Exactly the wire-vs-predicate split class: the consumer predicate exists, the producer wiring does not; no error, no Warn — a per-employee operator override that parses as an unknown YAML key and vanishes.

---

## MED

### M1 — Hook pre-bumps the stream epoch before knowing `handleRefusal` will accept; composed path bumps +2 and bumps even on the degrade-to-disclose path
**Severity:** MED (correctness risk in reachable path; contradicts the committed +1-total contract; visible preview glitch on the degrade path)
**Files:** `internal/agent/supervisor_hook.go:341-343`, `internal/agent/loop_refusal.go:162`, `internal/agent/supervisor_policy_gate_test.go:343-352`

Evidence — the hook bumps for any retry-shaped action *before* executing it:
```go
if action == SupActOneHop || action == SupActSanitize {
    l.bumpSupervisorRetryEpoch()
}
```
and the delegated `handleRefusal` bumps again on acceptance (`loop_refusal.go:161-162`, inside `applier != nil`):
```go
l.streamAttemptEpoch.Add(1)
```
The committed gate pins +1 total but only on the executor in isolation (`supervisor_policy_gate_test.go:351`: `assert.Equal(t, epochBefore+1, ...)` calls `applySupervisorAction` directly, bypassing the hook's pre-bump), so the composed hook path is unpinned and actually delivers +2 on acceptance. On the *decline* paths (applier nil, hop budget exhausted, fallback already serving) the hook's bump has already fired and the executor degrades to disclose — the live stream preview text of a turn whose final reply differs only by a suffix is dropped.

**Mechanism:** the pre-bump exists to make the preview "drop the superseded attempt," but for `one_hop` the in-turn reply never changes (the reply ships unchanged; see H1) and `handleRefusal` owns its own bump; for `sanitize_retry` the bump is defensible (the reply is replaced). The `one_hop` pre-bump is redundant on success and spurious on every degrade.

### M2 — `sanitize_retry` target `"same"` escapes the supervisor fail-open timeout budget
**Severity:** MED (correctness risk in reachable path — opt-in config)
**Files:** `internal/agent/supervisor_actions.go:309,315` vs `:239-241,352-354`

Evidence — the `"same"` re-dispatch dials with the raw turn ctx:
```go
resp, err := client.Chat(ctx, messages)            // :309
...
resp, err := chatter.Chat(ctx, messages)           // :315
```
while the sanitizer pass (`:239-241`) and the `"fallback"` target (`:352-354`) both wrap `context.WithTimeout(ctx, time.Duration(cfg.ResolvedTimeoutMs())*time.Millisecond)`.

**Mechanism:** every supervisor lane is contractually bounded by `timeout_ms` (default 1500ms, "the same fail-open ceiling as the judge lane" per `supervisorConfigTimeout`'s own comment at `:362-364`), but the `"same"`-target dials run un-bounded except by the llm client's 120s default HTTP timeout. A stalled serving endpoint blocks reply assembly for up to two minutes instead of 1.5s — the exact "never blocks" posture the judge lane documents is not enforced on this path.

### M3 — Judge/sanitizer dial drops `APIKey`/`ExtraHeaders`/`OAuthProvider`: a keyed (cloud) judge model 401s every turn and the feature silently dead-opens
**Severity:** MED (feature-dead for a supported configuration; fail-open masks it)
**Files:** `internal/agent/supervisor_judge.go:350-354`, `internal/agent/supervisor_actions.go:234-238,304-308,347-351`

Evidence:
```go
client := llm.NewClient(&llm.ModelConfig{
    BaseURL:    mc.BaseURL,
    ProviderID: mc.ProviderID,
    ModelID:    mc.ModelID,
})
```
`mc` is the resolver's full `*llm.ModelConfig` (`ResolveRef` at `:346`), carrying `APIKey`, `ExtraHeaders`, `OAuthProvider`, `Timeout`, `MaxTokens` — all dropped. The client's auth path (`internal/llm/client.go:2504-2508`) sends `Authorization: Bearer` only from `cfg.APIKey`/token resolver, so a judge `Model` that resolves to a keyed provider (nothing restricts `refusal_supervisor.model` to local runtimes) sends unauthenticated requests, 401s, and the lane fail-opens with `why=error` on every prefilter hit — the opt-in feature never once succeeds, with no doctor-surfaced error (the reachability doctor checks the slot, not the credential path).

**Mechanism:** hand-rolled `NewClient` reconstruction drops the resolved credential/header material instead of dialing through the resolved config (the way `supervisorSanitizeDispatch`'s `"same"` path at least reuses `mc` fields it copies — same omission there). Either copy `APIKey`/`ExtraHeaders`/`OAuthProvider`/`Timeout` from `mc`, or route through the resolved-client seam.

### M4 — A delegate budget with negative `stall_seconds` and no `tool_calls` disarms every watchdog lane: an unmonitored, watchdog-uncancellable child
**Severity:** MED (composed guard removal reachable from a model-supplied tool arg)
**Files:** `internal/tools/builtin/platform.go:544-547`, `internal/agent/delegate.go:553-568`, `internal/agent/watchdog.go:247-258,516,550`

Evidence — Spawn validation rejects negative `tool_calls`/`wall_minutes` but accepts negative `stall_seconds` (`delegate.go:554`: `if b.ToolCallBudget < 0 || b.WallMinutes < 0` — `StallSeconds` unchecked; clamps at `:558` handle only the upper bound), the tool parser passes any float through (`platform.go:545` `b.StallSeconds = int(v)`), and `SetWorkerBudget` then arms the exemption with both lanes off (`watchdog.go:248-258`):
```go
case stall < 0:
    stall = 0          // StallWindow = 0 => stall lanes off
...
state.DelegateArmed = true
if toolBudget > 0 { ... }   // ToolBudget/ToolHardCap stay 0
```
`DelegateArmed=true` skips the blind wall timeout (`watchdog.go:516` `if elapsed > timeout && !armed`) and the max-iteration abort (`:550` `&& !armed`).

**Mechanism:** with `budget:{stall_seconds:-1}` (and no `tool_calls`), a delegate child is exempt from the wall clock and iteration cap while both progress lanes and both budget lanes are disabled — no watchdog mechanism can ever cancel it; a wedged child hangs its parent's `Join` until parent-ctx cancellation, and the runaway-loop guard the budget exists to provide is shed by the very arg that arms it. The per-lane disable is documented, but the composition (arm-exemption + all-lanes-off) removes every net; the exemption should require at least one armed lane.

---

## LOW

### L1 — `PublishRefusalEvent` exported with zero production callers
**Severity:** LOW (dead seam, comment-justified)
**File:** `internal/agent/supervisor_judge.go:160-169`
```go
func (l *AgentLoop) PublishRefusalEvent(topic string, payload map[string]any) bool {
```
Grep: only the definition and `supervisor_wiring_clone_test.go` call it. It is documented as a pin-assertion surface, but under the repo's wire-or-delete rule an exported method whose only callers are tests is a dead seam — a pin-local helper (or reaching through the unexported seam in-package) would not widen the API.

### L2 — `runSupervisorJudge` derefs `l.supervisor` without a nil check
**Severity:** LOW (latent panic; currently unreachable because both callers guard)
**File:** `internal/agent/supervisor_judge.go:277-279`
```go
l.mu.RLock()
cfg := l.supervisor.cfg
injected := l.supervisor.judge
```
Every other accessor (`supervisorConfig`, `supervisorVerdict`, `SetSupervisorJudge`) nil-guards the slot; this one assumes an armed slot. A future direct caller (or a test loop built without the daemon's now-unconditional arming) panics under RLock.

### L3 — Watchdog `Alerts()`/`Reports()` channels have no production consumer: stall/budget alerts drop after 64 events
**Severity:** LOW (observability hygiene; the actionable path — `lastAborts` → stop_reason — works)
**File:** `internal/agent/watchdog.go:385-392,738-747`
`w.Alerts()` and `w.Reports()` have zero production callers (grep across `internal/`+`cmd/`); the new `AlertStall`/`AlertBudget` firings (`:599,623,654,671`) land in an unread 64-slot buffer and then drop with a Warn each. The commit's real observability claim (stop_reason via `SetAbortReasonReader`/`LastAbortReason`, `internal/daemon/dsh_wiring.go:316`) is served by `lastAborts`, so the channels are dead weight inherited from the base — new alert types riding them are invisible by construction.

### L4 — Non-streaming provider + delegate child: a legitimate >30min single call is killed as `llm_stalled`
**Severity:** LOW (documented-ish trade-off; edge beyond the tuned default)
**Files:** `internal/agent/loop.go:6276` (arms at iteration top), `internal/agent/loop.go:6712-6714` (re-arms only in the streaming delta wrapper)
The stall clock only re-arms on `streamOnDelta`; a provider/transport that never emits deltas (non-streaming clients) leaves `LLMCallStart` frozen at the iteration top, so a delegate leaf whose single non-streaming call exceeds `LLMStallSeconds` (default 1800s — tuned for "25+ minute" calls per the config comment, `internal/config/schema.go:2957-2960`) is cancelled as stalled while producing a valid answer.

### L5 — Boot-pass vs runtime-hire GoalLoop registration check is TOCTOU racy
**Severity:** LOW (unlikely timing; consequence is a loop-struct swap under an in-flight round)
**File:** `internal/daemon/goal_loop_hire.go:74-77`
```go
if c.EmployeeManager.GetGoalLoop(emp.ID) != nil {
    return false
}
```
The "never stomp a live boot-registered loop" idempotence check reads-then-registers without holding `goalLoopsMu` across the decision; a hire seam racing the boot pass for the same id can double-build and `RegisterGoalLoop` overwrites the live struct. Needs the same id under the registry mutex, or a register-if-absent primitive.

### L6 — `supervisorConsumeBudget` spends the D1 unit before skips that make no call
**Severity:** LOW (currently unreachable harm; comment inaccuracy)
**File:** `internal/agent/supervisor_hook.go:237-252,308`
Budget is consumed before `runSupervisorJudge`, which can return without dialing (`why=posture`, `why=resolve`). The comment "a failed call spends its budget too (it was a call)" is false for those WHYs. Harmless today only because the hook runs once per turn (budget 1 is spent either way); it becomes a real leak if the hook is ever invoked per-iteration or the budget is raised and a posture-barred judge burns units without dials.

---

## Verified-clean checks (classes exercised, no finding)

- **WIRE-CONSUMER:** all new emissions land on wired consumers. `agent.model_escalated` + additive `supervisor_category` → WS prefix case `internal/comm/http/server.go:1056` + TUI `internal/tui/app.go:2306`; `TurnStateEvent` on `TopicTurnState` → wsclass marker `server_wsclass.go:104` + subscription `server.go:772`; `agent.delegate.result` stop_reason → `delegate.resultFromRecord`/CLI `agents children` columns; watchdog abort reasons → `LastAbortReason` → `classifyStopReason` (dual-keyed worker/step, `watchdog.go:333-349`, read at `delegate.go:1002`). Prefilter index partitions (`AltIdx {14,15,16,20,23}`, `Prv {13,17,18}`) match the pattern table correctly.
- **Fail-open (class 6):** judge lane degrades to typed-WHY no-op on resolve/posture/timeout/transport/parse (`supervisor_judge.go:276-333`); hook fail-opens on every guard miss and judge error (`supervisor_hook.go:294-316`); result-check returns byte-identical on every path and touches no retry counters (gate-pinned, `supervisor_fleet_gate_test.go:139-238`). One caveat captured as M2/M3 (budget/timeout holes on side paths), none block a turn.
- **Executor idempotency (class 7):** `disclose` suffix-check idempotent (`supervisor_actions.go:78-84`); hook runs once per turn at a single reply-assembly seam (`loop.go:4916`); verdict/budget turn-scoped and swept fresh-turn (`loop.go:4346-4350`); `sanitize_retry` consumes budget before dialing, degrade paths consume nothing further. The stale-turn hazard is H1/M1 (one_hop), not double-fire.
- **nil-guard/typed-nil:** `SetConstitution`/`Constitution` typed-nil receivers (`goal_loop.go:819-840`); `deliverConstitutionToLiveLoop` nil-safe both args; `SetGoalLoopRegistrar` nil-clears; approve-path deadlock fix (direct cache write under held `m.mu`, `manager.go:3173-3177`) is correct; `registerGoalLoopBestEffort` never fails the hire.
- **Mutex symmetry:** supervisor slot setters/readers all under `l.mu`; budget consume is single-acquisition; `voiceDeltaAttempt` atomic; watchdog map ops uniformly locked. One inconsistency noted but benign: `supervisorSanitizeDispatch:329` reads `l.refusalResolver` without RLock (write-once construction seam, same pattern the manager documents).
- **#224/#198 fixed-width timestamps** (`enforcement.go`, `messaging.go`, `park_store_sqlite.go`): writers, cutoffs, and open-time backfills all use `migrate.IsoTime` consistently; readers keep RFC3339Nano. Clean.
- **Typed-error relay (d690459d6/618ec74c7):** `relayCause` shapes match the repo-minted renderings (`errors_quota.go:30-40`, `errors_refusal.go:51-61`, `ClientError` bare "empty content"); prose false-positive tests hold; card/ChatResponse/turn.terminal all route `relayErr`.

## Files read (production, at HEAD)

supervisor_judge.go, supervisor_hook.go, supervisor_policy.go, supervisor_verdict.go, supervisor_actions.go, supervisor_resultcheck.go, supervisor_fleet.go, watchdog.go, delegate.go, relay_error_1126.go, errors_user.go, loop_refusal.go (handleRefusal + lifecycle), loop.go (seams: fresh-turn sweep 4330-4360, reply assembly 4880-4990, watchdog registration 4697-4720, delta wrapper 6700-6730, resetTurnGuards 6070-6095, refusal error branch 8760-8790, ConfigSnapshot 11330-11395, executeToolCalls 10260-10285), registry.go (definitionToSpec/mergeSpec/createLoop/RunAgentWithModelRef), spec.go, coordination.go, turnstate.go, queue_persister.go (post-deletion), tactical.go (relay site), handler.go (relay sites), util.go, goal_loop_hire.go (full), components.go (wiring sites 2460, 2830-2875, 4420-4460, 6840-6850), dsh_wiring.go:316-322, delegate_rpc.go, config/config.go (RefusalSupervisorConfig + Resolved* + load validation), config/schema.go via `git show HEAD` (dirty hunks excluded), llm/models.go (ModelConfig), llm/client.go (NewClient/auth/ErrEmptyResponse), llm/resolver.go (ResolveModelTier), llm/errors_quota.go, llm/errors_refusal.go, agents/models.go, agents/parser.go (parseMetadata), employee/manager.go (Hire, registrar seam, RoundContext, retireEmployee, ApprovePlan amend path, deliverConstitutionToLiveLoop), employee/goal_loop.go (constitution lifecycle), employee/goal_round_driver.go, employee/enforcement.go, employee/messaging.go (diff), migrate/timepad.go, tools/builtin/platform.go (budget parse), comm/http/server.go + server_wsclass.go (classification), tui/app.go + agents_panel.go (supervisor element).

Test files skimmed for contract pins (not fully diffed): supervisor_gate_test.go, supervisor_policy_gate_test.go (T4 one_hop), supervisor_fleet_gate_test.go (T5), supervisor_wiring_clone_test.go, hire_goalloop_pin_test.go, amend_live_loop_pins_test.go, e2e/suites/refusal-supervisor/suite_test.go (S3/S8), watchdog_test.go headers.

## Commits fully diffed or file-complete read

26: cfaed55d3, 2f83b5a1c, 94104d398, 9c0280ff0, e91e805c0, ea1f38f37, 2d2bc9651, 51f9d9e7c, 28d2edfe8, 8892bde23, d690459d6, 618ec74c7, 7bdac9e7c, b57201308, 12015a2da, 9a780a59f, fb83d990b, d865307a2, 50b5c5542 (loop.go hunks; voice_employee/daemon side not read), 789e9ab0b, 2e9f3b9c6, 33ffba465 (stat + employee hunks), 02962dfcb (stat + employee hunks), 566102558, 6b616c237, de9bcf49f/21e8059c7/bd30b1acb (test-only gate commits, stat-level).

## NOT read

- 50b5c5542's full mid-stream voice-delta mechanism (loop.go delta commit/retract bodies beyond the re-arm site) and its daemon-side counterpart — largest unread surface in the window.
- voice_delta_midstream_test.go / voice_delta_rewrite_test.go bodies; park_nano_pad_pin_test.go; prompt_section_telemetry internals beyond the call site; turnjournal/writer.go beyond the A2-7 hunk; supervisor_prompt_probe_test.go.
- e2e/suites/refusal-supervisor S1/S2/S4-S7/S9 bodies (only S3/S8 snippets read).
- internal/daemon supervisor_wiring_test.go, cmd/meept/doctor.go supervisor-reachability check body.
- queue_persister_test.go (post-deletion pin skimmed via commit diff only).
- Known-fixed items (rumble STT, wav validation, ctx-cancel close-out, interview sink) — not re-audited per instructions; none of the window commits touched those paths.
