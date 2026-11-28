# deps-llama-swap: Make Targets + Install Script - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** `deps-llama-swap` + `deps-llama-swap-check` Makefile targets
  backed by `scripts/install-llama-swap.sh`, mirroring the llama.cpp
  pattern.
- **Dependencies:** none
- **Estimated Context:** 35K
- **Concurrency Group:** A
- **Audit references:** master.md R2

## Goal

`make deps` gains an optional llama-swap install: a check target wired
into `deps` that verifies presence/version and an install target that
fetches the official static binary release into `$(MEEPT_DEPS)/bin`.
llama-swap is OPTIONAL infrastructure (like models, unlike Go modules):
absence is a warn-and-skip unless forced.

## Context

- `scripts/install-llama-cpp.sh` - the pattern: `check|install` argv
  modes, env overrides (MEEPT_DEPS, LLAMA_CPP_PREFIX, LLAMA_CPP_MIN_BUILD,
  LLAMA_CPP_METHOD), graceful skip unless MEEPT_LLAMA_REQUIRE=1.
- `Makefile:365-403` - deps wiring; `deps: deps-go deps-llama-check`.
- llama-swap releases: github.com/mostlygeek/llama-swap/releases, single
  static binary per OS/arch (darwin arm64/amd64, linux amd64/arm64), MIT.

## Verified Anchors

- [Makefile:365] - `deps: deps-go deps-llama-check`
- [Makefile:377-403] - deps-go / deps-llama-check / deps-llama bodies
  (env-var passing style to replicate)
- [scripts/install-llama-cpp.sh] - full structure to mirror

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Make targets `deps-llama-swap` (install) and `deps-llama-swap-check`
  (verdict), plus `LLAMA_SWAP_PREFIX` / `LLAMA_SWAP_MIN_RELEASE`
  variables.
- `scripts/install-llama-swap.sh` with `check|install` modes and env:
  MEEPT_DEPS, LLAMA_SWAP_PREFIX, LLAMA_SWAP_MIN_RELEASE,
  LLAMA_SWAP_REQUIRE (mirrors MEEPT_LLAMA_REQUIRE semantics).

### What This Leaf Consumes

- C1 indirectly (BinaryPath default resolves PATH then
  `$(MEEPT_DEPS)/bin/llama-swap`). The daemon leaf wires resolution; this
  leaf only installs to the canonical prefix.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Write install script: check mode (PATH then prefix lookup, version floor via `llama-swap --version` vs LLAMA_SWAP_MIN_RELEASE), install mode (detect OS/arch, fetch release asset, install to $${MEEPT_DEPS}/bin, verify exec bit + version), graceful skip + exit 0 unless LLAMA_SWAP_REQUIRE=1 | Create: scripts/install-llama-swap.sh | `bash scripts/install-llama-swap.sh check; echo $$?` | script missing (gate T3 red) | exit 0 + verdict line | Given no binary; When check; Then prints MISSING, exit 0 (exit 1 with REQUIRE=1) |
| T2 | Makefile targets: deps-llama-swap-check + deps-llama-swap mirroring deps-llama-check/deps-llama env-passing style; wire check into `deps:` line as `deps-llama-swap-check` | Modify: Makefile (deps line 365 + new targets near 403) | `make deps-llama-swap-check` | target missing | verdict printed, exit 0 | Given Makefile; When run targets; Then script invoked with env vars |
| T3 | Version floor variable: set LLAMA_SWAP_MIN_RELEASE to a pinned release tag in the Makefile (document choice in target comment) | Modify: Makefile | `grep LLAMA_SWAP_MIN_RELEASE Makefile` | n/a (new) | variable present | - |

## Self-Verification Checklist

- [ ] Gate test e2e/suites/llama-swap/deps_check_test.go passes GREEN
- [ ] Script is `set -euo pipefail`; handles darwin arm64/amd64 + linux
- [ ] No network call during `check` mode
- [ ] Graceful skip semantics verified (deps must not fail on machines
      that never use local models)
- [ ] gofmt n/a; shellcheck-free manual read-through done

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] check mode makes zero network requests
- [ ] install mode pins + verifies version floor
- [ ] REQUIRE=1 forces failure semantics match llama.cpp script
- [ ] Makefile targets mirror existing style (no new macros)
- [ ] Gate test untouched (`git diff` on gate test files empty)
