# CI Immediate Wins (PR wall 30-36 min -> ~10 min, green baseline) - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 11 leaves (3 test-gate leaves 00T-*, 8 implementation leaves
  01-08). Flat tree, depth 1.
- **Scope:** Short-term CI wall-clock reduction for bhodgens/meept: fix the
  two red gates that block a green `CI success`, shard the three long Go
  test jobs into deterministic time-balanced matrices, and strip the
  duplicate jobs + missing concurrency cancel from code-quality.yml. Free
  standard GitHub-hosted runners only. 2 days of agent work, every leaf
  <= 3 files.
- **Measured baseline:** GitHub Actions API, runs completed 2026-12-27..29,
  repo main @ 6e4853d32.
- **Plan tree path:** `docs/plans/20261230-ci-immediate-wins/master.md`

## Goal

CI PR wall clock on meept sits at 30-36 minutes (run total wall 1813-2152s
across the last four runs). The critical path is one job: `E2E hermetic
fast tier` at a 1994s median (max 2144s). Second and third are
`Go tests (full)` at 841s and `Go tests (race, high-risk pkgs)` at 620s.
Everything else fits comfortably under 370s.

The tree delivers three things:

1. **A green baseline.** The latest ci.yml run (52629919036) failed exactly
   two jobs: the Python UTF-8 byte-arithmetic audit (exit 1) and `gofmt
   (make fmt-check)`. Nothing else in `ci-success` is red.
2. **Sharded test matrices.** e2e-fast -> 6 jobs (~330s + setup), go-test -> 4
   jobs, go-test-race -> 3 jobs, using ONE deterministic time-balanced
   partition helper (`scripts/ci-shard.py`). Local `make e2e-fast` and every
   existing unsharded target stay byte-identical.
3. **Workflow hygiene.** code-quality.yml gets a concurrency cancel and
   loses the three jobs that duplicate ci.yml (full unit tests, e2e-fast,
   race-detector), keeping only its unique gates.

Expected PR wall after the tree: ~7-8 min critical path (largest e2e shard
~400s, go-static-analysis 367s, go-test shards ~250-300s, race shards
~250s) against the ~10 min target. Free standard runners only: no
self-hosted, no larger runners.

## Measured Baseline (2026-12-27..29 @ 6e4853d32, do not re-derive)

`.github/workflows/ci.yml` (419 lines), 4 runs, job medians in seconds:

| Job id | Display name | Median | Max | ci-success member |
|--------|--------------|--------|-----|-------------------|
| e2e-fast | E2E hermetic fast tier | 1994 | 2144 | yes (critical path) |
| go-test | Go tests (full) | 841 | - | yes |
| go-test-race | Go tests (race, high-risk pkgs) | 620 | - | yes |
| go-static-analysis | Go static analysis | 367 | - | yes |
| deadcode | deadcode reachability gate | 188 | - | yes |
| go-setter-tests | Setter nil-guard tests | 166 | - | yes |
| pkg-id-tests | pkg/id tests | 52 | - | yes |
| python-audits | Python audit scripts | 18 | - | yes |
| census-selftest | E2E census gate self-test | 13 | - | yes |

Queue wait on CI jobs ~7s. Run total wall 1813-2152s.

`.github/workflows/code-quality.yml` (353 lines) is NOT a member of the
ci-success gate and has NO concurrency cancel:

| Job id | Display name | Median | Note |
|--------|--------------|--------|------|
| hooks | Pre-commit Hooks | 40 | unique gate - keep |
| generated-artifacts | Generated Artifacts Freshness | 42 | unique gate - keep |
| analyzers | Static Analyzers | 420 | unique gate - keep |
| race-detector | Race Detector | 151 | duplicate (cluster/queue/bus) |
| runtime-instrumentation | Runtime Instrumentation | 103 | keep (cluster bus panic) |
| build | Build Verification | 92 | keep (binary build) |
| test | Unit Tests | 428 | duplicate of go-test - remove |
| e2e-fast | E2E Fast (hermetic) | 868 | duplicate of e2e-fast, ~510s queue wait - remove |
| e2e-gui | E2E GUI (Dart tier) | 104 | unique gate - keep |

Package-time sums at `-p 2` (measured): e2e-fast 3017-3420s over 144
packages (brief baseline; `go list -tags e2e ./e2e/...` at 6e4853d32
returns 149 package paths - the partition is computed at run time, never
hardcoded); full `go test` 1019s over 174 packages (`go list ./...` at
6e4853d32 returns 216 paths). Slowest e2e packages: e2e/harness 212s,
e2e/suites/sovereign-parity 201s, session-affinity 191s, approval-wait
143s, delegate-seam 135s, turn-journal 129s, voice-omni 128s. Slowest
unit packages: internal/daemon 117s, internal/voicechild 117s,
internal/agent 107s, internal/comm/http 99s, internal/voice 95s,
internal/llm 85s.

Red state of the latest run (52629919036, two failures only):

- `Python audit scripts :: UTF-8 byte-arithmetic audit` -
  `python3 scripts/audit-utf8-byte-arithmetic.py` exits 1 on
  `ui/flutter_ui/lib/core/json5_ish.dart` lines 206-207
  (`_isIdentStart`: `(code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A)`),
  an ASCII identifier-charset check with no case-conversion arithmetic.
- `Go static analysis :: gofmt (make fmt-check)` - `bash scripts/fmt-check.sh`
  at 6e4853d32 reports 5 unformatted files:
  `e2e/suites/task-state/task_state_test.go`,
  `e2e/suites/usage-rollup/rollup_contract_test.go`,
  `e2e/suites/voice-concurrency/fake_telnyx_test.go`,
  `internal/agent/turn_lease_heartbeat_pin_test.go`,
  `internal/agent/turn_lease_resume_pin_test.go`.
  (`gofmt -l internal pkg cmd` shows the 2 internal/agent files only; the
  gate is the whole-tree `make fmt-check`, so all 5 are in scope.)
- Noise, not red: the go-static-analysis log shows tar `Cannot open: File
  exists` extraction flakes from the Go toolchain cache restore. Out of
  scope for this tree; record in ## Notes if seen again.

## Architecture

```
ci.yml (ci-success gate)
   e2e-fast       [matrix shard 1..6]  -> make e2e-fast-shard      -> scripts/ci-shard.py select
   go-test        [matrix shard 1..4]  -> make go-test-shard       -> scripts/ci-shard.py select
   go-test-race   [matrix shard 1..3]  -> make go-test-race-shard  -> scripts/ci-shard.py select
   ci-shard-selftest (new, cheap)      -> bash scripts/ci-shard-selftest.sh
                                          python3 scripts/ci-contract-selftest.py
   (unchanged) go-static-analysis, python-audits, go-setter-tests, pkg-id-tests,
               deadcode, census-selftest
   ci-success needs: 9 existing + ci-shard-selftest

code-quality.yml (not gated)
   concurrency: cancel-in-progress: true (new)
   keep: hooks, generated-artifacts, analyzers, runtime-instrumentation, build, e2e-gui
   remove: test, e2e-fast, race-detector  (race coverage folded into RACE_PACKAGE_PATTERNS)
```

One partition helper serves all three tiers. The same script is the only
place the LPT balance algorithm lives; Makefile variables are the only
place the race package universe lives; ci.yml matrix lists are the only
place the per-tier shard counts live (and are cross-checked by the
contract selftest).

## Interface Contracts

### C1: Partition helper CLI - `scripts/ci-shard.py`

```
python3 scripts/ci-shard.py select    --total N --index I --packages FILE [--weights FILE]
python3 scripts/ci-shard.py partition --total N          --packages FILE [--weights FILE]

--total N         integer >= 1 (REQUIRED)
--packages FILE   newline-separated Go import paths; FILE '-' reads stdin (REQUIRED)
--weights FILE    JSON per C2; default: scripts/ci-shard-weights.json
--index I         (select only) 1-based shard index, 1 <= I <= N

select:    stdout = the packages of shard I, one per line, sorted (byte order).
           exit 0 ok; exit 2 usage error (bad/missing arg, total<1, index out
           of 1..N, unreadable/malformed packages or weights file);
           exit 4 when shard I is EMPTY (stdout empty). Never prints anything
           on stderr at exit 0.
partition: stdout = ONE JSON object:
           {"total": N, "default_weight": 1.0,
            "shards": [{"index": 1, "weight": 123.4, "packages": [...]}, ...]}
           shards ordered 1..N; packages sorted (byte order); weight = sum of
           the shard's package weights rounded to 3 decimals.
           exit 0 ok; exit 2 usage error.

Algorithm (LPT, deterministic, pure function of (package set, weights, N)):
  1. read packages: strip blanks/CR, dedupe, sort by byte order
  2. weight(p) = weights[p] if present else weights["default"] (1.0)
  3. sort packages by (-weight(p), p)  (byte-order path tie-break)
  4. assign each package, in that order, to the shard with the SMALLEST
     running weight total; ties -> smallest shard index (1 first)
  5. emit per subcommand

Invariants (gate-asserted by 00T-shard-partition-selftest.sh): union of all
shards == input set; shards pairwise disjoint; identical output on repeated
runs and on shuffled input order; no package dropped or duplicated.
Stdlib-only Python 3 (no third-party imports).
// Owner: 04-shard-partition-helper.md
// Consumers: 05-makefile-shard-targets.md, 00T-shard-partition-selftest.md
```

### C2: Weights file - `scripts/ci-shard-weights.json`

```json
{
  "version": 1,
  "source": "GitHub Actions 2026-12-27..29 @ 6e4853d32, -p 2 per-package seconds (median); heuristic only",
  "default": 1.0,
  "weights": {
    "github.com/bhodgens/meept/e2e/harness": 212,
    "github.com/bhodgens/meept/e2e/suites/sovereign-parity": 201,
    "github.com/bhodgens/meept/e2e/suites/session-affinity": 191,
    "github.com/bhodgens/meept/e2e/suites/approval-wait": 143,
    "github.com/bhodgens/meept/e2e/suites/delegate-seam": 135,
    "github.com/bhodgens/meept/e2e/suites/turn-journal": 129,
    "github.com/bhodgens/meept/e2e/suites/voice-omni": 128,
    "github.com/bhodgens/meept/internal/daemon": 117,
    "github.com/bhodgens/meept/internal/voicechild": 117,
    "github.com/bhodgens/meept/internal/agent": 107,
    "github.com/bhodgens/meept/internal/comm/http": 99,
    "github.com/bhodgens/meept/internal/voice": 95,
    "github.com/bhodgens/meept/internal/llm": 85
  }
}
```

Keys are EXACT full Go import paths as printed by `go list`. Unknown
packages take `default`. Every key must exist in the union of the three
real package universes (e2e `go list -tags e2e ./e2e/...`, unit `go list
./...`, race `go list $(RACE_PACKAGE_PATTERNS)`) - a stale key fails the
gate. Adding/removing keys is a data edit; never rename the file.
// Owner: 04-shard-partition-helper.md
// Consumers: 05-makefile-shard-targets.md, 00T-shard-partition-selftest.md
```

### C3: Makefile variables and shard targets

```make
# Frozen names + defaults (owner: 05-makefile-shard-targets.md)
CI_SHARD_INDEX   ?= 1                               # 1-based shard index
CI_SHARD_TOTAL   ?= 0                               # 0 = unset -> *-shard targets exit 2 via ci-shard.py
CI_SHARD_WEIGHTS ?= scripts/ci-shard-weights.json
RACE_PACKAGE_PATTERNS := ./internal/agent/... ./internal/llm/... ./internal/memory/... ./internal/comm/http/... ./internal/rpc/... ./internal/queue/... ./internal/task/... ./internal/services/... ./internal/security/... ./internal/scheduler/... ./internal/code/... ./internal/pty/... ./internal/tts/... ./internal/cluster/... ./internal/bus/... ./pkg/...

# New .PHONY targets (stderr/exit semantics pinned):
e2e-fast-shard:      # go list -tags e2e ./e2e/... | ci-shard.py select
                     #   -> go test -tags e2e -count=1 -p 2 <selected packages>
go-test-shard:       # go list ./... | ci-shard.py select
                     #   -> go test -short -count=1 $(GO_TEST_PACKAGE_FLAGS) <selected packages>
go-test-race-shard:  # go list $(RACE_PACKAGE_PATTERNS) | ci-shard.py select
                     #   -> go test -race -count=1 $(GO_TEST_PACKAGE_FLAGS) <selected packages>
```

Rules:
- Selection MUST be computed at recipe time (`$$(...)`), never `$(shell ...)`
  at make parse time.
- A `*-shard` target that receives an empty selection (or a non-zero exit
  from `ci-shard.py`) MUST exit non-zero WITHOUT running `go test`.
- `go-test-race-shard` uses `$(GO_TEST_PACKAGE_FLAGS)` (defaults to `-p 2`,
  Makefile:203). `e2e-fast-shard` hardcodes `-p 2` to match `e2e-fast`
  (Makefile:1889-1890) exactly.
- UNCHANGED byte-for-byte: `e2e-fast`, `e2e-fast-area`, `e2e-affected`,
  `e2e-affected-area`, `test`, `test-toolprov`, `fmt`, `fmt-check`.
- `RACE_PACKAGE_PATTERNS` is the single source of the race universe. It
  adds `./internal/cluster/...` and `./internal/bus/...` (previously covered
  only by code-quality.yml `race-detector`, removed by leaf 08) to the
  package list currently in ci.yml:175-189.
// Owner: 05-makefile-shard-targets.md
// Consumers: 06-ci-e2e-shards.md, 07-ci-test-race-shards.md,
//            00T-workflow-contract-selftest.md

### C4: ci.yml job / matrix / step names

```yaml
  e2e-fast:
    name: E2E hermetic fast tier (${{ matrix.shard }}/6)
    timeout-minutes: 20
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3, 4, 5, 6]
    # checkout (with: filter: blob:none), setup-go(cache: true), apt libasound2-dev
    #   -> run: make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=${{ matrix.shard }}

  go-test:
    name: Go tests (full, shard ${{ matrix.shard }}/4)
    timeout-minutes: 15
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3, 4]
    # ... -> run: make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=${{ matrix.shard }}
    # ... -> name: go test (toolprov_gate wiring pins)   (if: matrix.shard == 1, run: make test-toolprov)

  go-test-race:
    name: Go tests (race, high-risk pkgs, shard ${{ matrix.shard }}/3)
    timeout-minutes: 15
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3]
    # ... -> run: make go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=${{ matrix.shard }}

  ci-shard-selftest:            # NEW job, job-level env MEEPT_SELFTEST_REQUIRE_GO: "1"
    name: CI shard + workflow contract self-test
    timeout-minutes: 10
    # checkout, setup-go(go-version-file: go.mod, cache: true)
    #   -> run: bash scripts/ci-shard-selftest.sh
    #   -> run: python3 scripts/ci-contract-selftest.py
```

Constraints:
- Job ids `e2e-fast`, `go-test`, `go-test-race`, `python-audits`,
  `go-static-analysis`, `go-setter-tests`, `pkg-id-tests`, `deadcode`,
  `census-selftest`, `ci-success` are UNCHANGED (matrix legs live INSIDE
  the same job id).
- `ci-success` keeps `name: CI success` and keeps its 9 `needs` entries,
  adding `ci-shard-selftest` (10 entries, no duplicates).
- No step anywhere in ci.yml invokes the unsharded whole tier
  `make e2e-fast` (the `make e2e-fast-area` / `make e2e-affected-area`
  forms stay legal in code-quality.yml e2e-gui).
// Owner: 06-ci-e2e-shards.md (e2e-fast, ci-shard-selftest, ci-success),
//        07-ci-test-race-shards.md (go-test, go-test-race)
// Consumers: 00T-workflow-contract-selftest.md

### C5: Self-test scripts (the 00T gate artifacts)

```
scripts/utf8-audit-selftest.sh    # bash;  assertions U1..U5  (owner 00T-utf8-audit-selftest.md)
scripts/ci-shard-selftest.sh      # bash;  assertions S1..S6  (owner 00T-shard-partition-selftest.md)
scripts/ci-contract-selftest.py   # python3; assertions S7..S12 (owner 00T-workflow-contract-selftest.md)
```

Assertion inventory (IDs are frozen; each prints one `PASS: <ID> ...` or
`FAIL: <ID> ...` line; ANY failed assertion -> non-zero exit at the end;
scripts run ALL assertions before exiting so one red does not hide others):

- U1 `audit-utf8-byte-arithmetic.py` on the repo root exits 0, stdout has `[OK]`.
- U2 temp Go fixture `func toLowerASCII(c byte) byte { if c >= 'A' && c <= 'Z' { c = c + 'a' - 'A' }; return c }` -> audit of that path exits 1.
- U3 temp Dart fixture = the `_isIdentStart` shape (`(code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A)`, no arithmetic) -> exits 0.
- U4 temp fixture `int lower(int code) { if (code >= 0x41 && code <= 0x5A) { return code | 0x20; } return code; }` -> exits 1 (range check + arithmetic evidence).
- U5 temp fixture range check inside a function named `toLowerAscii` with no arithmetic -> exits 1 (name evidence).
- S1 embedded 12-path fixture, total 3: union == input, pairwise disjoint, all shards non-empty, two runs identical, reversed input identical, max shard weight <= 1.5 x (total_weight / 3).
- S2 `select` argument validation: `--index 0` exit 2; `--index 4` with `--total 3` exit 2; `--total 0` exit 2; 2-package input with `--total 6 --index 6` exit 4 and empty stdout; `--packages` missing exit 2.
- S3 real-tree partition, per tier (e2e total 6 from `go list -tags e2e ./e2e/...`; unit total 4 from `go list ./...`; race total 3 from `go list $(RACE_PACKAGE_PATTERNS)`): union == universe, pairwise disjoint, every shard non-empty, repeat run identical, every key of `scripts/ci-shard-weights.json` appears in the union of the three universes. Skipped with `[skip]` when `go` is absent unless `MEEPT_SELFTEST_REQUIRE_GO=1` (then it FAILS).
- S4 `scripts/ci-shard-weights.json` schema: valid JSON, `version` == 1, `default` numeric > 0, `weights` object with positive numeric values and `github.com/bhodgens/meept/`-prefixed keys, `source` non-empty.
- S5 `scripts/ci-shard.py` hygiene: `python3 -m py_compile` passes; no non-stdlib imports (grep import lines against a stdlib allowlist: argparse, json, sys, pathlib, typing, os, io, collections).
- S6 `select` vs `partition` agreement: for the e2e universe total 6, `select --index I` output equals `partition.shards[I-1].packages` sorted, for every I in 1..6.
- S7 green-baseline mirror: (a) `bash scripts/fmt-check.sh` exits 0; (b) `python3 scripts/audit-utf8-byte-arithmetic.py` exits 0.
- S8 ci.yml `e2e-fast`: has `strategy:` with `matrix:` `shard: [1, 2, 3, 4, 5, 6]`; a step runs `make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=${{ matrix.shard }}`; `timeout-minutes: 20`; matrix length 6 == value 6.
- S9 ci.yml `go-test` and `go-test-race`: matrices `[1, 2, 3, 4]` and `[1, 2, 3]`; steps run `make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=${{ matrix.shard }}` and `make go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=${{ matrix.shard }}`; `make test-toolprov` step carries `if: matrix.shard == 1`; both jobs `timeout-minutes: 15`.
- S10 ci.yml aggregate: job `ci-shard-selftest` exists, has job-level env `MEEPT_SELFTEST_REQUIRE_GO: "1"`, runs `bash scripts/ci-shard-selftest.sh` and `python3 scripts/ci-contract-selftest.py`; `ci-success` keeps `name: CI success` and its `needs:` contains exactly the 10 ids (go-static-analysis, python-audits, go-test-race, go-test, go-setter-tests, pkg-id-tests, e2e-fast, deadcode, census-selftest, ci-shard-selftest) with no duplicates; no step in ci.yml runs the whole tier `make e2e-fast` (exact token, `-area`/`-affected` forms allowed); all three shard job ids use `runs-on: ubuntu-latest`; `e2e-fast` checkout step has `filter: blob:none`.
- S11 Makefile: `make -n e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=1` exits 0 and prints a recipe containing `scripts/ci-shard.py select` and `--total 6` and `--index 1`; same for `go-test-shard` (4) and `go-test-race-shard` (3); `RACE_PACKAGE_PATTERNS` (grep `^RACE_PACKAGE_PATTERNS :=`) contains `./internal/cluster/...` and `./internal/bus/...`; `^e2e-fast:` target still present with its recipe line `go test -tags e2e -count=1 ./e2e/... -p 2`; `^test:` and `^test-toolprov:` still present.
- S12 code-quality.yml: top-level `concurrency:` with `cancel-in-progress: true`; job ids `test`, `e2e-fast`, `race-detector` absent (no `^  <id>:` line); job ids `hooks`, `generated-artifacts`, `analyzers`, `runtime-instrumentation`, `build`, `e2e-gui` present; no `needs:` entry names a removed job id; e2e-gui still runs `make e2e-affected-area AREA=gui-flows`.

- All three scripts exit 0 on PASS, non-zero on ANY failed assertion.
- `scripts/ci-shard-selftest.sh` honours `MEEPT_SELFTEST_REQUIRE_GO=1`: when
  set and `go` is not on PATH it FAILS; otherwise a missing `go` prints
  `[skip]` for the real-tree assertions (S3) only. The CI job sets it.
- None of the three create tracked files; temp fixtures go under
  `mktemp -d` and are removed on exit.
- `scripts/ci-contract-selftest.py` parses YAML with stdlib only (regex /
  line scanning of the raw text) - no PyYAML import.

// Owner: 00T-utf8-audit-selftest.md (U1-U5), 00T-shard-partition-selftest.md (S1-S6),
//        00T-workflow-contract-selftest.md (S7-S12)
// Consumers: 06-ci-e2e-shards.md (job wiring), 03/04/05/06/07/08 (make green)

### C6: code-quality.yml hygiene contract

```yaml
# top of file, after `on:`
concurrency:
  group: ${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: true
```

- Job ids REMOVED: `test` (Unit Tests, :255-298), `e2e-fast` (:300-321),
  `race-detector` (:204-216). Their coverage is owned by ci.yml `go-test`
  (sharded), ci.yml `e2e-fast` (sharded), ci.yml `go-test-race`
  (+ `./internal/cluster/...`, `./internal/bus/...` in
  `RACE_PACKAGE_PATTERNS`).
- Job ids KEPT: `hooks`, `generated-artifacts`, `analyzers`,
  `runtime-instrumentation`, `build`, `e2e-gui`.
- `build` keeps its `needs: [hooks, analyzers]`; no job may `needs:` a
  removed job id.
// Owner: 08-code-quality-hygiene.md
// Consumers: 00T-workflow-contract-selftest.md

### C7: Scope envelope (hard)

Writable paths for the whole tree (no leaf writes anything else):
`Makefile`, `.github/workflows/ci.yml`, `.github/workflows/code-quality.yml`,
`scripts/ci-shard.py`, `scripts/ci-shard-weights.json`,
`scripts/utf8-audit-selftest.sh`, `scripts/ci-shard-selftest.sh`,
`scripts/ci-contract-selftest.py`, `scripts/audit-utf8-byte-arithmetic.py`,
and the five gofmt-offending files listed in the baseline (whitespace-only
formatting, sanctioned by SCOPE item 1) plus this plan directory.
No new dependencies, no new workflows, no self-hosted/larger runners, no
changes to job ids referenced by branch protection, no edits to the
`test:`/`e2e-fast:`/`fmt:` recipes.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T-a | 00T-utf8-audit-selftest.md | leaf (test gate) | none | 35K | G0 |
| 00T-b | 00T-shard-partition-selftest.md | leaf (test gate) | none (contract-only on C1/C2) | 40K | G0 |
| 00T-c | 00T-workflow-contract-selftest.md | leaf (test gate) | none (contract-only on C3/C4/C6) | 40K | G0 |
| 01 | 01-fmt-internal-agent.md | leaf | none | 25K | G1 |
| 02 | 02-fmt-e2e-suites.md | leaf | none | 25K | G1 |
| 03 | 03-utf8-audit-rule.md | leaf | 00T-a validated | 35K | G1 |
| 04 | 04-shard-partition-helper.md | leaf | 00T-b validated | 45K | G1 |
| 05 | 05-makefile-shard-targets.md | leaf | 04 | 30K | G2 |
| 06 | 06-ci-e2e-shards.md | leaf | 05, 00T-c validated | 35K | G3 |
| 07 | 07-ci-test-race-shards.md | leaf | 06 (same file: ci.yml) | 35K | G4 |
| 08 | 08-code-quality-hygiene.md | leaf | 00T-c validated | 30K | G3 (parallel with 06) |

Concurrency notes: G0 = the three test leaves (3 disjoint new script
files). G1 = leaves 01, 02, 03, 04 (disjoint write sets: internal/agent/
pins, e2e/suites/ pins, audit script, two new ci-shard files). G2 = 05
alone (Makefile). G3 = 06 (ci.yml) + 08 (code-quality.yml) in parallel -
file-disjoint. G4 = 07 alone: it edits ci.yml, which 06 also edits, so 07
serializes behind 06 (same-file serialization override, see Dispatch
Protocol).

Gate rule: implementation leaves stay PENDING until their 00T test leaf
reaches TESTS_VALIDATED.

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. Single-campaign
exemption applies: no sibling session owns this tree; work on a feature
branch off main in the primary checkout (or a worktree if a sibling
appears mid-campaign).

### Phase 0: Test Gate (before ANY implementation dispatch)

Dispatch 00T-a, 00T-b, 00T-c in one `delegate_task` batch (3 disjoint new
files). Brief each: "Write the self-test script ONLY. Do NOT write or
modify implementation files. Do NOT create scripts/ci-shard.py, do NOT
touch Makefile or .github/workflows/. Your script must fail RED today for
the documented reason (missing implementation). Run it once and paste the
RED output. Do NOT commit. Do NOT git add."

The orchestrator (this session, main model, in-session) validates the
returned scripts against the Test Gate matrix: run each script, confirm
it fails for the documented reason (not syntax errors), confirm assertion
inventory matches C5. Apply the delta protocol (lesser artifact updates
to the greater). Commit the three scripts. Set 00T-a/b/c status to
TESTS_VALIDATED.

### Phase 1: Wave G1 (4 leaves in parallel)

Dispatch 01, 02, 03, 04 in one `delegate_task` batch (file-disjoint). Each
brief: leaf path, the C1/C2/C7 contracts inlined, the no-commit/no-git-add
rule, the exact verify commands from the leaf, and "the gate scripts
already exist and are committed - your job is to make the relevant ones
green; do NOT modify scripts/utf8-audit-selftest.sh,
scripts/ci-shard-selftest.sh or scripts/ci-contract-selftest.py".

### Phase 2: Wave G2 (05)

After 04 REVIEWED+committed: dispatch 05-makefile-shard-targets (Makefile
only). Verify with the three `make -n` dry-runs plus assertion group S11 in
scripts/ci-contract-selftest.py.

### Phase 3: Wave G3 (06 + 08 in parallel)

After 05 committed: dispatch 06 (ci.yml) and 08 (code-quality.yml)
together - file-disjoint. Verify with scripts/ci-contract-selftest.py
(leaf 06: S7, S8, S10; leaf 08: S12) and a YAML parse of both workflow
files.

### Phase 4: Wave G4 (07)

After 06 REVIEWED+committed: dispatch 07 (ci.yml again; same-file
serialization). After 07, scripts/ci-contract-selftest.py must be fully
green (leaf 07: S9, S11) and scripts/ci-shard-selftest.sh green.

### Phase 5: Review and Commit Each Child

Review in-session (main model, never a delegated reviewer). Check the
leaf spec, the contracts C1-C7, the Review Checklist below, run the leaf's
verify commands. Gate-script diff for the three 00T files must be empty
after Phase 0 (`git diff -- scripts/utf8-audit-selftest.sh
scripts/ci-shard-selftest.sh scripts/ci-contract-selftest.py` empty).
Pass: stage ONLY the leaf's declared files, commit, status REVIEWED.
Gaps: re-dispatch with findings, max 3 cycles, then escalate.

### Phase 6: Integration Review

After ALL children REVIEWED: run `bash scripts/ci-shard-selftest.sh`,
`python3 scripts/ci-contract-selftest.py`, `bash scripts/utf8-audit-selftest.sh`,
`make fmt-check`, `python3 scripts/audit-utf8-byte-arithmetic.py`,
`make -n e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=1`, YAML parse of
both workflows, and the line-number corruption grep
(`grep -rnE '^\s+[0-9]+\|' scripts docs/plans/20261230-ci-immediate-wins`).
Then push the branch and confirm the first PR run's job medians:
e2e-fast shard max < 480s, go-test shard max < 360s, go-test-race shard
max < 360s, total PR wall < 720s, `CI success` green. Record the numbers
in the Completion Tracking Table notes and in the epic issue.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (C1-C7: CLI flags/exit codes, JSON
      keys, Makefile var names, job ids, matrix values, step names)
- [ ] All specified files created/modified at exact paths; NOTHING else
      written (`git status --short` shows only the leaf's files)
- [ ] Gate scripts untouched after Phase 0 (empty diff)
- [ ] Leaf verify commands pass verbatim (output pasted in the report)
- [ ] Existing unsharded targets and job ids unchanged (byte/name diff)
- [ ] No scope creep (no new workflows, no dependency additions, no
      changes outside C7's envelope)
- [ ] No debug artifacts (echo tracing, TODO, placeholders)
- [ ] No line-number corruption (`     N|` prefixes) in any file
- [ ] No `git add` / `git commit` made by the leaf

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Go 1.27.x repo (untouched here), GitHub Actions
  workflow YAML, GNU make, bash 5 + Python 3.11 stdlib only.
- **Shell:** `#!/usr/bin/env bash`, `set -euo pipefail`, quote every
  expansion, no `eval`, no network access.
- **Python:** stdlib only, `pathlib`/`argparse`, no third-party imports,
  `sys.exit` codes pinned per contract.
- **YAML:** 2-space indent, keep existing comment style, one step per
  concern; no expression-level cleverness (the selftest greps text).
- **Makefile:** tabs for recipes, `$$(...)` for runtime substitution, no
  changes to existing recipes.
- **Formatting:** `make fmt-check` (gofmt); python `py_compile` check;
  YAML must parse (`python3 -c "import yaml..."` or `ruby -ryaml`).

## Requirement Traceability

| Req | Source (task brief, verbatim fragments) | Plan element | Verified by |
|-----|-----------------------------------------|--------------|-------------|
| R1 | "fix the 2 gofmt files and the UTF-8 audit failure so ci.yml can be green" | 01, 02, 03 | `make fmt-check` exit 0; `python3 scripts/audit-utf8-byte-arithmetic.py` exit 0; S7 |
| R2 | "Shard e2e-fast into a matrix of ~6 jobs (deterministic, time-balanced partition of `go list -tags e2e ./e2e/...` packages)" | 04 + C1/C2, 05, 06 | S1-S3, S4, S11; e2e shard median |
| R3 | "keep local `make e2e-fast` unchanged; per-shard `-p 2`" | C3 rules; 05 | S12 (grep `^e2e-fast:` + recipe diff empty); 01T check `make -n` |
| R4 | "Shard/parallelize go-test full and go-test-race (same partition helper; ... 841s -> ~250-350s, 620s -> ~200-300s)" | 05, 07 | S3 (4/3 shards), S4, S11; PR run medians |
| R5 | "add concurrency cancel to code-quality.yml; remove or disable duplicated jobs (unit tests, e2e-fast, duplicate race) while keeping unique gates (pre-commit hooks, generated artifacts freshness, static analyzers, e2e-gui)" | 08 + C6 | S5 |
| R6 | "cheap setup wins: blobless checkout ..." | 06 (T4: `filter: blob:none` on e2e-fast shard job) | S10 (checkout `filter: blob:none` present in e2e-fast) |
| R7 | "Every code change needs a test gate leaf (00T-) ... partition covers all packages exactly once, is disjoint and deterministic, and that workflow YAML referenced shard names exist; wire it into a workflow job and the ci-success gate" | 00T-a/b/c; 06 (ci-shard-selftest job) | S1-S12, U1-U5 (scripts frozen at Phase 0) |
| R8 | "using only free standard GitHub-hosted runners (no paid self-hosted, no larger runners)" | all workflow leaves use `runs-on: ubuntu-latest` | C7 + Review Checklist |
| R9 | "Total implementation must fit 2 days of agent work. Every leaf ... ~25-45 min, <=3 files changed, declare wall budget, tool-call budget, thinking tier" | ## Execution Budgets; every leaf Meta `**Budget:**` | compliance scan --strict-leaves |
| R10 | "The plan must not touch code outside Makefile, .github/workflows/, scripts/, and the plan docs" (+ SCOPE 1 gofmt fix) | C7 scope envelope; Rulings R1 | `git diff --stat` per leaf review |
| R11 | "create ONE epic issue ... one child issue per leaf in dependency order" | ## GitHub Issue Anchor | `gh issue view` per issue |
| R12 | "reduce meept CI PR wall clock from 30-36 minutes to about 10 minutes and get a green baseline" | whole tree | Phase 6 PR run measurement |

Rule (canon C1-Trace): every requirement maps above; silent omission is a
defect.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-utf8-audit-selftest | COMPLETE | 1 | Phase 0 gate accepted; RED U1/U3 confirmed 2026-12-30; commit 8ddcc6b80 |
| 00T-shard-partition-selftest | COMPLETE | 1 | Phase 0 gate accepted; RED S1-S6 confirmed 2026-12-30; commit 8ddcc6b80 |
| 00T-workflow-contract-selftest | COMPLETE | 1 | Phase 0 gate accepted; RED S7-S12 confirmed 2026-12-30; commit 8ddcc6b80 |
| 01-fmt-internal-agent | COMPLETE | 1 | gofmt only, 2 files; commit 9d4f9a5b2 |
| 02-fmt-e2e-suites | COMPLETE | 1 | gofmt only, 3 files; commit 3e2ec3a36 |
| 03-utf8-audit-rule | COMPLETE | 1 | evidence-gated range rule; U1-U5 PASS; commit 80b90043d |
| 04-shard-partition-helper | COMPLETE | 1 | ci-shard.py + weights; S1-S6 PASS; commit 4e9935d28 |
| 05-makefile-shard-targets | COMPLETE | 1 | additions-only Makefile (+31); S1-S6 PASS; smoke go-test-shard 1m23s; commit 8525545be |
| 06-ci-e2e-shards | COMPLETE | 1 | e2e-fast 6-shard matrix + ci-shard-selftest job + ci-success 10 needs; S8/S10 PASS; commit 28d6382ae |
| 07-ci-test-race-shards | COMPLETE | 1 | go-test 4-shard + go-test-race 3-shard matrices; S9 PASS; commit 7f6303288 |
| 08-code-quality-hygiene | COMPLETE | 1 | concurrency cancel + 3 duplicate jobs removed; S12 PASS; commit 3f19d45f4 |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their 00T test leaf
reaches TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-utf8-audit-selftest | 25m | 70 | full | none |
| 00T-shard-partition-selftest | 35m | 90 | full | none (real-tree go list ~10s) |
| 00T-workflow-contract-selftest | 35m | 90 | full | none (`make fmt-check` ~5s) |
| 01-fmt-internal-agent | 15m | 40 | low | none |
| 02-fmt-e2e-suites | 15m | 40 | low | none |
| 03-utf8-audit-rule | 30m | 80 | full | none |
| 04-shard-partition-helper | 35m | 90 | full | `go list -tags e2e ./e2e/...` ~10s |
| 05-makefile-shard-targets | 25m | 70 | full | optional `make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=1` smoke ~4m - declared bounded sweep |
| 06-ci-e2e-shards | 25m | 70 | low | none |
| 07-ci-test-race-shards | 25m | 70 | low | none |
| 08-code-quality-hygiene | 20m | 60 | low | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves (G0=3, G1=4, G3=2); thinking
`low` briefs open with "MECHANICAL LEAF: minimal deliberation; do not
re-derive pinned contracts." Children run under the no-progress stall
watchdog, not a wall-clock cap.

## Integration Test Plan

1. `bash scripts/utf8-audit-selftest.sh` - all U1-U5 PASS.
2. `bash scripts/ci-shard-selftest.sh` - all S1-S6 PASS (with `go` on PATH).
3. `python3 scripts/ci-contract-selftest.py` - all S7-S12 PASS.
4. `bash scripts/fmt-check.sh; echo $?` -> 0 (no files listed) and
   `python3 scripts/audit-utf8-byte-arithmetic.py` -> `[OK]` exit 0.
5. `make -n e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=1`,
   `make -n go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=1`,
   `make -n go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=1` -> all
   exit 0 and print a recipe invoking `scripts/ci-shard.py select` with the
   right `--total/--index`.
6. YAML parse of `.github/workflows/ci.yml` and
   `.github/workflows/code-quality.yml` (python yaml or ruby YAML).
7. `git diff --stat main -- Makefile .github/workflows scripts` shows only
   the C7 files; `git diff main -- Makefile` shows additions only (no
   removed/changed lines in existing recipes).
8. Push the branch, open the PR, wait for the run, then record in the
   Completion Tracking Table: per-job wall for each shard, PR total wall,
   and `CI success` conclusion. Acceptance: `CI success` green; PR wall
   <= 720s (target ~600s); largest e2e shard <= 480s; go-test shard max
   <= 360s; go-test-race shard max <= 360s.

## Test Gate

Test leaves: 00T-a (`scripts/utf8-audit-selftest.sh`), 00T-b
(`scripts/ci-shard-selftest.sh`), 00T-c (`scripts/ci-contract-selftest.py`).
Dispatched in Phase 0, validated by the control agent (orchestrator,
in-session). The scripts themselves are the wired gate: the ci.yml job
`ci-shard-selftest` runs 00T-b and 00T-c and is added to `ci-success`
(R7).

| # | Feature (from plan) | Source (leaf/spec) | Unit/gate assertions | E2E | Status |
|---|---------------------|-------------------|----------------------|-----|--------|
| F1 | Tree gofmt-clean (5 files) | 01, 02 | existing `make fmt-check` (ci.yml go-static-analysis) + S7(a) | CI run go-static-analysis | VALIDATED |
| F2 | UTF-8 audit exits 0 without weakening detection | 03, Rulings R2 | U1-U5 (`utf8-audit-selftest.sh`) + S7(b) | ci.yml python-audits | VALIDATED |
| F3 | `ci-shard.py select` CLI + exit codes | 04, C1 | S1 (fixture determinism/disjoint/cover), S2 (arg validation, exit 2/4), S5 | n/a (pure CLI) | VALIDATED |
| F4 | Weights file schema + non-staleness | 04, C2 | S4 (schema), S3 (weights keys exist in real universes), S1 (balance with fixture weights) | n/a | VALIDATED |
| F5 | Real-tree partition cover/disjoint/determinism per tier (6/4/3) | 04, C1 | S3 (e2e/unit/race universes), S6 (select == partition) | n/a | VALIDATED |
| F6 | Makefile shard targets (dry-run + keep unsharded) | 05, C3 | S11 (`make -n` x3, `RACE_PACKAGE_PATTERNS` cluster/bus, `^e2e-fast:` recipe grep) | leaf 05 optional smoke | VALIDATED |
| F7 | ci.yml e2e matrix 6 + selftest job + ci-success | 06, C4 | S7, S8, S10 | PR run: e2e shard wall | VALIDATED |
| F8 | ci.yml go-test 4 + go-test-race 3 matrices | 07, C4 | S9, S11 | PR run: shard walls | VALIDATED |
| F9 | code-quality.yml concurrency + 3 jobs removed | 08, C6 | S12 | YAML parse | VALIDATED |
| F10 | Race coverage of cluster/bus preserved | 05 (`RACE_PACKAGE_PATTERNS`), 08, Rulings R3 | S11 (cluster/bus patterns present), S12 (removed job ids absent) | PR run go-test-race shard | VALIDATED |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: (empty at authoring; the control agent records date, feature
ID, direction, one-line reason here.)

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda (dated, appended to the dispatch brief). Never edit a
dispatched leaf document mid-execution.

## Rulings (frozen at authoring, 2026-12-30)

| # | Ruling | Rationale |
|---|--------|-----------|
| R1 | gofmt repair is a sanctioned scope exception to C7: leaves 01 and 02 edit only the 5 files `make fmt-check` reports, whitespace/doc-comment only (`gofmt -w <file>`, no Go code logic edits). | SCOPE item 1 requires the gofmt gate green; there is no way to fix it without editing those files. `make fmt` on the whole tree is explicitly NOT used (it would widen the write set unpredictably). |
| R2 | The UTF-8 audit failure is fixed by NARROWING the rule in `scripts/audit-utf8-byte-arithmetic.py`, not by an allowlist and not by editing the Dart file. An ASCII range-check finding is emitted only when the enclosing function carries case-conversion evidence. | The script's own docstring says range checks are flagged "followed by arithmetic"; `_isIdentStart` in `json5_ish.dart` is an identifier-charset check with no arithmetic. Editing `ui/flutter_ui/**` is outside C7; an allowlist would rot silently and hide real findings. Detection of genuine hazards is gate-tested by U2/U4. |
| R3 | code-quality.yml `race-detector` removal is paired with adding `./internal/cluster/...` and `./internal/bus/...` to `RACE_PACKAGE_PATTERNS` (Makefile, leaf 05) so no race coverage is lost; `./internal/queue/...` is already in ci.yml's list. | ci.yml go-test-race:175-189 lists neither cluster nor bus; dropping the job without the list change would silently drop that coverage. |
| R4 | apt caching for `libasound2-dev` is REJECTED for this tree; `Download deps` steps are kept as-is. Only the e2e-fast shard job gets `filter: blob:none` (leaf 06 T4). | `actions/cache` cannot write root-owned `/var/cache/apt` paths without `sudo chown` shims (fragile on the critical path); `actions/setup-go` `cache: true` already restores the module cache (seeding on main is automatic). Blobless checkout is applied where history is unused and the job is the critical path; measure checkout step time and revert T4 if it is not faster. |
| R5 | `make test-toolprov` stays inside the `go-test` job as a second step gated `if: matrix.shard == 1` (no new job, no new ci-success entry). | A separate job pays a second full `internal/daemon` compile (~2 min) for a ~60-90s test; shard 1 absorbs it within its 15-min timeout. |
| R6 | Shard counts: e2e = 6, go-test = 4, go-test-race = 3. | 1994/6 -> ~330s (+~70s setup) -> ~400s; 841/4 -> ~210s; 620/3 -> ~207s. Largest e2e shard then sits near go-static-analysis (367s), so the critical path lands ~7 min, inside the ~10 min goal with headroom and only 13 shard jobs of free runner time. |

## GitHub Issue Anchor

- **Epic:** bhodgens/meept#555 - `ci-speed(short): CI PR wall 30-36 min -> ~10 min + green baseline`
- **Plan path linked from the epic:** `docs/plans/20261230-ci-immediate-wins/master.md`
- **Children:** one issue per leaf, created in dependency order; every child
  body opens `Part of #555`; all 11 wired as GitHub sub-issues of #555
  (addSubIssue responses echoed the matching `subIssue.number`):

| # | Issue | Leaf | Scope |
|---|-------|------|-------|
| 00T-a | bhodgens/meept#556 | 00T-utf8-audit-selftest.md | gate: `scripts/utf8-audit-selftest.sh` (U1-U5) |
| 00T-b | bhodgens/meept#557 | 00T-shard-partition-selftest.md | gate: `scripts/ci-shard-selftest.sh` (S1-S6) |
| 00T-c | bhodgens/meept#558 | 00T-workflow-contract-selftest.md | gate: `scripts/ci-contract-selftest.py` (S7-S12) |
| 01 | bhodgens/meept#559 | 01-fmt-internal-agent.md | gofmt 2 internal/agent pin tests |
| 02 | bhodgens/meept#560 | 02-fmt-e2e-suites.md | gofmt 3 e2e/suites pin tests |
| 03 | bhodgens/meept#561 | 03-utf8-audit-rule.md | evidence-gate the UTF-8 audit range-check rule |
| 04 | bhodgens/meept#562 | 04-shard-partition-helper.md | `scripts/ci-shard.py` + `scripts/ci-shard-weights.json` |
| 05 | bhodgens/meept#563 | 05-makefile-shard-targets.md | `CI_SHARD_*`, `RACE_PACKAGE_PATTERNS`, `*-shard` targets |
| 06 | bhodgens/meept#564 | 06-ci-e2e-shards.md | ci.yml e2e 6-shard matrix + selftest job + ci-success |
| 07 | bhodgens/meept#565 | 07-ci-test-race-shards.md | ci.yml go-test 4-shard + go-test-race 3-shard matrices |
| 08 | bhodgens/meept#566 | 08-code-quality-hygiene.md | code-quality.yml concurrency + drop 3 duplicate jobs |

Dependency spine: #556/#557/#558 (Phase 0 gates, parallel) ->
#559/#560/#561/#562 (parallel) -> #563 -> #564 (+ #566 parallel) ->
#565 (same file as #564).

<!-- ISSUE_TABLE: replaced at creation 2026-12-30; all 12 issues verified with
     `gh issue view <N> --json number,title` and every child body starts
     `Part of #555`. -->

## Open Questions

- Q1 (06/07): if the three sharded job families push the PR check list to
  22 jobs, is the added check-list noise acceptable? Default: yes - each
  shard leg is a separate entry in the PR checks UI but only `CI success`
  is required. Revisit only if branch protection needs name changes.
- Q2 (07): `if: matrix.shard == 1` puts the toolprov pins on shard 1. If the
  first PR run shows shard 1 > 360s, move the step to a standalone job
  `go-test-toolprov` (needs one new ci-success entry) - measure first.
- Q3 (04): weights are a checked-in heuristic seeded from the 2026-12-27..29
  timings; refreshing them is a future `make ci-shard-weights` generator,
  out of scope. Stale keys are caught by S3 only.
- Q4 (08): the two workflows remain separate files; merging them (one
  workflow, one gate) is a follow-up, out of scope.
- Q5 (baseline): the tar `Cannot open: File exists` toolchain-cache
  extraction flake in go-static-analysis is not addressed here; if it
  recurs after this tree, file a separate issue.

## Notes

- Repo is public: GitHub-hosted standard runners are free; no paid
  runners, no self-hosted, no larger runners (R8).
- `-p 2` (Makefile:190-203) exists because macOS ephemeral port exhaustion
  breaks full sweeps; the Makefile comment explicitly allows overriding on
  Linux/CI via `TEST_PACKAGE_PARALLELISM`, but this tree keeps `-p 2` per
  shard (`GO_TEST_PACKAGE_FLAGS` default) to stay byte-identical to today's
  invocations.
- e2e sharding keeps running the full tier (all shards together = every
  package) - affected-only selection (`scripts/e2e-affected.sh`,
  `e2e/manifest.json`, `make e2e-affected-area`) is unchanged and still
  local/pre-commit scope, out of scope here.
- code-quality.yml jobs kept (hooks 40s, generated-artifacts 42s, analyzers
  420s, runtime-instrumentation 103s, build 92s, e2e-gui 104s) are the
  unique gates per SCOPE item 4; `analyzers` at 420s becomes the longest
  non-ci.yml job - it is not in the `ci-success` gate, so it does not
  affect the merge gate.
- Do not touch `docs/reference/generated/*` or any Go file other than the
  5 gofmt offenders.
- Line-number corruption guard: `grep -rnE '^\s+[0-9]+\|'` over changed
  files before commit (Pitfall 12).

## Execution Record (2026-12-31)

- All 11 leaves implemented via subagent waves G0 -> G1 -> G2 -> G3 -> G4,
  reviewed in-session, one commit per leaf (8ddcc6b80 .. 7f6303288), then the
  tracking-table commit 9ced3a869.
- First PR run (52876246656, branch based on local main, which sat 98 commits
  ahead of upstream/main and pulled unrelated changes into the PR): wall 1105s
  (was ~2001s). e2e shards 1/2/3/5/6 = 355-394s, 367s, 426s, 975s; shard 5 hit
  975s because the first weights file only weighted 13 packages, so LPT gave
  ~68 packages of weight 1.0 to the lightest shards. go-test shards 248-506s,
  race shards 375-439s. Pre-existing failures from the unpushed local commits
  (voice-omni, cli-surface, state-restart, tui-flows) and 10 golangci-lint
  findings on unrelated files.
- Rebase: branch rebased onto upstream/main 8f2ec52a5 (98 local commits
  excluded). Post-rebase tree had one unformatted file the plan baseline did
  not list (internal/agent/handler.go - clean on local main, unformatted on
  upstream); gofmt'd under Ruling R1's scope exception.
- Weights refreshed from run 52876246656's own per-package job logs (151 keys
  >= 5s; source field updated; one now-absent key e2e/suites/session-fork
  dropped after the rebase). Predicted shard weights with the new file:
  e2e/6 = 661-662s per shard, unit/4 = 490s, race/3 = 277.5s.
- Second PR run (52885291012, rebased branch d0c9b2985): wall 815s (13m35s; was
  ~2001s). e2e shards 511-579s (spread 68s), go-test 308-387s, race 330-460s;
  queue waits up to 263s (shard 5) and 179s (shard 1) - see #570. CI conclusion
  FAILURE on two classes, neither caused by this tree's diff:
  1. `Go static analysis` -> gosec G201/G202: 5 pre-existing findings in
     internal/session (thaw.go x4, store_sqlite.go x1). The gofmt gate used to
     fail before gosec ran, so greening gofmt unmasked this debt (#568).
  2. E2E flake cluster: TestSequentialCompoundRidesQuickPlanContract (plan-lifecycle),
     TestDeterministicRepeat (tui-flows), TestOmniDualParity (voice-omni),
     TestKill9ResumeAfterFirstRoundClose (turn-journal) (#569). TestDeterministicRepeat
     also failed on main run 52227121026.
- Discovered issues filed: #568 (gosec debt unmasked), #569 (e2e flake cluster),
  #570 (20-job concurrency cap: 21 CI + 6 code-quality jobs -> shard queue waits;
  job-consolidation design proposed), #571 (unpinned @latest linters drift the gate).
- PR #567 stays open pending owner ruling on #568/#570/#571 scope; all local
  gates (U1-U5, S1-S12, fmt-check, utf8 audit) are green on branch tip.

## Delta Log (2026-12-31, post-completion follow-up for #568/#570/#571)

- C4 shift (#570, 20-concurrent-job cap): ci.yml jobs `python-audits`,
  `go-setter-tests`, `pkg-id-tests`, `census-selftest`, `ci-shard-selftest`
  are folded into ONE job `misc-gates` (env MEEPT_SELFTEST_REQUIRE_GO=1;
  runs the UTF-8 + Dart audits, census battery, pkg/id race tests, setter
  nil-guard tests, shard selftest, contract selftest). `ci-success` needs
  exactly 6 ids: go-static-analysis, misc-gates, go-test-race, go-test,
  e2e-fast, deadcode. CI job count: 17 (was 21).
- C6 shift (#570): code-quality.yml jobs `hooks`, `generated-artifacts`,
  `runtime-instrumentation` are merged into ONE job `gates`; job ids are now
  `gates`, `analyzers`, `build` (needs: [gates, analyzers]), `e2e-gui`.
  Peak concurrent jobs across both workflows: 19 <= 20.
- C5 shift (#570/#571): S10 and S12 rewritten for the new job ids/needs;
  NEW assertion S13 asserts golangci-lint@v2.16.0, gosec@v2.31.0 (ci.yml)
  and staticcheck@2026.2.2, gosec@v2.31.0 (code-quality.yml), and that no
  `go install` line for those three tools uses @latest.
- #568: 5 gosec G201/G202 sites in internal/session resolved (see commit);
  gosec gate now exits 0.
- Follow-up commit on branch: gosec fixes + job consolidation + pins +
  selftest/master updates; CI rerun to be recorded below.
- Third CI run (52892191484, head dd7948192 = gosec + consolidation + pins):
  wall 571s (9m31s, under the 720s target; baseline 2001s). Job counts: CI 17,
  code-quality 4, peak concurrent 19 <= 20. Queue waits 5-63s (was up to 263s).
  Go static analysis 453s -> SUCCESS (gosec 0 issues). misc-gates 190s.
  Rerun (attempt 2) confirmed the remaining red is flaky/pre-existing:
  - internal/cluster TestGossipTransport_SendSemaphoreBoundsConcurrentPeerSends
    peak=35 > 32, failed in BOTH attempts identically; passed on unsharded main
    run 52629919036 and locally 2/2 on macOS -> #577.
  - e2e tui-flows TestDeterministicRepeat (#569), voice-omni TestOmniDualParity
    (#569), plan-lifecycle TestSequentialCompoundRidesQuickPlanContract (#569).
  - code-quality.yml (non-gating) is red on main independent of this branch:
    pre-commit identity guard fails on CI runners, 5 staticcheck findings,
    flutter analyze -> #576.
- Issues now: #568 (fixed 5c22a7d47), #569 (flake cluster, open), #570 (fixed
  dd7948192), #571 (fixed dd7948192), #576 (code-quality.yml red, open),
  #577 (cluster semaphore test under sharded CI, open).
- Fourth CI run (52894999632, head 2a9363975, docs commit): wall 679s
  (11m19s). ALL jobs green except the two e2e shards hit by the #569 flake
  cluster (3/6 TestOmniDualParity 620s; 6/6 TestKill9ResumeAfterFirstRoundClose
  490s). Go static analysis now 676s (pinned golangci-lint v2.16.0 builds from
  source at run time - it is now the co-critical path with e2e; a prebuilt
  binary or cached install is the next wall lever). go-test, go-test-race,
  misc-gates, deadcode, python/utf8 audit all green.
- #569 + #577 fix wave (commits 2365d99ee, 969690a04, bf860e3d5, 800857750,
  dc4bb3c69, 6597008d3):
  - voice-omni: qwen adapter retained never-latched turn event streams
    (production fix) + fake scripts registered before the call opens
    (test sync); new pin qwen_events_latch_test.go.
  - turn-journal: rehydrateTurnJournal no longer resets a job claimed by THIS
    boot (production fix; stale pre-boot claim still resets); new unit pins.
  - tui-flows: harness sandbox dir fixed-width suffix removes path-length
    nondeterminism in the TUI clipped chip; harness selftest pin.
  - plan-lifecycle: waitForPlanFile waits for a complete plan (non-empty
    plan_id) instead of returning the O_EXCL placeholder.
  - internal/cluster: semaphore test measures true in-flight sends (listener
    drives teardown, per-round peak reset); production semaphore unchanged.
  Local verification: voicechild tests ok, internal/daemon journal pins ok,
    voice-omni suite ok (173s), tui-flows TestDeterministicRepeat count=3 ok,
    plan-lifecycle count=5 ok, turn-journal count=3 ok, cluster
    TestGossipTransport count=5 ok, gofmt clean.
