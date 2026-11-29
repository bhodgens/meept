# F4 — internal/employee retire/re-hire lifecycle (H6 + M9 + T-7)

Lane: fix wave 2026-11-27, scope F4.
Commit: **503bb350** on main (`fix(employee): retire/re-hire lifecycle — clear
marker on Hire, post-Decide fail-closed re-check (bughunt H6/M9/T-7)`), parent
3f628d4f. Files: `internal/employee/manager.go`,
`internal/employee/retire_rehire_pins_test.go` (exactly the owned set; `git
show HEAD --name-only` verified).

## Fixes

### H6 / T-1 — re-hire inherits the retired marker (FIXED)
- `internal/employee/manager.go:1548` — added `m.clearRetired(req.ID)`
  immediately after `CreateBot` succeeds (the hire-commit point). `clearRetired`
  previously had zero callers on the success path, so Hire→Retire→Hire left
  `isRetired(id) == true` and every round was skipped as
  "employee retired mid-flight" until daemon restart.
- Placement note: NOT on the rollback path — `rollbackHiredBot` re-marks via
  `retireEmployee`, so a rolled-back hire stays flagged until a real re-hire.
- **Brief's hire-rollback→re-hire sub-question answered:** the brief's premise
  ("no marker was set if Hire fails after a marker would have been set, since
  markRetired only happens in Retire") was inaccurate for this code shape —
  Hire's post-insert rollback calls `retireEmployee(hard)`, which DOES
  `markRetired`. The single clear-on-Hire fix covers it; a corrected re-hire
  clears the marker and runs rounds.

### M9 / T-2 — raced round reports success against a deleted bot (FIXED)
- `internal/employee/manager.go:~2080` (in `triggerViaGoalLoop`) — added a
  post-Decide re-check: after `loop.Decide` returns and `skip` is nil, if
  `isRetired(id)` is now true, the result is coerced to `Status:"skipped",
  SkipReason:"employee retired mid-flight"` (same shape as the round-entry
  check) with the skipped-outcome metric and budget metric, and success is
  never published. Chose the re-check over per-employee cancel per the brief
  (smaller diff; the entry check already covers rounds before the mutex
  section).

### T-7 — hire-rollback marks a never-lived id retired (VERIFIED, COVERED)
- Confirmed at HEAD: `rollbackHiredBot` (manager.go:1594) →
  `retireEmployee(ctx, id, true)` → `markRetired(id)`. A hire that rolls back
  after `CreateBot` (constitution persist failure, goals failure) leaves the
  marker set on the never-lived id.
- Per the brief's fix shape ("same as T-1 covers this"), the H6 fix is the
  cleanup: a corrected re-hire clears the marker and the employee runs rounds.
  No stale bot is left (the sweep deletes the definition row — pinned by the
  existing `TestHirePostInsertFailureRollsBack` and re-asserted in the new
  pin); the only residue was the in-memory marker, now handled.

## Pins (internal/employee/retire_rehire_pins_test.go)

All three go through the production path: real `Manager` from
`newHirePersistenceManager`, real `Hire`/`Retire`/`Trigger`, real
`GoalLoop` via `RegisterGoalLoop`, `stubReflector`/`racingReflector` as the
llm.Chatter seam the production constructor accepts.

- `TestRehiredEmployeeRunsRounds` (H6): Hire→Retire→Hire→Trigger — asserts the
  marker is cleared and the round completes with the reflector actually
  invoked (not a skip receipt).
- `TestRetireFailsInFlightRoundClosedAfterDecide` (M9): a round demonstrably
  inside Decide's LLM call when Retire lands (bounded drain returns mid-round),
  then Decide finishes — asserts skipped/"employee retired mid-flight".
- `TestHireRollbackLeavesNoMarker` (T-7): a hire failing on an invalid declared
  goal spec rolls back, rows are gone, corrected re-hire runs rounds.

### Non-vacuity (revert probes, detached worktree at 437197b6)
- H6 probe (delete the `clearRetired` call): `TestRehiredEmployeeRunsRounds`
  FAIL ("re-hire must clear the retired marker") and
  `TestHireRollbackLeavesNoMarker` FAIL ("corrected re-hire after rollback
  still marked retired"). Restored → both pass.
- M9 probe (`if false && isRetired` around the post-Decide re-check):
  `TestRetireFailsInFlightRoundClosedAfterDecide` FAIL with
  `Status:completed` — the exact defect reproduced. Restored → passes.
- Probe worktree removed after verification.

## Gates

- `gofmt -l internal/employee/` — clean.
- `go test -count=1 ./internal/employee/` — green (36–38s):
  - at clean HEAD 437197b6 with the fixes (detached probe worktree), and
  - on the post-merge main tree (3f628d4f) before committing.
- All 22 pre-commit hooks passed at commit time (staged-bytes gate-snapshot
  mode). No `--no-verify`.

## Findings-verification vs the audit

Both H6 and M9 line references had drifted (audit named :1668/:2008/:2040;
HEAD had :1548/:2080 after intervening commits) — root causes confirmed
present at HEAD before fixing. T-7's mechanism confirmed exactly as audited.
No finding closed-by-evidence.

## Notes / hazards hit

- The tree was mid-sibling-merge (`fix/gh-186`, MERGE_HEAD live,
  `internal/agent/review_manager.go` UU with conflict markers) when I started —
  this breaks `go build ./internal/employee` transitively, so the gate was run
  in a detached probe worktree at the anchor SHA until the sibling resolved
  (~15:26 MST); gate then re-run green on the merged tree before commit.
- One irrelevant grep miss: the bughunt dir file is
  `05-voice-tools-others.md` under `.hermes/audits/2026-11-27-bughunt/`, not
  `2026-11-27-bughunt-05-voice-tools-others.md`.
- Pre-existing status noise NOT touched (sibling lanes' WIP in internal/agent,
  internal/daemon, internal/config, docs/workflows/sms.md, and the untracked
  bughunt audit files) — none of it is mine.
