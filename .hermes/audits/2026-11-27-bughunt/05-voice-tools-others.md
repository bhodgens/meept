# 05 — voice/signalleg/telnyx, tools/scheduler/employee/task, memory/metrics/plan, sms/contact

Read-only regression audit of `944b0f48..70c79cff` (HEAD `70c79cff`). Scope and
regression classes per the dispatch. Every finding is grep-verified at HEAD
`file:line`; findings marked **[probe]** were additionally reproduced with a
throwaway same-package test that was deleted afterwards (tree left clean —
`git status --short` on every touched package shows no probe residue).

Severity: HIGH = live functional break on a documented path; MED = incomplete
fix / wrong-by-construction on a reachable path; LOW = leak / perf / cosmetic
/ dead-code with a misleading contract.

---

## Findings

### T-1 — HIGH — Re-hired employee is permanently marked retired; every round is skipped as "retired mid-flight"

- **File:** `internal/employee/manager.go:1104-1111` (`clearRetired`), `:1668`
  (`markRetired` in `retireEmployee`), `:1670` (the only `clearRetired`
  call), `:1451-1585` (`Hire` — never touches the marker), `:2013-2028`
  (the skip in `triggerViaGoalLoop`).
- **Introducing commit:** `ddbea3bc` (M15 bound retire invoke-mutex drain).
- **Evidence:**
  ```go
  // manager.go:1104
  // clearRetired drops the retirement marker (same-id re-hire: a fresh bot
  // must not inherit the old bot's fail-closed retirement race flag).
  func (m *Manager) clearRetired(id string) { ... }
  ```
  `grep -n "clearRetired\|markRetired" internal/employee/*.go` → `clearRetired`
  is called ONLY at `:1670` (the `DeleteBot` failure branch). `Hire` has no
  call. `retireEmployee` is the ONLY other caller path and it only SETS the
  marker (`:1668`). The marker is a process-lifetime `map[string]struct{}`
  with no other deletion site.
- **Why:** `manager_test.go:418-430` ("Re-hire of the retired id must
  succeed") and the `clearRetired` doc comment both promise same-id re-hire
  is a supported path. After `Retire(id)` then `Hire(id)`, `isRetired(id)`
  is still `true`, so `triggerViaGoalLoop` hits the M15 fail-closed branch
  at `:2013` and returns `Status:"skipped",
  SkipReason:"employee retired mid-flight"` for EVERY subsequent round
  (cron, webhook, goal driver, manual Trigger) until the daemon restarts.
  The re-hired employee is silently dead.
- **[probe] Reproduced end-to-end** (`Hire → Retire → Hire → RegisterGoalLoop
  → Trigger`): `Trigger result=... Status:skipped SkipReason:employee
  retired mid-flight err=<nil>`. Also confirmed `isRetired` reads `true`
  after the second `Hire`.
- **Fix shape:** call `m.clearRetired(req.ID)` in `Hire` immediately after
  `botManager.CreateBot` succeeds (`:1539`) — the same point the hire is
  committed. Add a pin: `Hire→Retire→Hire→Trigger` must reach `Decide`
  (use the `newStubReflector` shape from `cron_lifecycle_pins_test.go`).

### T-2 — MED — Retire bound expires → a raced round still runs to completion against a deleted bot (the fail-closed check is at round ENTRY only)

- **File:** `internal/employee/manager.go:1062-1079` (`drainInvokeMutexBounded`),
  `:2013-2028` (skip check), `:2040-2048` (`loop.Decide(roundCtx, …)`).
- **Introducing commit:** `ddbea3bc`.
- **Evidence:** The M15 comment at `:1730-1735` says "when the bound expires
  it finishes on the drained mutex and fails closed against the deleted bot
  via the isRetired check in triggerViaGoalLoop". But that check runs
  BEFORE `invokeMu`'s critical section begins its work — a round that
  already passed `:2013` and is inside `Decide` when the retire lands is
  never re-checked; it executes against the deleted bot and reports
  `completed` exactly as before M15. The retire ctx cancel (`cancelRound`
  from M17's `stopOnShutdown`) is NOT fired by retire — only by `StopAll`.
- **Why:** the commit message's claim "the raced round fails CLOSED" is only
  true for rounds that have not yet entered the critical section. The
  bounded drain widens that window from "never" (the old unbounded `Lock()`
  meant retire waited for the round to END, so no round could race after
  delete) to "up to minutes".
- **Fix shape:** give `retireEmployee` a per-employee cancel (mirror the M17
  `roundCtx` fan-in: register `cancelRound` on the call state keyed by
  employee id, fire it from `retireEmployee` before `DeleteBot`), or
  re-check `isRetired` after `Decide` and coerce the result to
  `Status:"skipped"`.

### T-3 — LOW — `fin` latch TTL prune re-opens the F-2 `answered` leak for late webhooks

- **File:** `internal/voice/dial.go:1050-1085` (`finishCall` sweep),
  `:1022-1035` (`NotifyAnswered`).
- **Introducing commit:** `66c32b79` (A7-1 fin TTL).
- **Evidence:** `NotifyAnswered` guards with `if !d.fin[ccid] { d.answered[ccid]
  = true }` — the F-2 comment at `:1024-1026` says this exists so a
  post-`finishCall` marker "must not ... leak the entry for the ccid's whole
  daemon life". The A7-1 sweep deletes `fin[id]` after `finLatchRetention`
  (1h). A `call.answered` webhook arriving >1h after the call's terminal
  (Telnyx redelivery storms are explicitly anticipated — AGENTS.md
  "Deliberate redelivery-storm posture") now passes the guard, sets
  `answered[ccid]=true` with no timer and no future `finishCall` to delete
  it. Exactly the leak the guard documents, re-opened on a narrow window.
- **Fix shape:** prune `answered[id]` only, never `fin[id]` (the latch is a
  `bool` per ccid — a 1-byte-per-dial map is not the growth problem A7-1
  targeted), or key the prune on a "no late webhook can arrive" horizon
  that exceeds the 300s past-skew window comfortably and document it.

### T-4 — MED — SMS recipient allowlist fail-closed: consent replies (STOP/START/HELP/YES) are now silently refused for every unlisted sender

- **File:** `internal/telnyx/messaging.go:469-480` (`checkEgressGates`),
  `internal/daemon/sms_reply_glue.go:254-268` (`consentSend` →
  `SendSMS2`), `:132-170` (`consentStop`), `:175-205` (`consentStart`),
  `:220` (`consentHelp`).
- **Introducing commit:** `498be59d` (M14), fallout `6dea3054`.
- **Evidence:** `consentSend` uses the SAME hoisted client
  (`contact_wiring.go:256-266`, built with
  `WithAllowedNumbers(cfg.Voice.Messaging.AllowedNumbers)`). The allowlist
  is a static operator list; inbound STOP/START/HELP/YES senders are,
  by definition, arbitrary inbound numbers. Under M14, a STOP from a number
  not on the outbound allowlist sets `messaging_opt_out=true` (the column
  write succeeds) but the courtesy confirmation fails with
  `ErrRecipientNotAllowed` and logs `daemon: consent confirmation send
  failed` at WARN. For an unknown number the glue still tries (the
  "polite-unknown posture") and fails the same way. `docs/workflows/sms.md`
  §Consent semantics still states "the confirmation reply rides the
  documented TCPA exception (it deliberately bypasses the opt-out guard)" —
  true for the opt-out guard, now false for the allowlist.
- **Why:** the M14 commit message scoped the fallout to three TEST sites
  and explicitly said "internal/daemon callers unchanged"; the production
  consent path is the one caller that legitimately sends to numbers the
  operator cannot pre-list. For an existing deployment with
  `inbound_enabled=true` and an empty allowlist (the shipped default), M14
  turns the TCPA-required STOP acknowledgment off with no error surfaced
  beyond a WARN. This is "what the operator expects for an existing
  deployment with no allowlist" → no: the docs say sends are refused, but
  not that consent acknowledgments are.
- **Fix shape (pick one, document it):** (a) route `consentSend` through a
  client WITHOUT the recipient allowlist (opt-out consult still bypassed
  by design — the reply is solicited); (b) document the interplay in
  `sms.md` and emit a startup WARN when `inbound_enabled=true` and
  `allowed_numbers` is empty naming the consent consequence; (c) allowlist
  the inbound `from` dynamically for the one courtesy reply. (a) is the
  behavior-preserving choice.

### T-5 — MED — `group_by=agent` (L6) regresses to the temp-B-tree GROUP BY the L5 index was added to remove

- **File:** `internal/metrics/review_verdicts.go:437-455`
  (`reviewVerdictBreakdownSQL` agent branch), `:92` (index is
  `(reviewed_model_id, category, timestamp)`).
- **Introducing commit:** `df8ebf79` (L6) — the L5 index from `2c8dbc6f`
  covers `category` only.
- **Evidence [probe]:** `EXPLAIN QUERY PLAN` on the shared builder against
  the 20k-row `newPlanStore` fixture:
  ```
  dim=category  SEARCH ... USING INDEX idx_mrv_breakdown_window (...timestamp>?) | USE TEMP B-TREE FOR ORDER BY
  dim=agent     SEARCH ... USING INDEX idx_mrv_model_ts (...) | USE TEMP B-TREE FOR GROUP BY | USE TEMP B-TREE FOR ORDER BY
  ```
- **Why:** the L5 commit's own rationale ("append-only table that grows
  forever by design … paid a temp B-tree re-sort for the GROUP BY") applies
  verbatim to the agent dimension. The plan pin
  (`TestVR_BREAKDOWN_PLAN_1`) only exercises `"category"`.
- **Fix shape:** add `idx_mrv_breakdown_agent_window ON
  model_review_verdicts(reviewed_model_id, agent_id, timestamp) WHERE scope
  != 'workflow'` beside the L5 index and extend the plan pin to loop both
  dimensions.

### T-6 — LOW — `l1_compressed` rows are never evicted: the hard band has no "distilled → evictable" step

- **File:** `internal/memory/tierpolicy/engine.go:404-445` (hard band),
  `:524-542` (exclude filter), `internal/memory/distill_async.go:414-466`
  (`RowCompressedKey`).
- **Introducing commit:** `06f52948` (H7/A3-1).
- **Evidence:** `grep -rn "l1_compressed\|RowCompressedKey"` — the flag is
  written (`distill_async.go:462`) and read ONLY by `handleL1RowCompress`
  (`:417`) to suppress re-distillation. `planEvict` excludes same-pass
  compress targets (`engine.go:524-542`) and the comment says "Distilled
  rows (flagged by the worker) become evictable on a LATER pass" — but no
  candidate selector, state counter, or evict ranking ever reads the flag.
  `managerStates.TierStates` counts `stats.EpisodicCount` regardless of
  compression (`tiers_engine.go:286`).
- **Why (answers the dispatch question "can the store grow unbounded"):**
  Yes, within the hard band. After pass N compresses ids S (excluded from
  the same-pass evict), pass N+1 re-selects the SAME oldest-first S for
  compress (the worker suppresses — `status:"suppressed"`), excludes S
  again from evict, and the evict pool is the remainder. Compression never
  reduces `Items`, so the hard band stays hard; eviction still fires on the
  non-S remainder while S itself is never reclaimed. Not data loss — the
  opposite — but the band's "compress down to the evict threshold" promise
  is void and the compressed originals persist forever.
- **Fix shape:** in `planCompress`, skip `l1_compressed` rows (so S is not
  re-selected and the overage is spent on undistilled rows), and let
  `planEvict` rank compressed rows FIRST (they are the safe deletes — the
  claims exist). Add a pass pin: after a compress lands, the next hard-band
  pass evicts the flagged rows.

### T-7 — LOW — `Hire`-time hook rollback marks a never-lived employee "retired" via `rollbackHiredBot → retireEmployee`

- **File:** `internal/employee/manager.go:1583-1587` (`rollbackHiredBot`),
  `:1668`.
- **Introducing commit:** `ddbea3bc`.
- **Evidence:** `rollbackHiredBot` calls `retireEmployee(…, true)`, which
  now `markRetired(id)` at `:1668`. `manager_test.go:316-327` then
  re-hires the SAME id ("The id must be reusable: re-hire with a valid
  constitution") — that re-hire inherits the marker exactly as in T-1.
  The test only asserts `Hire` succeeds, not that the employee can run.
- **Fix shape:** same as T-1 (clear on Hire) covers this; or call
  `clearRetired` at the end of `rollbackHiredBot`.

### T-8 — LOW — `drainWebhookRounds` has zero production callers (L11 in-flight drain is test-only)

- **File:** `internal/employee/webhook_trigger.go:67-85`.
- **Introducing commit:** `bf66ed5c`.
- **Evidence:** `grep -rn "drainWebhookRounds" --include=*.go internal |
  grep -v _test` → only the definition and a comment. `StopAll`
  (`manager.go:1200-1240`) never waits on `gate.rounds`; shutdown relies
  solely on the shutdown-ctx cancel (which works — T-9 below is CLEAN).
  The commit message says "In-flight rounds tracked in a per-manager
  WaitGroup … drainWebhookRounds proves the pool empties after shutdown" —
  it proves it only in the test.
- **Fix shape:** either wire a bounded `drainWebhookRounds(5s)` into
  `StopAll` beside the cron drain, or drop the comment's "drain" claim.
  Low because the cancel path makes a leak impossible, only unobserved.

### T-9 — LOW — `webhookMaxInFlight` 503 is returned BEFORE the round is tracked, so the cap is honest, but a `Trigger` that returns `ErrEmployeeNotFound`/`paused` still consumes a slot for the duration of `GetBot`

- **File:** `internal/employee/webhook_trigger.go:164-195`.
- **Introducing commit:** `bf66ed5c`.
- **Evidence:** slot acquired at `:170`, `gate.rounds.Add(1)` at `:185`,
  both `defer`s at `:186-187` release under any exit including panic
  (`defer` runs on panic unwinding) — **the cap does NOT leak a slot on
  panic** (dispatch class (4): clean). The 503 is written straight to `w`
  at `:177` with `Retry-After` — **visible to the caller, not swallowed**
  (clean). Only residual: an immediate-fail `Trigger` still occupies the
  slot for microseconds. Not actionable.
- **Fix shape:** none; recorded to close dispatch class (4) with evidence.

### T-10 — LOW — `messageVerify` fallback: `Messaging.FutureSkewSeconds < 0` does NOT inherit `voice.future_skew_seconds` as the field doc promises

- **File:** `internal/daemon/voice_wiring.go:424-428`;
  `internal/config/schema.go:6434-6436`; `internal/voice/telnyx/signature.go:233-238`.
- **Introducing commit:** `f5688fe2`.
- **Evidence:** schema doc: "0/negative inherits voice.future_skew_seconds".
  Wiring: `if cfg.Messaging.FutureSkewSeconds != 0 { smsFutureSkew = … }`
  → a negative value OVERRIDES `smsFutureSkew` with a negative duration,
  and `VerifyOptions.maxFuture()` maps `<=0` to the 60s package default,
  not the voice value. So `voice.future_skew_seconds=120` +
  `messaging.future_skew_seconds=-1` yields 60s, not 120s.
- **Fix shape:** change the guard to `if cfg.Messaging.FutureSkewSeconds > 0`
  (the schema doc already describes that behavior).

### T-11 — LOW — Dead daemon-side M14 warning string still carries the pre-M14 "any E.164 number may be contacted" text

- **File:** `internal/daemon/messaging_arming.go:47` (`messagingUnrestrictedWarning`),
  `:61-74` (`warnIfMessagingUnrestricted`).
- **Introducing commit:** `498be59d` / `6dea3054` (left stale).
- **Evidence:** `grep -rn "warnIfMessagingUnrestricted\|messagingUnrestrictedWarning"
  --include=*.go internal | grep -v messaging_arming.go` → no callers.
  The live construction warning (`telnyx.NoRecipientAllowlistWarning`,
  `messaging.go:94`) WAS updated. Not live, but `sms.md:60-62` says "the
  arming path logs a single startup warning (`messagingUnrestrictedWarning`,
  internal/daemon/messaging_arming.go)" — a doc pointer to dead code with
  inverted text.
- **Fix shape:** delete the dead function + constant and fix the doc
  pointer, or re-wire it with the corrected text.

---

## Regression-class answers that came back CLEAN (with evidence)

- **C1 — voice teardown off the dispatch loop:** `voicechild/child.go:547-559`
  `handleEnd` → `dropPipeline` (map-delete under `pipelineMu`, `:204-213`)
  then `closePipelineAsync` (`:372-380`). Nothing in `handleLine`
  (`:447-483`) calls `pipeline.close` synchronously; the only other
  `close` site is the socket-exit sweep (`:315-350`) which fans out
  goroutines under one 6s grace. **Pinned by grep:** `grep -n "p.close("
  internal/voicechild/*.go` → 3 sites, all async or sweep.
- **C1 — write serialization:** `socket.go:374-398` `writeChild` holds
  `writeMu` across `SetWriteDeadline` → `conn.Write` → `SetWriteDeadline({})`.
  `Send` (`:347-357`) and `SendRaw` (`:410-434`) both funnel through it;
  `grep -n "conn.Write" internal/voice/socket.go` shows no other text-socket
  writer (lines 552/598 are PCM `AudioPair` paths, separate conns).
- **C1 — monotonic barge clock:** every `audioLastAct` / `drainArmedAtNano`
  producer now stamps `s.gate.TouchNano()` (`localsplice.go:748, 877, 910,
  993, 1313, 1417`); the consumers `Bump` (`:1139, :1188`) compare against
  `clockNano()`. A wall step cannot mis-decide the 250ms window (pin
  `TestGateTouchWallStepKeepsResidue` green). `TailActive`/`TailAge`
  (`:1458-1520`) still read via `time.Since(time.Unix(0, last))` — that is
  a wall-vs-anchored-mono comparison, but it only affects the link
  coordinator's margin REARM (`link.go:1035`), where a wall step makes the
  rearm fire one margin early or late once; the floor release itself is
  audio-gated by `audioPending==0` too. Not a regression (pre-window).
- **C1 — resampler tail:** `[probe]` with the real inbound geometry
  (48k→16k, 320-sample reads): `out=106 stranded_rem=4 bytes`, next write
  `out=107 stranded_rem=2`. Only a sub-output-sample remainder strands at
  EOF (1-2 input samples = 20-40µs), and it is consumed by the next
  write. The old per-chunk 2-sample LOSS is gone (`TestResamplerChunkTailCarry`
  byte-identical to single-Write). No final partial frame is dropped beyond
  the inherent <1 output sample.
- **C1 — supervisor never-drop split:** `supervisor.go:457-482`
  `SplitSentences` → `splitRunesCapped` per sentence, no 16-cap.
  `talkloop.go:1726-1768` emits every unit with `final: i == len-1`; a
  denied final after spoken sentences hits `flushTurnEnd` (`:1135-1152`).
  `TestSplitSentencesNeverDrop` + `TestTalkLoopSupervisorOnLongReplyNotTruncated`
  green.
- **C2 — shell wrap double-wrap / quoting:** `tool_cron_create.go:182-187`,
  `tool_schedule_create.go:213-218` wrap as `{Command:"/bin/sh", Args:["-c",
  command]}` — the user string rides as ONE argv element, so a line with
  both `'` and `"` is passed verbatim (no quoting layer). Double-wrap
  (`command` already `/bin/sh -c …`) yields `sh -c "/bin/sh -c …"`, which
  is valid and idempotent in effect. The M18 execution-time guard unwraps
  via `shellWrapperScript` (`jobs.go:135-145`) and classifies the user line;
  `[probe]` with the `workspace` preset: `"echo hello"` → no rule match
  (allowed), `"sh -c 'echo hi'"` → `ask`, `"curl … | sh"` → `ask` — i.e. a
  user who writes `bash -c …` inside a schedule line is asked, same as the
  interactive shell tool. Correct classification, not denied by the
  wrapper. **Note (pre-window, not a regression):** neither
  `schedule_create` nor `cron_create` ever had `SetFenceChecker` wired in
  production after `7897037b` removed per-tool fence wiring, and the central
  `FenceStage` switch (`pkg/security/permissions.go:700-760`) has cases for
  `shell_execute` and `job_start` but NOT `schedule_create`/`cron_create`
  (they map to `task_write`, `executor.go:374/584`). So the creation-time
  fence the commit message says is "preserved" is dead in prod; only the
  execution-time guard (nil fence in `components.go:5361` — `c.FenceChecker`
  passed as nil) runs, meaning path tokens are NOT fenced at all for
  scheduled jobs. Pre-existing; flagged for the owner.
- **C3 — file_delete negative fact:** `filesystem.go:855-866` emits
  `file_deleted`; `validator/filesystem.go:100-110` `validateFileDeleted`
  passes on `IsNotExist`, fails on `err==nil` ("file still exists"),
  surfaces other stat errors. A legit "file still exists" claim is
  correctly REJECTED (the tool also warns at `:862`). Emission is on the
  success path only — the error paths return before `os.Remove`. The
  `review_evidence_gate.go:55-64` `isFileToolEvidence` classifies by
  `Source` prefix `file_` (file_delete's source), so `file_deleted`
  evidence still satisfies the file-evidence gate — not broken by the
  type change.
- **C5 — GetBot not-found vs transient:** `cron_trigger.go:161-178`.
  `errors.Is(err, sql.ErrNoRows)` → gone path (DEBUG, no cleanup);
  anything else → `logCronTransientGetBot` WARN + return, touching NO
  claims/entries/dedupe (`:172-175`). Neither "retry forever" (next tick is
  the natural cron cadence; nothing loops) nor "drop not-found silently
  louder than before" — the not-found path is byte-identical to pre-fix.
- **C6 — retire mutex drain bound / map entry forever:** the invoke mutex
  is deleted from `invokeMuMap` under the guard (`:1732-1736`) BEFORE the
  bounded drain, so the map does not retain it; the orphaned `*sync.Mutex`
  is held only by the in-flight round and GC'd when it finishes. No
  permanent entry. (The behavior gap is T-2, not a leak.)
- **C7 — compress jobs row IDs:** `execute.go:140-146` copies
  `act.TargetIDs` into `MemoryIDs`; `handleL1Extract` routes on
  `len(MemoryIDs) > 0` BEFORE the `L0Path` check (`distill_async.go:260-275`),
  loads each by `GetByID`, skips `ErrNotFound`. No migration needed (the
  payload shape is new; day-file payloads marshal byte-identically via
  `omitempty`). No off-by-one: the IDs are the engine's own slice copy.
- **C8 — L6 migration:** `review_verdicts.go:112-116` ALTER with
  `duplicate column name` tolerance; fresh DB gets it from the DDL
  (`:77`). Legacy rows get `''` (NOT NULL DEFAULT ''), grouped — never
  dropped — in both `queryReviewVerdicts` (whitelist `"agent"`) and the
  breakdown (`GROUP BY reviewed_model_id, agent_id`). The single-dimension
  `GroupBy:"agent"` does NOT split per-model totals (it is its own
  grouping, not an added key). `is_final` predates the window
  (`git show 944b0f48:… | grep is_final` → present with DEFAULT 0), so
  the L7 `is_final = 1` filter is safe on legacy rows (pre-L7 rows with
  `is_final=0` for needs_info were already excluded by design).
  `llm_calls` lives in the same `metrics.db` (`store.go:262`), so the
  backfill subquery is valid. **Caveat:** `OpenReadOnly` (`usage.go:232-252`)
  never runs `initReviewVerdictSchema`, so a CLI reading a metrics.db
  written by a pre-L6 daemon that has not been reopened by a post-L6 daemon
  yet will fail the `agent_id` SELECT — narrow (daemon must have run once).
- **C8 — windowed index / final-cycle column:** covered above and by
  `TestVR_BREAKDOWN_PLAN_1/2` green.
- **C9 — atomic consent toggle:** `contact/store.go:272-296` is a single
  `UPDATE … WHERE phone = ?` (no transaction needed; SQLite autocommits
  the statement). Two concurrent toggles to the same state are both
  idempotent; to opposite states the last writer wins at row granularity,
  never a torn record. `grep` for other `contact` `Put` callers in prod →
  none (only tests), so no production writer can revert the flag today.
- **C10 — SMS allowlist fail-closed:** `checkEgressGates` refuses every
  recipient when `len(allowedNumbers)==0` with the distinct
  "allowlist unset (fail-closed)" text, before any POST
  (`TestTelnyxSMSOutboundUnsetConfigWarning` pins 0 POSTs). Production
  callers of `SendSMS2`: `sms_attempt.go:301` (contact chain — operator-
  listed recipients by design, correct to refuse) and `consentSend`
  (T-4). The voice `telnyx.Client` at `voice_wiring.go:396` never sends
  SMS. Startup warning text at the construction site is correct (T-11 is
  the dead twin).

---

## Files read

Voice/signalleg: `internal/voice/{barge_gate,socket,splice,localsplice,supervisor,talkloop,dial,voiceattempt,link}.go`,
`internal/voicechild/{child,open,pipeline}.go`, `internal/signalleg/{audio,leg}.go`,
`internal/voice/telnyx/signature.go`, `internal/daemon/voice_wiring.go` (releaseCall/Stop/verifiers),
`internal/daemon/voice_employee.go`, `voice_brief.go`, `brief_commitments.go`.
Tools/scheduler: `tool_cron_create.go`, `tool_schedule_create.go`, `tool_job_start.go`,
`schedule_register.go`, `internal/scheduler/jobs.go`, `internal/security/{shell_guard,shell_permissions,fence}.go`,
`pkg/security/permissions.go`, `internal/tools/builtin/filesystem.go`, `internal/validator/filesystem.go`,
`internal/agent/review_evidence_gate.go`, `internal/task/envelope_prose.go` (+ diff vs agent twin).
Employee: `manager.go` (Trigger/triggerViaGoalLoop/StopAll/retireEmployee/Hire), `cron_trigger.go`,
`webhook_trigger.go`, `goal_round_driver.go`, `goal_loop.go` (resume decode).
Memory: `distill_async.go`, `tierpolicy/engine.go`, `execute.go`, `scope_filter.go`, `daemon/tiers_engine.go`,
`components.go` (tier engine + workingStore wiring), `memory/episodic.go`.
Metrics: `review_verdicts.go`, `collector.go`, `store.go`, `usage.go`, `review_verdicts_plan_test.go`,
`review_verdicts_gate_test.go`, `comm/http/reviews_endpoint.go`, `agent/review_verdicts_producers.go`.
Plan: `manager.go` (sweep/RestoreMappings/failPlan), `store_sqlite.go`, `plan.go`, `store_check.go`.
SMS/contact: `internal/telnyx/messaging.go`, `sms_attempt.go`, `internal/contact/store.go`,
`internal/daemon/sms_reply_glue.go`, `contact_wiring.go`, `messaging_arming.go`, `docs/workflows/sms.md`,
`config/meept.json5` (messaging block), `internal/config/schema.go` (FutureSkew/Messaging).
Voice contract: `internal/voice/AGENTS.md` (dispatch-loop §400-420, release fan-out §423-470).

## Commits diffed

`66c32b79 4099bfc1 f5688fe2 bb8a5d1f f8c920eb a3d3f156 87ec9113 bf66ed5c f53c88f3
da22de23 ddbea3bc 888eaeee 06f52948 2c8dbc6f caf08ccd 169f1be0 df8ebf79 482d8849
e43a7cf3 6de8de53 68a8cc46 f8d44d51 c5d808c1 498be59d 6dea3054` (full
`git show` on the scoped paths), plus `7897037b` (historical, to date the
fence-wiring removal) and `5fd681f3` (brief_commitments A5-4, pre-window
context for the brief goroutine). Wave-level `--stat` over the whole window.

## Gates run (read-only, no edits committed)

- `go build` on all touched packages: exit 0.
- `go test -count=1 -race ./internal/signalleg/ -run 'TestResampler|TestEnd'` → ok.
- `go test -count=1 ./internal/voice/ -run 'TestGateTouch|TestSpliceTouch|TestTextServer|TestSplitSentences|TestTalkLoopSupervisor|TestDialerFin|TestDialProviderOutage|TestParseAllowed'` → ok.
- `go test -count=1 ./internal/metrics/ -run TestVR_` → ok.
- `go test -count=1 ./internal/employee/ -run 'TestWebhook|TestCron|TestStopAll|TestTrigger|TestRetire|TestGoalAuthority'` → ok.
- `go test ./internal/security/ -run 'TestPermissionTable|TestShellPermission|TestFence'` → ok.
- `[probe]` tests (all deleted after run; `git status --short` on each package clean):
  re-hire inherits retired marker (T-1, CONFIRMED end-to-end), resampler EOF tail
  (clean), permission-table classification of wrapped lines (clean), L6 agent
  breakdown plan (T-5 CONFIRMED).

## Not read / not done

- `go test -race` on the full `internal/voice` (93s) and `internal/employee`
  suites — only the scoped `-run` subsets above; no full-sweep gate claimed.
- `internal/tools/builtin/{office_*,plan_mode,goal_tools,mcp/*}` and the
  `internal/eval/hitl` changes in `4099bfc1` (outside the dispatched scope;
  the eval harness changes were read only as a diff for context, not audited).
- `internal/plan` quick_plan / ruling-B commits (`97f48d0f`, `713b26e4`, etc.)
  — only the four sweep/RestoreMappings fixes were in scope.
- No live daemon run; all `[probe]` reproductions are same-package unit
  probes against the real `Manager`/`Store` code paths with on-disk SQLite.
- The C2 note about the dead creation-time fence on `schedule_create`/
  `cron_create` is PRE-WINDOW (introduced by `7897037b`); it is reported as
  an observation because `bb8a5d1f`'s message asserts the fence is
  "preserved", which is false in production. Not counted as a window
  regression.
