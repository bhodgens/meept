# CI Timing Report Tool - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests `scripts/test_ci_timing_report.py` are committed and FAIL RED;
> make them pass without editing them or the fixture. Do NOT commit. Do NOT run
> git add. Do NOT use read_file on existing source; explore with search_files /
> terminal cat. After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement `scripts/ci-timing-report.py` (C5) and commit a first real
  report `docs/ci/ci-timing.md` from one real `main` run (or mark UNMEASURED
  with the blocked command if the API is unreachable).
- **Dependencies:** 00T-timing-report-tests (TESTS_VALIDATED)
- **Estimated Context:** 65K
- **Budget:** wall [30m] | tool calls [90] | thinking [full]
- **Budget exceptions:** `gh run view` network calls (≤3) declared bounded
- **Concurrency Group:** B

## Goal

One repeatable command produces per-job queue/setup/run numbers and the critical
path for a CI run, in C5 JSON and a markdown table. The first real report becomes
the baseline `docs/ci/ci-timing.md` used by 04/02 and the 05/02 ledger.

## Context

- CLI (C5): `--run <id> [--repo bhodgens/meept] [--json OUT]` or
  `--input <run.json> [--json OUT]`. `--run` shells out to
  `gh run view <id> --repo <repo> --json jobs`.
- JSON schema (C5, frozen): `{"schema_version":1,"run_id":N,"workflow":"CI",
  "jobs":[{"name","status","conclusion","queue_s","run_s","critical_path"}],
  "critical_path_s":N,"critical_path_jobs":[...]}`.
- Critical path set: the 9 `ci-success` needs jobs (`ci.yml:404-415`). A job in
  the run but not in the set is reported with `critical_path: false` and does
  not affect `critical_path_s`.
- Timestamps: ISO-8601 `Z`; compute in UTC seconds (integers).
- Markdown mode (B4-1): table header exactly
  `| job | status | conclusion | queue_s | run_s | critical_path |` then rows in
  the input job order, footer `critical_path_s=<n> jobs=<comma list>`.
- Run id in `--input` mode: accept `run_id` from the file if present, else 0.

## Verified Anchors

- `.github/workflows/ci.yml:404-418` - `ci-success` job and `needs` list.
- `docs/plans/20261230-ci-typed-proof-program/master.md` C5 - schema/CLI.
- `scripts/testdata/ci-run-fixture.json` - gate fixture (expected critical path 2010, e2e-fast).
- `scripts/test_ci_timing_report.py` - gate tests (must pass untouched).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
scripts/ci-timing-report.py            # C5 CLI
docs/ci/ci-timing.md                   # first real report (measured or UNMEASURED)
```

### What This Leaf Consumes

- [C5 timing report] - CLI and JSON schema.
- [B4-1 markdown] - table columns + footer.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Implement the report tool | Create: `scripts/ci-timing-report.py` | `python3 scripts/test_ci_timing_report.py -v` | gate tests fail before T1 | gate tests PASS | Given the fixture; When run with `--json`; Then C5 JSON exact; markdown mode prints the B4-1 table |
| T2 | Produce the first real report | Create: `docs/ci/ci-timing.md` | `python3 scripts/ci-timing-report.py --run <latest-main-run-id> --repo bhodgens/meept` | n/a | report committed | Given the latest completed `CI` run on `main` (`gh run list --workflow=CI --branch main --limit 1 --json databaseId,conclusion,createdAt`); When the tool runs; Then `docs/ci/ci-timing.md` contains the generated markdown plus a header block: run id, commit SHA, date, command, and a one-line note that code-quality.yml duplicate job times are NOT included (separate workflow) |
| T3 | Record the UNMEASURED path if offline | (in `docs/ci/ci-timing.md`) | review | n/a | either measured table or an explicit `UNMEASURED — <blocked command> — <error>` block | Given gh API unavailable; Then no numbers are invented |

## Self-Verification Checklist

- [ ] `python3 scripts/test_ci_timing_report.py -v` green (gate tests + fixture untouched)
- [ ] `python3 -m py_compile scripts/ci-timing-report.py` clean
- [ ] `docs/ci/ci-timing.md` numbers come from a real run output (or explicit UNMEASURED)
- [ ] Only `scripts/ci-timing-report.py` + `docs/ci/ci-timing.md` created
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** both paths
2. **Verify command + output:** gate tests; the real report's critical_path line
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] C5 keys exact; critical-path set matches `ci.yml:404-415`
- [ ] No network in tests; `--run` path isolated from `--input` path
- [ ] `docs/ci/ci-timing.md` carries run id + commit + command (reproducible)
- [ ] Gate tests untouched; no debug artifacts; gofmt/py_compile clean

Output: APPROVED or specific gaps with file:line.

## Notes

- The tool is read-only; it never writes to the repo except the `--json OUT` path
  given by the caller.
- `code-quality.yml` runs are a separate workflow; report them by running the
  tool with `--run` on a code-quality run id (document the command in the md
  header), do not merge workflows here.
