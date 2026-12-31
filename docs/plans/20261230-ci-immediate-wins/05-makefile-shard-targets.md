# Makefile Shard Targets - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate scripts
> `scripts/ci-shard-selftest.sh` and `scripts/ci-contract-selftest.py`
> ALREADY EXIST and are committed - your job is to make S3 and S11 pass;
> do NOT delete, skip, weaken, or rewrite them, and do NOT touch any
> workflow file. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat/grep. After writing a file, do
> NOT read it back - write once and stop. Report what you built, files
> touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Add `CI_SHARD_INDEX/CI_SHARD_TOTAL/CI_SHARD_WEIGHTS`,
  `RACE_PACKAGE_PATTERNS`, and the three `*-shard` targets to the Makefile.
  Existing targets stay byte-identical.
- **Dependencies:** 04-shard-partition-helper (script + weights must exist)
- **Estimated Context:** 30K
- **Budget:** wall [25m] | tool calls [70] | thinking [full]
- **Budget exceptions:** optional `make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=1` smoke (~4m) - declared bounded sweep
- **Concurrency Group:** G2 (alone; Makefile is a single-writer file)

## Goal

CI's three sharded matrices (leaves 06/07) must not embed the partition
logic in YAML. This leaf adds three Makefile targets that pipe `go list`
through `scripts/ci-shard.py select` and run `go test` on the selected
packages, plus the variable block they share and the single source of the
race package universe (`RACE_PACKAGE_PATTERNS`). The unsharded targets
(`e2e-fast`, `e2e-fast-area`, `e2e-affected`, `e2e-affected-area`, `test`,
`test-toolprov`, `fmt`, `fmt-check`) are untouched.

## Context

- `Makefile:190-203` - the `TEST_PACKAGE_PARALLELISM` comment block and
  `GO_TEST_PACKAGE_FLAGS := -p $(TEST_PACKAGE_PARALLELISM)` (:203).
- `Makefile:1884` - `.PHONY: e2e-fast e2e-fast-area e2e-affected e2e-affected-area`.
- `Makefile:1889-1890` - `e2e-fast: e2e-clean-tmp` + `go test -tags e2e -count=1 ./e2e/... -p 2`.
- `Makefile:1858-1859` - `.PHONY: e2e-clean-tmp` + `e2e-clean-tmp:` (prerequisite of the shard target, same as e2e-fast).
- Contract master.md ### C3 (names, defaults, recipe rules) and ### C5 S11
  (what the contract selftest greps).

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `Makefile:190-203` - parallelism comment + `TEST_PACKAGE_PARALLELISM ?= 2` (:202) + `GO_TEST_PACKAGE_FLAGS := -p $(TEST_PACKAGE_PARALLELISM)` (:203).
- `Makefile:704-708` - `test:` target (do not touch).
- `Makefile:732-734` - `test-toolprov:` target (do not touch).
- `Makefile:1858-1859` - `.PHONY: e2e-clean-tmp` / `e2e-clean-tmp:`.
- `Makefile:1884` - `.PHONY: e2e-fast e2e-fast-area e2e-affected e2e-affected-area`.
- `Makefile:1889-1890` - `e2e-fast:` recipe (must survive byte-identically).
- `Makefile:1892` - `e2e-fast-area:`; `:1899` - `e2e-affected:`; `:1907` - `e2e-affected-area:`.
- `Makefile` has no `CI_SHARD_*`, no `RACE_PACKAGE_PATTERNS`, no `*-shard` target today.
- `scripts/ci-shard.py` (leaf 04) provides `select --total N --index I --weights FILE --packages -`.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```make
CI_SHARD_INDEX   ?= 1
CI_SHARD_TOTAL   ?= 0
CI_SHARD_WEIGHTS ?= scripts/ci-shard-weights.json
RACE_PACKAGE_PATTERNS := ./internal/agent/... ./internal/llm/... ./internal/memory/... ./internal/comm/http/... ./internal/rpc/... ./internal/queue/... ./internal/task/... ./internal/services/... ./internal/security/... ./internal/scheduler/... ./internal/code/... ./internal/pty/... ./internal/tts/... ./internal/cluster/... ./internal/bus/... ./pkg/...

e2e-fast-shard:      # go list -tags e2e ./e2e/...   -> select -> go test -tags e2e -count=1 -p 2 <pkgs>
go-test-shard:       # go list ./...                 -> select -> go test -short -count=1 $(GO_TEST_PACKAGE_FLAGS) <pkgs>
go-test-race-shard:  # go list $(RACE_PACKAGE_PATTERNS) -> select -> go test -race -count=1 $(GO_TEST_PACKAGE_FLAGS) <pkgs>
```

### What This Leaf Consumes

- [C1] `scripts/ci-shard.py select --total N --index I --weights FILE --packages -`
- [C3] the variable names/defaults and the recipe rules above
- [C5 S11] the `make -n` + grep assertions that define done

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add the variable block after `GO_TEST_PACKAGE_FLAGS` (:203) | Modify: `Makefile` (after :203) | `make -p -n 2>/dev/null \| grep -E '^(CI_SHARD_TOTAL|CI_SHARD_INDEX|CI_SHARD_WEIGHTS|RACE_PACKAGE_PATTERNS)'` | vars undefined today | four assignment lines printed | Given the Makefile; When parsed; Then the four variables exist with the pinned defaults |
| T2 | Add the three `*-shard` targets after the `e2e-fast:` recipe (:1890) and extend `.PHONY` at :1884 | Modify: `Makefile` (:1884, after :1890) | `make -n e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=1` | target absent -> `make: *** No rule to make target` exit 2 | exit 0; printed recipe contains `scripts/ci-shard.py select`, `--total 6`, `--index 1` | Given `make -n e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=1`; When make prints the recipe; Then the printed command pipes `go list -tags e2e ./e2e/...` into `python3 scripts/ci-shard.py select` and runs `go test -tags e2e -count=1 -p 2` |
| T3 | Same for `go-test-shard` and `go-test-race-shard` (race uses `go list $(RACE_PACKAGE_PATTERNS)`) | same | `make -n go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=1` and `make -n go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=1` | targets absent | both exit 0 with `--total 4` / `--total 3` in the printed recipe | Given the two targets; When dry-run with total 4 / 3; Then the printed commands use `-short` / `-race`, each with `$(GO_TEST_PACKAGE_FLAGS)` |
| T4 | Run both gate scripts | same | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S11'` and `bash scripts/ci-shard-selftest.sh` | S11 FAIL (no targets/var); S3 FAIL (RACE_PACKAGE_PATTERNS missing) | `PASS: S11`; `scripts/ci-shard-selftest.sh` fully PASS incl. S3 | Given the Makefile additions; When the gates run; Then S11 passes and the race universe shrinks no coverage |
| T5 | Confirm nothing existing moved | same | `git diff -- Makefile` then `grep -n '^e2e-fast:' -A1 Makefile` then `make -n e2e-fast` | n/a | diff is additions-only; `e2e-fast` recipe is still `go test -tags e2e -count=1 ./e2e/... -p 2` | Given the diff; When reviewed; Then no existing recipe line or variable changed |

Exact recipe text (pinned so S11 and the workflow leaves match):

```make
# CI shard targets (scripts/ci-shard.py; docs/plans/20261230-ci-immediate-wins).
# CI_SHARD_TOTAL=0 (default) makes ci-shard.py exit 2 - inert unless the
# caller passes a shard count. The unsharded local targets above are unchanged.
e2e-fast-shard: e2e-clean-tmp
	@pkgs=$$(go list -tags e2e ./e2e/... | python3 scripts/ci-shard.py select --total $(CI_SHARD_TOTAL) --index $(CI_SHARD_INDEX) --weights $(CI_SHARD_WEIGHTS) --packages -) && \
	[ -n "$$pkgs" ] && go test -tags e2e -count=1 -p 2 $$pkgs

go-test-shard:
	@pkgs=$$(go list ./... | python3 scripts/ci-shard.py select --total $(CI_SHARD_TOTAL) --index $(CI_SHARD_INDEX) --weights $(CI_SHARD_WEIGHTS) --packages -) && \
	[ -n "$$pkgs" ] && go test -short -count=1 $(GO_TEST_PACKAGE_FLAGS) $$pkgs

go-test-race-shard:
	@pkgs=$$(go list $(RACE_PACKAGE_PATTERNS) | python3 scripts/ci-shard.py select --total $(CI_SHARD_TOTAL) --index $(CI_SHARD_INDEX) --weights $(CI_SHARD_WEIGHTS) --packages -) && \
	[ -n "$$pkgs" ] && go test -race -count=1 $(GO_TEST_PACKAGE_FLAGS) $$pkgs
```

Rules to respect:
- `$$(...)` not `$(shell ...)` - selection must happen at recipe time.
- Recipe indentation MUST be a single TAB (not spaces).
- Empty selection or a non-zero `ci-shard.py` exit must fail the recipe
  WITHOUT running `go test` (the `&&` chain does this because the
  assignment inherits the command substitution's status).
- Do NOT change `e2e-fast`, `e2e-fast-area`, `e2e-affected`,
  `e2e-affected-area`, `test`, `test-toolprov`, `fmt`, `fmt-check`, or
  `TEST_PACKAGE_PARALLELISM`/`GO_TEST_PACKAGE_FLAGS`.

Optional smoke (declared gate exception, ~4 minutes):
`make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=1` - expect a green
subset run over roughly a quarter of the packages. Paste the summary line
and confirm the package count is far below 216 (e.g. `-` lines). Skip it if
the leaf wall is already > 25m; the CI run is the real proof.

## Self-Verification Checklist

- [ ] Four variables present with pinned values (`make -p -n` grep)
- [ ] Three targets present, `.PHONY` extended, recipes use TAB + `$$(...)`
- [ ] `make -n` dry-runs for all three targets exit 0 with the right `--total`/`--index`
- [ ] `python3 scripts/ci-contract-selftest.py` shows `PASS: S11`
- [ ] `bash scripts/ci-shard-selftest.sh` fully PASS (S3 race arm included)
- [ ] `git diff -- Makefile` is additions-only; no existing recipe line changed
- [ ] Only `Makefile` modified
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `Makefile`
2. **Verify command + output:** the three `make -n` outputs (first 3 lines each), `python3 scripts/ci-contract-selftest.py | grep S11`, `bash scripts/ci-shard-selftest.sh` exit code, `git diff --stat -- Makefile`
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Variable names/defaults match C3 exactly; `RACE_PACKAGE_PATTERNS` lists cluster and bus
- [ ] Recipes: TAB indent, `$$(...)`, `&&` chain, no `go test` on empty selection
- [ ] `git diff -- Makefile` contains no removed lines (additions only)
- [ ] `e2e-fast` recipe unchanged (`go test -tags e2e -count=1 ./e2e/... -p 2`)
- [ ] Both gate scripts pass without modification (`git diff -- scripts/` empty)
- [ ] No debug artifacts, no TODO, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- `RACE_PACKAGE_PATTERNS` reproduces ci.yml's current 14 patterns
  (:175-189) at the time of authoring plus `./internal/cluster/...` and
  `./internal/bus/...`; leaf 07 removes the inline list from ci.yml and
  calls `make go-test-race-shard` instead, so this variable becomes the
  only copy.
