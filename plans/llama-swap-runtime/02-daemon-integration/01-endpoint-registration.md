# Conditional Endpoint Registration - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** ShouldUseLlamaSwap truth table, single swap-endpoint
  registration replacing the per-provider loop when active, atomic YAML
  write + SIGHUP regen, local-models GGUF merge path.
- **Dependencies:** branch 01 (C1/C2 compiled); 00T TESTS_VALIDATED
- **Estimated Context:** 70K
- **Concurrency Group:** B (alone - owns components.go)
- **Audit references:** master.md C3, C6, R1, R5; orchestrator F4-F6, F10

## Goal

With `llama_swap.enabled` and >=1 lifecycle provider: the daemon writes
the generated YAML and registers ONE llama-swap endpoint through the
EXISTING RuntimeManager path (supervisor, pid file, orphan sweep, health
checker, duplicate-spawn probe - all inherited). Without local models or
with the feature off: today's behavior, byte-identical.

## Context

- `internal/daemon/components.go:2130-2180` - the registration loop
  (ValidateAndNormalize -> RegisterConfig per provider) and the in-use
  set build that follows it.
- `internal/daemon/daemon.go:2538` - ContainerManager.StartAll in Run.
- `internal/llm/register_local_model.go` - pulled-GGUF path
  (llamaSpawnCommand); under swap mode this must feed the generator
  inputs instead.
- SIGHUP reload: find the existing config-reload path (grep SIGHUP in
  internal/daemon) and hook regeneration there.
- Preload IDs: compute classifier-chain model IDs the same way
  classifier_boot_gate.go's classifierChainRefs resolves alias members
  with lifecycle providers; pass into Generate.

## Verified Anchors

- [internal/daemon/components.go:2130-2180] - registration loop
- [internal/daemon/components.go:2178] - SetModelsInUse call
- [internal/llm/register_local_model.go:25-80] - RegisterLocalModel
- [internal/llm/runtime_config.go:169] - ValidateAndNormalize entry

## Interface Contracts (From Parent)

- C3 ShouldUseLlamaSwap + exact registration shape (endpoint key
  `llama-cpp:127.0.0.1:<port>`, spawn `[<binary>, "--config", <path>,
  "--listen", ":<port>"]` plus `--watch-config` flag at T3, PIDFile
  `$MEEPT_HOME/run/llama-swap.pid`, AutoStart true).
- C6 WriteLlamaSwapConfig (atomic, 0600, identical-skip).
- Generator contract from branch 01 (Generate returns nil,nil when no
  lifecycle providers).

### What This Leaf Exposes

```
// internal/daemon/llamaswap_registration.go (new file)
func ShouldUseLlamaSwap(cfg *config.Config, models *config.ModelsConfig) bool
func WriteLlamaSwapConfig(cfg config.LlamaSwapConfig, gen *llamaswap.Generated) error
// Registration call-site change lives in components.go (lifecycle section
// only). Endpoint registered via existing c.ContainerManager.RegisterConfig.
```

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | ShouldUseLlamaSwap: true iff LlamaSwap.Enabled AND >=1 provider lifecycle block | Create: internal/daemon/llamaswap_registration.go | `go test ./internal/daemon/ -run ShouldUseLlamaSwap` | missing | GREEN | truth table per gate T1 |
| T2 | Registration switch in components.go: when ShouldUseLlamaSwap -> Generate + Write + RegisterConfig ONE endpoint (C3 shape); skip per-provider loop; else existing path untouched | Modify: internal/daemon/components.go (lifecycle section only) | `go test ./internal/daemon/ -run LlamaSwapRegistration` | missing | GREEN | per gate T2 |
| T3 | Spawn args: binary path resolution (cfg BinaryPath; PATH lookup at registration, log resolved path), append `--watch-config` | Modify: internal/daemon/llamaswap_registration.go | `go test ./internal/daemon/ -run LlamaSwapRegistration` | - | GREEN | Given config; When build spawn; Then args exact |
| T4 | local-models GGUF under swap mode: RegisterLocalModel records merge into generator inputs (persist a pending-records list on the daemon components or re-derive at each Generate from the records store - choose the re-derive path if a records store exists, grep ModelRecord) and the swap YAML includes them; no direct endpoint registered | Modify: internal/daemon/llamaswap_registration.go, internal/llm/register_local_model.go (guard: swap-active -> no llamaSpawnCommand config) | `go test ./internal/daemon/ -run LlamaSwapLocalModels` | missing | GREEN | per gate T4 |
| T5 | WriteLlamaSwapConfig atomic write + identical-skip; wire SIGHUP reload to Generate+Write | Create: internal/daemon/llamaswap_config.go; Modify: the existing SIGHUP reload site | `go test ./internal/daemon/ -run WriteLlamaSwapConfig` | missing | GREEN | per gate T3 |
| T6 | In-use set: when swap active, in-use gate input = generated model IDs (so StartAll spawns the swap endpoint even though individual providers were not registered) | Modify: internal/daemon/components.go (in-use build only) | `go test ./internal/daemon/ -run LlamaSwapRegistration` | - | GREEN | Given swap active; When build in-use; Then contains all ModelIDs |

## Self-Verification Checklist

- [ ] All gate tests GREEN, unmodified
- [ ] Cloud-only boot: zero runtime registration (test evidence)
- [ ] Feature-off: code path byte-identical to today (no behavioral diff)
- [ ] No changes outside the lifecycle/registration section + new files
- [ ] gofmt clean; daemon package vet clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] C3 endpoint shape exact (key, args, pid file)
- [ ] Registration loop skip is total (no direct lifecycle endpoint
      registered while swap active)
- [ ] Atomicity + skip verified by tests
- [ ] GGUF path cannot spawn direct llama-server while swap active
- [ ] components.go diff minimal and scoped
