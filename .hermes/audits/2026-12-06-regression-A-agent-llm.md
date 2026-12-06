# Regression review — subsystem A (internal/agent + internal/llm behavior)
2026-12-06 · auditor A · branch `main` @ `3fb94a1b9` (HEAD moved past the newest audited commit `e660d3a62` by two commits: `576174899`, `88ff1e492` docs, `20a1b3ac1`, `3fb94a1b9` — none touch the cited relay/cache/mask seams except where noted).

All 11 commit diffs were read in full. Every finding below was re-verified against current HEAD source; pin suites for the audited commits were re-run green (`go test` for the agent/employee/llm/metrics/voicechild pin tests listed at the end).

**Verdict up front: no HIGH findings.** The fix commits compose correctly at HEAD on every traced path (b, c, d, e, f, g). Three MED/LOW findings and one LOW-informational below; none block.

---

## Findings

### MED-1 — #172/#223 interaction: a quota-verdict task.failed after ANY earlier relay on the same turn is dropped wholesale (notifications AND ChatResponse AND terminal)

**Files:** `internal/agent/handler.go:2704` (claim gate), `internal/agent/handler.go:2841` (claimFailureRelay), `internal/agent/handler.go:2913`.

Mechanism: `publishTaskTerminalRelay` claims per TURN id (`claimTurnTerminalRelay`, handler.go:2941). A parked chat turn whose task later fails with a quota verdict composes like this:

1. The parked-ack terminal (`Status:"parked"`, `HandlerCase:"async_dispatch"`) is published by `handleRequest` WITHOUT claiming — verified at HEAD: the ack path calls `h.publishTurnTerminal(...)` directly (handler.go:1869 region), never `claimTurnTerminalRelay`; the claim map therefore stays free. ✔ (contrast invariant holds — the #172 hang is not reintroduced).
2. The resume/task-end relay (`handleTaskCompleted`/`handleTaskFailed` → `publishTaskTerminalRelay`) then claims and publishes the typed-mapped quota sentence via `relayUserFacingIfTyped` → `UserFacingError` → the new `*llm.QuotaResetError` lane (errors_user.go:62-66) → `qe.UserMessage()`. ✔ typed mapping composes with the claim because the claim runs BEFORE publish and the mapping happens before the call (handler.go:2860, 2914).

So question (b) as posed — *can the claim block a typed terminal from ever publishing?* — answers **no for the normal parked-turn flow**: the claim is only held by task-end relays themselves, and the first relay to arrive IS the real result.

The residual gap: the claim is **permanent per turn id and never scoped by handlerCase**. If a turn's task-end relay fires once (e.g. an interim `task.completed status=failed` from `OnJobCompleted`, handler.go:2645) and the same task later emits a `task.failed` with the actionable quota `resets_at` verdict (handleTaskFailed, handler.go:2913), the second event is suppressed at handler.go:2704 with only a Debug line — the client that got the first relay never sees the corrected/typed verdict. `handleTaskFailed`'s own per-TASK guard (`claimFailureRelay`, handler.go:2841) has the same first-wins shape, so the completed-then-failed sequence loses the second notification and ChatResponse too (they run before the terminal claim, but the first claim already delivered everything for that turn).

This is a deliberate #172 design (the commit message names "a completed/failed race on one task" as a shape to suppress), and the pin `TestIssue172_CompletedFailedRacePublishesOneTerminal` asserts exactly this. So it is judged **working-as-pinned, reported MED because the suppression is silent at Debug and consumes the SECOND event's user-facing copy — if the first relay carried untyped/sanitized text (a producer that published before the #223 seam, or a partial result), the typed quota sentence is unreachable for that turn id forever**. Severity capped because in-tree producers emit one terminal per task.

Evidence quote (HEAD, handler.go:2700-2711):
```go
// Issue #172 idempotency (pin b): exactly one task-end terminal per
// turn id. ...
if !h.claimTurnTerminalRelay(turnID) {
    h.logger.Debug("turn.terminal relay suppressed: terminal already published for this turn id", ...)
    return
}
```

### MED-2 — (c) #236 carry vs #223-window interplay: keepRecent shrink makes the carry re-mask the newest observation early (mask-early regression), not double-rewrite

**Files:** `internal/agent/loop_masking.go:323-360` (`reapplyMaskedFences`), `:306-313` (legacy lane), `internal/agent/loop.go:6591` (cache reset).

Tracing question (c): can a masked fence byte-carry re-enter candidate collection through a different window size and double-rewrite?

- **Double-rewrite: no.** Three independent layers at HEAD: (1) `collectMaskCandidates` skips `isMaskedFence` content (loop_masking.go:120-123, strict digits-only shape check); (2) `rewriteMaskedFence` is byte-idempotent (`inner == maskedPlaceholder(tokens)` returns content unchanged, loop_masking.go:152-155); (3) the cached masked content is stored/compared byte-exactly per fence START line (loop_masking.go:357-359, 380). A re-delivered masked fence can never be rewritten again — the pass skips it and the carry restore is byte-identical.
- **Mask-early: yes, one-sided.** The carry's keepRecent exemption is computed on the CURRENT window (`restoreLimit := len(obs) - keepRecent`, loop_masking.go:341), but the cache is keyed on fence START line only — it cannot tell an aged observation from a fresh re-execution of the same call id. If `keepRecent` (or the effective token budget driving the windowed view, loop.go:6901 `conv.GetWindowedMessages(effectiveBudget)`) changes between iterations such that a same-call-id observation that WAS in the newest-K exempt set lands outside it, `reapplyMaskedFences` restores masked bytes onto that observation **before** its fresh content was ever judged — "a same-call-id re-execution must not be masked early" (the function's own contract, loop_masking.go:320-322) is violated for that iteration. Note this only arises when the fence START line collides (same call-id re-presented); distinct call-ids are unaffected. `keepRecent` comes from static config (`PromptMasking.Normalized()`), so the realistic trigger is the token-budget window resize, not a config flip mid-turn.
- History non-mutation is intact: the restore writes only into the iteration's windowed working copy (`*messages`), never into `conv` history.

Reported MED (LOW likelihood: same-call-id + window shrink in the same turn) because the invariant sentence in the code is violated by the mechanism, and the pin suite only covers a constant KeepRecent=1 probe (`loop_masking_236_test.go`).

### MED-3 — (a) dead-seam audit: one production dot-caller set is test-only at the manager level

**Files:** `internal/employee/goal_loop.go:840` (`SetConstitution`), `:848` (`Constitution()`), `internal/employee/manager.go:1156` (`deliverConstitutionToLiveLoop`).

Question (a): does any new seam lack a production dot-caller?

Checked every seam introduced by the audited commits at HEAD:
- `deliverConstitutionToLiveLoop` — 2 production callers (manager.go:2592 direct-amend, manager.go:3260 ApprovePlan). ✔
- `claimTurnTerminalRelay` — caller at handler.go:2704. ✔
- `relayFailureTextForPublish` — callers at tactical.go:2535 + relay_error_1126.go:195-206 internal. ✔
- `cachedResponseWire`/`toCacheWireResponse` — Put/Get/Inspect all route through them (token_cache_l2.go:128, 104, 143). ✔
- `foldAutoStopLocked`/`partitionAutoStopLocked` — StopAll (runtime_manager.go:722) + `sweepCandidatesLocked` (runtime_sweep.go:933). ✔
- `UsageStoreDrainer.DrainUsageStores` — daemon.go:3191 fan-out over 12 drainers. ✔
- `dialBounded` — caller at stt_rumble.go:241. ✔
- `reapplyMaskedFences`/`recordMaskedFences` — legacy lane loop_masking.go:306/312. ✔
- `turnMaskedFences` — reset at loop.go:6591 in `resetTurnGuards`, read at loop_masking.go:325. ✔
- `ErrNoAmbientArray` — 3 production consumers (memory_capture.go:348, distill_async.go:335, :457). ✔

**One gap:** `GoalLoop.SetConstitution` (goal_loop.go:840) and the new `GoalLoop.Constitution()` (goal_loop.go:848) have exactly ONE production dot-caller chain — `deliverConstitutionToLiveLoop` (manager.go:1168) — and that chain is exercised only on the two amend paths. A **re-hire** (question f) never refreshes the loop's constitution through this seam: `Hire` (manager.go:1753 `setCachedConstitution`) updates the manager cache, then `registerGoalLoopBestEffort` (manager.go:1784) → daemon registrar → `registerGoalLoopFor` (goal_loop_hire.go:51) **returns false when a loop is already registered** ("Never stomp a live boot-registered loop"), so the pre-existing loop — which was built at boot/hire-time with `&emp.Constitution` (goal_loop_hire.go:92 `employee.NewGoalLoop(emp.ID, &emp.Constitution, ...)`) — keeps the OLD constitution object while the cache and store hold the new one. `Retire` deletes the loop (manager.go:1951), so retire→re-hire is safe; the gap is only **amend-then-(re)hire-over-a-live-loop** or **hire#2 without retire**, where the fresh hire's constitution never reaches the standing loop. Not HIGH because a same-id re-hire over a live unretired loop is itself an operator-error shape and the loop keeps functioning on stale copy (fail-open, not deadlock). Rated MED per the dead-seam/strand question (f).

Answer to (f) as posed: **neither amend-then-rehire nor rehire-then-amend strands a stale constitution in the retire→rehire flow** (Retire unregisters, rehire builds fresh from the store/cache); the strand exists only in the no-retire re-hire path above.

### LOW-1 — (d) OR-fold + attribution compose correctly; one stale-config edge matches the issue's chosen semantics

**Files:** `internal/llm/runtime_manager.go:1374-1393` (`partitionAutoStopLocked`), `:722-728` (StopAll fold), `internal/llm/runtime_sweep.go:926-966` (`sweepCandidatesLocked`), `internal/llm/runtime_sweep.go:195-239` (`endpointSparedSet`), `internal/llm/runtime_manager.go:1238-1244` (`endpointProviderLocked`).

Question (d): does the OR-fold ever stop an endpoint whose owner provider said false while another provider's config is stale?

Trace at HEAD: `partitionAutoStopLocked` reads `m.configs[pid]` for EVERY merged provider, not the seed `ep.cfg`. There is no config-unregister path in the manager (`grep delete(m.configs` → no hits), so `m.configs[pid]` can only go stale if a provider's config object is MUTATED after registration. `RegisterConfig` writes the caller's `*RuntimeConfig` pointer directly (runtime_manager.go:246) and mutates it in place (`cfg.BaseURL = baseURL` :214, `cfg.EndpointKey` :210, `cfg.CanaryEnabled` :226, `cfg.ModelKeys` :242) — a daemon wiring path that re-registers a provider with a mutated shared config could flip the fold, but no in-tree caller re-registers with a mutated config; the three RegisterConfig sites (components.go:2293, llamaswap_registration.go:216/307/376) each build fresh configs. **So: no, the OR-fold cannot stop an owner-false endpoint off a stale config in current-HEAD code.**

Semantics note (matches the closed issue, not a defect): under conflict the endpoint STOPS at shutdown (OR-fold, any-true) and the boot sweep likewise treats a conflicted group as sweepable (runtime_sweep.go:933-948, with the "spared to sweepable" WARN); a provider with `auto_stop_on_exit=false` shares the subprocess and cannot opt out — that is exactly issue #216's decided option (a), pinned by `conflict_first_true_second_false`. The daemon-AGENTS.md ownership rule ("ownership forbids killing; the sweep permits it") is respected at HEAD: `StopAll` still honors `ErrRuntimeNotOwned` (runtime_manager.go:746-751) and the fold applies only to the manager's OWN registrations; the durable-record sweep side keeps per-record sparing (runtime_sweep.go:240-256).

Attribution half verified: `endpointProviderLocked` prefers `ep.ownerProvider` (runtime_manager.go:1241-1243), set at first registration (:293), falling back to sorted-id for ownerless/adopted endpoints; restart attribution therefore names the config owner.

### LOW-2 — (e) #226 drain: counter is wired; two residual silent-loss windows remain inside the accepted ceiling

**Files:** `internal/daemon/daemon.go:3051-3071, 3160-3193`; `internal/llm/client.go` `usageWG`/`DrainUsageStores`; `internal/metrics/store.go:56-62, 947-969, 1462-1486`.

Ordering at HEAD: `shutdown()` runs `d.drainLLMUsageStores()` (daemon.go:3066) BEFORE `d.metricsStore.Close()` (daemon.go:3070) — the B-01 ordering fix is present and correct. The drain fans out to the main client, the ProviderManager, and 9 auxiliary clients plus the voice supervisor chatter (daemon.go:3164-3189), all sharing ONE 2s ctx (daemon.go:3161) — worst case one ceiling, not N, as the comment states.

Counter question: "can the 2s ceiling still lose rows silently (acceptable per issue, but is the counter wired to catch it)?" — **the counter is wired and surfaced**: `llmCallInsertFailures` expvar bumps on every failed insert (store.go:967), and — beyond the commit's own scope — a later commit (B-08) mirrors it onto `LiveMetricsSnapshot.LLMCallInsertFailures` (store.go:1469, 1486) because no `/debug/vars` endpoint is mounted. So a ceiling-exhausted row (insert fails with "sql: database is closed") IS observable via live metrics.

Residual silent windows (both within the issue's accepted best-effort contract, listed for completeness):
1. A record goroutine still WAITING on the stalled DB connection at ceiling expiry loses its row at Close — observable only via the counter, which counts the *failed insert*, indistinguishable from any other insert failure. No "drain gave up with K records outstanding" log exists (client.go's `DrainUsageStores` ctx branch is comment-only; the daemon-side "leftovers are logged" claim at daemon.go:3063 is NOT implemented — nothing logs leftover count).
2. The PM fan-out iterates chatters sequentially under one shared ctx (provider_manager.go DrainUsageStores); the first stalled chatter consumes the budget, later chatters get an already-expired ctx and return instantly — their in-flight rows are lost without even reaching the counter until Close fails them (they do reach the counter then, via window 1).

### LOW-3 — (g) #172+#223+#227 wedge check: no cross-wedge found; one benign double-suppression shape

Question (g): any sequence where together they wedge an operation each allows alone?

- The relay claim map (`terminalRelayed`) and the failure claim map (`failureRelayed`) are keyed differently (turn vs task) and guard disjoint work; the ack path never claims (verified above), so the #172 hang shape cannot re-form through #223's mapping (mapping runs before publish and does not touch claims).
- #227's `deliverConstitutionToLiveLoop` documents its lock order (goalLoopsMu → loop mutex) and both call sites invoke it OUTSIDE `m.mu` (manager.go:2592 is after `setCachedConstitution` returned its lock; manager.go:3260 is after `m.mu.Unlock()` at :3257) — the ApprovePlan deadlock the commit fixed (non-reentrant RWMutex via `setCachedConstitution` under `m.mu`) is dead at HEAD: the cache write under lock is now direct (`m.constitutions[pending.employeeID] = ...`, manager.go:3247). ✔
- Benign shape: on a turn whose task relay already fired, a subsequent `task.failed` skips BOTH the failure relay (claimFailureRelay is claimed by the earlier failure, if any) and the terminal (turn claim) — each suppression is individually intended; together they only mean "one terminal per turn", which is the #172 contract. No wedge (no locks held across the suppressed return; both claim helpers take and release their own mutexes).

### #212 rumble dial bound — verified, out-of-scope note only
`dialBounded` (stt_rumble.go:70-78) wraps each attempt in its own 10s child ctx and `run()` dials through it (:241); the retry chain and permanent-failure close-out are pre-existing. The hang pin (`TestRumbleHungDialCannotDeafenSilently`) passes at HEAD. The `rumbleDialTimeout`/`rumbleDialRetryDelay` vars are package-global mutable for tests — production never writes them; acceptable, noted as a test-only global.

### #234 pins / #237 extractor — verified
Both are test-only or additive-classification commits. #234's pins exercise the real `OnJobCompleted` gate at HEAD and pass. #237's `ErrNoAmbientArray` sentinel composes at all three production consumers, arms no retry (success result paths verified at distill_async.go:335-343, :457-465), and the fake's ambient arm is gated on a two-substring prompt match (`"epistemic extractor"` + `"Return JSON array"`, fakellm.go:782-785) — if the extractor prompt's wording drifts, the fake silently reverts to the noisy shape but the e2e noise pin (`TestAmbientExtractionEndToEnd`) catches it. Not escalated.

---

## Composition answers (summary)

| Q | Answer |
|---|--------|
| (a) dead seam | One MED gap: `GoalLoop.SetConstitution`'s only production caller is the amend path; a no-retire re-hire over a live loop strands the hire-time constitution on that loop (MED-3). All other seams have live production callers. |
| (b) quota on PARKED turn | Composes correctly: ack never claims, first relay is the real result, typed quota lane fires. Residual: second task-end event on the same turn id is dropped silently incl. its typed copy (MED-1). |
| (c) masked carry vs window | No double-rewrite (3 layers). Same-call-id + window-shrink can mask a fresh observation early via the carry (MED-2). |
| (d) OR-fold vs ownership | No stale-config stop path in current HEAD; fold matches issue #216's decided semantics; sweep/StopAll folds agree; ownership guard intact (LOW-1). |
| (e) drain ordering | Drain runs BEFORE Close at HEAD; counter wired and surfaced on live metrics; residual: no leftover-count log on ceiling expiry; shared-ctx PM fan-out front-loads the ceiling (LOW-2). |
| (f) amend/rehire ordering | Retire→rehire safe both orders; no-retire rehire strands stale constitution on live loop (part of MED-3). |
| (g) relay-surface wedge | No wedge; lock order documented and honored; deadlocked `setCachedConstitution`-under-lock path is gone at HEAD (LOW-3). |

## Verification runs
- `go build ./...` — green.
- `go vet` on agent/llm/employee/daemon/memory — clean.
- Pins re-run green at HEAD: `TestIssue172_*`, `TestIssue223_*`, `TestMaskRewriteFiresOncePerFence`, `TestMaskIdempotentNoNesting`, `TestMaskLegacyCarryRestoresMaskedBytes`, `TestAmendDeliversConstitutionToLiveLoop`, `TestApprovePlanDeliversConstitutionToLiveLoop`, `TestL2RoundTrip*`, `TestCoordinatorL2Hit*`, `TestResponsePublicJSON*`, `TestCachedResponseWire*`, `TestDrainUsageStores*`, `TestProviderManager_DrainUsageStores`, `TestRecordLLMCall_InsertFailure*`, `TestRuntimeManager_StopAll_OrFoldAutoStop`, `TestRuntimeManager_ConflictingPIDFileWarnLevel`, `TestRuntimeManager_RestartAttribution_OwnerProvider`, `TestRumbleHungDialCannotDeafenSilently`.

## Files read (production code, at HEAD)
- internal/agent/handler.go (relay/funnel/claim/park-resume surfaces, ~600 lines around cited sites)
- internal/agent/relay_error_1126.go (full), internal/agent/errors_user.go (full)
- internal/agent/tactical.go (OnJobCompleted failure-summary region)
- internal/agent/loop_masking.go (full), internal/agent/loop.go (guard state, legacy/frozen render region 6830-6930, recover sites)
- internal/agent/quota_resume.go (full), internal/task/task.go + store.go (TurnID column)
- internal/employee/manager.go (Hire/AmendConstitution/ApprovePlan/RegisterGoalLoop*/cache region), internal/employee/goal_loop.go (SetConstitution/Constitution)
- internal/daemon/goal_loop_hire.go (full), internal/daemon/daemon.go (shutdown + drainLLMUsageStores), internal/daemon/memory_capture.go (runAmbient)
- internal/llm/runtime_manager.go (RegisterConfig/merge/StopAll/attribution/fold region), internal/llm/runtime_sweep.go (sweep + endpointSparedSet), internal/llm/token_cache_l2.go (wire + normalize region), internal/llm/client.go & anthropic.go & codex.go & provider_manager.go (usageWG drain regions)
- internal/metrics/store.go (counter + LiveMetrics), internal/voicechild/providers/stt_rumble.go (dial region)
- e2e/harness/fakellm.go (ambient arm region), internal/memory/epistemic_ambient.go + distill_async.go (sentinel regions)
- Subsystem AGENTS.md files loaded: internal/agent, internal/llm, internal/daemon, internal/session, internal/comm, internal/employee routing table (root).

## Commits fully diffed (11/11)
9a780a59f, 618ec74c7, 04f7c59c1, b8ac041a8, e35175eaf, 1d96bc0bf, fb83d990b, 660da856c, 0ce0a8bcc, e660d3a62, a35e4800f.

## What was NOT read
- Full bodies of: internal/agent/loop.go (11k+ lines; only cited regions), internal/agent/tactical.go, internal/daemon/components.go (wiring breadth), internal/llm/client.go retry loops, internal/llm/provider_manager.go rotation loops, internal/task/store.go beyond the TurnID column.
- The two commits that landed after the audited window on subsystem-adjacent files were NOT diffed (out of scope): 20a1b3ac1 (models.json5 env refs), 3fb94a1b9 (streaming refusal scan + registry feed + legacy cache migration — touches internal/llm; the legacy-cache-migration half could interact with #222's wire format and was not audited).
- e2e suites (context-engineering, continuity-regressions) were not executed; only unit pins ran.
- No interactive/daemon-live verification; everything is static + unit-level.
