# Troubleshooting

Common issues and their solutions.

## Platform Won't Start

### "models.json5 not found or invalid"

Meept requires a valid `models.json5` to start. Copy the template and add your provider:

```bash
cp config/models.json5 ~/.meept/models.json5
# Edit to add your API key or Ollama endpoint
```

### "model file not found" at daemon start

A lifecycle endpoint declares model weights that are not on disk. Check
what is missing and fetch the meept catalog:

```bash
make deps-models-status    # present/missing per model
make deps-models           # interactive download (path + model set)
```

Weights live under `MEEPT_MODELS_DIR` (default `~/.meept/models`). If your
weights live elsewhere (e.g. a mounted drive), export
`MEEPT_MODELS_DIR=/path/to/models` in your shell or `~/.meept/env` — no
config edit needed. `meept doctor` reports each model as present/missing
without starting anything.

### "address already in use"

A platform is already running. Kill it first:

```bash
# Find and kill the process
pkill meept-daemon

# Or remove the stale socket
rm ~/.meept/meept.sock
```

### "permission denied" on socket

```bash
# Remove stale socket and restart
rm -f ~/.meept/meept.sock
./bin/meept-daemon -f
```

## CLI Can't Connect

### "connection refused"

The platform isn't running. Start it first:

```bash
./bin/meept-daemon -f
```

### "socket not found"

Check the socket path in your config:

```bash
# Default location
ls -la ~/.meept/meept.sock
```

## LLM Provider Issues

### "timeout" errors

- Check your network connection
- Verify the API endpoint URL in `models.json5`
- For Ollama, ensure it's running: `ollama list`
- Increase timeout: set `"default_timeout": 300` in `models.json5`

### "401 unauthorized"

- Verify your API key is set correctly
- Check that the environment variable is exported: `echo $OPENROUTER_API_KEY`
- For env var references in JSON5, use `"${VAR_NAME}"` syntax

### "model not found"

- Verify the model name matches exactly what the provider expects
- For Ollama, pull the model first: `ollama pull llama3.2`

## TUI Issues

### Blank screen or rendering issues

- Try a different terminal emulator
- Ensure your terminal supports 256 colors
- Run with `TERM=xterm-256color ./bin/meept chat`

### Slow response

- Check platform logs for slow LLM calls
- Try a faster model in `models.json5`
- Reduce `max_context_items` in `[memory.episodic]`

## Memory Issues

### "database locked"

Only one process can access the SQLite database at a time. Ensure only one platform is running.

### Memory not persisting

```bash
# Check memory database exists
ls -la ~/.meept/memory/

# Verify memory config
grep -A5 '\[memory\]' ~/.meept/meept.toml
```

## Build Issues

### "go: module ... not found"

```bash
go mod download
go mod tidy
```

### Build fails on macOS ARM

```bash
# Ensure Xcode command line tools are installed
xcode-select --install

# Then rebuild
make build
```

## Getting More Help

1. Run the platform in debug mode: `./bin/meept-daemon -f --log-level debug`
2. Check existing issues on [GitHub](https://github.com/bhodgens/meept/issues)
3. Enable audit logging in `[security]` to trace permission decisions

## Doctor: Diagnose and Repair

`meept doctor` runs health checks against the local install and, when the
the platform is reachable, merges in its `daemon.health` report.

```bash
# report-only diagnosis
meept doctor

# apply safe repairs only
meept doctor --fix
```

Checks performed:

| check | what it verifies |
|-------|------------------|
| pidfile | pidfile exists and points at a live process |
| socket-listening | unix socket has a live listener |
| data-dir-writable | state dir accepts writes |
| config-parse | config file is readable |
| disk-free | at least 200MB free on the state filesystem (warn below threshold) |
| models:* | each lifecycle model path present/missing (`models:<provider>`; warn when missing) |
| reasoning:* | reasoning wire form of each local reasoning-capable endpoint (`reasoning:<provider>`): ok = separate reasoning channel; warn = inline `<think>` tags or untagged reasoning in content; down endpoints are reported as skipped, never failures |
| orphan-children | meept child processes re-parented to init after a crash |
| daemon-health | included when the platform is reachable (`daemon.health` RPC) |

### Safe repairs (--fix)

`--fix` performs **only** these repairs; everything else is report-only:

- remove a stale pidfile (points at a dead process)
- remove a stale socket file (file exists but no listener)
- SIGTERM orphaned runtime processes (a configured runtime whose parent is init,
  `ppid == 1`)

### status --json health block

When the platform is reachable, `meept status --json` includes a `health`
block with per-check results, version and uptime.

### Graceful shutdown

```bash
# default drain timeout of 30s for running jobs
meept daemon stop
```

Or via RPC: `daemon.shutdown {"drain_timeout_s": 60}` stops accepting new
jobs, drains running jobs up to the timeout, closes listeners and exits.

### Orphan sweep on startup

A local LLM runtime is a direct child of the platform process, in its own
process group. When the platform dies hard (SIGKILL, panic, session teardown)
the runtime is re-parented to init and keeps running with its model loaded and
the endpoint port held — macOS has no parent-death signal, and the ownership
rule refuses to let a later boot stop a runtime another instance spawned.

On boot, before starting its own runtimes, the platform reaps those leftovers:
for every endpoint configured with `auto_stop_on_exit: true`, a process whose
parent is init (`ppid == 1`) and whose command line matches that endpoint's
`spawn_command` is SIGTERMed, then SIGKILLed after 2 seconds. Endpoints with
`auto_stop_on_exit: false` are left alone. Windows is not supported by this
sweep (no `ps`), so the scan finds no candidates there.

Check the platform log for `orphan sweep` lines to see what was reaped:

```bash
grep "orphan sweep" ~/.meept/logs/*.log
```
