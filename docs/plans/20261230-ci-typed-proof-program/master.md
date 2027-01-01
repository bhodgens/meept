# CI Typed-Proof Program - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 5 branches (`01-typed-seams`, `02-proof-analyzers`,
  `03-test-restructuring`, `04-runner-economics`, `05-program-tracking`)
- **Scope:** Multi-week program that cuts meept's untyped data seams and CI wall
  time by turning invariant checks into executable proof gates (strict typed
  decode, `map[string]any` ratchet analyzer, measured shape-test retirement,
  affected-only e2e on PRs, CI timing economics).
- **GitHub anchor:** Epic #549; branch children #550 (01), #551 (02),
  #552 (03), #553 (04), #554 (05). All verified via `gh issue view` at
  authoring time (2026-12-30).
- **Baseline commit:** main @ `6e4853d32` (2026-12-30).
- **Sibling tree (do not duplicate):** `docs/plans/20261230-ci-immediate-wins/`
  (authored in parallel: e2e-fast sharding, workflow dedupe, known-red baseline
  — gofmt 2 files, UTF-8 audit script). Interacts only as a prerequisite.

## Goal

The motivating claim ("turn stringly data into types, encode invariants in
custom linters, run proofs instead of unit tests") is only partly true for
meept. Go already enforces static types; the residue sits at data seams —
`map[string]any` appears on 3,207 non-test lines across 528 non-test Go files
in `internal/ pkg/ cmd/` (5,012 further lines in `_test.go`), and only 8 of
3,931 `json.Marshal`/`json.Unmarshal` call sites use `DisallowUnknownFields`.
CI's hermetic e2e tier (1,994s critical path, 144 packages) is behavioral
(daemon processes, HTTP, fake LLM) and cannot be replaced by type proofs; the
replaceable slice is the shape-only unit-test stock (round-trip, default-value,
enum-name tests).

This tree delivers, in dependency order: a shared strict-decode helper plus
typed seam conversions behind a staged compat rollout (branch 01); a new
`tools/analyzers/mapany` new-findings-only ratchet analyzer with self-tests plus
a candidate setter nil-guard analyzer (branch 02); a measured shape-test census
with proof-gated retirement and an affected-only PR e2e policy (branch 03); a
repeatable CI timing report, measurement-gated cache/runner decisions and
typed-decode benchmarks (branch 04); and the implementation record with rollout
gates and an exit-criteria ledger (branch 05).

## Architecture

```
01 typed seams       internal/strictjson (C1) -> seam conversions in
   |                 internal/rpc, internal/comm/http, internal/config
   |                 (Warn default, staged rollout); generated wire types
   |                 from docs/reference/http-api/openapi.yaml
   v
02 proof analyzers   tools/analyzers/mapany (C3) consumes C1/C2 seam list;
   |                 ratchet baseline + growth check + hook/CI wiring;
   |                 candidate setternil analyzer replaces a 166s CI test job
   v
03 test restructure  scripts/shape-test-census.py (C4) measures shape-only
   |                 tests; retirement gated on branch 01/02 proofs; ci.yml
   |                 affected-only e2e on PRs, full suite on main
   v
04 runner economics  scripts/ci-timing-report.py (C5) measures per-job
   |                 queue/run + critical path; cache seeding on main; runner
   |                 decision gated on measurement; typed-decode benchmarks
   v
05 program tracking  implementation record + rollout gates + exit-criteria
                     ledger (C6); updated per merged branch
```

Dependency spine: 02 depends on 01's seam list (C2) and `internal/strictjson`
API (C1) for its allow-list; 03 depends on 02's ratchet being live and branch
01's strict decode so retirement is proof-covered and measured; 04's timing
report and cache seeding are independent of 01/02, its benchmarks depend on
01/01; 05 records evidence from 01-04.

## Interface Contracts

Cross-branch contracts live HERE once. Branches and leaves cite the ID and
signature only; never restate a full definition.

### C1: strictjson decode API (Owner: 01/01-decode-helper)

```go
// internal/strictjson/strictjson.go
package strictjson

type Mode int

const (
    Lenient Mode = iota // unknown JSON keys ignored (today's behavior)
    Warn                // unknown keys ignored, names returned, one log line per seam
    Strict              // unknown key => *UnknownFieldsError; decode not applied
)

// Policy resolves the mode for a seam id (C2). Env override:
//   MEEPT_STRICT_DECODE = "off" | "warn" | "strict" (empty => seam default, Warn)
func Policy(seam string) Mode

// Decode decodes data into v under mode.
//   Lenient: json.Unmarshal semantics; unknown == nil.
//   Warn:    decode succeeds; unknown lists sorted unknown JSON object keys.
//   Strict:  returns *UnknownFieldsError (v untouched on error).
func Decode(data []byte, v any, mode Mode) (unknown []string, err error)

type UnknownFieldsError struct{ Fields []string }

func (e *UnknownFieldsError) Error() string // "unknown fields: a, b"
```

### C2: Seam ids (Owner: 01/01-decode-helper; consumed by 02/01 scope list)

```
rpc.epistemic   internal/rpc        owner 01/02
rpc.reasoning   internal/rpc        owner 01/02
rpc.kanban      internal/rpc        owner 01/03
rpc.skills      internal/rpc        owner 01/03
rpc.dev         internal/rpc        owner 01/04
rpc.attention   internal/rpc        owner 01/04
rpc.queue       internal/rpc        owner 01/04
http.api        internal/comm/http  owner 01/05
http.server     internal/comm/http  owner 01/06
config.load     internal/config     owner 01/07
```

Seam default mode is `Warn` for every id; promotion to `Strict` is a rollout
gate recorded in `05/02-rollout-gates-exit-criteria`. `MEEPT_STRICT_DECODE`
overrides all seams for tests and CI. Converted seam files must report zero new
`mapany` findings; everything else stays baselined.

### C3: mapany analyzer + baseline format (Owner: 02/01, 02/02)

```
go run ./tools/analyzers/mapany/ [-baseline PATH] ./...
# Analyzer name: "mapany". Flags: -baseline (default tools/analyzers/mapany/baseline.txt),
# -seampkgs (comma list; default = C2 packages, i.e. internal/rpc, internal/comm/http,
# internal/config).
# Finding: "new map[string]any in seam package <import-path>: <func> baseline <n>, now <m>"
# Baseline line format (lines starting with '#' are comments):
#   <import-path> <funcname> <count>
# Exit 1 when any finding is emitted; exit 0 on clean or baselined stock.
scripts/mapany-baseline-growth-check.sh [--base-ref <ref>]   # shrink-or-equal only
```

### C4: Shape-test census JSON (Owner: 03/01)

```json
{
  "schema_version": 1,
  "scope": ["internal", "pkg", "cmd"],
  "totals": {"test_files": 0, "tests": 0},
  "classes": {"roundtrip": 0, "defaults": 0, "enum-names": 0, "behavioral": 0, "other": 0},
  "rows": [
    {"id": "shape-0001", "file": "internal/config/sync_chat_config_test.go",
     "line": 26, "test": "TestLoadJSON5_SyncChatEnabledRoundTrip",
     "class": "roundtrip", "proof": "strictjson", "retirable": true}
  ]
}
```

`class` ∈ {roundtrip, defaults, enum-names, behavioral, other};
`proof` ∈ {strictjson, mapany-ratchet, exhaustive-linter, none};
`retirable` is true only when class ∈ {roundtrip, defaults, enum-names} AND
proof != "none". Output path: `docs/ci/shape-test-census.json`.

### C5: CI timing report JSON + CLI (Owner: 04/01)

```
python3 scripts/ci-timing-report.py --run <id> [--repo bhodgens/meept] [--json OUT]
python3 scripts/ci-timing-report.py --input <run.json> [--json OUT]

{"schema_version": 1, "run_id": 0, "workflow": "CI",
 "jobs": [{"name": "e2e-fast", "status": "completed", "conclusion": "success",
           "queue_s": 0, "run_s": 0, "critical_path": true}],
 "critical_path_s": 0, "critical_path_jobs": ["e2e-fast"]}
```

`queue_s` = started_at − created_at; `run_s` = completed_at − started_at;
critical path = the `ci-success` `needs` set (ci.yml:407-415), its finish time
minus run created_at, with `critical_path_jobs` = jobs ending within 5% of the
latest finish.

### C6: Exit-criteria ledger format (Owner: 05/02)

Markdown table with exact columns:
`metric | baseline | target | current | command | verdict`, where verdict ∈
{MET, UNMET, UNMEASURED} and `current` is only ever filled from a real run of
`command`.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-typed-seams/orchestrator.md | branch | none (prereq: immediate-wins tree for green baseline) | - | W1 |
| 02 | 02-proof-analyzers/orchestrator.md | branch | 01/01 (C1), 01/01 seam list (C2) | - | W2 (leaf 02/01 can start in W1) |
| 03 | 03-test-restructuring/orchestrator.md | branch | 02 (ratchet live), 01 (strict decode) | - | W3 |
| 04 | 04-runner-economics/orchestrator.md | branch | 01/01 for its benchmarks only | - | W2 |
| 05 | 05-program-tracking/orchestrator.md | branch | 01-04 evidence | - | W4 |

Branch internals are listed in each branch orchestrator's Child Index. Branch
01 is serialized inside the rpc file chain (01 -> 02 -> 03 -> 04) because
02-04 share the `internal/rpc` package; 05/06/07/08 are file-disjoint from it.
Branch 02's two test leaves (00T, 01T) dispatch parallel. Branches 01, 02 and
04 can overlap once 01/01 lands; branch 03 is gated on 02's ratchet.

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. Work in the primary checkout
on branch `plan/ci-typed-proof-program` (single-campaign exemption); if a
sibling worktree appears, create `.hermes/worktrees/ci-typed-proof-program`
first. Every dispatch brief includes: "Do NOT commit. Do NOT run git add. Write
code, run tests, report results only." and the no-read_file / write-once rules.

### Phase 0: Test Gate (code branches 01-04, before ANY implementation dispatch)

Dispatch each code branch's 00T-/01T- test leaves first: tests only, RED for
missing-implementation reasons, authored with `//go:build gate_pending` so HEAD
still compiles under the pre-commit build gate (each impl leaf deletes ONLY its
own tag line as a sanctioned diff, pinned in its brief). Validate in-session
(never delegate review) against each branch's Test Gate matrix; delta protocol:
the lesser artifact updates to the greater. Commit gate tests; set branch
TESTS_VALIDATED. Then implementation leaves may dispatch. Branch 05 is
docs-only: Test Gate reads `N/A - docs-only branch` with cross-reference
verification.

### Phase 1: Wave 1 — branch 01 gate + branch 04 timing-report leaves

Dispatch 01/00T-gate-tests, 04/00T-timing-report-tests and 04/01-ci-timing-report
(file-disjoint: Go test stub files vs Python tooling). Do NOT dispatch branch
01 implementation until 01/00T is VALIDATED.

### Phase 2: Waves 2+ — branch 01 serial rpc chain, 02 analyzer, 04 remainder

After 01/01-decode-helper is committed: dispatch 01/02 -> 01/03 -> 01/04
serially (same package `internal/rpc`), in parallel with 01/05, 01/06, 01/07,
01/08 (file-disjoint). Dispatch 02 gate leaves then 02/01-mapany-analyzer and
02/02..02/04; 02's seam list comes from C2. After 01/07 lands, 04/03 bench.

### Phase 3: Wave 3 — branch 03 (needs 02 ratchet live + 01 strict decode)

Dispatch 03/00T then 03/01 census, then 03/02 retirement (gated on measured
census rows) and 03/03 affected-only e2e policy.

### Phase 4: Branch 05 tracking

Dispatch 05/01 and 05/02 after each branch reports; update ledger from real
measurements only.

### Phase 5: Review and Commit Each Child

Review in-session (main model). Check leaf spec, contracts C1-C6, Review
Checklist; run leaf verify commands. Gate-test diff must be empty. Pass: commit
+ REVIEWED. Gaps: re-dispatch with findings, max 3 cycles, then escalate.

### Phase 6: Integration Review

After ALL children REVIEWED: run the Integration Test Plan, grep for line-number
corruption (`^\s+[0-9]+\|`) and debug artifacts, update master tracking and
branch 05 ledger, then report completion with the epic/epic-children close-out.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts C1-C6 satisfied exactly (signatures, paths, schema keys)
- [ ] All specified files created/modified at exact paths; no out-of-scope edits
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing; behavioral e2e tests untouched by retirement work
- [ ] Code follows project conventions (AGENTS.md hard rules: no os.Getwd,
      pkg/id.Generate, no I/O under mutex, early opts)
- [ ] No scope creep into `docs/plans/20261230-ci-immediate-wins/` leaves
- [ ] No debug artifacts (print debugging, TODOs, placeholders)
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] Ratchet baselines are shrink-or-equal; any baseline change justified

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Go (go.mod toolchain, no manual pin) for branches 01,
  02 and the Go leaves of 03/04; Python 3 stdlib (`unittest`) for the census and
  timing tooling; bash 3.2-compatible for shell gates.
- **Naming:** seam ids and JSON keys use the C2/C4/C5 spellings verbatim;
  exported Go identifiers per API clarity; new JSON tags snake_case.
- **Imports:** grouped, no unused; `internal/strictjson` imports stdlib only.
- **Error handling:** wrap with `%w`; typed sentinels (`UnknownFieldsError`);
  never panic on malformed input; `Strict` decode errors do not partially apply.
- **Testing:** table-driven Go tests; analyzer tests use
  `golang.org/x/tools/go/analysis/analysistest`; Python tests are `unittest`
  run as `python3 scripts/test_<name>.py -v`; full Go sweeps always `-p 2`.
- **Formatting tool:** gofmt (`make fmt-check`), `dart format` untouched here,
  `bash -n` for shell scripts; `make lint` clean before reporting.

## Requirement Traceability

| Req | Source (brief / user words) | Plan element | Verified by |
|-----|-----------------------------|--------------|-------------|
| R1 | typed seams: "pick the highest-value seams first (internal/rpc, internal/comm, config loading) with schema/contract definition first" | 01/01 C1, 01/02-01/07 | strictjson + seam pin tests; `go test ./internal/rpc/ ./internal/comm/http/ ./internal/config/ -p 2` |
| R2 | "typed structs + strict decode ... staged compat/lenient rollout because peers may send extra keys" | C1 modes, C2 default Warn, 05/02 rollout ledger | `TestStrictjson_*` mode matrix; `MEEPT_STRICT_DECODE` tests |
| R3 | "generated types where a schema already exists (OpenAPI/SDK generation ...)" | 01/08-generated-wire-types | generator test + `go build ./internal/wiretypes/` |
| R4 | proof analyzer "bans NEW map[string]any in named seam packages with a ratchet baseline" + baseline-growth refusal + self-tests | 02 branch, C3 | analyzer fixtures; `scripts/mapany-baseline-selftest.sh` |
| R5 | "candidate conversions of existing test-only invariants into analyzers (e.g. go-setter-tests nil-safety)" | 02/01T, 02/04 | setternil fixture tests + measured report |
| R6 | "inventory shape-only unit tests ... retire only those the proof gates cover ... gated on measured counts" | 03 branch, C4 | census JSON + `python3 scripts/test_shape_test_census.py -v` |
| R7 | "affected-only e2e on PRs plus full suite on main" | 03/03 | ci.yml diff + `scripts/e2e-affected.sh --list` run |
| R8 | "repeatable CI timing report ... paydown decisions gated on measurements, cache seeding on main; benchmark the runtime cost/gain of typed decode" | 04 branch, C5 | `scripts/ci-timing-report.py` fixture test + `docs/ci/*.md` |
| R9 | "implementation record, rollout gates, measurable exit criteria" | 05 branch, C6; master Exit Criteria | ledger rows MET/UNMET/UNMEASURED |
| R10 | "must NOT duplicate short-term leaves; reference them as prerequisites by path" | master Meta, 03/03, 04/02 Notes | review: no leaf edits immediate-wins files |

Rule (canon C1-Trace): every user requirement maps above; silent omission is a
defect.

## Exit Criteria (program level)

| Metric | Baseline (2026-12-30) | Target |
|--------|-----------------------|--------|
| `map[string]any` lines in seam packages | rpc 210, comm 167, config 16 (raw grep lines; commands in 01 branch) | zero in converted seam files; residual recorded and ratcheted |
| New `map[string]any` in named seam packages | ungated | zero new findings; baseline never grows |
| `DisallowUnknownFields` sites | 8 | strictjson `Strict` path on every converted seam, promoted by ledger |
| Shape-only tests retired | 0 | only census rows `retirable=true`; zero behavioral tests |
| CI PR critical path | e2e-fast 1994s (pre-sharding) | ≥25% below the post-sharding measured baseline in `docs/ci/ci-timing.md` |
| CI `main` | full e2e in ci.yml | full suite on main; PR affected-only |
| Typed decode hot path cost | unmeasured | benchmarked; ≤5% regression or seam stays `Warn` |
| Generated wire types | none from openapi schemas | `internal/wiretypes` regenerates deterministically |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-typed-seams | REVIEWED | 1 | issue #550; all 9 leaves REVIEWED (00T,01-08); commits 4880e0f01..589ef0004; merge pending |
| 02-proof-analyzers | REVIEWED | 1 | issue #551; all 6 leaves REVIEWED; analyzer+baseline+hook+CI+setternil landed; setter-test retirement deferred (05/02 KEEP-OPEN) |
| 03-test-restructuring | REVIEWED | 1 | issue #552; all 4 leaves REVIEWED; census 16844 tests/2846 files, 1 retired, 21 kept; PR affected-only e2e live; recorded negative #608 |
| 04-runner-economics | REVIEWED | 1 | issue #553; all 4 leaves REVIEWED; timing tool+report, cache/runner decision, typed-decode cost (-19.5% Strict MET, +39.3% Warn UNMET); CI PR critical path UNMET; #607 open |
| 05-program-tracking | REVIEWED | 1 | issue #554; record.md + ledger.md + close-out verdicts committed d241d3029 |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until the branch's test-gate
leaves reach TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01/00T-gate-tests | 20m | 70 | low | none |
| 01/01-decode-helper | 30m | 100 | full | none |
| 01/02-rpc-epistemic-reasoning | 30m | 110 | full | none |
| 01/03-rpc-kanban-skills | 30m | 110 | full | none |
| 01/04-rpc-surfaces | 30m | 120 | full | none |
| 01/05-comm-http-api-handlers | 45m | 180 | full | none |
| 01/06-comm-http-server-config-service | 35m | 130 | full | none |
| 01/07-config-warn-rollout | 25m | 90 | full | none |
| 01/08-generated-wire-types | 35m | 110 | full | none |
| 02/00T-mapany-analyzer-gate | 20m | 60 | full | none |
| 02/01-mapany-analyzer | 40m | 130 | full | none |
| 02/02-baseline-ratchet | 25m | 80 | low | none |
| 02/03-hook-and-ci-wiring | 15m | 50 | low | none |
| 02/01T-setternil-gate | 20m | 60 | full | none |
| 02/04-setternil-analyzer | 40m | 140 | full | none |
| 03/00T-census-tool-tests | 20m | 60 | full | none |
| 03/01-shape-test-census | 35m | 110 | full | `grep -rn` census sweep (~2m) declared bounded |
| 03/02-retire-covered-shape-tests | 25m | 80 | full | none |
| 03/03-affected-e2e-ci-policy | 25m | 80 | full | none |
| 04/00T-timing-report-tests | 20m | 60 | low | none |
| 04/01-ci-timing-report | 30m | 90 | full | none |
| 04/02-cache-and-runner-decision | 25m | 80 | full | none |
| 04/03-typed-decode-benchmarks | 30m | 90 | full | `go test -bench -count=5` (~3m) declared bounded |
| 05/01-implementation-record | 15m | 40 | low | none |
| 05/02-rollout-gates-exit-criteria | 20m | 50 | low | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; thinking `low` briefs open with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."
Children run under the no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `go build ./...` and `make lint` clean.
2. `go test ./internal/strictjson/ ./internal/rpc/ ./internal/comm/http/ ./internal/config/ ./internal/wiretypes/ -p 2` green.
3. `go test ./internal/rpc/ -run TestStrictjsonPins -p 2` proves typed responses
   are byte-compatible with pre-change payloads.
4. `go run ./tools/analyzers/mapany/ ./...` exits 0 on a clean tree and 1 on a
   seeded new `map[string]any` in `internal/rpc` (fixture check).
5. `bash scripts/mapany-baseline-selftest.sh` and `bash scripts/mapany-baseline-growth-check.sh --base-ref HEAD~1` exit 0.
6. `python3 scripts/test_shape_test_census.py -v` and `python3 scripts/shape-test-census.py --out docs/ci/shape-test-census.json` green.
7. `python3 scripts/test_ci_timing_report.py -v` and
   `python3 scripts/ci-timing-report.py --input <fixture>` produce C5 JSON.
8. `go test -run '^$' -bench . -benchmem -count=1 ./internal/strictjson/ ./internal/rpc/` runs and writes numbers into `docs/ci/typed-decode-cost.md`.
9. `git diff docs/plans/20261230-ci-immediate-wins` is empty (non-duplication).

## Test Gate

Code branches 01-04 each carry a 00T- (and 02 a 01T-) test leaf; matrix per
branch orchestrator. Branch 05 is docs-only: `N/A - docs-only branch` with
cross-reference verification (every cited path and issue number resolves).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | strictjson Lenient/Warn/Strict decode + env policy | 01/01 | internal/strictjson tests (01/00T) | n/a (library) | VALIDATED |
| F2 | RPC seam conversions (rpc.*) | 01/02-04 | per-file payload round-trip pins | `go test ./internal/rpc/` | VALIDATED |
| F3 | HTTP request seams | 01/05-06 | handler body tests | `go test ./internal/comm/http/` | VALIDATED |
| F4 | Config warn-mode unknown keys | 01/07 | config load pins (issue #195) | n/a (unit) | VALIDATED |
| F5 | Generated wire types | 01/08 | generator determinism test | n/a | VALIDATED |
| F6 | mapany analyzer + ratchet | 02/01-03 | analyzer fixtures + selftest | n/a (gate tool) | VALIDATED |
| F7 | setternil analyzer | 02/04 | analyzer fixtures | n/a | VALIDATED |
| F8 | shape-test census + retirement guard | 03/01-02 | python unittest | n/a | VALIDATED |
| F9 | affected-only PR e2e | 03/03 | policy script test | `scripts/e2e-affected.sh --list` | VALIDATED |
| F10 | CI timing report | 04/01 | python unittest (fixture) | live run smoke | VALIDATED |
| F11 | cache seeding + runner decision | 04/02 | workflow diff review | measured run | VALIDATED |
| F12 | typed-decode benchmarks | 04/03 | bench compile | bench numbers | VALIDATED |
| F13 | tracking ledger | 05/01-02 | cross-ref check | n/a | VALIDATED |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: 2027-01-01 - F1-F13 VALIDATED on branch plan/ci-typed-proof-program (gate leaves TESTS_VALIDATED, impl leaves REVIEWED); deltas recorded in each branch orchestrator tracking table; #606 (ci.yml needs anchor drift), #607 (live timing payload gap), #608 (census strictjson attribution) remain open as follow-ups.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Open Questions

- Q1 (C2 default mode): all seams default `Warn` here; whether `rpc.*` (in-repo
  callers only) promotes to `Strict` earlier is ruled at branch 01 review and
  recorded in 05/02. GitHub child #550 O1 carries this decision.
- Q2 (branch 03 retirement): if the census measures zero `covered-by-proof`
  rows, branch 03 closes with a recorded negative and retires nothing (no
  forced deletions).
- Q3 (branch 04 runner paydown): self-hosted vs larger GitHub runner is decided
  only from `docs/ci/runner-decision.md`'s measured table.
- Q4 (immediate-wins coordination): if `docs/plans/20261230-ci-immediate-wins/`
  lands first and already changes `ci.yml` job layout, branch 04 and 03/03
  rebase their one-step edits on top; no leaf rewrites sharding.

## Notes

- Baseline numbers in this tree are for main @ `6e4853d32`; state the commit in
  any ledger row. Re-measure before claiming MET.
- Sibling short-term tree `docs/plans/20261230-ci-immediate-wins/` (authored in
  parallel, flat 11-leaf tree) plans: red-gate fixes (gofmt 2 files, UTF-8 audit),
  deterministic sharding of e2e-fast (6 jobs), go-test (4), go-test-race (3) via
  `scripts/ci-shard.py`, and code-quality.yml dedupe. It is a PREREQUISITE for
  our "post-sharding measured baseline" targets; our `ci.yml` edits (02/03,
  03/03, 04/02) are single-step/single-entry diffs and must be rebased on it.
- No file outside `docs/plans/20261230-ci-typed-proof-program/` is edited at
  authoring time; implementing leaves touch only their listed files.
- GitHub issues: #549 (epic), #550-#554 (children, wired as sub-issues via
  GraphQL at authoring time).
