# Agent Configuration

Meept uses a multi-agent system where specialist agents handle different types of tasks. Agents are configured through markdown `AGENT.md` definitions with YAML frontmatter; platform configuration is JSON5 (a legacy TOML fallback exists).

Enable and configure the multi-agent system in `~/.meept/meept.json5`:

```json5
{
  agents: {
    enabled: false,
    config_dirs: ["~/.meept/agents", "config/agents"],
    prompts_dir: "config/prompts",
    default_model: "",
    dispatcher_id: "dispatcher"
  }
}
```

### Configuration Options

- **enabled**: Enable/disable the multi-agent system
- **config_dirs**: Directories to search for agent definition files (searched in order)
- **prompts_dir**: Base directory for prompt components
- **default_model**: Fallback model for agents without specific model configuration
- **dispatcher_id**: Agent ID that handles intake and routing

## Agent Definition Format

Agents are defined using `AGENT.md` files with YAML frontmatter:

```yaml
---
id: coder
name: Code Specialist
role: executor
additional_tools:
  - file_read
  - file_write
  - file_delete
  - list_directory
  - shell_execute
capabilities:
  - code
  - reasoning
max_iterations: 15
timeout_seconds: 600
max_tokens_per_turn: 4096
max_memory_refs: 20
temperature: 0.3
---
```

### Agent Properties

- **id**: Unique identifier for the agent
- **name**: Human-readable display name
- **role**: Agent role (`executor`, `dispatcher`, etc.)
- **additional_tools**: List of tools this agent can access
- **tool_exposure**: Per-agent value of the as-needed tool-exposure knob
  (token-efficiency branch 03): `full` | `indexed` | `predicted` | `search`.
  Resolved per turn in the order per-model > **this frontmatter field** >
  global `[agent.tools] tool_exposure` > `predicted`. It only takes effect
  while `[agent.tools] dynamic_tool_exposure` is ON. `predicted` ships full
  schemas for N intent-selected tools + the always-full core and discovers
  the rest via `tool_search`/`tool_view`. `search` additionally requires the
  active model to be frontier-class and is auto-downgraded to `predicted`
  (one warn) otherwise. The 5.3 warning (verbatim): search mode requires a
  frontier-class model. Do NOT enable it for small/local models - they fail
  to use the search/view round-trip reliably (live-smoke evidence:
  always-full promotions 2026-09-07/09-12; the gate is
  `agent.IsFrontierClass` in `internal/agent/tool_exposure.go` with the
  downgrade in `loop_turn_model.go`). The daemon downgrades search to
  predicted automatically for non-frontier models. See
  [dynamic tool exposure](workflows/dynamic-tools.md).
- **capabilities**: Required model capabilities (`code`, `reasoning`, `tool_use`, etc.)
- **max_iterations**: Maximum agent loop iterations
- **timeout_seconds**: Maximum execution time
- **max_tokens_per_turn**: Maximum tokens per conversation turn
- **max_memory_refs**: Maximum memory references per turn
- **temperature**: LLM temperature setting
- **escalation_model**: Model (alias name or `"provider/model"` ref) used for the next fix attempt when adversarial verification exhausts `max_fix_loops`; empty/absent = escalation disabled (escalates to the user instead)
- **refusal_model**: Model (alias name or `"provider/model"` ref) this agent re-dispatches to when the provider's safety layer refuses a turn (one-hop; see [LLM refusal fallback](workflows/llm-refusal-fallback.md)); empty = inherit the global `models.json5` `refusal_model` slot (both empty = disabled)

## Discovery Hierarchy

Agents are discovered through a 4-tier priority system:

1. **Project-local** (highest priority): `.meept/agents/`
2. **User-global**: `~/.meept/agents/`
3. **System-wide**: `config/agents/`

Later directories override earlier ones in case of conflicts.

## Global Rules

All agents follow the global rules defined in `config/RULES.md`:

### Post-Execution Report

Every agent response must include a structured JSON report:

```json
{
  "status": "completed|partial|failed|needs_input",
  "accomplished": ["list of what you completed"],
  "not_done": ["list of what you did not complete"],
  "issues": ["problems encountered"],
  "observations": ["context for follow-up work"],
  "suggested_next_agent": "agent-id or empty",
  "user_decision_needed": true,
  "decision_context": "what the user needs to decide"
}
```

### Quality Guidelines

1. **Read before writing** - Always examine existing code/content first
2. **Minimal changes** - Make the smallest change that works
3. **Verify your work** - Check that changes work as intended
4. **Follow conventions** - Respect project patterns and style
5. **Document decisions** - Explain non-obvious choices

## Agent Constraints

Each agent can be configured with operational constraints:

- **max_iterations**: Limits agent loop iterations (prevents infinite loops)
- **timeout_seconds**: Maximum execution time before timeout
- **temperature**: Controls creativity vs. determinism
- **max_memory_refs**: Limits memory context size

## Reviewer Mapping

The review system can map agents to specific reviewers:

```toml
[review]
reviewer_mapping = {
  coder = "code-reviewer",
  debugger = "debug-reviewer",
  planner = "planner-reviewer",
  analyst = "analyst-reviewer",
  committer = "code-reviewer"
}
```

## Available Agents

Meept includes several built-in specialist agents:

- **dispatcher**: Intake, classification, and routing
- **chat**: General conversation
- **coder**: File operations, shell, coding tasks
- **debugger**: Troubleshooting, bug fixing
- **planner**: Task decomposition, planning
- **analyst**: Research, data analysis
- **committer**: Git operations
- **scheduler**: Job scheduling

## Example Agent Definition

```yaml
---
id: analyst
name: Research Specialist
role: executor
additional_tools:
  - memory_search
  - web_search
capabilities:
  - reasoning
max_iterations: 10
timeout_seconds: 300
max_tokens_per_turn: 8192
max_memory_refs: 15
temperature: 0.7
# escalation_model: smarter-alias  # alias or provider/model; empty = disabled
---

# Research Specialist

You analyze information, conduct research, and provide insights.

## Core Principles

1. **Thorough investigation** - Explore multiple sources
2. **Critical thinking** - Evaluate information credibility
3. **Clear communication** - Present findings clearly
4. **Context awareness** - Consider broader implications
```