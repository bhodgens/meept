# Test Gate: Verification - Test-Only Leaf

> **For the implementing agent:** You are the test-gate implementer.
> Write TESTS ONLY. Tests must FAIL RED for missing-implementation or
> missing-doc reasons. Do NOT commit. Do NOT use read_file on existing
> source files - explore with search_files or terminal cat. Write once,
> do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** e2e skeleton tests for the four acceptance flows + configui
  round-trip tests + docs presence checks.
- **Dependencies:** branch 02 contracts frozen
- **Estimated Context:** 40K
- **Concurrency Group:** A
- **Audit references:** orchestrator Test Gate F11-F14

## Goal

Commit-ready failing tests that pin the acceptance flows end-to-end
against the fake llama-swap fixture, plus configui/docs assertions.

## Context

- `e2e/suites/llama-swap/` - fixture + boot tests from branch 02 gate;
  extend, do not duplicate.
- `internal/configui/sections_models_test.go` - field round-trip pattern.
- `docs/workflows/` - existing page structure.

## Verified Anchors

- [e2e/manifest.json] - suite/case shape
- [internal/configui/sections_models_test.go:51-152] - lifecycle field
  round-trip tests (SpawnCommand Set/Get)

## Interface Contracts (From Parent)

Consumes C1-C4, C8. Exposes test files only.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Boot flow e2e skeleton: swap-enabled fixture boot -> one child, YAML exists, health green, status shows RunningModels; cloud-only -> no spawn | Extend: e2e/suites/llama-swap/boot_test.go (+manifest) | `go test -tags e2e ./e2e/ -run LlamaSwapBoot` | missing cases | pass after 01 | per F11 |
| T2 | Dynamic-load + TTL e2e skeleton: request to unloaded model -> fixture records upstream start; idle past ttl -> fixture records unload call (fake fixture simulates both; real-ttl shortened via config) | Extend: e2e/suites/llama-swap/ttl_test.go (+manifest) | `go test -tags e2e ./e2e/ -run LlamaSwapTTL` | missing | pass after 01 | per F12 |
| T3 | Teardown e2e skeleton: session archive -> erase recorded at /upstream/<id>/slots/0?action=erase | Extend: e2e/suites/llama-swap/teardown_test.go (+manifest) | `go test -tags e2e ./e2e/ -run LlamaSwapTeardown` | missing | pass after 01 | per F13 |
| T4 | Configui round-trip + docs presence tests | Create: internal/configui/sections_llamaswap_test.go; e2e or unit doc-check (grep-based) | `go test ./internal/configui/ -run LlamaSwap` | missing | pass after 02 | Given field set; When Get; Then value; docs file exists with required sections |

## Self-Verification Checklist

- [ ] RED failures trace to missing implementation only
- [ ] Manifest entries valid; suite hermetic
- [ ] No implementation code; gate edits none

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **RED evidence:** [output]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Four flows covered (boot, load+ttl, teardown, cloud-only negative)
- [ ] Fixtures hermetic; manifest valid
- [ ] Tests compile to missing-symbol RED only
