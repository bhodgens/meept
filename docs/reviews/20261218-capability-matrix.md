# meept Capability Matrix (review deliverable C)

## Provenance

| Field | Value |
|---|---|
| Source brief | `/Users/caimlas/Downloads/meept_agent_review_brief.md` ("Required review areas" 1-10, "Required deliverables" C) |
| Review date | 2026-12-18 |
| Authoring date | 2026-12-20 |
| Reviewed tree | baseline `6e27c9e50`; authoring tree `b229a7d488d6` (`main`) |
| Evidence class | Code read with `file:line`. Every evidence cell names a path and a symbol or line verified at the authoring tree |

## How to read this matrix

- **IMPLEMENTED** — a code path exists, is wired into production, and is
  covered by at least one test or e2e suite.
- **PARTIAL** — the mechanism exists but has a named hole: an unwired
  producer, an open defect issue, or coverage limited to the happy path.
- **GAP** — no production implementation; prompts or docs only.

`UNVERIFIED` appears instead of an anchor wherever a claim could not be
confirmed in code. No 0-5 scores are given here: this table is the evidence
ledger, and roll-up scoring belongs to the review's assessment section. Rows
follow the brief's 10 areas, with the specific mechanisms the brief asks
about broken out beneath each area.

The 2026-12-18 campaign trees
(`plans/20261218-review-hardening/`, `plans/20261218-mission-control-foundation/`,
`plans/20261218-overwatch-tab/`, `plans/20261219-theme-variants/`) all merged
to `main` (`plans/CAMPAIGN-20261218-final-report.md`). Verdicts below describe
`main` after those merges, not the pre-campaign baseline.

---

## 1. Mission lifecycle and orchestration

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Durable mission identity and state model | IMPLEMENTED | `employee.Goal` is the mission object: `internal/employee/goal.go:228`; states `:44-56` (active/paused/retired/blocked); transition fence `:110`; illegal transitions rejected in the store (`ErrGoalTransition` `:94`) | No `completed` goal state — retirement is the terminus (ruling #249). Deliberate, not a bug |
| Objective intake and normalization | PARTIAL | `Goal.Mandate` is free prose (`internal/employee/goal.go:238`); goal creation path `internal/employee/goal_spec.go`; trigger sources `GoalSource` (`internal/employee/goal.go:242`) | No normalization/validation of the objective beyond presence; no explicit constraints field |
| Planning and task decomposition | IMPLEMENTED | `GoalLoop.Plan` `internal/employee/goal_loop.go:997`; plan phase states `internal/plan/plan.go:37`; `CompileSealed` `internal/plan/compiler.go:23` | — |
| Dependency representation and scheduling | IMPLEMENTED | Step deps are data: `TaskStep.DependsOn` `internal/task/step.go:218`, `WithDependsOn` `:317`; ready promotion + revision rules in `internal/task/step.go:951` | — |
| Progress tracking | IMPLEMENTED | `goal.graph` join returns plans→tasks→steps→agents `internal/rpc/goal_graph.go:181`; `project.missions` `internal/rpc/project_missions.go:120`; Overwatch reads both | — |
| Replanning when assumptions fail | PARTIAL | Plan revision RPC `internal/rpc/plan.go:56`; rejected step becomes a revision step (`internal/task/step.go:205` contract comment) | No automatic replan trigger on failed acceptance beyond the revision chain |
| Checkpointing and resumption | PARTIAL | Turn journal `internal/agent/turnjournal/store_sqlite.go` + replay `internal/agent/turnjournal/rehydrate.go:40`; stale-task recovery `RecoverStaleTasks` `internal/task/store.go:850`, called at boot `internal/daemon/daemon.go:2848` | Known bugs: journal keying misses multi-round turns (#257), stale recovery force-fails before queue reclaim (#258), same-second claim reset (#259) |
| Cancellation and termination | IMPLEMENTED | `goal.cancel` `internal/rpc/goal_control.go:264`; task cancel `CancelTask` `internal/task/registry.go:519`; ctx cancellation in the loop `internal/agent/loop.go:6709` | — |
| Final acceptance and reporting | PARTIAL | Goal gate config `internal/gate/gate.go:38`, `RunGate` `:160`; completion events `internal/agent/tactical.go:2550` | Gate is optional per goal; no mandatory acceptance report artifact |
| Can a subtask-bearing mission be declared complete? | PARTIAL | Strict completion blocks evidence-less terminal steps `internal/agent/tactical.go:3510`; `AllStepsHaveTerminalEvidence` `internal/task/task.go:131`; count-only auto-complete gated at `internal/task/registry.go:741` | HI-1 regression: strict mode fails every task where review is disabled (#293) — the gate is currently over-blocking in that deployment shape |
| Task state taxonomy (completed/failed/blocked/cancelled/awaiting_approval) | PARTIAL | Enum `internal/task/task.go:18-34`; legality `internal/task/transitions.go:55`; `StateBlocked` edges `:74` | Task-level `StateBlocked` has no production writer; only the transition table and tests reference it (#272) |

## 2. Agent roles and coordination

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Roles as real execution boundaries | IMPLEMENTED | Agent spec carries `model`/`model_alias` (`internal/agents/models.go:50,58`); per-dispatch toolset intersection `internal/agent/registry.go:1200` (allow minus deny, `:1260-1265`) | — |
| Explicit input/output contracts between agents | PARTIAL | Step result envelope with `Claims`/`Evidence` (`internal/agent/tactical.go:1766`); claim-vs-evidence marking `:1854-1874` | Contracts are prompt-shaped, not schema-validated per role |
| Parallel work: conflict detection and coordination | PARTIAL | Per-session fence factory `internal/agent/fence_stage.go:43`, wired `internal/agent/dispatcher.go:960`; claim exclusivity `queue.hard_claims` `internal/queue/store.go:71` | Conflict detection is workspace-level only; two agents editing different files in one session are not reconciled |
| Sharing findings without corrupting shared state | PARTIAL | Epistemic claims + conflicts `internal/rpc/epistemic.go:47-49`; claim demotion `internal/memory/claim_demote.go` | No merge policy for contradictory findings beyond review-queue surfacing (#240) |
| Identity, model, tool permissions and budgets recorded per agent | PARTIAL | `llm_calls` carries provider/model/session/agent (`internal/metrics/store.go:939`) and cost columns (`:611`) | `internal/llm/anthropic.go` / `internal/llm/codex.go` usage-store twins do not populate `CostUSD`/`TaskID`/`GoalID` (#254) |
| Evaluator can reject work and return it for correction | IMPLEMENTED | `task.reject` `internal/rpc/task_approval.go:39`; rejected step → revision step (`internal/task/step.go:205`); `goal.reopen` `internal/rpc/goal_reopen.go:127` | — |
| Independent verification uses separate context/model | PARTIAL | Verdict rows persisted `internal/metrics/review_verdicts.go:199`; trajectory judge `internal/eval/judge.go:152` | No enforced model/context separation between producer and reviewer; independence is configuration, not a guarantee |

## 3. Durable state, memory and workspace identity

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Mission and task state persisted | IMPLEMENTED | `sessions.db` `internal/daemon/components.go:3542`; `tasks.db` `:4169`; `plans.db` `internal/daemon/daemon.go:1159`; migrations `internal/migrate/migrate.go:141` | Forward-only; rollback = restore from backup (#248) |
| Agent messages and findings persisted | IMPLEMENTED | Session store interface `internal/session/store.go:107`; memory manager `internal/memory/manager.go:168`; FTS5 index `internal/memory/episodic.go:35` | — |
| Workspace and repository identity | IMPLEMENTED | `Project` `internal/project/types.go:12`; worktree lifecycle `project.worktree.create` `internal/rpc/projects.go:86`; per-session binding via `sessions.project_id` | — |
| Checkpoints and resumability across restart | PARTIAL | Turn journal + `Rehydrate` `internal/agent/turnjournal/rehydrate.go:40`; `RecoverStaleTasks` `internal/task/store.go:850` | #257, #258, #259; checkpoint spike verdict was ADOPT-EXISTING, so no new checkpoint layer was built |
| Context construction, compaction, hard limit | IMPLEMENTED | `ContextFirewall.Compress` `internal/llm/context_firewall.go:377`; compactor `internal/llm/context_compactor.go` | — |
| Facts distinguished from assumptions and open questions | PARTIAL | Epistemic claim status (`internal/memory/claim_demote.go`); `needs_info` step state `internal/task/step.go:161` | No first-class "assumption" record; assumptions live in prose |
| Retention and pruning strategy | PARTIAL | Audit prune `internal/auditlog/prune.go:52`, policy `internal/auditlog/retention.go:9`; memory decay proposed | Memory eviction signal still open (#240) |
| Corrupted store detection | PARTIAL | Audit chain verification `internal/auditlog/chain.go:70`; `PRAGMA integrity_check` appears only in a test (`internal/memory/scope_gate_test.go:235`), not at boot | No boot-time integrity check for the mutable stores |

## 4. Model and provider routing

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| OpenAI-compatible endpoints plus first-class local providers | IMPLEMENTED | Closed provider registry `internal/llm/provider_registry.go:19-20` (vllm, llama-server); llama-server entry `:175` | — |
| Model profiles and role-specific selection | IMPLEMENTED | Precedence chain `modelRefForAgent` `internal/agent/registry.go:774`; alias resolution `internal/llm/resolver.go` | — |
| Context-window and token-budget handling | IMPLEMENTED | `Budget.CheckBudget` `internal/llm/budget.go:450`; firewall `internal/llm/context_firewall.go:377` | — |
| Retry, backoff, rate-limit and quota handling | IMPLEMENTED | Error classification `internal/errcls/classify.go`; quota parking `internal/agent/quota_resume.go`; e2e `e2e/suites/breakers` | — |
| Provider failover and fallback policy | IMPLEMENTED | `internal/llm/provider_manager.go` (pool rotation, endpoint/alias blocks); e2e `e2e/suites/failure-paths` | — |
| Streaming and cancellation | IMPLEMENTED | Streaming clients `internal/llm/client.go`; cancel sites `internal/agent/loop.go:6709` | — |
| Structured output / constrained decoding | IMPLEMENTED | GBNF modes (`llamacpp`, `vllm`, `json_schema`) `internal/llm/gbnf.go:14-20` | — |
| Model capability metadata | PARTIAL | Rating catalog `internal/modelrating/catalog.go:151`; unrated gating `internal/llm/quality.go:27`, `internal/llm/resolver.go:292` | Quality floor was inert on alias resolves until fixed in passing (#265); metadata is config-declared, not probed |
| Cost and usage accounting | PARTIAL | `llm_calls.cost_usd/task_id/goal_id` `internal/metrics/store.go:611`; `CostUSD` field `:939` | #254 twins; goal rollups missing cap line and per-plan breakdown (#290, #291) |

## 5. Tool execution and MCP

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| MCP integration and lifecycle management | IMPLEMENTED | `Manager.StartServer` `internal/tools/mcp/manager.go:347`, health monitor `:267`, `StopAll` `:516`; respawn `internal/tools/mcp/mcp_respawn.go` | — |
| Tool discovery and schema validation | IMPLEMENTED | Argument validation `internal/tools/argvalidate.go`; typed rejection `ErrCodeInvalidArgs` (`internal/tools/registry.go:21`, stamped `:338`) | — |
| Permission boundaries | IMPLEMENTED | Security engine decision `internal/security/engine.go:640`; agent allow/deny intersection `internal/agent/registry.go:1200` | — |
| Timeouts and cancellation | PARTIAL | Registry timeout wrap `internal/tools/registry_timeout.go:98`, sentinel `internal/tools/errors.go:12` | Timeout tests hang at the current baseline (#271); `[tools]` timeout knobs are boot-time only, reload does not re-arm (#263) |
| Retries and idempotency | PARTIAL | Policy-gated retry `ExecuteWithRetry` `internal/tools/registry.go:765`; only explicitly listed tools retry (`HasRetryPolicy` `:745`) | Retried writes can duplicate; see next row |
| Idempotency keys for tool side effects | GAP | No implementation outside SMS: `IdempotencyKey` occurs only in `internal/telnyx/messaging.go`, `internal/telnyx/sms_attempt.go` | Would need a tool-layer dedupe token; tracked as #298 |
| Error normalization | IMPLEMENTED | `errcls` classification `internal/errcls/classify.go`; typed sentinels `internal/tools/errors.go` | — |
| Output size limits | IMPLEMENTED | `ExecutionResult.ToCompressedJSON` truncates with markers `internal/agent/executor.go:781-818` | — |
| Logging and auditability | IMPLEMENTED | Audit chain `internal/auditlog/emit.go:8`; permission decision log `internal/security/audit.go` | — |
| Malformed / adversarial tool output | PARTIAL | Sanitizer + injection tiers `internal/security/orchestrator.go:47`; quarantine audit event `:52` | Default posture is warn; quarantine is opt-in (#269 ruling) |
| Structured edits, patches, approval before apply | IMPLEMENTED | Pending changes `internal/tools/builtin/pending_changes.go:30`; edit tool `internal/tools/builtin/file_edit.go`; accept route `changes.accept` `internal/daemon/changes_rpc.go:70` | — |
| Agents cannot bypass controls via shell | PARTIAL | Shell is fenced and command-scanned (`internal/security/fence.go:60`; `internal/agent/executor_m3_commandscan_pins_test.go`) | A fenced shell can still do anything inside the fence; no per-command approval by default |

## 6. Reliability and recovery

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Restart during an active mission | PARTIAL | `RecoverStaleTasks` `internal/task/store.go:850`; goal round driver re-arm `internal/employee/goal_round_driver.go` | Stale recovery force-fails rows before queue reclaim, so resumed work can land under `failed` (#258) |
| Model timeout / HTTP 429 storm control | IMPLEMENTED | Endpoint and alias blocks in `internal/llm/resolver.go`; quota park `internal/agent/quota_resume.go`; bounded retry budgets in `internal/llm/client.go` | — |
| Tool failure recorded and surfaced | IMPLEMENTED | Typed `ExecutionResult` `internal/agent/executor.go:681`; step error → task `failed` (`internal/agent/tactical.go:2050`) | — |
| Agent crash or non-response | PARTIAL | Turn watchdog `internal/agent/watchdog.go` (`internal/agent/turn_watchdog_test.go`); queue claim recovery | #271 timeout-hang class is the concrete open defect |
| Partial task completion handled | IMPLEMENTED | Per-step states `internal/task/task.go:30-34`; strict completion `:131` | — |
| Conflicting concurrent edits | PARTIAL | Session fence `internal/agent/fence_stage.go:43`; park-store ownership | Park store prunes rows as a side effect when `now` is zero — data-destroying read (#261) |
| Budget exhaustion stops work | IMPLEMENTED | `CheckBudget` `internal/llm/budget.go:450`; advisory publisher `:130`; attention source for budget pressure | Steer mode never hard-fails by design |
| Cancellation during execution | IMPLEMENTED | Context propagation through loop and executor (`ctx.Done()` `internal/agent/loop.go:6709`); `task.cancel` `internal/task/registry.go:964` | — |
| Prevention of duplicate side effects | PARTIAL | Claim tokens + completion freshness (`internal/queue/store.go`); kanban lease rules | No idempotency keys at the tool layer |
| Corrupted or incomplete persisted state | PARTIAL | Degraded-persistence surface `internal/daemon/components.go:217`; refusing boot `:3555` | Four additional silent in-memory fallbacks remain (#268) |
| Verification runs the right suite set | PARTIAL | `e2e/manifest.json` maps source paths to suite dirs (141 suite directories) | Post-merge verification ran a hand-picked subset while the affected-suite set was red (#294) |

## 7. Independent evaluation and completion auditing

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Acceptance criteria defined before execution | PARTIAL | Per-step spec carries criteria text `AcceptanceCriteria` `internal/agent/spec_generation.go:23`; goal gate config `internal/gate/gate.go:38` | Criteria are prose for the model, not a machine-checkable list bound to evidence |
| Evidence associated with each criterion | IMPLEMENTED | Evidence rows graded by `AllStepsHaveTerminalEvidence` `internal/task/task.go:131`; `Unreviewed` stamping `internal/agent/tactical.go:1375` | — |
| Tests and checks actually run | PARTIAL | Gate runner `internal/gate/gate.go:160`; test runner `internal/lint/testrunner.go` | Gate is optional per goal; no default "run the tests" step |
| Changed files inspected | IMPLEMENTED | Pending changes + journal `internal/daemon/changes_rpc.go:113`; change accept `:70` | — |
| Evaluator independent of the producer | PARTIAL | Verdict persistence `internal/metrics/review_verdicts.go:199`; judge `internal/eval/judge.go:152` | Independence is not enforced; the same model can review its own work |
| Reopen or reject incomplete work | IMPLEMENTED | `task.reject` `internal/rpc/task_approval.go:39`; `goal.reopen` `internal/rpc/goal_reopen.go:127`; verdict pane consumes verdict rows | — |
| Remaining uncertainty and blockers reported | PARTIAL | `needs_info` terminal step state `internal/task/step.go:161`; blocked reason on goals (`internal/employee/goal.go:281`) | No structured "unresolved questions" artifact on the mission |
| No success claimed without evidence | PARTIAL | Strict gate `internal/agent/tactical.go:3510`; `internal/task/registry.go:741`; e2e `e2e/suites/harden-completion/completion_gate_test.go:131` | #293: strict completion fails every task in review-disabled deployments |

## 8. Budgets, observability and operational control

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Input/output token accounting | IMPLEMENTED | `llm_calls` row write `internal/llm/client.go:3122`; `llm.tokens_used` `internal/metrics/collector.go:595` | — |
| Cost per call, task, mission | PARTIAL | Cost columns `internal/metrics/store.go:611`; per-task snapshot `Budget.TaskCostSnapshot` `internal/llm/budget.go:1097` | #254 (missing on some clients); #290 (no cap line), #291 (no per-plan/task bars) |
| Wall-clock and model latency | IMPLEMENTED | `llm.latency` `internal/metrics/collector.go:324`; first-token latency column `llm_calls.ttft_ms` `internal/metrics/store.go:569` | — |
| Tool invocation and retry counts | PARTIAL | Per-step retry counters `internal/agent/tactical.go:84`; bus/audit events | No aggregate tool-call metric per mission |
| Agent concurrency and context size | PARTIAL | Worker pool stats `internal/worker/pool.go:291`; firewall stats `internal/llm/context_firewall.go:348` | No single surface joining them per mission |
| Budget enforcement | IMPLEMENTED | `CheckBudget` `internal/llm/budget.go:450`; advisory `:130`; attention source wired in Overwatch | Cap raise action missing (#292) |
| Structured logs and trace/correlation IDs | PARTIAL | `log/slog` in 1145 Go files; OTLP turn spans `internal/metrics/otlp_trace_producer.go:140` | Correlation across queue→agent→tool is event-based, not a single trace id everywhere |
| "What did this mission cost?" answerable | PARTIAL | Goal rollup `goal.graph` `internal/rpc/goal_graph.go:181` (rollup type `:114`) | Only after the foundation tree's cost columns; pre-foundation history missing |

## 9. Security and trust boundaries

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Secret handling and provider credentials | IMPLEMENTED | Broker `internal/secrets/broker.go:64` (placeholder indirection, never logs values) | — |
| Workspace isolation | IMPLEMENTED | Fence checker `internal/security/fence.go:60`; per-session factory `internal/agent/fence_stage.go:43` | — |
| Tool permissions | IMPLEMENTED | Engine decision `internal/security/engine.go:640` | Two rule engines (`internal/security` vs `pkg/security`) drift on seed changes (#260); send_message mirror gap (#256) |
| Shell execution controls | IMPLEMENTED | Fence + command scan (`internal/security/fence.go`; executor commandscan pins) | — |
| Prompt-injection exposure | PARTIAL | Injection modes `internal/security/orchestrator.go:47`, parse `:67`; quarantine audit `:52`; metric `inputs_quarantined` `:602` | Default is warn; quarantine requires `security.injection_mode=quarantine` (#269) |
| Untrusted repo and web content | PARTIAL | Sanitizer `internal/security/sanitizer.go`; taint tracker `internal/security/taint/tracker.go` | Taint influences policy but does not gate every sink |
| Data-exfiltration paths | PARTIAL | Egress policy `internal/secrets/egress_policy.go:78`; network ctx `internal/tools/network_ctx.go` | Egress policy is opt-in per mode; default allows |
| Approval gates for consequential actions | IMPLEMENTED | `GateConfig.IsApproval` `internal/gate/gate.go:73`; `RunGate` `:160`; pending-change accept `internal/daemon/changes_rpc.go:70` | — |
| Audit-log integrity | IMPLEMENTED | Hash chain `internal/auditlog/chain.go:26` `HashRecord`, `VerifyChain` `:70`; anchors `internal/auditlog/anchor.go`; retention checkpoints `internal/auditlog/prune.go:52` | Trust model excludes same-user adversaries by ruling (#250) |
| Multi-user authorization | PARTIAL | `AllowedUIDs` + enforcement `internal/config/schema.go:1380-1386`; rejection metric `internal/rpc/server.go:471` | Multi-user WebSocket upgrades 401 (#241) |

## 10. Go implementation quality

| Area | Verdict | Evidence | Gap / tracking |
|---|---|---|---|
| Go version and module structure | IMPLEMENTED | `go.mod:3` `go 1.27.0`, toolchain `go1.27.3` | — |
| Interfaces and dependency boundaries | PARTIAL | Narrow interfaces at seams (`internal/tools/interface.go`; `session.Store` `internal/session/store.go:107`) | God files remain: `internal/agent/loop.go` 13,748 lines, `internal/daemon/components.go` 13,187, `internal/config/schema.go` 8,076 (#251) |
| Context propagation | PARTIAL | ctx-first signatures across `internal/agent`, `internal/tools`; scoped lint `make lint-context` `Makefile:863` | contextcheck is scoped, not repo-wide (#270, 5 ctx-less internal APIs) |
| `log/slog` structured logging | IMPLEMENTED | 1,145 Go files import `log/slog`; snake_case field convention in call sites | — |
| Error wrapping and classification | IMPLEMENTED | `internal/errcls/classify.go`; `%w`-style wrapping with typed sentinels (`internal/tools/errors.go:12`) | — |
| Concurrency safety | PARTIAL | Mutex/atomic discipline documented and pinned in tests; `make test-race` `Makefile:708` | Pre-existing full-suite failures `TestA211_BuilderPerDirectory`, `TestSessionFence_ConcurrentSessionsIsolated` (#255) |
| Resource cleanup | PARTIAL | `defer Close` discipline in stores and MCP manager `StopAll` `:516` | Leak classes found and fixed in GUI providers (#285, closed) |
| Configuration validation | IMPLEMENTED | Per-section `Validate()` (e.g. `SecurityConfig.Validate` `internal/config/schema.go:3687`, `EmployeesConfig.Validate` `:716`) | `[tools]` reload does not re-arm (#263) |
| Table-driven tests | IMPLEMENTED | 2,941 `*_test.go` files; table-driven style throughout `internal/errcls`, `internal/task` | — |
| Race testing | IMPLEMENTED | `make test-race` `Makefile:708`; CI lane | Flake inventory open (#239, #245) |
| Documentation and examples | PARTIAL | `docs/` tree + generated topology; this campaign added 4 doc-comment fixes | #251 and #277 (keybinding table) still open |

---

## Row counts

| Verdict | Rows |
|---|---|
| IMPLEMENTED | 48 |
| PARTIAL | 46 |
| GAP | 1 |
| Total | 95 |

## Unverified claims

Items deliberately marked `UNVERIFIED` rather than guessed:

- None in the final table. Every row's evidence was read in code at the
  authoring tree. Two claims were narrowed instead of asserted:
  - "Independence of the reviewer" is stated as PARTIAL because no code
    enforces a separate model or context; the verdict deliberately does not
    claim that reviewers are independent.
  - "Tool output size limits" cites the executor's compression path; the
    per-tool `max_output` knob implied by some config docs was **not found**
    in `internal/tools` and is not claimed here.

## Issue cross-reference

| Issue | Matrix rows it constrains |
|---|---|
| #251 | Go quality: interfaces, docs |
| #254 | Roles: attribution; routing: cost |
| #256, #260 | Security: tool permissions |
| #257, #258, #259 | Mission: checkpoints; reliability: restart |
| #261 | Reliability: conflicting edits |
| #263 | Tools: timeouts |
| #265 | Routing: capability metadata |
| #267 | Reliability: verification harness |
| #268 | Reliability: corrupted state |
| #270 | Go quality: context propagation |
| #271 | Tools/reliability: timeout hang |
| #272 | Mission: blocked state |
| #290, #291, #292 | Observability: cost breakdown, cap line, cap raise |
| #288, #289 | Overwatch decision-option text and inert evidence rows (UI detail; no matrix row) |
| #293 | Mission/eval: strict completion regression |
| #294 | Reliability: verification suite set |
| #297 | Go quality: deadcode gate (file moves) |
