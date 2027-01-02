# Runner Economics and Observability - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 documents (00T-timing-report-tests, 01-ci-timing-report,
  02-cache-and-runner-decision, 03-typed-decode-benchmarks)
- **Scope:** A repeatable CI timing report (per-job queue/run + critical path),
  cache seeding on `main`, a measurement-gated runner decision, and Go
  benchmarks of typed decode vs `map[string]any` on seam hot paths.
- **GitHub child:** #553 (Part of #549).

## Goal

Ranking CI paydowns today is guesswork: no committed per-job timing report, and
`code-quality.yml` duplicates `ci.yml` work (analyzers 420s, unit tests 428s,
not gating). And the typed-seam program has an unmeasured runtime cost. This
branch makes both measurable before any paydown decision is taken: the report
tool (C5), a first real report, cache seeding on `main` only, a runner decision
doc with a measured GO/NO-GO, and typed-decode benchmarks with a ≤5% regression
budget.

## Architecture

`scripts/ci-timing-report.py` consumes a GitHub Actions run JSON (`gh run view
<id> --json jobs` or a fixture) and emits the C5 JSON and a markdown table.
`docs/ci/ci-timing.md` holds the first real report. `ci.yml` gains a cache
seeding step on `push: main`. `docs/ci/runner-decision.md` holds the measured
GO/NO-GO. `internal/strictjson/decode_bench_test.go` +
`internal/rpc/hotpath_bench_test.go` produce `docs/ci/typed-decode-cost.md`.

## Interface Contracts

Master contract consumed: **C5** CI timing report CLI + JSON schema (../master.md).
Master **C1** `internal/strictjson` API is the benchmark subject (branch 01/01).

Branch-internal contract:

### B4-1: Markdown report + runner decision columns (Owner: 04/01, 04/02)

```
ci-timing-report.py markdown output (stdout when --json is not given):
  | job | status | conclusion | queue_s | run_s | critical_path |
  footer: "critical_path_s=<n> jobs=<comma list>"
docs/ci/runner-decision.md must contain a table:
  | option | PR critical path (measured) | queue wait (measured) | cost/month | verdict | revisit condition |
  with explicit GO / NO-GO per option and the run ids used.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-timing-report-tests.md | leaf (gate) | none | 55K | A |
| 01 | 01-ci-timing-report.md | leaf | 00T VALIDATED | 65K | B |
| 02 | 02-cache-and-runner-decision.md | leaf | 01 (report numbers) | 60K | C1 |
| 03 | 03-typed-decode-benchmarks.md | leaf | 01/01 (C1) | 65K | C2 (parallel with 02) |

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. Primary checkout on
`plan/ci-typed-proof-program`. Every brief: "Do NOT commit. Do NOT run git add."

### Phase 0: Test Gate

Dispatch 00T-timing-report-tests: python `unittest` driving
`scripts/ci-timing-report.py --input <fixture>` via subprocess; tests FAIL RED
because the script does not exist. Validate in-session (valid Python, fails for
missing script). Commit; set TESTS_VALIDATED.

### Phase 1: 01-ci-timing-report

Implement the script, make 00T pass, record a first real report at
`docs/ci/ci-timing.md` from one real `main` run (gh CLI is available; if the
run API is unreachable, commit the fixture-based report and mark the real-run
section `UNMEASURED` with the blocked command).

### Phase 2: parallel — 02-cache-and-runner-decision, 03-typed-decode-benchmarks

Dispatch both in one call (file-disjoint: ci.yml + docs vs Go bench files +
docs). 02 seeds caches on `main` only and writes the decision table from the
report numbers; a NO-GO is an acceptable outcome and must state a revisit
condition. 03 benchmarks C1 decode modes and the rpc hot path; results go into
`docs/ci/typed-decode-cost.md` with the ≤5% budget verdict.

### Phase 3: Review and Commit Each Child

Review in-session: fixture test green, live-run report present or explicitly
UNMEASURED, ci.yml diff is the cache step only (no runner swap without the
measured table), bench commands reproducible (`-count=5 -benchmem`), numbers in
the docs match the captured output. Pass: commit + REVIEWED.

### Phase 4: Integration Review

Run `python3 scripts/test_ci_timing_report.py -v`,
`python3 scripts/ci-timing-report.py --input <fixture> --json /tmp/t.json`,
`go test -run '^$' -bench . -benchmem -count=1 ./internal/strictjson/ ./internal/rpc/`,
grep for line-number corruption. Report COMPLETE with the measured numbers.

## Review Checklist

- [ ] C5 JSON exact (keys, types, critical-path definitions per master)
- [ ] Markdown table columns per B4-1; footer line present
- [ ] Timing definitions: queue_s = started−created, run_s = completed−started
- [ ] Cache seeding on `push: main` only; no PR behavior change beyond restore
- [ ] Runner decision has measured numbers + GO/NO-GO + revisit condition; no
      runner swap without the table
- [ ] Benchmarks: no committed `.md` number without a command that reproduces it
- [ ] No debug artifacts; line-number corruption absent

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

- Python 3 stdlib (`argparse`, `json`, `datetime`), deterministic ordering of
  jobs (workflow order from `needs` or name-sorted), UTC ISO parsing.
- Python tests: `unittest` via subprocess; no network.
- Go benches: `Benchmark*` in `_bench_test.go` files; `b.ReportAllocs()`;
  avoid `b.StopTimer` mistakes; deterministic payloads.
- Bash/YAML: minimal ci.yml edits; YAML keys unique.
- Formatting: gofmt; `python3 -m py_compile`.

## Requirement Traceability

Owns master row R8 (timing report, cache seeding, measurement-gated runner
decision, typed-decode benchmarks).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-timing-report-tests | TESTS_VALIDATED | 1 | commit c850b70f3; RED verified in-session (2 unittest failures, missing script); addendum for 04/01: hardcode CURRENT ci.yml ci-success needs (6 entries incl misc-gates, ci.yml:491-497 after #570), ignore needs names absent from input, jobs[] = all input jobs; frozen test stays green |
| 01-ci-timing-report | REVIEWED | 1 | commit 1f594cc4a; gate green; addendum honored (6-entry needs set incl misc-gates); docs/ci/ci-timing.md records live run 53192865321 with queue_s/critical_path UNMEASURED (gh run view payload lacks per-job createdAt; display names != needs ids) - issue #607 filed |
| 02-cache-and-runner-decision | REVIEWED | 1 | commit b4a44238c; docs/ci/runner-decision.md measured table from gh api runs+jobs payloads (runs 53192865321/53191426808/53110672291; wall 759/687/584s; critical_path_s 753/681/578); status-quo GO, larger/self-hosted NO-GO with flip thresholds; ci.yml cache split restore/save (save main-only) for static tools + deadcode cache; post-change cache effect UNMEASURED pending run |
| 03-typed-decode-benchmarks | REVIEWED | 1 | commit a813fff03; benches internal/strictjson + internal/rpc, docs/ci/typed-decode-cost.md; median-of-5: RPC Strict/clean 1519 vs MapAny 1886 = -19.5% MET; Warn 2627 = +39.3% UNMET; EncodeStruct vs EncodeMap -61.8%; MapAny/EncodeMap baselines moved to strictjson_test (mapany ratchet); all seams stay Warn |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T reaches
TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-timing-report-tests | 20m | 60 | low | none |
| 01-ci-timing-report | 30m | 90 | full | `gh run view` network call (≤3 calls) |
| 02-cache-and-runner-decision | 25m | 80 | full | none |
| 03-typed-decode-benchmarks | 30m | 90 | full | `go test -bench -count=5` (~3m) declared bounded |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the cap
over file-disjoint leaves; `low` briefs open with "MECHANICAL LEAF: minimal
deliberation; do not re-derive pinned contracts." Children run under the
no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `python3 scripts/test_ci_timing_report.py -v` green.
2. `python3 scripts/ci-timing-report.py --input scripts/testdata/ci-run-fixture.json --json /tmp/t.json`
   validates against C5 keys; markdown mode prints the B4-1 table.
3. `grep -n 'cache' .github/workflows/ci.yml` shows seeding guarded by
   `github.event_name == 'push' && github.ref == 'refs/heads/main'`.
4. `go test -run '^$' -bench . -benchmem -count=1 ./internal/strictjson/ ./internal/rpc/` runs; numbers match `docs/ci/typed-decode-cost.md`.
5. `docs/ci/runner-decision.md` table has a verdict per option and run ids.

## Test Gate

Test leaves: `00T-timing-report-tests.md` (Phase 0, validated in-session).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | timing report JSON + markdown | 04/01 | `scripts/test_ci_timing_report.py` (fixture) | live `gh run view` report (or UNMEASURED) | PENDING |
| F2 | cache seeding on main | 04/02 | ci.yml diff review | measured run | PENDING |
| F3 | runner decision | 04/02 | doc table check | measured table | PENDING |
| F4 | typed-decode benchmarks | 04/03 | bench compile | bench numbers + budget verdict | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- Q1 (04/01): if `gh run view` is unavailable offline, the live report section
  reads `UNMEASURED` with the exact blocked command; never fabricate numbers.
- Q2 (04/02): caching e2e binaries/fixtures is out of scope (stale-test false
  greens); Go build cache only.
- Q3 (04/03): budget is ≤5% regression on the hot path; a regression above that
  keeps the seam in `Warn` and records the verdict in 05/02.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Short-term tree `docs/plans/20261230-ci-immediate-wins/` owns sharding/dedupe;
  do not touch job structure here.
- `code-quality.yml` duplicate jobs are a paydown CANDIDATE; this branch measures
  them, it does not delete them. The sibling tree already plans the dedupe;
  `docs/ci/runner-decision.md` records the short-term constraint (free standard
  GitHub-hosted runners only) and treats larger/self-hosted runners as measured
  options to rule on, not actions to take in this tree.
