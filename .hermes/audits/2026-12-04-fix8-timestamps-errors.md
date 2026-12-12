# FIXER 8 — timestamps + user-facing errors (scope D/F-5)

- Repo: /Users/caimlas/git/meept (branch main, SHARED tree)
- Audit verified at HEAD `14f755160` against `.hermes/audits/2026-12-04-bughunt-D-timestamps-persistence.md` before any edit; all six findings confirmed present at that HEAD.
- All commits explicit-path; `env -u GOWORK` not needed; no `--no-verify`; pre-commit passed on every commit (one transient GOCACHE corruption on /Volumes/tmp fixed by pointing GOCACHE at a fresh dir — not a code issue).

## Fixed (6)

### D-01 MED — effects_ledger fixed-width writers + open-time padding (commit `8fa18cda3`)
- `internal/effects/ledger_sqlite.go`: the three now-writers (`:126` Claim→claimed_at, `:170` recordReceipt→executed_at, `:213` complete→completed_at) converted from `time.RFC3339Nano` to `migrate.IsoTime` (fixed 30-char shape), mirroring the sms `StampTime` house pattern. The `:290` AT-RISK comment replaced with the resolved state.
- `NewSQLiteLedger` pads legacy rows at open via `migrate.BackfillFixedWidthTimestamps` on claimed_at/executed_at/completed_at — idempotent (NULL/''/already-padded/malformed skipped) and best-effort (warn, never bricks the open).
- Readers tolerant of both shapes: new `parseEffectStamp` (RFC3339Nano + RFC3339 fallback) used by `buildRecord`.
- Pins (`ledger_timeformat_pin_test.go`): ordering pin — a narrow-fraction (0.5s) and a wide-fraction (0.55s) same-second row reconcile CHRONOLOGICALLY after reopen; writer pin — fresh claim stored at exactly 30 chars; pad pin — legacy nano/whole-second rows padded preserving the instant, already-padded rows byte-unchanged; parse pin — every historical shape parses.
- **Red-proofed** (scratch module copy, writer reverted to RFC3339Nano + backfill disabled): all three pins fail (`ordering inverted: got [probe.wide, probe.narrow]`, `27 chars`, unpadded rows remain).

### D-02 MED — refusal branch in UserFacingError (commit `1a1c2eefa`)
- `internal/agent/errors_user.go`: added `ErrSentenceRefusal` ("the model declined this request; rephrase the ask or try a different model") + an `errors.As[*llm.RefusalError]` branch (before the quota lane), matching the other typed lanes' user-language shape. The relay path (`relayCause` → `RelayError{Text, Cause}` → `UserFacingError`) now renders the sentence instead of the raw `model refusal: provider=... source=... reason=...` machine verdict.
- Pins (`errors_user_test.go` `TestUserFacingError_Refusal`): typed, producer-wrapped, and relay-wrapped shapes all map to the sentence; asserts the RelayError prerequisite (`relayCause` restores the type through Unwrap); greps the copy for `provider=`/`model=`/`source=`/`reason=` leaks.
- Note: `internal/agent/loop.go` carries an uncommitted sibling-fixer's hunks in the shared tree — NOT touched, NOT committed by me.

### D-06 LOW — cluster claim timeout_at unified (commit `9ba2b640f`)
- `internal/queue/store_cluster_claim.go`: both `timeout_at` writers (`:93` ClaimNextClustered, `:127` HeartbeatClaim) converted from `time.RFC3339Nano` to `migrate.IsoTime` — one timestamp vocabulary per row across the claim path. No backfill: leases are short-lived and parsed via `parseLeaseStamp`, never compared lexically; consumers unchanged.
- Pins (`cluster_claim_timeformat_pin_test.go`): claim + heartbeat store 30-char stamps that still parse to a fresh lease; consumer contract accepts every legacy vocabulary + the fixed shape; garbage still fails closed.
- **Red-proofed** (scratch module copy, both writers reverted + import dropped): the width pin fails (`27 chars`).

### F-5 LOW — UpdateDesignation via nowRecency (commit `a83ae05d0`)
- `internal/session/store_sqlite.go` UpdateDesignation region ONLY: `time.Now().UTC().Format(time.RFC3339)` → `nowRecency()` (the sessions-table house writer, issue #173). Legacy second-precision designation rows untouched (no backfill; no ORDER BY consumer today — vocabulary unification).
- Pins (`designation_timeformat_pin_test.go`): both designation stamps store at 30 chars, stay RFC3339Nano-parseable, and re-designation preserves created_at while refreshing updated_at.
- **Red-proofed** (scratch module copy, writer reverted): pin fails (`20 chars`).

### D-03 LOW — employee_goals created_at fixed-width + gated backfill (commit `37fb8bc6a`)
- `internal/employee/goal.go`: Create writer (`:965`) → `goalTime` (migrate.IsoTimeLayout); `goalNullableTime` (retired_at/last_assessed) follows; `GoalStore.migrate` pads legacy whole-second created_at rows. The stale ":1520 no lexical ordering consumer" comment corrected — the three list queries (`selectByEmployee`/`selectActiveAll`/`selectActiveByEmployee`) DO `ORDER BY created_at`, so same-second goals tied into fetch order (#173 tie class). Readers via `parseGoalTime` (RFC3339Nano + RFC3339), tolerant of both shapes.
- **Gated backfill**: this is the only NEW backfill the wave adds; it is gated on `migrate.LegacyPaddingPending` so fresh installs and already-padded databases skip the full-table UPDATE (per D-04 instructions to gate only new backfills).
- Pins (`goal_timeformat_pin_test.go`): legacy identical-stamp rows pad to distinct 30-char stamps and ListActive orders chronologically (g1 0.1s before g2 0.9s, not fetch order); writer stores the exact fixed-width rendering and round-trips; parse pin over all shapes.
- **Red-proofed** (scratch module copy, writer reverted + backfill disabled): both behavior pins fail.
- Note: internal/employee is NOT in my stated ownership list but D-03 explicitly assigns this fix to me; edited only goal.go (+ new test file).

### D-05 LOW — decision_log pad claims offset rows (commit `315bbb201`)
- `internal/security/engine.go`: verified at HEAD — the pad WHERE required last char 'Z' and 20th char '.'/'Z', so offset-bearing legacy rows (pre-`e8f9c7453` PurgeOldEntries wrote `time.Now()` without `.UTC()`) were silently skipped and mis-windowed by the full UTC offset. Extended predicate claims `...TSS(.frac)?±HH:MM` rows (GLOB with 'T'-at-11 guard); the pad REWRITES them to true UTC (SQLite `strftime 'utc'`, a real instant conversion — verified for negative and +05:30 half-hour offsets) rendered in the same .mmm shape the DDL DEFAULT writes. Idempotency preserved (converted rows are canonical .mmm; malformed/non-T/canonical rows untouched).
- Pins (`decision_log_offset_pad_pin_test.go`): -07:00/+05:30/fractional-offset rows rewrite to their UTC .mmm instants through the real NewEngine open path; the 17:00Z Since window now includes the row stored as `10:00:00-07:00`; second reopen changes nothing; malformed rows byte-untouched.
- **Red-proofed** (scratch module copy, pad reverted to pre-D-05 shape): pins fail (`rows still unpadded, Since window missed the offset rows`).

## Verified / noted, not changed

### D-04 LOW — conditional #224 backfills: CONFIRMED at HEAD, left as-is per instructions
Verified: only the memory FTS ladder (`internal/memory/timeformat.go` `padTimestampsStep` with `Guard: migrate.LegacyPaddingPending`, wired in `ftstore.go:404`) uses the version-gated pattern. Unconditional open-time UPDATEs on every open: `internal/session/store_sqlite.go:279`, `internal/session/thread_migration.go:38`, `internal/sms/store.go:167/:173`, `internal/project/store.go:121/:127`, `internal/tools/builtin/change_journal.go:147`, `internal/agent/park_store_sqlite.go:317`, `internal/employee/enforcement.go:1981`. Correctness is fine (the predicate is idempotent; verified via migrate_test pins); the cost/consistency gap (full-table scan per store open forever) is real but migration-gating is a larger change — left as-is per instructions. The D-03 backfill I added is gated (above).

## Shared-tree notes
- Other fixers were actively committing during my run (B/C/H-wave commits landed between mine); every commit used explicit paths, and `git show --stat` verified each of my six commits contains exactly my files.
- One transient index.lock contention resolved by waiting (never removed another process's lock while its owner was live; removed only a stale one after verifying no git process held it).
- The pre-commit "Building staged packages" gate initially failed on a corrupted shared GOCACHE (`/Volumes/tmp/go-cache` missing entries — env issue, not code); worked around with a fresh `GOCACHE=/tmp/meept-gocache-f8`. Build+tests green from cold cache.

## Gates (final sweep, `-count=1`)
- `./internal/effects/` ok · `./internal/queue/` ok · `./internal/security/` ok · `./internal/migrate/` ok · `./internal/employee/` ok · `./internal/session/` ok (2.4s) · `./internal/agent/` ok (106s) **at my committed HEAD verified in a scratch module archive** (isolated from sibling worktrees; the pre-commit hook also built + tested green on every commit).
- Shared-tree caveat: the SAME `./internal/agent/` gate in the SHARED working tree times out (panic: test timed out after 10m; stuck `t.Parallel` in `backoff_integration_test.go:35 TestLLMCall_WithRateLimit` + sibling dirt — sibling fixers hold uncommitted hunks in `internal/agent/loop.go`, `registry.go`, `supervisor_judge.go`, etc. and landed #226 drain / GUI commits mid-run). Not caused by my change: my only agent files are errors_user.go + its test; the committed-tree run above passes with zero dirty siblings. Flagging for the orchestrator rather than attributing.

## Commits (6, explicit-path)
1. `8fa18cda3` fix(effects): D-01
2. `1a1c2eefa` fix(agent): D-02
3. `9ba2b640f` fix(queue): D-06
4. `a83ae05d0` fix(session): F-5
5. `37fb8bc6a` fix(employee): D-03
6. `315bbb201` fix(security): D-05

Counts: 6 fixed, 0 refuted (D-04 claim confirmed accurate; D-05 claim confirmed accurate; D-06/D-03/D-05 all verified at HEAD before editing).
