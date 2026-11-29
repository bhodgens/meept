# 04 — daemon / rpc / comm / gatecapture regression audit (944b0f48..70c79cff)

Read-only. HEAD = 70c79cff. All line numbers grep-verified at HEAD.

## Verdict

No HIGH/CRITICAL regression in scope. 3 MEDIUM/LOW findings (one is a
documented-rule violation the repo's own analyzer misses), 1 INFO. All
window pins re-run green at HEAD (`-race` where applicable):
internal/rpc (bus.poll + groups), internal/activity, internal/comm/http
(webhook), internal/daemon (gate-capture, working-tier flush, OTLP, activity),
cmd/meept (cursor), internal/gatecapture.

## Findings

### D-1 — MEDIUM — `groups.list` returns a torn (non-atomic) policies/bindings snapshot

- **File:** `internal/rpc/groups.go:269-270`
- **Evidence:**
  ```go
  policies := h.groupsPolicies()   // takes h.mu, copies, RELEASES
  bindings := h.groupsBindings()   // takes h.mu again — a DIFFERENT instant
  ```
- **Why:** 27299173 added `h.mu` to the two read helpers and to the
  mutation path, and the commit message claims "a concurrent reader
  (list/explain/other mutation) never observes a half-built bindings list".
  That is true for *each* table, but `handleList` takes the lock twice, so a
  `groups.assign` that lands between the two calls yields a list whose
  `policies` predates the assign and whose `bindings` post-dates it — a
  binding naming a policy the same response does not contain (the C6
  "dangling binding" shape the handler validates against at assign time).
  `groups.explain`/`groups.check` go through the diagnosis service and are
  not affected.
- **Introduced by:** 27299173 (pre-window the two reads were already
  unsynchronised, so the tear existed; the window commit *claimed* to close
  it and the race test only exercises assign/remove, not list).
- **Fix shape:** one `h.mu.Lock()` in `handleList` around both copies (or a
  single `snapshotLocked()` helper returning both), still no I/O under it.
  Add a list-during-assign leg to `TestGroupsAssignRemoveRace`.

### D-2 — MEDIUM — `saveConfigAtomic` (file I/O + fsync-class work) runs under `GroupsHandler.mu`

- **File:** `internal/rpc/groups.go:762-766` and `:837-841`
- **Evidence:**
  ```go
  func (h *GroupsHandler) applyPolicyBinding(...) error {
      h.mu.Lock()
      defer h.mu.Unlock()
      ...
      if h.cfgPath != "" {
          if err := saveConfigAtomic(h.cfgPath, h.cfg); err != nil {   // I/O
  ```
  `saveConfigAtomic` → `json.MarshalIndent(cfg)` + `atomicWrite` →
  `os.CreateTemp` + `Write` + `Close` + `Chmod` + `Rename`
  (`internal/rpc/reasoning.go:562-610`).
- **Why:** violates the root AGENTS.md hard rule "no I/O under mutex"
  (the helper's own doc comment at `:222` asserts "No I/O happens under this
  lock (AGENTS.md mutex-IO rule)" — true for the readers, false for the two
  writers). Every `groupsPolicies()`/`groupsBindings()` read — i.e. every
  `groups.list` RPC — now blocks for the duration of a config write on a
  slow/full disk. The lock is also held across the *whole* copy-then-swap
  even on the no-op duplicate-assign path? No — the duplicate early-return
  at `:719-723` returns before persist, so only real mutations pay it.
  The repo's `bin/mutexio` analyzer is **silent** on `internal/rpc`
  (verified: `go vet -vettool=./bin/mutexio ./internal/rpc/` exit 0) because
  it does not follow the project-local `saveConfigAtomic` wrapper to its
  `os.*` sinks — so the `make lint` gate cannot catch this class.
- **Introduced by:** 27299173 (the persist was previously unlocked too, but
  it was not under a lock that *readers* contend on; now it is).
- **Fix shape:** mutate the live struct under `h.mu`, release, then persist
  a snapshot: `data` marshalled under the lock (pure CPU), `atomicWrite`
  outside. Keep "marshal under lock" — that is what actually closes the
  tear the commit was after; the file write does not need the lock. Teach
  `mutexio` that `saveConfigAtomic`/`atomicWrite` are sinks (add to the
  analyzer's sink table) so this is caught at lint time.

### D-3 — LOW — `Start()` logs "working-tier eviction flush started" even when nothing started

- **File:** `internal/daemon/components.go:6278-6280`, `internal/daemon/tiers_engine.go:451-462`
- **Evidence:**
  ```go
  c.workingTierFlushSetup(ctx)                       // may leave Stop == nil
  startedHandlers = append(startedHandlers, "working_tier_flush")
  c.Logger.Info("working-tier eviction flush started (tiers disabled)")
  ```
  `StartWorkingTierFlush` returns `nil` without a goroutine when
  `mmgr.Episodic() == nil` (`tiers_engine.go:459-461`).
- **Why:** `armWorkingTierFlush` guards `c.MemoryManager != nil` but not
  "manager has an episodic store". A boot with the assembler ring on, tiers
  off, and a memory manager whose episodic store failed to open (degraded
  memory boot) logs a misleading "started" line. Rollback and
  `stopComponents` are nil-guarded (`:6240`, `:8084`) so there is no panic;
  it is a log-truth defect only. Evictions still drop-oldest silently on
  that boot — but that is the pre-window behaviour and the `Dropped()`
  counter surfaces it.
- **Introduced by:** fe3cf5a8.
- **Fix shape:** have `armWorkingTierFlush`'s closure report whether a
  loop was armed (e.g. set a `c.workingTierFlushRunning bool`), or move the
  Info log inside `StartWorkingTierFlush` next to the `go func`.

### D-4 — INFO — pre-window, NOT made live by any window commit: `ReasoningHandler` writes `cfg.Reasoning.Budgets` and persists `cfg` with no lock

- **File:** `internal/rpc/reasoning.go:299-310` (blame b789c3db, 2026-06-21)
- `ReasoningHandler` and `GroupsHandler` share the same `*config.Config`
  (`daemon.go:411` and `:1469-1471`). 27299173's `mu` is per-handler, so a
  `reasoning.budgets.set` racing a `groups.assign` still marshals the live
  config concurrently with a map write (`json.Marshal` of `map[string]int`
  during a write is a Go fatal "concurrent map read and map write", not
  merely a torn slice). Out of window and unchanged; listed so the next
  config-write touch knows the lock is handler-local, not config-global.
  Fix shape: one `config.Config`-level save mutex shared by both handlers.

## CLEAN verifications (evidence)

### C-1 — bus.poll delivered-once truth table (class 1) — no skip, no double-count

`internal/rpc/proxy.go:686-722` at HEAD:

| cursor shape | response filter | `polledSeq` advanced? | record delivered twice? | record skipped? |
|---|---|---|---|---|
| `since_seq > 0` | `e.Seq > req.SinceSeq` (`:698-701`) | yes (`:718-722`) | no — consumed-once | no — buffered records ≤ nextSeq are always in the page (assignment and page snapshot are both under `sub.mu`, `:583`/`:683`) |
| `since_seq == 0`, no `since` (CLI first poll, TUI after re-subscribe) | `e.Timestamp.After(zero)` = everything buffered | **yes** (595ceb17) | yes, by design on the *next* cursor-0 poll; a cursor-0 poller that stays on cursor-0 re-reads the whole ring every tick (legacy semantics, documented `:643-653`) | no |
| legacy `since` RFC3339 | `e.Timestamp.After(since)` | **yes** (595ceb17) | yes — every poll re-returns records newer than `since` (pre-window behaviour, unchanged) | **pre-existing lossy**: client wall-clock vs server `time.Now()` at `:580` can skip same-tick events (documented `:645-650`) — NOT introduced here |
| `next_seq` echo | — | — | — | `next_seq` = `sub.nextSeq` (`:747`) = latest *assigned* seq; any record assigned after the snapshot is > next_seq, so the client's `cursor = nextSeq` never steps over an unseen record |

- The M13 "delivered counted as dropped" defect (595ceb17) is closed for
  the progress ring: trim counts only `ev.Seq > sub.polledSeq` (`:606-614`).
- **The orphan commit c5d54c9e is NOT in HEAD** (`git merge-base --is-ancestor c5d54c9e HEAD` → NO; no branch contains it). 257cd2e3 landed only the `cmd/meept` half; its `proxy.go` half (critical-ring `lost` counting, comment rewrite) is absent at HEAD. HEAD's critical-ring trim still counts every eviction (`:597-600`, blame 2d4cb881): a *delivered* critical record evicted from the 256-ring is reported in `dropped`. The tests 257cd2e3's message names (`TestBusPollCriticalTrimDeliveredNotCountedDropped`, `TestBusPollLegacySinceDeliveredNotCountedDropped`) do not exist anywhere in the tree (`grep -r` empty, `git log -S` empty). Severity: LOW — `MaxCriticalEvents=256` and `turn.terminal` is per-turn, so 256 undelivered terminals between polls is not a realistic shape, and `dropped` is a cumulative indicator not a balance. Fix shape: cherry-pick the 9-line `lost` loop from c5d54c9e into `:597-600`.
- All `since_seq` producers send a JSON number (class 9): CLI `int64` (`cmd/meept/chat_async.go:306-307`, map[string]any), TUI `lastSeq int64` (`internal/tui/events.go:52,308`), kanban pump `cursor int64` (`internal/kanbansvc/pump.go:303`), MCP `sinceSeq int64` (`internal/mcp/server.go:391-395`); MCP tool args coerce `float64→int64` (`:509-510`). Dart GUI does not call `bus.poll`. Server decodes `SinceSeq int64` strictly (`proxy.go:658`) — a string sender would fail the whole poll, none exists.
- Re-subscribe cursor reset is correct on every client that re-subscribes: TUI `lastSeq = 0` (`events.go:208`), kanban pump `cursor = 0` (`pump.go:276`), MCP `toolWaitTurn` mints a fresh sub and starts at 0 (`server.go:391`).

### C-2 — groups mutation lock (class 2) — all table readers under the same lock, I/O excepted (D-2)

Writers: `applyPolicyBinding` (`:666`), `amendPolicyFSRoots` (`:801`). Readers of `Policies`/`Bindings`: `groupsPolicies` (`:227`), `groupsBindings` (`:253`) — both locked. `resolveCaller` reads `AdminAgents`/`AdminUsers` unlocked (`:382-388`) but nothing mutates those at runtime (grep: only `components.go:1246-1259` reads at boot). `DefaultManaged` likewise. The only unlocked readers of the live group table outside the handler are boot-time (`components.go:1165-1166`, `:6377`), before the RPC server accepts connections. Copy-then-swap for `Bindings` is correct (`:728-735`, `:740-751`); `Policies` is still upserted in place (`:675`, `:689`) but under the lock and the readers copy under it, so no tear. Non-atomic two-table snapshot: see D-1.

### C-3 — `recover()` additions (class 3)

9c4f2554 touches three recovers (`intake_wiring.go:196-201`, `:314-318`, `spill_wiring.go:71-77`). Each now logs `"stack", string(debug.Stack())` alongside the recovered value. None re-panics — correct here: all three are background tick/handler goroutines (intake poll, intake projection, tool-spill sweep) where a re-panic would kill the daemon; none of them can swallow `ctx.Cancellation` because `context.Canceled`/`DeadlineExceeded` are returned as errors on these paths, never panicked. The recovers were pre-window (Oct-30..Nov-06); the window commit only adds the stack, per the typed-nil rule.

### C-4 — eviction drain "runs in production" (class 4) — what went live, what it now does

fe3cf5a8 made two things live:
1. The tiers-**enabled** path: `BuildTierPolicyEngine` now receives `c.workingStore` (`components.go:3716`), so the engine tick drains the ring's eviction queue into episodic (`tiers_engine.go:392-401`, `engine.go:724-729`). Previously `Flush`/`EpisodicSinkAdapter` had zero production callers.
2. The tiers-**disabled** path (shipped default): `armWorkingTierFlush` (`components.go:3725-3733`) + `Start` (`:6271-6281`) + rollback (`:6238-6241`) + `stopComponents` before memory-manager close (`:8084-8089`).

What it now does that it did not: evicted context-assembler turns are written to the episodic store every `interval_seconds` (300 s default) instead of drop-oldest'ing silently once the bounded queue fills. It **rejects/evicts nothing new**: the ring's eviction policy is unchanged; the drain only moves already-evicted turns to a sink. `work.Flush` restores the batch to the queue front on sink error (`working/store.go:289-293`), so a sink outage never loses turns. `dry_run` is not consulted on the standalone path — correct, since `dry_run` gates the *tier-policy* engine's delete/demote, not the eviction sink; the engine-path `Flush` dep also runs regardless of `DryRun` (`engine.go:724`), consistent. `nil-bus stop guard` (`:8074-8080`) is a plain `if c.msgBus != nil` — correct typed-nil posture for a concrete pointer.

### C-5 — webhook rate limiter (class 5)

226a436c wraps each early-dispatch branch in `rateLimitMiddleware(...)`. Each `RateLimitMiddleware` call builds its OWN per-IP limiter (`auth.go:240-241`), so slack/voice/messaging each get a separate bucket from the general chain and from each other (same posture as the kanban pairing precedent). Per-IP, not global (`auth.go:251`); `/health` and `/api/v1/health` are exempt inside the middleware (`:246`) but those paths never reach the early dispatch anyway. Health checks cannot be rejected. Legitimate provider retries: Slack retries on 5xx/timeout, not 429; Telnyx media is one GET per call — at the default 120/min burst 30 a single provider IP would need >30 calls in a burst to be limited. The voice-only plain listener already applied the same limiter (`voice_plain.go:121`), so the fix brings the unified listener to parity. `RateLimitPerMinute <= 0` falls back to 120 (`server.go:2042-2045`) — the limiter cannot be disabled by config; pre-existing. The pin (`webhook_ratelimit_test.go`) exercises 429 on the second request per route. No `Retry-After` header on 429 — pre-existing, harmless for these callers.

### C-6 — thread-scoped session ids (class 6) — no double-resolve

c8ad84d6: `buildAck` stamps `thread_session_id` only when an input id contains `ThreadIDSeparator` (`chat_submit.go:293-299`); omitted otherwise, so the 7-key non-thread payload is byte-identical (pinned). `handleRequest` prefers the stamp when present (`handler.go:1011-1015`) and the `threadScoped == ""` conjunct at `:1018` suppresses the base rewrite. Downstream there is exactly ONE resolution: `conversationID = req.ThreadSessionID` is assigned once; the `:1035-1042` and `:1043-1048` fallbacks are guarded by `conversationID == ""` and therefore cannot fire when the stamp was present. `ClaimDispatch(turnID, conversationID)` (`:1140`) registers the thread id, so the watchdog's reaped `turn.terminal` carries the thread id (`turn_watchdog.go:200`) — consistent with the normal terminal. The ack's `conversation_id` is the base (`:302`), while `turn.terminal.conversation_id` is the thread id: the GUI already keys the thread by the id it sent, and `session_id` in both is the owner's primary id, so WS grant filtering is unaffected. No second rewrite found.

### C-7 — gate-capture threading typed-nil seams (class 7)

8d0d5582 + f91eb882: `registerBuiltinTools` takes `gateCap **gateCaptureStore` (`components.go:8799`); the only caller passes `&gateCap` of a declared `var gateCap *gateCaptureStore` (`:1302`, `:4013`) — no nil-deref of the out-param. Adoption `if gateCap != nil && c.GateCapture == nil` (`:4019-4021`) is the explicit non-nil check the daemon AGENTS.md rule requires. `securityEngine.SetGateAskCapture(*gateCap)` only when `*gateCap != nil` (`:8925-8927`). `c.GateCapture` is a concrete `*gateCaptureStore` on Components (not an interface field), `Close()` is nil-safe (`gatecapture_wiring.go:199-201`), and the engine's call site is `if e.gateAskCapture != nil` (`security/engine.go:207`) on an *interface* — assigned only from a non-nil concrete pointer, so no boxed nil. `wireGateCaptureResolve(acpMgr, gateCap)` (`:4092`) uses the local that the decision-gate path and the lazy path both populate. Shutdown order: Slack drain (`:7657`) → working-tier flush stop (`:8084`) → GateCapture close (`:8147`); a late `PermissionTableAsk` after Close hits `armPendingFor` which re-creates the pending map in memory (no sqlite) — no panic. 38acd809's chokepoint binding (`store.go:364-386`) is pinned for the cross-chokepoint and lost-pending cases; the lost-pending drop is a deliberate contract change ("never a guessed context") and is documented as such.

### C-8 — `Ring.Tail` (class 8) — correct at n, n+1, 0

`internal/activity/ring.go:53-77`: `n <= 0` → empty; `count = min(n, size)`; iterates `i` from `size-count` to `size-1` with `idx = (head+i)%capacity`. At exactly `n == size` → full ring from head; `n == size+1` → clamped to size, identical; `n == 0` → empty (documented, pre-existing). Wrapped ring (`head>0`, `size==capacity`): window is the newest `n` in chronological order. Sole caller `activity_rpc.go:117` passes `limit`. Pin `TestRing_Tail_WrappedRing_NewestN` green.

### C-9 — effects key carries session+agent (class 10) — no cross-session collision, no stuck rows

7494b9aa: `effectsGateKey(ctx, …)` = `EffectKey("gate.tool", SessionID, AgentID, name, argsHash)` (`toolgate.go:403-407`). Every existing ledger row keyed on the old 3-part shape simply never matches again — acceptable (rows are per-execution reservations, not long-lived state). `BeforeExecute` (`:186`), `reserve` (`:284`), `AfterExecute` (`:331`), `durationMS` (`:448`) all derive the key from the SAME `ctx`: both call sites pass one `ctx` through the bracket — `tools/registry.go:353/365` (Execute) and `agent/executor.go:1811/1900` (GateCheck/GateComplete use the enclosing `ctx`, not `execCtx`). So Claim and Confirm always agree on the key; no claimed-row orphaning from a key mismatch. Cross-session collision is closed by the session component (the loop stamps `SessionID` per conversation). Empty claimant still fails closed at Claim, unchanged.

### C-10 — chat.turn span id (ab6e3f0a)

`otlp_traces_wiring.go:224` passes `ev.TurnSpanID` into `TurnSpanSpec`; `RecordTurnSpan` maps it via `decodeHex8` (`otlp_trace_producer.go:179`), which returns the zero array on any non-16-hex input, and the exporter random-fills a zero `SpanID` (`otlp_trace_exporter.go:109-111`) — so a malformed or empty TurnSpanID degrades to the pre-fix behaviour rather than emitting an all-zero span id. Sampling is per-TraceID (`otlp_trace_sampling.go:36`), unchanged by this commit, so parent and hop spans still sample together.

## Other window commits in scope (checked, no finding)

- a634eec0: A1-13 `CountAuditFindings` uses the identical filter mapping as `ListAuditFindings` (`employee/manager.go:3197-3232`); the handler falls back to `len(findings)` for resolved/future-since post-filters (`activity_rpc.go:297-299`) and slices on `len(findings)` (`:305-306`). A1-14 `SlackChannel.Wait()` nil-guarded concrete pointer (`components.go:7656`). A1-15 `strconv.ParseBool` 400 (`activity_handlers.go:189-194`). A1-16 nil-receiver setters. A1-17 `formatBand` `%d.%d` (`export.go:94`) — `band` is clamped by the caller to 0..10, no index panic possible either way. A1-18 dead-code deletion.
- 3c7630d5 contact ctx: `contact` tool declares no `TimeoutMs`, so the executor does not layer a shorter deadline than the chain's 10-min cap; a cancelled ctx breaks the channel loop (`chain.go:148-152`) and the tool returns a success result with the partial report — pre-existing shape, now reachable on turn cancel. Fine.
- 6bf29582: `pendingPlanIDs` is now a per-query local (`aggregator.go:102-106`); `HasMethod` is a pure `RLock` map lookup (`rpc/server.go:262-266`).
- 52b9d689 / 4b166b72: metrics package only; no daemon wiring change beyond what ab6e3f0a consumes.
- 236ec4bb / 5af9efd8: test-only de-flakes (poll loops); no production change.

## Files read

- internal/daemon/AGENTS.md, internal/comm/AGENTS.md (full)
- internal/rpc/proxy.go (full handleBusSubscribe/handleBusPoll), groups.go (full mutation + read paths), reasoning.go (save path), server.go (HasMethod hunk), chat_submit.go (buildAck)
- internal/agent/handler.go (handleRequest 975-1175, publishTurnTerminal), turn_registry.go (Register/ClaimDispatch), turn_watchdog.go (reap emit), executor.go (gate bracket + tool timeout)
- internal/daemon/components.go (hunks: 1302, 1545-1556, 3690-3740, 4013-4021, 4092, 6082-6125, 6240-6281, 7650-7660, 8052-8150, 8799-8927), tiers_engine.go (BuildTierPolicyEngine, StartWorkingTierFlush, armWorkingTierFlush), gatecapture_wiring.go (full), contact_wiring.go (Run/RunCtx/run), activity_rpc.go (findings + ring), otlp_traces_wiring.go (observer + turn sub), intake_wiring.go + spill_wiring.go (recovers), daemon.go (handler construction + reloadConfig)
- internal/gatecapture/store.go (arm/pop/resolve), export.go (formatBand); e2e/suites/jev-command-gate/capture_test.go (02e, 02e2)
- internal/comm/http/server.go (middleware 2020-2195), auth.go (rate limiter), voice.go (HandlesPath), messaging.go, voice_plain.go, activity_handlers.go
- internal/activity/ring.go (full), aggregator.go + plans.go (hunks)
- internal/metrics/otlp_trace_producer.go, otlp_trace_sampling.go, otlp_trace_exporter.go (span-id fill)
- internal/memory/tierpolicy/engine.go (Flush seam), internal/memory/working/store.go (Flush)
- internal/security/engine.go (ask arm), internal/session/thread_resolve.go
- internal/tui/events.go, internal/kanbansvc/pump.go, internal/mcp/server.go (since_seq producers)
- cmd/meept/chat_async.go (submitAndAwait, pollTurnEvents)
- tools/analyzers/mutexio/mutexio/analyzer.go (sink table)

## Commits diffed

944b0f48..70c79cff path log (133 commits total, 37 touching scope); full diffs read: 595ceb17, 257cd2e3, 2df91e9c, a634eec0, 27299173, 9c4f2554, ab6e3f0a, fe3cf5a8, c8ad84d6, 8d0d5582, f91eb882, 7494b9aa, 226a436c, 6bf29582, 38acd809, 3c7630d5, 236ec4bb, 5af9efd8. Stat-only: 52b9d689, 4b166b72 (metrics). Orphan: c5d54c9e (not an ancestor of HEAD; proxy.go half of 257cd2e3 missing at HEAD — see C-1).

## Not read

- internal/daemon/components.go in full (12k lines) — hunks only, listed above.
- internal/agent/handler.go beyond the cited ranges.
- internal/voice/**, internal/telnyx/** (voice/sms provider retry semantics for C-5 are from the handlers' own comments, not the provider docs).
- Dart GUI (no `bus.poll` caller found via grep; not read further).
- e2e suites other than the two gate-capture tests cited.
