# Models CLI Reference

The old `meept models` subcommand tree was removed (2026-05-23 config CLI
cutover). Model and provider configuration now has three surfaces:

- `meept setup` — the interactive setup wizard and sectioned setup runner
  (models, provider, credentials, security, service, verify). Recommended
  entry point, including first-run setup.
- `meept config models` — the power editor: opens the JSON5 config editor at
  the `models` section, preserving comments and `${VAR}` references.
- `meept model pull|list|test` — local model-store operations (singular
  `meept model`; not the removed `models` namespace).

See `docs/workflows/setup.md` for the engine/API and
`docs/workflows/wizard.md` for the interactive screens.

## `meept setup`

`meept setup [section]` with no section and a terminal runs the interactive
wizard; with `--non-interactive` (or piped stdin) it applies flags directly.

Sections:

| Section | Purpose |
|---------|---------|
| (none) | full wizard, or full non-interactive setup |
| `status` | show setup state + verify checks (no apply) |
| `models` | re-run the model/default-model step |
| `provider` | choose/configure the provider and its env var |
| `credentials` | store a provider API key in the credential store |
| `security` | role + exposure (loopback/lan, or connect to hosted.meept.dev) |
| `service` | install the daemon service (user default, system opt-in) |
| `verify` | doctor checks + one-token live model probe |

Flags:

```
--role local|server|client
--model-source local-llama|local-mlx|manual|cloud
--model <id>            # provider/model form sets --provider too
--base-url <url>        # base url for a manual endpoint
--api openai|anthropic  # manual endpoint transport (default openai)
--provider <id>
--exposure loopback|lan
--service --service-scope user|system
--install-runtime --pull-models
--cloud-url <url>       # e.g. https://hosted.meept.dev
--provider-env <VAR>    # read the key value from the env var, never argv
--non-interactive --yes --json
```

Example first-time setup for a cloud provider:

```bash
export OPENROUTER_API_KEY=sk-or-...
meept setup --non-interactive --yes \
  --model-source cloud --provider openrouter --model openrouter/claude-sonnet \
  --provider-env OPENROUTER_API_KEY
```

Example manual endpoint setup (no API key; add `--provider-env` for a key):

```bash
meept setup --non-interactive --yes \
  --model-source manual --base-url http://127.0.0.1:8080/v1 \
  --model manual/example-model
```

Manual endpoints default to the OpenAI-compatible transport (`api: "openai"`).
Pass `--api anthropic` for an Anthropic Messages-compatible endpoint; it
writes provider `api: "anthropic_messages"`:

```bash
meept setup --non-interactive --yes \
  --model-source manual --base-url https://api.anthropic.com \
  --model manual/claude-sonnet-4-6 --api anthropic \
  --provider-env ANTHROPIC_API_KEY
```

`--api` is rejected with a non-manual model source.

Sections re-run idempotently: already-applied steps show `noop`. `--json`
prints one envelope `{ok, stage, steps[], verify, state}` with secrets
redacted (`***`). Details: `docs/workflows/setup.md`.

## `meept config models`

Show or edit the models configuration through the config TUI:

```bash
# Open the models section in the config editor
meept config models

# List config file paths and status
meept config list

# Get/set a single key
meept config get models.model
meept config set models.model ollama/llama3.2
```

Other sections (`llm`, `agents`, `memory`, `security`, `mcp`, ...) are
documented in `docs/reference/cli.md`.

## Provider and model inspection

The setup catalog (`GET /api/v1/setup/catalog`) lists model sources, providers,
auth kind, env var, and model entries with size and `recommended` flags.
`meept setup status --json` and `meept setup verify --json` report checks and
probe results without changing anything. `meept doctor` remains the
report-only health check.

## Configuration

Models are stored in `$MEEPT_HOME/models.json5` (`~/.meept/models.json5` by
default).

Example configuration:

```json5
{
  "model": "anthropic/claude-sonnet-4-6",
  "small_model": "ollama/llama3.2",
  "providers": {
    "anthropic": {
      "api": "anthropic_messages",
      "options": {
        "baseURL": "https://api.anthropic.com",
        "apiKey": "${ANTHROPIC_API_KEY}",
        "timeout": 300
      },
      "models": {
        "claude-sonnet-4-6": {
          "name": "claude-sonnet-4-6",
          "capabilities": ["completion", "code", "reasoning", "tool_use"],
          "input_cost": 3.0,
          "output_cost": 15.0,
          "context_limit": 200000,
          "max_output": 8192,
          "temperature": 0.7
        }
      }
    }
  }
}
```

`models.json5` keeps `${VAR}` references and may leave `apiKey` empty when
the credential store holds the key. Config edits go through
`internal/configwrite`, which preserves comments and `${VAR}` text.

The provider `api` value drives chat client selection: `api: "anthropic_messages"`
(or `"anthropic"`) selects the Anthropic Messages client even when the
provider id and baseURL are not anthropic-shaped. Previously only the
provider-id and baseURL heuristics selected it; those remain for older
configs without `api`.

## Provider Support

Meept supports 11+ providers including:

| Provider | Transport | Auth | Models |
|----------|-----------|------|--------|
| Anthropic | anthropic_messages | API Key | Claude Opus/Sonnet/Haiku |
| OpenAI | openai_chat | API Key | GPT-5.4, GPT-4.1 Mini |
| OpenRouter | openai_chat | API Key | Multi-provider gateway |
| Ollama | openai_chat | None (local) | Llama, Qwen, local models |
| Z.ai | openai_chat | API Key | GLM-4.7, GLM-4.5 Air |
| Google AI | openai_chat | API Key | Gemini 2.5 Pro/Flash |
| DeepSeek | openai_chat | API Key | DeepSeek Chat/Coder |
| xAI | openai_chat | API Key | Grok 3 |
| Groq | openai_chat | API Key | Llama 3.3 70B (fast) |
| Together AI | openai_chat | API Key | Llama 3.3 70B Instruct |
| AWS Bedrock | bedrock_converse | IAM | Bedrock models |

## Model Resolution

When you specify a model reference like `anthropic/claude-sonnet-4-6`:

1. The provider ID (`anthropic`) is looked up in the provider registry
2. The model ID (`claude-sonnet-4-6`) is validated against the provider's models
3. Configuration is loaded from `$MEEPT_HOME/models.json5`
4. API credentials are resolved in order: credential store, provider env var,
   `$MEEPT_HOME/env` resolver

## Credential Storage

Credentials are stored in `$MEEPT_HOME/credentials.json` with:
- File permissions: 0600 (owner read/write only)
- JSON format with provider ID keys
- No plaintext keys in config files
- Write-only HTTP access: `GET /api/v1/setup/credentials/{provider}` returns
  presence, last4, and source only

`meept setup credentials` (or the wizard's credential screen) writes the
credential store. The HTTP endpoints are documented in
`docs/workflows/setup.md`.

## Examples

### First-time setup

```bash
# Interactive wizard (role, model source, provider, credentials, exposure, service, verify)
meept setup

# Non-interactive cloud provider setup using a key from the environment
export ANTHROPIC_API_KEY=sk-ant-...
meept setup --non-interactive --yes \
  --provider anthropic --model anthropic/claude-sonnet-4-6 \
  --provider-env ANTHROPIC_API_KEY
```

### Switch models

```bash
# Re-run the models section interactively
meept setup models

# Or edit the models section in the config TUI
meept config models
```

### Use with chat

```bash
# Start chat with default model
meept chat

# Use specific model via platform RPC (when running)
meept dev model set anthropic/claude-opus-4-7
```
