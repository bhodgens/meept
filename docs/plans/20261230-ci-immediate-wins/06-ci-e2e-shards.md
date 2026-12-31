# ci.yml: e2e Shard Matrix + Selftest Job + Aggregate - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate script
> `scripts/ci-contract-selftest.py` ALREADY EXISTS and is committed - your
> job is to make S7, S8 and S10 pass; do NOT delete, skip, weaken, or
> rewrite it, and do NOT touch `code-quality.yml`, the Makefile, or
> `scripts/`. Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat/grep. After writing a file, do NOT
> read it back - write once and stop. Report what you built, files touched,
> and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** In `.github/workflows/ci.yml`: turn `e2e-fast` into a 6-shard
  matrix, add the `ci-shard-selftest` job (runs both selftest scripts), add
  it to `ci-success.needs`, and fix the now-stale gofmt comment.
- **Dependencies:** 05-makefile-shard-targets (`make e2e-fast-shard` must exist)
- **Estimated Context:** 35K
- **Budget:** wall [25m] | tool calls [70] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** G3 (parallel with 08: ci.yml vs code-quality.yml)

## Goal

`E2E hermetic fast tier` is the CI critical path at a 1994s median (max
2144s). Sharded 6 ways with the LPT partitioner it lands near 330s + ~70s
setup per leg (~400s). This leaf wires the matrix using the existing job id
`e2e-fast` (so `ci-success.needs` keeps working), adds the cheap
`ci-shard-selftest` job that runs the two frozen gate scripts, and makes
the `ci-success` aggregate require it (master.md R2, R7, C4).

## Context

- `ci.yml` job `e2e-fast` today (:290-320): `name: E2E hermetic fast tier`,
  `timeout-minutes: 60` (:297, with a 7-line comment at :293-296 about the
  2026-12-03 30m timeout), steps: checkout, setup-go(cache: true),
  `go mod download`, apt libasound2-dev, `run: make e2e-fast` (:320).
  A comment block at :281-289 explains the tier and why this job (not
  code-quality.yml's `e2e-fast`) is the gate member.
- `ci-success` (:404-419): `name: CI success`, `needs:` block list of 9
  ids (:407-416), one `run: echo` step.
- `census-selftest` (:391-399) is the template for the new cheap job:
  checkout only, one `run: bash scripts/<script>` step.
- Contract master.md ### C4 (job names, matrix values, step names,
  timeouts) and ### C5 S8/S10 (exact strings the gate greps).

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `.github/workflows/ci.yml:88-96` - gofmt gate comment ("EXPECTED TO FAIL until the sweep lands") + `run: make fmt-check` (:96).
- `.github/workflows/ci.yml:281-320` - e2e-fast comment block + job (`timeout-minutes: 60` :297, `run: make e2e-fast` :320).
- `.github/workflows/ci.yml:391-399` - `census-selftest` job (shape to copy for `ci-shard-selftest`).
- `.github/workflows/ci.yml:404-419` - `ci-success` job + 9-entry `needs:` block list (:407-416).
- `.github/workflows/ci.yml:25-27` - the file's `concurrency:` block (leave as-is).
- `.github/workflows/ci.yml:11` - header comment "Go test with race detector"; header block :3-14 describes covered surfaces (optional touch-up only if you already edit it - not required).
- `scripts/ci-shard-selftest.sh`, `scripts/ci-contract-selftest.py` - committed gate scripts (read-only).
- `make e2e-fast-shard` exists after leaf 05 (`Makefile`, target added after :1890).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```yaml
  e2e-fast:
    name: E2E hermetic fast tier (${{ matrix.shard }}/6)
    timeout-minutes: 20
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3, 4, 5, 6]
    # checkout with: filter: blob:none
    # run: make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=${{ matrix.shard }}

  ci-shard-selftest:
    name: CI shard + workflow contract self-test
    timeout-minutes: 10
    env:
      MEEPT_SELFTEST_REQUIRE_GO: "1"
    # run: bash scripts/ci-shard-selftest.sh
    # run: python3 scripts/ci-contract-selftest.py

  ci-success:
    needs: [ ...9 existing ids..., ci-shard-selftest ]   # 10 entries, no dupes
```

### What This Leaf Consumes

- [C3] `make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=<I>`
- [C4] the exact job names / matrix list / step command text
- [C5 S8, S10] the gate assertions that define done
- [C5] the two committed gate scripts the new job runs

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Convert `e2e-fast` into the 6-shard matrix: `name`, `timeout-minutes: 20`, `strategy.fail-fast: false`, `matrix.shard: [1, 2, 3, 4, 5, 6]`, checkout `with: filter: blob:none`, replace the `run: make e2e-fast` step with the shard command | Modify: `.github/workflows/ci.yml` (:290-320) | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S8'` | no `matrix:` / `make e2e-fast` whole tier still there | `PASS: S8` | Given the job block; When S8 scans it; Then the matrix list is exactly `[1, 2, 3, 4, 5, 6]`, the step runs `make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=${{ matrix.shard }}`, and `timeout-minutes: 20` |
| T2 | Add the `ci-shard-selftest` job after `census-selftest` (before `ci-success`): name, `runs-on: ubuntu-latest`, `timeout-minutes: 10`, job-level `env: MEEPT_SELFTEST_REQUIRE_GO: "1"`, checkout, setup-go (`go-version-file: go.mod`, `cache: true`), two run steps (`bash scripts/ci-shard-selftest.sh`, `python3 scripts/ci-contract-selftest.py`) | Modify: same (:400) | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S10'` | job absent | `PASS: S10` | Given the new job; When S10 reads it; Then it has the env var and both commands, runs on ubuntu-latest, and timeout-minutes is 10 |
| T3 | Add `ci-shard-selftest` to `ci-success.needs` (10 entries, no duplicate) | Modify: same (:407-416) | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S10'` | needs has 9 entries | `PASS: S10` | Given the needs block list; When S10 parses it; Then the id set equals the 10 pinned ids exactly and length == 10 |
| T4 | Update the e2e-fast comment block (:281-289 + :293-296) to describe the sharded matrix and the 20-minute per-leg timeout, and the gofmt comment (:88-94) so it no longer says the gate is expected to fail | Modify: same (:88-94, :281-296) | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S7'` | (S7 is red before leaves 01-03) | no `EXPECTED TO FAIL` string left in ci.yml; S7 PASS once 01-03 are in | Given the comments; When read; Then they describe the current matrix (6 shards, `make e2e-fast-shard`) and the gofmt gate as enforced |
| T5 | Validate the YAML parses and the whole gate status is recorded | same | see commands below | n/a | YAML parses; S7/S8/S10 PASS, S9/S12 still FAIL (leaf 07/08 own them) | Given the edited file; When YAML is parsed; Then no syntax error and the only remaining selftest FAILs are S9 and S12 |

Exact YAML to write (pinned so the stdlib regex parser in
`scripts/ci-contract-selftest.py` matches; keep 2-space indent, keep the
`${{ matrix.shard }}` form verbatim):

```yaml
  e2e-fast:
    name: E2E hermetic fast tier (${{ matrix.shard }}/6)
    runs-on: ubuntu-latest
    timeout-minutes: 20
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3, 4, 5, 6]
    steps:
      - uses: actions/checkout@v4
        with:
          filter: blob:none

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true

      - name: Download deps
        run: go mod download

      - name: Install cgo build deps (alsa headers for the oto audio driver)
        run: sudo apt-get update -qq && sudo apt-get install -y -qq libasound2-dev

      - name: Run hermetic e2e suites (sharded: shard ${{ matrix.shard }}/6)
        run: make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=${{ matrix.shard }}
```

```yaml
  # ─── CI shard + workflow contract self-test ───────────────────────────
  # Runs the two frozen 00T gate scripts of the 20261230-ci-immediate-wins
  # plan tree: partition invariants (cover/disjoint/determinism/weights) and
  # the static workflow contract (matrices, ci-success wiring, hygiene).
  ci-shard-selftest:
    name: CI shard + workflow contract self-test
    runs-on: ubuntu-latest
    timeout-minutes: 10
    env:
      MEEPT_SELFTEST_REQUIRE_GO: "1"
    steps:
      - uses: actions/checkout@v4

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true

      - name: Run shard partition self-test
        run: bash scripts/ci-shard-selftest.sh

      - name: Run workflow contract self-test
        run: python3 scripts/ci-contract-selftest.py
```

Verify commands:

```bash
python3 scripts/ci-contract-selftest.py; echo "exit=$?"      # expect S7,S8,S10 PASS; S9,S12 FAIL (leaves 07/08 pending)
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/ci.yml')); print('yaml ok')" \
  || ruby -ryaml -e 'YAML.load_file(".github/workflows/ci.yml"); puts "yaml ok"'
git diff --stat -- .github/workflows/ci.yml
```

## Self-Verification Checklist

- [ ] `e2e-fast` carries the pinned matrix, name, timeout 20, blobless checkout, shard step
- [ ] `ci-shard-selftest` exists with env `MEEPT_SELFTEST_REQUIRE_GO: "1"` and both run steps
- [ ] `ci-success` keeps `name: CI success` and has exactly 10 `needs` entries (9 + `ci-shard-selftest`)
- [ ] No `run: make e2e-fast` (whole tier) step remains in ci.yml
- [ ] Stale comments fixed (`EXPECTED TO FAIL` gone from the gofmt block)
- [ ] YAML parses; only `.github/workflows/ci.yml` modified
- [ ] `git diff -- scripts/` empty (gate scripts frozen)
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `.github/workflows/ci.yml`
2. **Verify command + output:** `python3 scripts/ci-contract-selftest.py` PASS/FAIL block + exit code; the YAML parse line; `git diff --stat`
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Matrix list `[1, 2, 3, 4, 5, 6]` and `CI_SHARD_TOTAL=6` agree; step text matches C4 verbatim (the gate's regex depends on exact spacing-insensitive tokens)
- [ ] Job id stays `e2e-fast` (branch protection / needs compatibility) and `ci-success.name` stays `CI success`
- [ ] Job-level `env:` placed at job scope (not step scope) - S10 greps the block
- [ ] No other job touched (go-test / go-test-race belong to leaf 07)
- [ ] YAML valid; no trailing-whitespace/TAB indent issues
- [ ] Gate scripts untouched (`git diff -- scripts/` empty)
- [ ] No debug artifacts, no TODO, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Leave `go mod download` in the shard job: `actions/setup-go` `cache: true`
  makes it a fast no-op when warm, and keeping it avoids a behaviour change
  on cache miss (master.md Rulings R4).
- `e2e-clean-tmp` runs inside `make e2e-fast-shard` (prerequisite), same as
  the old `make e2e-fast`; that is why the step command is the make target
  and not a raw `go test`.
- The 60 -> 20 minute timeout cut is safe at ~400s expected per leg (~3x
  headroom); if a leg ever exceeds 20m the run fails fast instead of
  burning an hour.
