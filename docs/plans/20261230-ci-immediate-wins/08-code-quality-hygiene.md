# code-quality.yml Hygiene - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The gate script
> `scripts/ci-contract-selftest.py` ALREADY EXISTS and is committed - your
> job is to make S12 pass; do NOT delete, skip, weaken, or rewrite it, and
> do NOT touch `ci.yml`, the Makefile, or `scripts/`. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat/grep. After writing a file, do NOT read it back - write
> once and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** master.md
- **Scope:** `.github/workflows/code-quality.yml` only: add a top-level
  `concurrency:` cancel block; delete the three jobs that duplicate ci.yml
  (`test`, `e2e-fast`, `race-detector`); keep the six unique gates.
- **Dependencies:** 00T-workflow-contract-selftest validated; cluster/bus
  race coverage pinned in `RACE_PACKAGE_PATTERNS` (leaf 05)
- **Estimated Context:** 30K
- **Budget:** wall [20m] | tool calls [60] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** G3 (parallel with 06: different file)

## Goal

`code-quality.yml` runs on every PR but is NOT a member of the ci-success
gate. It has no concurrency cancel (stacked pushes leave old runs burning
runners) and three of its nine jobs duplicate ci.yml work:

- `test` ("Unit Tests", 428s) - runs `go test -p 2 ./... -v -coverprofile`
  on every PR: a superset/cousin of ci.yml `go-test`.
- `e2e-fast` ("E2E Fast (hermetic)", 868s median with ~510s queue waits) -
  literally `make e2e-fast`, identical to ci.yml `e2e-fast`.
- `race-detector` (151s) - `go test -race ./internal/cluster/ ./internal/queue/ ./internal/bus/`;
  queue is already in ci.yml's race list and cluster/bus are added to
  `RACE_PACKAGE_PATTERNS` (leaf 05, Rulings R3), so the job is redundant.

This leaf removes the three and adds the concurrency block (master.md R5,
C6). Every unique gate stays: `hooks`, `generated-artifacts`, `analyzers`,
`runtime-instrumentation`, `build`, `e2e-gui`.

## Context

- `code-quality.yml` (353 lines) today: `on:` block :3-7, `jobs:` :9, then
  `hooks` :10-64, `generated-artifacts` :66-150, `analyzers` :152-202,
  `race-detector` :204-216, `runtime-instrumentation` :218-230, `build`
  :232-253 (`needs: [hooks, analyzers]`), `test` :255-298
  (`needs: [build]`), `e2e-fast` :300-321 (`needs: [build]`), `e2e-gui`
  :323-353.
- ci.yml has the same concurrency block at :24-27 - copy that exact shape:
  ```yaml
  concurrency:
    group: ${{ github.workflow }}-${{ github.ref }}
    cancel-in-progress: true
  ```
- No other job `needs:` the three removed jobs (only `test` and `e2e-fast`
  themselves `needs: [build]`, and nothing needs them).
- Contract master.md ### C6 and ### C5 S12.

## Verified Anchors

Confirmed at 6e4853d32 on 2026-12-30:

- `.github/workflows/code-quality.yml:1-9` - `name: Code Quality Detection`, `on:` push/pull_request main, `jobs:` at :9 (nothing between `on:` and `jobs:` - that is where `concurrency:` goes).
- `.github/workflows/code-quality.yml:10-64` - `hooks` job (keep).
- `.github/workflows/code-quality.yml:66-150` - `generated-artifacts` job (keep).
- `.github/workflows/code-quality.yml:152-202` - `analyzers` job (keep).
- `.github/workflows/code-quality.yml:204-216` - `race-detector` job (remove).
- `.github/workflows/code-quality.yml:218-230` - `runtime-instrumentation` job (keep).
- `.github/workflows/code-quality.yml:232-253` - `build` job, `needs: [hooks, analyzers]` :235 (keep).
- `.github/workflows/code-quality.yml:255-298` - `test` job (remove).
- `.github/workflows/code-quality.yml:300-321` - `e2e-fast` job (remove).
- `.github/workflows/code-quality.yml:323-353` - `e2e-gui` job (keep, `make e2e-affected-area AREA=gui-flows` at :347).
- `.github/workflows/ci.yml:24-27` - the concurrency block to copy.
- `scripts/ci-contract-selftest.py` - committed gate (S12), read-only.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```yaml
# code-quality.yml top level (between `on:` and `jobs:`)
concurrency:
  group: ${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: true
# job ids present: hooks, generated-artifacts, analyzers,
#                  runtime-instrumentation, build, e2e-gui
# job ids removed: test, e2e-fast, race-detector
```

### What This Leaf Consumes

- [C6] the hygiene contract (concurrency block, removed/kept job ids)
- [C5 S12] the gate assertions that define done

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add the top-level `concurrency:` block between `on:` and `jobs:` (copy ci.yml:24-27) | Modify: `.github/workflows/code-quality.yml` (:7) | `grep -n '^concurrency:' -A2 .github/workflows/code-quality.yml` | no top-level concurrency today | block printed with `cancel-in-progress: true` | Given the file; When S12 scans it; Then a column-0 `concurrency:` block exists with the group and `cancel-in-progress: true` |
| T2 | Delete the `race-detector` job (:204-216) | Modify: same | `python3 scripts/ci-contract-selftest.py 2>&1 \| grep -E '^(PASS\|FAIL): S12'` | job present | S12's `test`/`e2e-fast` arm still FAIL until T3-T4 | Given the file; When the `^  race-detector:` block is removed cleanly; Then no dangling keys remain between `analyzers` and `runtime-instrumentation` |
| T3 | Delete the `test` job (:255-298) | Modify: same | same | job present | `test` id absent | Given the file; When the job block is removed; Then `build` still ends cleanly before `go-test`-free tail and no `needs:` references `test` |
| T4 | Delete the `e2e-fast` job (:300-321) | Modify: same | same | job present; also `no step runs make e2e-fast` | `e2e-fast` id absent; `PASS: S12` | Given the file; When the job block is removed; Then `e2e-gui` directly follows `build` and S12 passes |
| T5 | Add a short header comment above `jobs:` noting the removed duplicates live in ci.yml (optional but review-checked), and validate YAML | Modify: same (:9) | `python3 -c "import yaml; yaml.safe_load(open('.github/workflows/code-quality.yml')); print('yaml ok')" \|\| ruby -ryaml -e 'YAML.load_file(".github/workflows/code-quality.yml"); puts "yaml ok"'` | n/a | YAML parses | Given the edited file; When YAML-parsed; Then valid and the six kept jobs are intact |

Pinned rules:
- Reuse the ci.yml concurrency block VERBATIM (group
  `${{ github.workflow }}-${{ github.ref }}`, `cancel-in-progress: true`).
- Remove whole job blocks including their leading comment lines that only
  describe the removed job; keep the section comments that describe kept
  jobs.
- Do NOT remove `runtime-instrumentation` or `build`: they are out of the
  removal list (master.md C6) even though `build` overlaps ci.yml's
  `go build ./...` - the removal list is frozen.
- Do NOT add `timeout-minutes` to the kept jobs in this leaf (not gated;
  keep the diff minimal).
- `e2e-gui` must keep `make flutter-analyze`, `make e2e-affected-area
  AREA=gui-flows`, `make test-flutter-features`.

Verify commands:

```bash
python3 scripts/ci-contract-selftest.py; echo "exit=$?"    # expect S12 PASS (S7-S11 PASS once leaves 01-07 are in)
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/code-quality.yml')); print('yaml ok')" \
  || ruby -ryaml -e 'YAML.load_file(".github/workflows/code-quality.yml"); puts "yaml ok"'
grep -nE '^  (hooks|generated-artifacts|analyzers|runtime-instrumentation|build|e2e-gui):$' .github/workflows/code-quality.yml
grep -nE '^  (test|e2e-fast|race-detector):$' .github/workflows/code-quality.yml || echo "removed ids absent"
grep -n 'make e2e-fast' .github/workflows/code-quality.yml || echo "no whole-tier e2e-fast step"
```

## Self-Verification Checklist

- [ ] Top-level `concurrency:` block present with `cancel-in-progress: true`
- [ ] Job ids `test`, `e2e-fast`, `race-detector` absent
- [ ] Job ids `hooks`, `generated-artifacts`, `analyzers`, `runtime-instrumentation`, `build`, `e2e-gui` present
- [ ] No `needs:` references a removed job id; `build` still `needs: [hooks, analyzers]`
- [ ] `e2e-gui` still runs the three flutter/gui commands
- [ ] `python3 scripts/ci-contract-selftest.py` shows `PASS: S12`
- [ ] YAML parses; only `.github/workflows/code-quality.yml` modified
- [ ] No deviations (or deviations documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** `.github/workflows/code-quality.yml`
2. **Verify command + output:** `python3 scripts/ci-contract-selftest.py` PASS/FAIL block + exit code; YAML parse line; the removed-ids and whole-tier grep outputs
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Exactly the three named job ids removed; the six kept ids intact (diff review)
- [ ] Concurrency block matches the pinned shape and is at column 0 between `on:` and `jobs:`
- [ ] No dangling `needs:`, no orphan comment lines describing removed jobs
- [ ] `e2e-gui` untouched (its commands still present)
- [ ] Race coverage argument holds: `RACE_PACKAGE_PATTERNS` in the Makefile contains `./internal/cluster/...` and `./internal/bus/...` (cross-leaf check)
- [ ] YAML valid; `git diff -- .github/workflows/ci.yml scripts/ Makefile` empty
- [ ] No debug artifacts, no TODO, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- code-quality.yml is not in the `ci-success` gate, so removing these jobs
  costs no merge-blocking coverage; the duplicates that matter for merging
  are the ci.yml jobs (sharded by leaves 06/07).
- `analyzers` (420s) remains the longest job in this workflow; it is a
  unique gate (staticcheck/gosec/mutexio/fieldguard) and out of scope.
