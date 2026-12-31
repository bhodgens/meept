# Models Setup (formerly Models CLI)

## Overview

The old `meept models` subcommand tree was removed in the config CLI cutover.
Model, provider, and credential setup now runs through `meept setup` — the
single setup surface backed by the setup engine (`internal/setup`) and its
HTTP API. `meept config models` remains the power editor for the models
section of `$MEEPT_HOME/models.json5`.

- Setup engine, HTTP API, and `meept setup` CLI reference:
  `docs/workflows/setup.md`.
- Interactive wizard screens: `docs/workflows/wizard.md`.
- Config editor command: `docs/reference/cli.md`.
- Stale command list removed: the `meept models` namespace no longer exists.

## User Stories

- As a user, I want to set up model providers without editing JSON config files
- As a user, I want to see what models are available for each model source
- As a user, I want to switch models quickly by re-running one setup section
- As a user, I want to manage API credentials securely (write-only, never echoed)
- As a user, I want the setup steps to be idempotent and verifiable

## Requirements

### Functional

1. **Model Source Catalog**: display local-llama, local-mlx, manual (any
   OpenAI-compatible or Anthropic Messages-compatible endpoint: base URL +
   model id + transport `openai` default or `anthropic`, optional API key),
   and cloud sources with size and recommended flags (from `setup.Catalog()`)
2. **Provider Selection**: cloud providers with auth kind and env var; manual
   endpoints take a base URL, model id, transport choice, and an optional API
   key; `api: "anthropic"` writes provider `api: "anthropic_messages"`
3. **Interactive Wizard**: bubbletea screens for role, model source, endpoint
   (manual), provider, credential (masked), exposure (including hosted.meept.dev),
   service, plan summary, apply, and verify
4. **Configuration Persistence**: save selections to `$MEEPT_HOME/models.json5`
   through `internal/configwrite` (comments and `${VAR}` preserved)
5. **Credential Management**: store API keys in `$MEEPT_HOME/credentials.json`
   (0600); never echo or log the key
6. **Sections and Flags**: `meept setup [status|models|provider|credentials|
   security|service|verify]` and non-interactive flags for automation
7. **HTTP API**: `/api/v1/setup/*` for GUI and hosted integration

### Non-Functional

1. **Security**: credential file 0600; write-only credential API; secrets
   redacted in plans, JSON output, audit records, and logs
2. **Idempotency**: re-running setup yields `noop` steps for completed work
3. **Verification**: `meept setup verify` runs doctor checks plus a one-token
   live model probe
4. **Discoverability**: `meept setup --help` lists sections and flags

## Design

### Provider Registry

Providers are defined in `internal/llm/provider_registry.go`:

```go
type ProviderDef struct {
    ID           string            // Canonical ID (e.g., "anthropic")
    Name         string            // Display name (e.g., "Anthropic")
    Transport    ProviderTransport // API protocol type
    AuthType     AuthType          // Authentication method
    APIKeyEnvVar string            // Environment variable name
    BaseURL      string            // API base URL
    DocURL       string            // Documentation URL
    Supports     []string          // Capabilities list
}
```

### Model Catalog

Models are defined in `internal/llm/models_catalog.go`; the setup-facing
catalog is `setup.Catalog()` (`internal/setup`):

```go
type ModelCatalogEntry struct {
    ModelID       string   // Model identifier
    Name          string   // Display name
    ProviderID    string   // Parent provider
    ContextWindow int      // Context size in tokens
    MaxOutput     int      // Max output tokens
    InputCost     float64  // $ per million input tokens
    OutputCost    float64  // $ per million output tokens
    Capabilities  []string // Model capabilities
}
```

### CLI Surface

| Command | Description |
|---------|-------------|
| `meept setup` | Interactive wizard (no section, terminal) or full non-interactive setup |
| `meept setup models` | Re-run the model/default-model section |
| `meept setup provider` | Configure the provider |
| `meept setup credentials` | Store a provider API key securely |
| `meept setup security` | Role and exposure (loopback/lan or cloud) |
| `meept setup service` | Install the daemon service |
| `meept setup status` | Show setup state and verify checks (no apply) |
| `meept setup verify` | Doctor checks + one-token model probe |
| `meept config models` | Power editor for the models config section |

Flags (`--non-interactive --yes --json --provider-env <VAR>` etc.) and the
JSON envelope are documented in `docs/workflows/setup.md`.

## Implementation

### File Structure

```
internal/setup/            # engine: Detect, BuildPlan, Apply, Verify, Catalog
internal/setup/wizard/     # bubbletea wizard behind `meept setup`
internal/configwrite/      # comment-preserving JSON5 edit (0600, .bak)
internal/llm/
  provider_registry.go     # Provider definitions
  models_catalog.go        # Model definitions
  credentials.go           # Credential storage
internal/comm/http/
  setup_handlers.go        # /api/v1/setup/{status,catalog,plan,apply,runs,verify}
  setup_credentials.go     # write-only credential endpoints
  setup_pairing.go         # device pairing + roster
cmd/meept/
  setup.go                 # `meept setup` command (wizard + non-interactive)
```

### Configuration Flow

1. User runs `meept setup` (or a section such as `meept setup models`)
2. Wizard / flags build `setup.Options` (role, model source, provider, model)
3. `Runner.Plan` builds a redacted plan; the user confirms (or `--yes`)
4. `Runner.Apply` writes `models.json5` via the config writer, stores any
   credential in the credential store, and records `setup.json5` state
5. `Runner.Verify` runs checks + a one-token model probe

### Credential Storage

Credentials stored in JSON format:

```json
{
  "anthropic": "sk-ant-...",
  "openai": "sk-..."
}
```

File permissions set to 0600 (owner read/write only). Resolution order is
credential store > provider env var (`${VAR}` in `models.json5`) >
`$MEEPT_HOME/env`. `--provider-env <VAR>` reads the value from the process
environment so it never appears in argv.

## Testing

### Hermetic e2e suites

- `setup-engine`: Detect/BuildPlan/Apply/Verify with fake Env; idempotency,
  plan TTL, secret redaction
- `setup-api`: auth matrix, allowlist denials, audit rows, credential
  write-only, run polling
- `setup-cli`: `meept setup` non-interactive flags, sections, wizard render,
  hosted prompt text, re-run idempotency
- `setup-credentials`: resolution order credential store > env > env script

### Manual Testing

```bash
# Build and run
go build -o bin/meept ./cmd/meept
./bin/meept setup status
./bin/meept setup verify
./bin/meept setup                 # Interactive wizard
./bin/meept setup models --json   # Sectioned, machine-readable
```

## Future Enhancements

1. **Dynamic Model Discovery**: Fetch model lists from provider APIs
2. **OAuth Support**: Add device code and external OAuth flows
3. **System Keychain**: Integrate with macOS Keychain / Windows Credential Manager
4. **Model Comparison**: Side-by-side model specification comparison
5. **Usage Tracking**: Track token usage per model/provider
6. **Auto-Configuration**: Detect available providers via environment scanning

## Related Documentation

- [Setup workflow](setup.md)
- [Setup wizard](wizard.md)
- [Models CLI reference](../reference/models-cli.md)
- [LLM Management](llm-management.md)
- [Configuration](../configuration/)
