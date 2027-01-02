# CI Typed-Proof Program - Rollout Gates and Exit-Criteria Ledger

Living ledger for branch 05-program-tracking (leaf 05/02-rollout-gates-exit-criteria).
Evidence sources: `docs/ci/ci-timing.md`, `docs/ci/shape-test-census.json`,
`docs/ci/typed-decode-cost.md`, `docs/ci/runner-decision.md`, and
`docs/plans/20261230-ci-typed-proof-program/05-program-tracking/record.md`.
Every number below is a real command output from 2027-01-01 (UTC) at branch
head `59d56dd66` or the named run id; the benchmark row cites the recorded run
in `docs/ci/typed-decode-cost.md` (2027-01-01T21:59Z, commit `c95f72917`).
A `current` value is a real command output or the literal `UNMEASURED`; nothing
is estimated. Targets and baselines in the
exit-criteria ledger are copied verbatim from `../master.md` `## Exit Criteria`
(never renegotiated).

## Strict-decode rollout state

Promotion gate (01/02 ledger requirement; master C2): a seam may move `Warn` ->
`Strict` only after one full `main` run with zero unknown-field warnings from
in-repo callers, OR an explicit allow-list for external peers. `config.load`
never promotes to `Strict` (tolerant by design, issue #195). Budget rule (04/03):
typed decode <=5% regression on the hot path, else seams stay `Warn`.

| seam | current mode | promoted on | gate evidence |
|------|--------------|-------------|---------------|
| `rpc.epistemic` | Warn | not promoted | default `Warn` (`internal/strictjson/strictjson.go` `seamModes`); owner 01/02 `64963051b` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `rpc.reasoning` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/02 `64963051b` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `rpc.kanban` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/03 `766bb1874` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `rpc.skills` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/03 `766bb1874` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `rpc.dev` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/04 `589ef0004` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `rpc.attention` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/04 `589ef0004` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `rpc.queue` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/04 `589ef0004` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `http.api` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/05 `c2f13a0b9` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `http.server` | Warn | not promoted | default `Warn` (`seamModes`); owner 01/06 `8bc59ed5d` GREEN; 0 promotions: no full `main` run with zero unknown-field warnings recorded; 04/03 Warn/clean +39.3% UNMET, Strict/clean -19.5% MET (`docs/ci/typed-decode-cost.md`, 2027-01-01) |
| `config.load` | Warn (never Strict) | never (never-Strict) | default `Warn`; `Strict` clamped to `Warn` in `internal/config/unknown_keys.go` (issue #195), so the promotion gate never applies; owner 01/07 `daf35e711` GREEN; `TestConfigTolerance_StrictNeverRejects` PASS (2027-01-01) |

Rollout verification (2027-01-01, `59d56dd66`):

- `go test ./internal/strictjson/ -run 'TestStrictjson_Modes|TestStrictjson_PolicyEnv' -p 2` -> PASS
- `go test ./internal/config/ -run TestConfigTolerance_StrictNeverRejects -p 2` -> PASS (subtests unset/warn/strict/off)
- `grep -rn 'strictjson\.Policy' --include='*.go' internal | grep -v _test.go | wc -l` -> 31
  non-test call sites across 10 seam files (`internal/rpc/{epistemic,reasoning,kanban,skills,dev,attention,queue}.go`,
  `internal/comm/http/{strict_body,server}.go`, `internal/config/unknown_keys.go`)
- `grep -n MEEPT_STRICT_DECODE .github/workflows/*.yml .githooks/*` -> no matches (no CI env override; every seam
  resolves to its `Warn` default)

No seam is promoted by 05/02: the promotion gate is unmet (no full `main` run
carrying the converted seams with zero unknown-field warnings has been
recorded) and the deployed `Warn` mode is +39.3% over the 04/03 budget while
the `Strict` promotion path is -19.5% MET.

## Exit-criteria ledger

| metric | baseline | target | current | command | verdict |
|--------|----------|--------|---------|---------|---------|
| `map[string]any` lines in seam packages | rpc 210, comm 167, config 16 (raw grep lines; commands in 01 branch) | zero in converted seam files; residual recorded and ratcheted | 335 lines at `59d56dd66` (2027-01-01): rpc 130, comm 189, config 16; analyzer 0 new findings (rc=0); baseline 516 keys / 1024 occurrences; growth=0 (rc=0) | `grep -rn 'map\[string\]any' --include='*.go' --exclude='*_test.go' internal/rpc internal/comm internal/config \| wc -l`; `go run ./tools/analyzers/mapany/ ./internal/... ./pkg/... ./cmd/...`; `bash scripts/mapany-baseline-growth-check.sh --base-ref HEAD` | MET |
| New `map[string]any` in named seam packages | ungated | zero new findings; baseline never grows | 0 findings, analyzer rc=0; growth check `base=516 current=516 growth=0 shrink=0` (rc=0) at `59d56dd66` (2027-01-01) | `go run ./tools/analyzers/mapany/ ./internal/... ./pkg/... ./cmd/...`; `bash scripts/mapany-baseline-growth-check.sh --base-ref HEAD` | MET |
| `DisallowUnknownFields` sites | 8 | strictjson `Strict` path on every converted seam, promoted by ledger | strictjson `Strict` path wired on 10/10 seams: 31 non-test `strictjson.Policy` call sites across 10 seam files; 4 direct non-test `.DisallowUnknownFields()` calls at `59d56dd66` (2027-01-01): `internal/strictjson/strictjson.go:236` (shared helper), `internal/comm/http/api_handlers.go:1068`, `internal/agent/quota_resume.go:130`, `internal/agent/budget_resume.go:127`; 0 seams promoted (all `Warn`); promotion-gate evidence UNMEASURED — no full `main` run with zero unknown-field warnings recorded | `grep -rn '\.DisallowUnknownFields()' --include='*.go' internal pkg cmd \| grep -v '_test.go'`; `grep -rn 'strictjson\.Policy' --include='*.go' internal \| grep -v _test.go \| wc -l`; `go test ./internal/strictjson/ -run 'TestStrictjson_Modes\|TestStrictjson_PolicyEnv' -p 2` | UNMEASURED |
| Shape-only tests retired | 0 | only census rows `retirable=true`; zero behavioral tests | 1 retired (`TestHandleWSProgress_ValidEvent_SerializesCorrectly`, `internal/comm/http/server_test.go`, roundtrip, proof=mapany-ratchet, row `shape-4947` with `retirable=true` in the 03/01 census; 03/02 `91a2d6cf0`), 0 behavioral; census regen at `59d56dd66` (2027-01-01): 16,844 tests / 2,846 files, retirable 21, strictjson proof 0 (committed 03/02 snapshot: 16,841 / 2,845, retirable 21) | `python3 scripts/shape-test-census.py --out /tmp/census-0502.json`; `git show 1f594cc4a:docs/ci/shape-test-census.json`; `git show --stat 91a2d6cf0` | MET |
| CI PR critical path | e2e-fast 1994s (pre-sharding) | ≥25% below the post-sharding measured baseline in `docs/ci/ci-timing.md` | PR critical path 578s (run 53110672291) and 681s (run 53191426808), 2027-01-01 = -23.2% / -9.6% vs the post-sharding baseline 753s (main run 53192865321, jobs API); target needs <=564.75s -> UNMET; C5 tool reports `critical_path_s=0 jobs=` (UNMEASURED, issue #607) | `gh api repos/bhodgens/meept/actions/runs/<id>/jobs --paginate --jq '.jobs[] \| [.name,.conclusion,.created_at,.started_at,.completed_at] \| @tsv'` with the needs-key mapping in `docs/ci/runner-decision.md` (runs 53192865321 / 53191426808 / 53110672291); `python3 scripts/ci-timing-report.py --run 53192865321 --repo bhodgens/meept` | UNMET |
| CI `main` | full e2e in ci.yml | full suite on main; PR affected-only | main push run 53192865321 (2027-01-01) ran full e2e (6 shards, run_s 460-585s); PR runs 53191426808 / 53110672291 ran affected-only e2e (e2e shard run_s 55-107s / 139-291s); `scripts/e2e-pr-scope-selftest.sh` 7/7 PASS at `59d56dd66` | `bash scripts/e2e-pr-scope-selftest.sh`; `python3 scripts/ci-timing-report.py --run 53192865321 --repo bhodgens/meept`; `gh api repos/bhodgens/meept/actions/runs/<id>/jobs --paginate --jq '.jobs[] \| [.name,.started_at,.completed_at] \| @tsv'` | MET |
| Typed decode hot path cost | unmeasured | benchmarked; ≤5% regression or seam stays `Warn` | benchmarked 2027-01-01 (`docs/ci/typed-decode-cost.md`, `-count=5`): RPC hot path Strict/clean 1519 vs MapAny 1886 ns/op = -19.5% MET; Warn/clean (deployed default) 2627 vs 1886 = +39.3% UNMET; Lenient/clean 886 = -53.0% MET; EncodeStruct 155.9 vs EncodeMap 408.1 = -61.8% MET; all seams stay `Warn` (0 promoted) | `go test -run '^$' -bench . -benchmem -count=5 ./internal/strictjson/ ./internal/rpc/` | MET |
| Generated wire types | none from openapi schemas | `internal/wiretypes` regenerates deterministically | 200 schemas in `internal/wiretypes/generated.go`; `-check` rc=0, `go build ./internal/wiretypes/` rc=0, `go test ./internal/wiretypes/ -p 2` PASS at `59d56dd66` (2027-01-01) | `go run ./tools/gen-wiretypes -check && go build ./internal/wiretypes/`; `go test ./internal/wiretypes/ -p 2` | MET |

Verdict tally: MET 6, UNMET 1 (`CI PR critical path`), UNMEASURED 1
(`DisallowUnknownFields` sites).

Row notes:

- Row 1: "zero in converted seam files" is enforced as zero NEW
  `map[string]any` (analyzer rc=0; `tools/analyzers/mapany/baseline.txt` is
  516 keys / 1024 occurrences, shrink-or-equal verified). The recorded residual
  is in `record.md` under recorded negatives: 01/02 `purgeAutoClaims` preview/
  execute responses (2 sites), 01/04 `AttentionResolve.Params` (9 sites), 01/06
  25 remaining in `internal/comm/http/server.go` keep-set plus
  `internal/comm/http/config_service.go` and `writeLiveMetrics` (all
  protocol-shaped/dynamic passthrough or committed-test shapes, kept and
  ratcheted). Raw-grep drift: `git grep` over the same three packages at the
  2026-12-30 baseline commit `6e4853d32` gives 210 / 168 / 16 (master records
  167 for comm), at the branch merge-base (main `6175e33c5`, 2027-01-01)
  210 / 206 / 16 (comm lines grew on `main`), and at `59d56dd66`
  130 / 189 / 16. The target is not renegotiated.
- Row 3: the strictjson `Strict` path is wired on every converted seam
  (verified above), but the "promoted by ledger" clause is UNMEASURED: 0 of 10
  seams are promoted because the promotion gate (one full `main` run with zero
  unknown-field warnings from in-repo callers) has not been run — the converted
  seams are not on `main` yet. Verdict is UNMEASURED, never MET by assumption
  (branch orchestrator Q1).
- Row 4: the retired row was `retirable=true` in the 03/01 census snapshot
  (`git show 1f594cc4a:docs/ci/shape-test-census.json`, id `shape-4947`,
  `proof=mapany-ratchet`, `class=roundtrip`) and is absent from the current
  census; 0 behavioral tests were retired (03/02 `91a2d6cf0` removed only that
  test from `internal/comm/http/server_test.go`). The committed census at
  `docs/ci/shape-test-census.json` is the 03/02 snapshot (16,841 tests / 2,845
  files); regenerating on `59d56dd66` gives 16,844 / 2,846 (+3 tests / +1 test
  file from later commits on this branch, retirable still 21). The census file
  is owned by branch 03 and was not edited by this leaf.
- Row 5: the post-sharding baseline is the critical path of run 53192865321 —
  the run documented in `docs/ci/ci-timing.md` — measured from the jobs API
  payload as 753s in `docs/ci/runner-decision.md` (earliest job `created_at`
  20:09:39Z -> latest needs-set `completed_at` 20:22:12Z, E2E hermetic fast
  tier (4/6)). `docs/ci/ci-timing.md`'s own C5 tool output shows
  `queue_s = -` for all 17 jobs and `critical_path_s=0 jobs=` (UNMEASURED,
  issue #607); the tool run was reproduced 2027-01-01. PR critical paths
  re-derived from the same jobs-API method: 578s (run 53110672291, created
  08:04:48Z, latest needs finish 08:14:26Z, `Go tests (race, high-risk pkgs,
  shard 1/3)`) and 681s (run 53191426808, created 19:57:49Z, latest needs
  finish 20:09:10Z, same job). 25% below 753s is 564.75s; 578s is 23.2% below
  and 681s is 9.6% below, so the target is UNMET. The PR critical path is now a
  `go-test-race` shard, not `e2e-fast` (affected-only e2e shards ran 55-107s on
  run 53191426808 and 139-291s on 53110672291).
- Row 7: the recorded benchmark run is `docs/ci/typed-decode-cost.md`
  (2027-01-01T21:59Z, commit `c95f72917`); its verdict table gives Strict/clean
  1519 vs 1886 ns/op = -19.5% MET (promotion path), Warn/clean 2627 vs 1886 =
  +39.3% UNMET (deployed default), Lenient -53.0% MET, encode -61.8% MET. The
  exit criterion "benchmarked; ≤5% regression or seam stays `Warn`" is MET: the
  benchmark exists and all seams stay `Warn` because the deployed `Warn` mode
  exceeds the budget; no seam is promoted.

## Close-out verdicts

| branch | verdict (CLOSED/KEEP-OPEN/STANDING) | blocking item |
|--------|-------------------------------------|---------------|
| 01-typed-seams (#550) | CLOSED | none for branch scope (all leaves `01/00T`-`01/08` landed GREEN, `record.md`; residual `map[string]any` keep-set reviewed and ratcheted); rollout stays `Warn`, 0 seams promoted — promotion gate unmet (no full `main` run with zero unknown-field warnings recorded) and exit-criteria row `DisallowUnknownFields` sites is UNMEASURED |
| 02-proof-analyzers (#551) | KEEP-OPEN | `go-setter-tests` / `TestAllSetters_NilSafe` retirement deferred: 02/04 `setternil` measured 107 unguarded setters on the 14 CI packages at branch head (agent 45, llm 24, tools/builtin 10, daemon 10, services 6, rpc 5, security 2, lint 2, skills 1, selfimprove 1, comm/telegram 1), analyzer is a measured report only, no test retired; decision: keep the test, retire/supplement only after the 107 findings are dispositioned and a reviewed mapping lands (issue #608) |
| 03-test-restructuring (#552) | CLOSED | none for branch scope; recorded negatives referenced: strictjson proof is structurally 0 rows (issue #608) and 21 retirable rows were kept (1 tautological row retired, `91a2d6cf0`), no forced deletions; PR e2e affected-only is live (03/03 `5fce8e47d`, selftest 7/7) |
| 04-runner-economics (#553) | KEEP-OPEN | exit-criteria row `CI PR critical path` is UNMET (578s / 681s = -23.2% / -9.6% below the 753s post-sharding baseline; needs <=564.75s); post-change cache effect UNMEASURED (no run carries the new `ci.yml`; `deadcode-Linux-v0.52.0` not yet seeded); C5 live-payload `queue_s` / `critical_path_s` UNMEASURED (issue #607); runner decision measured: (a) status quo GO, (b) larger runner NO-GO, (c) self-hosted NO-GO (`docs/ci/runner-decision.md`) |
| 05-program-tracking (#554) | STANDING | living docs: `record.md` (05/01) + this `ledger.md` (05/02) are updated per merged branch at program close-out; no blocking item |

Close-out notes:

- 03 note (leaf T3): branch 03 is CLOSED with a recorded negative; the 03/01
  census measured 22 retirable rows, 03/02 retired 1 (`TestHandleWSProgress_ValidEvent_SerializesCorrectly`,
  tautological, `91a2d6cf0`) and kept 21 (weak proof / load-bearing gates), and
  `proof=strictjson` is structurally 0 rows because the compared path is always
  `*_test.go` (issue #608). No forced deletions; retirement of the kept rows
  waits on a reviewed test-to-pin mapping (issue #608).
- 02 note: the mapany analyzer, ratchet baseline, hook/CI wiring and setternil
  analyzer all landed and their gates are GREEN (`record.md`); only the
  setter-test retirement (branch 02 O3) remains open, so the branch is KEEP-OPEN
  until that measured item is settled.
- 04 note: all four leaves landed (`04/00T`, `04/01`, `04/02`, `04/03`, gates
  GREEN in `record.md`); the branch is KEEP-OPEN only for the pending
  measurements and the UNMET PR critical-path row.
- Branch 05 is STANDING: the implementation record and this ledger are living
  documents updated at each merged branch and at program end
  (05-program-tracking orchestrator B5-1).
