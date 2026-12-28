# Workflows

Feature specifications describing how each Meept subsystem works, with configuration, examples, and edge cases.

## Core Features

| Feature | Description |
|---------|-------------|
| [Dynamic Tool Routing](tool-routing.md) | How tools are matched to agents and executed |
| [Multi-Agent Orchestration](agent-orchestration.md) | Task decomposition, delegation, and review |
| [Skill System](skills.md) | Skill discovery, loading, and execution |
| [Security Engine](security.md) | Input sanitization, taint tracking, shell scanning |
| [Adversarial Input Defense](adversarial-input-defense.md) | Defense-in-depth protection for web fetches, file reads, MCP tools |
| [Change Review](change-review.md) | Human review surfaces (HTTP, TUI, Flutter) for staged writes and the revert journal |
| [Memory System](memory.md) | Storage, retrieval, consolidation, and search |
| [LLM Provider Management](llm-management.md) | Multi-provider support, failover, budget |
| [Quota Reset Resilience](quota-resilience.md) | Provider quota detection, credential blocking, auto-resume, notifications |
| [LLM Refusal Fallback](llm-refusal-fallback.md) | One-hop re-dispatch to a refusal model when a provider safety layer declines a turn |
| [Refusal Supervisor](refusal-supervisor.md) | Opt-in judge-model lane that inspects near-boundary replies and can disclose, retry, or escalate beyond the frozen output-filter chain |
| [OAuth Providers](auth.md) | Device-code + PKCE subscription logins (ChatGPT, Claude Pro/Max, SuperGrok) |
| [Models CLI](models-cli.md) | Interactive provider/model management |
| [Delegation](delegation.md) | Subagent orchestration: `delegate_task` (spawn/fork modes, `delegate_context`), control tools, `workflow` tool, child descriptors + cold resume, `[delegation] allowed_routes` |
| [Context Firewall](context-firewall.md) | Context pressure management and summarization |

## Advanced Features

| Feature | Description |
|---------|-------------|
| [Code Intelligence](code-intelligence.md) | AST parsing and LSP client tools |
| [Job Scheduling](job-scheduling.md) | Cron jobs, reminders, and task scheduling |
| [External Integrations](external-integrations.md) | Telegram, web API, and Google Calendar |
| [GitHub PR/CI Tools](github.md) | GitHub PR/CI agent tools: config, effects-wrapped calls, parked CI waits, factory-seam registration |
| [Collaborative Planning](collaborative-planning.md) | Review/approval workflow for agent work |
| [Deterministic Execution](deterministic-execution.md) | Evidence-based validation, concurrency control, retry logic |
| [Tasks Visualization](tasks-visualization.md) | Drawer Tasks tab data contracts: step timestamps, per-step tool-call ledger and its HTTP route |
| [Taint Tracking](taint-tracking.md) | Lattice-based information flow security |
| [Shadow Training](shadow-training.md) | Parallel teacher execution and training data export |
| [Q Agent](q-agent.md) | Meta-agent for session analysis and optimization design |

## Self-Improvement

| Feature | Description |
|---------|-------------|
| [Self-Improvement](self-improvement.md) | Automated issue detection and code fixing |
| [Routing Decisions](routing-decisions.md) | Persistent log of every LLM model-resolution decision |

## Operations

| Feature | Description |
|---------|-------------|
| [Go-Live Levers](go-live-levers.md) | The behavior changes currently live on main, each with its observable consequence and the exact revert lever (symbol + file + commit) |
