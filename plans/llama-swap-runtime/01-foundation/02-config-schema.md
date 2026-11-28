# LlamaSwapConfig Schema - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Add the `llama_swap` config block (C1) to the models config
  schema with defaults, inert-absent semantics, and JSON5 round-trip.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Concurrency Group:** A
- **Audit references:** master.md C1, R1

## Goal

`models.json5` gains an optional top-level `llama_swap` block. Absent
block = feature disabled, byte-identical behavior today (repo invariant:
absent config is inert). Defaults resolve at load: Port 8090,
GlobalTTLSeconds 600, ConfigPath `$MEEPT_HOME/run/llama-swap.yaml`,
BinaryPath "llama-swap".

## Context

- `internal/config` - config structs + JSON5 decode. ModelsConfig is the
  models.json5 root type.
- Pointer fields for opt-in bools are the established pattern where
  absent must differ from false (see `AutoStopOnExit *bool` in
  internal/llm/runtime_config.go) - here plain `Enabled bool` is CORRECT:
  absent decodes to false and false means off; no third state exists.

## Verified Anchors

- [internal/config/models.go] - ModelsConfig struct definition (grep
  `type ModelsConfig struct`)
- [config/models.json5] - shipped config; the docs leaf adds the shipped
  block later; this leaf only adds schema.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// internal/config (exact field names per C1)
type LlamaSwapConfig struct {
    Enabled          bool   `json:"enabled"`
    Port             int    `json:"port,omitempty"`
    GlobalTTLSeconds int    `json:"global_ttl_seconds,omitempty"`
    ConfigPath       string `json:"config_path,omitempty"`
    BinaryPath       string `json:"binary_path,omitempty"`
}
// On ModelsConfig: field `llama_swap` (embedded pointer or value with
// Normalize step - follow the file's existing default-resolution pattern).
func (c LlamaSwapConfig) ResolvedPort() int              // 8090 default
func (c LlamaSwapConfig) ResolvedGlobalTTL() int         // 600 default; 0 explicit = never
func (c LlamaSwapConfig) ResolvedConfigPath() string     // $MEEPT_HOME/run/llama-swap.yaml
func (c LlamaSwapConfig) ResolvedBinaryPath() string     // "llama-swap"
```

### What This Leaf Consumes

- Path expansion helper used for config paths (the same helper that
  expands `$MEEPT_HOME` today in internal/config or internal/pathutil).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Add LlamaSwapConfig + ModelsConfig field + Resolved* default methods | Modify: internal/config/models.go | `go test ./internal/config/ -run LlamaSwap` | gate T1 red: missing type/field | gate GREEN | Given absent block; When decode+resolve; Then defaults per C1 |
| T2 | Round-trip + inert-absent tests pass (gate T1); validate ConfigPath expansion through the existing home-expansion helper | Modify: internal/config/models.go (if expansion needs a hook) | `go test ./internal/config/` | - | full package green | Given explicit values; When decode; Then explicit wins, defaults only fill absent |

## Self-Verification Checklist

- [ ] Gate test internal/config/llamaswap_schema_test.go GREEN, unmodified
- [ ] Absent block: ModelsConfig decode output identical to pre-change
      (no default-on)
- [ ] No JSON5 key renames of existing fields
- [ ] gofmt clean; package tests green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Field names/JSON5 keys match C1 exactly
- [ ] Defaults per C1 (8090/600/run-path/"llama-swap")
- [ ] Inert-absent verified by test
- [ ] Gate tests untouched
