# ci.yml: go-test + go-test-race Shard Matrices - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate script
> `scripts/ci-contract-selftest.py` ALREADY EXISTS and is committed - your
> job is to make S9 pass (S11 already passes from leaf 05); do NOT delete,
> skip, weaken, or rewrite any gate script, and do NOT touch
> `code-quality.yml`, the Makefile, or `scripts/`. **This leaf edits
> `.github/workflows/ci.yml`, which leaf 06 also edited - it runs strictly
> after 06 is REVIEWED and committed; do not "fix" anything 06 added.**
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat/grep. After writing a file, do NOT read it back - write
> once and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** In `.github/workflows/ci.yml`: turn `go-test` into a 4-shard
  matrix (with `make test-toolprov` pinned to shard 1) and `go-test-race`
  into a 3-shard matrix driven by `make go-test-race-shard`.
- **Dependencies:** 06-ci-e2e-shards (same file, serialized), 05 (targets)
- **Estimated Context:** 35K
- **Budget:** wall [25m] | tool calls [70] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** G4 (alone: ci.yml single-writer)

## Goal

`Go tests (full)` is 841s and `Go tests (race, high-risk pkgs)` 620s - the
second and third longest jobs after e2e-fast. Sharded 4 ways and 3 ways
respectively, each leg lands near 210s + setup (~260-300s), so neither
exceeds the new critical path (largest e2e shard ~400s).

The race job's inline 14-pattern package list moves to
`RACE_PACKAGE_PATTERNS` in the Makefile (leaf 05, which added cluster and
bus - Rulings R3); this leaf deletes the inline list so there is exactly
one copy.

## Context

- `go-test` job today (:192-220): `name: Go tests (full)`,
  `timeout-minutes: 20` (:195), steps: checkout, setup-go(cache: true),
  `go mod download`, apt libasound2-dev, `go test (short)` with
  `run: go test -short -count=1 -p 2 ./...` (:211-214, comment :212-213),
  `go test (toolprov_gate wiring pins)` with `run: make test-toolprov`
  (:216-220, comment about `//go:build toolprov_gate`).
- `go-test-race` job today (:145-189): `name: Go tests (race, high-risk pkgs)`,
  `timeout-minutes: 30` (:148), steps: checkout, setup-go, `go mod download`,
  apt, then a multi-line `run:` listing 14 `./...` patterns (:170-189);
  comment at :161-166 explains why llm/comm-http are in.
- Leaf 06 (already committed) added the `e2e-fast` 6-shard matrix and the
  `ci-shard-selftest` job. Do not touch those blocks.
- Contract master.md ### C4 (names, matrices, step commands, timeouts)
  and ### C5 S9 (the exact assertions).

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `.github/workflows/ci.yml:145-189` - `go-test-race` job; `timeout-minutes: 30` :148; package list :175-189.
- `.github/workflows/ci.yml:192-220` - `go-test` job; `timeout-minutes: 20` :195; `run: go test -short -count=1 -p 2 ./...` :214; `make test-toolprov` step :216-220.
- `.github/workflows/ci.yml:404-419` - `ci-success` (already 10 `needs` after leaf 06; do not change).
- `Makefile` after leaf 05: `RACE_PACKAGE_PATTERNS` (16 patterns incl. cluster+bus), targets `go-test-shard`, `go-test-race-shard`, vars `CI_SHARD_INDEX`/`CI_SHARD_TOTAL`/`CI_SHARD_WEIGHTS`.
- `scripts/ci-contract-selftest.py` - committed gate (S9, S11), read-only.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```yaml
  go-test:
    name: Go tests (full, shard ${{ matrix.shard }}/4)
    timeout-minutes: 15
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3, 4]
    # ... -> run: make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=${{ matrix.shard }}
    # ... -> if: matrix.shard == 1 ; run: make test-toolprov

  go-test-race:
    name: Go tests (race, high-risk pkgs, shard ${{ matrix.shard }}/3)
    timeout-minutes: 15
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3]
    # ... -> run: make go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=${{ matrix.shard }}
```

### What This Leaf Consumes

- [C3] `make go-test-shard` / `make go-test-race-shard` with
  `CI_SHARD_TOTAL`/`CI_SHARD_INDEX`; `RACE_PACKAGE_PATTERNS`.
- [C4] names / matrices / step text / timeouts.
- [C5 S9, S11] the gate assertions that define done.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Convert `go-test`: `name`, `timeout-minutes: 15`, add `strategy.fail-fast: false` + `matrix.shard: [1, 2, 3, 4]`, replace the `go test (short)` run step with `make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=${{ matrix.shard }}`, keep the toolprov step and add `if: matrix.shard == 1` | Modify: `.github/workflows/ci.yml` (:192-220) | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S9'` | no matrix; `run: go test -short ... ./...` present | `PASS: S9` | Given the go-test block; When S9 scans it; Then matrix == `[1, 2, 3, 4]`, shard step text matches, `if: matrix.shard == 1` sits on the toolprov step, timeout 15 |
| T2 | Convert `go-test-race`: `name`, `timeout-minutes: 15`, `strategy` + `shard: [1, 2, 3]`, replace the 14-pattern `run:` block with `make go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=${{ matrix.shard }}` | Modify: same (:145-189) | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S9'` | no matrix; inline list present | `PASS: S9` | Given the go-test-race block; When S9 scans it; Then matrix == `[1, 2, 3]`, the step command matches, timeout 15, and the 14 inline pattern lines are gone |
| T3 | Rewrite the two jobs' comments so they describe the sharded invocation and point at `RACE_PACKAGE_PATTERNS` (the `-race` per-package note at :161-166 and the `-p 2` note at :212-213) | Modify: same (:146-148, :161-174, :211-214) | `grep -n "RACE_PACKAGE_PATTERNS" .github/workflows/ci.yml` | n/a | exactly one mention, on the go-test-race comment, no stale "16 package" list | Given the comments; When read; Then they explain `-p 2` lives in `$(GO_TEST_PACKAGE_FLAGS)` and the race universe lives in the Makefile `RACE_PACKAGE_PATTERNS` |
| T4 | Run the full contract gate and YAML parse | same | `python3 scripts/ci-contract-selftest.py; echo "exit=$?"` | S9 FAIL at T1 | S7, S8, S9, S10, S11 PASS; S12 FAIL only (leaf 08 owns it) | Given the edited ci.yml; When the gate runs; Then the only remaining FAIL is S12 and YAML parses |

Exact YAML blocks (updated, keeping the existing step comments where still
true):

```yaml
  go-test-race:
    name: Go tests (race, high-risk pkgs, shard ${{ matrix.shard }}/3)
    runs-on: ubuntu-latest
    timeout-minutes: 15
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3]
    steps:
      - uses: actions/checkout@v4

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true

      - name: Download deps
        run: go mod download

      - name: Install cgo build deps (alsa headers for the oto audio driver)
        run: sudo apt-get update -qq && sudo apt-get install -y -qq libasound2-dev

      - name: go test -race (high-risk packages, sharded: shard ${{ matrix.shard }}/3)
        run: make go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=${{ matrix.shard }}
```

```yaml
  go-test:
    name: Go tests (full, shard ${{ matrix.shard }}/4)
    runs-on: ubuntu-latest
    timeout-minutes: 15
    strategy:
      fail-fast: false
      matrix:
        shard: [1, 2, 3, 4]
    steps:
      - uses: actions/checkout@v4

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
          cache: true

      - name: Download deps
        run: go mod download

      - name: Install cgo build deps (alsa headers for the oto audio driver)
        run: sudo apt-get update -qq && sudo apt-get install -y -qq libasound2-dev

      - name: go test -short (sharded: shard ${{ matrix.shard }}/4)
        run: make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=${{ matrix.shard }}

      - name: go test (toolprov_gate wiring pins)
        if: matrix.shard == 1
        run: make test-toolprov
```

Verify commands:

```bash
python3 scripts/ci-contract-selftest.py; echo "exit=$?"   # expect S7,S8,S9,S10,S11 PASS; only S12 FAIL
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/ci.yml')); print('yaml ok')" \
  || ruby -ryaml -e 'YAML.load_file(".github/workflows/ci.yml"); puts "yaml ok"'
grep -n "\./internal/" .github/workflows/ci.yml || echo "no inline package patterns left"
```

## Self-Verification Checklist

- [ ] `go-test`: matrix `[1, 2, 3, 4]`, timeout 15, step `make go-test-shard CI_SHARD_TOTAL=4 CI_SHARD_INDEX=${{ matrix.shard }}`, toolprov step with `if: matrix.shard == 1`
- [ ] `go-test-race`: matrix `[1, 2, 3]`, timeout 15, step `make go-test-race-shard CI_SHARD_TOTAL=3 CI_SHARD_INDEX=${{ matrix.shard }}`, inline 14-pattern list removed
- [ ] `ci-contract-selftest.py` shows `PASS: S9`; only S12 remains FAIL
- [ ] YAML parses; only `.github/workflows/ci.yml` modified; leaf 06's blocks untouched
- [ ] `git diff -- scripts/` and `git diff -- Makefile` empty
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `.github/workflows/ci.yml`
2. **Verify command + output:** `python3 scripts/ci-contract-selftest.py` PASS/FAIL block + exit code; YAML parse line; `git diff --stat -- .github/workflows/ci.yml`
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Both matrices match C4; the `--total` inside the step equals the matrix length
- [ ] `if: matrix.shard == 1` is on the toolprov step only (not job-level)
- [ ] Inline race package list fully removed; `RACE_PACKAGE_PATTERNS` mentioned only in a comment here
- [ ] `e2e-fast` and `ci-shard-selftest` blocks from leaf 06 unchanged in the diff
- [ ] `ci-success` still has exactly 10 needs (untouched)
- [ ] YAML valid; no TAB indentation in workflow
- [ ] No debug artifacts, no TODO, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Why the toolprov pins ride shard 1: a dedicated job pays a second
  `internal/daemon` test compile (~2 min) for a ~60-90s test (Rulings R5).
  If the first PR run shows shard 1 above 360s, Q2 in master.md lists the
  fallback (standalone job).
- The race job now runs `go list $(RACE_PACKAGE_PATTERNS)` inside the make
  target; with cluster and bus added the universe grows by two packages -
  they were the code-quality.yml race-detector's scope, so coverage is
  preserved rather than grown (Rulings R3).
