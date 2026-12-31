# Workflow Contract Self-Test (00T gate) - Implementation Leaf

> **For the implementing agent:** You are the test implementer for this leaf.
> Write the TEST SCRIPT ONLY - do NOT edit `.github/workflows/ci.yml`,
> `.github/workflows/code-quality.yml`, the `Makefile`, or any other file.
> Do NOT create `scripts/ci-shard.py`. The script must fail RED today for
> the documented reasons (missing shard matrices, missing selftest job,
> code-quality duplicates present, fmt-check + utf8 audit red). Do NOT
> commit - the orchestrator handles all git operations after review. Do NOT
> use read_file on existing source files - explore with search_files or
> terminal cat/grep. After writing a file, do NOT read it back - write once
> and stop. Report what you wrote, the RED output, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** Write `scripts/ci-contract-selftest.py` - a pure-python3
  stdlib static contract check over `.github/workflows/ci.yml`,
  `.github/workflows/code-quality.yml` and the `Makefile`, plus the
  green-baseline mirror (fmt-check + utf8 audit), assertions S7-S12.
- **Dependencies:** none (contract-only on master.md C3, C4, C6, C5 S7-S12)
- **Estimated Context:** 40K
- **Budget:** wall [35m] | tool calls [90] | thinking [full]
- **Budget exceptions:** none (`make fmt-check` ~5s per run)
- **Concurrency Group:** G0 (with the other two 00T leaves; disjoint files)

## Goal

CI-config changes are invisible to `go test`: a dropped job id, a matrix
value that does not match the `--total` passed to the partition helper, or
a helper renamed in one place and not the other all "pass" every existing
gate. This leaf ships the static contract test that reads the workflow
YAML and Makefile as TEXT (stdlib only, no PyYAML) and pins:

- S7 the green-baseline mirrors (gofmt + utf8 audit) - gates leaves 01-03,
- S8 the e2e-fast 6-shard matrix wiring - gates leaf 06,
- S9 the go-test 4-shard and go-test-race 3-shard matrices - gates leaf 07,
- S10 the new `ci-shard-selftest` job and the `ci-success` aggregate - gates leaf 06,
- S11 the Makefile shard targets + race universe + preserved unsharded targets - gates leaf 05,
- S12 the code-quality.yml hygiene contract - gates leaf 08.

## Context

- `ci.yml` today: single jobs `e2e-fast` (`run: make e2e-fast` at :313-320,
  `timeout-minutes: 60` at :297), `go-test` (`run: go test -short -count=1
  -p 2 ./...` at :214 + `make test-toolprov` at :216-220),
  `go-test-race` (package list at :175-189), `ci-success` with a 9-entry
  `needs:` at :404-416.
- `code-quality.yml` today: NO top-level `concurrency:`; jobs at 2-space
  indent: `hooks` :10, `generated-artifacts` :66, `analyzers` :152,
  `race-detector` :204, `runtime-instrumentation` :218, `build` :232
  (`needs: [hooks, analyzers]`), `test` :255 (`needs: [build]`),
  `e2e-fast` :300 (`needs: [build]`), `e2e-gui` :323.
- `scripts/ci-contract-selftest.py` runs in the new ci.yml job
  `ci-shard-selftest` (leaf 06) and is FROZEN after Phase 0 - leaves 05-08
  must not edit it.

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `.github/workflows/ci.yml:25-27` - top-level `concurrency:` (keep; this is the pattern code-quality.yml lacks).
- `.github/workflows/ci.yml:145-189` - `go-test-race` job + its 16 package patterns (:175-189).
- `.github/workflows/ci.yml:192-220` - `go-test` job (`go test -short` at :214, `make test-toolprov` at :220).
- `.github/workflows/ci.yml:290-320` - `e2e-fast` job (`timeout-minutes: 60` :297, `run: make e2e-fast` :320).
- `.github/workflows/ci.yml:404-419` - `ci-success` (`name: CI success` :405, `needs:` :407-416, 9 entries).
- `.github/workflows/ci.yml:1-28` - `on:` + concurrency block (head of file).
- `.github/workflows/code-quality.yml:9-16` - `jobs:` + `hooks` (no concurrency above it).
- `.github/workflows/code-quality.yml:204-216` - `race-detector` (3 packages: cluster, queue, bus).
- `.github/workflows/code-quality.yml:255-298` - `test` (Unit Tests), `:300-321` - `e2e-fast`, `:323-353` - `e2e-gui`.
- `Makefile:704` `test:`, `:732` `test-toolprov:`, `:1884` `.PHONY: e2e-fast ...`, `:1889-1890` `e2e-fast:` recipe, `:1892` `e2e-fast-area:`.
- `scripts/fmt-check.sh` exists; `make fmt-check` (`Makefile:957`) invokes it.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/ci-contract-selftest.py   # python3, stdlib only, executable optional
  assertions S7..S12 per master.md ### C5:
  prints "PASS: S<n> <text>" or "FAIL: S<n> <text>" for each; runs all;
  exit 0 iff all pass; runs from repo root (chdir to script dir's parent)
  no PyYAML import; no subprocess other than: bash scripts/fmt-check.sh,
  python3 scripts/audit-utf8-byte-arithmetic.py, make -n <target> ...
```

### What This Leaf Consumes

- [C3] Makefile `CI_SHARD_INDEX`, `CI_SHARD_TOTAL`, `CI_SHARD_WEIGHTS`,
  `RACE_PACKAGE_PATTERNS`, targets `e2e-fast-shard`, `go-test-shard`,
  `go-test-race-shard`, `e2e-fast`.
- [C4] ci.yml job ids, matrix shard lists, step commands, `ci-shard-selftest`,
  `ci-success.needs` (10 ids).
- [C6] code-quality.yml concurrency block + removed/kept job ids.
- [C5 S7-S12] the assertion list and semantics.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Harness + YAML-as-text job-block parser (`^  <job-id>:$` starts a block, ends at next `^  \S` line; skip comment lines) | Create: `scripts/ci-contract-selftest.py` | `python3 scripts/ci-contract-selftest.py; echo "exit=$?"` | Script reports FAIL S7-S12, exits non-zero | exit 0 with all PASS | Given both workflows; When the parser returns a block for `ci-success`; Then the block text contains `needs:` and `name: CI success` |
| T2 | S7: `bash scripts/fmt-check.sh` exit 0; `python3 scripts/audit-utf8-byte-arithmetic.py` exit 0 | same file | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S7'` | fmt-check lists 5 files (exit 1); audit exits 1 | `PASS: S7` | Given the tree after leaves 01-03 land; When S7 shells out to both commands; Then both exit 0 |
| T3 | S8 + S9: matrix/step assertions for e2e-fast (6), go-test (4), go-test-race (3) incl. toolprov `if: matrix.shard == 1` and timeouts | same file | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S(8\|9)'` | no `matrix:` block in any of the three jobs today | `PASS: S8`, `PASS: S9` | Given ci.yml; When the blocks are scanned; Then each job has the pinned shard list, the exact `make ...-shard CI_SHARD_TOTAL=<N> CI_SHARD_INDEX=${{ matrix.shard }}` step line, and the pinned timeout-minutes |
| T4 | S10: ci-shard-selftest job (env + both commands), ci-success 10-entry needs (exact set, no dupes, `name: CI success`), no whole-tier `make e2e-fast` step, shard jobs `runs-on: ubuntu-latest`, e2e-fast `filter: blob:none` | same file | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S10'` | job absent; needs has 9 entries; `run: make e2e-fast` present at :320 | `PASS: S10` | Given ci.yml; When S10 parses `ci-success.needs` as a list of ids; Then it equals the 10 pinned ids with no duplicates and no step invokes bare `make e2e-fast` |
| T5 | S11: `make -n` dry-run for the three shard targets (exit 0, stdout contains `scripts/ci-shard.py select`, `--total N`, `--index 1`), `RACE_PACKAGE_PATTERNS` contains cluster+bus, `^e2e-fast:` + its recipe line preserved, `^test:`/`^test-toolprov:` present | same file | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S11'` | targets and var do not exist yet (`make -n` exits 2) | `PASS: S11` | Given the Makefile; When `make -n <target> CI_SHARD_TOTAL=N CI_SHARD_INDEX=1` runs; Then stdout names the helper with the right total/index, and the unsharded targets still exist |
| T6 | S12: code-quality.yml concurrency + removed ids absent + kept ids present + no `needs:` on removed ids + e2e-gui command | same file | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S12'` | no `concurrency:`; `test`/`e2e-fast`/`race-detector` still present | `PASS: S12` | Given code-quality.yml; When S12 parses job ids at 2-space indent; Then `{test, e2e-fast, race-detector}` are absent, `{hooks, generated-artifacts, analyzers, runtime-instrumentation, build, e2e-gui}` are present, and a top-level `concurrency:` block sets `cancel-in-progress: true` |

Pinned matching details (so leaves 05-08 produce text this parser matches):
1. Matrix regex: `^\s+shard:\s*\[\s*1\s*,\s*2\s*,\s*3\s*,\s*4\s*(?:,\s*5\s*,\s*6\s*)?\]\s*$`
   - parse the bracket list into ints, compare to `[1..N]` and to the `N`
   in `CI_SHARD_TOTAL=N` inside the same job block; they must be equal.
2. Step-command regex: `make\s+e2e-fast-shard\s+CI_SHARD_TOTAL=6\s+CI_SHARD_INDEX=\$\{\{\s*matrix\.shard\s*\}\}`
   (same shape for `go-test-shard` 4 and `go-test-race-shard` 3). Allow
   either one or more spaces between tokens, nothing else.
3. Job ids: match `^  ([A-Za-z0-9_-]+):\s*$` at exactly 2-space indent
   inside the `jobs:` section (skip lines that are comments).
4. `needs:` may be a block list (`- id` lines) or an inline list
   (`needs: [a, b]`) - handle BOTH (ci-success currently uses a block
   list). Compare as a set AND check length == 10 for duplicates.
5. Whole-tier check: regex `\bmake\s+e2e-fast(?!-)` applied to non-comment
   lines of ci.yml must find no match (`make e2e-fast-area` /
   `e2e-affected-area` are fine; code-quality.yml e2e-gui is out of this
   check's scope).
6. `make -n` must be invoked with `cwd` = repo root and env inherited; treat
   exit != 0 as FAIL for S11 (do not swallow stderr - include it in the
   FAIL line, truncated).
7. S7's subprocess calls use `sys.executable` for the python audit call
   (`[sys.executable, "scripts/audit-utf8-byte-arithmetic.py"]`).

## Self-Verification Checklist

- [ ] `scripts/ci-contract-selftest.py` exists at the exact path, starts
      with `#!/usr/bin/env python3`, stdlib-only imports
- [ ] Assertions S7-S12 match master.md ### C5 exactly, one PASS/FAIL line
      each, all run, exit non-zero if any failed
- [ ] No PyYAML import anywhere
- [ ] RED today for the documented reasons (report the actual FAIL lines)
- [ ] Only the new script is created; nothing else touched
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `scripts/ci-contract-selftest.py` (created)
2. **Verify command + output:** `python3 scripts/ci-contract-selftest.py; echo "exit=$?"` - paste the full PASS/FAIL block (expected RED: S7-S12 FAIL on today's tree)
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Test-only: ci.yml, code-quality.yml, Makefile untouched
- [ ] S7-S12 semantics match master.md ### C5 (exact id sets, 10-entry
      needs, 1.5-bound not applicable here, timeouts 20/15/15,
      `MEEPT_SELFTEST_REQUIRE_GO: "1"`, `filter: blob:none`)
- [ ] Parser handles BOTH block-list and inline `needs:` forms; job blocks
      are delimited at 2-space indent, not by a fragile substring search
- [ ] Negative assertions are real: if a job id were re-added to
      code-quality.yml the test would fail (the `^  <id>:$` regex is
      anchored)
- [ ] No debug artifacts, no TODO, no line-number corruption
- [ ] `git status --short` shows only `scripts/ci-contract-selftest.py`

Output: APPROVED or specific gaps with file + line references.

## Notes

- Leaves 05 (Makefile), 06 (ci.yml e2e/selftest/aggregate), 07 (ci.yml
  go-test/race) and 08 (code-quality.yml) are the implementers that turn
  S8-S12 green. This leaf writes the contract test only.
- `make -n` prints recipes without executing them, so S11 is cheap and
  safe to run in the selftest job.
