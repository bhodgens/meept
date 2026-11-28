# Hermetic E2E Suite - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Complete hermetic e2e coverage of the llama-swap runtime:
  conditional boot, dynamic load, TTL unload, teardown erase route.
- **Dependencies:** branch 02 COMPLETE
- **Estimated Context:** 55K
- **Concurrency Group:** B
- **Audit references:** orchestrator F11-F13; master R1, R5, R6

## Goal

The manifest's llama-swap suite runs green: every acceptance flow proven
against the fake fixture with a scratch MEEPT_HOME, zero fixed ports, no
real model downloads.

## Context

- `meept-e2e-harness` skill - suite/manifest conventions; LOAD IT before
  writing suite code.
- `e2e/suites/` - existing suites show the scratch-rig pattern (scratch
  MEEPT_HOME, daemon in-process or child, fake fixtures under the suite
  dir).
- Fake fixture from branch 02: fake_llama_swap.sh (health/running/unload
  recording). Extend it: simulate upstream-start on first proxied request
  and unload on ttl expiry signal, so flows are assertable without a real
  llama-swap.

## Verified Anchors

- [e2e/manifest.json] - add llama-swap cases per meept-e2e-harness shape
- [e2e/suites/llama-swap/fake_llama_swap.sh] - fixture from 00T gate

## Interface Contracts (From Parent)

Consumes C1-C4. Behavior under test is branches 01+02 code.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Boot flow: swap-enabled rig boots -> exactly one llama-swap child (fixture), generated YAML on disk with expected models, /health polled, runtime.status shows RunningModels; cloud-only rig spawns nothing | Extend: e2e/suites/llama-swap/boot_test.go | `go test -tags e2e ./e2e/ -run LlamaSwapBoot` | skeleton RED | GREEN | per F11 |
| T2 | Dynamic load + TTL: turn targeting an unloaded model -> fixture records upstream start + response served; advance past ttl (fixture endpoint or short ttl config) -> unload recorded; next request re-records start | Create: e2e/suites/llama-swap/ttl_test.go | `go test -tags e2e ./e2e/ -run LlamaSwapTTL` | missing | GREEN | per F12 |
| T3 | Teardown: archive session -> fixture records POST /upstream/<id>/slots/0?action=erase; unknown-model case logs Debug and skips | Create: e2e/suites/llama-swap/teardown_test.go | `go test -tags e2e ./e2e/ -run LlamaSwapTeardown` | missing | GREEN | per F13 |
| T4 | Manifest + suite wiring complete per meept-e2e-harness (case IDs, affected-suite mapping so the pre-push e2e gate triggers on touched files) | Modify: e2e/manifest.json | harness validation command from the skill | - | GREEN | - |

## Self-Verification Checklist

- [ ] All gate skeletons GREEN, unmodified
- [ ] Suite green in isolation AND under the full e2e run
      (`-p 2` on macOS)
- [ ] No fixed ports; scratch homes cleaned up; fixture processes reaped
- [ ] No real model files required

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Four acceptance flows asserted on RECORDS (fixture request logs),
      not sleeps
- [ ] Manifest mapping correct (pre-push affected gate triggers)
- [ ] Hermeticity verified (run twice back-to-back)
