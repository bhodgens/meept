# meept Architecture Map (review deliverable B)

## Provenance

| Field | Value |
|---|---|
| Source brief | `/Users/caimlas/Downloads/meept_agent_review_brief.md` |
| Review date | 2026-12-18 |
| Authoring date | 2026-12-20 |
| Reviewed tree | baseline `6e27c9e50` (named in `plans/20261218-mission-control-foundation/master.md`); authoring tree `b229a7d488d6` on `main` |
| Evidence class | Code read with `file:line`; every path and symbol below was verified at the authoring tree |

This map records the **actual** architecture. The component inventory lives
in `docs/concepts/architecture.md` and `docs/agents/architecture-overview.md`;
this document adds the flow and state-boundary view and does not restate them.

## 1. Layer map

| Layer | Responsibility (one line) | Key packages | Entry points |
|---|---|---|---|
| Daemon | Composition root: process lifetime, fixed boot order | `internal/daemon`, `internal/registry` | `cmd/meept-daemon/main.go`; `Daemon.Run` `internal/daemon/daemon.go:2468` |
| Transports | Unix JSON-RPC, HTTP REST, WebSocket, MCP-over-HTTP/SSE | `internal/rpc`, `internal/comm/http`, `internal/comm/web`, `internal/mcp` | `internal/rpc/server.go`; `internal/comm/http/server.go` |
| Message bus | String-topic pub/sub between in-process components | `internal/bus` | `bus.New` `internal/bus/bus.go:125`; typed topics `internal/bus/topic.go:20` |
| Agent loop | One reasoning turn: model → tool plan → tool exec → result | `internal/agent` | `AgentLoop.Run` `internal/agent/loop.go:13158`; `RunOnce` `:4586`; `RunWithTask` `:9836` |
| Dispatch / roles | Classifies input, routes to an agent and model | `internal/agent/dispatcher.go`, `internal/agents` | `Dispatcher.ClassifyAndRoute` `internal/agent/dispatcher.go:1001`; agent defs `internal/agents/parser.go:38` |
| Employee / goal loop | Durable mandate: assess → plan → execute → reflect | `internal/employee` | `GoalLoop.Decide` `internal/employee/goal_loop.go:2164`; `Assess` `:914`, `Plan` `:997`, `Execute` `:1145`, `Reflect` `:1324` |
| Plan / task | Decompose objective into tasks and steps; track state | `internal/plan`, `internal/task` | `PlanManager.Synthesize` `internal/plan/manager.go:1729`; `CompileSealed` `internal/plan/compiler.go:23`; `Registry.Create` `internal/task/registry.go:276` |
| Queue / workers | Durable jobs, claim, retry backoff | `internal/queue`, `internal/worker` | `Worker.Pool.Start` `internal/worker/pool.go:84`; `Claim` `internal/queue/queue.go:392` |
| LLM | Provider clients, alias resolution, routing, budget | `internal/llm` | `Client.recordUsageStore` `internal/llm/client.go:3122`; `Budget.CheckBudget` `internal/llm/budget.go:450` |
| Tools / MCP | Tool registry, timeouts, permission gate, MCP lifecycle | `internal/tools`, `internal/mcp` | `Registry.Execute` `internal/tools/registry.go:316`; `Manager.StartServer` `internal/tools/mcp/manager.go:347` |
| Memory | Facts, evidence, taint classification, poisoning review | `internal/memory` | `NewManager` `internal/memory/manager.go:168`; FTS schema `internal/memory/episodic.go:35` |
| Session | Durable session rows, working-dir precedence | `internal/session` | `session.Store` `internal/session/store.go:107` |
| Storage | Forward-only SQLite migrations, DSN hardening | `internal/migrate` | `Registry.Apply` `internal/migrate/migrate.go:141` |
| Workspace | Project identity, worktree create/remove | `internal/workspace`, `internal/project` | `Project` `internal/project/types.go:12`; `project.worktree.create` `internal/rpc/projects.go:86` |
| Kanban | Rebuildable board projection over machine state events | `internal/kanban`, `internal/kanbansvc` | `cmd/meept-kanban/main.go`; `internal/kanban/projector.go` |
| Intake | External source → work item (GitHub, webhook) | `internal/intake` | `NewWebhookSource` `internal/intake/webhook.go:68`; `Poller` `internal/intake/poller.go:33` |
| Employee overlay | Constitution, enforcement chain, per-goal budget check | `internal/employee` | `internal/employee/enforcement.go`; `internal/employee/constitution.go`; `BudgetChecker` `internal/employee/budget_checker.go` |
| Voice | Duplex voice: STT, TTS, barge-in, turn-taking | `internal/voice`, `internal/voiceframe` | `cmd/meept-voice/main.go`; `internal/voice/barge_gate.go` |
| TUI / GUI | Operator surfaces | `internal/tui`, `ui/flutter_ui` | `NewApp` `internal/tui/app.go:339`; `ui/flutter_ui/lib/features` |
| Eval | Trajectory judgement, judge harness | `internal/eval`, `internal/jevgate` | `Judge` `internal/eval/judge.go:152` |
| Observability | Metrics, audit log, OTLP export | `internal/metrics`, `internal/auditlog`, `internal/logrotate` | `NewStore` `internal/metrics/store.go:116`; `Store.Emit` `internal/auditlog/emit.go:8` |
| Security | Policy, redaction, egress | `internal/security`, `internal/auth` | `Check` `internal/security/engine.go:628` |

**Note on the layer table:** rows that cite a *file only* (e.g.
`internal/rpc/server.go`) are real paths verified with `ls`; rows that cite
`file:line` were verified with `grep -n` / `sed -n` and the symbol is quoted
verbatim in the right-hand column.

## 2. Data and control flows

### 2.1 Chat turn (user → answer)

```
CLI/TUI/GUI → HTTP/WS or RPC → bus topic → AgentLoop.RunOnce
  → Resolver.ResolveForAlias (resolver.go:833) → provider client (streaming)
  → tool calls? → Executor.Execute → tools → back into loop
  → final message → session store + bus events
```

Key topics and edges (from `docs/generated/bus-topology.md`): `chat.request`
(→ `internal/agent/handler.go:428`), `chat.response`
(→ `internal/agent/handler.go:2321`), `agent.progress` (→
`internal/comm/http/api_handlers.go:320`), `agent.progress.synthesized`
(→ `internal/comm/http/server.go:868`), `turn.terminal` (async turn close).

### 2.2 Mission lifecycle (objective → accepted result)

```
goal create (RPC or employee trigger)
  → GoalLoop.Decide          assess → plan → execute → reflect
  → PlanManager.Synthesize → CompileSealed (phases, steps, depends_on)
  → task + task_steps rows   durable, state machine enforced
  → queue job per step       claim → run → complete/fail/retry
  → ReviewStep / gate        evidence-grade before CompleteJob
  → Goal.Reflect             health, rounds, block or retire
```

The row-level invariants are enforced in one place each: goal transitions in
`internal/employee/goal.go:110`, task transitions in
`internal/task/transitions.go:55`, task state constants in `internal/task/task.go`
(`StateBlocked` `:30`, `StateCompleted` `:31`), step states in
`internal/task/step.go:145`.

### 2.3 Control-plane flow (operator → mission)

| Operator action | Transport surface | Handler |
|---|---|---|
| Pause / resume / cancel goal | RPC `goal.pause/resume/cancel` | `internal/rpc/goal_control.go:243/254/264` |
| Reopen finished task | RPC `goal.reopen` | `internal/rpc/goal_reopen.go:127` |
| Inspect mission graph | RPC `goal.graph` | `internal/rpc/goal_graph.go:181` |
| Approve / reject task | RPC `task.approve` / `task.reject` | `internal/rpc/task_approval.go:38-39` (registration) |
| Board view | `GET /api/v1/attention`, `project.missions` | `internal/comm/http/server.go:1973`; `internal/rpc/project_missions.go:120` |

## 3. State and persistence boundaries

| State | Home | Durable | Notes |
|---|---|---|---|
| Sessions, messages | SQLite `sessions.db` (`internal/daemon/components.go:3542`) | yes | |
| Tasks, steps, transitions | SQLite `tasks.db` (`internal/daemon/components.go:4169`), registry `internal/task/registry.go:720` | yes | |
| Goals, rounds | `internal/employee/goal.go` (GoalStore, transitions `:110`) | yes | |
| Plans, phases | `internal/plan/store_sqlite.go` | yes | |
| Queue jobs, leases | `internal/queue` (`Claim` `internal/queue/queue.go:392`) | yes | |
| Metrics, cost | `internal/metrics/store.go` (`llm_calls`, `cost_usd` `:292`) | yes | |
| Audit chain | `internal/auditlog` (`VerifyChain` `internal/auditlog/chain.go:70`, `Prune` `internal/auditlog/prune.go:52`) | yes | |
| Memory / facts | `internal/memory` (`internal/memory/episodic.go:35` FTS5; `internal/memory/bridges.go`) | yes | vector + FTS hybrid |
| Voice journal | `internal/voice` / `internal/voiceframe` | yes | |
| Workspace identity | `internal/project` (`internal/project/types.go:12`), worktrees `internal/workspace` | yes | |
| Process-local only | `internal/agent/budget_resume.go`, `internal/agent/queue.go` | no | not durable by itself; restart safety comes from the persisted queue and journal |

Boot-time refusal on durable-store failure: `internal/daemon/components.go:3555` sets
`DegradedPersistence` (`:217`) and the status RPC surfaces
`"persistence":"degraded"` (`:11601`, `:12748`).

## 4. Model / provider flow

```
agent/model selection (slots, alias, override)
  → Resolver filters (posture → quality → admission) → ProviderManager
  → ChatWithProgress → usage capture → recordUsageStore (client.go:3122)
  → metrics.llm_calls row (provider, model, tokens, cost, task/goal)
```

Local inference is a first-class provider path (`vllm`, `llama-server`), not
an OpenAI-compat afterthought: `internal/llm/provider_registry.go` registers
both, and unrated models are governed by `llm.unrated_policy`
(`internal/llm/resolver.go:292`, `internal/llm/quality.go:27`).

## 5. Tool / MCP flow

```
AgentLoop proposes call → Executor.Execute (executor.go:1432)
  → Registry.Execute (registry.go:316)
      → timeout wrap (registry_timeout.go:98) unless tool self-times-out
      → permission decision (security engine) → tool impl
  → ExecutionResult (executor.go:681) → loop
```

MCP lifecycle is managed on the client side by
`internal/tools/mcp/manager.go` (`StartServer` `:347`, `StopAll` `:516`,
health monitor `:267`) and
`internal/mcp/server.go:44` for meept-as-MCP-server.

## 6. Agent coordination

- **One queue, many workers.** Claims are lease-based (`internal/queue/queue.go:392`);
  hard-exclusivity mode is opt-in (`internal/queue/store.go:71`).
- **Findings do not travel through prompts.** Shared state is the task/step
  store plus memory bridges, not agent-to-agent messages.
- **Roles are data, not code paths.** An agent spec sets `allowed_tools`,
  `model` and `model_alias` (`internal/agent/registry.go:1200`); the
  dispatcher intersects the toolset per dispatch.
- **Parallelism is per-session-isolated** for the same repo via
  `workspace.Manager` (`internal/workspace/manager.go:42`).

## 7. Verification and completion flow

```
step result → claim-vs-evidence (tactical.go:1854)
  → ReviewStep → evidence rows
  → strict completion gate (tactical.go:3510; task.go:131)
  → Registry.CompleteJob (registry.go:720) → task state CAS
  → verdict rows (metrics/review_verdicts.go:199) → goal.Reflect
```

A rejected step re-enters as a revision step (`internal/task/step.go`),
which is the same lane `goal.reopen` uses — there is no second feedback path.

## 8. Diagram

```mermaid
flowchart LR
  C[CLI/TUI/GUI] -->|RPC or HTTP/WS| B[(bus)]
  B --> D[daemon]
  D --> A[agent loop]
  A --> L[llm resolver + clients]
  A --> X[tool registry / MCP]
  A --> T[task + step store]
  T --> Q[queue]
  Q --> W[workers]
  W --> A
  D --> S[(sessions.db)]
  T --> TS[(tasks.db)]
  Q --> QS[(queue.db)]
  L --> M[(metrics.db)]
  D --> AU[(audit.db)]
  D --> MC[kanban / overwatch]
  D --> VO[voice]
```

## 9. Topology facts worth knowing

- The generated graph `docs/generated/bus-topology.md` lists 56 topics that
  are published but never subscribed and 11 subscribed but never published;
  treat a topic with no subscriber as telemetry, not as a control path.
- RPC handlers are registered per namespace (`internal/rpc/*.go` plus
  `internal/daemon/*_rpc.go`), not in one switch; the generated file is the
  only complete list.
- HTTP routes are registered in `internal/comm/http/server.go` (handlers
  `:1665`–`:2066`) and `internal/comm/web/server.go`.

Out of scope here: package-level agent rules (`internal/*/AGENTS.md`) are
guidance, not evidence, and are not cited anywhere above.
