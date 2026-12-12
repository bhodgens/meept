# Regression review R2 — daemon/llm/voice fix commits (8fa18cda3..HEAD)

Read-only review, 2026-12-04. Every finding re-verified at HEAD (`eadee33ef`).
Scope: 1885a6ba7, 6cf11f84a, 7943878b4 (B-04 restart fold + F-2 sweep fold + B-05 L2 metadata normalize), a56fb19c0 (voice C-1/C-2/C-6/C-8), 659e56986 (M3 twin).

## Findings

### R2-1 — HIGH — C2 adapter-guard clear edge is inert in production: no caller wires `SendSay`
- Files: `internal/daemon/voice_employee.go:1206-1213`, `internal/voice/binding.go:354-361`
- The C2 mechanism is three pieces: the per-turn `PendingClearFrame` latch (voice_employee.go:950-953, latched at :1009-1011), the drain in `Binding.RunTurn` (binding.go:354), and the optional `BindingDeps.SendSay` wire. The drain is guarded:
  ```go
  if clearFn := ClearFrameFrom(ctx); clearFn != nil && clearFn.TestAndClear() && b.deps.SendSay != nil {
  ```
  `SendSay` has exactly one construction site in the repo — the daemon voice employee binding — and it does NOT set it:
  ```go
  binding, err := voice.NewBinding(voice.BindingDeps{
      Calls:    store,
      Sessions: sessionStoreAdapter{store: deps.Sessions},
      Turns:    streamRunner,
      Progress: progressPublisherFunc(progressFn),
      Logger:   logger.With("component", "voice-binding"),
  })
  ```
  (`grep -rn "SendSay"` at HEAD: only binding.go + `pending_clear_test.go:136`, which wires it in the test.) `internal/signalleg` consumes `*voice.Binding` through the seam but never constructs `BindingDeps`; the CLI local leg dials the daemon.
- Consequence: in the shipped daemon path the adapter-guard marker is still consumed log-only — exactly the pre-C2 shape the commit message says it fixes ("the corrected rewrite is DELIVERED — never dropped" and the `EventClear` "ahead of the corrected reply" never happen). The latch, TestAndClear, and RunTurn drain are all exercised, but the terminal `SendSay(Frame{...Event: EventClear})` can never fire outside tests. The commit's "nil SendSay = documented log-only degradation, byte-identical on lanes without a frame wire" framing does not hold for this caller: the daemon binding DOES have a frame wire (the talk loop's `deps.Send`, used at talkloop.go:2429/3316); it simply was not connected.
- No regression introduced (behavior is byte-identical to pre-fix), but the C2 fix is dead code at HEAD — the exactly-once clear window it targets remains open in production. Needs the daemon wiring to pass a `SendSay` closure over the talk loop's frame sender before C2 is closed.

### R2-2 — MED — B-03 drain does not cover the voice supervisor dedicated client, contrary to the commit claim
- Files: `internal/daemon/daemon.go:3160-3186`, `internal/daemon/voice_wiring.go:813-818`, `internal/daemon/components.go:6107-6115`
- Commit 1885a6ba7's message claims the fan-out covers "the voice supervisor chatter client when one was retained". The code drains `LLMClient`, the `ProviderManager`, and exactly eight `Components` fields (`ClassifierClient`, `SummarizerClient`, `TranscriptSummarizerClient`, `ExtractClient`, `MemoryModelClient`, `PlannerModelClient`, `CriticModelClient`, `HostileCriticModelClient`). The voice supervisor's dedicated client is built at wire time by the `SupervisorChatterClient` factory:
  ```go
  vdeps.SupervisorChatterClient = func(modelRef string) *llm.Client {
      return createAuxiliaryLLMClientWithResolver(...)
  ```
  and captured only inside the wiring closure (`voice_wiring.go:814`: `dedicated := deps.SupervisorChatterClient(cfg.SupervisorModel)` → wrapped in `chatterAdapter`). It is never stored on `Components`, so `drainLLMUsageStores` cannot reach it. An in-flight supervisor-verdict `llm_calls` row from that client can still be dropped at shutdown (it writes to the same metrics.db through its own usage gate). The daemon.go comment even acknowledges the retention ("when one was retained... clients created lazily per-call resolve through the classifier chain above") but the fallback path for a wired dedicated client retains it where the drain can't see it. Fix shape: retain the resolved dedicated client on `Components` (or a drainer list) at wire time.

### R2-3 — LOW — stale doc on the Anthropic/Codex drains references a contract that no longer exists
- Files: `internal/llm/anthropic.go:201`, `internal/llm/codex.go:245` vs `internal/llm/client.go:529-536`
- Both twins say: "The two-pass + usageWaitMu contract is documented on Client.waitForUsageRecords (B-06)." At HEAD, `Client.waitForUsageRecords` is a single `usageGateFor().waitBounded(ctx)` call — there is no `usageWaitMu` field anywhere outside those two comments (`grep usageWaitMu` hits only the comments) and no two-pass contract on the Client twin (only Anthropic/Codex do the two-pass `waitForUsageRecordsLocked` + ctx-recheck). Doc drift from the WaitGroup→usageGate rewrite; misleading for the next agent touching the drain.

### R2-4 — LOW — `adapterRetracted` is a plain bool written from the sink-callback goroutine
- File: `internal/daemon/voice_employee.go:936, 1000-1003, 1009-1011`
  ```go
  adapterRetracted := false
  ...
  loop.SetVoiceDeltaSink(func(delta string) {
      if strings.HasPrefix(delta, agent.VoiceDeltaRetractMarker) {
          ...
          adapterRetracted = true
  ...
  if adapterRetracted {
      pendingClear.Latch()
  }
  ```
  The sink callback runs inside the LLM streaming path while `RunOnce` is on the stack; the read happens after `RunOnce` returns (internal/agent/loop.go:3215/3297 invoke the sink synchronously from `reasoningCycle`, and the early-flush forwarder at loop.go:3384-3412 runs inside the client's delta callback). Today every invocation is causally before the `RunOnce` return, so `-race` is clean and the pattern is safe — but nothing in the type system pins that: any future async/deferred sink flush (e.g. a tail flush after return) becomes a data race. `sync/atomic.Bool` or latching inside the callback directly would remove the caveat. Observation-grade: no current bug.

### R2-5 — LOW — B-04 flake fix leans on a fixed 300 ms settle sleep
- File: `internal/llm/runtime_manager_b04_restartfold_test.go:208-211`
  ```go
  // Give the restart's goroutine (RestartProvider: stop + spawn +
  // health wait) time to settle BEFORE the synchronous cleanup stop
  time.Sleep(300 * time.Millisecond)
  ```
  The commit message's failure mode (restart goroutine's fresh `sleep 30` child holding the TempDir model file open at `t.Cleanup` RemoveAll) is a timing race; 300 ms is a band, not a barrier. Under a loaded CI host the spawn+health-wait can exceed it and the "directory not empty" flake returns. Test-only, pragmatic, and paired with the more deterministic `StopProvider` swap (verified at :220-224), so LOW. A poll-until-pid-gone loop would be deterministic.

### R2-6 — LOW — one transient full-suite `-race` FAIL in `internal/llm` during review (detail not captured)
- The first `go test -count=1 -race ./internal/llm/` run returned FAIL (106s); the invocation only kept `tail -3` so the failing test was not captured. Two subsequent full runs — one plain `-count=1`, one `-race` — were green (90.5s / 106.1s), and the drain/usage/shutdown `-race` subset across daemon+llm+metrics was green. Consistent with a residual timing flake (possibly the B-04 class this range touched); worth CI attention, unconfirmed.

## Highest-yield questions — verdicts

**(a) usageGate (`internal/llm/usage_gate.go`, at HEAD 1-92).** No deadlock: `waitBounded` holds `g.mu` and parks in `cond.Wait()`, which releases the mutex internally, so `add()` (:40-50) proceeds freely; the `//nolint:mutexio` at :75 is justified — `sync.Cond.Wait` requires the mutex held by contract and releases it while parked. Ctx-bounded: the watcher goroutine (:81-91) broadcasts on `ctx.Done()`, and the loop condition `for g.count > 0 && ctx.Err() == nil` (:74) exits on expiry even with count > 0; an already-expired ctx short-circuits immediately. A record created DURING the drain extends the wait (mid-wait `add()` increments the counter the waiter re-checks under the same mutex at each broadcast — the documented behavior, pinned by `TestDrainUsageRecords_NoLateAddOrphan`), and a pathological producer CANNOT extend the wait past the 2s ceiling: the ceiling is the ctx, and ctx expiry wakes and releases the waiter regardless of count. The gate is never reset (cumulative counter that returns to zero) and is lazily created under `usageGateMu` (client.go:541-548), closing the drain-vs-first-record init race.

**(b) sweep fold (F-2, 7943878b4 → `internal/llm/runtime_sweep.go:179-260, 900-945`; `internal/llm/runtime_manager.go:703-724`).** Invariants hold at HEAD: `FindOrphanRuntimesWithRecords` still requires `p.PPID != 1` reject + `matchesSpawnCommand` (runtime_sweep.go:159, 170); the live-owner veto is unchanged (`hasLiveOwnerAmong` → `RuntimeHasLiveOwner` :362-376, matches by command line + PID file + `processAlive`, never by AutoStop); the record side is untouched — `endpointSparedSet`'s record loop (:240-258) keeps exact per-record F57/F58 semantics (`rec.AutoStop → continue`, `recordSpawnPIDGone → continue`, spare by PIDFile+EndpointKey). The manager-side fold is correctly scoped: it fires ONLY when `len(ep.providers) > 1` (:707), so a single-provider endpoint's own config governs untouched and a non-shared `auto_stop=false` still spares (F57). The shallow-copy seed does not leak: `c := *ep.cfg; c.AutoStop = true` (:717-720) is a per-sweep local; `ep.cfg` and `m.configs[pid]` are never mutated, and the copy is consumed read-only (SpawnCommand/PIDFile/EndpointKey — string/slice fields shared with the seed but only read). The user-visible auto_stop=false overwrite on a CONFLICTED shared endpoint is deliberate and WARN-logged, matching `StopAll`'s issue-#216 OR-fold (`foldAutoStopLocked`, runtime_manager.go:1255-1270) — the config-side twin in `endpointSparedSet` folds the same way, so candidates and spared-set cannot disagree. One asymmetry noted and benign: the config-side group records only the first false config's `pidFile` (:225-231), but the endpoint-key spare covers every pid of an all-false group via `endpointSpared` (:303-308). Pinned by `runtime_sweep_f2_fold_test.go` (276 lines) and `runtime_manager_b04_restartfold_test.go`; both green at HEAD.

**(c) voice C1/C2 (a56fb19c0).**
- C1 exactly-once: verified at HEAD. All three labelled kill paths call `voiceDeltaRetractIfStreamed()` before the annotated return (internal/agent/loop.go:7859, 7887, 7922) and `voiceDeltaRearm` calls it at its head (loop.go:3248). The helper emits the retract frame carrying the exact streamed prefix, then clears the ledger under a compare guard (:3221-3225: only if `l.voiceDeltaStreamed == streamed` — a newer live generation's prefix is never clobbered), so a following rearm no-ops. Chat lanes unchanged: both the helper (:3208-3210) and `voiceDeltaCommit` (:3306-3312) short-circuit on nil sink. Pins `TestVoiceDeltaKillPath{Retracts,NoBudgetRetracts,AnnouncedActionRetracts}StreamedPrefix` + `TestVoiceDeltaRearmAfterKillPathEmitsNoSecondRetract` all PASS at HEAD.
- C2 exactly-once per turn: the primitive is sound — `Latch()` idempotent, `TestAndClear()` true exactly once, slot rides the per-turn ctx and is reused when the caller wired one (voice_employee.go:950-953), so no cross-turn leak. Ordering holds structurally: `Binding.RunTurn` drains before the transcript append (binding.go:340-361) and the talk loop's remainder reconciliation/wasGuarded handoff runs after `Runs` returns. Teardown: a `SendSay` error post-teardown is logged and dropped (binding.go:356-358), bounded. Chat-lane bytes unchanged (nil slot → no drain; nil SendSay → no frame). BUT the production wire is missing — see R2-1 (HIGH): at HEAD the `EventClear` can never reach the child outside tests.
- C8 echo marker: `echoDropLocked` (pipeline.go:2071-2094) now drops unless the rescue band AND an answer-class whole token co-occur; `containsAnswerClassToken` (:2113-2158) is whole-token, apostrophe-deleting ("i'm"→"im"), allocation-light. Greeting-only echoes can no longer rescue; "yeah here"/"im here"/"speaking" still do. voice+voicechild suites green.

**(d) C6 flight retry (`internal/voicechild/clips.go:360-397, 725-758`).** The re-claim loop cannot busy-spin: each iteration either (i) becomes the retry owner — one bounded, ctx-cancellable render with `defer prewarmFlightDone` — or (ii) blocks in `prewarmFlightWait` on a live flight (child.go:286-301). It only loops after a real owner render attempt failed, so the loop is bounded by the number of failed renders; each pass consumes a full render attempt or a blocking wait, and ctx cancellation (teardown) exits via `wait == false`. The theoretical unboundedness (renders fail forever with live waiters, ctx never cancels) is acknowledged in the comment and benign — the store's content-addressed Put means any landed outcome terminates the loop. The in-loop `defer prewarmFlightDone` in the pipeline variant (clips.go:752) defers to function return, which is correct there because the owner path `break`s and returns immediately after the render. The C6 pin (`voice_c6_c8_pins_test.go`) passes at HEAD.

**(e) L2 metadata normalize (7943878b4 → `internal/llm/token_cache_l2.go:194-231`).** Both shapes handled: `normalizeRestoredMetadata` coerces only on a successful `.(float64)` assert (:229-231); an already-int value fails the assert and is left untouched — so a double restore (L1 hit re-projected through `toCacheWireResponse` → L2 JSON → `toResponse`) is idempotent (int marshals to a JSON number, decodes as float64, coerces back to int; a fresh-path int passes through). The map is always a fresh `json.Unmarshal` product (l2.go:292, :522), so in-place mutation cannot alias a live Response. Completeness: `llm_tier` (string) and `llm_tier_degraded` (bool) round-trip as their Go types, and the only int-typed consumer is `tierMetadataFromResponse`'s `.(int)` depth read (client.go:3003, agent/loop.go:11186) — no other type-sensitive Response.Metadata consumer exists at HEAD (`grep` sweep of `Metadata[` consumers confirms). The B-05 symptom (L2 hit recording the -1 "no tier signal" sentinel while tier was present) is closed; `token_cache_l2_metadata_test.go` green.

**659e56986 (M3 twin).** Verified at HEAD: `supervisorSanitizePrompt` now builds its client with `supervisorServedRetryClientConfig(mc)` (supervisor_actions.go:402), which shallow-copies the full resolved `ModelConfig` — APIKey, ExtraHeaders (deep-copied map), OAuthProvider fields ride along (:304-317) — instead of the prior 3-field reconstruction that dropped the credential surface and 401'd on keyed cloud providers (fail-open sanitize). The helper is the same one 43146f44d authored for the judge dial (also used at :469). `go build ./internal/agent/` green.

**1885a6ba7 residual checks.** B-01 ordering verified at HEAD: `d.drainLLMUsageStores()` at daemon.go:3066 precedes `d.metricsStore.Close()` at :3070; the inert post-Close block is gone. B-08: the expvar now rides `LiveMetricsSnapshot.LLMCallInsertFailures` (store.go:1392, :1409, JSON key `llm_call_insert_failures`), served through `GetLiveMetrics`/`SubscribeMetrics` → `metricsStoreWrapper` (daemon.go:3536-3544) → the HTTP metrics surface (comm/http/server.go:119-121); the counter is still incremented on swallowed inserts (store.go:950). Pins green under `-race` (daemon 21.9s, llm 4.6s, metrics 1.5s).

## Verification performed at HEAD
- `git show` in full: 1885a6ba7, 6cf11f84a, 7943878b4, a56fb19c0, 659e56986 (plus `43146f44d` stat for the M3 parent context).
- `go build ./internal/llm/ ./internal/daemon/ ./internal/voice/ ./internal/voicechild/ ./internal/agent/ ./internal/metrics/` — green.
- `go test -count=1`: internal/llm (90.5s ok, plus a second full -race run 106.1s ok — see R2-6 for the one uncaptured FAIL), internal/daemon (102.8s ok), internal/agent (targeted C1 pins 10/10 PASS), internal/voice (99.3s ok, `TestPendingClearFrameExactlyOnce` PASS), internal/voicechild (85.5s ok), internal/metrics — all green.
- `go test -count=1 -race -run "TestShutdown|TestDrain|TestUsage"` across internal/daemon, internal/llm, internal/metrics — all ok.
- Targeted HEAD greps: every usageGate/DrainUsageStores call site; every `SendSay`/`ClearFrameFrom` reference; every `RuntimeHasLiveOwner`/`endpointSpared` consumer; every `tierMetadataFromResponse` and `Metadata[` int-consumer; sweep candidates consumers (internal/daemon/orphan.go:90,111).

## Commits fully diffed
1885a6ba7, 6cf11f84a, 7943878b4, a56fb19c0, 659e56986.

## What was NOT read
- Full bodies of the other 17 commits in 8fa18cda3..HEAD (eadee33ef, f255e59c0, c54edca3c, cf5d4de97, 4becde0fa, ee47dbc1e, 8491aeb0a, 219bb92db, ee07d3900, 315bbb201, b2ec596cc, 37fb8bc6a, a83ae05d0, 9ba2b640f, 1a1c2eefa, 43146f44d beyond the stat/context hunks, 7943878b4's TUI/GUI twin ee07d3900) — out of R2 scope; b2ec596cc/ee07d3900/c54edca3c stat-checked only to bound the scope.
- The full bodies of `internal/voice/talkloop.go` (only the wasGuarded/reconciliation/streamSayTurn regions), `internal/llm/AGENTS.md` tail, and the e2e suites (`e2e/suites/...`) referenced by the commit messages.
- `internal/daemon/daemon_usage_drain_test.go` body (349 lines; presence + wiring verified, not line-by-line).
- The stale `.hermes/worktrees/issue-184` copy of the tree (excluded from all greps).
