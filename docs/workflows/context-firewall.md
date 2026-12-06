# Context Firewall

## Overview
The context firewall manages context pressure through a three-layer system: LLM-based compaction (preserves knowledge), multi-stage compression (importance-based truncation), and hard-limit drops (last resort). See [Context Management](../concepts/context-management.md) for the full architecture.

## Problem
LLM context windows are limited, requiring careful management of conversation history. The context firewall addresses:
- Context window overflow prevention
- Knowledge-preserving summarization via LLM compaction
- Intelligent message prioritization
- Automatic summarization of older content
- Performance optimization under context pressure

## Behavior

### Three-Layer Context Reduction

The firewall applies context reduction in order of increasing severity:

1. **LLM compaction** (~60% utilization): A dedicated LLM produces a structured summary of old messages, preserving decisions, file paths, progress, and next steps. See the [context management concept doc](../concepts/context-management.md) for details on how compaction works, iterative updates, file tracking, and split-turn handling.

2. **Proactive compression** (~70% utilization): Multi-stage compression with importance-based message prioritization. Stage 2 delegates to the compactor when available; otherwise uses legacy LLM summarization or tail-keep truncation.

3. **Overflow strategy** (~80% utilization): Final safety valve. The configured `overflow_strategy` determines behavior:
   - `"restart"` (default): Summarize the full conversation into a handoff document, replace context with `[system_msgs, summary, last_user_msg]`
   - `"drop"`: Keep only system messages and last few non-system messages (legacy behavior)
   - `"summarize"`: Use legacy partial summarization path

### Compaction (Layer 1)

When `compaction.enabled` is true and utilization exceeds `trigger_ratio`, the `ContextCompactor` replaces old messages with a structured summary. Key behaviors:

- **Structured summaries** with sections for Goal, Constraints, Progress, Key Decisions, Files, Discoveries, Errors, Next Steps, and Critical Context
- **Iterative updates** that merge new messages with an existing summary rather than re-summarizing from scratch
- **Cumulative file tracking** across compaction events so the agent does not re-read files
- **Split-turn handling** when the cut point lands mid-tool-call
- **Dedicated model** support (cheaper/faster model for summarization)
- **Fallback**: If compaction fails (LLM error, timeout), the compressor and hard limit layers still protect against overflow

### Compressor (Layer 2)

| Stage | Utilization | Action |
|-------|------------|--------|
| 0 | < 50% | No action |
| 1 | 50-60% | Warning log only |
| 2 | 60-70% | Summarization (compactor or legacy LLM or tail-keep) |
| 3 | 70-80% | Aggressive: drop low-importance messages |
| 4 | >= 80% | Hard limit: keep system + last 2 |

### Stats Monitoring

`ContextFirewall.Stats()` returns a `FirewallStats` snapshot with:
- **Summarization Failures**: Unsuccessful legacy summarization attempts
- **Dropped Messages**: Messages removed for space
- **Drop Events**: Hard limit context drop incidents
- **Compaction Events**: Successful compaction passes
- **Compaction Tokens Saved**: Total tokens saved by compaction
- **Compaction Fallbacks**: Times compaction was skipped or failed
- **Compression Stats**: Per-stage event counts, tokens saved, quality scores

## Configuration

### Compaction (in `meept.json5`)

```json5
{
  compaction: {
    enabled: false,                  // Master switch (default false; opt-in)
    model: "",                       // Compaction model (empty = small_model or working model)
    reserve_tokens: 16384,           // Tokens reserved for response
    keep_recent_tokens: 20000,       // Recent tokens to keep verbatim
    max_response_tokens: 13107,      // Max tokens for compaction summary
    summary_format: "structured",    // "structured" or "narrative"
    trigger_ratio: 0.60,             // Utilization to trigger compaction
    iterative_updates: true,         // Merge old summary with new messages
    track_file_ops: true,            // Cumulative file operation tracking
    timeout_seconds: 30,             // Timeout for compaction LLM call
  },
}
```

Note on defaults: the compaction and context-firewall defaults changed in
2026-12. Compaction is now opt-in (`compaction.enabled` default false;
`compaction.progressive.enabled` also default false), while
`llm.context_firewall.proactive_compression` defaults TRUE (multi-stage
compressor on by default).

### Context Firewall (in `meept.json5` under `llm.context_firewall`)

```json5
{
  llm: {
    context_firewall: {
      enabled: true,
      summarize_history: true,
      drop_context_on_hard_limit: true,
      wrap_up_threshold: 0.50,       // Warn at 50% utilization
      hard_limit: 0.80,              // Trigger overflow strategy at 80% utilization
      overflow_strategy: "restart",  // "drop" | "summarize" | "restart" (default: "restart")
      proactive_compression: true,   // Enable multi-stage compressor
      hierarchical_summarization: true,
      max_summary_level: 3,
    },
  },
}
```

## Append-only turn prompt (agent.append_only_prompt)

Opt-in (default off) alternative rendering mode for the agent loop
(plan 20261202-context-engineering, contract C3). When
`agent.append_only_prompt.enabled` is true:

- **Iteration 1** of a turn renders through the full legacy pipeline (token
  budget, `TruncateByTokens`, `GetWindowedMessages`, prefill stash, hook
  lanes, transforms, PII masking) and FREEZES the exact message list that
  was dispatched (`freezeTurnPrompt`; sha256 of the rendered bytes is kept
  as `turnPromptHash`).
- **Iterations 2..N** never re-render: the loop appends only the new
  assistant (tool_calls) entry, its tool results, and any guard nudges at
  the snapshot tail (`appendTurnMessages`), skips
  `TruncateByTokens`/`GetWindowedMessages` entirely, and dispatches with
  `llm.WithFrozenPrompt(true)` so the context firewall skips every reducer
  (only the window-independent oversized-system bound still applies).
  The provider-visible turn prefix is byte-stable across the whole tool
  loop, which is the prompt-cache win.
- **Overflow fallback** (`overflow_fallback`, only supported value
  `"rerender"`, the default): before every frozen dispatch the loop
  validates snapshot + appends against the model context limit
  (`ContextFirewall.ValidateContextSize`). On would-be overflow the loop
  falls back to the legacy render path for the REST of the turn — the
  fallback is sticky (once armed it is not revisited until the next turn).

The snapshot never persists across turns: it is cleared at turn start
(resetTurnGuards) and again at turn end (reasoningCycle defer). Flag off
(default) is byte-identical to the legacy rendering path.

### Render-lane table under append-only

The per-iteration render lanes are gated on the frozen lane (leaf 02
`03-frozen-lanes`): each runs ONCE per turn, at freeze (iteration 1,
pre-`freezeTurnPrompt`); iterations 2..N either skip or run on the appended
tail only.

| Lane | Iteration 1 (freeze) | Iterations 2..N (frozen) | Notes |
|------|----------------------|--------------------------|-------|
| Transform context (`RunTransformContext` fixpoint) | Full pass, pre-freeze | **Skipped entirely** | No registered transform applies to model output: `security-transform` sanitizes user-role content (never arrives mid-turn); `secret-obfuscation` + `pii-restore` PII coverage is carried by the PII lane's appended pass. Flag off / legacy fallback: per-iteration, byte-identical. |
| PII masking (`MaskOutboundScoped`) | Full pass over the whole list, pre-freeze | **Appended-only** — masks exactly `messages[len(snapshot):]`, spliced back; never skipped | Security lane: appended assistant/tool tails are new provider-bound text. The frozen prefix stays byte-stable (no re-minted tokens). |
| Vision preflight (`runVisionPreflight`) | Full preflight, pre-freeze | **Skipped** | Descriptions ride inside the snapshot bytes; appended messages are the model's own output — no new user images mid-turn. Explicit frozen-mode guard backs the `iteration == 1` gate. |
| Few-shot injection (`injectFewShotExamples`) | Injected pre-freeze | **Skipped** | Already `iteration == 1`-only before append-only; pinned by `TestFewShotStaysFirstIteration` (internal/agent/loop_test.go). |

```json5
{
  agent: {
    append_only_prompt: {
      enabled: false,
      overflow_fallback: "rerender",
    },
  },
}
```

## Progressive background summarization (compaction.progressive)

Opt-in lane (context-engineering C6): when `compaction.progressive.enabled` is
true, each completed turn snapshots the just-closed message-ID range and a
background summarizer condenses it into a prefix block (max one job in
flight; a newer turn replace-discards the in-flight result). READY blocks
render between the system prompt and the windowed tail (C5 render order
`[system, blocks..., tail]`) via `AppendPrefixBlock`, are never truncated,
scored, masked, or dropped by any budget mechanism (the windowing math
reserves their tokens before tail selection — under budget pressure the
tail shrinks, never the blocks), and block content is fenced with the
canonical `<<<CONTEXT_SUMMARY` / `<<<END_CONTEXT_SUMMARY>>>` trust markers.
Thresholds: background work may launch above `tau_soft` (0.5) context
usage; at `tau_hard` (0.9) with no ready block the loop falls back to the
synchronous full compaction; accumulated prefix beyond
`prefix_soft_cap_tokens` (136000) rolls the epoch. The foreground turn
never waits on the summarizer — collection is non-blocking between turns.
Flag off (default) is byte-identical to the pre-lane behavior.

**Persistence + restore (leaf 04-04):** READY blocks persist through
the revived tree-compaction API - the persistence sink composes
`InsertCompaction` (parented at the segment's first message ID) with
`ReparentAfterCompaction` (the segment's last message reparented under
the compaction node), so the SQLite tree records exactly what the
in-memory prefix holds. On session restore the loop rehydrates blocks
chronologically from the store (`Store.GetPrefixBlocks`); already-fenced
block content passes through the trust markers unchanged, bare text is
wrapped exactly once. A sink write failure is a warn: the block stays
in-memory only and the turn is never blocked on persistence.

## Scored membership selection (agent.selection)

Opt-in lane (context-engineering C8, leaves 05-01 + 05-02): when
`agent.selection.enabled` is true, the loop's history membership comes
from `agent.SelectBlocks` instead of the plain window — at FREEZE under
append-only mode (the picked membership is what gets frozen), and as a
`GetWindowedMessages` replacement under legacy mode. Both paths call the
same function. Flag off (default) keeps the windowed path byte-identical.

- **Protected set (budget-exempt, always included):** every user-role
  message, every anchor message, and the latest edit/write tool result
  per modified file (pinned tool list: `file_edit`, `file_write` —
  `TestEditWriteToolList` guards registry-side renames).
- **Lexical channels:** score = importance_std + lambda × idf_overlap_std.
  Both channels are standardized (zero-spread → zero contribution).
  Importance is a map keyed by message index; the empty map = lexical
  channel only (branch 08 feeds real importance later). Query = the
  turn's user message; an empty query zeroes the IDF overlap channel and
  protection + importance drive membership.
- **Supersession (leaf 02):** a later block supersedes an earlier one
  when their identifier sets overlap at Jaccard >= 0.5 (inclusive,
  exactly 0.5 counts) AND the later block dominates — pinned harness
  proxy, replacing ReCAP's attention dominance (which is not observable
  here; report caveat): volume (> 1.5× raw tokens), edit/write class
  sharing the same file, or tool-result class with strictly more output.
  Identical blocks are never superseded (dominance fails). Superseded
  blocks are marked stale on the Conversation (in-memory, keyed by
  message index, session lifetime only — restore starts clean); marks
  are advisory: selection SKIPS stale blocks, the stored text is never
  deleted or altered, and stale blocks cannot serve as dependency-
  expansion predecessors (leaf 03 reads `StaleSet`).
- **Revival beats staleness:** a newer query naming a stale block's
  identifiers (overlap >= 0.5 with the query) clears the mark before
  scoring — one hop, non-transitive.
- **Output:** indices chronological (selection never reorders; membership
  only). When blocks were dropped, the omission notice
  `[N earlier messages omitted; workspace remains available]` (lowercase,
  exact bytes) is appended as a system-role line after the selected
  region — the same spot and bytes on every iteration under append-only.
- **Config (`[agent.selection]`):** `enabled` (false), `budget_tokens`
  (24000), `identifier_min_len` (4), `jaccard_stale` (0.5),
  `dependency_expansion` (0.1), `lambda` (0.5), `stale_penalty` (2.0).
- **Dependency edges + one-hop revival (leaf 03):** at freeze, the
  harness proxy for ReCAP attention edges derives "block b built on
  block a" when b's identifiers hit a's FIRST-APPEARANCE set (the
  identifier was seen first in a — file handoffs, "verify what I
  grepped" shapes). One edge per (a, b) pair; a block's outgoing degree
  is capped at 8 (ReCAP observed ~6.5 avg; the cap lives in the pure
  derivation, `blockscore.DeriveEdges`, never re-applied at selection);
  output is deterministic, sorted by (from, to). Edges persist per
  session in the store (`session_message_edges` additive table, lazy
  created; replace-on-write at every freeze) keyed by MESSAGE-SEQUENCE
  INDICES — the same index space as selection membership, never store
  row IDs. At selection, after the greedy pack, each selected seed pulls
  its unselected, non-stale predecessors while the cumulative selected
  token cost fits (1 + delta) × `budget_tokens` (delta =
  `dependency_expansion`, cumulative across the pass, not per-edge).
  Newly added predecessors are NOT seeds — exactly one hop, never
  transitive (deep chains revive only their first link; accepted, same
  as ReCAP). Stale predecessors are excluded: the edge cannot resurrect
  a superseded block the query did not revive. Empty edge table = the
  pass is skipped (leaf-01 output byte-identical).

## Context economics (prompt-assembly guardrails, M7)

Policy rules for what prompt assembly is allowed to spend tokens on
(context-engineering M7, zero infrastructure - the rules bind behavior,
not code). Measured in the source report
(CONTEXT_ENGINEERING_REPORT.md, M7): injecting a large pre-retrieved
evidence block (14K tokens) into a coding prompt costs +33-42% more
input tokens with NO resolution gain, while a ~1.2K-token locations list
(file paths, function names, line anchors) delivers a third to half of
the same exploration reduction at a twelfth of the cost.

- **Never inject large retrieved code payloads into prompts.** Retrieval
  results do not get pasted into the system prompt or the turn context;
  the agent retrieves what it needs through its own tools instead.
- **Prefer location lists over payloads.** When pre-retrieval context is
  warranted, ship the ~1.2K-token index (where the answer lives), not
  the content itself.
- **Append retrieval rankings to the ANSWER, not the prompt**, whenever
  the task shape allows - the source paper's one unambiguous win
  (+15.2 points Acc@10 at zero token cost): the retrieval surface rides
  the reply the user sees, not the context the model pays for on every
  iteration.
- Per-result budgets stay capped at the source (`ToolResultMaxTokens`);
  digest-at-entry (`agent.tool_digest`) continues that cap past
  truncation when enabled.

## Break-even observation masking (agent.prompt_masking)

Opt-in lane (context-engineering C4, leaves 03-01 + 03-02): when
`agent.prompt_masking.enabled` is true, the loop's per-iteration masking
pass may rewrite older fence-bearing tool observations to a one-line
placeholder in the RESEND view - the stored conversation history is
never altered, only what goes back out to the provider. The pass fires
at masked-cadence steps (`step mod (cadence_multiplier * keep_recent) ==
0`), never masks the newest `keep_recent` (K, default 8) observations,
and never touches assistant messages or tool_calls. Whether it fires is
a pure economics decision (`llm.Decide`): masking saves
`R * c * B` resend tokens (R stale observations, c cached-to-full price
ratio, B bytes saved each) but re-reads the fresh prefix at full price
`S`; the mask happens only when `R*c*B > (1-c)*S`. At c <= 0.05 the
rule can never pass at any realistic operating point - masking simply
never fires, which is correct: when cached input is nearly free,
resending is cheaper than rewriting. `cache_price_ratio` (c, default
0.1) has a per-model override in models.json5 that wins when > 0. Flag
off (default) never calls Decide and the resend bytes are untouched.

## Source digests + spill recall (agent.tool_digest)

Opt-in lane (context-engineering M5, leaf 03-03): when
`agent.tool_digest.enabled` is true, tool outputs at or above
`threshold_tokens` (default 3000, 3 chars/token, matching the loop's
`ToolResultMaxTokens` ceiling) are digested AT ENTRY - deterministic,
no LLM calls: section headers, code blocks, tables, identifiers, and
error lines are kept; prose is compressed to one line per section.
Outputs at or under `verbatim_max_chars` (default 300) are always kept
verbatim (the paper's verbatim rule). The full original is spilled to
disk; the digest carries a one-line recall pointer (`read_spilled`)
that re-reads the verbatim source on demand. Digests are deterministic
(same input, same digest - pinned by `TestToolDigestDeterministic`), so
they stay byte-stable across resend iterations and preserve the
prompt-cache prefix. Flag off (default) keeps today's
`ToolResultMaxTokens` truncation; outputs the truncation would keep are
byte-identical.

## Observability

### Logging
- Compaction events (tokens before/after, split-turn status, file tracking count)
- Context pressure events per compressor stage
- Summarization operations (legacy path)
- Message drop decisions (hard limit)
- Performance statistics

### Metrics
- Context utilization percentage
- Compaction success rate and tokens saved
- Summarization success rate
- Message drop frequency
- Average compression quality score
- Per-section system-prompt size (`agent.prompt_section.bytes` in
  `metrics.db` `metrics_live`, issue #193): one point per non-empty prompt
  section per assembly, tagged `section` (e.g. `agents-context`,
  `custom-<title>-N`), `stable`, `turn`, `session_id`; value is the section
  body's byte length. Emitted by `AgentLoop.recordPromptSections`
  (internal/agent/loop.go) whenever a recorder is wired (daemon wires
  `metrics.Store`; session clones inherit via `ConfigSnapshot`).
- Ambient AGENTS.md injection is chain-scoped (project root -> session
  working dir, 8KB cap, issue #193); `AgentConfig.AgentsContextWholeTree`
  restores the legacy whole-tree walk as an explicit escape hatch.
- Eager skill bodies are ON by default (bughunt H5, 2026-11-27 — the
  posture was RE-FLIPPED from the #193 index-only default): surfaced
  skills ride the prompt with full bodies (up to 3, bounded by
  `MaxSkillContextTokens`). The index-only default was reverted because
  its `[load: file_read <SKILL.md path>]` pointers name paths OUTSIDE
  the per-session fence jail (refused unconditionally since
  `security.fence_enabled` shipped default-on) — the default prompt instructed
  an action the tool layer denies.
  `AgentConfig.SkillContextIndexOnly` restores the index-only posture
  as an explicit opt-out (index entries + load pointers, no bodies).
  The two defaults are coupled: do not flip one back without auditing
  the fence jail (docs/agents/invariants.md, fence section).
- CLAUDE.md is no longer dumped verbatim on the default path (issue #193
  increment 2): the artifact-context section always goes through
  `BuildFullArtifactContextBudgeted` — the allocator's
  `SystemDynamicDocs` share when the context-assembler seam is enabled,
  else `DefaultDocBudgetTokens` — so an over-budget doc carries the
  `[... CLAUDE.md truncated: NNNN/TTTT tokens ...]` notice instead of
  eating the window; `AgentConfig.ArtifactContextWholeDoc` restores the
  unbounded `BuildFullArtifactContext` dump as the escape hatch. The
  skills and artifact sections carry taxonomy kinds `skills` /
  `artifact-context` in the section tag (via
  `PromptBuilder.AddSectionWithKind`) so their bounded sizes aggregate
  across turns.

### Debug Info
- Current context composition — at debug level the loop logs one
  `prompt section` line per section per assembly
  (`stage=prompt_assembly`, `turn`, `section`, `stable`, `bytes`), the
  no-metrics.db lane of the same #193 telemetry.
- Compaction summary content and cumulative file operations
- Compressor stage reached
- Summarization model status
- Firewall rule effectiveness

## Edge Cases

### Compaction Failure
- Compactor returns without compacting (too few messages, empty conversation text)
- LLM summarization call fails or times out
- System falls back to compressor stage 2 (legacy summarization or tail-keep truncation)
- All failures are logged with reasons for debugging

### Summarization Failure (Legacy)
- Fallback to message dropping
- Logs failure reason for debugging
- Alternative summarization approaches attempted

### Critical Context Loss
- System messages always retained
- Anchor messages never compacted or dropped
- Compaction preserves structured knowledge rather than discarding it

### Model Context Limit
- Hard limit enforced to prevent errors
- Graceful degradation through three layers
- User notified of context constraints via logging

### Performance Degradation
- Monitoring detects slowdowns
- Adaptive strategies applied
- User notified of performance issues