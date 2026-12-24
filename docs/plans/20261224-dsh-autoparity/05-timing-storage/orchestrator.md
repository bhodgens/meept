# 05-timing-storage — Branch Orchestrator

> Branch 4 of the `dsh-autoparity` tree. Three deliverables: (a) the `after`
> relative one-shot timing kind, (b) the optimistic-concurrency `UpdatedAt`
> primitive that branch 02's `Scheduler.UpdateJob` (contract C3) consumes,
> and (c) moving scheduler job storage from `jobs.json` onto the repo's
> `internal/migrate` sqlite backbone (user decision D6: "move to backbone").

## Meta

- **Parent:** ../master.md
- **Tree:** dsh-autoparity, branch `05-timing-storage`
- **User decisions binding here:** D6 (job storage moves to the sqlite
  migration backbone), D1 (core parity with dsh — pin dsh semantics
  verbatim where the brief quotes them).

## Goal

Bring meept's scheduler timing vocabulary and job storage to dsh parity:

1. **`after` kind** — `TimingAfter TimingKind = 'TimingAfter'`, JSON wire
   `"after"`: a relative one-shot. `ParseTiming("after 30m")` commits a
   one-shot target `At = now(UTC) + 30m` at acceptance time; the committed
   `At` stays authoritative across restarts (dsh: "committed one-shot UTC
   target"). All one-shot lifecycle (horizon validation, boot sweep,
   claim-before-deliver, fired-at stamping) reuses the existing TimingAt
   machinery unchanged.
2. **`UpdatedAt` primitive** — per-job edit revision on `JobConfig`, set
   inside `Store.Update`/`Store.SetEnabled`; the conflict *comparison*
   (`expectedUpdatedAt`) is NOT implemented here — it lives in branch 02's
   `Scheduler.UpdateJob` (C3). Repo currently has ZERO `expectedUpdatedAt`
   occurrences (grep-verified 2026-12-24; only plan docs mention it).
3. **sqlite backbone** — rewrite `internal/scheduler` `Store` internals from
   `jobs.json` to `scheduler_jobs.db` behind **byte-identical public method
   signatures**, using `migrate.NewRegistry("scheduler", ...)` +
   `PRAGMA user_version` per `docs/workflows/migrations.md`, one-time
   backlog migration from a legacy `jobs.json` with quarantine discipline.

## Architecture

```
internal/scheduler/
  timing.go            # leaf 01: TimingAfter parse + kind folds
  scheduler.go         # leaf 01: two TimingAt-equality fold sites (:465, :944)
  jobs.go              # leaf 02: JobConfig.UpdatedAt line (dep: branch 01 wave)
  persistence.go       # leaf 02: UpdatedAt set sites;  leaf 03: internals rewrite
  run_result.go        # untouched; its upsert/order semantics constrain 03's schema
  claims.go            # untouched; the sqlite-open pattern 03 mirrors (:61-76)
  internal/migrate     # 03's backbone (Registry.Apply, user_version)
```

Frozen shape (verified anchors, all leaves): `TimingSpec` at
`internal/scheduler/timing.go:89-96` has fields
`Kind/Time/TimeZone/Weekdays/At/Every/RRule` — no `AfterSeconds` today; the
five kinds at `:26-30` — no `TimingAfter` today; `ParseTiming` at `:142`
dispatches on the first token (`:157-165`), unknown prefix ⇒
`ErrTimingUnsupported` "fails validation loudly" (`:165`).

## Notes

- Anchor pass done 2026-12-24 against main HEAD. Brief-vs-repo line drift
  corrected in each leaf's Verified Anchors; report corrections are collected
  in the Implementation Record row of the Completion Tracking Table.
- **AGENTS.md tension (recorded, not silently accepted):** the root rule says
  "All new feature tests go in the hermetic e2e tier. No new unit test files
  for new features." The owner brief for this branch explicitly directs
  in-package Go test files (`timing_after_test.go`, `updated_at_test.go`)
  plus ONE e2e case. The `internal/scheduler` package has strong pin-test
  precedent (`oneshot_recovery_pins_test.go`, `recovery_pins_test.go`), so
  the brief wins; the deviation is listed in Open Questions for the tree
  master to ratify or overrule.
- `tool_schedule_create.go` is owned by branches 01/02/03 — leaf 01 does NOT
  edit it. The `after` string form is accepted automatically by
  `ParseTiming` (dispatch at timing.go:157 on the first token); the tool
  description update is **deferred to this branch's integration commit**
  (the orchestrator adds `'after <duration>'` to the description string at
  `internal/tools/builtin/tool_schedule_create.go:60` in the integration
  commit, which is an orchestrator-owned change).

## Dispatch Protocol

Wave order is a **serial chain** — 01 → 02 → 03 — because 02 and 03 both
write `persistence.go` (02 sets fields, 03 rewrites internals) and 02's
`jobs.go` edit depends on branch 01's wave landing first.

For each leaf `L` in [01-after-kind, 02-updated-at, 03-sqlite-backbone]:

1. Read `./L.md` in full. Run its Verified Anchors as greps against the
   current worktree HEAD; if an anchor has moved, dispatch with a dated
   erratum in the context (never edit the frozen leaf).
2. `delegate_task` with one task: goal = "Implement leaf L per its doc,
   report only — do NOT commit"; context = full leaf brief + this
   orchestrator's Interface Contracts + the branch-01/branch-02 upstream
   state note. State the worktree absolute path
   (`.hermes/worktrees/dsh-autoparity`) as the working directory.
3. Instruct: "Do NOT run `git commit` or `git add`. Write code, run tests,
   report results. The orchestrator handles all git operations."
4. Instruct: report NEW problems in a `Discovered issues` section (empty
   allowed); the orchestrator files GitHub issues at discovery.
5. Review the return IN-SESSION (never delegated): read the diff, run the
   leaf's Verify commands yourself, check contract compliance, then commit
   exactly the leaf's declared file list:
   `git add <files> && git commit -m "feat(scheduler): <leaf> (dsh-autoparity 05/L)"`.
6. Update the Completion Tracking Table before dispatching the next leaf.
7. Before marking the branch COMPLETE, run the compliance scan and the
   branch gate set in Integration Test Plan.

Dependency gate for 02: branch 01's leaf that owns `internal/scheduler/jobs.go`
must be committed (it lands `JobConfig` field additions this leaf extends).
Check `git log --oneline -- internal/scheduler/jobs.go` includes that commit
before dispatching 02; if branch 01 has not landed, dispatch 01 and 03 is
blocked too (03 needs 02's UpdatedAt set sites present to preserve them).

## Interface Contracts

### C-05a: TimingAfter (leaf 01 exposes)

Pinned verbatim from the dsh-parity target:

```go
// timing.go — const block (:26-30) gains:
TimingAfter TimingKind = 'TimingAfter'   // JSON wire form: "after"

// TimingSpec (:89-96) gains:
AfterSeconds int `json:"after_seconds,omitempty"` // >= 1 (after)

// timingJSONKind (:37) gains:  case TimingAfter: return "after"
// timingKindFromJSON (:57) gains: case "after", "TimingAfter": return TimingAfter, nil
// ParseTiming (:142) gains:   case "after": return parseTimingAfter(fields[1:])
// Validate (:425) gains:      case TimingAfter: AfterSeconds >= 1 and At != nil
```

Acceptance-time commit: `parseTimingAfter` parses the duration with
`time.ParseDuration` — the same parser `parseTimingEvery` uses
(timing.go:241) — then sets `At = time.Now().UTC().Add(d)` (the dsh
"committed one-shot UTC target") and normalizes the wire form. Re-registration
on boot uses `At`, never a recomputed offset. One-shot lifecycle reuses the
TimingAt path via a kind predicate:

```go
func isOneShotKind(k TimingKind) bool { return k == TimingAt || k == TimingAfter }
```

replacing the six equality sites: timing.go:830, :861, :1100, :1158 and
scheduler.go:465, :944. `CronExpr()` (:664) keeps erroring for one-shot kinds;
extend that case to `TimingAfter` (both have no cron expression).

### C-05b: UpdatedAt primitive (leaf 02 exposes, branch 02 consumes)

```go
// jobs.go JobConfig (:52-95) gains:
UpdatedAt *time.Time `json:"updated_at,omitempty"`
```

Set sites (all inside `Store`, persistence.go):
- `Store.Add` (:221): creation leaves `UpdatedAt = nil` (dsh: "an edit of a
  row without a revision creates one" — meept: first Update sets it; a
  caller passing `expectedUpdatedAt == nil` must match an absent value).
- `Store.Update` (:243) and `Store.SetEnabled` (:306): set
  `UpdatedAt = ptr(time.Now().UTC())` on the stored row before persist.
- `Store.UpdateLastRun` (:284): **intentionally not an edit** — run
  accounting never advances the revision (branch 02's C3 conflict semantics).
- Monotonicity test requirement: two successive `Store.Update` calls on one
  row yield strictly increasing `UpdatedAt` (UTC; if `time.Now()` equal-ns
  granularity ever bites, the implementation may nudge +1ns — pin the test
  on "non-decreasing and second edit != first", the C3 comparison is
  equality-based).

Leaf 02 owns NO comparison logic: `expectedUpdatedAt` acceptance/rejection
is C3, owned by branch 02 (`Scheduler.UpdateJob`, which does not exist today
— grep-verified 2026-12-24). C3 owner note to mirror: *"UpdatedAt advance
primitive: 05/02"*.

### C-05c: sqlite Store (leaf 03; public surface byte-identical)

Schema (registry identity `"scheduler"`, file `scheduler_jobs.db`,
migration version 1):

```sql
CREATE TABLE jobs   (key TEXT PRIMARY KEY, value TEXT NOT NULL);  -- one whole-unit JSON row per JobConfig
CREATE TABLE results(key TEXT PRIMARY KEY, seq INTEGER NOT NULL, value TEXT NOT NULL); -- JobExecutionResult rows, ORDER BY seq preserves lane order
CREATE TABLE meta   (version INTEGER NOT NULL, updated_at TEXT, migrated_at TEXT);     -- ONE row; version/updated_at mirror StoreData, migrated_at is the backlog marker
```

- `seq` is a deliberate addition to the brief's `results(key, value)`:
  `upsertResults` (run_result.go:207-227) replaces in place and evicts the
  FIFO head, so insertion order is observable state; ORDER BY seq reproduces
  it exactly.
- Migration version lives in `PRAGMA user_version` (backbone contract,
  `docs/workflows/migrations.md`: no bookkeeping table); `meta.version` is
  the StoreData interchange version (`currentStoreVersion = 1`,
  persistence.go:34), not the schema version.
- Open pattern mirrors claims.go:61-76: `sql.Open("sqlite",
  "<dataDir>/scheduler_jobs.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")`,
  `db.SetMaxOpenConns(1)` ("SQLite writes must be serialized", claims.go:66),
  then `schedulerMigrations.Apply(db, logger)` per
  internal/task/migrations.go:19-25.
- Backlog migration: first open with legacy `jobs.json` present AND an empty
  (version-0 or fresh) db ⇒ decode JSON, insert rows, write
  `meta.migrated_at`, THEN rename `jobs.json` →
  `jobs.json.migrated-<ts>` (never delete — quarantine discipline mirrors
  `quarantineCorruptJobsFile`, persistence.go:102). Subsequent opens ignore
  any legacy file at the old path.
- Fail-closed (dsh analog, meept NewStore error path anchors
  persistence.go:63-95): malformed rows reject at load with the named job
  ids; a failed open/migration leaves the legacy file untouched.
- `Export()` (:335)/`Import()` (:355) keep the `StoreData` struct as the
  interchange format, same JSON shape as today (backward compat for
  scripts); `StoreData` remains the wire container, rows are the storage
  container.
- `FilePath()` (:321) now returns the `scheduler_jobs.db` path. Verified
  consumers: `rpc.go:386` (`"storage_path"` — value changes, shape fine) and
  `scheduler.go:182` (claims db derived via `filepath.Dir(store.FilePath())`
  — still lands next to the db, **no scheduler.go edit needed**).
- `Store.Clear()` (:326) ⇒ `DELETE FROM jobs; DELETE FROM results;` (meta
  row kept, `migrated_at` preserved).

## Child Index

| Child | Type | Scope | Est. ctx | Deps | Group |
|-------|------|-------|----------|------|-------|
| [01-after-kind.md](01-after-kind.md) | leaf | TimingAfter kind: parse, wire, Validate, one-shot folds (timing.go + 2 fold lines in scheduler.go + timing_after_test.go) | ~55K | none | A |
| [02-updated-at.md](02-updated-at.md) | leaf | JobConfig.UpdatedAt + Store set sites + monotonic test | ~45K | branch 01 leaf 01 (jobs.go owner) commit landed; after leaf 01 commit (shared pkg build) | B |
| [03-sqlite-backbone.md](03-sqlite-backbone.md) | leaf | persistence.go internals → scheduler_jobs.db, backlog migration, pin-test ports, 1 e2e case + manifest registration | ~95K | 01, 02 (must preserve 02's UpdatedAt set sites); branch 01's `e2e/suites/schedule-autoparity/` suite dir | C |

File-ownership map (hard): `timing.go` + `scheduler.go` (fold lines only) →
01; `jobs.go` + `persistence.go` (set sites) + `updated_at_test.go` → 02;
`persistence.go` (internals), pin-test files `persistence_test.go` /
`recovery_pins_test.go` / `oneshot_recovery_pins_test.go` (ports),
`e2e/suites/schedule-autoparity/*`, `e2e/manifest.json` → 03. Groups A, B, C
are **serial** (A → B → C): B and C share `persistence.go`; the
file-disjointness a parallel wave needs does not exist here. Do not
parallelize within this branch; parallelize this branch against OTHER
branches only where their file sets exclude `internal/scheduler/`.

## Review Checklist

Per leaf return (orchestrator, in-session):

- [ ] `git diff --stat` touches ONLY the leaf's declared file list
- [ ] Every Verify command re-run by the orchestrator, output matches the
      leaf's PASS state
- [ ] Interface Contracts C-05a/b/c hold exactly (wire strings, struct tags,
      schema DDL, signatures)
- [ ] 01: the six `Kind == TimingAt` equality sites are all folded
      (`grep -n 'Kind == TimingAt\|Kind != TimingAt' internal/scheduler/*.go`
      returns only `isOneShotKind` internals); `timing_json_contract_test.go`
      and `oneshot_recovery_pins_test.go` still green
- [ ] 02: `grep -rn 'expectedUpdatedAt\|ExpectedUpdatedAt' --include='*.go'`
      still hits nothing outside docs (no comparison logic smuggled in);
      `Store.UpdateLastRun` untouched
- [ ] 03: `Store` public signatures byte-identical (`go doc` diff before vs
      after); `grep -rn 'jobs\.json' internal/scheduler/*.go` non-test hits
      only in comments/migration paths; leaf 02's `updated_at_test.go`
      passes UNMODIFIED against the sqlite store (the regression pin)
- [ ] No `git commit` run by the implementer; no debug artifacts
- [ ] Commit staged with explicit pathspecs (staged-index sweep defense)

## Coding Conventions

- Go stdlib idioms per repo: errors wrapped with `%w` onto the typed sentinels
  (`ErrInvalidRule`, `ErrTimingUnsupported`); never `fmt.Errorf` alone for a
  classified rejection.
- Time is always UTC on the wire (`time.Now().UTC()`); RFC3339 fixed-width
  formats for anything order-compared (claims.go:52 `claimTickTimeFormat`
  precedent for why: RFC3339Nano breaks lexicographic ordering).
- No I/O under mutex except the mirror-existing-snapshot pattern already
  `//nolint:mutexio`-annotated in persistence.go; the mutexio pre-commit
  analyzer (`.githooks/pre-commit` check 4) will enforce — new sqlite calls
  under `s.mu` follow the same annotated pattern as `saveUnlocked`.
- Never `time.Now().UnixNano()`/`math/rand` for ids (`pkg/id.Generate()`).
- `internal/scheduler` test convention: in-package `*_test.go` with
  `TestXxx` pins (see oneshot_recovery_pins_test.go); table-driven where the
  kind has multiple forms.
- gofmt + `make agents-check` before the orchestrator commits.

## Completion Tracking Table

| Child | Status | Commit | Implementation record |
|-------|--------|--------|-----------------------|
| 01-after-kind | PENDING | — | — |
| 02-updated-at | PENDING | — | — |
| 03-sqlite-backbone | PENDING | — | — |
| integration commit (tool desc + branch gates) | PENDING | — | — |

Statuses: PENDING / IN_PROGRESS / IMPLEMENTED / REVIEWED / COMPLETE / BLOCKED
(parent determines; see hierarchical-plan-execution C1-State).

## Integration Test Plan

After all three leaves are REVIEWED+committed, in the worktree:

1. `go build ./...`
2. `go test ./internal/scheduler/ -count=1 -p 2` — whole package, includes
   `timing_json_contract_test.go`, `oneshot_recovery_pins_test.go`,
   `recovery_pins_test.go` ports, `updated_at_test.go`.
3. `go test ./e2e/suites/schedule-autoparity/ -tags e2e -count=1 -p 2` —
   branch suite incl. leaf 03's legacy-boot case.
4. `go test ./e2e/suites/scheduler/ -tags e2e -count=1 -p 2` — the EXISTING
   scheduler suite reads jobs.json directly (scheduler_test.go:49,
   delivery_test.go:183-267); leaf 03 ports those helpers, so this suite is
   the real cross-check that the storage swap is behavior-compatible.
5. `make e2e-fast-area AREA=scheduler` if the affected-area gate maps it.
6. Integration commit (orchestrator): append `'after <duration>'` to the
   tool description at `internal/tools/builtin/tool_schedule_create.go:60`,
   run `make agents-check`, commit as
   `chore(scheduler): tool docs for after-kind + 05 branch integration`.
7. Report to tree master: three leaf commits + integration commit, gate
   outputs, and the honest flag list from 03 (behavioral deltas below).

Known behavioral deltas to report upward (accepted per D6): `rpc.go:386`
`storage_path` value changes to the .db path; a corrupt *legacy* jobs.json
on a fresh db quarantines `jobs.json.corrupt-<ts>` instead of starting the
file store empty; crash-state test injection switches from file rewrite to
SQL (delivery_test.go rewind helper).

## Test Gate

Coverage matrix (feature → gate test → tier → status). Per the owner brief
this branch runs in-package Go pins PLUS one hermetic e2e case (deviation
from the repo "e2e-only for new features" rule — see Notes / Open Questions);
no separate `00T-` gate leaves for this branch:

| Feature | Gate test | Tier | Status |
|---------|-----------|------|--------|
| `after` parse + wire round-trip | `internal/scheduler/timing_after_test.go: TestTimingAfterParseAndWire` | unit pin | PENDING |
| `after` commit-time At + restart authority | `TestTimingAfterCommittedTarget` (same file; boot re-register reads `At`) | unit pin | PENDING |
| one-shot lifecycle fold (horizon, sweep, fired-at) | `TestTimingAfterOneShotLifecycleFold` + existing `oneshot_recovery_pins_test.go` (must stay green unmodified) | unit pin | PENDING |
| `Validate` rejects `AfterSeconds < 1` | `TestTimingAfterValidate` | unit pin | PENDING |
| `UpdatedAt` set sites + monotonic advance | `internal/scheduler/updated_at_test.go: TestUpdatedAtMonotonicAdvance` | unit pin | PENDING |
| creation leaves `UpdatedAt` nil | `TestAddLeavesUpdatedAtNil` | unit pin | PENDING |
| sqlite schema migration 1 applies / re-applies no-op | `TestSchedulerJobsDBSchemaMigration` (03's persistence_sqlite_test additions live inside `persistence_test.go` port — no new file beyond what 03 declares) | unit pin | PENDING |
| backlog migration + quarantine naming | `TestLegacyJobsFileBackfillAndRename` | unit pin | PENDING |
| corrupt legacy file fail-closed | `recovery_pins_test.go` F3 port `TestCorruptLegacyJobsFileQuarantined` | unit pin | PENDING |
| end-to-end: seed legacy jobs.json → boot daemon → restart → jobs live in sqlite | `e2e/suites/schedule-autoparity/` leaf-03 case, manifest-registered | hermetic e2e | PENDING |

The control agent (this orchestrator, in-session) validates every returned
gate test against the matrix; on delta, the LESSER artifact updates to the
GREATER; deletions need written rationale.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-after-kind | 25m | 60 | full | none |
| 02-updated-at | 20m | 50 | full | none |
| 03-sqlite-backbone | 40m | 180 | full | declared oversized leaf (storage rewrite + pin ports + e2e case); `go test ./e2e/suites/scheduler/ -tags e2e -p 2` ~8-12m named sweep |

Dispatch policy: children run under the no-progress stall watchdog, not a
wall-clock cap. Orchestrator time-box-steers at ~1.5x the listed wall budget
(steer: finish in one pass, run acceptance once, report honestly) and audits
tool-call counts at 2x (stop + finish in-session past that). 03 is
deliberately oversized vs the 25m default — the brief froze exactly three
leaves; if it stalls, salvage-on-disk first before any re-dispatch.

## Open Questions

1. **Unit-test tier deviation:** owner brief mandates in-package test files
   while AGENTS.md routes new-feature tests to hermetic e2e. Default taken:
   brief wins (pin-test precedent in-package). Needs tree-master ratification.
2. **UpdateLastRun revision:** treated as non-edit (no `UpdatedAt` bump).
   If branch 02's C3 ruling expects run accounting to invalidate an
   `expectedUpdatedAt` read, 05/02 needs a follow-up patch — flag to branch
   02 orchestrator at C3 authoring.
3. **`results.seq` addition** to the brief's `results(key, value)` — taken to
   preserve observable FIFO lane order; if dsh's whole-unit layout stores the
   lane as ONE blob row instead, confirm with the master before 03 commits
   (03's fallback: single `meta.results_json` blob row is also signature-safe).
4. **Branch 01 suite dir timing:** leaf 03's e2e case lands in
   `e2e/suites/schedule-autoparity/`, which branch 01 authors. If branch 01
   has not landed its suite when 03 dispatches, 03 creates the dir with the
   `//go:build e2e` harness and manifest entry itself (collision rule:
   read-before-write, flag loudly, never revert branch 01's files).
