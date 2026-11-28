# Test Gate: Foundation - Test-Only Leaf

> **For the implementing agent:** You are the test-gate implementer for
> this leaf. Write TESTS ONLY. No implementation. Tests must FAIL RED for
> missing-implementation reasons (missing package, missing symbols, missing
> config fields). Do NOT commit - the orchestrator handles all git
> operations. Do NOT use read_file on existing source files - explore with
> search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Write every unit test the branch's Test Gate matrix names,
  against the CONTRACTS ONLY (not any implementation).
- **Dependencies:** none
- **Estimated Context:** 45K
- **Concurrency Group:** A
- **Audit references:** master.md Test Gate F1-F3

## Goal

Commit-ready failing tests that pin: (a) the deps check/install script
behavior, (b) the `LlamaSwapConfig` schema defaults and JSON5 round-trip,
(c) the generator's contract (C2) including classifier preload and error
paths. The implementation leaves then make these pass without editing
them.

## Context

- `internal/config` - JSON5 config package; ModelsConfig lives here; see
  existing config loading tests for the decode pattern.
- `internal/llm/llamaswap` - NEW package the generator leaf creates.
- `scripts/install-llama-cpp.sh` - pattern reference for the new script
  interface (check|install modes, env overrides, exit codes).

## Verified Anchors

- [internal/config/models.go] - ModelsConfig + ProviderConfig decode
  (grep `type ModelsConfig`, `type ProviderConfig` for exact lines).
- [scripts/install-llama-cpp.sh:1-60] - check-mode contract: `check`
  argument, MEEPT_DEPS/LLAMA_CPP_PREFIX env, MEEPT_LLAMA_REQUIRE=1 forces
  non-zero exit when missing.
- [Makefile:365-403] - `deps`, `deps-llama-check`, `deps-llama` targets.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test files only:
- `internal/config/llamaswap_schema_test.go`
- `internal/llm/llamaswap/generate_test.go`
- `e2e/suites/llama-swap/deps_check_test.go` (//go:build e2e) - script
  smoke: runs the check script against a fixture dir.

### What This Leaf Consumes

- C1 LlamaSwapConfig field names (Enabled, Port, GlobalTTLSeconds,
  ConfigPath, BinaryPath; JSON5 key `llama_swap`)
- C2 Generated YAML shape (healthCheckTimeout, globalTTL, models with
  cmd/ttl, hooks.preload)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Schema tests: defaults (Port 8090, GlobalTTLSeconds 600, ConfigPath under MEEPT_HOME/run), inert-absent decode, explicit enabled=true round-trip | Create: internal/config/llamaswap_schema_test.go | `go test ./internal/config/ -run LlamaSwap` | FAIL: no `llama_swap` field / LlamaSwapConfig type | PASS after 02 | Given models.json5 with llama_swap block; When decode; Then fields match C1 |
| T2 | Generator goldens: shipped-config fixture -> exact C2 YAML (banner, healthCheckTimeout 300, globalTTL from cfg, per-model cmd/ttl, hooks.preload classifier ID); nil-nil when zero lifecycle providers; error when spawn_command lacks --port; MODEL_PATH expansion | Create: internal/llm/llamaswap/generate_test.go | `go test ./internal/llm/llamaswap/` | FAIL: package missing | PASS after 03 | Given fixture providers; When Generate; Then bytes equal golden |
| T3 | Deps script smoke: check mode OK verdict with fixture binary present; MISSING verdict + exit 0 without require; exit 1 with MEEPT_LLAMA_REQUIRE=1 | Create: e2e/suites/llama-swap/deps_check_test.go (//go:build e2e) + manifest entry llama-swap-1 | `go test -tags e2e ./e2e/ -run LlamaSwapDepsCheck` | FAIL: script missing | PASS after 01 | Given fixture prefix; When run script check; Then expected verdict/exit |

Manifest entry: add to `e2e/manifest.json` suite `llama-swap`, case id
`llama-swap-1` (deps check), per the `meept-e2e-harness` skill shape.

## Self-Verification Checklist

- [ ] All tests compile EXCEPT where they reference not-yet-existing
      symbols (that IS the RED state) - compilation failures must trace to
      missing implementation symbols only, never test bugs
- [ ] Golden YAML uses C2 verbatim key names
- [ ] No implementation code written
- [ ] No line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **RED evidence:** [go test output showing missing-symbol failures]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Tests fail RED for missing-implementation reasons only
- [ ] Golden fixture matches C2 exactly
- [ ] e2e file has //go:build e2e + manifest entry
- [ ] No implementation smuggled in
