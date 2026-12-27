# First Run

What happens during your first Meept session and how to verify everything is working.

## Platform Startup Sequence

When you run `./bin/meept-daemon -f`, the platform initializes in this order:

1. **Config loading** — Reads `~/.meept/meept.json5` (JSON5 preferred; legacy `meept.toml` fallback) and `~/.meept/models.json5`
2. **Component registry** — Registers all internal components
3. **RPC server** — Opens Unix socket at `~/.meept/meept.sock`
4. **Message bus** — Starts pub/sub system
5. **Agent registry** — Registers the bundled agents (28: executors, reviewers, dispatcher)
6. **Tool registry** — Registers all built-in tools
7. **Memory system** — Opens SQLite database, loads existing memories
8. **Scheduler** — Loads scheduled jobs (if enabled)
9. **Ready** — Platform accepts connections

## Verifying the Platform Status

```bash
# Check platform status
./bin/meept status
```

Expected output (abridged — counts vary by build and config):

```
meept daemon status
===================

  Status:     running
  PID:        12345
  Uptime:     02m 15s
  LLM Model:  <configured model>

token budget
------------
  Used:       0 (no limit)

rpc server
----------
  Methods:    313 registered
  Bus Subs:   165

health
------
  overall:    true
  uptime:     135s
  version:    0.2.0-go
```

The `Cost:` line appears only when a token budget is configured.

## First Chat Session

When you start `./bin/meept chat`, the TUI opens with:

- **Main area** — Chat messages with markdown rendering
- **Input bar** — Type messages and press `Enter` to send
- **Sidebar** — Agent activity panel (toggle from the command palette: `Ctrl+X`, then `y`)

### First Message Flow

```
You: "Hello, what can you do?"
  → RPC request to platform
  → Message bus publishes chat.request
  → Dispatcher agent receives message
  → Dispatcher calls platform_agents to discover capabilities
  → Dispatcher responds with capability summary
  → Response delivered back through RPC
```

## Key Verification Checks

### 1. Agent Discovery Works

```
You: "What agents are available?"
```

The dispatcher should query `platform_agents` and list all registered agents with their purposes.

### 2. Tool Execution Works

```
You: "Read the file config/meept.json5"
```

This should be routed to the coder agent, which uses `file_read` to display the file.

### 3. Memory Storage Works

```
You: "Remember that my preferred language is Go"
```

Then in a new session:

```
You: "What is my preferred programming language?"
```

The agent should recall the stored preference.

### 4. Task Routing Works

```
You: "Create a task to refactor the auth module"
```

The planner agent creates a task with steps. Check with `./bin/meept jobs`.

## TUI Keybindings

| Key | Action |
|-----|--------|
| `Enter` | Send message |
| `Ctrl+X` | Open the command palette (views, sidebar, new session, rename) |
| `Ctrl+P` | Open the fuzzy finder |
| `Ctrl+S` | Toggle steer mode while an agent is active; otherwise open the sessions view |
| `Ctrl+T` | Toggle text-to-speech |
| `Ctrl+M` | Toggle markdown rendering |
| `Ctrl+V` | Cycle verbosity level |
| `Ctrl+C` | Quit (press twice; the first press copies a text selection when one exists) |

## Log Files

If something isn't working, check the logs:

```bash
# Platform logs (stdout in foreground mode)
# Or check the log file
ls ~/.meept/meept.log
```

## Next Steps

- [Troubleshooting](troubleshooting.md) — Common issues and fixes
- [Configuration](../configuration/index.md) — Customize agents, memory, and security
- [Concepts](../concepts/index.md) — Deep dive into architecture
