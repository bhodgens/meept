# internal/agent/AGENTS.md

Guidance for AI agents working in `internal/agent/`. Referenced from the root
AGENTS.md; full chat-path contract prose moved here from the root file. Update
both in the same commit per the root maintenance rule.

## Chat replies must be honest and user-shaped

The chat path (sync dispatch and task-completion events) is the user's
only window into the daemon. These contracts were added after the
2026-09-04 naive-user comparison (docs/plans/chat-dispatch-ux/) and
are guarded by `scripts/e2e-naive-user-chat.sh`:

- **Turns are asynchronous; acks are immediate.** chat.submit acks a turn
  in milliseconds (turn_id + conversation_id); the result arrives via the
  turn.terminal bus event (Plan: docs/plans/20260916-async-turn-migration).
  The blocking `chat` RPC is a legacy opt-in (`orchestrator.
  sync_chat_enabled=true`, default false): task-dispatched turns then
  block up to the stall-based sync-wait ceiling and may return the
  "still running" stub — `waitForTaskCompletion` (internal/agent/handler.go)
  returns the terminal step's `Result`, never the stub except when every
  step result is empty or the store errors. The ceiling is stall-based by
  default (orchestrator.sync_wait_stall, 0 = enabled: the degraded reply
  fires after ~2m of no task-state/step-set change, hard cap
  orchestrator.sync_wait_max = 30m, and the daemon raises the chat proxy
  timeout to max(120s, sync_wait_max + 15s) to match); a negative
  sync_wait_stall restores the legacy fixed 110s elapsed ceiling.
  Under the default, no path can return the stub. Stalled async turns are
  reaped by the turn
  watchdog and surface as failed terminal events.
- **Errored steps never pass review.** `ReviewStep` gates on
  `stepHasError` before every policy path; a task with any failed step
  finalizes `StateFailed` and its `task.completed` payload carries
  `"status": "failed"` plus the error text as `result`.
- **Step jobs run in the session's directory.** `resolveStepWorkingDir`
  resolves WorktreePath > ProjectPath > session `DetectionContext.CWD`
  > "". Never fall back to the daemon's CWD (see also the os.Getwd
  rule in the root AGENTS.md).
- **Chat turns always resolve a working directory.** `session.ResolveWorkingDir`
  (internal/session/working_dir.go) is the single precedence for the
  session-bound sources — `WorktreePath > ProjectPath > DetectionContext.CWD`
  — and the chat path binds it at turn start in `ChatHandler.sessionLoop`,
  then falls to the configured default (`daemon.default_working_dir` via
  `SetDefaultWorkingDir`, unset today) and finally to the actionable
  `tools.ErrNoWorkingDir`.
- **Projects are scoped PER SESSION; there is NO global active-project
  fallback.** A session resolves its OWN binding only. `ProjectManager.GetActive`
  is never consulted at turn start or at dispatch — the
  `SetActiveProjectPathResolver` seam and the `WorkingDirFromActiveProject`
  source were REMOVED, not merely left unset. Every session carries its own
  project: session creation (both the services path and the RPC
  `session.create` path) binds the explicit `project_id`, else the client
  CWD (resolved into a project by `CreateOrResolve`), else leaves the
  session UNBOUND; an unbound session is logged at Warn and its filesystem
  tools return `tools.ErrNoWorkingDir`
  ("no working directory for this session; pass an explicit path") — a
  detectable sentinel (`tools.IsNoWorkingDir`), never the bare
  `no path specified` that made the model retry until the cycle guard
  aborted the turn (fresh-rig daemon11, 2026-09-13). Never synthesize a
  project (`EnsureDefault` is not for session binding) and never use the
  daemon's own CWD. The client detection context is PERSISTED
  (`detection_context` column; `Store.SetDetectionContext`) so a session
  created with `meept session create --cwd DIR` still resolves DIR at turn
  time after a daemon restart, from the store alone.
- **Machine-shaped output never becomes a reply.** `RunOnceWithParts`
  applies `applyReplyGuard` — raw `platform_*` tool dumps, agent
  rosters, and status JSON are replaced with user-language fallbacks.
  On the loop seam the replacement first earns ONE bounded rewrite
  retry (`guardRetried`, reset per turn): the machine-shaped reply
  plus a user-role rewrite nudge re-enter `reasoningCycle` once, and
  only a second guard trip (or an errored retry) ships the canned
  line. The handler choke point (`handleChatRequest`) stays
  single-shot — it cannot continue a loop.
  **Spoken-lane superset (defect A, 2026-11-10):** the text lane
  DELIBERATELY ships the loop's honesty label
  (`[unverified: no tools were executed this turn]`,
  `TestChainStability_NudgeBudgetRecovery`) — readable in chat,
  garbage read aloud by TTS (recorded leak: the secretary's spoken
  reply carried the label + evidence-template vocabulary
  `tool_call_id`/`success=true`/`memory_id`). `SpokenReplyViolation`
  (voice_spoken_guard.go) is the voice adapter's classifier: the
  shared shapes PLUS spoken-only markers, with the same one-bounded-
  rewrite posture (`RunVoiceSpokenRewriteRetry`, canned speakable
  line on a second trip). The shared detectors stay byte-identical;
  the seam is `loopTurnRunner.Run` (internal/daemon/voice_employee.go),
  NOT `RunOnceWithParts` — the chat lane shares that seam and its
  pinned label-delivery posture must not change. The Validation &
  Escalation anchor also drops its JSON evidence-format TEMPLATE for
  zero-tool definitions (`AgentConfig.OmitEvidenceFormatTemplate`,
  set by the voice persona stamp) — a tools-less employee echoing the
  template into a spoken reply was the leak's root cause; chat/task
  anchors ship unchanged.
  **Clock-stamp boundary (C-6, 2026-11-11 bughunt):** the voice lane's
  `[Context: current date/time is ...]` clock stamp rides OUTSIDE the
  `<<<USER_INPUT>>>` boundary, trusted scaffolding only when its
  PRODUCER declares it — the voice turn runner passes the raw spoken
  prompt plus `WithVoiceClockStamp(ctx, stamp)` and the loop prepends
  that exact (shape-validated) stamp via
  `Orchestrator.WrapVoiceStampedUserInput`; a chat-lane caller who
  pre-stamps their own prompt gets no seam, so their forged bracketed
  context line is bracket-escaped INSIDE the boundary like any other
  user text.
- **Prompt scaffolding never renders to the user.** Step descriptions
  carry the strategic planner's session-context injection
  (`strategic.go`: `## Session context ...` block + `## Your Task`
  header). Every user-facing render of a step — the task-completed
  card (`formatTaskCompletedMessage`), the async ack's subtask list
  (`FormatEnhancedAsyncTaskAck`), and the payload summary
  (`tactical.buildResultSummary`) — passes descriptions through
  `StripPromptScaffolding` and step results through
  `StripClaimsEvidenceOrProse` (the machine `{"evidence":[...]}`
  envelope is prose-recovered, never shown raw). Live defect
  2026-10-22: both leaked into the chat reply verbatim.
- **Completion events are deduplicated by queue-job state AND execution
  attempt.** Jobs keep the same ID across retry/requeue; `OnJobCompleted`
  drops a completion whose queue job is no longer
  `claimed`/`processing`/`completed` (`completed` is fresh — the queue sets
  it before publishing the event). Queue-side, `Store.Complete` rejects
  non-claimable states with `ErrJobNotClaimable` and `PersistentQueue.Complete`
  does not publish the event for them; the HTTP/RPC surface maps that error to
  409.
  State alone is not sufficient once a cluster reclaim can reset a
  still-executing job to `pending` and another worker re-claim it: state then
  reads `claimed` while the in-flight worker holds the OLDER attempt, so the
  guard asks the ATTEMPT question via the optional `completionFreshChecker`
  capability (`CompletionIsFresh(ctx, jobID, claimToken)`, satisfied
  structurally by the queue). The queue owns the authoritative predicate —
  never re-implement the token/state rule in `internal/agent`. A queue without
  that method falls back to the state-only test, so the guard is correct under
  both shapes, and a requeued/failed job is rejected by both. When the job
  cannot be read (`ok=false`) the guard fails OPEN: dead jobs cannot be
  completed.
  The capability MUST be forwarded on every real queue type, or the guard is
  dead code (bughunt H2): `Store.CompletionIsFresh` existed but
  `PersistentQueue` held `store` as an unexported field without embedding it, so
  the method never reached the queue's method set and the assertion always
  failed. `PersistentQueue` and `ClusterQueue` both forward it now, and
  `TestQueueExposesAttemptCapabilities` asserts the real types satisfy it — a
  hand-rolled test double that declares the missing method cannot catch this.
  `queue.job.completed` carries `claim_token`, so the guard asks the
  token-exact question rather than degrading to the state-only one; an empty
  token (an older publisher) still falls back correctly.
- **Quota failures surface to the user.** Terminal
  `*llm.QuotaResetError` in a step job publishes the existing
  `agent.quota_wait` event and appends a user-language quota sentence
  to the stored step Result. Quota is still never an alias failure and
  never re-queued through the tactical retry gate.

## Agent → model binding precedence

`modelRefForAgent` (registry.go) resolves an agent's loop model reference with
this precedence chain:

1. **`model:`** in the AGENT.md frontmatter (direct ref or alias) — always wins.
2. **`model_alias:`** in the AGENT.md frontmatter — names a models.json5 alias
   independent of the agent id. It is returned WITHOUT a `HasAlias` pre-check:
   the resolver's own alias resolution errors visibly if the alias is missing
   (a Debug log fires so a typo is diagnosable). Never silently fall back when
   the alias is unknown.
3. **Same-id alias** — `resolver.HasAlias(spec.ID)` (the compatibility default;
   the coder/planner/analyst aliases exist for exactly this).
4. **`''`** — global default model client. The fall-through is VISIBLE: the
   createLoop call site logs one Info line per loop creation ("agent X: no
   model or alias binding; using the global default model").

The dedicated `planner_model` slot override (registry.go ~line 622:
`plannerChatterLive(r.plannerChatter) && spec.ID == config.AgentIDPlanner`
blanks the modelRef) sits ABOVE this alias lane for the planner ONLY — do not
change that behavior. `model_alias` is a scalar frontmatter field: discovery
shadowing takes the higher tier's value outright (no union merge like the
additive fields).

## Output-filter gate order and retry caps

The post-step pipeline order is FROZEN: result → claim-vs-evidence marking →
output filter chain → evidence validation → ReviewStep → adversarial
verification — it never swaps (docs/workflows/output-filters.md). Filter
rejections consume `FilterRetryCount` (cap `max_filter_retries`) and never
validation retries, and vice versa. Every filter action logs
`stage=output_filter` with `action=pass|rewrite|fail|rejected_exhausted`.

## A strict-completion park stops the Ralph loop

Issue #293(b). HI-1 (`completion_strict=true`, the shipped default) may not
complete a task whose terminal steps carry no reviewed evidence: tactical's
D1 gate (and `Registry.CompleteJob`'s D3 predicate) parks the task at
`awaiting_approval` instead. A park is a HUMAN WAIT, not a stalled attempt —
`RalphLoop.CheckCompletion` returns `(false, nil, false)` for
`StateAwaitingApproval` (one Info line, no replan, no evidence re-run) and
`TriggerReplan` refuses the same state, so the 3-attempt cap can never turn a
park into "could not verify the work after N attempts". `TurnWatchdog`'s C7
exemption keeps the turn un-reaped, and the park surfaces through the existing
approval surfaces only — the `task.pending_approval` publication and the
`attention.list` `task_approval` item (state-derived, never a new topic).
This includes review-disabled deployments (the reconciled #293 semantics,
owner ruling 2026-12-21): their steps carry the persisted `review_waived`
audit stamp (migration 33), but the stamp is an audit record ONLY — it never
bypasses D1 or D3, so review-disabled turns park at the approval gate by
design; the evidence logic for every NON-parked task is unchanged. Pinned by
`e2e/suites/harden-completion/`
(`TestStrictPark_ReviewDisabledTurnParksAtApproval`) with `agent.review.enabled=false`
and an explicit `agent.completion_strict=true` overlay.

## Reasoning never persists in conversation history

Every assistant message entering a `Conversation` passes through
`llm.StripThinking` before append (`AddAssistantMessage`,
`AddAssistantMessageWithToolCalls`, and once in `RestoreFromMessages` for
legacy history). Inline `<think>` reasoning on inline-tag wire forms
(llama.cpp `reasoning_format:"none"`, mlx_lm) therefore never replays in
multi-turn context — stale reasoning in history degrades deepseek-style
models (plan tree docs/plans/20261007-reasoning-history-strip). Tool call
arguments are data, never stripped; empty-after-strip content stays (it may
carry ToolCalls). The strip is silent and unconditional: it is not a retry
lane, not a filter rejection, and consumes no retry counter. Separate-channel
reasoning (`reasoning_content`/`reasoning`) was already safe — the client
parses it into `Response.Reasoning`, which never enters history.

**Bounded voice exception (2026-11-12, reasoning-token retention):** the
DAEMON voice lane (`internal/daemon/voice_employee.go`) retains the LAST
captured `Response.Reasoning` per session in a bounded side slot
(`maxPriorReasoningBytes=4000`, latest-wins, never appended to history)
and injects it into the NEXT voice turn's SYSTEM prompt as optional
scaffolding ("Prior reasoning (internal context)"), so the model can use
prior reasoning to understand the conversation without stale chain-of-
thought replaying in transcript. The slot is NOT history: `AddAssistantMessage`
still strips, the reply/transcript stay byte-identical, reasoned text never
reaches TTS, and chat lanes never arm the capture (opt-in via
`agent.WithReasoningSink` — no sink = the pre-retention drop, unchanged).

## session_id vs conversation_id

`session_id` (primary key, e.g. `session-abc123`) and `conversation_id`
(internal, e.g. `conv-xyz789`) are distinct identifiers. The Flutter client
sends `session_id` as `conversation_id` in chat requests. WS subscriptions use
`session_id`. Bus events carry `conversation_id`. New event/filter/routing code
MUST handle both. The WS filter in `internal/comm/http/server.go` falls back
from `session_id` to `conversation_id` — preserve this.

## Parked-turn persistence: every row has exactly one owner (C-K1)

Persisted parked turns (`park_store_sqlite.go`, table `parked_turns`) carry an
`owner` column — the ONE parker allowed to Save/Load/resume the row
(`quota-watcher`, `throttle`, `gate`, `episode`). Kind scoping alone is NOT
an identity boundary: the quota watcher's inner parker and the daemon's
throttle parker share `ParkKindChat`, and a kind-only Load re-armed each
into the other's queue — with the overlapping quota/throttle payload keys a
foreign row decoded "successfully" and the message executed twice (C1
CRITICAL). Rule: any parker wired with `SetParkPersistence` MUST also call
`SetPersistenceOwner` (before `Start`) with its owner string, and the quota
resume decode stays strict (unknown fields / malformed payloads DROP with a
warn — never resume). Unknown `class` values drop the row at Load; they are
never silently mapped to quota.

**Backend seam (C-A1, tree 20261110-parked-turns-as-jobs):** `SetBackend`
routes ALL persistence traffic (Park Save, drain Delete, re-arm LoadOwned,
Start Arm) through a `parkBackend`, which REPLACES the store path (never
mirrors it — the wired store only derives park keys and stays empty);
`SetBackend(nil)` is nil-safe and the no-backend default path stays
byte-identical, with backend-mode drains on the real clock (the seam's
`LoadOwned` carries no `now` param). Give-up/attempt-cap logic stays in the
TurnParker, never in a backend. **Queue backend (C-A2, leaf 02):**
`parking.queue_backend=true` swaps the store path for a `QueueParkBackend`
over the job queue — a `parked_turn` jobs row per park with the record
JSON payload (`park_key` + `owner` explicit), wake time in `next_retry_at`,
and the C-K1 owner verbatim in `claimed_by` (`park:` naming space); rows
carry a far-future `due_at` sentinel so worker pools can never claim them
and give-up can never reach dead_letter. Flag off = no `SetBackend` call
= byte-identical sqlite path.

## Classifier boot readiness: no silent degradation during the boot window

The RPC socket serves `chat.submit` BEFORE the F-D8 classifier-boot gate
resolves (deliberate: `ContainerManager.StartAll` is async so slow model loads
do not delay socket readiness). A chat in that window used to dial the
still-spawning classifier, fail, arm a 60s unavailability cooldown, and
silently degrade to `heuristic_fallback` routing (live defect 2026-10-22:
confidence 0.55 wrong-agent answer). `agent.ClassifierBootReadiness` is a
one-shot signal created in `Run()` before listeners start and wired onto the
Dispatcher's LLMClassifier + IntentAnalyzer (`SetClassifierBootReadiness`):
`Classify`/`ClassifyMulti` and the analyzer wait (bounded, ctx-cancellable,
default 90s) while the gate is open; `SignalReady` releases waiters to
full-fidelity classification, `SignalFailed` releases them into the ordinary
attempt/degrade path — a warmup failure NEVER hard-fails a turn. Steady state
costs one non-blocking channel read. New classifier construction sites on the
daemon boot path need the setter wired (the eval-only site in
internal/eval/classifier_benchmark.go deliberately has no boot wiring).
