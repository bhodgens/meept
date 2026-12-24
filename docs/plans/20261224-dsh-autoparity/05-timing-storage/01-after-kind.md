# TimingAfter kind — Implementation Leaf (05/01)

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit — the orchestrator
> handles all git operations after review. Do NOT use read_file on existing
> source files — explore with search_files or terminal cat. After writing a
> file, do NOT read it back — write once and stop. Work ONLY on the files in
> your task list (`internal/scheduler/timing.go`, the two fold lines in
> `internal/scheduler/scheduler.go`, and the new test file
> `internal/scheduler/timing_after_test.go`). Do NOT touch
> `internal/tools/builtin/tool_schedule_create.go` (owned by branches
> 01/02/03; the `after` form is accepted automatically by ParseTiming and the
> tool description update is deferred to the branch integration commit).
> Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Add the `after` relative one-shot TimingKind end-to-end (parse,
  JSON wire, Validate, one-shot lifecycle folds) with in-package pin tests.
- **Dependencies:** none within this branch (runs first, group A).
- **Estimated Context:** ~55K
- **Budget:** wall [25m] | tool calls [60] | thinking [full]
- **Concurrency Group:** A

## Goal

Deliver contract C-05a: `TimingAfter TimingKind = "TimingAfter"` with JSON
wire form `"after"`. `ParseTiming("after 30m")` returns a spec whose `At` is
**committed at acceptance time** — `time.Now().UTC().Add(d)` — mirroring dsh's
"committed one-shot UTC target": the stored `At` stays authoritative through
restarts; re-registration never recomputes the offset. One-shot lifecycle
(horizon rejection, boot sweep, claim-before-deliver, `OneShotFiredAt`
stamping, RunNow re-runnability) reuses the TimingAt machinery UNCHANGED —
this leaf only folds the kind predicate at every `TimingAt` equality site.

## Context

- Tech: Go, `internal/scheduler` package; cron engine `github.com/robfig/cron/v3`
  (go.mod:41; imported timing.go:15, scheduler.go:17).
- The timing layer (`TimingSpec`) is a semantic overlay on robfig/cron:
  persisted jobs keep the normalized cron `Schedule` string plus this spec
  for re-registration (timing.go:86-88 comment).
- One-shot `TimingAt` registers via `robfigAtSchedule` (timing.go:1191-1199)
  — a `cron.Schedule` firing at one instant; NOT a cron expression
  (`CronExpr` errors for it, timing.go:664-665). `every` uses the `@every`
  descriptor (timing.go:666). So `after` folds into the ONE-SHOT path, never
  the CronExpr path.
- Duration parsing for `every` is plain `time.ParseDuration`
  (`parseTimingEvery`, timing.go:237-249, at :241) — `after` reuses the same
  parser call so `'after 30m'`/`'after 2h'` accept exactly the `every` grammar.
- **Anchor corrections vs the brief:** the brief said consts "~lines 21-30" —
  actual const block is timing.go:25-31; `timingJSONKind` is :37 ✓;
  `timingKindFromJSON` :57 ✓; `MinTimingEverySeconds=60` :76 (brief said ~73);
  error vars :78-84 (brief said ~77-83); `TimingSpec` :89-96 ✓ (7 fields +
  close); `ParseTiming` :142-167 (brief said 141-170); `RegisterTiming` lives
  in **timing.go:1150**, not scheduler.go ✓ (production path is
  `RegisterTimingVia`/`registerTiming`, timing.go:1081/:1092); boot sweep is
  `sweepOneShotsAtBoot` at **timing.go:855** (called from scheduler.go:258),
  `fireOneShotOnce` at **timing.go:922** (brief pointed at scheduler.go —
  drift corrected). `OneShotFailed`/`OneShotFiredAt` fields: jobs.go:87-88 ✓
  (brief said ~78-90).

## Verified Anchors

- `internal/scheduler/timing.go:15` - `"github.com/robfig/cron/v3"` import
- `internal/scheduler/timing.go:25-31` - const block, five TimingKind values;
  `TimingAt TimingKind = "TimingOneShot"` at :29; NO TimingAfter today
  (grep-confirmed 2026-12-24)
- `internal/scheduler/timing.go:37-52` - `timingJSONKind` switch (add case here)
- `internal/scheduler/timing.go:57-71` - `timingKindFromJSON` switch (add case here)
- `internal/scheduler/timing.go:76` - `const MinTimingEverySeconds = 60`
- `internal/scheduler/timing.go:78-84` - `ErrInvalidRule`/`ErrInvalidTimeZone`/
  `ErrFrequencyTooHigh`/`ErrTimingUnsupported`
- `internal/scheduler/timing.go:89-96` - `TimingSpec` struct fields
  Kind/Time/TimeZone/Weekdays/At/Every/RRule (add `AfterSeconds` after `Every`)
- `internal/scheduler/timing.go:103-113` / `:116-132` - MarshalJSON/UnmarshalJSON
  (wire kind flows through the two kind maps; no direct edit needed)
- `internal/scheduler/timing.go:142-167` - `ParseTiming`: rrule prefix :151,
  token dispatch `case "at"` :160-61, `case "every"` :162-63, default ⇒
  `ErrTimingUnsupported` :165
- `internal/scheduler/timing.go:221-234` - `parseTimingAt` (`at <RFC3339>`
  → `TimingSpec{Kind: TimingAt, At: &at}` at :229) — the shape
  `parseTimingAfter` must produce
- `internal/scheduler/timing.go:237-249` - `parseTimingEvery`; duration parser
  `time.ParseDuration` at :241 (same parser 'after' consumes)
- `internal/scheduler/timing.go:425-474` - `Validate()` switch; `case TimingAt`
  :457-459 (`At == nil` ⇒ ErrInvalidRule), `case TimingEvery` :461-467
- `internal/scheduler/timing.go:651-709` - `CronExpr()`; `case TimingAt:
  return "", ErrInvalidRule "at has no cron expression (one-shot)"` :664-665
- `internal/scheduler/timing.go:711+` - `NextOccurrence`; `case TimingAt` at
  ~:753 (past ⇒ zero, ok=false) — fold TimingAfter in
- `internal/scheduler/timing.go:819-823` - `effectiveOneShotWindow` (config
  `[scheduler] one_shot_window`; internal/config/schema_scheduler.go:26,
  DefaultOneShotWindow 2h :11)
- `internal/scheduler/timing.go:826-838` - `validateOneShotHorizon`; kind
  guard `spec.Kind != TimingAt` :830 — fold site 1
- `internal/scheduler/timing.go:855-912` - `sweepOneShotsAtBoot`; row filter
  `cfg.Timing.Kind != TimingAt` :861 — fold site 2; boot call from
  scheduler.go:258 comment block :253-258 "One-shot (TimingAt) boot recovery"
- `internal/scheduler/timing.go:922+` - `fireOneShotOnce` (single
  claim-before-deliver path)
- `internal/scheduler/timing.go:1092-1145` - `registerTiming` (scheduler-backed
  production path); `if cfg.Timing.Kind == TimingAt` :1100 — fold site 3
- `internal/scheduler/timing.go:1150-1188` - exported `RegisterTiming`;
  `if cfg.Timing.Kind == TimingAt` :1158 — fold site 4
- `internal/scheduler/scheduler.go:465` - `isTimingAtOneShot :=
  jobCfg.Timing != nil && jobCfg.Timing.Kind == TimingAt` (RunNow S5 path
  :481-486) — fold site 5
- `internal/scheduler/scheduler.go:944` - `cfg.Timing.Kind == TimingAt &&
  cfg.OneShotFailed` (re-register skip) — fold site 6
- `internal/scheduler/jobs.go:87-88` - `OneShotFailed bool` / `OneShotFiredAt
  *time.Time` json tags `one_shot_failed` / `one_shot_fired_at`
- `internal/scheduler/oneshot_recovery_pins_test.go` - lifecycle pin suite
  (must stay green UNMODIFIED)
- `internal/scheduler/timing_json_contract_test.go:48` - legacy capitalized
  wire values still load (extend pattern for "TimingAfter" legacy alias)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/scheduler/timing.go
const TimingAfter TimingKind = "TimingAfter"        // JSON wire: "after"
type TimingSpec struct { /* existing 7 fields */
    AfterSeconds int `json:"after_seconds,omitempty"` // >= 1 (after)
}
func parseTimingAfter(fields []string) (*TimingSpec, error) // "after <duration>"
func isOneShotKind(k TimingKind) bool                        // TimingAt || TimingAfter
```

Behavior contract (consumed by branch 02's create path and the boot sweep):
a spec parsed from `"after 30m"` has `Kind==TimingAfter`,
`AfterSeconds==1800`, `At` non-nil = acceptance-time UTC now + 30m.
`timingJSONKind(TimingAfter)` == `"after"`; `timingKindFromJSON("after")`
and `("TimingAfter")` both round-trip. All existing one-shot helpers
(`validateOneShotHorizon`, `sweepOneShotsAtBoot`, `registerTiming`,
`fireOneShotOnce`, RunNow S5, re-register skip) treat TimingAfter exactly
like TimingAt.

### What This Leaf Consumes

- None (this leaf runs first in the branch).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Kind consts + both wire maps | Modify: `internal/scheduler/timing.go:25-31,:37-52,:57-71`; Test: `internal/scheduler/timing_after_test.go` | `go test ./internal/scheduler/ -run 'TestTimingAfterParseAndWire' -p 2 -count=1` | compile error: `undefined: TimingAfter` | PASS | Given the const maps; When marshaling a TimingAfter spec; Then `"kind":"after"` on the wire and `{"kind":"after",...}` (and legacy `"TimingAfter"`) unmarshal back to TimingAfter |
| T2 | `AfterSeconds` field + `parseTimingAfter` + ParseTiming dispatch + Validate | Modify: `timing.go:89-96` (field), `:142-167` (dispatch case), new func after `parseTimingAt` (~:234), `Validate` case (:425 switch); Test: `timing_after_test.go` | `go test ./internal/scheduler/ -run 'TestTimingAfterParseAndWire|TestTimingAfterValidate' -p 2 -count=1` | `ParseTiming("after 30m")` returns `ErrTimingUnsupported` (default case :165) | PASS | Given `"after 2h"`; When ParseTiming; Then Kind=TimingAfter, AfterSeconds=7200, At≈now(UTC)+2h (±1s slack in test), Validate nil. Given `"after 0"` or `"after -5m"` or `"after"` (no arg) ⇒ `ErrInvalidRule`; Given `AfterSeconds:0` hand-built + Validate ⇒ `ErrInvalidRule`; `AfterSeconds` must be ≥1 |
| T3 | One-shot fold: replace the six TimingAt equality sites with `isOneShotKind`, extend `CronExpr`/`NextOccurrence` one-shot cases | Modify: `timing.go:830,:861,:1100,:1158,:664,:~753`; `scheduler.go:465,:944`; Test: `timing_after_test.go` | `go test ./internal/scheduler/ -run 'TestTimingAfterOneShotLifecycleFold|TestTimingAfter' -p 2 -count=1 && go test ./internal/scheduler/ -run 'TestOneShot' -p 2 -count=1` | a TimingAfter row is skipped by `sweepOneShotsAtBoot` (:861) and `registerTiming` takes the cron-expression path ⇒ `CronExpr` ErrInvalidRule | PASS incl. `oneshot_recovery_pins_test.go` green | Given a persisted `Kind:TimingAfter, At:due-10m, Enabled, not fired` row + a scheduler started (short window config); When boot sweep runs; Then it fires via `fireOneShotOnce` exactly like TimingAt (stamp `OneShotFiredAt`, prune). Given `At:due-3h`, window 2h ⇒ marked `OneShotFailed`. Given `CronExpr()` on TimingAfter ⇒ `ErrInvalidRule` ("has no cron expression (one-shot)") |
| T4 | Committed-target authority test | Test: `timing_after_test.go` | `go test ./internal/scheduler/ -run 'TestTimingAfterCommittedTarget' -p 2 -count=1` | n/a (behavior pin, green immediately after T2/T3) | PASS | Given `ParseTiming("after 1h")` at T0; When the spec is marshaled to JSON, unmarshaled in a new process-state, and `NextOccurrence(T0+30m)`; Then the target equals the ORIGINAL committed `At` (T0+1h ± wire rounding), NOT a recomputed now+1h; round-trip preserves `AfterSeconds` and `At` byte-exact (RFC3339 time) |

**TDD expansions (canonical per row; write the whole test file in T1 and
extend it, running RED after each task):**

T2 worked cycle:
1. Add to `timing_after_test.go`:

```go
func TestTimingAfterParseAndWire(t *testing.T) {
    before := time.Now().UTC()
    spec, err := ParseTiming("after 30m")
    if err != nil { t.Fatalf("ParseTiming: %v", err) }
    if spec.Kind != TimingAfter { t.Errorf("kind = %q", spec.Kind) }
    if spec.AfterSeconds != 1800 { t.Errorf("after_seconds = %d", spec.AfterSeconds) }
    if spec.At == nil || spec.At.Before(before.Add(time.Second)) ||
        spec.At.After(before.Add(31*time.Minute)) {
        t.Errorf("committed At = %v, want ~now+30m", spec.At)
    }
    raw, _ := json.Marshal(spec)
    if !strings.Contains(string(raw), `"kind":"after"`) { t.Errorf("wire: %s", raw) }
    var back TimingSpec
    if err := json.Unmarshal([]byte(`{"kind":"after","after_seconds":60}`), &back); err != nil {
        t.Fatalf("legacy/after unmarshal: %v", err)
    }
    if back.Kind != TimingAfter { t.Errorf("fromJSON kind = %q", back.Kind) }
}
```

2. Verify failure: `go test ./internal/scheduler/ -run TestTimingAfterParseAndWire -p 2 -count=1`
   Expected: FAIL/compile — `undefined: TimingAfter`.
3. Implement: const, map cases, struct field, `parseTimingAfter`
   (parse with `time.ParseDuration` like parseTimingEvery:241, d must be
   `>= time.Second`; set `At = ptr(time.Now().UTC().Add(d))`,
   `AfterSeconds = int(d / time.Second)`), ParseTiming `case "after"`,
   Validate `case TimingAfter` (requires `At != nil` and
   `AfterSeconds >= 1`).
4. Verify pass, then `gofmt -l internal/scheduler`.

T3 fold inventory (exhaustive; `grep -n 'TimingAt' internal/scheduler/*.go
| grep -v _test` must show TimingAt ONLY inside `isOneShotKind` and switch
`case TimingAt:` arms co-located with TimingAfter after this task):
1. `validateOneShotHorizon` timing.go:830 — `!isOneShotKind(spec.Kind)` return.
2. `sweepOneShotsAtBoot` timing.go:861 — `!isOneShotKind(cfg.Timing.Kind)`.
3. `registerTiming` timing.go:1100 — `isOneShotKind(cfg.Timing.Kind)`.
4. `RegisterTiming` timing.go:1158 — same.
5. `scheduler.go:465` — `isOneShotKind(jobCfg.Timing.Kind)` (rename local var
   to `isOneShotJob` if you touch the line — keep the RunNow behavior pin
   `TestRunNowStampsOneShotFiredAtBootSweepSkips` green).
6. `scheduler.go:944` — `isOneShotKind(cfg.Timing.Kind) && cfg.OneShotFailed`.
Also: `CronExpr` :664 add `case TimingAfter:` beside `TimingAt` (same error);
`NextOccurrence` TimingAt arm (~:753) add `case TimingAfter:` (same
past⇒zero semantics); doc comment on ParseTiming (:135 supported-forms list)
gains `after <Go duration>`.

## Self-Verification Checklist

- [ ] All four task rows implemented; every Verify command run, output pasted in report
- [ ] `go test ./internal/scheduler/ -count=1 -p 2` fully green (package-wide regression)
- [ ] `grep -rn 'Kind == TimingAt\|Kind != TimingAt' internal/scheduler/*.go` (non-test) returns zero hits
- [ ] Wire contract: `{"kind":"after","after_seconds":1800,"at":"..."}` is the stored shape; legacy `"TimingAfter"` accepted (timingKindFromJSON alias pair, mirroring the :59-68 pattern)
- [ ] No edits outside timing.go / scheduler.go (:465,:944 + fold-driven comments) / timing_after_test.go
- [ ] No `git commit`/`git add` run

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** the four Verify commands + package-wide
   `go test ./internal/scheduler/ -count=1 -p 2` tail
3. **Deviations:** none / list with rationale
4. **Discovered issues:** new problems found (empty section allowed)

## Review Checklist (For Review Agent)

- [ ] C-05a exact: const value `"TimingAfter"`, wire `"after"`, struct tag
      `json:"after_seconds,omitempty"`, At committed at parse time (not at
      register time)
- [ ] All six fold sites folded; `validateOneShotHorizon` still rejects
      beyond-window AND honors the overdue-allowed posture for both one-shot kinds
- [ ] `TestTimingAfterCommittedTarget` proves restart authority of `At`
- [ ] `oneshot_recovery_pins_test.go` and `timing_json_contract_test.go`
      green UNMODIFIED (`git diff --stat` shows them absent)
- [ ] No tool description edits; no persistence.go edits (02/03 territory)
- [ ] No debug artifacts; gofmt clean

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do not relax `validateOneShotHorizon`: an `after` beyond the window is
  rejected at schedule time by design ("one-shot is a near-term trigger",
  timing.go:1101-1105 comment). `after 3h` with default 2h window ⇒ the
  horizon error, not a different kind — the error text already names the
  window; keep it kind-agnostic.
- `AfterSeconds` is `int` seconds (dsh pin), so sub-second durations like
  `after 500ms` fail Validate's ≥1 rule — matches parseTimingEvery's
  positive-duration floor plus MinTimingEverySeconds applies ONLY to
  `every`, NOT to `after` (one-shot, no recurrence floor).
- MarshalJSON/UnmarshalJSON (:103/:116) route kind through the maps, so the
  `after_seconds` field rides the struct tags automatically — verify the
  round-trip test asserts BOTH `at` and `after_seconds` survive.
- The existing comment "The five semantic timing kinds (L1 contract)" at
  :22-24 must say six; wire-shape comment lists update in the same hunk.
