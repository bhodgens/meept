# llama-swap YAML Generator - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** New package `internal/llm/llamaswap`: pure generator from
  providers+lifecycle blocks to llama-swap config YAML (C2), including
  classifier preload list pass-through.
- **Dependencies:** 02-config-schema.md (C1 types compiled)
- **Estimated Context:** 60K
- **Concurrency Group:** B
- **Audit references:** master.md C2, R3, R4, R6

## Goal

One pure function turns models.json5 into llama-swap's YAML: every
provider with a lifecycle block becomes one `models:` entry per provider
model; `${MODEL_PATH}` expands exactly like internal/llm expands it today;
the classifier-chain model IDs land in `hooks.preload`; ttl/globalTTL and
healthCheckTimeout come from config. No I/O in this package - the daemon
leaf writes the file.

## Context

- `internal/llm/runtime_config.go` - ValidateAndNormalize +
  `expandSpawnVar` (${MODEL_PATH}, ${MODEL_PATH:<key>}, ${MODEL_PATHS},
  env fallback). Replicate semantics; if unexported, replicate in this
  package with unit pins, do not export casually.
- `internal/llm/providers.go` - ProviderConfig: Models map, Lifecycle.
- `config/models.json5:226-370` - shipped lifecycle blocks (mlx 8143,
  extract 8084, general 8080) - the upstream ports DISAPPEAR: llama-swap
  assigns ${PORT} (5800+); generator strips port flags? NO - llama-swap
  requires the cmd to bind ${PORT}. Transform rule: replace the
  spawn_command's `--port <N>` token pair with `--port ${PORT}` and drop
  `--host` (proxy targets localhost); keep all other tokens verbatim
  (ctx-size, jinja, cache-reuse). mlx_lm spawn uses the same rule.
- YAML: emit with stdlib-compatible hand-rolled emitter or a tiny
  dependency - PREFER hand-rolled (strings.Builder) to avoid a new
  module dep; llama-swap YAML subset used here is simple (2-level maps,
  string lists, scalar strings). If a YAML lib is already in go.mod, use
  it instead - check before hand-rolling.

## Verified Anchors

- [internal/llm/runtime_config.go:360-391] - expandSpawnVar semantics
- [config/models.json5:232,306,365] - shipped spawn_command tokens
- [internal/llm/providers.go] - ProviderConfig.Models / Lifecycle (grep
  `type ProviderConfig struct`)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package llamaswap // internal/llm/llamaswap

type Generated struct {
    YAML      []byte
    ModelIDs  []string // sorted
    ProxyPort int
    Preloaded []string
}
func Generate(providers *llm.ProvidersConfig, models *config.ModelsConfig, cfg config.LlamaSwapConfig, preloadModelIDs []string) (*Generated, error)
// nil, nil when: zero providers carry a lifecycle block (caller decides
// inert). Error: spawn_command without a --port token; empty Models map
// on a lifecycle provider; cfg.Enabled false is NOT an error (returns
// the Generated anyway - the CALLER checks Enabled; keeps Generate pure).
```

Model ID rule (C2): provider model IDs; synthetic "default" key is
replaced by the provider's `model_key` if declared, else
`<providerID>-<modelKey>` slug.

### What This Leaf Consumes

- C1 LlamaSwapConfig (`internal/config`)
- C2 YAML shape (healthCheckTimeout 300 from spawn timeout? NO: 300
  literal per C2; globalTTL = cfg.ResolvedGlobalTTL())

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Generate() happy path for the shipped config fixture: 3 models, --port ${PORT} substitution, tokens verbatim otherwise, globalTTL from cfg, healthCheckTimeout 300, generated-banner first line | Modify: internal/llm/llamaswap/generate.go | `go test ./internal/llm/llamaswap/ -run TestGenerate` | package missing | goldens pass | Given fixture; When Generate; Then bytes == golden |
| T2 | hooks.preload: preloadModelIDs entries appear under hooks.preload in output order | Modify: internal/llm/llamaswap/generate.go | `go test ... -run TestGeneratePreload` | fn missing | pass | Given ["lfm-classifier"]; When Generate; Then YAML contains hooks.preload list |
| T3 | Edge cases: zero lifecycle providers -> nil,nil; missing --port -> error naming provider; Enabled=false still generates | Modify: internal/llm/llamaswap/generate.go | `go test ... -run TestGenerateEdge` | fn missing | pass | per Given/When/Then in gate tests |
| T4 | MODEL_PATH expansion matches expandSpawnVar semantics (unit pins with a fixture path + env var token) | Modify: internal/llm/llamaswap/generate.go | `go test ... -run TestExpand` | fn missing | pass | Given ${MODEL_PATH}+${CUSTOM_ENV}; When expand; Then same output as internal/llm rule |
| T5 | Model ID slug rule incl. legacy "default" key + model_key override | Modify: internal/llm/llamaswap/generate.go | `go test ... -run TestModelID` | fn missing | pass | per gate |

## Self-Verification Checklist

- [ ] All gate tests GREEN, unmodified
- [ ] Package is import-clean: llamaswap imports internal/config,
      internal/llm (types) - NEVER internal/daemon (cycle guard)
- [ ] No file I/O, no os.Getenv side effects beyond expansion semantics
- [ ] gofmt clean; `go vet` clean on the package

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list - especially: YAML lib vs hand-rolled]

## Review Checklist (For Review Agent)

- [ ] Goldens match C2 verbatim keys
- [ ] Port substitution rule implemented as specified (only --port
      transformed, --host dropped, all else verbatim)
- [ ] nil,nil + error contracts exact
- [ ] No import cycle risk (grep imports)
- [ ] Gate tests untouched
