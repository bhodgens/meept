# Context Engineering for Meept: Improvement Methodologies

Date: 2026-12-02. Status: proposal, not implemented.

Goal: keep the per-turn context small and efficient with low or no
resolution loss, while avoiding compaction wherever possible. The
evidence base says the goal should be restated more precisely: avoid
compaction **that breaks the provider prefix cache**. Prefix-cache
preservation is the dominant cost and latency lever, larger than any
token-count reduction.

## 1. Evidence base

Five primary sources, all read in full (PDFs and repos staged in
/tmp/meept-ctx-papers, full subagent analyses in
~/.hermes/cache/delegation/live/deleg_483e4ed2/):

- ObsDrop ("Break Later or Never", arXiv 2609.40118 companion,
  github.com/musacim/ObsDrop). Uncompacted agent trajectories reach
  98-99% prefix-cache reuse. Any mid-history prompt rewrite
  invalidates the cached prefix from the edit point forward. KV-level
  observation dropping in SGLang/vLLM keeps solve rates within noise
  while cutting live KV 22-60% and raising throughput 2.4-5.4x under
  concurrency.
- CompactionBench / APEC (Microsoft + UIUC, Nov 2026 preprint).
  Production data over 13.5M Copilot sessions: only 7.8% of sessions
  compact, but those consume 44.2% of tokens. Synchronous compaction
  eats a median 22% of turn time and drops cache hit from 99% to 27%.
  APEC (background, append-only summary prefix) raises task accuracy
  +8.7 points and cuts total cost 25.3%.
- ReCAP (arXiv 2609.40118, UCSB/Microsoft). Attention-derived
  importance and dependency edges stored in a persistent graph;
  selection without model calls halves historical context at equal or
  better quality. The no-attention approximation (lexical only) still
  beats full history and summarization on conversation-heavy tasks.
- Context Has a Price (arXiv 2611.22238, Huawei). 20k+ runs with
  explicit uncached/cached/output accounting. Headline: at a cloud
  cache price of c=0.1, rolling per-turn masking INCREASES run cost
  87-116%. Adding a 14K-token evidence package increases cost 33-42%
  with no resolution gain. Method rankings flip with cache price.
- AKV "Cache Engineering for Agents" (arXiv 2610.28577 + repo).
  Agent-side Drop/Reposition operations executed inside a patched
  SGLang: -27.7% cost vs summarization at equal or better scores.
  Requires a modified server; degenerates to a no-op on vanilla
  endpoints.

Cross-source consensus, stated as rules:

- R1. The logical prefix sent to the provider is the unit of cost.
  Cached tokens cost ~0.1x (cloud) or ~0x (local KV). Uncached
  re-prefill is the expense.
- R2. Every mid-history edit (truncate, mask, summarize, drop,
  reorder) ends cache reuse at the edit point. Frequency of edits
  matters as much as size of edits.
- R3. Token-count reductions do not imply cost reductions: the agent
  responds to a shorter context by taking more steps, and step growth
  can exceed the savings (measured: +4% to +52% behavioral term).
- R4. Removal pays only when `remaining_calls x c x B >
  (1-c) x S` where B is tokens removed, S is suffix tokens
  re-prefilled, c is the cached price ratio (break-even rule).
- R5. Irreversible rewrites are only free at cold boundaries: daemon
  restart, session reload, cache-TTL expiry. Everywhere else, keep
  the prompt append-only.

## 2. Current meept state (verified inventory highlights)

Full inventory and gap analysis in the delegation reports; the facts
that drive the plan:

- `TruncateByTokens` mutates stored history every iteration
  (loop.go:6073, conversation.go:695); `GetWindowedMessages` re-derives
  a window whose start index moves as tokens accumulate
  (loop.go:6086). Net effect: iteration N+1's prefix differs from
  iteration N's. Meept currently defeats its own prefix-cache affordances
  (`prompt_cache_key` at client.go:1014, Anthropic cache_control at
  anthropic.go:1232, stable tool ordering at client.go:981) every
  iteration after the first in a multi-step turn.
- Compaction is opt-in and off by default (schema.go:5362), but when
  on it is synchronous, inside the LLM-call path (context_firewall.go:643,
  30s default timeout).
- The proactive compressor (now default-on after the 2026-12-02
  change) is also synchronous and mutates the message array at 50/60/70/80%
  utilization bands (context_compressor.go:15-21) - utilization moves
  monotonically during a turn, so reductions land mid-turn exactly
  when prefix stability matters most.
- Spill service exists (pruned tool outputs written to
  $MEEPT_HOME/spill/ with a re-read pointer) but is opt-in and only
  reachable via the compactor.
- `TurnBudgetTracker` tracks spend-so-far, opt-in nil by default
  (conversation.go:39-137). The llm_calls ledger records
  tokens_cached, cache_creation_tokens, and ttft_ms per call
  (metrics/store.go:262-287) - the backward half of break-even
  economics exists and is unread by any compaction decision.
- Session tree compaction API (InsertCompaction/ReparentAfterCompaction,
  store_sqlite.go:2612-2694) has no production caller: dead but useful
  primitives for an append-only summary prefix.
- The working memory ring (8192 tokens/200 items, opt-in) does not
  reach prompts unless agent.context_assembler.enabled is set.

## 3. Improvement methodologies

Each is discrete: mechanism, meept seam, evidence, risk. Ordered by
dependency, then by value-per-effort.

### M0. Cache instrumentation (do first; everything else is blind without it)

- Mechanism. Record per-call `prompt_tokens_details.cached_tokens`
  (OpenAI-compatible), cache_creation_tokens (Anthropic), and output
  tokens into the existing llm_calls ledger. Add a derived per-session
  cache-hit-rate metric and a "cache break" detector: a request whose
  cached tokens fall below half the previous request's prompt.
- Seam. internal/llm/client.go response parsing already sees usage;
  internal/metrics/store.go:262-287 already has the columns (several
  recorded but unread). Work is: parse reliably, surface a live
  metric, add the break detector.
- Evidence. Context Has a Price: 94-98% of input tokens were cache
  reads in their runs; any policy evaluation that does not separate
  the three streams is invalid. Their Table 7 lists the measurement
  biases (shared caches across concurrent conditions inflate hits
  3.7-6.7% of prompt tokens; block-granular counts under-report 9.8%).
- Risk. Low. Read-only plumbing.
- Success gate for the whole program: cache hit rate per turn stays
  above 90% for multi-iteration turns; every methodology below is
  judged against M0 data, not token counts.

### M1. Append-only turn prompt (the prerequisite)

- Mechanism. Render the turn's message list once at iteration 1:
  window + hooks + transforms + PII + firewall. Iterations 2..N append
  only the new assistant/tool messages to the frozen snapshot. No
  truncation, no firewall reduction, no transform re-run against the
  rendered list mid-turn. Keep `ValidateContextSize` as the overflow
  guardrail; on overflow fall back to today's re-render.
- Seam. loop.go reasoningCycle between :6086 and :6237; a
  `turnPromptSnapshot` field; a `WithFrozenPrompt` chat option the
  firewall honors as a bypass (context_firewall.go:495/514/533).
  Freeze lanes: transform, pii, few_shot; few-shot is already
  first-iteration-only (:6155).
- Evidence. ObsDrop characterization: append-only trajectories are
  the 98-99% cache-reuse baseline; every per-iteration mutation is
  what drops meept below it. AKV makes "never edit messages, resend
  full history" a hard client invariant.
- Risk. Mid. A frozen list can grow past comfort on long tool-heavy
  turns; the overflow fallback preserves correctness. Order: M0 first
  so the effect is measurable.
- Config sketch: `agent.append_only_prompt.enabled` (default false
  per opt-in defaults), `overflow_fallback: rerender`.

### M2. Break-even-gated batched observation masking (the "compaction avoidance" default)

- Mechanism. Two parts.
  1. Batched cadence: keep the last K tool observations verbatim
     (K=8); at steps where `t mod K' = 0` with `K' = 2K`, mask all
     older observation CONTENTS to a one-line placeholder. Reasoning
     and actions are never masked - that is why solve rates hold.
     Between masking events the prompt is pure append, so the cache
     keeps hitting; each masking event is one deliberate, paid break.
  2. Break-even gate: fire the masking event only when the paper's
     Equation 2 holds: `R*c*B > (1-c)*S`, with B = tokens to mask, S =
     suffix tokens after the first masked message, R = estimated
     remaining calls in the turn (budget tracker / iteration
     forecast), c = cached price ratio for the endpoint (0.1 cloud,
     ~0.03 local - local effectively never masks).
- Seam. New small policy type beside the compactor's pruneToolOutputs
  (context_compactor.go:812-909 already has the backward-walk shape,
  protected list, and stub-replacement; its constants become the
  gate's floor). Needs the M0 counters and an R estimate
  (TurnBudgetTracker or a static fallback).
- Evidence. ObsDrop: batched masking keeps prefix hit 95-98% vs ~60%
  per-step, context -up to 50%, solve rate equal. Context Has a
  Price: rolling per-turn masking costs +87-116% at c=0.1 while the
  same removal saves 19-36% at c=1; MAR break-even masking is the
  only method within 7% of no-management at c=0.1 AND >=21% cheaper
  at c=1; on long runs (GLM, 171 steps avg) MAR is -12.7% even at
  c=0.1 with +7.8 points local resolution (fewer context-limit
  failures). Crossovers measured: masking pays above c of 0.21-0.55.
- Risk. Mid. R estimation is the weak point; a wrong R masks too
  early or never. Mitigation: gate on a floor (`min_savings_floor`,
  the existing 20000) and prefer never-masking at c <= 0.05.
  Masked content may be re-fetched; that behavioral cost is real and
  argues for wide K on coding tasks (observations are re-read).
- Config sketch:
  `compaction.masking.enabled`, `keep_recent: 8`, `cadence: 2k`,
  `cache_price_ratio: 0.1`, `break_even: true`,
  `min_savings_floor: 20000`.

### M3. Asynchronous progressive compaction (APEC) - the only summarization path

- Mechanism. Maintain an append-only prefix of segment summaries
  between the system prompt and the live tail. At tau_soft (50% of
  budget) snapshot a completed segment; summarize it in a background
  goroutine using the existing prefix as context; when READY, append
  the summary block to the prefix and drop the segment's raw messages
  from the render. tau_hard (90%) remains a synchronous fallback.
  When the accumulated prefix itself reaches tau_soft, stop
  backgrounding, run one sync full compaction at tau_hard, and start a
  new append-only epoch.
- Seam. Three pieces, all existing shapes:
  1. Prefix state: `prefixBlocks []ChatMessage` on Conversation with
     append-only accessors; GetWindowedMessages renders
     system + prefixBlocks + tail (conversation.go:919).
  2. Background lane: a `turn.terminal` subscriber beside
     WireWorkingProducer (context_assembler_wiring.go:151-205) doing
     replace-discard summarization per the voice context-warm pattern
     (voice_wiring_contextwarm.go:365-372). Segment snapshot = message
     ID range in the session store; no copies.
  3. Trigger: checked per iteration where iterBudget is computed
     (loop.go:6066); firewall Compact demoted to overflow-only.
  The dead tree-compaction primitives (InsertCompaction,
  store_sqlite.go:2612) are the natural persistence for prefix
  blocks.
- Evidence. APEC: accuracy 77.95% vs 69.29-73.04 sync; cost -25.3%
  vs Sync-H; compaction cost -73.8%; post-compaction cache hit 31.3%
  vs 7.4-9.0% monolithic (3.5-4.2x); 85% of compaction time overlapped
  with foreground. Best config: Scap=40K/H=20K (85.81% acc, cheapest).
- Risk. Mid-high. Background summaries can lose details APEC's black
  box assumed away; tau_soft too low burns calls, too high falls to
  the tau_hard blocking path. Keep default off until M0/M1 land; this
  is the summarization REPLACEMENT, not an addition.
- Config sketch: `compaction.progressive.{enabled, tau_soft: 0.5,
  tau_hard: 0.9, scap: 40k, tail_budget: 20k, max_inflight: 1}`.

### M4. Selection-based context assembly (ReCAP tier 1) - improve what the window keeps

- Mechanism. Replace pure recency windowing with scored selection:
  protected set (all user messages + latest edit/write per file, and
  meept's existing anchors), identifier extraction with session-IDF
  query overlap, Jaccard supersession marks (an old block whose
  identifiers reappear in a newer dominant block is stale-marked, not
  deleted), one-hop dependency expansion over a derived
  `depends_on` table, fixed selection per turn (feeds M1), omission
  notice rendered to the model.
- Seam. Conversation classification already has anchors and
  MessageClassification (conversation.go:330-356); the SQLite tree
  gives block identity; a derived depends_on table plus a per-block
  identifier set is a contained addition. Selection runs where
  GetWindowedMessages runs.
- Evidence. ReCAP no-attention variant: 76.6 vs 65.6 full-history
  accuracy on LiC (Qwen) at ~95 vs 1121 tokens; with a 0.6B proxy
  model replaying turns for attention signals, +8.6-12 more points.
  Proxy path validated cross-family; graph update cost 3.7ms CPU.
- Risk. Med. Importance/edge approximation under-covers implicit
  dependencies; supersession marks must stay reversible (kappa=2.0
  buries blocks). The attention/proxy tier is a later phase and needs
  tokenizer alignment work. Do not let selection re-order blocks:
  chronological render, selection only decides membership.
- Phasing: v1 = protected set + IDF overlap + supersession (pure
  harness). v2 = 0.6B proxy replay per turn for importance/edges.

### M5. Digest-at-the-source for tool outputs (deterministic, no LLM calls)

- Mechanism. When a tool output exceeds a threshold, store the
  original to spill (exists) and render a deterministic digest:
  definition lines, grep hits, test outcomes, head+tail, plus a
  `recall` re-read command. Unlike LLM summarization, digests shift
  the break-even cache price down ~2x and add zero model calls.
- Seam. Extend the compactor's pruneToolOutputs (context_compactor.go:812)
  and the spill service (spill.go) so digesting happens at
  result-creation time (loop.go:6981-7001 budget path), not at
  compaction time. ToolResultMaxTokens=3000 per-result ceiling
  already exists; make the stub a digest + pointer instead of
  "truncated" text.
- Evidence. Context Has a Price MX digests: -13 to -17% vs no
  masking for the long-run model, break-even at c as low as 0.03-0.04;
  truncation-at-source alone still lost (+3.6%) purely via step
  growth - digests plus the recall command avoid the re-fetch churn.
  Spill already implements the recoverability half.
- Risk. Low-mid. Digest quality is per-tool-type work; keep outputs
  under 300 chars verbatim per the paper's rule when in doubt.
- Default posture per M2 economics: at c<=0.05 (local), do not digest
  aggressively; cached bytes are nearly free.

### M6. Local-tier KV work (blocked upstream; two honest v1 moves)

- Mechanism. True KV-level observation dropping (ObsDrop, AKV)
  requires engine cooperation meept's HTTP surface does not expose:
  llama.cpp offers only full-slot erase; vLLM has no per-message
  eviction API. What meept can do now:
  1. Compaction-triggered rewind: on a published prefix change (M3),
     erase the session's llama.cpp slot and immediately Warm the new
     prefix through the existing Warm lane (warm.go) - erase+warm is
     the only KV primitive available, and it converts a stale cache
     into a useful one.
  2. vLLM ObsDrop pilot: the plugin is a `pip install` on unmodified
     vLLM 0.27.1 with two env vars and ~zero accuracy cost; for any
     vLLM tier endpoint, ship an opt-in runtime profile.
- Seam. runtime_manager.go has no slot API (verified); add
  SlotInfo/EraseSlot parameterized by slot id beside
  TeardownBaseURL (:1153, teardown.go:50); slots are LRU so v1
  assumes single-session-per-slot, which the existing slot gate
  (slot_gate.go) already approximates.
- Evidence. ObsDrop serving replay: TTFT p50 3.51s to 0.15s, +279%
  throughput on vLLM at 16 concurrent agents; solve rates within
  noise. AKV: -27.7% cost vs summarization.
- Risk. High for anything beyond erase+warm: version-pinned engines,
  marker-token assumptions, restore-path caveats. Keep opt-in, verify
  via ttft_ms deltas (M0).
- Config sketch: `llm.runtime.kv_rewind.{enabled, verify_via: ttft}`
  and a models.json5 runtime profile flag for the ObsDrop plugin.

### M7. Behavioral guardrails (prompt-side economics, zero infrastructure)

- Mechanism. Rules from the cost paper, adoptable as prompt-policy
  without new machinery: do not inject large retrieved evidence
  blocks (14K tokens cost +33-42% with no resolution gain; a ~1.2K
  locations list delivers a third to half of the exploration
  reduction at a twelfth of the cost); when retrieval must be
  injected, replace the payload with its index after first use;
  append retrieval rankings to the agent's ANSWER rather than the
  prompt where the task shape allows (the one unambiguous win in the
  paper: +15.2 points Acc@10 at zero token cost); cap per-result
  budgets at the source (already exists, ToolResultMaxTokens).
- Seam. Prompt assembly and tool-result rendering paths only.
- Risk. Low. These are policy defaults, reversible by config.

## 4. Implementation tree

Phased; each phase ends with an e2e-verifiable gate. Conventions:
all new behavior opt-in by default per opt-in-defaults; tests in the
hermetic e2e tier; no doc-less features (docs/workflows/<pkg>.md).

```
context-engineering/
  phase-0-instrumentation/
    leaf-0.1 parse + record cached/uncached/output per call (llm_calls)
    leaf-0.2 per-session cache-hit-rate live metric + break detector
    leaf-0.3 bench scenario: multi-iteration turn cache-hit assertion
      gate: hit-rate measurable; break detector fires on known-bad pattern
  phase-1-append-only-turn/
    leaf-1.1 turnPromptSnapshot freeze + WithFrozenPrompt firewall bypass
    leaf-1.2 freeze lanes audit (transform/pii/few_shot/vision) first-iteration-only
    leaf-1.3 overflow fallback rerender path + guardrail test
      gate: 10-iteration tool turn, byte-identical prefix across iterations 2..N
  phase-2-masking/
    leaf-2.1 observation masking policy (K, K'=2K cadence, placeholder)
    leaf-2.2 break-even gate (R estimate + c per endpoint) + floors
    leaf-2.3 wire into pruneToolOutputs seam, constants to config
      gate: masked turn keeps hit rate >= 90% (M0), solve parity on bench
  phase-3-progressive-compaction/
    leaf-3.1 prefixBlocks on Conversation + renderer (system+prefix+tail)
    leaf-3.2 turn.terminal background summarizer lane (replace-discard)
    leaf-3.3 tau_soft/tau_hard trigger + epoch rollover + sync fallback
    leaf-3.4 persist prefix blocks via tree compaction API (revive dead code)
      gate: compaction off critical path (no latency spike on trigger);
            post-compaction hit rate >= 3x monolithic baseline
  phase-4-selection/
    leaf-4.1 protected set + IDF identifier overlap scoring
    leaf-4.2 supersession marks (reversible) + omission notice
    leaf-4.3 depends_on derived table + one-hop expansion
      gate: selection fixed within turn; anchors/users never dropped
  phase-5-kv-tier/
    leaf-5.1 SlotInfo/EraseSlot + compaction-triggered rewind + re-Warm
    leaf-5.2 vLLM ObsDrop runtime profile (opt-in) + ttft verification
      gate: rewind verified via ttft_ms delta; no regression to other sessions
  deferred/
    leaf-d.1 0.6B attention-proxy replay (ReCAP tier 2)
    leaf-d.2 AKV-style drop/reposition client for patched SGLang tier
```

Dependencies: 1 depends on 0 (measurable). 2 depends on 0+1.
3 depends on 1 (append-only prefix is meaningless under re-render).
4 is independent of 2/3 and composes with 1. 5 depends on 3 (trigger)
and M0 (verification). Deferred items are filed as issues with
revisit conditions per the standing convention.

## 5. What NOT to do

- Do not ship per-turn rolling masking (K-window, mask every turn):
  measured +87-116% cost at cloud cache prices.
- Do not add LLM reflection/trajectory-rewrite passes (AgentDiet
  style): never won in any measured cell (+2% to +36%).
- Do not inject large pre-retrieved evidence into coding prompts.
- Do not measure progress in prompt-token counts; measure in
  uncached tokens, cached hit rate, cost, steps, and resolution.
- Do not rewrite history mid-turn even "a little": frequency of
  prefix breaks dominates size of prefix breaks.

## 6. Open caveats

- All five sources evaluate coding/search agents on open-weights
  models (Qwen/gpt-oss families) under vLLM/SGLang serving; cloud
  frontier behavior may differ in cache TTLs (5-10 minutes typical)
  and reply-reuse templates. M0 gives meept its own ground truth.
- APEC results come from one harness and one model family; the
  mechanism is harness-agnostic by construction but the magnitudes
  are not guaranteed.
- ReCAP's headline wins are on conversation-heavy tasks; on pure SWE
  tasks it is roughly parity with summarization at lower latency.
- CompactionBench's benchmark itself has sample-size criticism
  (8 release transitions, 4 repos); treat APEC's accuracy delta as
  direction, not magnitude.

## 7. Implementation map: M0-M7 -> tree branch -> landed surface

Appended by leaf 07-01 (guardrails + docs rollup). Every methodology
section above now has a landed tree branch; this table is the
report-to-tree map. Plan tree:
`docs/plans/20261202-context-engineering/` (master.md + branches).

| Methodology | Tree branch | Landed surface | Doc section |
|-------------|-------------|----------------|-------------|
| M0. Cache instrumentation | 01-instrumentation (00T + 01-01, 01-02) | `cached_tokens` / `cache_creation_tokens` / ttft parse + `llm_calls` ledger; per-session cache-hit-rate block on `/metrics/live`; break detector inputs; hermetic e2e suite (F1/F2) | `docs/workflows/metrics.md` |
| M1. Append-only turn prompt | 02-append-only (02-01..02-03) | `agent.append_only_prompt` - turn snapshot freeze, frozen firewall bypass, once-per-turn lane discipline (transform/PII/vision/few-shot) | `docs/workflows/context-firewall.md` (append-only + render-lane table) |
| M2. Break-even observation masking | 03-digest-masking (03-01, 03-02) | `agent.prompt_masking` - pure break-even policy (`llm.Decide`) + loop resend-view masking pass, per-model `cache_price_ratio` override | `docs/workflows/context-firewall.md` (break-even masking) |
| M3. Progressive compaction (APEC) | 04-progressive (04-01..04-04) | `compaction.progressive` - prefix blocks + renderer, background summarizer lane, tau_soft/tau_hard trigger + epoch rollover + sync fallback, tree persistence + restore rehydration | `docs/workflows/context-firewall.md` (progressive section) |
| M4. Selection-based assembly (ReCAP tier 1) | 05-selection (05-01..05-04) | `agent.selection` - protected set + IDF scoring, supersession marks, dependency edges + one-hop revival, working-ring capacity + sketches | `docs/workflows/context-firewall.md` (selection section), `docs/workflows/memory.md` (ring capacity) |
| M5. Digest-at-the-source | 03-digest-masking (03-03) | `agent.tool_digest` - deterministic digest at entry + spill recall pointer | `docs/workflows/context-firewall.md` (source digests) |
| M6. Local-tier KV work | 06-kv-tier (06-01..06-03) | `llm.kv_rewind` slot erase + re-Warm; `obsdrop` contract-only profile (models.json5); `llm.akv` payload client (AKV-patched SGLang required) | `docs/workflows/session-affinity.md` (KV rewind / ObsDrop / AKV), `docs/reference/models.md` (obsdrop schema) |
| M7. Behavioral guardrails | 07-guardrails-docs (07-01) | memory-budget pin (MaxMemoryContextTokens 2000 tripwire, GREEN); context-economics subsection in the prompt-assembly docs; stale-doc fixes (agent-loop-tools.md token budget, session_service.go compaction comment) | `docs/workflows/context-firewall.md` (context economics), `docs/reference/agent-loop-tools.md` (token budget management) |
| Deferred: 0.6B attention-proxy replay | 08-attention-proxy | filed for later (importance seam reserved in selection scoring) | - |
| Deferred: AKV-style drop/reposition client | 06-kv-tier leaf 06-03 | landed as the opt-in `llm.akv` client (capability-probed) | `docs/workflows/session-affinity.md` |

Branch status at append time: 01-06 COMPLETE per the master.md
completion tracking table; branch 07 is this leaf.
