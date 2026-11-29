# Llama-Swap Runtime Backend - Master Orchestrator

> **For the executing agent:** You are the orchestrator for this tree.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 3 branches (01-foundation, 02-daemon-integration, 03-verification), 11 leaves total
- **Scope:** Route ALL local model serving through llama-swap: make-installed binary, config YAML generated from models.json5, conditional start (only when local models exist), F-D8 classifier gate satisfied via llama-swap preloading hooks.

## Goal

Replace meept's per-provider direct model-server lifecycle with a single
llama-swap proxy endpoint. Today the daemon spawns one llama-server/mlx_lm
process per lifecycle block (`internal/daemon/components.go:2130-2180`).
After this tree: the daemon spawns ONE llama-swap process (when and only
when at least one provider in models.json5 carries a `lifecycle` block);
llama-swap handles on-demand load, idle TTL unload, and model swapping;
meept keeps supervision, orphan sweep, health checking, and status/RPC
surfaces by managing the llama-swap process itself through the existing
`RuntimeManager` path.

User decisions frozen for this tree (2026-11-27):

- **B-full**: every local model goes behind llama-swap (classifier, extract,
  general, and `local-models` pulled GGUFs). No hybrid carve-out.
- **Conditional start**: llama-swap is started/used ONLY if local models are
  configured (>=1 provider with a lifecycle block). Cloud-only configs
  spawn nothing.
- **Install via `make deps`**: a `deps-llama-swap` target plus a check target
  wired into `deps`, mirroring the `deps-llama` / `scripts/install-llama-cpp.sh`
  pattern.
- **Config story (b)**: meept GENERATES llama-swap's config.yaml from
  models.json5 lifecycle blocks. Hand-authored YAML is not required.
- **F-D8 via preloading**: the classifier boot gate is satisfied by llama-swap
  startup preloading (`hooks`) of the classifier model, so the model is warm
  when the gate polls health.

## Architecture

Control flow after this tree:

1. `internal/config` gains an `llama_swap` block (enabled, port, global ttl,
   config path). Default in code is inert (absent = disabled); the shipped
   `config/models.json5` enables it explicitly.
2. A generator (`internal/llm/llamaswap`) translates every provider with a
   `lifecycle` block into llama-swap YAML: one `models:` entry per provider
   model, classifier model wired into `hooks` preload, `globalTTL` from
   config, `healthCheckTimeout` from the provider's spawn timeout. The YAML
   is regenerated (atomically) at daemon boot and on config reload (SIGHUP).
3. Daemon wiring (`components.go`) switches on the generated file: with
   llama-swap enabled + local models present, it registers ONE
   `llama-cpp:127.0.0.1:<port>` endpoint whose `spawn_command` runs
   llama-swap (still under the supervisor, pid file, orphan sweep, health
   checker - all existing machinery, one child instead of N). Direct
   per-provider lifecycle registration is skipped. Cloud-only configs
   register no runtime at all.
4. Teardown, `runtime.status`, and `runtime stop/restart` RPC gain
   llama-swap awareness: KV-slot erase routes through the proxy's
   `/upstream/<model_id>/` passthrough; status surfaces llama-swap's
   `/running`; `runtime stop <provider>` maps to the proxy unload API.
5. The F-D8 classifier gate keeps its shape but resolves its "local spawned
   runtime" through the llama-swap endpoint; preloading makes health go
   green quickly.

## Interface Contracts

### C1: LlamaSwapConfig (config schema)

```
// internal/config (owned by 01-foundation/02-config-schema.md)
type LlamaSwapConfig struct {
    Enabled          bool   `json:"enabled"`            // absent/false = feature inert
    Port             int    `json:"port,omitempty"`     // proxy listen port; default 8090
    GlobalTTLSeconds int    `json:"global_ttl_seconds,omitempty"` // default 600; 0 = never unload
    ConfigPath       string `json:"config_path,omitempty"` // default $MEEPT_HOME/run/llama-swap.yaml
    BinaryPath       string `json:"binary_path,omitempty"` // default "llama-swap" (PATH lookup)
}
// Consumed by: internal/config ModelsConfig (field `llama_swap`), the
// generator (01-foundation/03-generator.md), and daemon wiring
// (02-daemon-integration/01-endpoint-registration.md).
```

### C2: Generated YAML shape (frozen example)

```
# $MEEPT_HOME/run/llama-swap.yaml  (generated; do not hand-edit banner required)
healthCheckTimeout: 300
globalTTL: 600
models:
  lfm-general:
    cmd: llama-server --model /path/LFM2.5-8B-A1B-Q4_K_M.gguf --port ${PORT}
         --host 127.0.0.1 --jinja --reasoning-budget 0 --ctx-size 32768 --cache-reuse 256
    ttl: 600
  lfm-extract:
    cmd: llama-server --model /path/LFM2-1.2B-Extract-Q4_K_M.gguf --port ${PORT}
         --host 127.0.0.1 --cache-reuse 256
    ttl: 600
hooks:
  preload:
    - lfm-classifier   # the classifier-chain model(s), so F-D8 sees a warm endpoint
// Owner: 01-foundation/03-generator.md (emitter + golden drift tests)
// Consumers: llama-swap binary at runtime; 02-daemon-integration leaves
// (port + model IDs are the daemon-facing side of this contract).
```

Model IDs in the generated YAML are the provider model IDs from
models.json5 (`provider.Models` keys); the general provider's `model_key`,
if declared, wins over the synthetic "default".

### C3: Conditional registration seam

```
// internal/daemon (owned by 02-daemon-integration/01-endpoint-registration.md)
// Returns true iff cfg.LlamaSwap.Enabled AND at least one provider in
// models has a lifecycle block. Exported for tests + doctor.
func ShouldUseLlamaSwap(cfg *config.Config, models *config.ModelsConfig) bool
// When true: RegisterConfig ONE endpoint:
//   RuntimeConfig{Type: llama-cpp, EndpointKey: "llama-cpp:127.0.0.1:<port>",
//     SpawnCommand: [<binary>, "--config", <config path>, "--listen", ":<port>"],
//     AutoStart: true, PIDFile: $MEEPT_HOME/run/llama-swap.pid}
// Per-provider lifecycle registration is skipped entirely. ModelKeys for
// the endpoint = every generated model ID (feeds in-use gate + loggers).
```

### C4: Teardown + status surface

```
// Owned by 02-daemon-integration/02-teardown-status-rpc.md
// 1. LlamaServerTeardown.Handles keeps accepting llama-cpp:<host>:<port>;
//    the erase POST targets the PROXY with the /upstream/<model>/ prefix:
//    POST http://127.0.0.1:<port>/upstream/<model_id>/slots/0?action=erase
//    model_id resolved from the endpoint's registered ModelKeys (first
//    in-use match); unknown model -> skip erase, log Debug. No /v1 strip
//    for this route (llama-swap path passthrough, not versioned).
// 2. RuntimeStatus gains RunningModels []string populated from
//    llama-swap GET /running when the endpoint key is the swap endpoint.
// 3. runtime.stop <provider> on the swap endpoint maps to
//    POST /api/models/unload/<model_id>; runtime.start <provider> maps to
//    a 1-token warm request or is reported as "managed by llama-swap".
```

### C5: F-D8 gate over llama-swap

```
// Owned by 02-daemon-integration/03-fd8-preload.md
// gateClassifierRuntimeHealth (classifier_boot_gate.go:391) treats the
// swap endpoint as the classifier runtime's endpoint when the classifier
// chain resolves to a provider now served via llama-swap. Health window =
// spawn timeout + threshold x interval, unchanged. The generator MUST put
// classifier-chain models in hooks.preload (source of truth: C2).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-foundation/orchestrator.md | branch | none | - | - |
| 02 | 02-daemon-integration/orchestrator.md | branch | 01 COMPLETE | - | - |
| 03 | 03-verification/orchestrator.md | branch | 02 COMPLETE | - | - |

Inside branches: foundation runs 01+02 in group A, 03 in group B (needs
C1 types compiled). Daemon-integration leaves are sequential (shared
components.go / teardown.go touchpoints). Verification runs after
integration review of branch 02.

## Dispatch Protocol

1. Create the isolation worktree FIRST:
   `git worktree add .hermes/worktrees/llama-swap-runtime -b plan/llama-swap-runtime`
   (verify `.hermes/worktrees/` is gitignored). All dispatches target the
   worktree absolute path. All gates run there. Merge to main only at
   top-level completion.
2. Branch 01 Phase 0: dispatch 00T-tests.md; validate against the branch
   Test Gate matrix in-session; commit gate tests; mark TESTS_VALIDATED.
3. Dispatch group A (deps-install + config-schema) in parallel, then
   generator (03). Review in-session after each; commit per leaf.
4. Branch 02 Phase 0 then leaves sequentially (01 -> 02 -> 03; shared
   files components.go and teardown.go force serialization).
5. Branch 03: e2e suite then docs. Both REVIEWED before integration.
6. Integration review at root: build all (`make build`), `make lint-ci`
   scoped, full e2e suite per `docs/workflows/e2e-testing.md`, `make
   agents-check` (docs touched), verify no import cycle
   (internal/llm/llamaswap must not import internal/daemon).
7. Merge plan per skill: merge to main in primary checkout, re-run gates
   on merged diff, remove worktree.

## Coding Conventions

- **Language:** Go (module `github.com/bhodgens/meept`), JSON5 configs.
- **Tests:** ALL new feature tests in the hermetic e2e tier
  (`e2e/suites/...`, `_test.go` + `//go:build e2e`, manifest entry per
  `meept-e2e-harness` skill) except unit tests for pure functions
  (generator, schema validation), which are package-local `_test.go`.
- **Error handling:** wrap with `%w`, return early; no ignored errors; no
  bare `panic(err)`.
- **IDs:** never `time.Now().UnixNano()`/`math/rand`; `pkg/id.Generate()`.
- **Nil guards:** every `Set*` nil-guarded; typed-nil interface discipline
  per `internal/daemon/AGENTS.md`.
- **No I/O under mutex** (RuntimeManager convention).
- **Formatting:** `gofmt` before reporting; `make fmt` scope on touched
  packages.
- **Lowercase UI text** for any TUI/GUI/configui strings.
- **Never log secrets**; llama-swap YAML contains no credentials (local
  models are noAuth) - keep it that way.

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------|--------------|-------------|
| R1 | "llama-swap to only be started/used if local models are configured" | C3; 02-daemon-integration/01 T2 | e2e cloud-only boot spawns nothing |
| R2 | "installable via the 'make deps'" | 01-foundation/01 | `make deps-llama-swap-check` exits 0 when installed, non-zero when missing+MEEPT_LLAMA_REQUIRE=1 |
| R3 | option "b" (generated config) | C2; 01-foundation/03 | golden drift tests + regen e2e |
| R4 | "llama-swap preloading" for decision 6 | C5; 02-daemon-integration/03 + generator hooks.preload | F-D8 e2e with preload fixture |
| R5 | "B-full" all local models behind swap | generator covers every lifecycle provider + local-models; direct path skipped | e2e: no direct llama-server child spawned |
| R6 | dynamic load + idle unload (original ask) | llama-swap ttl/globalTTL emitted by generator | e2e smoke: unload after ttl |
| R7 | existing safety machinery retained | swap endpoint registered via existing RuntimeManager path (supervisor, sweep, health) | unit: supervise flag set; sweep matches spawn_command |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-foundation/orchestrator.md | COMPLETE | - | 4/4 children COMPLETE; commits dbe5575e5, 97e7d7057, 74ff4fd81, 2d3451cbc |
| 02-daemon-integration/orchestrator.md | COMPLETE | - | 4/4 children COMPLETE; commits c43ad8e59, b1f34634b, d36159566, d45849472 |
| 03-verification/orchestrator.md | COMPLETE | - | 3/3 children COMPLETE; commits e45a19124, 68728742b, 94dae29e1 |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Integration Test Plan

Run in the isolation worktree, after all branches REVIEWED:

1. `make build` - builds clean (daemon, CLI, voice, GUI, lite, graphs).
2. `go test ./internal/config/... ./internal/llm/llamaswap/...` - schema +
   generator green.
3. `make test -p 2` - full sweep green (macOS: `-p 2` mandatory).
4. e2e affected gate: `MEEPT_E2E_SUITES=llama-swap go test -tags e2e ./e2e/...`
   - new suite green: conditional start, generated-YAML regen, preload
   health, teardown route, runtime.status surface.
5. `make agents-check` - package table + doc pointers intact.
6. Manual smoke (operator machine, documented in docs leaf): boot daemon
   with shipped models.json5 -> exactly one llama-swap child, no direct
   llama-server children; `meept runtime status` shows swap endpoint +
   running models; idle ttl unloads; classifier turn passes F-D8.

## Test Gate

Test leaves live in each branch (00T-). Root matrix aggregates:

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | deps target install/check | 01/01 T1-T3 | make-target smoke | n/a (ops) | PENDING |
| F2 | schema defaults + inert-absent | 01/02 T1-T2 | config schema tests | n/a | PENDING |
| F3 | YAML generation + classifier preload + drift | 01/03 T1-T4 | generator goldens | regen e2e | PENDING |
| F4 | conditional registration + supervisor wrap | 02/01 T1-T3 | ShouldUseLlamaSwap unit | boot e2e | PENDING |
| F5 | teardown route + status + rpc mapping | 02/02 T1-T4 | Handles/erase unit | teardown e2e | PENDING |
| F6 | F-D8 gate over swap endpoint | 02/03 T1-T2 | gate unit | boot-gate e2e | PENDING |
| F7 | conditional start (cloud-only) | R1 | - | e2e negative | PENDING |
| F8 | docs + configui surface | 03/02 | n/a | n/a (docs) | PENDING |

Delta log: (none yet)

## Review Checklist

The orchestrator (main model) verifies each branch in-session:

- [ ] Branch tracking table current; no child IMPLEMENTED without review
- [ ] Interface contracts C1-C7 hold across branches (spot-check
      signatures against leaf reports)
- [ ] Cross-branch integration: generator output feeds registration;
      registration feeds teardown/status; gate reads generated cmd
- [ ] Full Integration Test Plan above executed in the worktree
- [ ] No scope creep across branches; discovered issues filed

Output: APPROVED or a list of specific gaps.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- llama-swap facts (ttl, hooks.preload, /upstream/, /running, unload API,
  healthCheckTimeout) come from llama-swap.ai docs, MIT license,
  github.com/mostlygeek/llama-swap. Version floor: pin a minimum release in
  the deps check script (pattern: LLAMA_CPP_MIN_BUILD). If a doc'd feature
  is missing at runtime, file it and adapt - do not weaken contracts.
- The duplicate-spawn port probe (internal/llm RuntimeProcess.Start)
  applies to the swap endpoint like any other - keep the probe, do not
  special-case.
- `register_local_model.go` (pulled GGUFs -> local-models provider) must
  route through llama-swap too when enabled: its direct llamaSpawnCommand
  path is bypassed; model merges go into the generated YAML instead. Leaf
  02-daemon-integration/01 owns this.
- KV-teardown erase route through a proxy is the riskiest contract (C4).
  If `/upstream/<model>/slots/0?action=erase` fails against real
  llama-swap, fall back per leaf 02/02 T4 fallback row and record the
  deviation - do not silently drop erase.
