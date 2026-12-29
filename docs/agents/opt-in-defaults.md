# Agent Invariants: Opt-in Defaults

Cross-cutting features that are deliberately OFF by default; flipping any of
these defaults is a product decision, not a code cleanup. Referenced from the
root AGENTS.md. Update both in the same commit per the root maintenance rule.

## Memory subsystem defaults are ON (authorized, 2026-10-30)

The five memory subsystem defaults are TRUE per the memory second-brain
product decisions (plan `docs/plans/20261030-memory-second-brain/master.md`,
User decisions table, frozen 2026-10-30 — that plan is the authorization for
this flip):

- **D1: `memory.bridges.enabled` = true.** "Q1 a" — bridging facts
  (IndexRAG stage 2) generate by default now; the leaf-07 substitution
  experiment may flip it back if the eval loses.
- **D3: full default-on** ("sure", chose "enable it all by default"):
  - `memory.l0_enabled` = true — every turn records L0 lines and distills
    into L1 claims + L2 scenes on the persistent queue.
  - `memory.usefulness.enabled` = true — consolidation evicts by
    usefulness score (net votes <= -2 first, then the bottom floor).
  - `memory.epistemic.ambient_extraction.enabled` = true — turn-side
    ambient claims land in the human review queue as `status=auto`.
  - `memory.knowledge.enabled` = true — the knowledge_* tools register out
    of the box (on-demand tool access; nothing ambiently injected).

These are OPT-OUT knobs now: every one still honors an explicit `false` in
the user's config. Flipping any of them back OFF by default is again a
product decision. Not flipped (still opt-in, deliberate):
`memory.conflict.enabled` (an extra LLM call per extraction batch),
`memory.tiers.enabled` (PROPOSED below). Models-less hosts degrade by
SKIP-Warn (one Warn per distill-worker cycle, jobs stay queued, L0 lines
preserved) — documented in docs/workflows/memory.md.

## Turn journal is default-on (owner ruling, issue #259 seed 3b)

`daemon.turn_journal_enabled` flipped from opt-in FALSE to default TRUE by
the owner ruling on 2026-12-21, closing seed 3(b) of the checkpoint spike
(`plans/20261218-review-hardening/14-checkpoint-spike-results.md`, verdict
ADOPT-EXISTING). The spike rejected the flag-off posture as an answer: with
the journal off, boot does a legacy full re-run from step 0
(`TestFlagOffLegacyRerun`, e2e/suites/turn-journal/main_test.go), the exact
finding-L experience the journal exists to prevent. With it on, a daemon
killed mid-turn resumes at the NEXT step (step-granular checkpoint over
`<data_dir>/turnjournal.db`, gated by a true kill-9 e2e suite). Known
residual: multi-round turns carry a checkpoint gap after their first close
row (issue #257, open) - flag-off is still strictly worse. An explicit
`turn_journal_enabled=false` in user config restores the legacy behavior
(load-completes-over-defaults precedent).

## Kanban board and sidecar are default-on (opt-out knobs)

`[kanban].enabled` and `[kanban].sidecar_enabled` both default TRUE per the
tui-gui-consistency-fixes option-B decision (plan
`plans/tui-gui-consistency-fixes/master.md`, Q2 resolved). A default daemon
boots the board projection (store `$MEEPT_HOME/kanban/board.db`), the `kanban.*`
RPC, the `kanban_*` tools, and a loopback `meept-kanban` sidecar on
`127.0.0.1:8790` with no opt-in: the GUI reaches the board through that sidecar,
so flipping only `enabled` would leave the GUI board unreachable. Before spawn
the daemon revokes any legacy `$MEEPT_HOME/dev_key` grant from the sidecar token
store at `$MEEPT_HOME/kanban/tokens.json` (fresh installs have nothing to
revoke); the GUI mints a short-lived board-only token through the pinned HTTPS
daemon RPC `kanban.token.mint` and presents only that token to the sidecar, so
a default GUI install needs no pairing code. No anonymous/default token is
introduced and auth values are never logged.

These are OPT-OUT knobs: an explicit `enabled=false` (no store, projector, RPC,
or publishers) and/or `sidecar_enabled=false` (no child process) restores the
byte-identical pre-kanban boot. `sidecar_bind` is the ONLY way to name a
non-loopback bind (loud boot warning; TLS terminates at an operator proxy).
Flipping either default back OFF is again a product decision. Full operator
contract: docs/workflows/kanban.md.

## State mode is per-skill opt-in

`SKILL.state` execution (`internal/agent/skill_state.go`) activates only when
BOTH the skill frontmatter declares `state: true` AND `skills.state.enabled`
is true (default false). A skill declaring `state: true` with no runtime wired
falls back to the conversation path. Never force state mode on audit, debug,
or provenance tasks — for those, the history IS the deliverable (SKILL.state
§7). The state Σ uses null-deletion semantics: explicit `null` deletes a key,
a missing key leaves it unchanged.

## Phase dispatch mode is per-config opt-in

`plans.parallel_phases` (default false) preserves strict serial plan phases;
when true, phase starts are frontier-driven (artifact + dependency gating;
list order is a tiebreak only), conversationIDs stay phase-scoped
(`phase-<phaseID>-<stepID>`), per-phase worktrees are provisioned via the
orchestrator hook (leaf 03) and win in step working-dir resolution
(`internal/daemon` `resolveStepWorkingDirFor`: phase worktree > session
WorktreePath > ProjectPath > session CWD), and BudgetHierarchy phase
selection is per-phase (multi-select). Subscribers to the phase-transition
hook must tolerate `fromPhase == ""` (frontier activations have no completed
predecessor). Flipping the default is a product decision, not a code cleanup.
See docs/workflows/agent-orchestration.md (phase frontier section).

## Session aging is opt-in

`session.aging.enabled` (default false) gates the periodic sessions.db rollover
ticker (session-fidelity C-H3 / master GC10). Even when false the daemon still
builds the `ArchivedStore` facade, runs `Manager.Recover` at boot, auto-thaws
archive-resident sessions on message reads (`auto_thaw=true`), and keeps search
hot-only unless the caller passes `include_archives=true` (or the operator sets
`search_archives=true`). Flipping `enabled` to true by default is a product
decision, not a code cleanup.

## Plan compiler pipeline is opt-in

`plans.plan_compiler_enabled` (default false) gates the brainstorm
draft→seal→compile planning pipeline. When false, the legacy JSON
`spec_plan` path is byte-identical — no code may assume the draft store
(`task.Metadata["plan_draft"]`) exists. When true, the draft IS the
interview: the one-shot `task.interview` path stays only for the legacy
pipeline. `plan.seal` and `plan.draft` are RPC-only, never a bus topic.
See docs/workflows/agent-orchestration.md ("Plan compiler pipeline").

## plans.approval.require_approval defaults TRUE (opt-out, 2026-11-21)

`plans.approval.require_approval` flipped to default TRUE per the
interactive-usability report decision P1-6 (plan
`docs/plans/20261121-interactive-usability/10-plan-lifecycle-hardening.md`,
master C-6 — a ratified product decision): a fresh install without a
`[plans]` block (or without the approval block) requires explicit human
approval before a plan executes. This is an OPT-OUT knob: an explicit
`require_approval: false` in the user's config file still wins — the
loader records key presence at decode time (the absent-bool and false-bool
decodes are identical, so the sentinel is what separates them), and
`NormalizePlansDefaults` only defaults the gate when the key was absent.
In-code constructed configs behave like absent (gate on). The evolver plan
sink keeps its own unconditional `RequireApproval = true` override:
machine-origin plans always require approval regardless of this knob.

## plans.stalled_executing_sweep (duration, default 6h, 0 = off)

`plans.stalled_executing_sweep` bounds how long an EXECUTING plan may sit
with a missing or terminal-failed parent task before the daemon's
periodic sweep fails it and publishes `plan.failed {plan_id, session_id,
reason}` (leaf 10, 20261121). Default 6h; an explicit `0` disables the
sweep. The sweep never completes a plan — completion belongs to
OnTaskCompleted — and plans with live (pending/planning/executing/testing)
parent tasks are never touched. A COMPLETED parent is also left alone.

## LLM semantic cache is default-on (owner-ruled exception, audit-P4)

`llm.cache.semantic.enabled` flipped from opt-in FALSE to default TRUE
by the owner ruling on audit finding P4 (ruling 2026-11-27; the audit
finding, not issue #172 which tracks an unrelated quick-plan symptom).
This is the deliberate exception to the opt-in doctrine of this document,
safe because the tier is structurally inert on default installs: exact-
key response serving gates the semantic lookup (`llm.cache.enabled=false`
shipped), and with no embedder configured (`memory.embeddings.enabled`
false, `embedder_alias` empty) the daemon degrades to exact-only with one
boot Warn and never an error (internal/daemon/semantic_cache_wiring.go,
buildSemanticCacheTier). Mechanism: Load/LoadJSON5Config unmarshal user
config ONTO DefaultConfig() (the turn_watchdog/quota_retry precedent) —
an absent key keeps the seeded true; an explicit `enabled=false` still
wins on both the JSON5 and TOML paths, pinned by
TestSemanticCacheExplicitFalseSurvivesLoad and
TestSemanticCacheAbsentKeyDefaultsOn (internal/config/schema_semantic_test.go).
Accepted contracts, full text in internal/llm/AGENTS.md ("Serving tiers,
semantic cache, and TTFT") and docs/configuration/llm.md: read-only for
chat-completion responses; responses carrying tool calls are NEVER
stored and NEVER served (guards: internal/llm/client.go:556,
internal/llm/semantic_cache.go:217/:276/:293); the verify_floor band
re-verifies sub-threshold candidates and any failure degrades to a miss;
no embedder = exact-only degradation. Flipping this default back OFF is
again a product decision, not a code cleanup.

## Fresh-context critic flags are on by default (disable-form keys)

The three plan-critic features (`fresh_critic_disabled`,
`hostile_critic_disabled`, `interview_options_disabled` in `[plans]`)
default ON per the 2026-11-02 operator decision and are expressed as
INVERTED disable-form keys: absent = enabled, explicit true = disabled
(a true-by-default bool cannot be expressed with an enable-named field;
the original enable-named keys shipped dark for one day and were
renamed). With defaults on and the `hostile_critic_model` slot empty
(the shipped state), a TierComplex plan still cannot self-seal: the
hostile pass skips at runtime (reason `no_model`), the outcome stamps
`hostile_skipped`, and the draft waits at the human seal - intentional,
per the no-clean-seal-without-hostile-reader property. Flipping a
default back is a product decision, not a code cleanup. See
docs/workflows/agent-orchestration.md ("Fresh-Context Plan Critic").

## OTLP metrics export is opt-in

`metrics.otlp.enabled` (default false) gates the daemon's OTLP metrics
exporter (`internal/daemon/otlp_wiring.go`, `internal/metrics/
otlp_exporter.go`). When false, no exporter is constructed, no goroutines
run, no metric leaves the host, and boot logs exactly one Warn line
stating export is disabled. When true, batches POST as OTLP/HTTP JSON to
`<endpoint>/v1/metrics` (stdlib net/http; the `OTLPMetricSink` bridge
keeps the otel SDK out of go.mod). Local SQLite collection (`llm.metrics`)
is unaffected and always on. Flipping this default is a product decision,
not a code cleanup. The sibling trace exporter
(`metrics.otlp_traces.enabled`, default false) follows the same posture;
see `docs/workflows/llm-tracing.md`.

## Wiki/state defaults

`skills.wiki` is enabled by default but inert until wired into the daemon
(writes happen only via the learning pipeline + evolver paths);
`skills.state.enabled` and `skills.evolver.enabled` default false. Flipping
these defaults is a product decision, not a code cleanup.

## Wiki and traces are evolver-only

The skill knowledge stores (`internal/selfimprove` WikiStore + TraceStore,
rooted at `skills.wiki.dir`) are inputs to the skill EVOLVER only. They must
never be reachable from `ContextInjector`, `BuildSystemPrompt`, or any
inference-path prompt builder (WikiSkill §5.1: giving the worker wiki access
during evolution degrades final skill quality). Sampling constants
(5 fail / 3 pass traces, 15k chars) live in code, not config.

Every loop that serves user turns must be wired for trace persistence: the
primary loop (components.go, `agent.WithTraceWriter`) AND every
registry-created specialist loop (`AgentRegistry.SetTraceWriter`) — chat,
coder, etc. turns all reach the store via `agent.NewTraceStoreWriter` +
`traceStorePersist`. When adding a new loop construction path, wire these
three (trace writer, usage tracker, learning pipeline) or the evolver
blind spot grows.

## Skill evolver ordering: constructed after its dependencies

The evolver requires `SkillUsageTracker`, `SkillWriter`, and `PlanManager`.
It is constructed by `initializeSkillEvolver` (components_wiki.go), invoked
from daemon.go AFTER the plan system initializes — NOT inside
`initializeSkills`, which runs before those dependencies exist (the old
inline gate was always false; found by the wiki smoke test, 2026-08-29).
Keep this ordering if you refactor daemon startup.

## Agent groups default management is opt-in (fail-closed)

Two frozen defaults from the agent-groups tree
(docs/plans/20261030-agent-groups/master.md, decisions D7 and D8 -
that plan is the product-decision authorization):

- **D7: `security.groups.default_managed` defaults FALSE.** Agents with no
  group membership and no binding keep TODAY's behavior (spec allowlist
  only, legacy empty-means-all registry semantics, call-time gate skipped).
  Setting it true routes those agents through the fail-closed `default`
  policy and arms the membership file backstop. Flipping it on an install
  with ungrouped agents is an isolation-posture upgrade that WILL shrink
  their access; treat it as the product decision it is.
- **D8: an empty effective allowlist on a MANAGED subject means DENY-ALL.**
  When a group policy is active for a subject, zero resolved allowed tools
  denies everything at dispatch AND call time; `FilteredToolRegistry`'s
  legacy empty=all behavior must never fire for a managed subject. This is
  the fail-closed reading, not an opt-in: the "default" that stays fixed is
  the legacy empty=all behavior for UNMANAGED subjects only (D7's false
  posture).

## Automated memory-tier eviction is PROPOSED for default-on (NOT yet flipped)

`memory.tiers.enabled` (tree 02 policy-automation leaf) ships default FALSE
per this rule. This section is the product-decision PROPOSAL to flip
automated eviction to default-on; it records intent only - the shipped
default remains false until a product owner accepts this proposal.

- **What flips:** `memory.tiers.enabled` becomes true on fresh configs
  (and `config.MemDefaults()` seeds it), turning on the background
  evict/compress policy tick
  (`internal/memory/tierpolicy`, off the chat path, bounded interval,
  dry-run posture available via `dry_run`). Compression reuses the
  memory.l1_extract distill pipeline; eviction reuses
  PlanUsefulEviction ranking.
- **Rationale:** AMV-L measured 3.1x throughput and 4.2x lower median
  latency for value-based tier lifecycle management over TTL-only
  retention (findings-memory-tiers.md, tier architecture 3), and MaRS
  shows scheduled tier migration beating reactive policies at
  conversation scale. Without automation the tier ceilings exist but
  nothing enforces them between manual consolidation passes.
- **Risk:** an over-aggressive eviction pass could delete low-vote but
  useful memories before distillation captures them. Mitigated by the
  cost bounds (R-B5: min batch 5 / max 100 per pass, per-tier
  watermark, no-op sentinel - an empty pass costs zero LLM calls),
  compress-before-evict ordering (R-B4), and the ~50%-of-overage batch
  sizing (R-B2, MemGPT flush precedent). The 90d access-expiry prior
  art (config schema memory.expiration) already accepts automated
  deletion as a concept.
- **Rollback:** set `memory.tiers.enabled = false` (one config key, no
  data migration - evicted rows live in episodic recall storage, never
  silently dropped; working-tier flushes are lossless). No restart
  ordering hazards: the engine is constructed after its deps and
  stops cleanly on cancel.
- **Decision owner:** meept maintainers (product). Status: PROPOSED,
  2026-10-31, tree 02 leaf 02.

## As-needed tool exposure is opt-in (default OFF)

`[agent.tools] dynamic_tool_exposure` (token-efficiency branch 03) is FALSE
by default. When off, tool definitions are byte-identical legacy
(`full`/`indexed` only) - the as-needed predicted/search exposure engine
(`tool_exposure` knob, `internal/agent/tool_exposure.go`) is entirely inert.

- **What flips:** `dynamic_tool_exposure = true` enables the predicted
  (default) / search exposure modes. The mode knob `tool_exposure`
  (full | indexed | predicted | search) and `predicted_budget` (N, default
  25) only take effect while the flag is on; with it off they silently
  downgrade to indexed legacy (one warn).
- **Capability gate (hard rule):** `search` mode is additionally gated on
  the active model being frontier-class (the `"frontier"` capability tag,
  `llm.CapFrontier`). A non-frontier active model is downgraded to
  `predicted` with ONE warn line naming the model; unknown models are
  treated as non-frontier (fail-safe).
- **The 5.3 warning (verbatim, required in the config template, this doc,
  and the AGENT.md frontmatter doc):** search mode requires a
  frontier-class model. Do NOT enable it for small/local models - they fail
  to use the search/view round-trip reliably (live-smoke evidence:
  always-full promotions 2026-09-07/09-12; the gate is
  `agent.IsFrontierClass` in `internal/agent/tool_exposure.go` with the
  downgrade in `loop_turn_model.go`). The daemon downgrades search to
  predicted automatically for non-frontier models.
- **Rollback:** set `dynamic_tool_exposure = false` - one config key,
  no data migration, behavior returns to byte-identical legacy.

User-facing how-to: `docs/workflows/dynamic-tools.md`. Design contract:
`docs/research/dynamic-tools-design.md`.

## Seatbelt (macOS) confinement is opt-in (default OFF)

`[runtime.seatbelt].enabled` is FALSE by default. When off, the local
backend keeps the legacy network-class-only posture byte-identically:
no `sandbox-exec` wrap, no profile build, one zero-value field.

- **What flips:** `enabled = true` activates fs/process confinement for
  every local-backend child on darwin: `deny_read` subtrees, an
  `allow_write` allow-list (with `deny_write` holes emitted after the
  allows, last-match-wins), `block_process_info` (`(deny process-info*)`),
  and `deny_exec` per-path exec denies. Full profile contract:
  `docs/workflows/seatbelt-confinement.md`; rule ordering and the four
  probed macOS quirks (last-match-wins, self-exec under process-exec*,
  fork-kills-the-shell, dyld needs global reads) are documented in
  `internal/runtime/seatbelt.go`.
- **Fail-closed (hard rule):** with `enabled = true` on a host that
  cannot enforce (non-darwin, missing `/usr/bin/sandbox-exec`, any
  invalid path), wiring refuses the shell tool onto the REFUSING
  backend (`runtime.ErrSandboxRequired`). A half-applied policy never
  runs commands unconfined. Relative paths are refused at
  `SetSeatbelt` time, never at first command.
- **Platform rule:** seatbelt is darwin-only; `bwrap` is its Linux
  sibling. The resolver order stays docker > bwrap > local on every
  platform - seatbelt upgrades the LOCAL backend in place rather than
  adding a fourth backend name, so `sandbox_backend_order` stays
  byte-identical for every existing config.
- **Rollback:** set `enabled = false` - one config key, no data
  migration, behavior returns to byte-identical legacy.

e2e evidence: `e2e/suites/seatbelt` (flag-off posture all-OS, rule
enforcement darwin-only, fail-closed all-OS).

## Context-engineering opt-in lanes (default OFF, 2026-12)

Eight context-engineering lanes (plan `20261202-context-engineering` and
siblings) ship opt-in per this document's doctrine; every default below is
verified against `internal/config/schema.go` `DefaultConfig()`. Flag-off
paths are byte-identical legacy behavior.

| Config key | Default | What it does |
|------------|---------|--------------|
| `agent.prompt_masking.enabled` | false | Break-even observation masking: older tool observations are masked when the break-even rule R*c*B > (1-c)*S clears (C4, leaf 03-02). |
| `agent.tool_digest.enabled` | false | Digest-at-entry: oversized tool outputs become deterministic digests + spill recall pointers inside the tool-output fence (leaf 03-03). |
| `agent.append_only_prompt.enabled` | false | Append-only turn prompt: freeze the rendered prompt at iteration 1, append-only on iterations 2..N for prompt-cache stability (C3). |
| `agent.selection.enabled` | false | Scored membership selection: importance-scored packing of non-protected context blocks (C8, leaf 05). |
| `compaction.progressive.enabled` | false | Background progressive summarizer: turn-terminal snapshots summarized off the critical path (C6); the `[compaction.progressive]` block defaults mirror the APEC best config. |
| `compaction.spill_enabled` | false | Tool-output spilling: pruned tool outputs are written to `$MEEPT_HOME/spill/<session_id>/` and replaced with a re-read pointer instead of irreversible truncation. |
| `llm.kv_rewind.enabled` | false | KV slot rewind: erase+rewarm composition for llama-tier endpoints; disabled path makes zero HTTP calls (C9). |
| `llm.akv.enabled` | false | AKV payload client: drop_message/reposition fields on requests; requires an AKV-patched SGLang server, capability-probed per (host, session) (C10). |

Flipping any of these defaults is a product decision, not a code cleanup.


## Tool-call idempotency is opt-in (issue #298 first slice)

`[tools.idempotency].enabled` ships FALSE: the tool-call dedupe layer
(deterministic key over tool + task/turn scope + canonical args hash,
recorded in `<data_dir>/tool_idempotency.db`) arms ONLY when a deployment
explicitly enables it. Flag-off never opens the store file and the
executor's tool dispatch path is byte-identical legacy — a retried
identical call re-executes (the exact pre-#298 behavior). The protected
first-slice set is exactly `file_write` + `reply_to_user`; widening it is
a product decision. `lease_seconds` (default 300) bounds how long a
claimed-but-uncompleted key blocks re-execution after a mid-execution
crash. Pinned by `TestToolsIdempotencyDefaults` (internal/config),
`TestExecuteIdempotencyFlagOffKeepsLegacy` (internal/agent), and the
flagoff-02 scenario of `e2e/suites/tool-idempotency/`.

## n8n workflow promotion is opt-in (plan 20261224-n8n-promotion)

`[n8n].enabled` ships FALSE (owner decision 2026-12-24, contract C9): the
promotion subsystem — client + breaker probe, preview sweeper, drift loop,
bridge publish branch, `n8n.*` RPC — constructs nothing when disabled, and
the boot path stays byte-identical. A `promote_workflow` plan approved
while dark fails visibly (`promo-stage: failed` + the reason on the plan,
never silently consumed — R2). `promoter_token` is a secrets SELECTOR
(file path or `[secrets]` broker name); token material never lives in this
config and is never logged. Pinned by `TestN8nDefaults` /
`TestNormalizeN8nDefaults` / `TestN8nAbsentBlockLoadsDefaults`
(internal/config) and `TestBridgeDispatch_PromotePlanUnconfiguredRefusal`
(internal/daemon). Feature doc: `docs/workflows/n8n-promotion.md`.
