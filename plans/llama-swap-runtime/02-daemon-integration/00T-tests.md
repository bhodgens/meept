# Test Gate: Daemon Integration - Test-Only Leaf

> **For the implementing agent:** You are the test-gate implementer.
> Write TESTS ONLY. Tests must FAIL RED for missing-implementation
> reasons. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit + e2e tests for C3 (conditional registration), C4
  (teardown/status/RPC), C5 (F-D8 over swap), C6 (YAML write), C7
  (model-ID seam).
- **Dependencies:** branch 01 contracts frozen in master
- **Estimated Context:** 50K
- **Concurrency Group:** A
- **Audit references:** orchestrator Test Gate F4-F10

## Goal

Failing tests that pin the daemon's llama-swap behavior before any
implementation: truth table, single-endpoint registration with
supervision, atomic YAML write, teardown route, status surface, F-D8
resolution, GGUF merge path.

## Context

- `internal/daemon/components.go:2130-2180` - registration loop the
  leaves modify.
- `internal/llm/teardown.go` - LlamaServerTeardown.Handles/erase; tests
  here follow the existing teardown_support_test.go fixture shapes.
- `internal/daemon/classifier_boot_gate.go:391` -
  gateClassifierRuntimeHealth.
- e2e: `e2e/suites/` + manifest.json; fake llama-server fixtures exist -
  add a fake llama-swap fixture (script that answers /health and records
  requests) under the suite dir.

## Verified Anchors

- [internal/daemon/components.go:1622] - ContainerManager construction
- [internal/llm/teardown.go:233] - Handles()
- [internal/daemon/classifier_boot_gate.go:391] - gate entry
- [internal/daemon/runtime_rpc.go:26-31] - runtime.* method registry

## Interface Contracts (From Parent)

Consumes C3 (ShouldUseLlamaSwap), C4 (erase route
`/upstream/<model_id>/slots/0?action=erase`; RunningModels; stop->unload
map), C5 (gate over swap), C6 (WriteLlamaSwapConfig atomic + skip), C7
(LlamaSwapModelIDs).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | ShouldUseLlamaSwap truth table (enabled x lifecycle-present x cloud-only) | Create: internal/daemon/llamaswap_registration_test.go | `go test ./internal/daemon/ -run ShouldUseLlamaSwap` | symbol missing | pass after 01 | Given combos; When call; Then exact bool |
| T2 | Registration: fixture providers + swap enabled -> exactly ONE endpoint, key llama-cpp:127.0.0.1:8090, AutoStart, PIDFile set, Supervise true, ModelIDs = generated set; direct providers NOT registered; disabled -> zero runtimes | Create: internal/daemon/llamaswap_registration_test.go | `go test ./internal/daemon/ -run LlamaSwapRegistration` | missing code | pass after 01 | per Given/When/Then |
| T3 | WriteLlamaSwapConfig: atomic (temp+rename), 0600, identical-bytes skip (mtime unchanged), MkdirAll | Create: internal/daemon/llamaswap_config_test.go | `go test ./internal/daemon/ -run WriteLlamaSwapConfig` | fn missing | pass after 01 | per matrix F6 |
| T4 | local-models GGUF: RegisterLocalModel under swap mode appends to generated YAML inputs (no direct spawn config) | Create: internal/daemon/llamaswap_registration_test.go | `go test ./internal/daemon/ -run LlamaSwapLocalModels` | missing | pass after 01 | Given pulled GGUF record; When register; Then YAML input gains model, no direct endpoint |
| T5 | Teardown: Handles accepts swap key; erase POSTs to /upstream/<id>/slots/0?action=erase against a recording test server; unknown model skips; fallback route test (direct upstream port) | Create: internal/llm/teardown_llamaswap_test.go | `go test ./internal/llm/ -run LlamaSwapTeardown` | missing | pass after 02 | per matrix F7 |
| T6 | Status/RPC: RuntimeStatus.RunningModels populated from fake /running; runtime.stop provider maps to POST /api/models/unload/<id> (recording server asserts path) | Create: internal/llm/runtime_llamaswap_status_test.go | `go test ./internal/llm/ -run LlamaSwapStatus` | missing | pass after 02 | per matrix F8 |
| T7 | F-D8: classifier chain resolving to swap provider -> gate probes swap endpoint; preloaded model warm shortens wait (fake fixture answers immediately); cloud-only skips gate | Create: internal/daemon/classifier_gate_llamaswap_test.go | `go test ./internal/daemon/ -run LlamaSwapGate` | missing | pass after 03 | per matrix F9 |
| T8 | E2E: boot e2e case (fake llama-swap, scratch MEEPT_HOME, shipped-config fixture): one child spawned, YAML on disk, health green, stop unloads via API; cloud-only negative case spawns nothing | Create: e2e/suites/llama-swap/boot_test.go (+ manifest entries llama-swap-2/3/4) | `go test -tags e2e ./e2e/ -run LlamaSwap` | missing | pass after 01+02 | per matrix F5/F7/F9 e2e column |

Fake fixture: `e2e/suites/llama-swap/fake_llama_swap.sh` - tiny HTTP
server (python3 or nc) answering GET /health 200, GET /running JSON list,
POST /api/models/unload* 200, recording requests to a file the test
reads. Keep hermetic: ephemeral port, cleanup on exit.

## Self-Verification Checklist

- [ ] All RED failures trace to missing implementation symbols only
- [ ] Fixture ports ephemeral; no fixed-port collisions; cleans up
- [ ] e2e files carry //go:build e2e + manifest entries
- [ ] No implementation code; no gate-test edits

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **RED evidence:** [test output showing missing-symbol failures]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Truth table exhaustive over C3 inputs
- [ ] Erase route string matches C4 EXACTLY
- [ ] Fake fixture is hermetic (no fixed ports, cleanup verified)
- [ ] Manifest entries valid per meept-e2e-harness shape
