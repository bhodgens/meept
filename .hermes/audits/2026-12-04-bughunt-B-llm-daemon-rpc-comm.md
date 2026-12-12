# Bughunt Wave Audit — SCOPE B: internal/llm, internal/daemon, internal/rpc, internal/comm

Window: `6cf106c7b..HEAD`, audited at **HEAD `b67ab87e`** (fb83d990b had already moved; every finding re-verified at the sha printed in the terminal session). Read-only audit; no source files touched.

---

## Findings

### B-01 · HIGH · #226 shutdown drain runs AFTER the metrics store closes — the drain cannot save anything
- **Where:** `internal/daemon/daemon.go:3051-3053` vs `daemon.go:3065-3082` (1d96bc0bf, verified at HEAD)
- **Evidence** (HEAD, daemon.go):
  ```go
  3051  if d.metricsStore != nil {
  3052      d.metricsStore.Close()
  3053  }
  ...
  3065  // LLM usage-store drain (issue #226): ... Wait up to a hard 2s ceiling ...
  3070  // stop. Best-effort: leftovers are logged, never fatal. ...
  3073  if d.components != nil {
  3074      drainCtx, drainCancel := context.WithTimeout(context.Background(), 2*time.Second)
  3076          d.components.LLMClient.DrainUsageStores(drainCtx)
  3079          pm.DrainUsageStores(drainCtx)
  ```
- **Mechanism:** The commit comment claims the drain runs "BEFORE the runtimes and stores stop", but `d.metricsStore.Close()` executes at :3052 — 20 lines **above** the drain block. `RecordLLMCall` is a direct `s.db.Exec` against that same handle (`internal/metrics/store.go:921`, same store object: `daemon.go:2168 metricsStore: metricsStore` = `components.MetricsStore` = the store attached via `SetUsageStore` at `daemon.go:895`). A record still in flight when shutdown begins fails its insert with "sql: database is closed", the row is lost, and `llmCallInsertFailures` increments (`store.go:950`). The 2s wait that follows therefore waits on goroutines whose writes have already failed: the fix is inert for its stated purpose and in-flight `llm_calls` rows are dropped exactly as before #226. The drain block must execute before `d.metricsStore.Close()`.

### B-02 · HIGH · refusalEventPublisher is never armed on session clones or registry loops — option-order dead seam (the #231 shape, reintroduced)
- **Where:** `internal/agent/loop.go:1718` (arm site) vs `loop.go:11340` / `loop.go:~11439` (ConfigSnapshot order); `internal/agent/registry.go:904` vs `:937` (createLoop order). Root commit 51f9d9e7c + 28d2edfe8; verified at HEAD.
- **Evidence** (loop.go:1716-1725, inside `WithResolver`):
  ```go
  if l.refusalEventPublisher == nil && l.bus != nil {
      busRef := l.bus
      l.refusalEventPublisher = func(topic string, payload map[string]any) {
  ```
  (loop.go:11340, ConfigSnapshot, near the top): `WithResolver(l.resolver),` — and (loop.go:~11439, same slice, ~100 lines later): `WithMessageBus(l.bus),`
  (registry.go:904 → :937): `WithResolver(r.resolver)` is appended **before** `WithMessageBus(r.bus)`.
- **Mechanism:** `NewAgentLoop` applies options in slice order. On every clone built from `ConfigSnapshot()` (`agent/manager.go:206` GetOrCreateWired, `agent/handler.go:4316`, `agent/dispatcher.go:4204`, `daemon/voice_employee.go:567`, `daemon/components.go:11764`) and on every registry-built specialist (`registry.go:1127`), `WithResolver` runs while `l.bus` is still nil, so the publisher-arm guard fails and `refusalEventPublisher` stays nil. `WithMessageBus` runs later but never re-checks the seam, and no other site assigns it (only loop.go:1720). `handleRefusal` then skips the publish (`loop_refusal.go:226-227 if publisher != nil`). The daemon TEMPLATE gets the publisher only because components.go happens to order `WithMessageBus(msgBus)` (:2487) before `WithResolver` (:2523). Net effect: exactly the gap #231/51f9d9e7c closed — "live daemons shipped no escalation event" — persists on every real chat, voice, dispatch, and specialist turn, while the wiring pin (which tests the template) stays green. Fix: arm the bus closure inside `WithMessageBus` (mirroring the `WithResolver` guard) or reorder the snapshot/registry option lists.

### B-03 · MED · auxiliary LLM clients are excluded from the #226 drain
- **Where:** `internal/daemon/components.go:8619` (`createAuxiliaryLLMClientWithResolver`) vs `daemon.go:3073-3080`
- **Evidence** (components.go:8619): `cli.SetUsageStore(metricsStore)` — attached to the classifier, summarizer, transcript-summarizer, extract, memory-model, planner, critic, hostile-critic, and voice-supervisor chatter clients (call sites :1804-:1941, :6108).
- **Mechanism:** `shutdown()` drains only `d.components.LLMClient` and `d.components.LLMProvider` (the ProviderManager). Each auxiliary client has its own `usageWG` and its own fire-and-forget `recordUsageStore` goroutine writing to the same metrics.db; none is drained, so an in-flight classifier/summarizer `llm_calls` row can still be dropped at stop (compounding B-01's ordering bug). MED because the window is narrow and rows are telemetry, but the commit's "count swallowed inserts" contract silently excludes this whole client family.

### B-04 · MED · auto-restart is still first-registrant-wins on shared endpoints (the RestartEnabled twin of #216)
- **Where:** `internal/llm/runtime_manager.go:1118` (`attemptAutoRestart`) and `:293`/`:375` (registration/callback); b8ac041a8 touched only the AutoStop half.
- **Evidence** (runtime_manager.go:1118): `if !ok || ep.cfg == nil || !ep.cfg.RestartEnabled {` — `ep.cfg` is the FIRST registrant's seed config (`:285-290`, `ownerProvider` assignment). `mergeProviderLocked` (:342-368) merges model keys and warns on spawn/pid_file conflicts but never folds `RestartEnabled` (or `RestartMaxAttempts`/`RestartCooldown`).
- **Mechanism:** On a shared endpoint where provider A registers with `restart_enabled: false` and provider B merges in with `true`, the health callback never restarts the shared subprocess — B's models die with no recovery. This is the exact shape b8ac041a8 fixed for `auto_stop_on_exit` (OR-fold + conflict WARN at :716-722, verified present), left unfixed for the restart policy. A legitimate restart cannot get *wedged* by the OR-fold itself (verified: `attemptAutoRestart` re-checks `m.shutdown` at :1113 and the spawn path re-checks at :973, so StopAll always wins), but this sibling gate silently disables recovery for late-merging providers. The commit's pid_file-WARN claim is verified at :354-359 (now `m.logger.Warn`), and owner-provider attribution at :1212-1215 — both as claimed.

### B-05 · MED · L2 cache hits return `llm_tier_depth` as float64 — the `.(int)` consumers silently record depth = -1; L1 and L2 Metadata are not identical
- **Where:** `internal/llm/token_cache_l2.go:150-206` (`cachedResponseWire`, 04f7c59c1) vs `internal/llm/client.go:2965` (`tierMetadataFromResponse`) and `internal/agent/loop.go` tier reader.
- **Evidence:** the wire round-trip JSON-encodes Metadata, so the Go `int` written by `stampMetadata` (`tier_policy.go:184 resp.Metadata[MetaKeyLLMTierDepth] = degraded`) returns as `float64` — the commit's own test pins this (`token_cache_l2_metadata_test.go:53 MetaKeyLLMTierDepth: float64(2)`). The consumer asserts the ORIGINAL type: `client.go:2965 if v, ok := resp.Metadata[MetaKeyLLMTierDepth].(int); ok { depth = v }`.
- **Mechanism:** Fresh calls and L1 hits (L1 stores the live `*Response` pointer, `token_cache.go:216`) carry `int` → depth recorded. L2 hits carry `float64` → the assertion fails → `tierMetadataFromResponse` returns the disabled sentinel `-1` ("no tier signal") while `llm_tier` (string) and `llm_tier_degraded` (bool) round-trip fine — producing self-contradictory ledger rows (tier present, depth -1) and diverging L1-vs-L2 Metadata, the exact class #222 was opened for. Same miss in the loop's identically-named helper. Fix: assert `float64` too (or store depth as a JSON-stable type) at every consumer.

### B-06 · LOW · `usageWG.Add(1)` can race `Wait()` when the counter is zero
- **Where:** `internal/llm/client.go:2915-2917` (also anthropic.go:319, codex.go:361) vs `daemon.go:3076` Wait.
- **Evidence:** `c.usageWG.Add(1)` runs on the request goroutine; `DrainUsageStores` may run `usageWG.Wait()` concurrently from the shutdown goroutine.
- **Mechanism:** `DrainRunningJobs` (:3016) only waits up to the drain timeout before shutdown proceeds, so a still-executing queue/delegate job's LLM call can `Add(1)` after `Wait` began with counter 0 — the documented WaitGroup contract violation ("positive delta … must happen before a Wait"); the drain can return early and the row is dropped. Narrow window, hence LOW, but the "race-free count path" claim in the commit is not strictly true. (The per-chatter fan-out in `ProviderManager.DrainUsageStores`, provider_manager.go:1933-1948, is itself correctly bounded by the shared ctx.)

### B-07 · LOW · ConfigSnapshot supervisor closure reads `l.supervisor.cfg` without `l.mu`
- **Where:** `internal/agent/loop.go:11381-11385` (28d2edfe8 hunk, verified at HEAD)
- **Evidence:**
  ```go
  func(l2 *AgentLoop) {
      if l.supervisor != nil {
          l2.SetRefusalSupervisorConfig(l.supervisor.cfg)
      }
  },
  ```
- **Mechanism:** The closures run when `NewAgentLoop` applies them — after `ConfigSnapshot`'s `RLock` has been released — and clones are built while the template may be serving turns. The adjacent momentRenderer twin in the same snapshot explicitly takes `l.mu.RLock` inside its closure ("Read under the snapshot lock"); the supervisor twin does not. Race-free today only because `cfg` is written exclusively at wiring/registry-build time; the moment `SetRefusalSupervisorConfig` is ever called on a live template (e.g. a future hot-reload), this is a data race. Hygiene.

### B-08 · LOW · `metrics.llm_call_insert_failures` expvar is registered but never served
- **Where:** `internal/metrics/store.go:59` (1d96bc0bf)
- **Evidence:** `var llmCallInsertFailures = expvar.NewInt("metrics.llm_call_insert_failures")` — repo-wide grep finds no `expvar.Handler` / `/debug/vars` mount in `internal/comm`, `internal/daemon`, or `cmd/`.
- **Mechanism:** The commit claims the counter "makes the swallow observable"; with no expvar HTTP endpoint mounted, the value is reachable only in-process. The Error log remains the only operator-visible signal. Hygiene/observability claim overstated.

---

## Verified-clean (classes checked, no finding)

- **Class 1 WIRE-CONSUMER:** the supervisor/refusal publisher emits `TopicAgentModelEscalated` = `"agent.model_escalated"` (`verification_escalation.go:37`, publisher at `loop_refusal.go:227`). The WS relay subscribes `agent.*` (2-segment, `comm/http/server.go:750`) and the legacy classification table has the exact case at `server.go:1056` → `agent_progress`; pinned by `ws_classification_refusal_test.go`. The 51f9d9e7c closure shape (`loop.go:1721`) matches the verification-escalation publisher. Topic lands; no gap (the gap is B-02's arming, not the classification).
- **Class 2 CLONE SEAM:** all five session-construction paths build from `ConfigSnapshot()` (manager.go:206, handler.go:4316, dispatcher.go:4204, voice_employee.go:567, components.go:11764) and the snapshot carries the armed block (loop.go:11383-11387); registry `createLoop` arms unconditionally (registry.go:1052-1062); daemon template at components.go:2856. Registry feed `RefusalSupervisor: cfg.RefusalSupervisor` at components.go:4447. Ephemeral verifier/plan-critic children (verification_hook.go:613, plan_critic_child.go:87) intentionally omit it (one-shot judged lanes) — not a session lane. The seam itself is fully wired; B-02 is the publisher-order defect.
- **Class 3 MAP-DIRECTION:** new maps read builder+lookups together — `partitionAutoStopLocked` keys `m.configs[pid]` with two-value assertions (runtime_manager.go:1253-1272, every caller holds `m.mu`); delegate progress closure keys `WorkerProgress` by conversation id, and `RegisterWorker` stamps `StepID: conversationID` (loop.go:4704, watchdog.go:212) — directions agree; `recordAbortLocked` dual-keys worker+step (watchdog.go:333-347); interview sink resolves conv→primary via `GetByConversationID` with fall-through (components.go:5311-5313). No inverted-key maps found.
- **Class 4 MUTEX:** `GroupsView` clones both tables under `h.mu` (groups.go:334-345); all writers are copy-then-swap under `h.mu` (`applyPolicyBinding` :828-853, `amendPolicyFSRoots` :987-1004 — `mergeFSRoots` builds a fresh array, remove builds `kept`), so the one-level clone is genuinely detached. Remaining unlocked reader `resolveCaller` (groups.go:459-471, called at :576/:653 outside `mu`) reads only `AdminAgents`/`AdminUsers`, which no writer ever mutates — no race. No I/O under `h.mu` (file write is outside, serialized by `cfgSaveMu` claimed while holding `mu`, :873-881). f8731d36b holds at HEAD; no sibling reader remains.
- **Class 6 THROTTLE-SLOT:** no new rate-limit/retry wrapper in the wave; the supervisor judge dial rides a bounded `context.WithTimeout(ctx, ResolvedTimeoutMs)` (supervisor_judge.go:308-310), never the caller's long-lived ctx.
- **Class 7 rest:** StopAll-vs-sweep spare-set asymmetry on conflicting shared endpoints (StopAll OR-folds, `endpointSparedSet` spares on ANY false-side config) is pre-existing (`runtime_sweep.go` has no commits in the window) — noted, not a wave regression; direction is conservative (spare), so no orphan is created by the fold.
- **Known-fixed guards:** rumble lazy dial (6cf106c7b, base), wav validation, ctx-cancel close-out — no window commit touched their shapes (`git log` on warm.go / transient-retry files: empty in range).
- **b57201308 batch:** all typed-nil guards verified present at HEAD (rpc server/groups/plan/proxy/dispatch_trace/mcp/chat_submit/cluster/backup_sync/projects/queue, comm http/slack/telegram/web) and the strict `ParseBool` 400 at comm/http/activity_handlers.go:185-195. b57201308's dispatch_trace.go/mcp.go receiver-variable fixes (`if s == nil`, `if h == nil`) are correct.
- **02962dfcb in-scope hunks:** daemon messaging_arming writers now use fixed-width `sms.StampTime` (:254, :325, :371-375); token_cache_l2's RFC3339Nano lexical-DELETE hazard is documented as a deliberate follow-up (token_cache_l2.go:597-606) — TTL-only harm, correctly scoped.

---

## Coverage

**Files read (current HEAD):** internal/daemon/{daemon.go, components.go (targeted regions), delegate_rpc.go, dsh_wiring.go, goal_loop_hire.go, messaging_arming.go, voice_employee.go, voice_keys.go, supervisor_wiring_test.go, planner_interview_sink_wiring_test.go}; internal/llm/{client.go (targeted), anthropic.go, codex.go, provider_manager.go, providers.go, runtime_manager.go, runtime_sweep.go, health_checker.go, token_cache.go, token_cache_l1.go, token_cache_l2.go, cache_key_builder.go, tier_policy.go, supervisor-related none}; internal/rpc/{groups.go, delegate_children.go, dispatch_trace.go, mcp.go, server.go (setter), plan.go, activity_handlers.go}; internal/comm/{http/server.go (classification + relay regions), http/eval_handlers.go, http/activity_handlers.go, slack/interactions.go, telegram/bot.go, web/auth.go}; internal/agent/{loop.go (WithResolver, ConfigSnapshot, voice-delta, supervisor regions), loop_refusal.go, supervisor_judge.go, supervisor_hook.go, supervisor_actions.go, supervisor_fleet.go, registry.go, manager.go, handler.go (clone site), dispatcher.go (clone site), watchdog.go, delegate.go, delegate_rpc regions, verification_escalation.go, topics}; internal/services/groups_service.go; internal/session/{session.go, store_sqlite.go (identity readers)}; internal/metrics/store.go; internal/config/{schema.go (Groups + supervisor blocks), config.go}.

**Commits fully diffed (20):** 51f9d9e7c, 28d2edfe8, ea1f38f37, 531410ad2, f2d6b50af (tests only), 50b5c5542 (daemon hunk), 1d96bc0bf, b8ac041a8, 04f7c59c1, b57201308, 12015a2da (stat + goal_loop_hire regions), 02962dfcb (in-scope hunks), bab37202a (voice_keys hunk), f8731d36b, 422120f51 (tests only), c8318c34a (tests only), 7cb64b76a (tests only), 8892bde23 (in-scope hunks), d865307a2 (metrics hunk; agent files out of scope B), 618ec74c7 (all five files internal/agent — outside scope B packages; listed, not audited).

**NOT read:** internal/llm full bodies of client.go/anthropic.go/codex.go (targeted regions only — streaming retry internals, warm lane); runtime_sweep.go beyond Find/spare regions; internal/comm WS hub filter internals beyond the classification switch and relay path; internal/daemon/components.go in full (targeted wiring regions only); all e2e suites; test files read only via diffs (no test-only audit); internal/voice*, kanban, queue packages (out of scope); the dirty working-tree hunks (config/meept.json5, internal/config/schema.go, docs/generated/*) per instructions — schema.go reads above are `git show HEAD:` equivalents confirmed unmodified for the read regions (git status shows schema.go dirty; the SecurityGroupsConfig/refusal_supervisor regions were read from the working file and cross-checked against the wave diffs for these structs, which did not touch them).
