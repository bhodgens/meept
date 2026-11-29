# F7 — internal/agent misc fixes (M6 relay typing, L2 scan cost, L3 side-send scope)

Fix-wave lane F7. Base HEAD at start: 70c79cff (tree moved under the lane
via sibling commits; all three fixes re-verified at final HEAD). Branch:
main (fix commits ARE the merge; no side branch invented).

## Commits (concern-split, all gates green at commit time)

1. **48a70ae2d** — M6/A-4: relay prefix-match dead in production.
   - `internal/agent/relay_error_1126.go`: relayCause's context-too-small
     arm switched `strings.HasPrefix` -> `strings.Contains` on
     `llm.ErrContextTooSmall.Error()`. Every production producer of a
     failed task's relayed result wraps the verdict first (components.go
     "agent execution failed: %w", tactical.go "step X has validation
     error:" / "reviewer error: ", planner "planning failed:"), so the
     prefix match never fired on real relay text. Producer grep verified
     no legitimate non-context-too-small embedding of the sentinel.
   - Pin: `TestRelayCauseRestoresWrappedProductionShape`
     (bughunt_1126_relay_errortyping_test.go) — all four REAL wrapped
     producer shapes restore the typed verdict with parsed
     provider/model/est_input/context_limit and yield
     ErrSentenceContextTooSmall through the full RelayError wrapper.
   - Non-vacuity: revert-to-HasPrefix probe failed the pin on all four
     shapes; file restored byte-identical.

2. **a5598f300** — L2/A-6: per-turn interview scan cost.
   - `internal/agent/planner_interview.go`: the waiter-miss cold scan is
     gated on `coldInterviewArmed` — a process-local `atomic.Int64`
     counting interview blocks this process PERSISTED (armed in
     StoreInterviewState on successful write, disarmed in
     ClearInterviewState on successful delete; counter-not-bool so two
     concurrent interviews stay armed until both resolve; clamped against
     double-clear going negative). At zero the scan cannot match and the
     ordinary chat turn pays zero store traffic. `coldInterviewClaims`
     entries are deleted at cold delivery (pruning leg).
   - Documented trade: a daemon restart clears the counter, so a user's
     FIRST answer to an interview armed BEFORE the restart falls through
     as an ordinary turn (the L8 watchdog window still catches the task;
     interviews armed after boot keep the full cold recovery). This is
     the gate the fix shape itself specified (armed flag / boot-built set
     — both share the restart window; the counter is the smaller diff).
   - `internal/task/store.go`: `NewStoreFromDB` extracted; `NewStore`
     now delegates to it (ping + pool sizing + migrate + step store
     moved whole, ownership via nil-out in a deferred close). This is
     NOT test-only wiring: it is the production construction path, and
     the deadcode gate passes with a production caller.
   - Pins (planner_interview_scangate_test.go): store traffic counted at
     the SQL DRIVER level (wrapping driver over production
     modernc sqlite; StrategicPlanner holds a concrete *task.Store so a
     struct double cannot intercept). Five pins: 0 SELECTs per
     no-interview turn, armed interview still scans (L8 recovery intact),
     scan-free turns after hot resolution, claim pruning, concurrent
     counter arithmetic (2 -> 1 -> 0).
   - Non-vacuity: gate-check deletion probe failed the steady-state pin
     at 10 tasks-table SELECTs per 5 turns; file restored byte-identical.

3. **e35b4b298** — L3/A-7: adjudication side-send missing session scope.
   - `internal/agent/intent_analyzer.go`: adjudicateApproval builds its
     chat options through `resolveCallScope(ctx, ia.scopeProvider, ...)`
     exactly like the primary call (:294), preserving WithMaxTokens(64)/
     WithTemperature(0.0)/noThinkingOpt() and the bounded best-effort
     posture (chatWithFailover stays deliberately bypassed — a best-
     effort lane must not record alias failures).
   - Pin (adjudication_scope_test.go): one httptest harness records BOTH
     the ${session_id} scope header and the request slot — primary and
     adjudication asserted on the same wire. Threaded scope lands the
     SAME session id on both calls; unscoped sends no header on either
     (no placeholder id invented).
   - Non-vacuity: revert-to-unscooped probe failed with an empty
     adjudication header; file restored byte-identical.

## Verification (run at final HEAD, not inherited from fixers)

- `go build ./...` — OK
- `go test -count=1 ./internal/agent/` — ok (108s, 0 FAIL)
- `go test -count=1 ./internal/task/` — ok
- `make agents-check` — OK
- gofmt clean on all touched files
- Each commit passed the full 22-gate pre-commit chain (no --no-verify;
  two hook-driven fixes applied in-band: deadcode gate -> NewStoreFromDB
  gained the production caller; ignored-error gate -> explicit Close
  error handling).

## Shared-tree notes / disclosures

- Sibling lanes were live throughout (F1 plan/dispatcher H1/M1/L4, F2
  fence H2/H3, mutexio M8, L-lane docs). Three commits from this lane
  hit sibling index.lock contention mid-hook-chain; each was retried
  after BOTH the sibling process exited and the lock cleared (never
  forced). One sibling build break (in-flight feature commit) transiently
  broke `go test ./internal/agent/` compile twice; re-verified green
  after each landed.
- `git status` for all owned paths is clean at final HEAD.
- The L2 gate's restart-window trade is a deliberate behavior boundary
  (first-answer-after-restart recovery weakens); surfaced here rather
  than buried — the L8 stale-fallthrough watchdog semantics remain the
  backstop for orphaned interviews.

## Not done / out of scope

- A-6's alternative "boot-built task-id set" fix shape was not chosen:
  it needs a startup hook into every planner construction site (daemon
  wiring, outside this lane's owned files) for the same restart-window
  trade the armed counter gives with none of the wiring.
- No new unit-test-file policy: the three new pin files extend existing
  in-package fix-pin files (bughunt_1126_*, planner_interview_*) or pin
  an existing feature seam (adjudication), matching the established
  fix-wave pin convention in this repo.
