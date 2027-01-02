# Test-Suite Restructuring - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 documents (00T-census-tool-tests, 01-shape-test-census,
  02-retire-covered-shape-tests, 03-affected-e2e-ci-policy)
- **Scope:** Measure shape-only unit tests with a repeatable census, retire ONLY
  tests that a landed proof gate covers (never behavioral tests), and run
  affected-only e2e on PRs with the full suite on `main`.
- **GitHub child:** #552 (Part of #549).

## Goal

The replaceable slice of CI is shape-only unit tests: JSON round-trip pins,
default-value pins, enum-name pins. Nothing measured them, so retirement would
be a guess. This branch ships the census tool (C4), commits a measured snapshot,
retires only proof-covered rows with a recorded negative if none qualify, and
changes the PR e2e path to affected-only while keeping the full `make e2e-fast`
on `main`. The short-term tree `docs/plans/20261230-ci-immediate-wins/` owns
e2e-fast sharding and workflow dedupe — this branch does NOT touch either.

## Architecture

`scripts/shape-test-census.py` walks `internal/ pkg/ cmd/` `_test.go` files,
classifies each `Test*` function, attributes a proof gate per B3-1, and writes
`docs/ci/shape-test-census.json` (C4). Leaf 02 uses the snapshot as the only
authority for what may be deleted. Leaf 03 adds `scripts/e2e-pr-scope.sh` used
by one `ci.yml` step: PRs run `scripts/e2e-affected.sh` over changed paths,
`main` runs `make e2e-fast`.

## Interface Contracts

Master contracts consumed: **C4** census JSON schema (../master.md); **C3**
mapany baseline (proof gate for `mapany-ratchet` attribution).

Branch-internal contract:

### B3-1: Classification and proof attribution (Owner: 03/01-shape-test-census)

```
class:
  roundtrip    test marshals+unmarshals (json.Marshal/Unmarshal, or Save+Load) and
               compares encoded bytes/keys; no daemon/HTTP/e2e harness
  defaults     test only asserts values returned by DefaultConfig()/zero values
  enum-names   test asserts constant/name lists of an enum type
  behavioral   test invokes handlers/daemons/HTTP/e2e harness or asserts state
               transitions/logic; ANY match wins over the shape classes
  other        none of the above
proof (attribution, conservative):
  strictjson   class == roundtrip AND the file belongs to a converted seam file
               (C2 seam map) AND a TestTypedPin_* pin in the same package asserts
               the same handler's wire keys (the typed struct + pin subsume it)
  exhaustive-linter  class == enum-names AND the package has a //exhaustive:enforce
               switch AND the test asserts only the enum's member set (no wire
               string values)
  mapany-ratchet     class == roundtrip/defaults AND the test asserts a
               map[string]any literal shape inside a seam package
  none         everything else (the safe default)
retirable = class in {roundtrip, defaults, enum-names} AND proof != none
```

### B3-2: PR e2e scope helper (Owner: 03/03-affected-e2e-ci-policy)

```
scripts/e2e-pr-scope.sh [--base-ref <ref>] [--list]
  Resolves merge-base(HEAD, origin/<base-ref>), pipes `git diff --name-only <base> HEAD`
  into scripts/e2e-affected.sh (optionally --list); PR mode only.
  Env: MEEPT_E2E_GO_TEST_CMD stub seam honored through e2e-affected.sh.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-census-tool-tests.md | leaf (gate) | none | 55K | A |
| 01 | 01-shape-test-census.md | leaf | 00T VALIDATED | 75K | B |
| 02 | 02-retire-covered-shape-tests.md | leaf | 01 (snapshot), 02 branch (ratchet live), 01 branch (strict decode) | 65K | C1 |
| 03 | 03-affected-e2e-ci-policy.md | leaf | none (after 01 for census edit-free) | 55K | C2 (parallel with 02) |

02 and 03 are file-disjoint (`_test.go` + snapshot vs `scripts/e2e-pr-scope.sh`
+ ci.yml).

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. Primary checkout on
`plan/ci-typed-proof-program`. Every brief: "Do NOT commit. Do NOT run git add."

### Phase 0: Test Gate

Dispatch 00T-census-tool-tests: python `unittest` tests that FAIL RED because
`scripts/shape-test-census.py` does not exist yet (subprocess invocation asserts
exit 0 + expected JSON keys on a fixture tree — no import of a missing module,
so the test file itself is valid Python). Validate in-session: test runs, fails
for missing-script reason. Commit; set TESTS_VALIDATED.

### Phase 1: 01-shape-test-census

Implement the script, run it on the real tree, commit
`docs/ci/shape-test-census.json`, make 00T pass.

### Phase 2: parallel — 02-retire-covered-shape-tests and 03-affected-e2e-ci-policy

Dispatch both in one call. 02 reads the measured snapshot and retires only
`retirable=true` rows; if none qualify it closes with a recorded negative (no
deletion, snapshot unchanged). 03 edits `ci.yml` e2e-fast step + helper script +
selftest. 03 must not change job structure (no sharding).

### Phase 3: Review and Commit Each Child

Review in-session: census counts non-vacuous (totals.tests > 0), classes sum to
totals.tests, snapshot reproducible (rerun script, diff empty), deleted tests
each cite a census row id, no behavioral test deleted, `ci.yml` diff is the one
e2e step. Run `python3 scripts/test_shape_test_census.py -v`,
`bash scripts/e2e-pr-scope-selftest.sh`. Pass: commit + REVIEWED.

### Phase 4: Integration Review

Run `go test ./... -short -p 2` (or the affected subset) to prove the retirement
did not break compilation; `python3 scripts/shape-test-census.py --out /tmp/c.json && diff /tmp/c.json docs/ci/shape-test-census.json`;
`bash -n scripts/e2e-pr-scope.sh`; line-number corruption grep. Report COMPLETE.

## Review Checklist

- [ ] Census JSON matches C4 schema exactly (keys, value sets); counts add up
- [ ] Classification conservative: behavioral wins; proof default is `none`
- [ ] Every deleted test maps to a `retirable=true` row; commit message cites row IDs
- [ ] Zero behavioral tests deleted; `go test` compile/pass intact
- [ ] `ci.yml` diff: e2e-fast step only; `main` still runs full `make e2e-fast`
- [ ] `e2e-pr-scope.sh` uses `--list`/`e2e-affected.sh` semantics; offline selftest green
- [ ] No edits to `docs/plans/20261230-ci-immediate-wins/` or sharding settings
- [ ] No debug artifacts; line-number corruption absent

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

- Python 3 stdlib only, `argparse`, deterministic sorted output, `--out PATH`
  required for writes; scripts echo a summary count (non-vacuity).
- Python tests: `unittest`, run as `python3 scripts/test_<name>.py -v`
  (precedent: `scripts/test_e2e_chat_harness.py`).
- Bash: bash 3.2-compatible, `set -u`, offline selftests with stub seams.
- Go test files (leaf 02): only delete functions; no assertion weakening.
- `ci.yml`: minimal diff; YAML keys unique.

## Requirement Traceability

Owns master rows R6 (census + gated retirement) and R7 (affected-only PR e2e +
full main).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-census-tool-tests | TESTS_VALIDATED | 1 | commit 452be420a; RED verified in-session (3 unittest failures, missing script) |
| 01-shape-test-census | REVIEWED | 1 | commit 1f594cc4a; python3 scripts/test_shape_test_census.py -v green; real snapshot docs/ci/shape-test-census.json (4.0MB): 16825 tests / 2835 files, classes roundtrip 192 defaults 551 enum-names 20 behavioral 1341 other 14721, retirable 22 (20 roundtrip + 1 defaults mapany-ratchet + 1 enum-names exhaustive-linter); strictjson proof 0 until seam conversions + TestTypedPin tests land |
| 02-retire-covered-shape-tests | REVIEWED | 1 | commit 91a2d6cf0; retired 1 row (TestHandleWSProgress_ValidEvent_SerializesCorrectly, roundtrip/mapany-ratchet, tautological); 20 remaining retirable kept (proof=weak / gate tests; recorded); census re-run 16841 tests/2845 files, retirable 21; orchestrator delta: TestTypedPin_* non-retirable guard, strictjson proof stays 0 (issue #608) |
| 03-affected-e2e-ci-policy | REVIEWED | 1 | commit 5fce8e47d; scripts/e2e-pr-scope.sh (+ --paths seam for E2E_PACKAGES_FILE) + selftest 7/7; ci.yml e2e-fast PR step selects changed paths via merge-base, rc2 falls back to full 6-shard tier; no literal make e2e-fast (contract selftest S10) |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T reaches
TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-census-tool-tests | 20m | 60 | full | none |
| 01-shape-test-census | 35m | 110 | full | `grep -rn` census sweep (~2m) declared bounded |
| 02-retire-covered-shape-tests | 25m | 80 | full | none |
| 03-affected-e2e-ci-policy | 25m | 80 | full | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the cap
over file-disjoint leaves; `low` briefs (none here) open with "MECHANICAL LEAF:
...". Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `python3 scripts/test_shape_test_census.py -v` green.
2. `python3 scripts/shape-test-census.py --out docs/ci/shape-test-census.json && git diff --exit-code docs/ci/shape-test-census.json`
   (idempotent snapshot).
3. `python3 -c "import json;d=json.load(open('docs/ci/shape-test-census.json'));assert sum(d['classes'].values())==d['totals']['tests']>0"`
4. `bash scripts/e2e-pr-scope-selftest.sh` exits 0 with case count ≥ its floor.
5. `grep -n 'e2e-fast\|e2e-affected\|e2e-pr-scope' .github/workflows/ci.yml` — PR
   branch uses the scope helper, push main uses `make e2e-fast`.
6. `go build ./...` (retirement left packages compiling).

## Test Gate

Test leaves: `00T-census-tool-tests.md` (Phase 0, validated by the control agent
in-session).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | census classification + C4 output | 03/01 | `scripts/test_shape_test_census.py` (fixture tree, class/proof/retirable cases) | n/a (offline tool) | PENDING |
| F2 | gated retirement | 03/02 | snapshot row citations (review check) | `go test ./... -short -p 2` compiles | PENDING |
| F3 | PR affected-only / main full e2e | 03/03 | `scripts/e2e-pr-scope-selftest.sh` | ci.yml diff review + `--list` run | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- Q1 (03/02): if the census yields zero `retirable=true` rows, the leaf closes
  with a recorded negative and deletes nothing (master Q2). Do not force a
  deletion to satisfy the plan.
- Q2 (03/03): base ref resolution relies on `actions/checkout` fetching the PR
  base; the step fetches `origin/<base_ref>` explicitly. If the shallow merge-base
  is unavailable in a fork PR, fall back to the full suite (safe default) and
  log it.
- Q3: doc-only PRs may match zero suites; `e2e-affected.sh` behavior (smoke
  fallback / nothing) is used as-is, not redefined here.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Do not change `scripts/e2e-affected.sh` or `e2e/manifest.json` in this branch.
- Retired tests reduce the census totals; the regenerated snapshot is the proof.
- Short-term tree non-duplication: no sharding, no workflow dedupe edits here.
