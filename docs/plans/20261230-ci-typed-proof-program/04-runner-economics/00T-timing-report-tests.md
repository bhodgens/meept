# CI Timing Report Tool Test Gate - Implementation Leaf (Test Gate)

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY - do NOT write or modify implementation files. Tests must
> FAIL RED because `scripts/ci-timing-report.py` does not exist yet. Do NOT
> commit. Do NOT run git add. Do NOT use read_file on existing source; explore
> with search_files / terminal cat. After writing a file, do NOT read it back -
> write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Author `scripts/test_ci_timing_report.py` (python `unittest`,
  subprocess on a recorded `gh run view --json jobs` fixture) and the fixture
  `scripts/testdata/ci-run-fixture.json` pinning C5 + B4-1.
- **Dependencies:** none (Phase 0; 04/01 gated on this leaf)
- **Estimated Context:** 55K
- **Budget:** wall [20m] | tool calls [60] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the timing report contract before the tool exists: C5 JSON keys, queue/run
definitions, critical path over the `ci-success` `needs` set, and the B4-1
markdown table.

## Context

- Input shape: `gh run view <id> --json jobs` returns `{"jobs":[{name, status,
  conclusion, createdAt, startedAt, completedAt, ...}]}` (timestamps ISO-8601
  UTC). The fixture uses that shape only; the tool ignores extra keys.
- Definitions (master C5): `queue_s = startedAt − createdAt`;
  `run_s = completedAt − startedAt`; critical path = the `ci-success` `needs`
  set (`.github/workflows/ci.yml:404-415`): go-static-analysis, python-audits,
  go-test-race, go-test, go-setter-tests, pkg-id-tests, e2e-fast, deadcode,
  census-selftest; `critical_path_s` = latest completedAt among those − earliest
  createdAt in the run; `critical_path_jobs` = jobs whose completedAt is within
  5% of the latest.
- Test precedent: `scripts/test_e2e_chat_harness.py` (unittest + subprocess).

## Verified Anchors

- `.github/workflows/ci.yml:404-415` - `ci-success` `needs` list (critical-path set).
- `docs/plans/20261230-ci-typed-proof-program/master.md` C5 - JSON schema.
- `docs/plans/20261230-ci-typed-proof-program/04-runner-economics/orchestrator.md` B4-1 - markdown columns.
- `scripts/test_e2e_chat_harness.py:1-30` - test style.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `scripts/testdata/ci-run-fixture.json` — recorded run shape, 9 jobs (the
  `ci-success` set) with concrete timestamps
- `scripts/test_ci_timing_report.py` — unittest suite

### What This Leaf Consumes

- [C5 timing report] - CLI (`--input`, `--json`, `--run`), JSON keys.
- [B4-1 markdown] - columns + footer.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Author the run fixture | Create: `scripts/testdata/ci-run-fixture.json` | `python3 -m json.tool scripts/testdata/ci-run-fixture.json >/dev/null` | n/a (data) | valid JSON; 9 jobs | Given the 9 `ci-success` jobs; When timestamps chosen; Then `e2e-fast` finishes latest (2010s run, 30s queue, completed 10:33:30Z) and every other job ends ≥5% earlier |
| T2 | Schema + math test | Create: `scripts/test_ci_timing_report.py` | `python3 scripts/test_ci_timing_report.py -v` | FAIL: python cannot open `scripts/ci-timing-report.py` | passes after 04/01 | Given fixture; When `--input fixture --json out.json`; Then exit 0; JSON has `schema_version==1`, `run_id`, `workflow`, `jobs[]` each with `name,status,conclusion,queue_s,run_s,critical_path`; `critical_path_s == 2010`; `critical_path_jobs == ["e2e-fast"]` |
| T3 | Markdown mode test | (same file) | `python3 scripts/test_ci_timing_report.py -v` | same RED | passes after 04/01 | Given fixture without `--json`; When run; Then stdout contains `\| job \| status \| conclusion \| queue_s \| run_s \| critical_path \|` and a footer `critical_path_s=2010 jobs=e2e-fast` |

Assertions on parsed JSON, not on formatting; one assertion on the markdown
header row and footer line. Do not import the script as a module.

## Self-Verification Checklist

- [ ] `python3 scripts/test_ci_timing_report.py -v` runs and fails RED for the missing script
- [ ] `python3 -m py_compile scripts/test_ci_timing_report.py` clean
- [ ] Fixture is realistic `gh run view --json jobs` shape, no invented extra keys required by the tool
- [ ] Only the two files created; no implementation files
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** both paths
2. **Verify command + output:** last 20 lines (RED)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Fixture timestamps make the arithmetic unambiguous (documented in test comments)
- [ ] C5 keys asserted; definitions match master (queue, run, critical path)
- [ ] Tests are offline and run via subprocess
- [ ] No implementation written; no git commit / git add run

Output: APPROVED or specific gaps with file:line.

## Notes

- The `ci-success` needs list is duplicated in the tool as a constant (source
  anchor `ci.yml:404-415`); if CI adds a job later, the tool is updated in the
  same commit. Do not parse YAML in the tool for v1.
