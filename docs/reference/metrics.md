# Metrics & Observability

Meept provides comprehensive metrics collection and observability features to monitor system health, performance, and resource usage.

## Overview

The metrics system collects data from various components and provides insights into:
- Agent performance and behavior
- Tool execution statistics
- Memory usage and effectiveness
- Resource consumption
- Error rates and patterns

## Metrics Store

Meept uses a SQLite-backed metrics store for persistent metric collection.

### Configuration

Metrics config lives under `llm.metrics` in `~/.meept/meept.json5` (JSON5,
not TOML). The local SQLite store always records in-process when enabled;
the separate top-level `metrics.otlp` block is the opt-in exporter that
ships batches off-host (default off).

```json5
{
  "llm": {
    "metrics": {
      "enabled": true,
      "db_path": "~/.meept/metrics.db",
      "retention_days": 7,
      "stats_refresh_minutes": 5,
    }
  },
  // Optional OTLP export (default OFF - metrics stay local otherwise):
  // "metrics": { "otlp": { "enabled": true, "endpoint": "http://localhost:4317", "interval": "30s" } }
}
```

### Schema

Key tables in `metrics.db` (created by `internal/metrics/store.go`):
- `metrics_live` - Batched metric name/value/tags rows
- `metrics_hourly` - Hourly rollups of `metrics_live`
- `events` - Discrete event log (severity + JSON context)
- `llm_calls` - Per-call LLM usage, latency, tier, cost, cost provenance (`cost_status`: `estimated|provider_reported|unpriced|unknown`; `cost_source`: `models_json5|provider|none`), tool provenance (`toolset_hash`, `tool_count`)
- `tool_schema_blobs` - Content-addressed tool-declaration payloads (`hash` PK = sha256 hex of the exact `[]llm.ToolDefinition` JSON offered to the model, `json`, `tool_count`, `created_at`); `INSERT OR IGNORE` dedups repeated sends. Read via RPC `metrics.toolset.get` or `GET /api/v1/metrics/toolsets/{hash}`
- `error_records` - Retry/error tracking
- `model_performance` - Per-model performance rollups
- `response_quality` - Response well-formedness records
- `dispatch_log` - Intent-dispatch decisions

## Adaptive Timeout Behavior

Meept implements adaptive timeouts based on historical performance.

### Configuration

```toml
[timeouts]
adaptive_enabled = true
baseline_timeout_seconds = 300
learning_window_hours = 24
confidence_threshold = 0.8

[timeouts.agents]
dispatcher = 60
chat = 300
coder = 600
planner = 180
analyst = 300
```

### Adaptive Logic

1. **Baseline**: Start with configured timeout
2. **Learning**: Track completion times over 24-hour window
3. **Adjustment**: Calculate 95th percentile completion time
4. **Confidence**: Apply adjustment when confidence > 80%
5. **Safety**: Never exceed maximum timeout limits

## Debug Mode

Enable detailed debugging with `--log-level debug` or `--debug` flag.

### Debug Information Collected

- **Agent Loop**: Iteration counts, tool calls, token usage
- **Tool Execution**: Parameters, results, durations
- **Memory Operations**: Search patterns, hit rates, context injection
- **LLM Interactions**: Request/response timing, token counts
- **Security Events**: Permission checks, blocked operations

### Example Debug Output

```json
{
  "level": "DEBUG",
  "msg": "Agent iteration completed",
  "agent_id": "coder",
  "iteration": 5,
  "tool_calls": 3,
  "tokens_used": 245,
  "duration_ms": 1200,
  "tools": ["file_read", "shell_execute", "file_write"],
  "memory_refs_injected": 5,
  "context_size_tokens": 1500
}
```

## Agent Loop Metrics

### Key Metrics Collected

#### Iteration Statistics
- `agent.iterations` - Per-iteration count (agent_id-tagged)
- `session.iterations` - Total iterations for a finished session
- `agent.active` - Currently active agent count (polled)

#### Tool Usage
- `tool.calls` - Total tool executions (tool_name-tagged; `error` tag on failures)
- `tool.duration` - Execution time per tool type (seconds)
- `agent.tool_turns` - Iterations that executed tool calls

#### Token Usage
- `tokens.input` / `tokens.output` - Per-LLM-call token volume (model-tagged)
- `llm.tokens_used` - Total tokens consumed, per `llm.tokens.used` bus event
- `session.tokens` - Per-session token total (session_end event)
- `compression.tokens_saved` / `compression.calls` - Context compression savings, per `compress.saved` bus event (leaf 11)

### Metric Examples

```sql
-- Recent LLM call volume and cost by model
SELECT
    model_id,
    COUNT(*) AS calls,
    SUM(tokens_sent + tokens_received) AS tokens,
    AVG(latency_ms) AS avg_latency_ms,
    SUM(cost_usd) AS cost
FROM llm_calls
WHERE timestamp > datetime('now', '-1 hour')
GROUP BY model_id;

-- Compression savings trend (metrics_live)
SELECT
    metric_name,
    value,
    tags,
    timestamp
FROM metrics_live
WHERE metric_name = 'compression.tokens_saved'
ORDER BY id DESC
LIMIT 20;
```

## Memory Statistics

### Memory Metrics

- `memory_stores_total` - Total memories stored
- `memory_searches_total` - Total search operations
- `memory_search_duration_ms` - Average search time
- `memory_hit_rate` - Percentage of successful searches
- `memory_context_injections` - Memories injected into context
- `memory_consolidations` - Memory consolidation operations

### Memory Effectiveness

- `recall_rate` - How often relevant memories are found
- `precision_rate` - How often found memories are actually relevant
- `context_relevance_score` - Average relevance of injected memories

## Budget Tracking

For comprehensive budget configuration, see [Token Budgets Configuration](../configuration/token-budgets.md).

### Budget Configuration

```json5
{
  "llm": {
    "budget": {
      "hourly_token_limit": 100000,
      "daily_token_limit": 1000000,
      "daily_cost_limit": 10.0,
      "hourly_cost_limit": 2.0,
      "rate_limit_rpm": 30,
      "aggressiveness": 0.5,
      "per_task_token_limit": 50000,
      "per_session_token_limit": 100000,
    }
  }
}
```

### Budget Metrics (via `meept status --json`)

| Metric | Type | Description |
|--------|------|-------------|
| `hourly_used` | int | Tokens used in current sliding 1-hour window |
| `hourly_limit` | int | Effective hourly limit (after aggressiveness factor) |
| `hourly_remaining` | int | Tokens remaining in hourly window |
| `daily_used` | int | Tokens used in current UTC day |
| `daily_limit` | int | Effective daily limit (after aggressiveness factor) |
| `daily_remaining` | int | Tokens remaining for current UTC day |
| `per_task_budget` | int | Per-task token cap (0 = no cap) |
| `per_task_used` | int | Total tokens across all active tasks |
| `per_session_budget` | int | Per-session token cap (0 = no cap) |
| `per_session_used` | int | Total tokens across all active sessions |
| `rpm_current` | int | Requests in current minute window |
| `rpm_limit` | int | Max requests per minute (0 = unlimited) |
| `aggressiveness` | float | Current aggressiveness factor (0.0-1.0) |
| `within_budget` | bool | true if all budget limits are satisfied |
| `task_budget_exhausted` | bool | true if any task hit its per-task cap |
| `session_budget_exhausted` | bool | true if any session hit its per-session cap |
| `daily_cost_used` | float | Dollar cost used today (UTC) |
| `daily_cost_limit` | float | Effective daily cost limit |
| `daily_cost_remaining` | float | Remaining daily cost allowance |
| `hourly_cost_used` | float | Dollar cost in current hour |
| `hourly_cost_limit` | float | Effective hourly cost limit |
| `within_cost_budget` | bool | true if all cost limits are satisfied |

### Budget Limit Reasons

When budget is exceeded, the `reason` field indicates which limit was hit:

| Reason | Description |
|--------|-------------|
| `hourly_token` | Hourly token budget exceeded |
| `daily_token` | Daily token budget exceeded |
| `hourly_cost` | Hourly cost budget exceeded |
| `daily_cost` | Daily cost budget exceeded |
| `per_task` | Per-task token cap exceeded |
| `per_session` | Per-session token cap exceeded |

### Budget Alerts

```toml
[alerts]
enable_budget_alerts = true
budget_warning_threshold = 0.8  # 80% utilization
budget_critical_threshold = 0.9  # 90% utilization

[alerts.channels]
console = true
log = true
notification = true
```

## Key Debugging Commands

### CLI Commands

```bash
# Check current metrics
meept metrics status

# View recent agent performance
meept metrics agents --hours 24

# Check tool usage patterns
meept metrics tools --days 7

# Monitor memory effectiveness
meept metrics memory --detailed

# Check budget utilization
meept metrics budget
```

### SQL Queries for Advanced Analysis

```sql
-- Find slowest tools
SELECT tool_name, AVG(duration_ms) as avg_duration
FROM tool_executions
WHERE timestamp > datetime('now', '-7 days')
GROUP BY tool_name
ORDER BY avg_duration DESC
LIMIT 10;

-- Agent success rates
SELECT
    agent_id,
    COUNT(*) as total_iterations,
    SUM(CASE WHEN status = 'completed' THEN 1 ELSE 0 END) as successes,
    (successes * 100.0 / total_iterations) as success_rate
FROM agent_iterations
WHERE timestamp > datetime('now', '-1 day')
GROUP BY agent_id;

-- Memory search patterns
SELECT
    query_type,
    COUNT(*) as searches,
    AVG(result_count) as avg_results,
    AVG(duration_ms) as avg_duration
FROM memory_operations
WHERE operation_type = 'search'
AND timestamp > datetime('now', '-7 days')
GROUP BY query_type;
```

## Performance Optimization

### Identifying Bottlenecks

1. **Tool Execution Time**: Look for tools with high average duration
2. **Memory Search Performance**: Monitor search times and hit rates
3. **LLM Response Time**: Track token generation speed
4. **Context Management**: Watch context size and injection times

### Optimization Strategies

```toml
[optimization]
# Reduce context size for faster iterations
max_context_tokens = 4000
max_memory_refs = 15

# Cache frequently used tools
tool_cache_enabled = true
tool_cache_ttl_minutes = 30

# Pre-warm common memory searches
memory_prefetch_enabled = true
prefetch_patterns = ["common", "frequent"]
```

## Health Monitoring

### Key Health Indicators

- **Agent Availability**: All agents responding within timeout
- **Tool Reliability**: High success rates for critical tools
- **Memory Effectiveness**: Good recall and precision rates
- **LLM Connectivity**: Low error rates and fast responses
- **Resource Usage**: Reasonable memory and CPU consumption

### Health Check Endpoints

```bash
# Basic health check
meept status

# Detailed component health
meept metrics health --detailed

# System resource usage
meept metrics resources
```

## Alerting Configuration

### Alert Rules

```toml
[alerts.rules]

# Agent performance
[[alerts.rules.agent_timeout]]
name = "Agent timeout rate high"
metric = "agent_timeout_rate"
threshold = 0.1  # 10% timeout rate
window = "1h"
severity = "warning"

[[alerts.rules.agent_timeout]]
threshold = 0.2  # 20% timeout rate
severity = "critical"

# Tool errors
[[alerts.rules.tool_errors]]
name = "High tool error rate"
metric = "tool_error_rate"
threshold = 0.05  # 5% error rate
window = "1h"
severity = "warning"

# Memory effectiveness
[[alerts.rules.memory_recall]]
name = "Low memory recall rate"
metric = "memory_recall_rate"
threshold = 0.3  # 30% recall rate
window = "24h"
severity = "warning"

# Budget alerts
[[alerts.rules.budget_usage]]
name = "Budget usage high"
metric = "budget_utilization"
threshold = 0.8  # 80% utilization
window = "1h"
severity = "warning"
```

### Notification Channels

```toml
[alerts.notifications]

# Console output
[[alerts.notifications.console]]
enabled = true

# Log file
[[alerts.notifications.log]]
enabled = true
level = "WARN"

# System notifications
[[alerts.notifications.system]]
enabled = true

# Custom webhook
[[alerts.notifications.webhook]]
enabled = false
url = "https://hooks.example.com/alerts"
```

## Integration with External Monitoring

### Prometheus Export

```toml
[metrics.prometheus]
enabled = true
port = 9090
path = "/metrics"
update_interval_seconds = 30
```

### Grafana Dashboard

Example dashboard queries:

```sql
-- Agent performance over time
SELECT
    time_bucket('1h', timestamp) as time,
    agent_id,
    AVG(duration_ms) as avg_duration
FROM agent_iterations
WHERE $__timeFilter(timestamp)
GROUP BY time, agent_id
ORDER BY time;

-- Tool usage patterns
SELECT
    time_bucket('6h', timestamp) as time,
    tool_name,
    COUNT(*) as executions
FROM tool_executions
WHERE $__timeFilter(timestamp)
GROUP BY time, tool_name
ORDER BY time;
```

## Troubleshooting Common Issues

### High Token Usage

**Symptoms:**
- Rapid budget consumption
- Slow response times
- Context window exceeded errors

**Solutions:**
- Reduce `max_context_tokens`
- Improve memory search precision
- Use cheaper models for simple tasks
- Implement response length limits

### Slow Tool Execution

**Symptoms:**
- High iteration durations
- Timeout errors
- Poor user experience

**Solutions:**
- Enable tool caching
- Optimize frequently used tools
- Increase timeout limits selectively
- Implement parallel execution where possible

### Memory Ineffectiveness

**Symptoms:**
- Low recall/precision rates
- Irrelevant context injection
- Repeated information requests

**Solutions:**
- Improve memory storage quality
- Tune search relevance thresholds
- Implement memory consolidation
- Use hybrid search (keyword + vector)