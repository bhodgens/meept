# Quick Start

Get Meept installed, configured, and chatting in about 5 minutes.

## Step 1: Install

### Option A: release binary (no `make`)

Download a release archive for your platform and verify it (see
[setup: release artifacts](../workflows/setup.md#release-artifacts-and-make-less-install)
for the exact file names and the `cosign verify-blob` recipe):

```bash
# release archives are named meept_<version>_<os>_<arch>.tar.gz
tar xzf meept_<version>_darwin_arm64.tar.gz
sudo install -m 0755 meept meept-daemon meept-lite /usr/local/bin/
```

Archives ship for Linux (amd64, arm64) and macOS (arm64). The CI release
workflow is new; if no release is published yet, use Option B.

### Option B: build from source

```bash
git clone https://github.com/bhodgens/meept.git
cd meept
make build-daemon build-cli     # headless binaries in bin/ (no Flutter needed)
make install-cli                # optional: installs to ~/go/bin and bootstraps ~/.meept
```

## Step 2: Run the setup wizard

```bash
meept setup          # sourced build: ./bin/meept setup
```

The wizard configures everything and ends with a live one-token model probe:

1. **role** — `local` (single machine), `server` (daemon as a user service),
   or `client` (connect to another instance).
2. **model source** — local llama.cpp (recommended: `lfm-8b-gguf`, about
   5.2 gb), local MLX on Apple Silicon (about 4.5 gb), a manual endpoint
   (base URL + model id, transport `openai-compatible` default or
   `anthropic-compatible`, optional API key), or a cloud provider. The
   wizard can install the pinned llama.cpp runtime and pull the weights
   after you confirm the download.
3. **credentials** — for a cloud provider (or optionally a manual endpoint),
   a masked API key stored in `~/.meept/credentials.json` (mode 0600). The
   key is never echoed.
4. **exposure** — loopback only by default; the screen also offers
   "connect to a cloud instance at hosted.meept.dev".
5. **service** — server role only: install the daemon as a user-level service.
6. **review and apply** — a plan preview (secrets shown as `***`), confirm,
   apply, verify.

Re-run any part later without going through the whole wizard:

```bash
meept setup status
meept setup models
meept setup provider
meept setup credentials
meept setup security
meept setup service
meept setup verify
```

Non-interactive (scripts, servers):

```bash
meept setup --non-interactive --role local \
  --model-source cloud --provider openai \
  --provider-env OPENAI_API_KEY --yes --json
```

For raw config editing, `meept config models` is the interactive power editor
for `~/.meept/models.json5`, and `meept config` edits every config file.

## Step 3: Start the daemon

```bash
meept-daemon -f                 # foreground, log output on stdout
# or, if setup installed the service:
meept-daemon service status
```

The daemon is ready when the log prints `msg="daemon: running"`.

## Step 4: Chat

```bash
meept chat                      # interactive TUI
meept chat "What tools do you have available?"
```

Try routing and scheduling:

```bash
meept chat "List all files in the current directory"      # -> coder agent
meept chat "Research SQLite vs PostgreSQL tradeoffs"       # -> analyst agent
meept chat "Set a reminder to check build status in 5 minutes"
```

In the TUI, `Ctrl+X` opens the command palette; press `y` there to toggle the
agent activity sidebar.

## Common commands

| Command | What it does |
|---------|--------------|
| `meept status` | Check daemon health and uptime |
| `meept doctor` | Diagnose the install (config, models, sockets, services) |
| `meept setup verify` | Live model probe plus setup checks |
| `meept chat` | Interactive TUI chat |
| `meept memory "topic"` | Search stored memories |
| `meept sessions list` | List conversation sessions |

Source-tree builds run the same commands as `./bin/meept ...`.

## Next Steps

- [First Run](first-run.md) — What to expect and how to verify everything works
- [Setup workflow](../workflows/setup.md) — Wizard, sections, the setup HTTP API, and remote/hosted planning
- [Configuration](../configuration/index.md) — Customize agents, memory, and security
- [Concepts](../concepts/index.md) — Understand the architecture

## Optional: Using the Flutter GUI

Meept includes a Flutter GUI for macOS, Linux, and Windows.

### Prerequisites

- [Flutter SDK](https://docs.flutter.dev/get-started/install) (3.0+)
- macOS: Xcode command line tools
- Linux: GTK development libraries
- Windows: Visual Studio Build Tools

### Build and Run

```bash
cd ui/flutter_ui

flutter pub get
flutter run            # development mode
flutter build macos    # or linux / windows
```

### First run

After pairing (automatic from `~/.meept/dev_key` on desktop, or the one-time
code the daemon prints for distribution builds), the app asks the daemon for
setup status. An instance with incomplete setup opens the settings `setup`
section: pick a model source, enter a credential (send-only, never shown
again), preview the plan, apply, and verify.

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
