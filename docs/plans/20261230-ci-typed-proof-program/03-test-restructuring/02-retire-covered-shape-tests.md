# Proof-Gated Shape-Test Retirement - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT delete, skip, weaken, or rewrite any
> BEHAVIORAL test. Only census-confirmed `retirable=true` rows may be deleted.
> Do NOT commit. Do NOT run git add. Do NOT use read_file on existing source;
> explore with search_files / terminal cat. After writing a file, do NOT read it
> back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Retire shape-only unit tests that the committed census marks
  `retirable=true` and whose proof gate has landed, in at most 2 `_test.go`
  files; regenerate the census snapshot. Close with a recorded negative if zero
  rows qualify.
- **Dependencies:** 01-shape-test-census (snapshot committed); branch 02 ratchet
  live; branch 01 typed seams landed
- **Estimated Context:** 65K
- **Budget:** wall [25m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C1

## Goal

Delete only the tests the measurement proves are covered, so CI gets cheaper
without losing behavioral coverage. The only authority is
`docs/ci/shape-test-census.json`: rows `retirable=true` with a landed proof gate.
Zero qualifying rows is a valid, recorded outcome.

## Context

- Snapshot: `docs/ci/shape-test-census.json` (C4). Filter with:
  `python3 -c "import json;d=json.load(open('docs/ci/shape-test-census.json'));print(*[r for r in d['rows'] if r['retirable']],sep='\n')"`
- Proof gates that may justify a deletion: `strictjson` (branch 01 converted
  seam file + `TestTypedPin_*` pin in the same package), `exhaustive-linter`
  (package has `//exhaustive:enforce`), `mapany-ratchet` (seam package in the
  C3 scope).
- Verifications after deletion: the package must still compile and pass:
  `go test ./<pkg>/ -p 2`. If any deleted test was the only cover for a behavior
  (a surviving assertion breaks), STOP and restore that test; it was misclassified
  — record the delta in the report for the orchestrator (do not edit the census
  tool).
- Retired tests lower `totals.tests`; regenerate the snapshot with the same
  command as 03/01 and commit the diff.

## Verified Anchors

- `docs/ci/shape-test-census.json` - measured rows (only authority).
- `docs/plans/20261230-ci-typed-proof-program/03-test-restructuring/orchestrator.md` B3-1 - retirable rule.
- `internal/comm/wsclass/wsclass_test.go:8` - `TestWSClassConstants` (pilot candidate ONLY if its census row is `retirable=true`; it asserts wire strings -> expected `proof=none`).
- `internal/config/sync_chat_config_test.go:26` - `TestLoadJSON5_SyncChatEnabledRoundTrip` (pilot candidate ONLY if `retirable=true`).
- `scripts/shape-test-census.py` - regenerate the snapshot.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Deletions in at most 2 `_test.go` files (function-level removal only)
- Regenerated `docs/ci/shape-test-census.json`

### What This Leaf Consumes

- [C4 census] - row ids, `retirable`, `proof`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | List qualifying rows and pick ≤2 files | (report) | `python3 -c "import json;d=json.load(open('docs/ci/shape-test-census.json'));rows=[r for r in d['rows'] if r['retirable']];print(len(rows));[print(r['id'],r['file'],r['test'],r['proof']) for r in rows]"` | n/a | list recorded | Given the snapshot; When filtered; Then the qualifying row ids are known |
| T2 | Delete qualifying tests only | Modify: up to 2 `_test.go` files (function removal) | `go test ./<pkg>/ -p 2` per touched package | n/a (deletion is the change) | packages compile and pass | Given row `shape-NNNN` at file:line; When its function is removed; Then the row's test no longer exists; no other assertion changed |
| T3 | Regenerate snapshot | Modify: `docs/ci/shape-test-census.json` | `python3 scripts/shape-test-census.py --out docs/ci/shape-test-census.json && git diff --stat docs/ci/shape-test-census.json` | n/a | totals.tests decreased by exactly the number of deleted tests | Given the deletion; When regenerated; Then snapshot reflects the new count |

**Stop conditions (do NOT force work):**
- If T1 prints 0 qualifying rows: make NO file edits; report
  `RETIREMENT SKIPPED — zero retirable rows measured (N tests, M shape-only, K proof=none)`
  with the exact numbers. Done.
- If a qualifying row's proof gate is not yet on this branch: skip that row and
  record why.

## Self-Verification Checklist

- [ ] Every deleted function maps to a `retirable=true` row id (listed in report)
- [ ] No behavioral test deleted; no assertion changed in surviving tests
- [ ] `go test ./<pkg>/ -p 2` green for each touched package; `go build ./...` clean
- [ ] Snapshot regenerated; `totals.tests` delta == number of deleted tests
- [ ] At most 3 files touched (≤2 `_test.go` + snapshot)
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every modified path
2. **Census rows retired:** id, file, test, proof (or SKIPPED with numbers)
3. **Verify command + output:** go test + snapshot diff; last 20 lines
4. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Each deletion cites a row id that is `retirable=true` in the PRE-change snapshot
- [ ] Deleted function was shape-only; no behavioral coverage lost
- [ ] Snapshot diff is a pure count decrease (no reclassification churn)
- [ ] Zero-row outcome: no edits, recorded negative with numbers
- [ ] No debug artifacts; no gate test edited

Output: APPROVED or specific gaps with file:line.

## Notes

- Deleting a test is irreversible coverage loss if the proof is weak: when in
  doubt, keep the test and record `proof=weak` in the report.
- Do not delete `TestAllSetters_NilSafe` here; the setter analyzer's retirement
  decision is a separate measured item in 05/02 (branch 02 O3).
