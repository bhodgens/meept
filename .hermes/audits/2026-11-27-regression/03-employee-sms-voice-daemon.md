# Regression review — employee/sms/voice/daemon/scheduler fix commits (wave 70c79cff..37e50f597)

Read-only review, 2026-11-27. Commits diffed in full; every claim grep/sed-verified against HEAD (main @ 37e50f597). Hardest scrutiny on 26c3f4853 (M10 consent-bypass go-live).

---

## Findings

### R3-1 — M10 go-live: consent path converts attacker-shaped inbound SMS into cap-budget-consuming outbound egress with no per-sender dedupe (HIGH)
**Introducing commit:** 26c3f4853. **Severity:** HIGH (go-live exposure, cost/DoS on the SMS channel).

The blast-radius enumeration is otherwise clean — `WithConsentReplyBypass` is plumbed in exactly one place (grep: `internal/daemon/contact_wiring.go:276`), `SendConsentReply` has exactly one production caller (`internal/daemon/sms_reply_glue.go:275`), `SendSMS2` callers are `sms_attempt.go:301` only and keep `checkEgressGates(to, false)` (messaging.go:617), and the allowlist skip is per-call, never per-client-wide. Caps are NOT skipped: `checkEgressGates` (messaging.go:496) consumes `perCallCount`/`perDayCount`/dayCounter identically on both paths (pinned by `TestM10BypassStillConsumesCapBudget`). Classification strictness is fine: STOP families are whole-message anchored regexes (internal/sms/reply.go:65-98), START/YES/HELP are exact-token maps after upper(trim) (reply.go:153-160) — "help" inside prose is `ReplyOther`, and the hook is inert on ReplyOther (sms_reply_glue.go:119-121). No 'help'-in-prose send.

The exposure is elsewhere — the interaction of three pre-existing shapes that M10 newly connects to real egress:

1. **Unknown senders have no STOP/START dedupe.** `consentStop` on `ErrUnknownContact` sends a confirmation and deliberately creates no record (sms_reply_glue.go:159-162); the dedupe fast-path (already-opted → send nothing) only exists for known contacts (sms_reply_glue.go:148-152). Only HELP has a throttle (`HelpThrottle`, sms_reply_glue.go:215-219). So EVERY STOP-shaped inbound from an unknown/unlisted number mints one outbound SMS — pre-M10 this send was refused at the allowlist gate before consuming anything ("a refused send consumes NO cap budget", messaging.go:610-613); post-M10 it is admitted and bills the cap.
2. **The cap budget is SHARED with the contact-chain send lane.** One client doubles as the consent sender and the `telnyx.SMSAttempt` sender (contact_wiring.go:256-296): a STOP flood drains `max_messages_per_call`/`max_messages_per_day` and starles legitimate chain sends on the same client.
3. **The shipped default is unlimited.** `MaxMessagesPerCall: 0, MaxMessagesPerDay: 0` = "both 0 = unlimited" (internal/config/schema.go:5481-5484); `checkEgressGates` enforces caps only `> 0` (messaging.go:520, 536-544), and arming only WARNS when neither allowlist nor caps exist (messaging_arming.go:52-66) — it does not refuse. Default posture after go-live: unbounded pay-per-send outbound volume driven by inbound message shape (bounded only by the attacker's willingness to pay for inbound texts; the webhook itself stays Ed25519-gated, internal/comm/http/messaging.go).

**Fix shape:** give STOP/START the same per-sender nonce-store bound HELP already has for unknown senders; and/or refuse to arm the bypass when `max_messages_per_day <= 0` (require a cap before TCPA-exception egress is possible); document the budget-sharing in sms.md.

### R3-2 — M9 post-Decide re-check misses the steer re-entry lane (MEDIUM)
**Introducing commit:** 503bb3506 (incomplete coverage). **Severity:** MEDIUM.

The re-check lives only in `triggerViaGoalLoop` (internal/employee/manager.go:2083-2096). All Trigger producers — webhook (webhook_trigger.go:190), cron (cron_trigger.go:192), scheduler jobs (scheduler_jobs.go:200), RPC handleTrigger (handler.go:468), goal driver — funnel through `Manager.Trigger` → `triggerViaGoalLoop`, so those lanes are covered. But `SteerEmployee` re-enters Decide through a SECOND path — `decideSteer` (park.go:685-693, called from manager.go:2188) — which holds the same invoke mutex, runs `loop.Decide`, and has NO `isRetired` re-check before or after. A steer re-entry racing Retire executes Decide against the deleted bot and is never coerced; it only logs `steered goal round failed` if Decide errors on its own. M9's "a raced round never reports completed against a deleted bot" guarantee is lane-incomplete.

**Fix shape:** mirror the entry + post-Decide `isRetired` checks in `decideSteer` (mutex is already held there; the check is two lines).

### R3-3 — H6's `clearRetired` in Hire re-opens M9 in the retire→re-hire race (MEDIUM)
**Introducing commit:** 503bb3506 (interaction of its two halves). **Severity:** MEDIUM (narrow window, but it resurrects the exact defect M9 pins).

Sequence: round R is inside Decide on the OLD loop (holds the retired invoke mutex; Retire's bounded drain expires — manager.go:1076-1090). Retire sets the marker and deletes the bot. Operator re-hires the same id: `CreateBot` succeeds → `m.clearRetired(req.ID)` (manager.go:1549). R's Decide then finishes; the post-Decide `isRetired(id)` (manager.go:2083) now reads FALSE because the marker was cleared by the re-hire — R reports `"completed"` against the deleted bot, the precise M9 defect, with the marker no longer able to catch it. `retire_rehire_pins_test.go` covers retire-then-round and hire-then-round but not round-in-flight→retire→rehire→round-finishes.

**Fix shape:** make the post-Decide check verify the bot row exists (`botManager.GetBot`) in addition to / instead of the id-keyed marker set — the row question is race-free against re-hire (a re-hire creates a NEW row; the raced round executed against the deleted one), while the set is generation-blind. Alternatively stamp the marker with a generation and clear only generations ≤ the hiring one.

Related nondisclosure: coercing to `"skipped"` does not roll back anything Decide already did — plans created, executions run, and `bot.result`/`employee.result` bus events already published during Execute. The TriggerResult says "skipped" while published round results say otherwise. The commit message says "before anything is published" (true of the TriggerResult only) and does not disclose this contradiction. Cosmetic but operator-visible.

### R3-4 — F15 seam judges a working directory the child never runs in (MEDIUM, latent until daemon wiring lands)
**Introducing commit:** f29e9233c. **Severity:** MEDIUM (latent — the seam is unarmed at HEAD).

`ShellJob.Execute` phase 3 judges `guardSource` against `j.effectiveWorkDir()`, which returns `j.fenceRoot` when `workDir` is unset (jobs.go:756-761) — the commit comment claims "never an unjudged daemon CWD". But the spawn itself still does `cmd.Dir = j.workDir` only when set (jobs.go:616-617); unset ⇒ the child executes in the DAEMON process CWD while the fence judged relative paths against the session root. This is the judged-root vs written-root divergence class e3a8a3e8 fixed at the executor seam (TestDecisionLog_DeniedPathAndWorkdir), reintroduced one layer down. Nil-fence legacy posture IS byte-identical: phase 3 is fully guarded by `if j.jobFence != nil` (jobs.go:587), no new logging or ordering on the nil path; new log/error shapes exist only on the armed path (`settleGuardFailure` with `session fence: %w`).

Also: at HEAD the daemon never populates `deps.Fence`/`FenceSessionRoot` (components.go:5360-5384 builds JobDependencies with Bus/Guard/MemoryManager only) — the execution-time half of P1 is armed nowhere in production; persisted jobs created before 06fb3b657 still fire unfenced. This is the documented handoff (.hermes/audits/2026-11-27-fixwave/F15-schedule-fence.md), but it means the P1 window remains open at HEAD for pre-existing rows.

`JobFence` (run_result.go:141-144) structurally mirrors `pkg/security.FenceStage` exactly today (both methods match). A method ADDED to FenceStage cannot silently drift JobFence (structural subset stays satisfied); a signature CHANGE to `CheckPath`/`CheckCommand` would only surface when the daemon wiring assignment is written (scheduler does not import pkg/security, so its build stays green). No compile-time pin (`var _ JobFence = …`) exists; add one at wiring time.

**Fix shape:** on the armed path, set `cmd.Dir = j.effectiveWorkDir()` (or judge the actual spawn dir), so the judged and executed directories are one; add a compile-time assertion when the daemon handoff lands.

### R3-5 — e96fdb664's harness fence knob is inert: `projects.fence_enabled` has zero production readers (MEDIUM, test-infra truth)
**Introducing commit:** e96fdb664. **Severity:** MEDIUM (false coverage claims).

The commit's premise — "the sandbox daemon hardcoded `fence_enabled: false`, so no e2e suite ever exercised a tool under the jail" — is false, and the fix doesn't fix what it describes:

- The daemon arms fences from **`cfg.Security.FenceEnabled`** at five sites (internal/daemon/components.go:5225, 5250, 5265, 5277, 5863). **`Projects.FenceEnabled` (schema.go:895) has no reader anywhere** (grep across internal/ cmd/ pkg/: only schema definition + config/meept.json5 value + configui doesn't even render it).
- The harness template's `security` block sets only `audit_db_path`/`allowed_paths` (e2e/harness/daemon.go:316-320), so the sandbox inherits `security.fence_enabled: true` from `DefaultConfig()` (schema.go:4892, flipped by e3a8a3e8 — pre-wave) — the jail has been ON in every sandbox boot regardless of the old hardcoded `projects.fence_enabled: false`.
- Therefore `WithConfigOverlay{"projects.fence_enabled": true}` (the documented opt-in, daemon.go:185) writes a field nobody reads: suites believing they enabled fence-on coverage get nothing, and suites "pinning it explicitly to false" get nothing. The knob is a placebo either way; its doc comment misleads suite authors about which posture they pinned.

**Fix shape:** render `security.fence_enabled` from the knob (that is the real gate), or delete the knob and document that sandboxes boot fence-ON since e3a8a3e8; audit any suite that "opts in" via the overlay for a false-coverage claim.

### R3-6 — 26c3f4853 carries an undocumented production hunk in internal/llm (LOW, attribution hygiene)
**Introducing commit:** 26c3f4853. **Severity:** LOW.

The commit's message claims telnyx + sms_reply_glue + contact_wiring + docs + pins, and its gate run was `./internal/telnyx/ ./internal/daemon/`. The diff also adds 32 lines of production code to `internal/llm/client.go:3394-3424` — the L10 pre-response stream-death metrics row — never mentioned in the message. Content verified sound at HEAD: it fires only inside the `httpClient.Do` error branch and returns immediately (client.go:3391-3426, no fallthrough into the M3 scanner path, no double row), mirrors the doRequest failure-row shape, and captures cfg/logger before the goroutine. But a go-live commit silently bundling an unrelated subsystem's change with gate evidence that doesn't cover it is a blame/audit-trust regression for this wave's evidence discipline.

### R3-7 — drainWebhookRounds still present-but-dead at HEAD; the swept def376050 employee half never re-landed (LOW, confirmed known gap)
**Expected per brief: YES, confirmed.**

def376050 (dangling) contained the S-8 fence fix PLUS the L16/F13 deletion of `drainWebhookRounds` (webhook_trigger.go) and pin rewiring to `drainWebhookRoundsForTest`. 94f584490 (the replacement) contains the fence.go changes **byte-identically** (`git diff def376050 94f584490 -- internal/security/fence.go` is empty) and nothing from the employee half. Per f29e9233c's message the swept hunks were deliberately dropped ("the employee deletions belong to the F4/L16 lane, which lands them itself") — but **no commit in 70c79cff..37e50f597 ever touched internal/employee/webhook_trigger.go**. At HEAD: `drainWebhookRounds` exists at webhook_trigger.go:71 with zero non-test callers, and the pins still call it directly (webhook_l11_pins_test.go:181, 219); `drainWebhookRoundsForTest` does not exist. Nothing was lost (the code still compiles and pins pass since the method remains); the dead-code deletion is simply still pending and now owned by nobody. State: known gap, needs a landing or an explicit waive.

### R3-8 — the L17 pin bundled into 26c3f4853 is near-vacuous (LOW)
**Introducing commit:** 26c3f4853. **Severity:** LOW.

`TestMessagingSkewNegativeInheritsVoice` (sms_reply_glue_m10_test.go:98-137) re-implements the resolution logic inside the test and asserts on its own mirror — it never exercises the production guard at internal/daemon/voice_wiring.go:434-438 (which IS correct at HEAD: `if cfg.Messaging.FutureSkewSeconds > 0` makes negative inherit voice). A pin that mirrors the code under test pins nothing against regression. Also thematically misplaced in an SMS-consent file. Fix shape: drive the real `commhttp` verify construction (or extract + test the guard function), or delete the pin and note the guard is covered elsewhere.

---

## Residual disclosures (pre-existing patterns, disclosed only)

- **L14 (572d20f34)** — `answeredSeenNano` is in-memory and dies at restart, but the fix does NOT re-open across restarts: a post-restart late webhook re-marks WITH a fresh stamp (dial.go:1043-1045), and the sweep is global over the map (dial.go:1109-1114), so the straggler still ages out at the next `finishCall`. Strict bound: the reap requires at least one future `finishCall` (i.e., a later dial); a daemon that never dials again carries the last straggler indefinitely — same shape as `finSeenNano`, pre-existing.
- **M9** — the `skipped` coercion can contradict already-published bus result events (see R3-3 nondisclosure).
- **Bypassed-consent sends share the client's cap budget with chain sends** — see R3-1 item 2.

## Clean commits (verified, no regression found)

- **4d3de7790 (L13/D-3)** — the `workingTierFlushStop != nil` gate is exact: `StartWorkingTierFlush` returns nil only on nil store/manager/episodic (tiers_engine.go:451-464); the setup closure only exists when store+manager are non-nil (armWorkingTierFlush guard, tiers_engine.go:423-426), so the "not armed (no episodic store)" message is accurate, and the rollback/stop join paths (components.go:6266, 8118) are unaffected. Log truth restored.
- **7c1fcfe0f (L19)** — retry is bounded: 2s deadline per worker, 20 workers concurrent (goroutines) ⇒ 2s wall worst case, not 40s serial; on deadline the OLD failure is recorded (failCount.Add unchanged), so a genuinely dead listener still fails the test within 2s. No masking.
- **572d20f34 (L14)** — sweep logic verified line-by-line (dial.go:1085-1114); fresh re-mark never pruned early (own-stamp rule); keyed delete for in-window latches preserved; pin asserts both directions.
- **f29e9233c (F15)** — nil-fence byte-identical confirmed (single guarded block, no new logs/ordering on nil path); armed-path findings are R3-4. The re-land history (swept employee hunks) resolves to R3-7's gap, nothing corrupt at HEAD.
- **94f584490 (S-8)** — fence.go content identical to the swept def376050; dequote is balanced-quote looping with unbalanced-openers preserved; employee half loss = R3-7.
- **a980b2f17 (L11)** — docs/comments only; verified the wiring comment and the guard-line pins match reality.
- **503bb3506 (H6/T-7 core)** — `clearRetired` placement at the CreateBot success boundary is correct for the tested lifecycles; rollback re-marks via `retireEmployee(hard)` (manager.go:1596-1612); T-7 shape verified. Race findings above are interaction-level (R3-2, R3-3).

---

## Coverage ledger

**Commits fully diffed:** 503bb3506, 26c3f4853 (incl. the internal/llm hunk), 572d20f34, 4d3de7790, 7c1fcfe0f, e96fdb664, f29e9233c, 94f584490, a980b2f17, plus dangling def376050 (diffed against 94f584490 and HEAD).

**Files read at HEAD:** internal/employee/manager.go (Trigger/triggerViaGoalLoop/Hire/retireEmployee/rollbackHiredBot/marker set), internal/employee/park.go (decideSteer), internal/employee/webhook_trigger.go, internal/employee/cron_trigger.go, internal/employee/scheduler_jobs.go, internal/employee/handler.go (grep), internal/sms/reply.go (full classifier), internal/daemon/sms_reply_glue.go, internal/daemon/contact_wiring.go, internal/daemon/messaging_arming.go, internal/daemon/voice_wiring.go (skew guard), internal/daemon/components.go (fence sites, scheduler jobDeps, Start log), internal/daemon/tiers_engine.go, internal/daemon/daemon_test.go (L19 region), internal/telnyx/messaging.go, internal/voice/dial.go (NotifyAnswered/finishCall/armNoAnswerTimer), internal/scheduler/jobs.go, internal/scheduler/run_result.go, internal/llm/client.go (L10 region), internal/config/schema.go (ProjectsConfig/SecurityConfig/defaults), internal/config/config.go (Load), internal/agent/fence_stage.go, internal/agent/manager.go (fence arming), pkg/security/fence.go, e2e/harness/daemon.go, internal/security fence diff (def376050 vs 94f584490), config/meept.json5 (projects/security blocks), relevant test files for each commit, .hermes/audits/2026-11-27-fixwave/F2-fence-shell.md + F15-schedule-fence.md.

**Not read:** internal/employee/goal_loop.go Decide internals (relied on call-graph + manager-side verification), internal/comm/http/messaging.go full signature-verification body (header cites verified only), internal/voice remaining files, full llm retry-loop bodies beyond the L10 region.
