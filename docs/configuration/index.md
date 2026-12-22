# Configuration

Meept uses a flexible configuration system with TOML and JSON5 files to control all aspects of the platform.

## Configuration Files

Meept's primary configuration file is JSON5 (a legacy TOML fallback is supported for `meept.toml`):

| File | Format | Purpose | Location |
|------|--------|---------|----------|
| `meept.json5` | JSON5 | Platform settings, features, security, client rendering prefs (`rendering.ui_theme`, …) | `~/.meept/meept.json5` |
| `client.json5` | JSON5 | TUI/GUI client settings: keybindings, rendering, speech, theming | `~/.meept/client.json5` |
| `models.json5` | JSON5 | LLM providers, models, capabilities | `~/.meept/models.json5` |

## Quick Start

### 1. Create Configuration Directory

```bash
mkdir -p ~/.meept
```

### 2. Choose a Configuration Template

- **[Minimal](examples/minimal.md)** - Local Ollama only, basic features
- **[Production](examples/production.md)** - Multiple providers, enhanced security
- **[Advanced](examples/advanced.md)** - Full feature set, enterprise-ready

### 3. Copy Configuration Files

Copy your chosen template to:
- `~/.meept/meept.toml`
- `~/.meept/models.json5`

### 4. Set Environment Variables

```bash
export OPENROUTER_API_KEY="your-key"  # If using external providers
export MEEPT_WEB_SECRET="your-secret" # If enabling web interface
```

### 5. Start the Platform

```bash
go build -o bin/meept-daemon ./cmd/meept-daemon
./bin/meept-daemon -f
```

## Configuration Sections

### Core Configuration

- **[Platform](platform.md)** - Basic platform settings and logging
- **[Queue](queue.md)** - Job queue persistence and interactive-first scheduling window
- **[LLM](llm.md)** - Model providers, capabilities, and budget management
- **[Agents](agents.md)** - Multi-agent system configuration

### Feature Configuration

- **Memory** - Episodic, task, and personality memory settings
- **Security** - Input sanitization, command scanning, and permissions
- **Skills** - Local skill discovery and management
- **Self-Improve** - Automated code improvement system
- **[Plans](plans.md)** - Plan storage location (`plans.storage`), lifecycle, approval workflow, and task synthesis
- **Scheduler** - Background job scheduling
- **Workspace** - Git-backed task tracking
- **Speech-to-Text (STT)** - Client-side voice transcription for TUI and Flutter
  - `stt.enabled` - Enable/disable speech-to-text (default: `false`)
  - `stt.engine` - Transcription engine: `"whisper"`, `"parakeet"`, or `"native"` (default: `"whisper"`)
  - `stt.language` - Language code for transcription (default: `"en"`)
  - `stt.auto_send` - Send transcription immediately without review (default: `false`)
  - `stt.whisper.bin_path` - Path to whisper-cli binary (default: `"whisper-cli"`)
  - `stt.whisper.model_path` - Path to whisper model file (default: `~/.meept/models/ggml-base.en.bin`)
  - `stt.whisper.threads` - Number of threads for whisper (default: `4`)
  - `stt.parakeet.bin_path` - Path to parakeet CLI binary
  - `stt.parakeet.model_path` - Path to parakeet model file
  - `stt.recording.recorder_bin` - Audio recorder: `"ffmpeg"` or `"sox"` (default: `"ffmpeg"`)
  - `stt.recording.sample_rate` - Sample rate in Hz (default: `16000`)
  - `stt.recording.channels` - Audio channels (default: `1`)
  - `stt.recording.format` - Audio format: `"wav"`, `"flac"`, or `"ogg"` (default: `"wav"`)
  - See [Speech-to-Text](../workflows/speech-to-text.md) for full feature documentation

### Analytics

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `analytics.enabled` | bool | false | Enable analytics collection |
| `analytics.retention_days` | int | 90 | Days to retain analytics data |

### Registry Tool Timeout (`tools`)

Root `[tools]` section — distinct from `[agent.tools]` (agent-loop schema
and exposure knobs). The daemon arms the shared tool registry at boot
(`internal/daemon/components.go`), and `tools.Registry.Execute` wraps every
dispatched call in `context.WithTimeout` when the tool declares no
self-timeout of its own (`TimeoutMs() == 0`). MCP-proxied tools (dotted
`server.tool` names) are exempt — their stdio `CallTool` path already
carries its own read timeout. A registry budget expiry surfaces as the
normalized tool-error envelope with `ErrCode: "TOOL_TIMEOUT"` (typed
`tools.ErrToolTimeout`, classified by `errcls.IsTimeout`), never a raw
deadline error, so the agent loop sees "tool failed" instead of a hang.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `tools.default_timeout_secs` | int | 120 | Per-call timeout applied to tools without a self-declared budget; `0` disables the wrapper; negative is a validation error |
| `tools.timeouts` | map[string]int | `{}` | Per-tool overrides in seconds, keyed by exact tool name; a named entry overrides the default for that tool; `<= 0` values are validation errors |

### Strict Completion (`agent.completion_strict`)

HI-1 (plan 20261218-review-hardening): tasks with unreviewed, evidence-less
steps no longer auto-complete. Under the strict default a step terminalized
with no review flow (`unreviewed` stamp) and zero tool-issued evidence rows —
or a step whose review ended `needs_info` — parks its task at
`awaiting_approval` for the human approval surfaces (`task.approve` /
`task.reject`) instead of reaching `completed`; the registry job-count
auto-complete additionally requires every step row terminal AND evidence-
bearing. `false` restores the pre-HI-1 self-report behavior byte-identically
(rollback flag; see [Features](../features.md#strict-completion-agentcompletion_strict-default-true)).

**Review-disabled audit stamp (issue #293, reconciled per owner ruling
2026-12-21):** the review-disabled terminalization branch
(`agent.review.enabled=false` or no review manager) additionally persists a
`review_waived` stamp (`task_steps.review_waived` column, registry migration
33) recording that no review pipeline could have run for that step. The
stamp is an AUDIT record only — it does NOT exempt the step from either
strict gate (agent D1, registry D3): the owner explicitly chose option (b)
"keep the approval gate, surface as awaiting-approval" for review-disabled
deployments, so a waived, evidence-less step parks its task exactly like a
bare `unreviewed` step (e.g. a reviewer error inside a review-enabled
deployment).

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `agent.completion_strict` | bool | true | Block silent task completion on unreviewed, evidence-less steps (D1/D2/D3); `review_waived` is an audit stamp only and never exempts a step — review-disabled deployments park at awaiting_approval (issue #293(b) owner ruling); false = legacy behavior |

### Notifications

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `notifications.enabled` | bool | false | Enable desktop notifications |
| `notifications.retention` | int | 30 | Days to retain notification history |
| `notifications.security_channel` | string | `""` | Security-alert delivery channel. `""` = off; `"bot"` = NotificationBot/Telegram (`TriggerSecurityAlert`); `"push"` = bus `security.alert` via PushService. Unknown values are off. |

### Client Configuration (TUI + Flutter GUI)

Client config lives in `~/.meept/client.json5`. See `config/client.json5` in the repo for the full template with defaults. Key client-side options:

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `connection.transport` | string | `"auto"` | RPC, HTTP, or auto-detect |
| `connection.address` | string | `"~/.meept/meept.sock"` | Platform socket path or host:port |
| `gui.layout` | string | `"toptabs"` | Flutter GUI layout: `"toptabs"` (horizontal tab bar) or `"sidebar"` (left sidebar with session tree) |
| `vim.enabled` | bool | `false` | Vim keybindings in TUI |
| `chat.verbosity` | string | `"normal"` | Agent progress verbosity: `"quiet"`, `"normal"`, `"verbose"` |
| `session.auto_resume` | bool | `true` | Resume most recent session on startup |
| `ui.restore.tui` | bool | `true` | TUI re-opens on the view it closed on (set `false` to always start on chat) |
| `ui.restore.flutter` | bool | `true` | Flutter GUI re-opens on the route it closed on (set `false` to always start at `/`) |

The saved views themselves are NOT stored here: they live in `ui-state.json5`
(same directory), a machine-owned file written automatically by the clients
(issue #299 fix A — keeps view switching from rewriting the hand-edited
client.json5). Hand-edit `ui.last_view.tui` / `ui.last_view.flutter` there
only to force a startup view/route.

### Integration Configuration

- **Telegram** - Telegram bot interface
- **Web** - HTTP API server
- **MCP** - Model Context Protocol servers
- **Plugins** - External plugin system

## Configuration Hierarchy

Meept uses a priority-based configuration system:

1. **Command-line flags** (highest priority)
2. **Environment variables**
3. **User configuration** (`~/.meept/`)
4. **System defaults** (built into the binary)

## Configuration Validation

The platform validates configuration on startup:

- **Syntax checking** for TOML and JSON5
- **Semantic validation** of field values
- **Dependency checking** for enabled features
- **Path verification** for directories and files

## Dynamic Configuration

Some settings can be reloaded without restarting the platform:

- **LLM budget limits**
- **Skill configurations**
- **Memory settings**
- **Agent definitions**

## Best Practices

### Security

- Use environment variables for sensitive data
- Restrict file permissions on configuration directory
- Enable audit logging for production deployments
- Regularly review security settings

### Performance

- Set appropriate budget limits for your use case
- Enable caching for frequently accessed data
- Configure memory limits based on available resources
- Monitor token usage and adjust limits accordingly

### Maintenance

- Keep configuration files in version control
- Document configuration changes
- Regularly backup memory and configuration data
- Test configuration changes in a staging environment

## Troubleshooting

### Common Issues

- **Configuration syntax errors** - Check TOML/JSON5 syntax
- **Missing environment variables** - Verify all required variables are set
- **Permission errors** - Ensure platform user can access configuration files
- **Feature dependencies** - Some features require others to be enabled

### Debug Mode

Enable debug logging to diagnose configuration issues:

```toml
[daemon]
log_level = "DEBUG"
```

### Configuration Testing

Test your configuration with:

```bash
# Check configuration syntax
./bin/meept-daemon --check-config

# Test basic functionality
./bin/meept status
```

## Reference

- [Configuration Template](../config/meept.toml) - Full configuration template
- [Models Template](../config/models.json5) - LLM models template
- [API Documentation](../api/) - Programmatic configuration options
