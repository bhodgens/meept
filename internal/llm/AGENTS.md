# internal/llm/AGENTS.md

Guidance for AI agents working in `internal/llm/`. Referenced from the root
AGENTS.md; full-quota-policy prose moved here from the root file. Update both
in the same commit per the root maintenance rule.

## Quota errors are not failures (quota-reset-resilience)

The quota subsystem (`docs/workflows/quota-resilience.md`, plan in
`docs/plans/quota-reset-resilience/`) has invariants that cross package
boundaries:

- **Quota is not a health failure.** A `*llm.QuotaResetError` must NEVER
  reach `Resolver.RecordAliasFailure` — the agent loop's quota branch
  (`internal/agent/loop.go`) tracks the episode, marks `BlockQuotaEntry` +
  `BlockQuotaCredential`, and returns BEFORE the failure path. Quota blocks
  live in separate Resolver state (`entryBlocks`/`credentialBlock` on
  `AliasHealth`) and lazily clear only after expiry + a successful call.
- **Never short-retry a quota error.** `QuotaResetError` implements
  `NonRetryable`; every client retry loop (openai non-streaming/streaming,
  openai streaming-delta, anthropic non-streaming/streaming) has an
  explicit `errors.As` quota early-exit BEFORE the
  `RateLimitError`/retryable-status checks. A new retry loop must
  preserve this — a 429 quota window is hours, and the default
  3-attempt loop would burn it. (`CodexClient` classifies every
  transport failure through `codexErrorFromResponse` in one place and
  has no per-status retry loop, so it needs no such early-exit; its one
  retry wrapper re-dispatches ONLY the empty-completion lane.)
- **Transient-transport re-dial lane (per-model `transient_retries`).**
  A connection-level death (EOF/reset with NO HTTP status - the proxy
  worker-kill shape) re-dials the SAME provider inside one outer attempt,
  up to `ModelConfig.TransientRetries` (models.json5 `transient_retries`,
  default 0 = byte-identical to the pre-feature single-shot transport
  handling). The lane lives in the three OpenAI retry loops via
  `doRequestRetryTransport` / `doStreamRequestRetryTransport` (client.go):
  it funds ONLY the no-status transport class after the refusal/quota/
  overflow/empty early-exits (and never a `NonRetryable()`-declaring
  error, the L3 belt-and-braces guard), never a dead ctx, and the
  streaming twin carries a DUPLICATION GUARD — a stream that already
  delivered content, REASONING, or tool-call deltas is never re-dialed
  (a second answer would concatenate; the B-03 resume path owns that
  shape — H7: reasoning deltas count, savePartialState saves them).
  A re-dial does NOT consume a shortRetries attempt and does NOT record
  an alias failure while budget remains; exhaustion returns the raw
  transport error to the classification switch, which returns it (default
  branch) exactly as the pre-feature code did. BUDGET MATH (M2): the
  lane re-arms every outer attempt, so the worst case is
  shortRetries x (1 + TransientRetries) provider dials, NOT
  shortRetries + TransientRetries; pure transport storms cost 1 + N in
  practice because the exhausted error exits at the default branch. The
  budget is the SERVING model's (M1): `WithResolvedModel`/
  `WithModelOverride` carry TransientRetries alongside identity/prices and
  `withRequestModelOverride` folds it into the effective copy. The
  streaming retryState is re-created per outer attempt (L4) so stale
  partial state from a cancelled attempt cannot suppress a later
  legitimate re-dial, and a died streaming attempt writes a failure-shaped
  metrics row (M3). Pinned by `client_transient_retry_test.go` (unit)
  and `e2e/suites/continuity-regressions/transient_retry_test.go`
  (manifest continuity-regressions-11/12).
- **Empty/whitespace completions are provider flakes, not fatal errors.**
  EVERY client classifies them, not just the openai ones: a 200-OK body
  that produces no answer — blank or whitespace-only text, no tool call,
  no reasoning — is `ErrEmptyResponse`, not a success with empty
  content. Per-client sites:
  - openai non-streaming: `parseResponseWithTools` (trimmed; leading
    whitespace on real content passes byte-identical, so agnes-2.5-flash's
    `"\n\nok"` is never misread as empty);
  - openai streaming-delta: the stream terminator, same trim rule over
    content + reasoning;
  - anthropic: `classifyAnthropicEmpty`, shared by the non-streaming
    `parseResponse` and the streaming `buildResponseFromBlocks`. It
    judges the RAW answer text (pre `[Thinking]/[Response]` decoration),
    so a thinking-only reply classifies, and it exempts any reply
    carrying a `tool_use` block — the tool call IS the answer;
  - codex: `parseResponse` and `parseResponsesSSE`, judging
    output_text + reasoning together and exempting `function_call`.

  Every retry loop re-dispatches the sentinel IMMEDIATELY within the
  short budget — no plan sleep, a served-but-blank body is not a
  rate-limit window — and surfaces the BARE sentinel on exhaustion
  (never a wrapped `ClientError`), so it is an alias failure: the agent
  loop's generic branch records it and rotation lands on the local
  fallback instead of completing the turn with garbage. The loops:
  openai `Chat` / `ChatWithProgress` / `ChatWithDeltaCallback`,
  anthropic `Chat` / `ChatWithProgress`, and codex's
  `doRequestWithEmptyRetry` (its single wrapper covers both the
  non-streaming and the streaming-delta caller, and retries ONLY the
  empty lane — every other codex failure keeps the single-shot shape so
  a 429/quota window is not double-retried).

  Ordering is load-bearing: the refusal/quota/overflow early-exits keep
  precedence over the empty branch, at both the loop level and the
  parser level (anthropic's `stop_reason:"refusal"` is detected before
  `parseResponse` runs, so a refusal with no text is a `RefusalError`,
  never an empty retry). A new client or a new retry loop must preserve
  that ordering, and exhaustion must return the bare sentinel by
  POINTER identity — `errors.Is` also matches through a wrap, so it is
  not a sufficient pin.
- **All-blocked is a distinct error.** When every alias candidate is
  quota-blocked, the Resolver returns `ErrAllModelsQuotaBlocked` — never a
  blocked model.
- **Endpoint-level cooldown identity (tree 02 leaf 04, D10).** Timeout
  cooldowns key on the base endpoint — `EndpointKey` = host + credential
  fingerprint — and their state lives ON THE RESOLVER
  (`Resolver.endpointBlocks`), never on `AliasHealth`: a timeout on
  `openai/model-1` (medium alias) must also skip `openai/model-2`
  (thinkhard alias), and per-alias state cannot deliver that cross-alias
  shared fate. A throttled/timed-out model's endpoint is blocked for the
  alias `timeout` base (30s default), cleared lazily after expiry + a
  success (same single lazy-clear pattern as quota blocks). Alias-level
  timeout blocks arm ONLY when the alias config declares `timeout:`
  explicitly, and only on consistent same-member consecutive failure
  (doubling capped at 4× base). When every candidate is endpoint- or
  alias-blocked, the Resolver returns the DISTINCT
  `ErrAllEndpointsBlocked` — check with `errors.Is`, never string
  matching. Precedence: quota blocks > endpoint blocks > alias blocks.
- **Refusal is not a failure.** A `*llm.RefusalError` must never reach
  `Resolver.RecordAliasFailure`; the loop's refusal branch
  (`internal/agent/loop_refusal.go`) re-dispatches once to the agent's
  `refusal_model` (per-agent AGENT.md spec field, else the global
  `models.json5` slot; default off) and surfaces the refusal if the
  fallback also refuses. One hop only, never rotation.
  `ProviderManager` treats refusals the same way: no `recordFailure`, no
  rotation — it returns the refusal so the loop's one-hop policy owns it.
  A refusal is not free: the provider-reported usage rides on
  `RefusalError.Usage` and is ledgered before the refusal surfaces. The
  fallback pin (persistent override + staged config) clears at the start
  of the next fresh turn (`clearRefusalFreshTurnState`); the global
  refusal_model slot propagates to session clones via
  `ConfigSnapshot`/`WithGlobalRefusalModel` and to registry-built
  specialists via `RegistryConfig.GlobalRefusalModel`.
- **Alias selection is request-scoped; the ledger records the server.** The
  Resolver is the only component that picks a model, and its decision travels
  WITH the request via `llm.WithResolvedModel` (never by mutating shared
  `ProviderManager`/`Client` state — the manager is shared by every session).
  `ProviderManager` reorders the named provider first for that call only,
  keeping the rest as failover tail; the serving client — OpenAI-compatible
  `Client`, `AnthropicClient`, and `CodexClient` alike — uses the resolved
  model id on the wire and in the `metrics.db` `llm_calls`
  `provider`/`model_id`, so the ledger names the provider/model that actually
  served the call, not the caller's configured default. Turns that resolve no
  alias keep health/cost/priority ordering byte-identical.
- **Model-selection precedence: user directive > alias resolution > default
  ordering.** A user's reassignment directive (dispatcher / PrepareNextTurn
  hook) travels its OWN request-scoped channel, `llm.WithModelOverride`, and
  `llm.requestModelOverride` ranks the channels explicitly — the user
  directive beats the alias resolution regardless of option-append order
  (chatWithFailoverRaw appends the alias option AFTER caller opts; append
  order must never decide precedence). With a `ProviderManager` chatter the
  directive works per-request too: reasoningCycle stages the resolved config
  (`pendingModelOverrideConfig`) and chatWithFailoverRaw stamps it onto the
  call, and the one-shot override is cleared after that turn. Every client
  type that observes a selection names the actually-serving provider/model in
  the ledger.
- **Deferral parks at the handler, mirroring budget.** `ChatHandler`
  parks quota-interrupted turns in `QuotaResumeWatcher`
  (`internal/agent/quota_resume.go`, the quota twin of
  `BudgetResumeWatcher`/`ParkedTurn`) and auto-resumes them at
  `min(unblockAt, now+MaxWait)`. Turn-level deferral is the wired
  mechanism; task-checkpoint-level deferral is a documented deviation.
- **State machine must stay reachable.** `agent.StateQuotaWait`
  ("quota_wait") is a legal transition target from all active states and
  Idle; the tracker drives it via `SetStateSetter` → `SafeTransition`.
  Adding an AgentState without a transition-table entry makes it
  unreachable (safe-by-default table rejects unknown states).
- **Surfaces consume the event, not the RPC.** `agents.list`/`agents.get`
  do not carry quota fields; TUI/GUI quota state arrives solely via
  `agent.quota_wait` bus events (WS type `agent_progress`). Restarting a
  client mid-episode shows base status until the next event.
- **No turn hangs on a provider wait — universal parking (tree 03,
  DECISIONS.md D9).** Every turn type (chat, goal-loop episode,
  specialist agent, queue job) PARKS on a classified provider wait
  instead of blocking or failing: the turn's re-entry data goes to the
  ONE shared `agent.TurnParker`, the agent/model slot is released, and
  the parker resumes the turn when the schedule allows. Throttle waits
  REUSE the `quota_wait` state (`agent.StateQuotaWait`) — no
  `StateThrottleWait` exists — with the reason payload
  ("throttle_wait" / "throttle_resumed" / "throttle_give_up") and the
  wait label ("quota_wait · throttle retry HH:MM") carrying the class.
  A wait beyond MaxWait never parks: throttle surfaces
  `ThrottleGiveUpError` (D8) and quota escalates to `blocked` at 24h.
  Park/resume/give-up events ride the existing `agent.quota_wait` topic
  (`agent.ParkTurnEvent` payloads with a `class` key) — never a new
  topic prefix — so the WS `agent.quota` classification above keeps
  every park event on `agent_progress`. Advisory-budget breaches
  (sovereign-router-parity leaf 08, `llm.budget.mode: "steer"`) reuse the
  SAME topic with `class: "budget_advisory"` — one signal per breach
  episode, and steer never returns a `BudgetExceededError`.
- **Slot priority is a ChatOption, two tiers only (tree 04 leaf 03,
  D11).** Model-concurrency slots are gated by `slotGate`
  (`internal/llm/slot_gate.go`), not a raw channel: interactive chat
  turns pass `llm.WithPriority(true)` and jump background waiters
  (starvation-guarded: 3 interactive grants → 1 background). Priority
  is request-scoped ordering ONLY — never serialized into payloads, and
  never inferred from the queue job's `Interactive` flag (that flag is
  queue-layer, stamped at enqueue; the slot gate reads the calling
  turn). New client transports that honor `max_concurrency` must go
  through `acquireConcurrencyLimit` so they inherit the two-lane
  behavior.

## Alias reachability audit and pool-exhaustion errors (2026-10-23 outage)

- **The audit runs at boot AND at doctor time — keep the twins in sync.**
  `AuditAliasReachability` (`alias_audit.go`) checks every `model_aliases`
  member against the `buildProviderConfigs` registration rules (provider
  exists, not in `disabled_providers`, `apiKey != "" || noAuth`). The
  daemon (`components.go`, after `registerOAuthProviders`) passes its
  ACTUAL pool membership as the `registered` map, which OVERRIDES the
  static predicate per provider — that is what makes dynamically
  OAuth-registered providers count as reachable and boot-skipped ones
  count as unreachable. `meept doctor`'s `alias-reachability` check
  (`cmd/meept/doctor.go`) passes `registered=nil` (offline: pure static
  predicate) and reports findings as `[warn]`, NEVER `[fail]`.
- **No silent drops.** A no-api-key skip in `buildProviderConfigs` is a
  WARN when the provider is a loopback-lifecycle local runtime (it will
  never serve failover while skipped); the disabled-provider skip stays
  Debug (explicit operator choice). A request-scoped selection naming a
  provider absent from the failover pool logs ONE Warn in
  `preferRequestedProvider` and the selection is ignored — never a
  silent dead reorder.
- **Pool-exhaustion error-string contract.** `poolExhaustedError`
  (provider_manager.go) returns the bare `"no providers available"` ONLY
  for the genuinely-empty-registration case; when providers ARE
  registered but EVERY credential is quota-blocked, the error says
  `"all N provider credentials quota-blocked (see boot alias audit)"`.
  Do not reintroduce the bare string on the all-blocked path — callers
  and logs distinguish the two by message.

## Session affinity headers, sticky rotation, and upstream teardown
(session-affinity tree; user-facing doc `docs/workflows/session-affinity.md`)

- **Headers are default-on and never sent empty.** Every OpenAI-compatible
  request path (`applyAffinityHeader` — BOTH the streaming and
  non-streaming builders, immediately after `applyExtraHeaders`) and every
  Anthropic request path (`applyAnthropicAffinityHeader`) sets
  `llm.session_affinity.header` / `.anthropic_header` when the request
  carries a non-empty session scope and no explicit `extra_headers` entry
  with the same key (extras win per key — Contract 3 precedence). An
  empty scope or an empty configured header omits the header entirely.
  The `${session_id}` sentinel substitution in `applyExtraHeaders` is
  independent and unchanged. Codex keeps its wire-mandated
  `session_id` header. Config reaches clients ONLY through
  `SetSessionAffinityConfig` (daemon wiring / ProviderManager
  propagation, mirroring `SetFailurePolicyConfig`) — clients never read
  config directly.
- **The header value is the turn's ACCOUNTING session id**
  (`chatOptions.sessionID`, stamped by `chatWithFailoverRaw` from
  `turnAccountingSessionID`; leaf 01 threads the same scope through the
  secondary call sites). Never source it from `currentSessionID`.
- **Sticky rotation precedence is frozen** (Contract 4): quota blocks >
  endpoint cooldowns > alias blocks > stickiness. The per-session
  endpoint map has ONE writer (`ProviderManager.reportSessionEndpoint`,
  on success, overwriting) and one reader seam
  (`Resolver.ResolveForAlias`'s resolve-time hook); the remembered
  endpoint moves to the front only when it is healthy under the SAME
  filters that gated the rotation winner. In-memory only (LRU 1024),
  never persisted.
- **Teardown is best-effort and never fails a turn, an archive, or a
  shutdown.** `TeardownCoordinator` fans archive/delete/idle events to
  adapters asynchronously; `ShutdownSweep` (daemon stop, before
  `ContainerManager.StopAll`) is synchronous under a bounded budget —
  the in-flight wait and the sweep each get the full
  `TeardownTimeout*min(8,n)` window, so the worst-case total is 2x that
  bound (deliberate: splitting would halve every healthy shutdown's
  erase window). The
  erase route is the VERIFIED `POST <base>/slots/0?action=erase`
  (pinned llama.cpp tools/server/server.cpp:286 +
  server-context.cpp:4796; the adapter strips the provider baseURL's
  `/v1` version prefix first — the slot route lives at the server root).
  `Teardown` (live events) reference-counts over the snapshot and never
  erases while other live sessions map to the endpoint;
  `SweepTeardown` (daemon stop) does NOT reference-count — every session
  ends together at shutdown, so per-session refcounting would skip every
  erase. `CloudTeardown` is the explicit no-op for non-llama endpoints.
- **Teardown identity and wiring (leaf-07 gap fixes, verified by the
  unskipped e2e proofs):**
  - `LlamaServerTeardown.Handles` accepts BOTH key shapes: the runtime
    `llama-cpp:<host>:<port>` prefix AND the resolver-snapshot
    `host|credential` shape (resolved through the manager — an
    unresolvable key claims nothing). `RuntimeManager.TeardownBaseURL`'s
    host fallback compares `endpointHost` (host:PORT, the EndpointKey
    shape) on both sides; the bare-hostname compare is the legacy
    fallback only.
  - The `RuntimeManager` MUST be constructed BEFORE the teardown
    adapters: the llama adapter captures the manager pointer at
    construction, and the later position left it nil for the daemon's
    lifetime (unit tests pass with an explicitly-constructed manager;
    only the wiring order exposes the nil).
  - `TeardownCoordinator.SetIdentityResolver` wires the
    session_id/conversation_id duality seam (root AGENTS.md): lifecycle
    events carry the PRIMARY id, the snapshot keys on the ACCOUNTING id;
    on a miss the coordinator retries under the alternate identity and
    dispatches with the SNAPSHOT id so reference counting sees the
    session's own row.
- **A plain 5xx alias failure arms an endpoint block** (GAP A fix):
  `VerdictForFailure` unwraps ANY `*APIError` in the wrap chain (the
  streaming client's short-retry exhaustion wraps the 5xx in a
  `ClientError`), and `RecordAliasFailure` arms the endpoint cooldown for
  BOTH the throttle and server-error classes. This is what disqualifies a
  dead remembered endpoint at the sticky hook — without it the resolve
  re-pulled the failed member to the front and the turn ping-ponged on it
  while the healthy peer served zero requests. Blocks expire on the alias
  timeout and clear lazily via expiry + success, like every other block
  map.
- **A failed attempt DROPS the sticky preference (ruling, issue #203)**:
  `ProviderManager.forgetSessionEndpoint` is the failure-side twin of
  `reportSessionEndpoint` — when an attempt against the REMEMBERED
  endpoint fails, `Resolver.ForgetSessionEndpointIf` compares and drops
  that session's sticky entry (compare-and-forget keeps it atomic with
  the map read; an unconditional forget would erase the preference when
  any OTHER rotated-to provider died). Stick-through-failure was
  considered and REJECTED: the endpoint-block/cooldown line above is the
  faster-recovery mechanism, and re-rotating after a real failure is
  safer than pinning a session to a flapping proxy. The swap dispatch
  registry (llamaswap_idle.go) intentionally records DISPATCH-time (not
  success-only) for TEARDOWN purposes — that registry is not the sticky
  map and does not change this ruling.

## Hang detection (canary + self-watchdog)

The llama-hang-watchdog layer (`health_checker.go` canary lane,
`runtime_manager.go` self-watchdog; user-facing doc:
`docs/workflows/runtime-hang-watchdog.md`) detects a runtime whose
`/health` answers 200 while inference is dead. Invariants — each was
pinned by the tree's gate tests (`health_checker_verdict_internal_test.go`,
`runtime_manager_watchdog_internal_test.go`):

- **The canary never touches the Resolver, the slot gate, or the ledger.**
  It runs on its own plain `http.Client` inside the health checker's run
  goroutine and writes NO `llm_calls` row — a canary probe is
  infrastructure, not a turn. Do not route it through the LLM client.
- **HUNG drives restart ONLY through the existing bool callback.** The
  HUNG edge fires exactly one `false` on `HealthChangeCallback`, so
  `attemptAutoRestart` and the `restart_policy` machinery run unchanged;
  the recovery edge fires NO bool `true` (h.healthy never flipped). The
  verdict callback (`OnHealthVerdict`) is additive: bus event + hang
  counter only, never a second restart path.
- **HUNG is its own verdict state.** An answering `/health` must NOT
  clear `VerdictHealthHung` (only a canary success can), or the verdict would
  oscillate on every health tick while inference stays dead. Canary
  failures count in `canaryFails`, separate from `unhealthyCount`.
- **The self-watchdog re-arms via `Start()` and never spawns a second
  run.** `startWatchdogLocked` is idempotent (armed by `StartAll` AND
  lazily by `RegisterConfig`); exactly one watchdog goroutine exists and
  `StopAll` stops it. A stalled run (no `RunTicks()` advance across two
  samples, process alive, checker not stopped) is re-armed through the
  checker's documented `Start()` re-arm contract — with the generation
  guard making the old run inert — never by launching a parallel ticker.
- **`SetHealthEventPublisher` is the ONLY bus seam and stays nil-safe.**
  The manager has no bus dependency; the daemon wires a closure over its
  raw `Publish` (`internal/daemon/components.go`, at ContainerManager
  construction). Every publish site no-ops while the publisher is nil,
  and the setter ignores nil. The payload keys are exactly the Contract-2
  set: `endpoint_key`/`verdict`/`model`/`detail`/`ts` — no lock is held
  across the publish call.

## Serving tiers, semantic cache, and TTFT (llm-serving-tiers tree)

- **The tier floor BOUNDS rotation; it never reorders precedence.**
  `llm.tiers` (`config.TierPolicyConfig`, mirrored 1:1 as `llm.TierPolicy`
  to dodge the internal/llm -> internal/config import cycle, same pattern
  as `FailurePolicyConfig`) arms a per-request depth limit
  (`EffectiveDepth`, default 2 when enabled) plus per-capability
  `TurnCeilings`. The rotation loops in `provider_manager.go` consult
  `tierGate.nextHopBlocked` BEFORE each dispatch (three call sites:
  provider_manager.go:569, :788, :1044); past the ceiling the typed
  `*TierFloorError` fires (wraps `ErrTierFloor` via `Unwrap()[]error`,
  `NonRetryable` — a classified terminal error like
  `ErrAllModelsQuotaBlocked`: never retried, never a completed turn,
  never parked). The one rule: **the floor consumes DEPTH ONLY.** A
  candidate skipped pre-dispatch (disabled, unhealthy, quota/endpoint/
  alias-blocked) never reaches the floor check and consumes no depth;
  the frozen precedence (quota blocks > endpoint cooldowns > alias
  blocks > stickiness, resolver.go:660-661) is untouched. Signaling
  rides per-step response metadata ONLY — `MetaKeyLLMTier` /
  `MetaKeyLLMTierDegraded` / `MetaKeyLLMTierDepth`
  (tier_policy.go:42-47) written into `Response.Metadata` on EVERY
  completed call when `Enabled && SignalDegraded`; never a new bus
  topic, never a new WS type. Disabled (nil policy or `Enabled=false`)
  = unbounded rotation, zero metadata bytes. Daemon arm:
  `applyTierPolicyToProviderManager(pm, cfg)`
  (internal/daemon/components.go:1841, wiring in
  internal/daemon/tierpolicy_wiring.go) — disabled installs nil.
- **The semantic cache sits strictly BEHIND the exact-key miss.**
  `llm.cache.semantic` (`config.SemanticCacheConfig`, schema.go:1451;
  `Enabled` default TRUE per the audit-P4 owner ruling, 2026-11-27 —
  opt-out, see docs/agents/opt-in-defaults.md) is a second-chance
  lookup: exact-key `Get` first, semantic `LookupBehindMiss` second,
  budget gate third — wired on the three chat-variant cache paths
  (client.go:1007 non-streaming, :1306 with-progress, :2995
  streaming-delta; the other exact-key cache paths client.go:1000,
  :1298, :2992 stay exact-only). The tier consults the semantic store
  only inside the exact-key-cache gate (`!chatOpts.noCache &&
  c.tokenCache != nil`), so on a default install (llm.cache.enabled
  false) it never runs at all — one more reason default-on is inert.
  Contracts (owner-accepted, P4):
  (1) READERS/WRITERS: only the chat completion paths may read or
  write the tier (semanticLookupBehindMiss client.go:536,
  semanticStoreAfterSuccess client.go:607; Warm never puts — see the
  context-warm R8 rule). NEVER SERVED: requests/answers carrying tool
  calls are exempt at three layers — store-side skip
  (semantic_cache.go:294 `response.HasToolCalls()`), serve-side skip
  (semantic_cache.go:219 store walk, :278 verify-band recheck), and the
  client seam guard (client.go:556 `resp.HasToolCalls()` → fall
  through to the live path; the tool call IS the answer).
  (2) VERIFY-FLOOR BAND: candidates scoring in [VerifyFloor, Threshold)
  are stage-2 re-embedded and direct-cosined; any verify failure
  degrades to a miss (verifyBehindBand, semantic_cache.go:262). Default
  threshold 0.95 (`DefaultSemanticCacheThreshold`, schema.go:1487-1488).
  `NormalizeSemanticCacheDefaults` (schema.go:1501) clamps values at or
  above Threshold (and negatives) to 0 = band disabled. Band selection
  is DETERMINISTIC (A3-7, da4d74fe): best in-band candidate wins by
  score desc, then key asc — never Go map order.
  (3) DEGRADATION: an enabled tier with no resolvable embedder
  (embedder_alias empty AND no memory-stack provider) degrades to
  exact-only — structurally dead cache, Warn at boot, never an error,
  never a boot failure (internal/daemon/semantic_cache_wiring.go
  buildSemanticCacheTier). Any embedder failure at runtime also degrades
  silently to exact-only, and ErrEmptyResponse accounting is untouched.
  Explicit `enabled=false` keeps the path structurally unreachable,
  byte-identical responses.
- **TTFT is the first content delta; -1 means unmeasured.** Migration
  v9 adds `llm_calls.ttft_ms INTEGER NOT NULL DEFAULT -1` via
  columnMissingGuard (internal/metrics/store.go:523-533, `Version: 9`
  at :530); `captureFirstDelta` (client.go:2211) timestamps the first
  non-empty content delta on the OpenAI-compatible and Anthropic
  streaming paths and `ttftMS` (client.go:2224) writes the record;
  `AvgTTFTMs` (store.go:911) averages ONLY measured rows. Non-streaming
  calls, exact/semantic cache hits (they short-circuit before any clock
  arm), and errors stay -1 — never write 0 for "not measured".

## Context-warm seam (`Client.Warm`, plan 20261113-filler-clips-and-context-warm phase 2)

`Warm` (internal/llm/warm.go) pre-issues a throwaway max_tokens=1,
non-streaming chat request whose ONLY purpose is planting the imminent
turn's prefix in the provider prompt cache / KV slot. Invariants:

- **Prefix identity over the real serialization path.** The request is
  built through the SAME buildChatRequest shape a real turn uses
  (system-prompt cache boundary, ToOpenAIDictWithStore rendering, stable
  tool order, prompt_cache_key, affinity header via
  applyExtraHeaders + applyAffinityHeader), so the cached prefix matches
  by construction. A divergence on ANY field silently kills the cache
  hit — that is the whole feature.
- **Zero side effects are the contract (R8).** Warm participates in NONE
  of: the short-retry budget, recordAliasFailure / endpoint / alias /
  quota blocks, the slot gate / pacer, the budget gate, semantic-cache
  put, the `llm_calls` ledger, metrics.Store records, tier signaling, WS
  relay, or session messages. It never returns a completion or an error;
  ANY failure (transport, `*QuotaResetError`, 4xx, timeout, panic) is
  DEBUG-logged and swallowed. Do not route it through doRequest — that
  function owns the slot gate, pacer, Error-level logging, and metrics
  rows.
- **One lane per client, replace-discard.** A new Warm cancels the
  in-flight one rather than queueing; a hung warm is bounded by an
  internal ceiling deadline over the caller ctx so the lane always
  releases. The completion text is discarded and NEVER logged.
- **Provider coverage.** Only the OpenAI-compatible `Client` performs a
  real warm (the llama.cpp-family serving tier). `AnthropicClient.Warm`
  and `CodexClient.Warm` are explicit no-op twins by design — keep the
  `warmDispatcher` shape every client class implements so callers never
  type-switch.
- **No alias parameter; resolution lives at the caller layer.** The frozen
  C4 signature is `Warm(ctx, messages []ChatMessage, opts ...ChatOption) error`
  (issue #142 reverted the 2026-11-16 alias-param ratification). Request-
  scoped alias resolution is the Resolver/ProviderManager lane: the daemon's
  context-warm closure resolves the alias read-only via
  `Resolver.PeekAliasForWarm` (never perturbing rotation/blocks/sticky
  state) and carries the result on the opts as `WithResolvedModel`; a bare
  `*Client` serves whatever (possibly Reconfigured) config it holds, and
  `ProviderManager.Warm` re-derives routing from the same opts. The warm
  performs NO resolution and takes no attribution label.

## Routing selection chain, posture, pool scope, spillway (sovereign-router-parity tree, 20261115)

Full user-facing map: `docs/workflows/llm-routing-quality.md`. Invariants:

- **The chain is three filters, fixed order, never a fourth** (Contract
  C1): posture -> quality -> admission, registered in `NewResolver`;
  `runSelectionFilters` returns the FIRST non-Allow verdict. Advisory
  budget is NOT a chain filter (drift-audit ruling 4) - it binds at the
  client budget gate + the PM tier steer. The chain never reorders the
  frozen precedence (quota > endpoint > alias > sticky).
- **Absent config = inert, byte-identical** for every dimension: no
  `quality` block -> floor 0; no `data_posture` -> private; no
  `budget.mode` -> enforce; no `price_group` -> untagged/invisible.
  A feature that binds when unconfigured is a defect (the flag-off
  golden test is the gate).
- **Admission fires PRE-dispatch, all three PM rotation loops**
  (provider_manager.go); `*ContextTooSmallError` is NonRetryable -
  never retried, never parked. `ContextLimit <= 0` = unknown = allow;
  never fabricate a bound. The post-hoc `DetectContextOverflowFromBody`
  classifier STAYS as the fallback lane.
- **Sensitive never reaches a non-cleared model** (C4). The
  secret_scanner match TEXT is never logged anywhere, only the count.
  `data_posture` absent = private.
- **Failure scope is the block key** (C5): `ClassifyFailure` is the
  frozen 4-arg form; 401/402/403 arm ACCOUNT blocks (sibling models
  skip), 429-with-pool-phrase arms POOL, 400/413/422 block nothing.
  Legacy `host|credential` endpoint keys keep working.
- **Shadow is read-only by construction** (C6): `ResolveShadow` takes
  `r.mu` read-side only, writes no ledger/metrics/budget/health/pin
  state. Any mutation on the shadow path is a test failure.
- **Sticky pins carry difficulty** (C8/C11): `StickyPins` is
  `map[string]StickyPin{Index,Difficulty,CreatedAt}` (leaf 07 converted
  the bare-int map - read sites use `pin.Index`, resolver.go:1472).
  A pin releases ONLY on a strictly-rising difficulty; `DeriveDifficulty`
  is pure, never a second classifier call; difficulty 0 = inert.
- **Tool-call validation keeps the empty/refusal ordering** (C9):
  `ErrToolCallInvalid` is the BARE sentinel by pointer identity,
  validated AFTER parse / BEFORE the executor, once at stream end, on
  all three clients. An empty completion is still `ErrEmptyResponse`.
  Offered-list nil = no contract = pass. WIRING SPLIT (2026-11-17,
  agent-groups F1/F7 + golden-capture regression): the exported
  `ValidateToolCalls` keeps the FULL frozen table (unknown name OR bad
  args), but the CLIENT TRANSPORT sites enforce only the arguments-shape
  half (`validateOfferedToolCalls`) — a call naming an unoffered function
  must reach the executor's audited, recoverable gates (group_deny
  decision line, unknown-tool error result, exposure recovery directive),
  never a fatal transport refusal.
- **Spillway is caller-selected and mutation-free** (C10):
  `ResolveSpillway` never touches rotation cursor, pins, or block maps;
  untagged aliases are invisible; the sort key is (cost asc epsilon-
  compare, quality desc). Price groups are tier ordering, NOT a
  multi-tenant gate.
