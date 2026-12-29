# Quick Start

Get Meept running and chatting in under 5 minutes.

## Step 1: Start the Platform

```bash
# Start platform in foreground (you'll see log output)
./bin/meept-daemon -f
```

Expected output (abridged):

```
2026/12/27 13:14:03 INFO daemon starting version="e1ac6b4b9 (commit: e1ac6b4b9, built: 2026-12-27T08:58:19Z)"
...
time=2026-12-27T13:14:05.123-07:00 level=INFO msg="daemon: running" socket=/Users/you/.meept/meept.sock pid=12345
```

The first line uses plain `log` format. Component lines use structured `time=`,
`level=`, and `msg=` fields. The platform is ready when the
`msg="daemon: running"` line appears.

## Step 2: Open a New Terminal and Chat

```bash
# Start interactive TUI
./bin/meept chat
```

Or send a single message:

```bash
./bin/meept chat "What tools do you have available?"
```

## Step 3: Try Agent Routing

Ask something that requires a specialist:

```bash
./bin/meept chat "List all files in the current directory"
```

The dispatcher will route this to the `coder` agent, which has file system tools.

```bash
./bin/meept chat "Research the pros and cons of using SQLite vs PostgreSQL"
```

This gets routed to the `analyst` agent with web search capabilities.

## Step 4: Check Agent Activity

In the TUI, open the command palette (`Ctrl+X`) and press `y` to toggle the sidebar. You'll see:
- Active agents and their status
- Worker pool activity
- Recent task completions
- Memory access logs

## Step 5: Try Scheduling

```bash
./bin/meept chat "Set a reminder to check build status in 5 minutes"
```

The scheduler agent creates a cron job that fires a reminder through the message bus.

## Common First Commands

| Command | What It Does |
|---------|-------------|
| `./bin/meept status` | Check platform health and uptime |
| `./bin/meept chat` | Interactive TUI chat |
| `./bin/meept chat "hello"` | Single message |
| `./bin/meept memory "topic"` | Search stored memories |
| `./bin/meept jobs` | List scheduled jobs |
| `./bin/meept sessions list` | List conversation sessions |

## Next Steps

- [First Run](first-run.md) — What to expect and how to verify everything works
- [Configuration](../configuration/index.md) — Customize your setup
- [Concepts](../concepts/index.md) — Understand how Meept works

## Optional: Using the Flutter GUI

Meept includes a cross-platform Flutter-based GUI for macOS, Linux, and Windows.

### Prerequisites

- [Flutter SDK](https://docs.flutter.dev/get-started/install) (3.0+)
- macOS: Xcode command line tools
- Linux: GTK development libraries
- Windows: Visual Studio Build Tools

### Build and Run

```bash
cd ui/flutter_ui

# Install dependencies
flutter pub get

# Run in development mode
flutter run

# Or build for your platform
flutter build macos    # macOS
flutter build linux    # Linux
flutter build windows  # Windows
```

### API Key Configuration

**Development (default):** desktop `make build-gui` and `make devbuild` are
keyless: the app auto-pairs from the local `~/.meept/dev_key` file
(provisioned automatically). Only the explicit web-dev targets embed the key.

**Distribution:** `make build-gui-dist` builds with NO embedded key. On
first launch the app shows a pairing gate: the daemon prints a one-time
code to its console, you enter it in the app, and the app receives and
stores the per-install key over a loopback-only exchange. Desktop apps on
the same machine auto-pair from `~/.meept/dev_key` when that file is
readable; web clients always pair explicitly. See
[flutter_gui.md](../workflows/flutter_gui.md).

Never distribute a dev build: explicit web-dev builds still ship your
machine's key and endpoint.

### Troubleshooting

**401 Unauthorized errors:** The API key is missing or incorrect. Check Settings.

**TLS handshake errors:** Ensure the platform is running with HTTPS enabled (default). The Flutter app requires HTTPS.

**Connection refused:** Verify the platform is running on port 8081 (default) in `~/.meept/menubar.json5`.

