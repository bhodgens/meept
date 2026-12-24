# SQLite Backbone for Job Storage — Implementation Leaf (05/03)

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit — the orchestrator
> handles all git operations after review. Do NOT use read_file on existing
> source files — explore with search_files or terminal cat. After writing a
> file, do NOT read it back — write once and stop. Work ONLY on the files in
> the task table. HARD CONSTRAINT: the `Store` public method signatures stay
> byte-identical (`go doc internal/scheduler.Store` before == after); every
> caller (scheduler.go, rpc.go, all *_test.go you were not told to port)
> compiles unmodified. Report what you built, files touched, deviations, and
> any behavior you found impossible to translate faithfully (flag honestly —
> a documented gap beats a silent change of semantics).

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Contract C-05c: move `internal/scheduler` job storage from
  `jobs.json` to `scheduler_jobs.db` on the `internal/migrate` backbone
  (user decision D6), with one-time backlog migration + quarantine, pin-test
  ports, and ONE hermetic e2e boot/restart case registered in the manifest.
- **Dependencies:** 05/01 and 05/02 committed (must preserve 02's UpdatedAt
  set sites verbatim); branch 01's `e2e/suites/schedule-autoparity/` suite
  dir if it exists (Open Question 4: if not, CREATE it).
- **Estimated Context:** ~95K
- **Budget:** wall [40m] | tool calls [180] | thinking [full] — declared
  oversized leaf; gate exception:
  `go test ./e2e/suites/scheduler/ -tags e2e -p 2 -count=1` is a named ~8-12m
  sweep, not a stall.
- **Concurrency Group:** C (runs AFTER B commits; persistence.go shared with B)

## Goal

Replace the file-backed snapshot in `Store` internals with a SQLite store at
`<dataDir>/scheduler_jobs.db`, migrated via the repo's central registry
(`migrate.NewRegistry("scheduler", ...)` + `PRAGMA user_version`,
`docs/workflows/migrations.md` — forward-only, one tx per step, down-level
binary fails loud). Layout follows dsh's "whole-unit" analog: ONE JSON row
per job in `jobs(key,value)`, result lane rows in `results(key,seq,value)`,
one `meta(version,updated_at,migrated_at)` row. On the first open that finds
a legacy `jobs.json` and an un-migrated db: load JSON → insert rows → write
`meta.migrated_at` → rename the legacy file to `jobs.json.migrated-<ts>`
(NEVER delete — quarantine discipline). Later opens ignore any file at the
old path. Fail-closed: malformed rows reject at load naming the job ids; a
failed open/migration leaves the legacy file untouched.

## Context

- The claims store (same package) is the in-repo backbone-shaped precedent
  for OPEN mechanics, though it predates the registry (its comment: "the
  scheduler has no separate migration framework" — that comment becomes
  stale, update it) : WAL + busy_timeout pragmas, `SetMaxOpenConns(1)`.
  The task store shows the REGISTRY pattern to mirror.
- `Store` is the only writer; every mutation goes through a Store method
  then `persistUnlocked()` (persistence.go:275) which today full-snapshot
  rewrites the JSON. In sqlite, `persistUnlocked` becomes: upsert dirty
  rows + delete removed rows + bump meta, inside one tx. Keep an
  in-memory `map[string]JobConfig` cache read-side (`Get`/`List`/`Count`
  never touch the db) — writes go to both.
- The result lane (`[]JobExecutionResult`, cap 256, FIFO, replace-in-place
  by JobID) lives in the same file today (`Store.results`, :23; upsert/evict
  logic in run_result.go:207-263 stays UNEDITED — it operates on the slice;
  only persistence changes). `PutResult` calls `persistUnlocked`
  (run_result.go:259) — that call must now persist the lane rows too.

## Verified Anchors

- `internal/scheduler/persistence.go:15-24` - `Store` struct (mu, filePath,
  jobs map, results slice) — internals go here
- `internal/scheduler/persistence.go:26-31` - `StoreData{Version,UpdatedAt,Jobs,Results}` —
  RETAINED as the Export/Import interchange + legacy backlog format
- `internal/scheduler/persistence.go:33-36` - `currentStoreVersion = 1`,
  `defaultFileName = "jobs.json"`
- `internal/scheduler/persistence.go:40-94` - `NewStore(dataDir)`: home/~
  expansion + MkdirAll :59-62, filePath :63, seed-load with
  corrupt-quarantine :87-92
- `internal/scheduler/persistence.go:102-123` - `quarantineCorruptJobsFile`
  (rename discipline to reuse for the migrated file)
- `internal/scheduler/persistence.go:125-166` - `Load()`; :169 `Save`;
  :177-185 `saveUnlocked` (`MarshalIndent`, file perms)
- `internal/scheduler/persistence.go:212-361` - Get/Add/Remove/Update/List/
  Count/persistUnlocked/UpdateLastRun(:284)/SetEnabled(:306)/FilePath(:321)/
  Clear(:326)/Export(:335)/Import(:355) — signatures frozen; 02's
  UpdatedAt set sites at Update(:~250)/SetEnabled(:~317)/Add(:~221) must
  survive the rewrite verbatim-in-behavior
- `internal/scheduler/claims.go:45-52` - `claimDBFileName =
  "scheduler_claims.db"` (:47) + fixed-width time format note; :61-76
  `newClaimStore` (sql.Open `"sqlite"` + `?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`
  :62, `SetMaxOpenConns(1)` :66 "SQLite writes must be serialized");
  claims.go:19 `_ "modernc.org/sqlite"` driver import (go.mod:61; modernc,
  CGO-free — the mattn driver at go.mod:36 is NOT what scheduler stores use)
- `internal/scheduler/scheduler.go:175` - `NewStore(s.dataDir)` (sole
  constructor); :181-183 `claimDBPath := filepath.Join(filepath.Dir(store.FilePath()),
  claimDBFileName)` — with FilePath() returning the .db path this still
  resolves next to it; **no edit needed, but re-verify the claims db lands
  in the same dir (T5 pin)**
- `internal/task/migrations.go:19-25` - registry-var pattern
  (`migrate.NewRegistry("task", ...)` + panic-on-invalid at init)
- `internal/migrate/migrate.go:55-70` `Migration{Version,Name,SQL,Guard}`;
  :88 `NewRegistry(identity, steps)`; :141 `Registry.Apply(db, logger)`
- `docs/workflows/migrations.md:1-60` - user_version discipline, one tx per
  step, ErrDownLevel, guards for pre-registry dbs
- `internal/scheduler/rpc.go:386` - `"storage_path": h.scheduler.Store().FilePath()`
  (jobs.json consumer #1 — value changes, shape same)
- `internal/scheduler/run_result.go:26-39` `JobExecutionResult` fields (key =
  `job_id`, :27; `resultLaneCap = 256` :122); :207-227 `upsertResults`
  (replace-in-place preserves ORDER — why `results` needs `seq`)
- **jobs.json consumers (grep 2026-12-24, full list):**
  `e2e/suites/scheduler/scheduler_test.go:7,46-49 (jobsDBPath),82-101
  (readPersistedJobs),242,265,334-345`; `e2e/suites/scheduler/
  delivery_test.go:10,155,183-194 (readPersistedJobsFull),204-267
  (rewind-by-file-rewrite helper)`; `e2e/manifest.json:1497,4187,4210,4233
  (scenario titles naming jobs.json)`; in-package tests:
  `persistence_test.go:22`, `recovery_pins_test.go:217-269 (F3 corrupt file)`,
  `oneshot_recovery_pins_test.go:82,385-386 (comments + after-death file I/O
  assumption)`; `claims.go:207` + `timing.go:789,1146` (comments only).
  NO consumers in cmd/, scripts/, ui/, docs/workflows (grep-verified).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/persistence.go — public surface UNCHANGED:
func NewStore(dataDir string) (*Store, error)
func (s *Store) Load() ([]JobConfig, error)
func (s *Store) Save(jobs []JobConfig) error
func (s *Store) Get/Add/Remove/Update/List/Count/UpdateLastRun/SetEnabled/
               FilePath/Clear/Export/Import(...)  // byte-identical signatures

// internal/scheduler/persistence_migrations.go — new file:
var schedulerMigrations = func() *migrate.Registry { /* NewRegistry("scheduler",
    []migrate.Migration{{Version: 1, Name: "scheduler_jobs_baseline", SQL: baselineDDL}})
    with panic-on-invalid (task/migrations.go:19-25 pattern) */ }
const jobDBFileName = "scheduler_jobs.db"
```

Frozen schema (migration 1):

```sql
CREATE TABLE jobs    (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE results (key TEXT PRIMARY KEY, seq INTEGER NOT NULL, value TEXT NOT NULL);
CREATE TABLE meta    (version INTEGER NOT NULL, updated_at TEXT, migrated_at TEXT);
```

`value` = one `json.Marshal` of the whole `JobConfig` / `JobExecutionResult`
(dsh whole-unit analog). `meta` holds exactly one row. `user_version` =
schema version (registry-owned); `meta.version` = `currentStoreVersion`
(interchange format, pin test asserts it is 1 and NO code path reads
user_version directly).

### What This Leaf Consumes

- [C-05b] UpdatedAt set sites (02): `Add` normalizes nil, `Update`/`SetEnabled`
  stamp before the write; the marshal-to-`value` step happens AFTER the
  in-memory row carries the stamp — pins: `updated_at_test.go` runs
  UNMODIFIED against this store.
- [C-05a] TimingAfter rows — no special handling; `json.Marshal(JobConfig)`
  is opaque storage.
- Branch 01 suite dir `e2e/suites/schedule-autoparity/` if present (create
  per Open Question 4 otherwise — `//go:build e2e`, package per dir name,
  smoke/ reference pattern from docs/workflows/e2e-testing.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Registry file + open path: NewStore opens scheduler_jobs.db (pragmas + SetMaxOpenConns(1) per claims.go:61-66), applies `schedulerMigrations.Apply`, keeps in-memory seed semantics; FilePath→db path | Create: `internal/scheduler/persistence_migrations.go`; Modify: `internal/scheduler/persistence.go:15-94,177-185,275,321`; Test: port in `persistence_test.go` | `go test ./internal/scheduler/ -run 'TestNewStore\|TestSchedulerJobsDBSchemaMigration' -p 2 -count=1` | `jobs.json` still written (old path) — db-file assertion fails: no scheduler_jobs.db exists | PASS | Given `NewStore(t.TempDir())`; When fresh; Then `scheduler_jobs.db` exists, `PRAGMA user_version`=1, `jobs.json` absent; When second `NewStore` on same dir; Apply is a no-op (migrations.md "No-op when current"); a hand-bumped user_version=99 ⇒ NewStore errors wrapping `migrate.ErrDownLevel` (Apply never proceeds, migrations.md contract) |
| T2 | Row persistence: persistUnlocked writes whole-unit rows (jobs upsert+delete-missing, results upsert with stable seq preserving lane order, meta bump) in ONE tx; Load reads rows back into cache incl. `results ORDER BY seq` | Modify: `persistence.go:125-166,169-185,212-361` internals | `go test ./internal/scheduler/ -run 'TestStoreSqliteRoundTrip\|TestPutResult\|TestResultLane' -p 2 -count=1` (existing lane tests, unmodified, are the first gate) | Add→Get works from cache but a fresh `NewStore`+`Load` returns 0 jobs (rows never written) | PASS | Given Add 3 jobs, Update one, Remove one, PutResult per job; When close+reopen+Load; Then surviving JobConfig values are deep-equal (`reflect.DeepEqual`) to the pre-reopen rows — `UpdatedAt` included — and the result lane keeps upsert order + cap-256 FIFO eviction (run_result.go:207-263 unedited) |
| T3 | Backlog migration + fail-closed: first open w/ legacy jobs.json + un-migrated db ⇒ decode StoreData, insert rows (malformed row ⇒ reject naming job ids, legacy file UNTOUCHED), write meta.migrated_at, THEN rename legacy to `jobs.json.migrated-<ts>`; corrupt legacy ⇒ `jobs.json.corrupt-<ts>` quarantine (reuse :102-123), store starts from schema-only db; later opens ignore any file at the old path | Modify: `persistence.go:40-94` (open sequence); Test: `recovery_pins_test.go` F3 port + `TestLegacyJobsFileBackfillAndRename` | `go test ./internal/scheduler/ -run 'TestLegacyJobsFile\|TestCorrupt' -p 2 -count=1` | seeded jobs.json is left in place after a successful open (no `jobs.json.migrated-` file) | PASS | Given a valid legacy file with 2 jobs + 1 result; When NewStore; Then 2 job rows queryable via Get AFTER a fresh reopen, `jobs.json` gone from the live path, exactly one `jobs.json.migrated-*` exists, second NewStore does not re-migrate; Given unparseable legacy; Then `jobs.json.corrupt-*` exists (F3 pin port of recovery_pins_test.go:217-269) and Add of a new job never clobbers the quarantined bytes |
| T4 | Export/Import keep the StoreData JSON shape (Export marshals cache same keys today — Version/UpdatedAt/Jobs/Results; Import replaces/merges via upsertResults then persists rows; imported rows carry their payload `updated_at` verbatim, C-05b note) | Modify: `persistence.go:335-376` internals only | `go test ./internal/scheduler/ -run 'TestExport\|TestImport' -p 2 -count=1` (existing persistence tests unmodified) | Export JSON missing `results` or ordering changed | PASS | Export→Import(replace=true)→Export is byte-stable modulo `updated_at` stamp; a legacy tool's Export JSON (jobs.json file bytes from pre-migration installs) imports unchanged — StoreData is the interchange contract both sides |
| T5 | Consumer/e2e surface: port `e2e/suites/scheduler/` jobs.json helpers to SQL-over-db (read-only `sql.Open` same pragmas) while KEEPING suite green; add ONE case to `e2e/suites/schedule-autoparity/`: seed legacy jobs.json → boot daemon → restart → jobs live in scheduler_jobs.db (rows via sqlite, `jobs.json` renamed `jobs.json.migrated-*`); register the suite+scenario in `e2e/manifest.json` suites array | Modify: `e2e/suites/scheduler/scheduler_test.go:46-101,242-345`, `e2e/suites/scheduler/delivery_test.go:183-267` (rewind helper → SQL UPDATE), `e2e/manifest.json` (scheduler scenarios: jobs.json→scheduler_jobs.db in titles :1497,4187,4210,4233; new suite entry if absent); Create/Modify: `e2e/suites/schedule-autoparity/storage_migration_test.go` | `go test ./e2e/suites/scheduler/ -tags e2e -p 2 -count=1 && go test ./e2e/suites/schedule-autoparity/ -tags e2e -p 2 -count=1` | autoparity case fails: daemon boots, `jobs.json` still the live file (pre-T3) or assertions read a path that no longer exists | PASS | Given `$STATE/scheduler/jobs.json` with one enabled shell job (schedule `* * * * * *`, marker-file command) + `./bin/meept-daemon -f` boot; When SIGTERM + restart over the SAME MEEPT_HOME; Then `jobs.json` is gone, `jobs.json.migrated-*` exists, `SELECT count(*) FROM jobs` ≥1, job row decodes to the seeded JobConfig, and the job fires post-restart (marker file). Verify claims db still co-located (scheduler.go:182 derivation, T5 pin) |

**TDD expansions:**

T1 worked cycle:
1. RED first: extend `persistence_test.go` (its tmpDir path assertions,
   e.g. :22 `jobs.json` join, become the port surface):

```go
func TestSchedulerJobsDBSchemaMigration(t *testing.T) {
    dir := t.TempDir()
    st, err := NewStore(dir)
    if err != nil { t.Fatal(err) }
    if filepath.Base(st.FilePath()) != "scheduler_jobs.db" {
        t.Fatalf("FilePath = %s", st.FilePath())
    }
    if _, err := os.Stat(filepath.Join(dir, "scheduler_jobs.db")); err != nil {
        t.Fatal("db not created on first open")
    }
    // reopen is a no-op migrate; down-level guard:
    // open raw, PRAGMA user_version=99, close, NewStore must fail
}
```
2. `go test ./internal/scheduler/ -run TestSchedulerJobsDBSchemaMigration -p 2 -count=1`
   → FAIL (FilePath still jobs.json).
3. Implement `persistence_migrations.go` (registry, exact DDL above) +
   rewrite NewStore internals: same dataDir/~/MkdirAll preamble (:41-62),
   open db per claims.go:61-66, `schedulerMigrations.Apply(s.db, nil)`,
   seed from backlog-or-rows (:63-92 quarantine discipline moves to the
   legacy file, T3), keep `//nolint:mutexio` posture — db Exec under `s.mu`
   mirrors the analyzer-pinned snapshot pattern in :177-185.
4. GREEN; `go build ./...` catches caller breakage (there must be none).

T2 implementation contract (keep it simple and honest): `persistUnlocked`
runs `DELETE FROM jobs WHERE key NOT IN (...)` + per-row upserts in one
`BeginTx`; `Load()` fills cache + lane. Do NOT add caching layers beyond
today's map — the map IS the cache, the db IS the truth after reopen.

## Self-Verification Checklist

- [ ] `go doc internal/scheduler.Store > /tmp/before.txt` (from HEAD~) vs
      after — signatures byte-identical
- [ ] T1–T5 verify commands all green, outputs in report; plus
      `go test ./internal/scheduler/ -count=1 -p 2` whole package
- [ ] `grep -n 'os.WriteFile\|MarshalIndent' internal/scheduler/persistence.go`
      — no live jobs.json write path remains (comments/migration-reads OK)
- [ ] 02's `updated_at_test.go` and 01's `timing_after_test.go` pass
      UNMODIFIED (regression pins of the serial chain)
- [ ] Every `jobs.json` file: `jobs.json`→`jobs.json.migrated-*` rename,
      corrupt→`jobs.json.corrupt-*`; NOTHING is ever deleted
- [ ] manifest.json still valid JSON (`python3 -m json.tool e2e/manifest.json`)
      and both e2e suites listed
- [ ] No `git commit`/`git add` run

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** T1–T5 + package run + both e2e suite tails
3. **Untranslatable behaviors:** list ANY file-based behavior you could not
   reproduce on sqlite (e.g. exact byte layout of legacy files, mtime-based
   test injection) with file:line evidence — do not paper over
4. **Deviations:** none / list with rationale
5. **Discovered issues:** new problems found (empty allowed)

## Review Checklist (For Review Agent)

- [ ] Registry identity `"scheduler"`, contiguous version 1, Apply at open
      time per migrations.md; no code touches user_version directly
- [ ] Schema matches C-05c exactly; whole-unit JSON in `value`; `seq`
      preserved; meta single-row
- [ ] Backlog order is load→insert→marker→RENAME (never before a successful
      migration tx); fail-closed leaves legacy untouched
- [ ] `SetMaxOpenConns(1)` present (claims.go:66 rationale)
- [ ] rpc.go:386 storage_path + scheduler.go:182 claims-dir verified by test,
      not assumed
- [ ] delivery_test rewind + oneshot crash-window ports exercise the SAME
      failure semantics via SQL (read the diff: a port that weakened an
      assertion is a finding)
- [ ] Export/Import interchange shape unchanged (legacy-file import test)
- [ ] No signature drift; no changes to timing.go/jobs.go/run_result.go

Output: APPROVED or specific gaps with file + line references.

## Notes

- **Honest translation risks (orchestrator re-checks each at review):**
  1. `Save(jobs []JobConfig)` (:169) has full-replacement semantics on the
     file; the sqlite port must delete-missing keys (T2) — a partial-save
     caller (daemon interval-job registrations seed via Add, NewStore
     comment :66-71) relies on it.
  2. `Load()` (:125) currently returns the file's Jobs slice and is called
     twice (NewStore seed + Start's loadPersistedJobs); second call must be
     idempotent against the db (no double-migrate — `meta.migrated_at` gate).
  3. Crash-window pins that mutate the file between daemon steps
     (oneshot_recovery_pins_test.go:385, delivery_test.go:204-267) lose the
     "rewrite bytes under a dead daemon" primitive; SQL UPDATE is the
     port — verify the WAL file doesn't hide committed state from the
     test's own connection (read-only second connection must see commits).
  4. `os.Stat`-based emptiness checks (:73-77 style, Load :130) change to
     "table exists + row count"; the "no file yet ⇒ empty list, no error"
     contract (:128-132) must hold for a fresh dir (schema-only db).
  5. A corrupt LIVE db (not legacy) has no jobs.json quarantine analog —
     surface the open error, do NOT auto-reset; that asymmetry is by design
     (dsh fail-closed) and goes in the Implementation Record.
- claims.go:207 comment ("File-based to match the existing jobs.json
  persistence pattern" — last_wake) is stale prose after this leaf; update
  the comment, leave the mechanism.
- Keep `StoreData` + `currentStoreVersion` (:33-34) — they are now the
  Export/Import + backlog interchange, not the storage format.
- The `results` table keying: brief says "keyed by job id/handle" — anchored
  reality: lane entries are keyed by `JobID` (upsertResults:212 compares
  `JobID`; JobExecutionResult has no separate handle field, run_result.go:26-39).
  `key` = job_id, pinned.
