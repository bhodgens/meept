# Runner decision + tool-cache seeding — measured

- **Leaf:** `docs/plans/20261230-ci-typed-proof-program/04-runner-economics/02-cache-and-runner-decision.md`
- **Measured:** 2027-01-01 (UTC) against `bhodgens/meept`.
- **Scope:** (1) the runner paydown decision as a measured table (NO-GO is a
  valid outcome); (2) cache seeding for the rebuilt tool binaries on
  `push: main` in `.github/workflows/ci.yml`.
- **Constraint (short-term tree):** free standard GitHub-hosted runners only.
  Larger/self-hosted runners are ruled on here; no runner swap is staged in
  this tree.

## Measurement method (exact payloads)

`docs/ci/ci-timing.md` records the first C5 report (run `53192865321`) but its
two decision inputs are `UNMEASURED` on `gh run view --json jobs` (no per-job
`createdAt`, and matrix display names do not match the `ci-success` needs ids —
issue #607). The numbers below therefore come from the jobs API payload, which
carries per-job `created_at`, `started_at`, `completed_at` and `name`:

```bash
gh api repos/bhodgens/meept/actions/runs/<id> --jq '{created_at,run_started_at,updated_at,event,head_branch,head_sha,conclusion}'
gh api repos/bhodgens/meept/actions/runs/<id>/jobs --paginate \
  --jq '.jobs[] | [.id,.name,.conclusion,.created_at,.started_at,.completed_at] | @tsv'
gh api repos/bhodgens/meept/actions/jobs/<job_id> \
  --jq '.name, (.steps[] | [.number,.name,.conclusion,.started_at,.completed_at] | @tsv)'
```

Definitions (unchanged from C5 / B4-1):
`queue_s = started_at − created_at`, `run_s = completed_at − started_at`,
`critical_path_s` = latest `completed_at` among completed jobs whose display
name maps to a `ci-success` needs key − earliest `created_at` in the run.
Display-name → needs-key mapping used (from `.github/workflows/ci.yml`):
`Go static analysis` → `go-static-analysis`; `Misc gates …` → `misc-gates`;
`Go tests (race, …` → `go-test-race`; `Go tests (full, …` → `go-test`;
`E2E hermetic fast tier (…` → `e2e-fast`; `deadcode reachability gate` → `deadcode`.

### Runs used (all real, all `conclusion=success`, fetched 2027-01-01)

| run id | event | ref | head sha | jobs | run created | last job done | wall (created→updated) | billed job-min | per-job queue_s min / median / max | critical_path_s | critical job(s) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 53192865321 | push | main | 6175e33c5 | 17 | 20:09:38Z | 20:22:17Z | 759s | 120 | 1 / 2 / 237 | 753 | E2E hermetic fast tier (4/6) |
| 53191426808 | pull_request | plan/flutter-align | 35401d459 | 17 | 19:57:48Z | 20:09:15Z | 687s | 65 | 2 / 146 / 259 | 681 | Go tests (race, high-risk pkgs, shard 1/3) |
| 53110672291 | pull_request | plan/ci-remaining | bf2712d4c | 17 | 08:04:48Z | 08:14:32Z | 584s | 77 | 2 / 2 / 166 | 578 | Go tests (race, high-risk pkgs, shard 1/3) |

Notes on the measured payloads:
- Every job carries `labels: [ubuntu-latest]` — no run has ever executed on a
  larger or self-hosted runner.
- Run `53192865321` is the full-suite (`push: main`) reference: `e2e-fast` runs
  the whole tier (shards 460–585s). On the two PR runs the affected-only e2e
  scope holds `e2e-fast` to 55–107s per shard, so the PR critical path is set
  by a `go-test-race` shard whose `queue_s` (152s / 259s) plus `run_s`
  (426s / 422s) dominates.
- `billed job-min` = `Σ ceil(run_s/60)` over the run's jobs (GitHub rounds each
  job's minutes up), computed from the same payloads.
- C5's `critical_path_jobs` (within 5% of the latest critical finish) is a
  single job in all three runs.
- Cause of the 152–259s `queue_s` on PR runs is `UNMEASURED` (payload has only
  timestamps; runner-pool/20-concurrent-job-cap attribution is not observable
  from the API). Run `53110672291` shows the same 17-job shape with a 2s median
  queue, so the wait is intermittent, not structural.

## Runner decision (B4-1 columns)

| option | PR critical path (measured) | queue wait (measured) | cost/month | verdict | revisit condition |
| --- | --- | --- | --- | --- | --- |
| (a) status quo — `ubuntu-latest` 2-core standard GitHub-hosted runner | 578s (run 53110672291) and 681s (run 53191426808); full-suite `main` reference 753s (run 53192865321) | per-job `queue_s` median 2s / max 166s (53110672291) and median 146s / max 259s (53191426808); first job starts 2s / 30s after run creation | $0 — standard runners are free in public repositories (docs.github.com/en/billing/concepts/product-billing/github-actions, fetched 2027-01-01); repo `visibility=public` (API). Measured draw: 65–120 billed job-min per run, 99 CI runs in the last 30 days (77 push + 22 pull_request) | **GO** (keep) | Flip if 3 consecutive PR runs either show critical path > 900s, or max per-job `queue_s` > 300s, or a single critical-path job `run_s` > 600s (current max 426s). Then re-rank (b)/(c) against fresh numbers, or shard/thin the critical job. |
| (b) larger GitHub runner (4/8/16-vCPU Linux) | UNMEASURED — no job has ever run on a larger runner; derived ceiling from measured split only: on run 53191426808 at most the critical job's 422s `run_s` (≤ 31% of the 681s path) could move, its 259s `queue_s` cannot | UNMEASURED — same reason | ESTIMATE $129.62/month (4-core, $0.012/min) or $237.64/month (8-core, $0.022/min) = measured 10,802 job-min/month (77 push × 120 + 22 PR × 71) × published per-minute rate (docs.github.com/en/billing/reference/actions-runner-pricing, fetched 2027-01-01); larger runners are billed for public repos. Also **unavailable today**: `owner.type=User` (API), larger runners require an org on GitHub Team or Enterprise Cloud (docs fetched 2027-01-01) | **NO-GO** | Flip to GO only if (1) the repo moves to an org on Team/Enterprise Cloud with a budget line, AND (2) 3 consecutive PR runs show the critical-path job's `run_s` (not `queue_s`) > 600s and CPU-bound (analysis/lint, not waiting), AND (3) a trial on a 4-core runner beats the 578s measured PR critical path by > 120s. |
| (c) self-hosted runner (1 × 8-vCPU Linux) | UNMEASURED — no self-hosted runner exists (all three payloads: `labels: ubuntu-latest`) | UNMEASURED — same reason | ESTIMATE $61.20/month at measured draw: 10,802 job-min ≈ 180 runner-hours × $0.34/h (AWS `c5.2xlarge` 8-vCPU us-east-1 on-demand, price observed 2026-12-31, instancefinder.com/aws/i/c5.2xlarge.html); $248.20/month if the host is kept always-on (730h). Excludes host ops/maintenance, which is UNMEASURED | **NO-GO** | Flip to GO only if (1) 3 consecutive PR runs show max `queue_s` > 300s (pool scarcity proven, which the 2s-median run does not show), AND (2) an already-paid host with ≥8 vCPU / ≥16 GB RAM / ≥100 GB disk exists (sunk cost), AND (3) a trial on that host beats the 578s measured PR critical path. |

No runner option is staged in this tree; both NO-GO rows name the measured
threshold that would flip them.

## Tool-binary cache seeding

Rules applied (leaf + orchestrator Q2): seed on `push: main` only
(`github.event_name == 'push' && github.ref == 'refs/heads/main'`); restore on
every event; keys carry the tool version and OS; **no e2e binaries or fixtures
are cached** (stale-test false greens). `actions/cache@v4` was split into
`actions/cache/restore@v4` + `actions/cache/save@v4` (both sub-actions verified
present at `v4`): restore on all events, save only on `push: main` and only
when `steps.<id>.outputs.cache-hit != 'true'`. The save runs *after* the install
steps (a save next to the restore would store an empty `~/go/bin`).

### 1. Static-analysis tools (golangci-lint v2.16.0, gosec v2.31.0) — ALREADY LANDED, now main-only save

The cache existed before this leaf (commit `a95a6e8d2`, `actions/cache@v4`,
unguarded so PR refs could write their own scope). This leaf keeps the path
(`~/go/bin`) and key (`go-static-tools-${{ runner.os }}-golangci-v2.16.0-gosec-v2.31.0-v1`)
and moves the write behind the main-only guard. Measured effect, same key:

| run (ref) | job id | cache result (step log) | golangci-lint step | gosec step | job `run_s` |
| --- | --- | --- | --- | --- | --- |
| 53066252587 (push main, sha ffa7e1723) | 164322854207 | miss: `Cache not found for input keys: go-static-tools-Linux-golangci-v2.16.0-gosec-v2.31.0-v1` at 01:02:44Z; saved in `Post Cache` at 01:12:37Z → cache `created_at 2027-01-01T01:12:37Z` (cache API) | 197s (01:07:08→01:10:25) | 112s (01:10:28→01:12:20) | 622s |
| 53191426808 (PR) | 164717483145 | hit: `Cache restored from key: go-static-tools-Linux-golangci-v2.16.0-gosec-v2.31.0-v1` at 20:00:58Z | 153s (20:03:15→20:05:48) | 49s (20:05:51→20:06:40) | 414s |
| 53192865321 (push main) | 164722039843 | hit: same key at 20:10:10Z | 122s (20:13:42→20:15:44) | 35s (20:15:46→20:16:21) | 422s |

- Measured saving per run with the cache: golangci-lint step **197s → 122s (−75s)**
  and gosec step **112s → 35s (−77s)** on the main comparison; the cached PR run
  was 153s / 49s. Caveat: the miss run and the warm runs are different commits
  (ffa7e1723 vs 6175e33c5 / 35401d459) and one cold sample exists; each step
  includes both the version check and the run.
- Cache step overhead measured: restore 2s (`Cache Go static-analysis tools` step
  20:10:10→20:10:12 on run 53192865321); on main with the new split the save adds
  one `actions/cache/save` step on a miss only (post-change, see below).

### 2. deadcode v0.52.0 — NEW cache

`~/go/bin/deadcode`, key `deadcode-${{ runner.os }}-v0.52.0`; install step now
reuses the cached binary when `go version -m` reports `golang.org/x/tools v0.52.0`
(regex verified against a real `deadcode` binary: `mod\ tgolang.org/x/tools\tv0.52.0`).
No such cache exists yet (`gh api repos/bhodgens/meept/actions/caches` on
2027-01-01: 10 caches, none keyed `deadcode-*`).

Measured cold install step (no cache, the ceiling for the saving):
- 17s on run 53192865321 job 164722039941 (`Install deadcode` 20:10:32→20:10:49)
- 3s on run 53191426808 job 164717483257 (`Install deadcode` 20:01:07→20:01:10)

Expected saving: **≤ 17s per run** (the entire measured install step), and
**0s on the critical path**: the deadcode job finishes 518s (53192865321), 377s
(53191426808) and 397s (53110672291) before the critical-path finish in all
three runs. This is a hygiene win, not a critical-path change.

**Post-change effect: `UNMEASURED — post-change run pending`.** No run carries
the new ci.yml yet. Verify after it lands on `main`:

```bash
python3 scripts/ci-timing-report.py --run <post-change-run-id> --repo bhodgens/meept
gh api repos/bhodgens/meept/actions/runs/<post-change-run-id>/jobs --paginate \
  --jq '.jobs[] | select(.name=="deadcode reachability gate") | [.id,.created_at,.started_at,.completed_at] | @tsv'
gh api repos/bhodgens/meept/actions/jobs/<deadcode-job-id> \
  --jq '.steps[] | select(.name=="Install deadcode") | [.started_at,.completed_at] | @tsv'
gh api "repos/bhodgens/meept/actions/caches?key=deadcode-Linux-v0.52.0" --jq '.actions_caches[] | [.key,.ref,.created_at] | @tsv'
```

Pass state: a `push` run on `main` creates `deadcode-Linux-v0.52.0` on
`refs/heads/main`, a PR run reports `Cache restored from key:
deadcode-Linux-v0.52.0` and **no** PR run creates a cache entry, and the
`Install deadcode` step is ≤ the 17s measured ceiling.

## Cache storage headroom (measured)

`gh api repos/bhodgens/meept/actions/caches --paginate --jq '[.actions_caches[].size_in_bytes]|add'`
→ 3,252,869,748 bytes (3.03 GiB) across 10 caches against the 10 GB per-repo
cache allowance (docs fetched 2027-01-01); the largest single cache is the
static-tools one at 69,419,101 bytes (66.2 MiB). The deadcode cache is one
binary in that same range.

## Open gaps (recorded, not acted on here)

- **Issue #607 / C5 tool:** `scripts/ci-timing-report.py` still reports
  `queue_s` and `critical_path_s` as UNMEASURED for `gh run view --json jobs`
  input (no per-job `createdAt`, display names ≠ needs ids). The numbers in this
  doc come from the jobs API payload via the mapping above; folding that fetch
  into the tool is follow-up work, not this leaf.
- `code-quality.yml` (99 runs in the same 30-day window) is a separate workflow
  and is not part of this cost estimate or the CI critical path.
- Cost figures are estimates: they multiply measured job-minutes by a published
  per-minute rate; the per-minute rates and the `$0.34/h` instance price are
  external list prices fetched 2027-01-01 / observed 2026-12-31, not invoices.
