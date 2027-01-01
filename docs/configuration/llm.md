# LLM Configuration

Meept supports multiple LLM providers and models with capability-based resolution and budget management.

## Configuration Files

LLM configuration uses two files:

- `~/.meept/meept.toml` - Budget and broker settings
- `~/.meept/models.json5` - Provider and model definitions

## Models Configuration (models.json5)

The `models.json5` file defines providers, models, and their capabilities.

### Root Configuration

```json5
{
  // Default model for general use (provider/model-id format)
  "model": "zai/glm-4.7",

  // Fast/cheap model for classification, summarization
  "small_model": "zai/glm-4.5-air",

  // Model for ambient epistemic extraction + distill summarization
  // (memory manager + epistemic wiring). Empty = falls back to the
  // general chat client. Point this at a small, cheap model.
  "memory_model": "",

  // Model for intent classification (defaults to small_model)
  "classifier_model": "zai/glm-4.5-air",

  // Global default refusal fallback: when a provider's safety layer
  // refuses a turn, the agent re-dispatches once to this model. Empty =
  // no global default; a per-agent AGENT.md refusal_model overrides this.
  "refusal_model": "",

  // Model aliases with cooldown-based failover
  "model_aliases": {
    "coder": {
      "models": ["zai/glm-4.7", "ollama/llama3.2"],
      "timeout": 30,
      "max_fails": 3
    }
  },

  // Default timeout for all providers (in seconds)
  "default_timeout": 3000,

  // Providers to skip entirely
  "disabled_providers": ["gala-mlx", "gala-llama"],

  "providers": {
    // Provider definitions...
  }
}
```

### Provider Configuration

Each provider is configured with API settings and model definitions:

```json5
"zai": {
  "api": "openai",
  "options": {
    "baseURL": "https://api.z.ai/api/coding/paas/v4",
    "apiKey": "${ZAI_API_KEY}"
  },
  "models": {
    "glm-4.7": {
      "name": "glm-4.7",
      "capabilities": ["completion", "code", "reasoning", "tool_use"],
      "input_cost": 0.0,
      "output_cost": 0.0,
      "context_limit": 128000,
      "max_output": 8192,
      "temperature": 0.7,
      "top_p": 0.9
    }
  }
}
```

#### Extra HTTP Headers (`extra_headers`)

Providers that require custom HTTP headers use `extra_headers`. It works at
BOTH levels: under `options` (applies to every model on the provider) and
per-model (overrides/extends the provider map per key). Headers apply to
streaming and non-streaming requests alike.

```json5
"opencode": {
  "api": "openai",
  "options": {
    "baseURL": "https://opencode.ai/zen/v1",
    "apiKey": "${OPENCODE_API_KEY}",
    "extra_headers": {
      // "${session_id}" is substituted with the current turn's session ID
      // at request time. REQUIRED by OpenCode Zen/Go since 2026-09-06 for
      // session affinity (prompt-cache warmth). A header whose value is
      // empty after substitution is NOT sent.
      "x-opencode-session": "${session_id}"
    }
  },
  "models": {
    "kimi-k2.6": {
      "name": "kimi-k2.6",
      "capabilities": ["completion", "code", "reasoning", "tool_use"],
      "context_limit": 262144,
      "max_output": 8192,
      // Per-model extras merge over the provider-level map; this entry wins.
      "extra_headers": {
        "x-opencode-session": "${session_id}"
      }
    }
  }
}
```

Notes:

- The sentinel must be written exactly `"${session_id}"` (full-value match).
  The load-time env expansion leaves it intact even if a `SESSION_ID` env
  var exists.
- Empty values are omitted — a turn with no session never sends an empty
  header.
- OpenAI-compatible chat providers only. The Anthropic and Codex client
  transports do not read `extra_headers` yet.
- Do NOT use the bare `session_id` header name with OpenCode — the gateway
  returns HTTP 500 for it on some models.

### Model Configuration

Each model declares capabilities and limits:

```json5
"glm-4.7": {
  "name": "glm-4.7",
  "capabilities": ["completion", "code", "reasoning", "tool_use"],
  "input_cost": 0.0,
  "output_cost": 0.0,
  "context_limit": 128000,
  "max_output": 8192,
  "temperature": 0.7,
  "top_p": 0.9,
  "max_concurrency": 2        // Max concurrent requests (0 = unlimited)
}
```

**Model Fields:**

| Field | Description | Default |
|-------|-------------|---------|
| `name` | Model identifier for the API | Required |
| `capabilities` | Supported capabilities | Required |
| `input_cost` | Cost per million input tokens | 0.0 |
| `output_cost` | Cost per million output tokens | 0.0 |
| `context_limit` | Maximum context window size | Required |
| `max_output` | Maximum completion tokens | Required |
| `temperature` | Sampling temperature | 0.7 |
| `top_p` | Nucleus sampling parameter | - |
| `max_concurrency` | Max concurrent requests to this model | 0 (unlimited) |
| `transient_retries` | Same-provider re-dials for connection deaths (EOF/reset mid-request) before the error rotates to the next alias model | 0 (disabled) |
| `extra_headers` | Extra HTTP headers (see [Extra HTTP Headers](#extra-http-headers-extra_headers)) | - |

**Use case for `transient_retries`:** A model behind a flaky proxy hop
(for example, LiteLLM workers that die mid-stream under load) fails with
a connection-level error and no HTTP status. Each such death normally
consumes a rotation strike and can push the request to a fallback model.
Set this to 1-3 to re-dial the SAME provider first; the budget never
funds a retry when content OR reasoning deltas already reached the caller
(no duplicated streaming text) and never touches throttle/quota/refusal
lanes. Budget math: the re-dial lane re-arms inside every short-retry
attempt, so the worst-case provider dials are
`shortRetries x (1 + transient_retries)`; in practice a pure
connection-death storm costs `1 + transient_retries`, because once the
lane exhausts, the transport error exits the short loop immediately. The
budget follows the model that actually serves the request (the alias- or
directive-selected model's value, not the client default's). A stream
that dies mid-body also records a failure-shaped metrics row with the
usage chunks it captured before the death.

**Use case for `max_concurrency`:** Set this limit to prevent overwhelming:
- Local LLM servers (llama.cpp, MLX, Ollama) that have limited GPU memory
- Rate-limited API providers without proper 429 handling
- Shared model endpoints used by multiple agents simultaneously

### Model Capabilities

Models declare capabilities that determine their suitability for different tasks:

- **completion**: General text completion
- **code**: Programming and code generation
- **reasoning**: Complex problem solving
- **tool_use**: Tool calling and function usage
- **extended_thinking**: Chain-of-thought reasoning

Models declare capabilities that determine their suitability for different tasks:

- **completion**: General text completion
- **code**: Programming and code generation
- **reasoning**: Complex problem solving
- **tool_use**: Tool calling and function usage
- **extended_thinking**: Chain-of-thought reasoning

### Model Aliases

Model aliases provide cooldown-based failover for high-availability:

```json5
"model_aliases": {
  "coder": {
    "models": ["zai/glm-4.7", "ollama/llama3.2"],
    "timeout": 30,
    "max_fails": 3
  }
}
```

- **models**: Ordered list of fallback models
- **timeout**: Cooldown period after failure (seconds)
- **max_fails**: Maximum consecutive failures before switching
- **default_model**: Optional model ID to revert to after cooldown expires
- **balanced_sticky_requests**: When true, pins each caller to a single model

Example with advanced options:
```json5
"model_aliases": {
  "coder": {
    "models": ["zai/glm-5.2", "ollama/llama3.2"],
    "timeout": 30,
    "max_fails": 3,
    "default_model": "zai/glm-5.2",
    "balanced_sticky_requests": true
  }
}
```

### Timeouts and Cooldowns

Meept distinguishes three cooldown layers when a provider request fails
(throttling, transport timeouts, quota). They key differently and clear
differently:

**Endpoint shared fate.** When a model fails with a throttling error (a
429 without quota signals) or a transport timeout (deadline exceeded,
connection timeout), the whole base ENDPOINT cools down — not just the one
model. The endpoint identity is the URL host plus the credential
fingerprint, so `openai/gpt-4.1 (medium alias)` timing out also skips
`openai/gpt-4.1-mini (thinkhard alias)` when both use the same host and
API key. Models that share a host but use different credentials do NOT
share fate: `xai` (API key) and `xai-oauth` (subscription) hit the same
`api.x.ai` host but stay independently usable, and two runtimes that
happen to live on one machine (`gala-mlx`, `gala-llama`) never block each
other. The block lasts the alias's `timeout` base (or the 30s default)
and clears lazily after expiry plus a successful call. When every model
an alias could serve is endpoint-blocked, resolution fails with
`all models in alias are endpoint-blocked` — a distinct error from the
quota all-blocked error.

**Alias-level timeout (opt-in only).** An alias that explicitly declares
`timeout:` also arms an ALIAS-level block after `max_fails` CONSECUTIVE
failures of the SAME member model — alternating failures of different
members never count. Each additional armed block doubles the wait
(60s → 120s → 240s …), capped at 4× the alias's `timeout` base. An alias
without an explicit `timeout:` never gets this alias-level block; member
and endpoint blocks carry the load instead. A successful call resets the
streak and releases the block.

**Precedence.** Quota blocks (structured quota errors with reset windows)
outrank endpoint blocks, which outrank the alias-level timeout block. A
candidate that is both quota- and endpoint-blocked surfaces as
quota-blocked; endpoint checks run second; the alias block excludes every
member last.

**Relation to `max_concurrency`.** Provider/model `max_concurrency`
(model table above) bounds how many requests may run in parallel against
one model — it gates the request slot. It does not take part in failure
cooldowns: cooldown duration always comes from the alias `timeout` base
(or the 30s default), never from `max_concurrency`.

## Budget Configuration

For comprehensive budget documentation, see [Token Budgets Configuration](token-budgets.md).

Budgets are **off unless enabled**: `meept.json5` is the single source of truth for budget values, and `llm.budget.enabled` is the one global switch. When it is `false` (the default) nothing is enforced - not the LLM limits, not the rate limit, not the hierarchical task budget (`agent.budget`). Defaults are the disabled posture (every limit `0` = unlimited).

Quick reference (`~/.meept/meept.json5`):

```json5
{
  "llm": {
    "budget": {
      "enabled": true,                   // THE global switch (default false)
      "hourly_token_limit": 100000,      // Tokens per sliding hour (0 = unlimited)
      "daily_token_limit": 1000000,      // Tokens per UTC day (0 = unlimited)
      "daily_cost_limit": 10.0,          // Max USD per day (0 = no limit)
      "hourly_cost_limit": 2.0,          // Max USD per hour (0 = no limit)
      "rate_limit_rpm": 30,              // Max requests per minute (0 = unlimited)
      "aggressiveness": 0.5,             // 0.0-1.0 usage factor
      "per_task_token_limit": 50000,     // Cap per single task (0 = no cap)
      "per_session_token_limit": 100000, // Cap per session (0 = no cap)
    }
  }
}
```

### Budget Options

| Field | Description | Default |
|-------|-------------|---------|
| `enabled` | THE global budget switch. `false` = no budget enforced anywhere. | `false` |
| `hourly_token_limit` | Maximum tokens in sliding 1-hour window | `0` (unlimited) |
| `daily_token_limit` | Maximum tokens per UTC day | `0` (unlimited) |
| `daily_cost_limit` | Maximum USD cost per UTC day | `0` (unlimited) |
| `hourly_cost_limit` | Maximum USD cost per sliding hour | `0` (unlimited) |
| `rate_limit_rpm` | Maximum requests per minute | `0` (unlimited) |
| `aggressiveness` | Budget usage factor (0.0-1.0) | `0.5` |
| `per_task_token_limit` | Token cap per individual task | `0` (no cap) |
| `per_session_token_limit` | Token cap per conversation session | `0` (no cap) |

**Note:** budgets are enforced only when `enabled` is `true`. While it is `false`, limits load but are inert. With `enabled: true`, a limit of `0` still means unlimited for that specific limit. The hierarchical `agent.budget` requires `llm.budget.enabled` **and** a positive `agent.budget.total`.

### Token Budget Enforcement

With the switch on, the budget system:
- Tracks token usage across all providers and models
- Enforces hourly and daily token limits
- Enforces hourly and daily dollar cost limits (requires model pricing)
- Blocks requests when limits are exceeded with `BudgetExceededError`
- Uses aggressiveness setting to apply safety margin (default 75% of configured limits)
- Implements per-task and per-session caps for isolation

See [Token Budgets Configuration](token-budgets.md) for detailed examples and troubleshooting.

## Model Broker Configuration

Advanced broker settings for model selection and fallback:

```toml
[llm.broker]
max_error_rate = 0.10        # Maximum error rate before fallback
max_p95_latency_ms = 30000   # Maximum P95 latency
fallback_enabled = true      # Enable automatic fallback
```

## Semantic Response Cache Configuration (`llm.cache.semantic`)

The semantic tier is a second-chance lookup strictly BEHIND the exact-key
response cache (`llm.cache`): exact miss -> embed the prompt -> serve the
closest stored answer when cosine clears the threshold, before the budget
gate. **Ships ENABLED by default** (owner ruling on audit finding P4,
2026-11-27; opt-out below). Why default-on is safe: the lookup runs only
inside the exact-key cache gate (so with the shipped
`llm.cache.enabled=false` the path never executes), and with no embedder
configured (empty `embedder_alias`, `memory.embeddings.enabled=false`)
the daemon logs one Warn and degrades to exact-only — a structurally
dead cache, never an error, never a boot failure.

```json5
llm: {
  cache: {
    semantic: {
      enabled: true,           // default TRUE (opt-out: set false)
      threshold: 0.95,         // cosine floor (R0 research addendum)
      max_entries: 1024,       // vector store bound (LRU eviction)
      ttl_min: 0,              // 0 mirrors llm.cache.default_ttl_min
      embedder_alias: "",      // alias or "provider/model-id"; "" = memory-stack embedder
      verify_floor: 0          // 0 disables the two-stage verify band
    }
  }
}
```

Accepted contracts (owner ruling P4):

- **Who may read:** only the chat-completion paths (client.go
  `semanticLookupBehindMiss`, internal/llm/client.go:536) serve from the
  tier, and only after the exact-key miss. The context-warm path never
  writes it (zero-side-effects rule, internal/llm/AGENTS.md).
- **Who may never be served:** any response carrying tool calls is a
  hard exemption — never stored (semantic_cache.go:293) and never served
  (client.go:556, semantic_cache.go:217/:276). The tool call IS the
  answer; serving one semantically would replace the whole turn with the
  tool never running.
- **Verify-floor band:** with `verify_floor` set below `threshold`,
  candidates scoring in [verify_floor, threshold) get a stage-2 re-embed
  and direct-cosine check; any failure degrades to a miss. Band selection
  is deterministic (score desc, key asc). Values at/above threshold clamp
  to 0 (disabled) at the load boundary.
- **Degradation:** any embedder failure (boot-time resolution or
  runtime) falls back to exact-only silently — no error, no parked turn.
- **Opt-out:** `enabled: false` keeps the tier's code path structurally
  unreachable (byte-identical responses). An absent key means ON; Load
  unmarshals onto the default config (turn_watchdog/quota_retry
  mechanism), pinned by TestSemanticCacheAbsentKeyDefaultsOn and
  TestSemanticCacheExplicitFalseSurvivesLoad.

Daemon wiring: internal/daemon/semantic_cache_wiring.go. Package
invariants: internal/llm/AGENTS.md ("Serving tiers, semantic cache, and
TTFT").

## Quota Retry Configuration

Behavior when a provider returns a quota/usage-limit error (429 with a
quota shape, or 402). Meept blocks the affected credential, rotates to
other alias candidates, and waits out the reset window instead of failing
tasks. Retry-on-billing is the default posture: a mid-window top-up
resumes queued work.

```json5
llm: {
  quota_retry: {
    enabled: true,              // master switch (default true)
    max_wait: "24h",            // upper bound on any wait/block/defer
    default_estimate: "1h",     // assumed reset horizon when unknown
    defer_check_interval: "10m" // re-check cadence for deferred work
  }
}
```

Notes:
- Defaults are 24h / 1h / 10m; non-positive values revert to defaults.
- Reset times come only from structured body fields or rate-limit headers
  (never guessed from message text). Unknown reset times use
  `default_estimate`.
- Quota blocks are in-memory; a platform restart re-probes providers.
- See `docs/workflows/quota-resilience.md` for the full behavior.

## Failure Policy Configuration

Long-horizon retry scheduling when a provider request fails (throttling,
quota exhaustion, server errors). Meept backs off exponentially from the
class base, polls hourly once the steps reach the floor, and gives up at
the horizon — the turn then fails with a clear user-facing error and the
queue/goal-loop applies its own retry policy.

```json5
llm: {
  failure_policy: {
    horizon: "24h",              // give-up cap: retry only until now+horizon
    base_throttle: "30s",        // first-retry delay for 429 throttle (also 5xx fallback base)
    base_quota_402_extra: "5m",  // added to base_throttle for 402 quota errors
    poll_floor: "1h",            // polling floor once exponential steps exceed it
    short_retries: 3,            // bounded immediate-retry budget for 5xx in client loops
    pacing: {
      enabled: true,             // adaptive outbound pacing (default on; disable to opt out)
      target_429_per_hour: 1,    // tolerated throttle-429 rate per provider/hour
      min_interval: "1s",        // shortest gap between requests to one provider
      max_interval: "30s"        // ceiling on the learned pacing gap
    }
  }
}
```

| Key | Type | Default | Meaning |
|-----|------|---------|---------|
| `horizon` | duration | `24h` | Give-up cap. A failing model is retried only until `now + horizon`; past it the turn fails (the queue applies its own retry policy). Zero/negative reverts to the default. |
| `base_throttle` | duration | `30s` | First-retry delay for provider-load throttling (429 without a quota signal) and the fallback base for all other failure classes. |
| `base_quota_402_extra` | duration | `5m` | Added to `base_throttle` for payment-required (402) quota errors — 402 waits start minutes longer than the equivalent 429 path. |
| `poll_floor` | duration | `1h` | Polling floor: once an exponential step would exceed it, every subsequent step is exactly this long (no jitter — polling stays on the hour mark). |
| `short_retries` | int | `3` | Bounded immediate-retry budget for server errors (5xx) in the client retry loops. |
| `pacing.enabled` | bool | `true` | Adaptive pacing below a provider's effective rate-limit ceiling (learned from rate-limit metrics). On by default; set `false` to disable. |
| `pacing.target_429_per_hour` | int | `1` | Tolerated throttle-429 rate per provider per hour: while the observed hourly rate-limit count from the metrics store exceeds this, the enforced gap is held at `min_interval`. Zero/negative reverts to the default. |
| `pacing.min_interval` | duration | `1s` | Shortest gap between outbound requests to a single provider while pacing. |
| `pacing.max_interval` | duration | `30s` | Ceiling on the learned pacing gap. |

Notes:
- Retry schedules honor a provider-specified `Retry-After` (all RFC 7231
  forms: delta-seconds, IMF-fixdate, RFC850, asctime) and the
  Anthropic/Codex reset headers, but never wait past `horizon`.
- The give-up boundary is a schedule question only: when the horizon is
  reached the turn is surfaced as failed; it is not silently dropped.

When to enable pacing: pacing is ON by default. Most providers signal
throttling with a `Retry-After` header or quota-shaped body, and the retry
policy above handles them; pacing stays quiet unless a provider actually
sheds load. A few providers shed load with bare 429s — no `Retry-After`, no
quota signal — so every request costs a retry slot before backing off. If a
provider's metrics (`docs/workflows/metrics.md`, rate-limit events) show a
steady trickle of such bare 429s, keep pacing enabled: meept then stretches
the gap between outbound requests to that provider (never beyond
`max_interval`, never blocking a request outright) to stay under the
observed ceiling instead of reacting after each rejection. Set
`pacing.enabled = false` to restore the unpaced pass-through.

## Adaptive Timeout Configuration

Dynamic timeout calculation based on request characteristics:

```toml
[llm.adaptive_timeout]
enabled = true                    # Enable adaptive timeouts
stddev_multiplier = 3.0          # Multiplier for standard deviation
stddev_token_rate_timeout = true # Include token rate in timeout calculation
min_timeout_seconds = 10         # Minimum timeout
max_timeout_seconds = 300        # Maximum timeout
warmup_requests = 20             # Requests before adaptive mode
```

## Context Firewall Configuration

Context management and summarization settings:

```toml
[llm.context_firewall]
enabled = true                    # Enable context firewall
max_context_tokens = 32000       # Maximum context tokens
summarization_threshold = 0.75   # Threshold for auto-summarization
summarization_model = "small"    # Model for summarization
```

### Refusal supervisor

The `refusal_supervisor` block in `meept.json5` arms an opt-in judge lane
that inspects near-boundary replies and can disclose, retry, or escalate.
Fields: `enabled` (default false), `model` (judge; empty = classifier
lane), `timeout_ms` (1500), `retry_budget` (1), `actions` (default
`["disclose"]`), `sanitize_model`, `sanitize_target`. Full field table,
validation rules, and S1-S9 e2e scenarios:
[refusal-supervisor workflow](../workflows/refusal-supervisor.md).

## Context Discovery Configuration

Providers expose true model context lengths on their own endpoints (the
built-in catalog and bundled `config/models.json5` only carry defaults).
Meept runs a background discovery syncer — modeled on the pricing syncer —
that fetches those values, persists them to a local SQLite database, and
fills blank config values from it. Discovery is **on by default**; set
`enabled: false` to opt out (no syncer is constructed, no network traffic,
no database writes).

```json5
llm: {
  context_discovery: {
    enabled: true,                 // master switch (default true)
    interval: "6h",                // re-sync cadence (default 6h)
    allow_context_override: true   // discovered values may replace built-in/bundled defaults
  }
}
```

| Key | Type | Default | Meaning |
|-----|------|---------|---------|
| `enabled` | bool | `true` | Turn discovery on. Off = zero network traffic and zero database writes. |
| `interval` | duration | `6h` | Re-sync cadence. Zero or negative reverts to the default (deliberately slow — the OpenRouter fetch shares the pricing sync's politeness budget). |
| `allow_context_override` | bool | `true` | Let a discovered value replace a non-explicit built-in/bundled default context limit. An explicit `context_limit` in the user's `models.json5` always wins regardless of this flag. |

**Precedence** (highest wins):

```
1. explicit user models.json5 value (always wins)
2. discovered metadata stored in the database
3. bundled/built-in default (config/models.json5 default or static catalog)
```

**Persistence and backfill:** discovered values are stored in
`$MEEPT_HOME/model_metadata.db` (SQLite table `model_metadata`, keyed by
`provider/model`). The daemon loads stored rows at boot even when `enabled`
is false, so values detected earlier survive restarts and provider outages.
A blank config value is backfilled at runtime from the database; the user's
`models.json5` file is never rewritten. The models settings surface
(`GET /api/v1/config/models/structured`) reports the effective
`context_limit` and its source (`config`, `discovered`, `catalog`,
`unknown`) per model, and the settings hub shows it in the provider rows.

**Provider exposure:**

| Provider | Exposes context length | Endpoint |
|----------|------------------------|----------|
| Ollama | yes | `/api/show` (per model) |
| LM Studio | yes | `/api/v0/models` (`max_context_length`) |
| llama.cpp (`local-models`) | yes | `/props` (one `n_ctx` per server, applied to all its models) |
| vLLM | yes | `/v1/models` (`max_model_len`) |
| llama-server | yes | `/v1/models` ids + `/props` (`n_ctx` per server) |
| OpenRouter | yes | `/api/v1/models` (`context_length`) |
| OpenAI | never | — (config/catalog stays the source) |
| Anthropic | never | — (config/catalog stays the source) |

Only providers configured in the effective `models.json5` are queried; an
unconfigured provider is skipped (no failed-request noise). Discovery
updates the resolver's model set, the display catalog (the TUI model
picker) and the database.

**Verifying it works:** watch the platform log for `Context discovery
enabled` (startup, includes `interval` and `allow_context_override`),
`context window updated` (per changed model, `from` → `to`), and
`context discovery: ...` warnings when a provider endpoint is
unreachable.

See [LM Studio (Local)](#lm-studio-local) for its discovery behavior
and [the LLM workflow page](../workflows/llm-management.md) for the
runtime story.

## Metrics Export (metrics.otlp)

Local metrics collection (`llm.metrics`, SQLite) is always on. The
top-level `metrics.otlp` section controls whether metrics LEAVE the host.
It is **off by default** (opt-in posture per `docs/agents/opt-in-defaults.md`).

```json5
metrics: {
  otlp: {
    enabled: false,                    // master switch (default false)
    endpoint: "http://localhost:4317", // OTLP receiver base URL
    interval: "30s",                   // batch export cadence
  }
}
```

| Key | Type | Default | Meaning |
|-----|------|---------|---------|
| `enabled` | bool | `false` | Turn export on. Off = no exporter constructed, no goroutines, no network traffic; boot logs exactly one Warn line. |
| `endpoint` | string | `http://localhost:4317` | OTLP receiver base URL. Batches POST to `<endpoint>/v1/metrics`. |
| `interval` | duration | `30s` | Batch export cadence. Zero/negative reverts to the default. |

When enabled, agent metrics (turns, tool calls, token usage,
self-improvement counters, analysis durations) are batched and shipped as
OTLP/HTTP JSON via stdlib `net/http` - no otel SDK dependency. Export is
best-effort: a failed batch is dropped and logged (one Warn per failure
streak), never blocking the agent loop, daemon boot, or shutdown. See
[the metrics workflow page](../workflows/metrics.md) for the full story.

Trace-level export (one distributed trace per chat turn with
`llm.call`/`tool.call` spans, to Jaeger/Tempo/Langfuse) is a separate
opt-in: see [llm tracing (`metrics.otlp_traces`)](../workflows/llm-tracing.md).

## Provider Examples

### Ollama (Local)

```json5
"ollama": {
  "api": "openai",
  "options": {
    "baseURL": "http://localhost:11434/v1"
  },
  "models": {
    "llama3.2": {
      "name": "llama3.2",
      "capabilities": ["code", "tool_use", "reasoning"],
      "input_cost": 0.0,
      "output_cost": 0.0,
      "context_limit": 128000,
      "max_output": 4096,
      "temperature": 0.7
    }
  }
}
```

### LM Studio (Local)

Serve a model from LM Studio's local API server (Developer tab → Start
Server, or the CLI):

```bash
lms server start
```

LM Studio listens on `http://localhost:1234` by default; its
OpenAI-compatible base URL is `http://localhost:1234/v1`. If you changed
the port (or the machine), override it with the provider's `baseURL`
option, exactly like Ollama:

```json5
"lmstudio": {
  "api": "openai",
  "options": {
    "baseURL": "http://localhost:1234/v1"
  },
  "models": {
    "qwen2.5-7b-instruct": {
      "name": "Qwen2.5 7B Instruct",
      "capabilities": ["code", "tool_use", "reasoning"],
      "input_cost": 0.0,
      "output_cost": 0.0,
      "max_output": 4096,
      "temperature": 0.7
    }
  }
}
```

The `models` key is the model id as LM Studio's loader reports it (see
`GET http://localhost:1234/v1/models`). It is usually the lowercased
identifier already, e.g. `qwen2.5-7b-instruct`; loaded models vary per
machine, so declare only the ones you pin for aliasing/costs.

**Discovery:** when no explicit entry exists, models are discovered from
the server itself — ids come from the OpenAI-compat list (`/v1/models`,
which carries NO context metadata), and context lengths come from LM
Studio's REST v0 layer (`/api/v0/models`). A loaded model's
`context_length` wins over the entry's `max_context_length`; models that
expose neither are registered with context `0`.

**Context length:** an explicit user `context_limit` in models.json5 always
wins; a discovered value (persisted in `$MEEPT_HOME/model_metadata.db`)
otherwise fills a blank config value and replaces built-in/catalog defaults —
see [Context Discovery Configuration](#context-discovery-configuration).

**Tools:** the endpoint advertises `tools` support (it accepts the
OpenAI wire format), but whether a specific loaded model can actually
produce tool calls depends on that model's JIT tool use — per-model
capability gating in models.json5 is your job.

### OpenRouter (External)

```json5
"openrouter": {
  "api": "openai",
  "options": {
    "baseURL": "https://openrouter.ai/api/v1",
    "apiKey": "${OPENROUTER_API_KEY}",
    "headers": {
      "HTTP-Referer": "https://github.com/your-project",
      "X-Title": "Meept"
    }
  },
  "models": {
    "claude-3-opus": {
      "name": "anthropic/claude-3-opus",
      "capabilities": ["completion", "reasoning", "extended_thinking"],
      "input_cost": 0.015,
      "output_cost": 0.075,
      "context_limit": 200000,
      "max_output": 4096
    }
  }
}
```

## Environment Variables

API keys are configured via environment variables:

```bash
export ZAI_API_KEY="your-api-key"
export OPENROUTER_API_KEY="your-key"
```

When a variable is not set in the daemon's process environment, the daemon
consults the executable env resolver script at `<meept home>/env` (invoked
with the variable name, value on stdout, 5s timeout). See
[docs/configuration/env-script.md](env-script.md) for the full resolution
chain and how to write pins.

## Model Resolution Process

1. **Capability matching**: Skills declare required capabilities
2. **Cost optimization**: Select cheapest model with required capabilities
3. **Availability check**: Skip disabled providers
4. **Fallback handling**: Use model aliases for high availability
5. **Budget enforcement**: Respect token limits and rate limits

## Multi-Agent Collaboration and Model Selection

The collaboration engine runs mixture-of-agents (MoA) patterns on top of the
model configuration. Three modes exist:

- `pair_programming`: two agents alternate turns in one workspace.
- `differential`: two independent branches solve the task; a differentiator
  agent synthesizes the best parts of both.
- `team_parallel`: a lead agent fans subtasks out to up to 8 specialists and
  synthesizes their partial results. Presets: `hyperplan` (5-critic plan
  review), `security_research` (3 hunters + 2 PoC engineers).

Each participant resolves its model through the standard chain: the agent's
frontmatter model, then capability matching, then `agents.default_model`.
Synthesis always runs on the lead (or differentiator) agent's resolved model.
Natural-language reassignment can pin it, for example "synthesize using
glm-4.7" (synthesis scope maps to the planner agent; see
`docs/concepts/multi-agent.md`, Model Reassignment).

## Runtime Lifecycle Management

Meept can automatically manage local LLM runtimes (spawn on startup, health monitoring, graceful shutdown). See [LLM Runtime Lifecycle Management](llm-lifecycle.md) for configuration details.

### Localhost requirement

A provider's `lifecycle` block is only activated when its `options.baseURL` host is a loopback address (`localhost`, `127.0.0.1`, `::1`, or `0:0:0:0:0:0:0:1`). Providers with any other host (private ranges like `192.168.*` or `10.*`, public hostnames, public IPs, or missing `baseURL`) are skipped at platform startup with a warning. This prevents the platform from spawning subprocesses against remote or untrusted endpoints.

### Agent-gated startup

A runtime is only spawned at platform startup when at least one of its provider's models is "in use" — referenced by an enabled agent's `model` field, one of the models.json5 slots (`model`, `small_model`, `classifier_model`, `summarizer_model`, `refusal_model`), or a `model_aliases` target. Runtimes with no in-use models are skipped with a debug log. Use `meept runtime status` to see the `would_start` verdict per provider.

### Shared process per port

Multiple providers (or multiple models within one provider) targeting the same `(runtime, host, port)` triplet share a single subprocess. The first provider registered for an endpoint wins the spawn command; later registrations merge their models into the existing process. See [LLM Runtime Lifecycle Management](llm-lifecycle.md) for the `model_paths` multi-model configuration.
