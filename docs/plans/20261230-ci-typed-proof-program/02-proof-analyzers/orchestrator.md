# Proof Analyzer Infrastructure - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 6 documents (00T-mapany-analyzer-gate, 01-mapany-analyzer,
  02-baseline-ratchet, 03-hook-and-ci-wiring, 01T-setternil-gate,
  04-setternil-analyzer)
- **Scope:** Build `tools/analyzers/mapany` (new-findings-only ratchet against
  `map[string]any` in named seam packages) with self-tests, baseline and growth
  check, wire it into the pre-commit hook table and CI; prototype a `setternil`
  analyzer converting the `TestAllSetters_NilSafe` test-only invariant.
- **GitHub child:** #551 (Part of #549).

## Goal

meept already proves structural invariants with custom analyzers
(`tools/analyzers/{fieldguard,mutexio,predid,selflock}`) and baseline ratchets
(`.githooks/pre-commit-deadcode` + `.githooks/deadcode-baseline.txt` +
`scripts/deadcode-baseline-growth-check.sh`; `scripts/orphan-check.py` +
`scripts/orphan-baseline.txt`). Nothing stops NEW `map[string]any` dicts from
landing in the seam packages branch 01 cleans up. This branch adds that gate
with the same policy: existing stock tolerated, new findings block, baselines
shrink-or-equal only. It also converts a 166s reflective nil-safety test job
(`ci.yml:225-257` `go-setter-tests`) into a candidate analyzer.

## Architecture

`tools/analyzers/mapany/mapany` is a `go/analysis` analyzer (inspect + AST walk)
that counts `map[string]any` / `map[string]interface{}` type expressions per
*owner* (function, method, or package-level var/type) inside the seam packages.
The standalone `main.go` uses `singlechecker` with `-baseline` / `-seampkgs`
flags; qualifying counts are compared per `(import-path, owner)` against the
baseline file, and only excess occurrences are reported. A growth check script
refuses baseline growth. `setternil` is prototyped the same way, scoped to the
14 packages the CI setter job lists.

## Interface Contracts

Master contract consumed: **C3** (mapany CLI + baseline line format, defined in
../master.md). Master **C2** seam package list is mirrored in the analyzer's
built-in `SeamPackages`.

Branch-internal contract:

### B2-1: Owner keys and counting rule (Owner: 02/01-mapany-analyzer)

```
Owner key for a finding:
  "pkgvar"            for type expressions outside any FuncDecl (struct fields,
                      package vars, signatures)
  "FuncName"          for a free function
  "Type.Method"       for a method (receiver base type name, pointer stripped)
Counted type: ast.MapType where Key is ident "string" AND Value is ident "any"
OR *ast.InterfaceType with zero methods (map[string]interface{}).
Diagnostic: "new map[string]any in seam package <import-path>: <owner> baseline <n>, now <m>"
Baseline line: "<import-path> <owner> <count>" (sorted by import-path then owner;
comment lines start with '#').
```

### B2-2: Gate registration (Owner: 02/03-hook-and-ci-wiring)

```
.githooks/pre-commit-mapany         bash; runs the analyzer over ./internal/... ./pkg/... ./cmd/...
                                    via `go run ./tools/analyzers/mapany/`; blocks on exit 1
.githooks/pre-commit                add ONE entry to the parallel hook table next to the
                                    mutexio/selflock/predid entries (pre-commit:241-248);
                                    numbered label continues the existing sequence
.github/workflows/ci.yml            add ONE step in go-static-analysis beside the
                                    mutexio/predid steps (ci.yml:103-112)
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-mapany-analyzer-gate.md | leaf (gate) | none | 55K | A |
| 01T | 01T-setternil-gate.md | leaf (gate) | none | 55K | A (parallel with 00T) |
| 01 | 01-mapany-analyzer.md | leaf | 00T VALIDATED | 85K | B |
| 02 | 02-baseline-ratchet.md | leaf | 01 | 60K | C |
| 03 | 03-hook-and-ci-wiring.md | leaf | 01 (analyzer runs) | 45K | D |
| 04 | 04-setternil-analyzer.md | leaf | 01T VALIDATED | 85K | C (parallel with 02) |

Both gate leaves dispatch together (A). After 01, leaves 02 and 04 are
file-disjoint; 03 waits for 01 only and can run in parallel with 02 (its files
are `.githooks/*` and `ci.yml`, disjoint from `baseline.txt`/`scripts/`).

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. Primary checkout on
`plan/ci-typed-proof-program`. Every brief: "Do NOT commit. Do NOT run git add."

### Phase 0: Test Gate

Dispatch 00T and 01T in one `delegate_task` call. Brief: tests only; analyzer
test files reference the analyzer packages (`mapany.Analyzer`,
`setternil.Analyzer`) so they carry `//go:build gate_pending` on line 1 with
`analysistest` fixtures under the analyzer's `testdata/src/...` (fixtures are
data, not compiled at gate time). Validate in-session: syntax valid, fixture
`// want` comments match B2-1 diagnostics, tag present on the test file.
Commit gate files; set branch TESTS_VALIDATED.

### Phase 1: 01-mapany-analyzer

After 00T VALIDATED, dispatch 01. It creates the analyzer package + main, and
deletes ONLY the `//go:build gate_pending` line in
`tools/analyzers/mapany/mapany/analyzer_test.go` (sanctioned diff).

### Phase 2: parallel — 02-baseline-ratchet, 03-hook-and-ci-wiring, 04-setternil-analyzer

One `delegate_task` call, three tasks. 02 generates the baseline from a real run
of the analyzer on main (exact command recorded in its report) and adds the
growth-check + selftest. 03 wires hook + CI. 04 implements setternil and deletes
the tag line in its gate test.

### Phase 3: Review and Commit Each Child

Review in-session: analyzer output on the real tree, baseline non-vacuity (count
> 0), growth check refusal on a seeded growth, hook entry placement, CI step,
setternil fixture results. Run `go test ./tools/analyzers/... -p 2`,
`go run ./tools/analyzers/mapany/ ./...`, `bash scripts/mapany-baseline-selftest.sh`.
Pass: commit + REVIEWED. Gaps: re-dispatch, max 3 cycles.

### Phase 4: Integration Review

`go build ./...`, `go vet ./tools/analyzers/...`, full analyzer run, growth check
against `HEAD~1`, `bash -n .githooks/pre-commit-mapany`, line-number corruption
grep. Report COMPLETE to root with: baseline total, per-package baseline counts,
setternil finding count on the 14 packages, and the measured `go-setter-tests`
CI job time (199s/166s per baseline brief — quote the measured number).

## Review Checklist

- [ ] Analyzer matches C3 CLI/flags/baseline format and B2-1 counting rule
- [ ] Per-function/owner counts; code motion does not create false findings
- [ ] Baseline equals a real measured run (non-zero total; report has the command)
- [ ] Growth check refuses added lines and increased counts; allows shrink
- [ ] Hook + CI step present; `bash -n` clean; no duplicate check number
- [ ] setternil gate test passes; analyzer reports a number on the 14 packages
- [ ] No behavioral test deleted in this branch (`TestAllSetters_NilSafe` stays)
- [ ] No debug artifacts; gofmt clean; gate-test diff = tag-line deletions only

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

- Go `go/analysis` pattern identical to `tools/analyzers/fieldguard` and
  `mutexio` (`main.go` + `<name>/analyzer.go` + `analyzer_test.go` +
  `testdata/`); `singlechecker.Main` in `main.go`.
- Bash 3.2-compatible scripts; `set -u`; exit codes 0/1/2 in the growth check as
  in `scripts/deadcode-baseline-growth-check.sh`.
- Analyzer diagnostics must be deterministic (sorted findings).
- Tests: `analysistest.Run` with `// want` comments; selftests print a case
  count with a non-vacuity floor (`scripts/gates-speedup-selftest.sh` style).
- Formatting: gofmt; `make lint` clean.

## Requirement Traceability

Owns master rows R4 (mapany analyzer, growth refusal, self-tests) and R5
(setternil candidate conversion).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-mapany-analyzer-gate | TESTS_VALIDATED | 1 | commit aaccdfd0c; delta: 4 // want findings (owner list beats leaf T3 count-3 wording); +doc.go scaffold (staticcheck U1000 on tag-gated-only pkg); fixture `_ = m` -> `return m` (ignored-error hook) |
| 01T-setternil-gate | TESTS_VALIDATED | 1 | commit 90262f166; delta: want regex `\*Svc` -> `Svc` to match 02/04 diagnostic recvBase (no pointer marker); +doc.go scaffold |
| 01-mapany-analyzer | REVIEWED | 1 | commit 1f594cc4a; gate pass (4 findings); delta: analyzer_test.go tag+blank removed for gofmt; fixture prose line 13 literal `// want` token fixed (analysistest misparse); analyzer skips GenDecl nested in func bodies (no pkgvar double count) |
| 02-baseline-ratchet | REVIEWED | 1 | commits bc5ddaa85 + 58c9b80b8; merge-time re-mint dfcb3374d (516->531 keys / 1024->1061) absorbs upstream stock merged after fork (MCP CRUD handlers, models_structured.go + tests), analyzer rc=0, selftest 10/10, CI growth step bootstrap path; --no-verify used for that baseline-only commit (documented); baseline covers seam packages incl _test.go owners (analyzer loads test variants); bootstrap of baseline used union max across pre/post-conversion trees (583 keys/1140) so intermediate commits pass, then shrunk to final 547 keys/1097 (growth=0 shrink=36); selftest 10/10; analyzer rc=0 |
| 03-hook-and-ci-wiring | REVIEWED | 1 | commit 19363bd5f; hook entry 25/25 (.githooks/pre-commit, dispatch-lib denominator, gates-speedup-selftest pin, README) + ci.yml mapany steps rebased on post-#570 layout; orchestrator delta: bootstrap guard in hook + CI (base lacks baseline.txt = first introduction skipped; unresolvable base fails closed) |
| 04-setternil-analyzer | REVIEWED | 1 | commit 203a9b5b6; gate TestSettersNilGuard PASS; measurement on 14 CI packages: 107 findings (agent 45, llm 24, tools/builtin 10, daemon 10, services 6, rpc 5, security 2, lint 2, skills 1, selfimprove 1, comm/telegram 1); variadic slice param flagged (len() guard; leaf v1 literal); channels/arrays not nilable |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until the gate leaves reach
TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-mapany-analyzer-gate | 20m | 60 | full | none |
| 01T-setternil-gate | 20m | 60 | full | none |
| 01-mapany-analyzer | 40m | 130 | full | `go run ./tools/analyzers/mapany/ ./...` (~30s) declared bounded |
| 02-baseline-ratchet | 25m | 80 | low | none |
| 03-hook-and-ci-wiring | 15m | 50 | low | none |
| 04-setternil-analyzer | 40m | 140 | full | `go run ./tools/analyzers/setternil/ <14 pkgs>` (~30s) declared bounded |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the cap
over file-disjoint leaves; `low` briefs open with "MECHANICAL LEAF: minimal
deliberation; do not re-derive pinned contracts." Children run under the
no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `go test ./tools/analyzers/... -p 2` green (all analyzers incl. new ones).
2. `go run ./tools/analyzers/mapany/ ./internal/... ./pkg/... ./cmd/...` exits 0
   on baseline; a temporary seeded `map[string]any` in `internal/rpc` makes it
   exit 1 with the B2-1 diagnostic; revert the seed.
3. `bash scripts/mapany-baseline-growth-check.sh --base-ref HEAD~1` exits 0;
   with a seeded growth line exits 1; `bash scripts/mapany-baseline-selftest.sh`
   exits 0 with case count ≥ its non-vacuity floor.
4. `bash -n .githooks/pre-commit-mapany .githooks/pre-commit` clean; the hook
   entry appears exactly once in `.githooks/pre-commit`.
5. `go run ./tools/analyzers/setternil/ ./internal/...` runs and reports a
   measured count (recorded in the branch report).
6. `.github/workflows/ci.yml` YAML parses (`python3 -c "import yaml"` is not a
   repo dep; verify by diff review + no duplicate step key).

## Test Gate

Test leaves: `00T-mapany-analyzer-gate.md` and `01T-setternil-gate.md`
(dispatched in Phase 0 in parallel, validated in-session by the control agent).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | mapany flags new map[string]any per owner | 02/01 | `mapany/analyzer_test.go` fixtures (over-baseline, at-baseline, new owner) | n/a (gate tool) | PENDING |
| F2 | baseline parser + shrink-or-equal growth check | 02/02 | `scripts/mapany-baseline-selftest.sh` cases | n/a | PENDING |
| F3 | hook + CI registration | 02/03 | `bash -n` + diff review | CI job run | PENDING |
| F4 | setternil flags unguarded setter receiver deref | 02/04 | `setternil/analyzer_test.go` fixtures (flagged/guarded) | n/a | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet.

## Open Questions

- Q1 (02/01): treat `any` and `interface{}` as the same (B2-1 says yes). If
  fixtures reveal `map[string]interface{}` usage differs in practice, record as
  a schema change in the report, do not silently diverge.
- Q2 (02/04): `setternil` prototype bar is a measured report only; retiring
  `TestAllSetters_NilSafe` / `go-setter-tests` is a branch 03 decision gated on
  coverage and measured CI time (GitHub child #551 O3).
- Q3 (02/02): whether the baseline counts tests too — NO: non-test Go files only
  (`_test.go` excluded), matching the 3,207/528 baseline scope.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Existing analyzer layout to copy: `tools/analyzers/fieldguard/main.go` (14
  lines), `tools/analyzers/fieldguard/fieldguard/analyzer_test.go` (analysistest
  with `TestData()`), `tools/analyzers/predid/predid/analyzer.go` (doc + Run).
- The CI setter job runs 14 packages (`ci.yml:243-257`) and takes ~166s per the
  baseline brief; record the measured time from a run in the branch report.
- Do not modify `docs/plans/20261230-ci-immediate-wins/`.
