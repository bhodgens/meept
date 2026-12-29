# LLM Runtime Lifecycle Management

Meept can automatically manage local LLM runtimes (llama.cpp or MLX), including spawning them on platform startup, monitoring their health, and gracefully shutting them down on exit.

## Configuration

Add a `lifecycle` section to your provider configuration in `config/models.json5`:

```json5
{
  "local": {
    "api": "openai",
    "options": { "baseURL": "http://127.0.0.1:8080/v1" },
    "lifecycle": {
      "runtime": "llama-cpp",
      "model_path": "~/models/lfm-code.Q8_0.gguf",
      "auto_start": true,
      "auto_stop_on_exit": true,
      "supervise": true,
      "pid_file": "~/.meept/run/llama.pid",
      "spawn_command": ["llama-server", "-m", "${MODEL_PATH}", "--port", "8080"],
      "spawn_timeout_seconds": 60,
      "health_check": {
        "endpoint": "/health",
        "interval_seconds": 10,
        "timeout_seconds": 5,
        "unhealthy_threshold": 3,
        "canary": {
          "enabled": true,
          "interval_seconds": 60,
          "timeout_seconds": 15,
          "threshold": 3,
          "prompt": "ping"
        }
      },
      "restart_policy": { "enabled": true }
    }
  }
}
```

## Configuration Options

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `runtime` | string | yes | Runtime type: `llama-cpp` or `mlx` |
| `model_path` | string | see note | Path to a single model file (supports `~` expansion). Required unless `model_paths` is set |
| `model_paths` | object | see note | Map of `modelKey` → model path, for multi-model servers sharing one subprocess. Required unless `model_path` is set |
| `auto_start` | bool | no | Auto-start on platform startup (default: false) |
| `auto_stop_on_exit` | bool | no | Stop on platform shutdown (default: true). Absent or `true` means the runtime is stopped by the shutdown path and reaped by the boot-time orphan sweep; only an explicit `false` leaves it running |
| `supervise` | bool | no | Spawn the runtime under the supervisor process, which terminates it when the platform dies hard (default: true). Only an explicit `false` opts out — see [Orphaned Runtimes](#orphaned-runtimes) |
| `pid_file` | string | yes | Path to PID file for process tracking |
| `spawn_command` | array | yes | Command and arguments to spawn the runtime |
| `spawn_timeout_seconds` | int | no | Health-wait budget for the runtime (default: 60). The wait charges the budget against the checker's completed-probe cadence, so a host that visibly starves the probe loop gets stalled time credited back — the effective wall time is at most 2x this value, and a runtime that answers `/health` after a long stall is still reported healthy |
| `health_check.endpoint` | string | no | Health check endpoint (default: /health) |
| `health_check.interval_seconds` | int | no | Health check polling interval (default: 10) |
| `health_check.timeout_seconds` | int | no | HTTP request timeout (default: 5) |
| `health_check.unhealthy_threshold` | int | no | Consecutive failures before marking unhealthy (default: 3) |
| `health_check.canary.enabled` | bool | no | Inference-canary probe (hang detection). Absent defaults to true iff the endpoint address is loopback and a lifecycle block exists; an explicit value always wins. See [Hang Detection](#hang-detection-canary) |
| `health_check.canary.interval_seconds` | int | no | Canary cadence (default: 60) |
| `health_check.canary.timeout_seconds` | int | no | Per-probe budget (default: 15) |
| `health_check.canary.threshold` | int | no | Consecutive canary failures => HUNG (default: 3) |
| `health_check.canary.prompt` | string | no | Fixed completion prompt (default: "ping") |

### Hang Detection (canary)

`/health` 200 does not prove the inference path works. With the canary
enabled, the health checker periodically issues a tiny completion
(`max_tokens: 1`) on its own HTTP client; consecutive failures while
`/health` keeps answering produce a distinct HUNG verdict, which drives
the auto-restart path below and publishes `runtime.health` bus events.
Full behavior, defaults, and the operator runbook live in
`docs/workflows/runtime-hang-watchdog.md`.

### `model_path` vs `model_paths`

- For single-model runtimes, use `model_path` (the legacy form). It is equivalent to `model_paths: { "default": <model_path> }`.
- For multi-model servers (e.g. MLX or llama.cpp serving several models on one port), use `model_paths`:

```json5
"lifecycle": {
  "runtime": "mlx",
  "model_paths": {
    "lfm-code":            "~/models/lfm-code-4bit",
    "lfm-thinking-claude": "~/models/lfm-thinking-claude-4bit"
  },
  "spawn_command": ["mlx_server", "--port", "8080", "--models", "${MODEL_PATHS_JSON}"]
}
```

At least one of the two fields is required. Setting both is allowed; `model_paths` takes precedence.

### Localhost requirement

The provider's `options.baseURL` must point at a loopback address (`localhost`, `127.0.0.1`, `::1`, `0:0:0:0:0:0:0:1`). Any other host is rejected at platform startup with a warning. This applies to all lifecycle-enabled providers regardless of `auto_start`.

## Variable Expansion

The `spawn_command` array supports these expansions:

| Variable | Expansion |
|----------|-----------|
| `${MODEL_PATH}` | First declared path (backward compat with single-model configs) |
| `${MODEL_PATHS}` | Space-separated list of all paths |
| `${MODEL_PATHS_JSON}` | JSON array string, e.g. `["/path/a","/path/b"]` |
| `${MODEL_PATH:<key>}` | Specific model's path (e.g. `${MODEL_PATH:lfm-code}`) |
| `${VAR_NAME}` | Any other `${VAR}` resolves from the environment |

Example:
```json5
"spawn_command": [
  "llama-server",
  "-m", "${MODEL_PATH}",
  "--port", "8080",
  "--threads", "${LLAMA_THREADS:-4}"
]
```

## Manual Management

Use the `meept runtime` CLI command for manual control:

```bash
# Check runtime status
meept runtime status [provider]

# Start runtime
meept runtime start [provider]

# Stop runtime
meept runtime stop [provider]

# Restart runtime
meept runtime restart [provider]
```

If no provider is specified, `local` is used by default.

## How It Works

1. **Platform Startup**: The platform scans all providers for `lifecycle` configurations. For each provider:
   - The `options.baseURL` host must be loopback (`localhost`, `127.0.0.1`, `::1`, `0:0:0:0:0:0:0:1`). Non-loopback providers are skipped with a warning.
   - The validated config is registered against an **endpoint key** of the form `<runtime>:<host>:<port>`. Multiple providers on the same endpoint key merge into a single shared subprocess (first spawn command wins; later providers contribute their model paths).
   - At least one of the provider's models must be in the platform-wide **in-use set** (referenced by an enabled agent, a model slot, or a model alias). Endpoints with no in-use models are skipped with a debug log.

2. **Health Monitoring**: A background health checker per endpoint polls the runtime's HTTP endpoint every N seconds. A 200 response alone is not enough: the checker also requires the process the platform spawned to be alive, so a foreign process that holds the endpoint port cannot make a dead runtime read as healthy. Health transitions fan out to every per-model log on the endpoint. If `restart_policy.enabled` is true, unhealthy transitions trigger an auto-restart (see [Auto-Restart Policy](#auto-restart-policy)).

3. **Per-Model Logging**: A structured JSON-line log is written per model at `~/.meept/logs/runtimes/<providerID>-<modelKey>.log`. Events: `register`, `spawn_attempt`, `spawn_success`, `spawn_failure`, `health_transition`, `restart_attempt`, `restart_success`, `restart_failed`, `stop`. Raw subprocess output goes to `~/.meept/logs/runtimes/<host>-<port>.process.log` with `out:`/`err:` line prefixes. Files rotate at 10 MB with one `.1` backup.

4. **PID File Management**: The runtime PID is stored in a file for cross-restart tracking. Under the supervisor (see [Orphaned Runtimes](#orphaned-runtimes)) the recorded pid is still the **runtime's**, not the wrapper's, so `meept runtime status`, `meept runtime stop`, and the orphan sweep all address the process that holds the model and the port. Stale PID files (from crashes) are automatically cleaned up on next startup. The `pid_file` of the first provider to register an endpoint wins; subsequent providers' `pid_file` values are ignored (debug log if they differ).

5. **Graceful Shutdown**: On platform exit, each endpoint (not each provider) whose config does not set `auto_stop_on_exit: false` receives a single SIGTERM, then SIGKILL if it doesn't exit within the timeout. Health checkers are stopped and per-model/per-process log files are closed.

## Duplicate-Spawn Guard

Before spawning, the runtime manager probes the endpoint address (`host:port`
from the provider's `options.baseURL`) when the `spawn_command` declares that
port. If something already accepts connections there, the spawn is refused with
an error naming the port and no PID file is written.

This is a hard failure rather than a warning because the child cannot bind, and
some runtimes do not exit when binding fails. `mlx_lm server` keeps running with
the model loaded and no socket (its loader thread is non-daemon), and the health
check cannot see the failure because the process that already holds the port
answers `/health`. The result is a runtime that reports healthy while serving
nothing and holding the model in memory.

A spawn command that never declares the endpoint port (a wrapper that binds
elsewhere, or a test harness) is never refused on that port's account.

## Orphaned Runtimes

**Self-termination is implemented.** A managed runtime is no longer a direct
child of the platform: the platform re-executes its own binary in a hidden
supervisor mode

```
meept-daemon --supervise-parent <platform pid> -- <spawn_command>
```

which spawns the runtime with exactly the configured `spawn_command`, in its own
process group, and supervises it:

- the runtime's pid is reported back to the platform over a pipe, so the
  `pid_file` names the **runtime** (never the wrapper) and the ownership token,
  `meept runtime status`, and the operator stop all keep addressing the process
  that holds the model and the port;
- the supervisor watches the platform with a parent-death pipe and a 2-second
  pid poll. When the platform disappears - including a hard kill (SIGKILL, a
  panic, a closed terminal that skips the signal path) - it terminates the
  runtime: SIGTERM to the runtime's process group, then SIGKILL if it has not
  exited within 10 seconds;
- it exits as soon as the runtime exits (or the platform dies), so no wrapper
  process is left behind, and it never binds the endpoint port.

Because the runtime keeps its own argv, the process table still shows the
configured `spawn_command`: the boot sweep below keeps matching it, and to
`lsof`/`pgrep` the runtime looks exactly as it did before.

Supervision is on by default, per endpoint. Set `supervise: false` next to
`auto_stop_on_exit` to spawn directly instead, with no wrapper process:

```json5
"lifecycle": {
  "runtime": "llama-cpp",
  "auto_stop_on_exit": true,   // stopped by the shutdown path
  "supervise": false,          // and NOT wrapped in a supervisor
  "spawn_command": ["llama-server", "-m", "${MODEL_PATH}", "--port", "8080"]
}
```

Runtimes the CLI spawns (`meept runtime start`) are deliberately **not**
supervised: that runtime is meant to outlive the CLI, so a supervisor bound to
the CLI's lifetime would kill it.

At boot, before starting its own runtimes, the platform still sweeps leftovers:
for every endpoint whose `auto_stop_on_exit` is `true` or absent, a process
whose parent is init (`ppid == 1`) and whose command line is exactly that
endpoint's `spawn_command` is stopped (SIGTERM to the process group, then
SIGKILL after a short grace period) and its PID file is removed. Only
`auto_stop_on_exit: false` is left alone: that setting asks the runtime to
outlive the platform. The shutdown path (`StopAll`) and this boot-time sweep
read the same flag, so an endpoint that omits the key is stopped with the
platform and reaped as an orphan when the platform died hard. The sweep now
catches what self-termination cannot: a runtime whose supervisor was itself
SIGKILLed, and runtimes left by a build older than this one.

`meept doctor` reports the same leftovers as its `orphan-children` check, and
`--fix` sends them SIGTERM. Windows is not supported by the sweep (no `ps`): the
scan produces no candidates there, so nothing is killed.

### Scratch-rig leftovers (e2e / bench harnesses)

The e2e and bench harnesses run daemons with their own `MEEPT_HOME` under the
OS temp dir (`${TMPDIR}/meept-e2e.*`, `meept-bench-async*`). A rig daemon that
dies hard leaves runtimes whose spawn records live in the RIG's run dir —
records no production-home sweep could ever read (2026-09-22 orphan audit: six
scratch runtimes leaked this way, each holding a full model in RAM). At boot
the platform also scans those rig run dirs and runs the same guarded
stale-record sweep over them, with a shorter age bound (30 minutes, vs 6 hours
for production records): a record is reaped only when its pid is alive,
re-parented to init, command-line-identical to the record, and the record is
older than the bound. A rig mid-run is untouched: its daemons own their
runtimes (`ppid != 1`) and young records fail the age gate.

Wrapper spawns match too: a spawn whose argv[0] is a wrapper (`/usr/bin/env`,
a shell) shows in `ps` as the EXEC'D program only — the router sidecar spawn
(`env VAR=... python3 script.py`) appears as `Python .../script.py`. When the
spawn's final token is a path, the sweep also accepts a process line that ends
with exactly that path.

## Troubleshooting

### Runtime fails to start

1. Check that the model file exists at `model_path`
2. Verify the `spawn_command` is correct (try running it manually)
3. Check platform logs for spawn errors

### Runtime marked unhealthy

1. Verify the health endpoint is accessible: `curl http://localhost:8080/health`
2. Check that the runtime process is still running: `meept runtime status`
3. Review runtime logs for crashes

### "refusing to spawn ... already has a listener"

Another process holds the endpoint port the `spawn_command` declares. Find it:

```bash
lsof -nP -iTCP:8080 -sTCP:LISTEN
```

Stop that process, or move this runtime to a free port — change both
`options.baseURL` and the `--port` argument in `spawn_command`. If the holder is
a runtime left over from an earlier crash, the next platform start reaps it
automatically (see [Orphaned Runtimes](#orphaned-runtimes)).

### PID file errors

If you see "PID file" errors after a crash:
```bash
# Remove stale PID file
rm ~/.meept/run/llama.pid

# Restart the runtime
meept runtime restart
```

## Auto-Restart Policy

When a runtime becomes unhealthy, Meept can automatically attempt to restart it:

```json5
"restart_policy": {
  "enabled": true,
  "max_attempts": 3,
  "cooldown_seconds": 30,
  "reset_after_seconds": 300
}
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `enabled` | bool | false | Enable automatic restart on unhealthy |
| `max_attempts` | int | 3 | Maximum restart attempts before giving up |
| `cooldown_seconds` | int | 30 | Minimum seconds between restart attempts |
| `reset_after_seconds` | int | 300 | Reset failure count after this many seconds of healthy operation |

When `enabled: true`, the health checker monitors the runtime and triggers a restart after `unhealthy_threshold` consecutive failures. After `max_attempts` failed restarts, it stops trying and logs an error. The failure counter resets after the runtime stays healthy for `reset_after_seconds`.

## HTTP API

Runtime management is available via the HTTP API when the platform is running:

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/v1/runtime/status` | Status of all managed runtimes |
| GET | `/api/v1/runtime/status/{provider}` | Status of a specific provider |
| POST | `/api/v1/runtime/start/{provider}` | Start a provider's runtime |
| POST | `/api/v1/runtime/stop/{provider}` | Stop a provider's runtime |
| POST | `/api/v1/runtime/restart/{provider}` | Restart a provider's runtime |

## RPC Methods

Runtime management is also available via RPC:

| Method | Parameters | Description |
|--------|------------|-------------|
| `runtime.status` | `{"provider": "local"}` (optional) | Get runtime status |
| `runtime.start` | `{"provider": "local"}` | Start a runtime |
| `runtime.stop` | `{"provider": "local"}` | Stop a runtime |
| `runtime.restart` | `{"provider": "local"}` | Restart a runtime |

## Platform Status

Runtime health information is included in the platform status response (`GET /api/v1/daemon/status`) under the `runtimes` key:

```json
{
  "running": true,
  "runtimes": {
    "local": {
      "running": true,
      "healthy": true,
      "pid": 12345,
      "runtime": "llama-cpp"
    }
  }
}
```

## Metrics

Runtime lifecycle events are recorded to the metrics subsystem:

| Metric | Description |
|--------|-------------|
| `runtime.healthy` | 1.0 if healthy, 0.0 if not (per provider) |
| `runtime.spawn.duration` | Time to spawn a runtime process |
| `runtime.spawn.success` | Count of successful spawns |
| `runtime.spawn.failure` | Count of failed spawns |
| `runtime.restart.attempts` | Restart attempt number |
| `runtime.restart.success` | Count of successful restarts |
| `runtime.restart.failure` | Count of failed restarts |

## MCP Server Configuration

MCP (Model Context Protocol) servers are configured separately from LLM runtimes, in `~/.meept/mcp_servers.json5`. Meept ships a default catalog of 23 preconfigured servers (8 enabled by default); see [tool routing: mcp default catalog](../workflows/tool-routing.md#mcp-default-catalog) for the full list and per-server enable/disable instructions.

The same `${VAR}` expansion used by `spawn_command` here in `llm-lifecycle.md` also applies to MCP server `env` maps, with one difference: MCP `${VAR}` placeholders are passed through to the subprocess environment at transport-creation time inside `Manager.StartServer`, not expanded by meept itself. Use `${VAR:-default}` to provide a fallback for unset vars.

## ACP Agent Configuration

ACP (Agent Client Protocol) clients are configured in the `[acp]` section of `meept.json5` / `meept.toml`. The section is **disabled by default**: nothing is spawned, and the catalog file is not read, until `enabled` is set to `true`.

| Field | Default | Description |
|-------|---------|-------------|
| `enabled` | `false` | Master kill switch. Off = zero ACP behavior. |
| `agents_file` | `~/.meept/acp_agents.json5` | JSON5 catalog of external ACP agents. |
| `dial_timeout` | `10` | Seconds to wait for the subprocess JSON-RPC handshake. |
| `call_timeout` | `120` | Seconds to wait for an ACP method call. |
| `max_agents` | `3` | Concurrent ACP subprocesses (1–32). |
| `permission_mode` | `"permissive"` | `"permissive"`, `"deny"`, `"decision"`, or `"human"`. `"decision"` gates each `session/requestPermission` through the decision model and fails closed: unavailable decider, error, `deny` answer, or confidence below `decision_threshold` all cancel the request. `"human"` pauses each request for a person to answer (allow/deny/always) over the pending-permission relay; an unanswered request cancels fail-closed after `relay_timeout`. |
| `decision_threshold` | `0.5` | Minimum confidence (range `(0, 1]`, required when `permission_mode = "decision"`) for the decider's `allow` answer to approve a permission request. Independent of `decision_gate_enabled` / `compaction.decision_*` — the `[acp]` section owns its own knobs. Ignored by the other modes. |
| `relay_timeout` | `120` | Seconds to wait for the human answer before the permission request is cancelled fail-closed. Must be > 0 when `permission_mode = "human"` or `decision_escalate_to_human = true`; ignored (any value accepted) otherwise. |
| `decision_escalate_to_human` | `false` | When `permission_mode = "decision"`, route every NON-allow outcome to the human relay instead of cancelling outright. Human timeout or an unwired relay still cancels (fail-closed preserved). Ignored by the other modes. |

The catalog template ships at `config/acp_agents.json5` (copied to `~/.meept/acp_agents.json5` on install). Each entry has its own `enabled` flag (also false by default), independent of `[acp] enabled`.

```toml
[acp]
enabled = false
agents_file = "~/.meept/acp_agents.json5"
dial_timeout = 10
call_timeout = 120
max_agents = 3
permission_mode = "permissive"
decision_threshold = 0.5
relay_timeout = 120
decision_escalate_to_human = false
```

## Supported Runtimes

### llama.cpp

```json5
{
  "runtime": "llama-cpp",
  "model_path": "~/models/lfm-code.Q8_0.gguf",
  "spawn_command": ["llama-server", "-m", "${MODEL_PATH}", "--port", "8080", "--cache-reuse", "256"]
}
```

#### KV cache: --cache-prompt is ON by default; --cache-reuse 256

llama-server keeps the previous request's KV cache and reuses the shared
prompt prefix positionally (`--cache-prompt` is default-on) -- it does NOT
rebuild the cache from scratch on every call. The shipped config additionally
passes `--cache-reuse 256` on both llama-server spawn entries: chunk-level KV
reuse with a 256-token minimum chunk, so runs of at least 256 cached tokens
that reappear mid-prompt are shifted into position instead of re-evaluated
(llama.cpp PR #9866; see `docs/research/20261031-llm-serving-tiers-findings.md`
Section 2). The daemon's session teardown (`POST /slots/0?action=erase` on
archive/idle/shutdown) bounds the reuse window -- the two are complementary.

#### Version floor: llama.cpp build >= 9660 (LFM2.5 tool calls)

meept requires **llama.cpp build >= 9660** (upstream release b9660, 2026-06-15). The
LFM2.5 native tool-call parser landed June 2026 (PRs #21242/#24071/#24178/#24234, final
fix #24667); older builds log `Chat format: Generic` and fall back to a generic JSON
grammar whose root also allows a `response` branch, so a tool-forcing prompt can legally
answer in prose instead of calling a tool. meept keeps its own build under the dependency
prefix (`$MEEPT_HOME/deps/llama.cpp`, `MEEPT_DEPS`/`LLAMA_CPP_PREFIX` in the Makefile), and
the daemon prepends the meept prefix bin dirs to PATH (`deps/llama.cpp/bin`, then
`deps/llama.cpp/build/bin`), so it wins over Homebrew.

```bash
make deps-llama-check    # verify the resolved llama-server (exits 1 below the floor)
make deps-llama          # build/install it into the prefix (skips if already current)
```
Restart the daemon afterwards so it re-reads PATH. `make deps` and `make install` both run
the check; `MEEPT_LLAMA_SKIP_CHECK=1` opts out, `MEEPT_LLAMA_REQUIRE=1` also fails when no
`llama-server` is found at all. Untagged `-dev` source builds (a `--depth 1` clone reports
`build 1`) pass only when a checkout at the prefix has a commit date on/after the floor;
`MEEPT_LLAMA_STRICT=1` refuses that evidence entirely.

### MLX (macOS)

```json5
{
  "runtime": "mlx",
  "model_path": "~/models/lfm-codemlx",
  "spawn_command": ["mlx_lm.server", "--model", "${MODEL_PATH}", "--port", "8080"]
}
```
