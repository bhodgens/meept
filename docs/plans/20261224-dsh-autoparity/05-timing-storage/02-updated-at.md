# UpdatedAt Primitive — Implementation Leaf (05/02)

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit — the orchestrator
> handles all git operations after review. Do NOT use read_file on existing
> source files — explore with search_files or terminal cat. After writing a
> file, do NOT read it back — write once and stop. Work ONLY on:
> `internal/scheduler/jobs.go` (one struct line), `internal/scheduler/persistence.go`
> (UpdatedAt set sites), and the new `internal/scheduler/updated_at_test.go`.
> Do NOT implement any conflict/expectedUpdatedAt comparison — that is
> contract C3, owned by branch 02's `Scheduler.UpdateJob`. Report what you
> built, files touched, and any deviations.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Contract C-05b: `JobConfig.UpdatedAt *time.Time` plus the
  Store-side advance primitive (set sites) and a monotonic-advance pin test.
- **Dependencies:** (1) branch 01's leaf 01 — the `jobs.go` `JobConfig`
  owner — committed (this leaf appends a field after branch 01's fields;
  do not revert its diff); (2) 05/01 committed (serial group order).
- **Estimated Context:** ~45K
- **Budget:** wall [20m] | tool calls [50] | thinking [full]
- **Concurrency Group:** B (runs AFTER A commits; C runs after B)

## Goal

Give every persisted job row an edit revision so optimistic concurrency
becomes possible: `UpdatedAt *time.Time \`json:"updated_at,omitempty"\`` on
`JobConfig`, advanced to `time.Now().UTC()` inside `Store.Update` and
`Store.SetEnabled` at write time (server-authoritative — callers never set
it; whatever a caller passes is OVERWRITTEN). Creation (`Store.Add`) leaves
it nil. `Store.UpdateLastRun` (run accounting) does NOT bump it. This is the
whole leaf: the primitive + plumbing + proof. Branch 02's `Scheduler.UpdateJob`
(C3, "UpdatedAt advance primitive: 05/02" owner note) will read this field to
compare an `expectedUpdatedAt` — today the repo has ZERO `expectedUpdatedAt`
identifiers (grep-verified, see Anchors), and it must still have zero after
this leaf.

## Context

- dsh semantics pinned: "an edit of a row without a revision creates one" —
  meept shape: first Update sets `UpdatedAt`; `expectedUpdatedAt == nil`
  matches an absent field (comparison itself lives in C3, not here).
- `Store` is currently file-backed (`jobs.json` full-snapshot saves,
  persistence.go:15-24); leaf 03 rewrites its internals behind the same
  signatures — set sites must live INSIDE the three Store methods so 03's
  translation carries them automatically.
- The `omitempty` tag keeps legacy rows and legacy Export payloads byte-stable
  (no `updated_at` key when unset) — required by
  `timing_json_contract_test.go`-style golden assertions.
- **Anchor corrections vs the brief:** brief said `Store.Update`/`SetEnabled`
  at persistence.go:243,306 ✓ exact. Brief said "JobConfig today has
  CreatedAt only (jobs.go ~56)" ✓ — `CreatedAt time.Time` json:"created_at"
  at jobs.go:58; note `StoreData` ALSO has a file-level `UpdatedAt`
  (persistence.go:28, set at :180/:346 — snapshot timestamp for the WHOLE
  file, unrelated to per-job revision; do not confuse or remove it).

## Verified Anchors

- `internal/scheduler/jobs.go:52-95` - `JobConfig` struct; `CreatedAt` :58;
  One-shot bookkeeping :87-88; `Timing *TimingSpec` :80 — append the new
  field after the OneShot fields, before `LastDelivery` (:93-94)
- `grep -rn 'expectedUpdatedAt\|ExpectedUpdatedAt' --include='*.go' .` (2026-12-24)
  — ZERO non-doc hits; pin this absence (T4 asserts it stays zero)
- `grep -rn 'UpdatedAt' --include='*.go' internal/scheduler | grep -v _test`
  (2026-12-24) — only `StoreData.UpdatedAt` persistence.go:28 + set sites
  :180 (saveUnlocked) and :346 (Export); JobConfig has none today
- `internal/scheduler/persistence.go:221-227` - `Store.Add` (no CreatedAt
  rewrite today — stores caller's config verbatim; UpdatedAt stays nil)
- `internal/scheduler/persistence.go:243-253` - `Store.Update`:
  not-found ⇒ `job not found: %s` :246-248, `s.jobs[job.ID] = job` :250,
  `persistUnlocked` :252 — set site 1
- `internal/scheduler/persistence.go:306-320` - `Store.SetEnabled`: read-modify
  `job.Enabled` :316 then write row — set site 2
- `internal/scheduler/persistence.go:284-304` - `Store.UpdateLastRun`
  (mutates LastRunAt/RunCount/LastError) — explicitly NOT a set site
- `internal/scheduler/persistence.go:169-185` - `Save`/`saveUnlocked`
  (`StoreData.UpdatedAt: time.Now().UTC()` :180 — file-level stamp, leave alone)
- `internal/scheduler/persistence.go:355+` - `Import` (rows ride the JSON
  verbatim: an imported row carries whatever `updated_at` the payload held —
  no regeneration; matches Export→Import round-trip)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/jobs.go (JobConfig)
UpdatedAt *time.Time `json:"updated_at,omitempty"` // per-job edit revision (UTC); nil = never edited

// advance sites (behavior, not new symbols):
//   Store.Update(job)      -> stored row's UpdatedAt = ptr(time.Now().UTC())
//   Store.SetEnabled(id,_) -> stored row's UpdatedAt = ptr(time.Now().UTC())
//   Store.Add(job)         -> leaves UpdatedAt nil (caller value overwritten to nil if set)
//   Store.UpdateLastRun    -> never touches UpdatedAt
```

Contract IDs consumed downstream: branch 02 C3 (`Scheduler.UpdateJob`)
compares a caller `expectedUpdatedAt *time.Time` against this field
(nil matches absent). Leaf 03 must preserve all three set sites verbatim
through the sqlite internals rewrite.

### What This Leaf Consumes

- [C-05a] `TimingSpec`/one-shot folds (05/01) — only shared-file ordering;
  no symbols used.
- Branch 01 leaf 01 `JobConfig` field block (dependency gate, see Child
  Index in orchestrator.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add the field + nil-on-create pin | Modify: `internal/scheduler/jobs.go:92` (after OneShot fields); Test: `internal/scheduler/updated_at_test.go` | `go test ./internal/scheduler/ -run 'TestAddLeavesUpdatedAtNil' -p 2 -count=1` | `cfg.UpdatedAt undefined` compile error | PASS | Given `store.Add(JobConfig{ID:"job-x", ...})` (even with a pre-set UpdatedAt in the caller value); When `store.Get("job-x")`; Then `UpdatedAt == nil` — Add normalizes it away |
| T2 | Set sites: Update + SetEnabled | Modify: `internal/scheduler/persistence.go:243-253,:306-320`; Test: `updated_at_test.go` | `go test ./internal/scheduler/ -run 'TestUpdatedAtMonotonicAdvance' -p 2 -count=1` | after `Store.Update`, `Get` returns `UpdatedAt == nil` | PASS | Given a stored row; When `Update` with a config whose `UpdatedAt` is a STALE caller value; Then the row carries a fresh UTC stamp (≥ call-start, caller value discarded). When `SetEnabled(id,false)`; Then stamp advances again. Second edit ≠ first (`!first.Equal(*second)`), never decreasing |
| T3 | UpdateLastRun must NOT bump | Test: `updated_at_test.go` (plus code comment at :284 explaining the non-edit ruling) | `go test ./internal/scheduler/ -run 'TestUpdatedAtMonotonicAdvance' -p 2 -count=1` (UpdateLastRun arm) | n/a — anti-bump guard, expected green after T2 | PASS | Given a row edited once (stamp S); When `UpdateLastRun(id, t, nil)`; Then `Get` still shows `UpdatedAt == S` exactly (`S.Equal(*got)`), LastRunAt/RunCount changed |
| T4 | Absence pin + package regression | Test: `updated_at_test.go` (`TestNoExpectedUpdatedAtYet` grep-free variant: assert `Update` twice then decode `Export()` JSON has `"updated_at"` inside the job object) | `go test ./internal/scheduler/ -count=1 -p 2 && grep -rc 'expectedUpdatedAt' --include='*.go' internal cmd \| grep -v ':0' \|\| true` | n/a | PASS; grep reports no non-test Go file containing `expectedUpdatedAt` | Given a never-edited row; When `Export()`; Then the job's JSON object has NO `updated_at` key (omitempty proof); Given an edited row; Then exactly one key |

**TDD expansions:**

T2 worked cycle:
1. Write `TestUpdatedAtMonotonicAdvance` in a temp-dir store
   (`dir := t.TempDir(); st, err := NewStore(dir)` — persistence_test.go:22
   shows the jobs.json path join; build the same way):

```go
func TestUpdatedAtMonotonicAdvance(t *testing.T) {
    st, err := NewStore(t.TempDir())
    if err != nil { t.Fatal(err) }
    cfg := JobConfig{ID: "job-u", Name: "u", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}
    if err := st.Add(cfg); err != nil { t.Fatal(err) }
    got, _ := st.Get("job-u")
    if got.UpdatedAt != nil { t.Fatal("Add must leave UpdatedAt nil") }
    cfg.Enabled = true
    if err := st.Update(cfg); err != nil { t.Fatal(err) }
    first := mustUpdatedAt(t, st, "job-u")
    if err := st.SetEnabled("job-u", false); err != nil { t.Fatal(err) }
    second := mustUpdatedAt(t, st, "job-u")
    if second.Before(first) || first.Equal(second) {
        t.Fatalf("revision not strictly advancing: %v -> %v", first, second)
    }
    // caller-provided stale value is overwritten:
    stale := first.Add(-time.Hour)
    cfg.UpdatedAt = &stale
    if err := st.Update(cfg); err != nil { t.Fatal(err) }
    if third := mustUpdatedAt(t, st, "job-u"); third.Before(first) {
        t.Fatalf("caller stale UpdatedAt accepted: %v", third)
    }
}
```

   **Granularity note:** on platforms where consecutive `time.Now()` calls
   return equal values, `first.Equal(second)` can trip; the assertion above
   tolerates equal-but-not-decreasing between DISTINCT calls only if the
   values differ — implementers: if you observe a flake, do NOT weaken to
   `>=`: set sites take `time.Now().UTC()` and C3 compares equality, so the
   production guarantee needed is "a second edit produces a different, never
   older, stamp". Document the flake as a Discovered issue instead.
2. RED: `go test ./internal/scheduler/ -run TestUpdatedAtMonotonicAdvance -p 2 -count=1`
   → `UpdatedAt` nil after Update.
3. Implement: at persistence.go:250 and the row write in SetEnabled (:317),
   insert `now := time.Now().UTC(); job.UpdatedAt = &now` (Update) /
   `job.UpdatedAt = &now` (SetEnabled) BEFORE `s.jobs[...] = job`; in
   Add (:221-227) set `job.UpdatedAt = nil` before storing.
4. GREEN + `gofmt -l internal/scheduler`.

## Self-Verification Checklist

- [ ] All four rows implemented; Verify commands run, outputs in report
- [ ] `go test ./internal/scheduler/ -count=1 -p 2` package-wide green
      (incl. 05/01's timing_after_test.go)
- [ ] `git diff` shows NO changes to UpdateLastRun's stamping behavior and no
      `expectedUpdatedAt` identifier introduced anywhere
- [ ] Field placed inside JobConfig with tag exactly
      `json:"updated_at,omitempty"` and a one-line doc comment naming C3
- [ ] No persistence.go edits beyond the two/three set-site hunks
- [ ] No `git commit`/`git add` run

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** T1–T4 commands + package run tail
3. **Deviations:** none / list with rationale
4. **Discovered issues:** new problems found (empty allowed)

## Review Checklist (For Review Agent)

- [ ] C-05b exact: pointer type, omitempty tag, nil-on-create, overwrite-on-
      caller-value, UpdateLastRun untouched
- [ ] `StoreData.UpdatedAt` (file snapshot stamp) NOT conflated or removed
- [ ] Test proves monotonic advance AND stale-caller overwrite
- [ ] `grep -rn expectedUpdatedAt --include='*.go' internal` still zero
- [ ] jobs.go hunk sits after branch 01's fields, reverting nothing
- [ ] No C3 comparison logic (no `expected` parameter on any Store method)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Import (:355) deliberately carries the payload's `updated_at` verbatim —
  an imported row keeps its revision (Export→Import round-trip identity);
  regeneration there would silently invalidate branch 02 readers.
- If branch 01's wave has not yet committed its jobs.go changes, STOP and
  report BLOCKED with `git log --oneline -3 -- internal/scheduler/jobs.go`
  output — do not stack edits on an unreviewed foreign diff.
- When 03 later rewrites persistence.go internals, the set sites survive
  because they mutate the `JobConfig` value before the storage write — keep
  them at exactly that layer (the orchestrator re-checks this at 03 review).
