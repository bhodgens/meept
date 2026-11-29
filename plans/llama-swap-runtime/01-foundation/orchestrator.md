# Foundation (deps, config schema, YAML generator) - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch leaf agents, review in-session, re-dispatch on gaps, track
> completion. Do NOT implement code yourself.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 4 (00T-tests, 01-deps-install, 02-config-schema, 03-generator)
- **Scope:** Make llama-swap installable via `make deps`, add the config
  schema, and generate llama-swap YAML from models.json5.

## Goal

Everything needed BEFORE the daemon changes: the binary install path, the
`LlamaSwapConfig` schema, and the generator that turns models.json5
lifecycle blocks into llama-swap config with classifier preloading.

## Architecture

The install script mirrors `scripts/install-llama-cpp.sh` (check + install
modes, version floor, MEEPT_DEPS prefix). The schema is inert by default
(absent llama_swap block = feature off - repo invariant: absent config is
inert). The generator is a pure function over (providers, llamaSwapConfig)
returning YAML bytes + the model-ID list; golden tests pin drift.

## Interface Contracts

See master.md C1 (LlamaSwapConfig) and C2 (generated YAML shape). This
branch OWNS C1 and C2. The generator exposes to branch 02:

```
// internal/llm/llamaswap (owned by 03-generator.md)
type Generated struct {
    YAML      []byte   // full config file content (banner included)
    ModelIDs  []string // sorted model IDs written into models:
    ProxyPort int
    Preloaded []string // model IDs in hooks.preload (classifier chain)
}
func Generate(providers *llm.ProvidersConfig, models *config.ModelsConfig, cfg config.LlamaSwapConfig) (*Generated, error)
// Error when: cfg.Enabled false is NOT an error (returns nil, nil);
// no lifecycle providers -> nil, nil (caller decides inert);
// spawn_command missing a --port token -> error (cannot route).
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00T-tests.md | leaf (gate) | none | 45K | A |
| 01 | 01-deps-install.md | leaf | none | 35K | A |
| 02 | 02-config-schema.md | leaf | none | 40K | A |
| 03 | 03-generator.md | leaf | 02 (C1 types) | 60K | B |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-tests.md first: tests only, RED for missing-implementation
reasons (generator package missing, schema fields missing). Validate
in-session against the Test Gate matrix below; delta protocol applies;
commit gate tests; mark leaves TESTS_VALIDATED.

### Phase 1: Dispatch Group A (00T passes gate validation first)

01-deps-install and 02-config-schema are file-disjoint (Makefile+scripts
vs internal/config) - dispatch together.

### Phase 2: Dispatch Group B

03-generator after 02 is REVIEWED (needs C1 types compiled).

### Phase 3: Branch Integration

`go build ./... && go test ./internal/config/... ./internal/llm/llamaswap/...`,
generator goldens pass, deps check script runs green on a machine with
llama-swap absent + MEEPT_LLAMA_REQUIRE unset (skips gracefully). Commit
integration fixes if any. Report COMPLETE to master.

## Review Checklist

- [ ] All tasks from each leaf implemented; gate tests untouched
- [ ] C1/C2 contracts exact (field names, JSON5 keys, YAML keys)
- [ ] Schema inert when absent (no default-on behavior)
- [ ] Generator error paths return errors, never partial YAML
- [ ] No debug artifacts, no line-number corruption
- [ ] gofmt clean; package tests green

Output: APPROVED or specific gaps.

## Coding Conventions

See master.md Coding Conventions. Additions:
- Scripts are bash, `set -euo pipefail`, mirror install-llama-cpp.sh
  structure and env-var names (MEEPT_DEPS, LLAMA_SWAP_PREFIX, ...).
- Generator is pure (no I/O); file writing lives in the daemon leaf.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-tests.md | TESTS_VALIDATED | 1 | RED verified in-session; u1000 gate blocks non-compiling staged sets, so gate files land WITH their implementation leaves (documented deviation) |
| 01-deps-install.md | COMPLETE | 1 | dbe5575e5; symlink bridge e2e/scripts/ for frozen gate path bug (issue noted for gate fix upstream) |
| 02-config-schema.md | COMPLETE | 1 | 97e7d7057; ResolvedGlobalTTLSeconds name from frozen gate (doc typo) |
| 03-generator.md | COMPLETE | 2 | 74ff4fd81 + manifest residual 2d3451cbc; port-desc deterministic order + verbatim-unresolvable tokens pinned by goldens; DefaultModel rule inert for shipped config (documented) |

## Integration Test Plan

1. `go build ./...` green.
2. `go test ./internal/config/... ./internal/llm/llamaswap/...` green.
3. `make deps-llama-swap-check` prints a clear MISSING/OK verdict and
   exits 0 without MEEPT_LLAMA_REQUIRE; exits 1 with it set and binary
   missing.
4. Golden drift test: generated YAML for the shipped config/models.json5
   matches the committed golden byte-for-byte.

## Test Gate

Test leaf: 00T-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | install/check script verdicts | 01 T1-T3 | script smoke in gate | n/a | PENDING |
| F2 | LlamaSwapConfig defaults + JSON5 round-trip | 02 T1-T2 | config tests | n/a | PENDING |
| F3 | Generate(): happy path, hooks.preload, no-lifecycle nil, missing port error, ttl mapping | 03 T1-T5 | generator goldens | n/a | PENDING |

Delta log: (none)

## Notes

- llama-swap releases: single static binary per platform from GitHub
  releases. Install into `$(MEEPT_DEPS)/bin` (same prefix idea as
  LLAMA_CPP_PREFIX) and ALSO check PATH - spawn_command uses the resolved
  path or bare name per C3.
- models.json5 lifecycle spawn_command tokens pass through
  `${MODEL_PATH}` expansion in internal/llm today; the generator must
  expand them the same way (reuse `expandSpawnVar` semantics; if
  unexported, replicate and unit-pin, do not export casually).
- The generator needs the classifier-chain model IDs. Source:
  `classifierChainRefs` logic in internal/daemon/classifier_boot_gate.go
  (alias members whose provider carries lifecycle on loopback). That
  helper lives in package daemon - REPLICATE the resolution inputs, do not
  import daemon. Contract: generator accepts a `preloadModelIDs []string`
  parameter computed by the caller (branch 02 leaf 03 wires it); the
  generator itself stays policy-free.
