# CI timing report — first baseline

- **run id:** 53192865321 (workflow `CI`, branch `main`, conclusion `success`)
- **commit:** 6175e33c5973bb3d565b7ed4d168d12750781998
- **date:** 2027-01-01 (run created 2027-01-01T20:09:38Z UTC)
- **command:** `python3 scripts/ci-timing-report.py --run 53192865321 --repo bhodgens/meept`
  (add `--json OUT` to write the C5 JSON; `gh run view 53192865321 --repo bhodgens/meept --json jobs`
  is the fetch the tool performs)
- **scope note:** `code-quality.yml` duplicate job times are NOT included in this
  report — it is a separate workflow. Measure it by running the same tool with a
  code-quality run id:
  `python3 scripts/ci-timing-report.py --run <code-quality-run-id> --repo bhodgens/meept`.

## Measured run (verbatim tool output)

```text
| job | status | conclusion | queue_s | run_s | critical_path |
| --- | --- | --- | --- | --- | --- |
| Go tests (full, shard 3/4) | completed | success | - | 443 | false |
| Go tests (full, shard 1/4) | completed | success | - | 465 | false |
| E2E hermetic fast tier (2/6) | completed | success | - | 585 | false |
| Go tests (full, shard 2/4) | completed | success | - | 308 | false |
| Misc gates (audits, ids, setters, selftests) | completed | success | - | 179 | false |
| E2E hermetic fast tier (1/6) | completed | success | - | 467 | false |
| Go tests (race, high-risk pkgs, shard 2/3) | completed | success | - | 395 | false |
| Go static analysis | completed | success | - | 422 | false |
| Go tests (race, high-risk pkgs, shard 1/3) | completed | success | - | 372 | false |
| Go tests (full, shard 4/4) | completed | success | - | 402 | false |
| E2E hermetic fast tier (5/6) | completed | success | - | 527 | false |
| Go tests (race, high-risk pkgs, shard 3/3) | completed | success | - | 365 | false |
| deadcode reachability gate | completed | success | - | 233 | false |
| E2E hermetic fast tier (6/6) | completed | success | - | 554 | false |
| E2E hermetic fast tier (4/6) | completed | success | - | 516 | false |
| E2E hermetic fast tier (3/6) | completed | success | - | 460 | false |
| CI success | completed | success | - | 3 | false |

critical_path_s=0 jobs=
```

## Live-payload findings (UNMEASURED fields, not invented)

The run above is real and successful, but two inputs the C5 contract needs are
absent from the `gh run view --json jobs` payload (gh 2.86.0):

1. **`queue_s` is `-` (null in C5 JSON) for every job.** `gh run view --json jobs`
   returns per-job `startedAt` / `completedAt` but no `createdAt`, so
   `queue_s = startedAt − createdAt` cannot be computed from the C5 fetch.
   (Run-level createdAt is available separately: `gh run view 53192865321 --json createdAt`
   -> `2027-01-01T20:09:38Z`; it is not per-job queue time and is not substituted.)
2. **Critical path is UNMEASURED on the live payload.**

   `UNMEASURED — gh run view 53192865321 --repo bhodgens/meept --json jobs — job names are matrix display names (`Go static analysis`, `Go tests (full, shard 1/4)`, `E2E hermetic fast tier (1/6)`, `deadcode reachability gate`) and do not match the `ci-success` needs ids (go-static-analysis, misc-gates, go-test-race, go-test, e2e-fast, deadcode); the payload also has no per-job createdAt`

   Per the 2027-01-01 addendum, needs-set names absent from the input's jobs
   are ignored without error, so the tool truthfully reports
   `critical_path_s=0 jobs=`. Closing this gap (fetch job ids via
   `gh api repos/bhodgens/meept/actions/runs/<id>/jobs`, and take job
   `created_at` from that payload) extends C5 and is recorded here as a gap,
   not patched in under this leaf.

### Observed run composition (from the same payload, startedAt/completedAt only)

- 17 jobs: `go-test` 4 shards (308–465s run), `go-test-race` 3 shards
  (365–395s), `e2e-fast` 6 shards (460–585s), `go-static-analysis` 422s,
  `misc-gates` 179s, `deadcode` 233s, `ci-success` 3s.
- Earliest job start 20:09:40Z (2s after run creation 20:09:38Z).
- Longest single job: `E2E hermetic fast tier (2/6)` at 585s; latest finish
  is `CI success` at 20:22:17Z, 759s after run creation. That is an upper
  bound on the run wall clock, not the C5 critical-path figure (which needs
  job-id matching); it is reported as an observation only.

## Fixture reference (synthetic gate fixture, not a real run)

`scripts/testdata/ci-run-fixture.json` is the frozen gate fixture validated by
`python3 scripts/test_ci_timing_report.py -v`. It is synthetic (run id 0,
timestamps 2026-12-29) and is shown here only as the schema/arithmetic
reference, never as measured data:

```text
| job | status | conclusion | queue_s | run_s | critical_path |
| --- | --- | --- | --- | --- | --- |
| go-static-analysis | completed | success | 20 | 420 | false |
| python-audits | completed | success | 15 | 180 | false |
| go-test-race | completed | success | 60 | 780 | false |
| go-test | completed | success | 45 | 740 | false |
| go-setter-tests | completed | success | 10 | 120 | false |
| pkg-id-tests | completed | success | 12 | 170 | false |
| e2e-fast | completed | success | 30 | 1980 | true |
| deadcode | completed | success | 25 | 300 | false |
| census-selftest | completed | success | 8 | 60 | false |

critical_path_s=2010 jobs=e2e-fast
```

## Regenerate

```bash
python3 scripts/ci-timing-report.py --input scripts/testdata/ci-run-fixture.json
python3 scripts/ci-timing-report.py --run <id> --repo bhodgens/meept
python3 scripts/ci-timing-report.py --run <id> --repo bhodgens/meept --json out.json
```
