# Context Engineering — Implementation Orchestrator (Root)

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 8 branch directories + root gate leaf `00T-e2e-suite.md`
- **Scope:** Rebuild meept context management around prefix-cache preservation:
  cache telemetry, append-only turn prompts, break-even-gated observation
  masking, background progressive compaction, selection-based windowing,
  local-tier KV work, prompt-side guardrails, and a spike-gated attention
  proxy. Source report: `CONTEXT_ENGINEERING_REPORT.md` (repo root, M0-M7).

## Goal

Meept's per-iteration window (`TruncateByTokens` + `GetWindowedMessages`,
internal/agent/loop.go:6073/6086) re-renders the prompt every LLM iteration,
which defeats the provider prefix cache on every iteration after the first.
Five 2026 papers (ObsDrop, CompactionBench/APEC, ReCAP, Context-Has-a-Price,
AKV; analyses in the report) converge on one rule: cached prefix tokens cost
~0.1x (cloud) or ~0x (local), so cost and latency are governed by how often
the prompt prefix is broken, not by prompt length. Requirements:

- R1 (user, verbatim): "The intention is to have meept avoid context
  compaction. I want the most optimal way to do this while keeping context
  small + efficient + low/no resolution loss."
- R2 (user): "assess these papers/repos for ways that we can improve our
  cache/context engineering" — the report is the assessment; this tree is
  the implementation.
- R3 (user): "Do not omit anything or leave it for implement later" — every
  report methodology M0-M7 has a branch here; the two previously-deferred
  items (attention proxy, AKV client) are leaves, the proxy spike-gated.

Non-goals: replacing the SQLite message tree, changing session/branch
semantics, removing the firewall/budget safety nets (all demoted to
backstops, never deleted), any server-side engine fork.

## Architecture

The rendered prompt becomes an append-only three-region structure consumed
by every branch:

```
[ system prompt, stable sections, PromptCacheBoundary ]   (existing, untouched)
[ prefix summary blocks ]        (C5: immutable, appended by 04 branch)
[ selected history, chronological ]   (C8: membership scored by 05 branch)
[ live tail of the current turn ]     (appends only, frozen by C2/C3)
```

Control flow per turn after the full tree lands:

1. Selection (05) picks history membership; the renderer emits the four
   regions once at iteration 1 (02 freezes the snapshot, C3).
2. Iterations 2..N append only new assistant/tool messages to the frozen
   snapshot (C3). No truncation, no firewall reduction mid-turn (02).
3. Tool results above threshold are digested at entry with spill recall
   (03 leaf 03), deterministic, no model calls.
4. At masked steps (t mod K' = 0) the break-even policy (C4) decides whether
   one batched masking event pays for its cache break (03 leaf 01/02).
5. Between turns, the background summarizer (04 leaf 02) summarizes the
   completed segment; on READY it appends a prefix block (C5) off the
   critical path; tau_hard stays a synchronous fallback (04 leaf 03); the
   block persists through the tree compaction API (04 leaf 04).
6. On the llama.cpp tier, publishing a prefix change triggers slot erase +
   re-Warm (06 leaf 01); on vLLM the ObsDrop profile is opt-in (06 leaf 02);
   AKV payload fields ride capability detection (06 leaf 03).
7. Every decision reads cache telemetry (01: cached/uncached/output per
   call, per-session hit rate, break detector).

Everything is opt-in (C7); flag-off paths are byte-identical, pinned per
branch in the e2e suite.

## Interface Contracts

Deviations not permitted; an implementer who cannot satisfy a contract
exactly STOPs and reports to the orchestrator. All contracts verified live
2026-12-02; implementers re-grep anchors before editing (line numbers drift).

### C1: Cache telemetry read helpers (internal/metrics)

```go
// Owner: 01-instrumentation/01-cache-stats.md
// Consumers: 03-digest-masking (C4 inputs), 06-kv-tier (verify_via), metrics live surface (01-02)
package metrics

// SessionCacheStats returns cached/uncached/output token sums and the
// hit ratio for one session over its recorded llm_calls rows.
// No rows -> zero-value CacheStats, ok=false.
func (s *Store) SessionCacheStats(sessionID string) (CacheStats, bool)

type CacheStats struct {
    CachedTokens    int64 // SUM(tokens_cached)
    UncachedTokens  int64 // SUM(tokens_sent) - SUM(tokens_cached), floored at 0
    OutputTokens    int64 // SUM(tokens_received)
    Calls           int64 // row count
    HitRatio        float64 // CachedTokens / (CachedTokens+UncachedTokens); 0 when denom 0
}

// DetectCacheBreak returns true when the session's latest call cached
// fewer than half the tokens of the previous call's prompt (the
// Context-Has-a-Price break detector definition).
func (s *Store) DetectCacheBreak(sessionID string) (bool, error)
```

`tokens_cached`, `cache_creation_tokens`, `tokens_sent`, `tokens_received`
already exist on `llm_calls` (internal/metrics/store.go:271-273) and are
recorded from `TokenUsage` (internal/llm/models.go:168-175; write site
internal/llm/client.go:2899-2902). KNOWN GAP (verified 2026-12-02): the
client.go write site fills TokensSent/TokensRecv/TokensCached/
ReasoningTokens but NOT CacheCreationTokens - the column has ZERO
non-test writers outside internal/llm/anthropic.go (5 sites: :319,
:1610, :2028, :2128, :2234), so OpenAI-compatible paths never persist
cache-creation counts. This is exactly the parse gap branch 01's T4
report must confirm and close. Anthropic fills `CacheCreationTokens`
(internal/llm/anthropic.go:1610). Branch 01 verifies parse coverage and
fills gaps; it does NOT re-plumb what exists.

### C2: Frozen-prompt chat option (internal/llm)

```go
// Owner: 02-append-only/01-frozen-option.md
// Consumers: 02-append-only/02-turn-snapshot.md, context_firewall.go
package llm

func WithFrozenPrompt(enabled bool) ChatOption
// chatOptions gains field: frozenPrompt bool (default false)
// ContextFirewall.processMessages (context_firewall.go:599) early-returns
// the input messages unchanged when chatOpts.frozenPrompt is true, EXCEPT
// boundOversizedSystemMessages (safety) — documented in the leaf.
```

### C3: Turn prompt snapshot (internal/agent)

```go
// Owner: 02-append-only/02-turn-snapshot.md
// Consumers: 02-append-only/03-frozen-lanes.md, 04-progressive (apply point)
package agent

// On AgentLoop:
// turnPromptSnapshot []llm.ChatMessage  — the frozen iteration-1 render
// turnPromptHash   string              — sha256 of the rendered bytes
//
// freezeTurnPrompt(messages []llm.ChatMessage)   — iteration 1
// appendTurnMessages(msgs ...llm.ChatMessage)    — iterations 2..N, append-only
// Overflow guardrail: before each LLM call the loop checks the snapshot
// against ValidateContextSize (context_firewall.go ValidateContextSize);
// on would-be overflow with agent.append_only_prompt.overflow_fallback
// == "rerender" (default), the loop re-renders via the legacy path
// (TruncateByTokens + GetWindowedMessages) for the REST of the turn.
```

`reasoningCycle` render point: loop.go:6086 (`GetWindowedMessages`) through
loop.go:6237 (chatOpts). `TruncateByTokens` call at loop.go:6073 is skipped
on the frozen path.

### C4: Break-even masking policy (internal/llm)

```go
// Owner: 03-digest-masking/01-break-even-policy.md
// Consumers: 03-digest-masking/02-observation-masking.md
package llm

type MaskingPolicyConfig struct {
    Enabled              bool
    KeepRecent           int     // K, default 8
    CadenceMultiplier    int     // K' = multiplier*K, default 2 (mask at t mod K' == 0)
    CachePriceRatio      float64 // c, default 0.1
    BreakEven            bool    // default true
    MinSavingsFloorTokens int    // default 20000 (existing minSavings, context_compactor.go:817)
}

// NOTE on the defaults at the operating point: masked tokens B are always a
// subset of suffix S (masked blocks are OLDER than the cut), so B <= S. With
// c=0.1 and R<=9 the rule R*c*B > (1-c)*S can NEVER hold (it needs B>2.25*S).
// This is by design: break-even masking fires only on expensive-cache or
// long-remaining endpoints (c>=0.2 with R>=8, or BreakEven=false). Gate
// scenarios asserting a mask event MUST override cache_price_ratio (or set
// break_even=false) IN THE SCENARIO ROW. The F6/F7 rows below name it.

type MaskDecision struct {
    ShouldMask bool
    Reason     string  // "break_even_ok" | "break_even_fail" | "floor" | "disabled"
}                       // "cadence" is emitted by WIRING (leaf 03-02),
                        // never by Decide — cadence is not an economics answer.

// tokensRemoved B, suffixTokens S (tokens after the first masked message),
// remainingCalls R. Rule (Context-Has-a-Price Eq. 2): mask iff
// R*c*B > (1-c)*S AND B >= MinSavingsFloorTokens.
func (c *MaskingPolicyConfig) Decide(tokensRemoved, suffixTokens, remainingCalls int) MaskDecision
```

### C5: Prefix blocks (internal/agent + internal/llm summary shape)

```go
// Owner: 04-progressive/01-prefix-blocks.md
// Consumers: 04-progressive/02-background-summarizer.md, 03-trigger-epoch.md, 04-tree-persistence.md
package agent

// On Conversation:
// AppendPrefixBlock(block llm.ChatMessage)        — immutable once appended
// PrefixBlocks() []llm.ChatMessage
// Render order: buildMessageList (conversation.go GetMessages path) and
// GetWindowedMessages (conversation.go:919) emit
// [system, prefixBlocks..., windowed tail]. Prefix blocks are NEVER
// truncated, scored, or masked.
// Block content shape (frozen, consumer-visible):
//   Role: llm.RoleSystem
//   Content: ContextSummaryStart (+"<<<CONTEXT_SUMMARY>>>") + "\n" + summary
//            text + "\n" + ContextSummaryEnd ("<<<END_CONTEXT_SUMMARY>>>")
// CANONICAL BYTES: reuse the EXISTING constants ContextSummaryStart /
// ContextSummaryEnd from internal/llm/context_firewall.go:25-26. Note the
// asymmetry: Start has TWO trailing '>' ("<<<CONTEXT_SUMMARY>"), End has
// THREE ("<<<END_CONTEXT_SUMMARY>>>"). The firewall's own wrapper
// (formatContextSummaryWrapper, :33-36) emits the turns_N_to_M variant;
// prefix blocks emit the PLAIN variant, which is legal (both parse as the
// same trust-marker family; boundary consumers at :47/:1063 match on the
// constants, not on the turns-variant bytes). Block builders use the
// constants, never re-typed literals.
```

### C6: Progressive compactor (internal/llm + internal/daemon wiring)

```go
// Owner: 04-progressive/02-background-summarizer.md
// Consumers: 04-progressive/03-trigger-epoch.md, 06-kv-tier (publish hook)
package llm

type ProgressiveConfig struct {
    Enabled            bool
    TauSoft            float64 // default 0.5 of trigger budget
    TauHard            float64 // default 0.9
    SummaryCapTokens   int     // Scap, default 40000
    TailBudgetTokens   int     // H, default 20000
    PrefixSoftCapTokens int   // accumulated-prefix epoch cap, default 136000
    MaxInflight        int     // default 1 (replace-discard)
}

// Segment snapshot = (sessionID, fromMsgID, toMsgID int64) resolved from
// the session store; the summarizer serializes the ID range, summarizes
// with the existing prefix as context, reports READY with the block text.
// Daemon side:
// WireProgressiveCompactor(b *bus.MessageBus, store session.Store, pc *llm.ProgressiveCompactor, logger *slog.Logger) *bus.Subscriber
//   — subscribes agent.TopicTurnTerminal (internal/agent/topics.go:14),
//     same replace-discard goroutine pattern as WireWorkingProducer
//     (internal/daemon/context_assembler_wiring.go:151).
```

### C7: Config schema (internal/config)

```go
// Owner: per-branch config leaves; schema anchors verified:
// CompactionConfig internal/config/schema.go:972 (gains ONLY the [compaction.progressive] sub-block)
// ContextAssemblerConfig internal/config/context_assembler_config.go:23 (gains WorkingMaxTokens int)
// NEW [agent.append_only_prompt], [agent.prompt_masking], [agent.tool_digest],
//     and [agent.selection] blocks in schema.go near AgentCompactionConfig (schema.go:2818)
// Masking/digest config is NOT under [compaction] - masking is cadence-driven
// (step count) and must work with compaction disabled ([agent.prompt_masking],
// resolved by leaf 03-02 over the master's earlier compaction-sub-block idea).
// New llm fields ride the EXISTING mapping pattern: loop builds llm.* config
// structs from loop.config (loop.go:3651-3675 SetCompactor wiring is the
// exemplar). internal/llm NEVER imports internal/config (import cycle rule).
```

### C8: Selection scoring (internal/agent)

```go
// Owner: 05-selection/01-protected-set-idf.md
// Consumers: 05-selection/02-supersession.md, 03-dependency-edges.md
package agent

type SelectionConfig struct {
    Enabled             bool
    BudgetTokens        int     // default 24000
    IdentifierMinLen    int     // default 4
    JaccardStale        float64 // default 0.5
    DependencyExpansion float64 // delta, default 0.1
    Lambda              float64 // lexical channel weight, default 0.5
}

// SelectBlocks(messages []llm.ChatMessage, budget SelectionConfig, query string,
//              importance map[string]float64) []int
// 4-arg shape (importance keyed by message index; empty map = lexical-only)
// is CANONICAL per root-approved deviation D6 (OPEN-QUESTIONS); consumers:
// 02/03 + branch 08.
// Returns INDICES in chronological order (membership only; order never changes).
// Protected set (always included, may exceed budget): all user-role messages,
// anchor messages (isAnchorMessageUnsafe, conversation.go:683), and the
// latest edit/write tool result per modified file. Omission notice appended
// when blocks were dropped: "[N earlier messages omitted; workspace remains available]"
```

### C9: Slot API + KV rewind (internal/llm)

```go
// Owner: 06-kv-tier/01-slot-rewarm.md
// Consumers: 04-progressive (publish hook via daemon wiring), 06-02 profile
package llm

// On RuntimeManager (runtime_manager.go; TeardownBaseURL at teardown.go:130
// is the URL-resolution exemplar; llamaServerEraseRoute teardown.go:50 is
// the pinned route):
func (m *RuntimeManager) SlotInfo(ctx context.Context, endpointKey string) ([]SlotState, error)
func (m *RuntimeManager) EraseSlot(ctx context.Context, endpointKey string, slotID int) error
// RewindAndWarm: erase the session's slot then Warm the new prefix via the
// existing Warm lane (internal/llm/warm.go:146). v1 assumes LRU single-
// session-per-slot (slot_gate.go approximates); verify via TTFT deltas.
```

### C10: AKV payload fields + capability probe (internal/llm)

```go
// Owner: 06-kv-tier/03-akv-client.md
package llm
// chatOptions gains akvDrop map[string][]int and akvReposition []int.
// Serialization adds OPTIONAL top-level payload fields "drop_message" and
// "reposition" (zero-based message indices) ONLY when capability is proven.
// Capability probe: one throwaway request carrying a trivial reposition;
// AKV servers echo usage.prompt_tokens_details.drop_skipped_tokens /
// repos_tokens (internal/llm/models.go:675 prompt_tokens_details shape);
// HTTP 400 (strict server) or absent echo = capability off, fields never
// sent again this session. Flag-off = fields never constructed.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-e2e-suite.md | leaf (gate) | none | 80K | 0 (alone, first) |
| 01 | 01-instrumentation/ | branch | 00T | — | 1 |
| 02 | 02-append-only/ | branch | 01 | — | 2 |
| 03 | 03-digest-masking/ | branch | 01, 02 | — | 3 |
| 04 | 04-progressive/ | branch | 02 | — | 4 |
| 05 | 05-selection/ | branch | 02 | — | 5 |
| 06 | 06-kv-tier/ | branch | 01, 04 | — | 6 |
| 07 | 07-guardrails-docs/ | branch | 04 | — | 7 |
| 08 | 08-attention-proxy/ | branch (spike-gated) | 05 | — | 8 |

Branches run in numeric order: 02's client.go option hunk and 06's client.go
payload fields are cross-branch same-file (serialize 06 after 02); 04's
publish hook consumes 06's C9 for the llama tier (06 before its live-verify
leaf, or 04 lands with verify deferred to 06 — see 04 orchestrator).

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`. Repo protocol: meept
`orchestrator-commit-protocol` (stage exact paths only; re-check
`git log --oneline -3` + `git status` before every commit; one terminal
action per commit).

### Worktree (before wave 1)

```
git worktree add .hermes/worktrees/context-engineering -b plan/context-engineering
```

All dispatches name that absolute worktree path as the working directory.
Merge to main only at top-level completion (all leaves COMPLETE, gates
green), then remove the worktree and branch.

### Phase 0: Root test gate

1. Dispatch `00T-e2e-suite.md` alone. It authors `e2e/suites/context-engineering/`
   (per-branch test files + `flagoff_test.go` byte-identical controls) and
   the `e2e/manifest.json` `suites` entry + `path_map` additions for
   `internal/agent/`, `internal/llm/`, `internal/metrics/` (EXTEND existing
   lists; never remove entries; verified: manifest has 277 path_map keys,
   e.g. `internal/llm/` currently maps to daemon-lifecycle, runtime-guards,
   continuity-regressions, session-affinity, session-teardown).
2. Validate RED in-session (never delegate validation): run
   `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1`;
   failures must be missing-implementation only. Map every test to the
   Test Gate matrix rows; apply the delta protocol (lesser artifact updates
   to greater; sanctioned deletion only with written rationale).
3. RED gate files cannot commit alone (pre-commit-u1000 compiles the staged
   set — meept `pre-commit-errors-and-truncation`). Keep gate files in the
   worktree UNCOMMITTED; they land in the same commit as branch 01's first
   implementation leaf, with the gate justification in the commit body.
4. Mark 00T TESTS_VALIDATED in the tracking table.

### Phase 1+: Branch waves

Per branch orchestrator. Cross-branch file-serialization overrides:

- `internal/agent/loop.go` is owned sequentially by 02 (02-02, 02-03),
  then 03 (03-02 masking wiring + 03-03 digest budget hook), then 04
  (04-03 trigger/apply, then 04-04 restore rehydration), then 05 (05-01
  selection hook + 05-02 mark/revival hunks; 05-03 freeze hunk; the
  05-01/02 conversation.go legacy-mode hook serializes with 04-01's
  render edits), then 06-03 (AKV mapping hunk) and 08-01 (freeze
  importance hunk) last. NEVER two branches editing loop.go in one wave.
- `internal/llm/client.go` is owned by 02-01 (option), then 06-03 (fields).
- `internal/llm/context_firewall.go` is owned by 02-02, then 04-03.
- `internal/llm/models.go` is owned by 03-02 (CachePriceRatio), then
  06-02 (ObsDrop fields), then 06-03 (usage echo fields).
- `internal/daemon/components.go` hunks: 04-02 (progressive wiring),
  then 04-04 (sink closure), then 06-01 (rewind hook), then 08-01
  (proxy attention wiring) - one appended block each, strictly in that
  order.
- `internal/daemon/context_assembler_wiring.go`: 04-02 adds
  WireProgressiveCompactor; 05-04 changes assemblerWorkConfig (callers
  :79/:129). SERIALIZED: 05-04 dispatches only after 04-02 lands (this
  overrides the branch-dependency table's "05 depends on 02" for this
  one file; branch 05's ring leaf 04 may run parallel with branch 04's
  leaves 01-03 but NOT with 04-02).
- `internal/agent/conversation.go` is owned by 03-03 (digest hook),
  then 04-01 (prefix blocks render), then 05-01 (legacy-mode selection
  hook).
- `internal/session` Store interface file: 04-04 (GetPrefixBlocks)
  lands BEFORE 05-03 (SetMessageEdges/GetMessageEdges).
- `internal/config/schema.go` hunks: one leaf per branch lands its own
  block; schema edits are appended blocks — orchestrator serializes any
  two leaves whose blocks touch adjacent regions.

Per leaf: dispatch with the full leaf text + this master's contracts
verbatim + Coding Conventions + worktree path + "Do NOT commit. Do NOT run
git add. Do NOT use read_file on existing source files — explore with
search_files or terminal cat. After writing a file, do NOT read it back.
Report what you built, files touched, and any deviations."

Review in-session (main model, never delegated). On pass: stage the leaf's
exact declared paths, commit `git commit -- <paths>`, bump the tracking
table. Max 3 re-dispatch loops per leaf, then escalate.

### Phase 2: Integration review

After all branches COMPLETE: run the root Integration Test Plan commands,
resolve cross-branch drift, run `make agents-check` (new package rows not
needed — no new packages except `internal/agent/blockscore` if 05 splits
it; add the row if so), gofmt all touched files, verify no
line-number corruption (`grep -rn '^\s*[0-9]\+|' --include='*.go'` over
touched dirs), commit integration changes, merge per Worktree section.

## Review Checklist

The orchestrator verifies each child in-session:

- [ ] All tasks from the leaf document implemented; gate tests untouched
      (`git diff` over e2e/suites/context-engineering/ shows no impl-leaf
      edits — any diff is automatic NEEDS_FIXES)
- [ ] Interface contracts satisfied exactly (signatures, types, paths)
- [ ] All specified files created/modified at exact paths
- [ ] Flag-off byte-identical: the branch's flagoff test passes and no
      default flipped (opt-in rule)
- [ ] `go build ./...` + `go vet` clean on touched packages;
      `gofmt -l` empty on touched files
- [ ] No `internal/` code imports `internal/config` from `internal/llm`
- [ ] No scope creep; no debug artifacts; no `_ = err` shapes
      (pre-commit-errors gate); no line-number corruption
- [ ] New exported symbols have production callers (deadcode gate will
      fail otherwise; unwired leaves are blocked by design)

Output: APPROVED or a list of specific gaps.

## Coding Conventions

Passed to every implementation agent verbatim:

- Go 1.27 (GOTOOLCHAIN from go.mod). gofmt before reporting.
- Tests: macOS full sweeps use `go test -p 2` (port exhaustion rule).
  New feature tests live in the hermetic e2e tier
  (`e2e/suites/context-engineering/`, `//go:build e2e`); package-internal
  assertions go into EXISTING `_test.go` files only — no new unit files.
- Errors: `fmt.Errorf("context: %w", err)`; no `_ = call`; no `panic(err)`;
  no ignored errors (pre-commit-errors gate scans added lines).
- No `time.Now().UnixNano()` / `math/rand` for IDs — `pkg/id.Generate()`.
- No I/O under mutex; nil-guard every Set*; two-value map reads.
- `internal/llm` cannot import `internal/config` (cycle) — config values
  cross via plain structs mapped at the loop/daemon layer.
- Go float comparisons in scoring code: epsilon compare, never `!=`;
  sort keys before map-range accumulation; determinism tests use
  `-count=10` (pitfall 26).
- Tool results carry `<<<TOOL_OUTPUT:id>>>` fences from
  `Conversation.AddToolResult` (conversation.go:512) — masking and digest
  leaves MUST preserve fence byte-identity
  (`ToolOutputMarkerEnd`, internal/llm/tool_output_markers.go:27).
- All UI text lowercase; user-facing omission notices lowercase.
- Docs: hyphens, never em-dashes; feature code changes update
  `docs/workflows/<pkg>.md` in the same leaf or the branch docs leaf.

## Requirement Traceability

| Req | Source (user words, verbatim) | Plan element | Verified by |
|-----|-------------------------------|--------------|-------------|
| R1 | "avoid context compaction... most optimal way... small + efficient + low/no resolution loss" | 02 (append-only), 03 (masking + digests), 04 (progressive), 05 (selection) | e2e: prefix-stability, masking, prefix-blocks, selection suites |
| R2 | "assess these papers/repos for ways that we can improve our cache/context engineering" | CONTEXT_ENGINEERING_REPORT.md + every branch implements its methodology | Test Gate matrix F1-F21 |
| R3 | "Do not omit anything or leave it for implement later" | M0->01, M1->02, M2->03, M3->04, M4->05, M5->03-03, M6->06, M7->07; deferred proxy/AKV -> 08/06-03 | Child index covers all eight methodologies |
| R4 | "create a hierarchical tree to implement that" | this tree | compliance scan + this table |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-e2e-suite | VALIDATED | 1 | 02a1eac21: 14 files, 27 F-row tests; RED witnessed (compile proof via stub-neutralization); rig fixes by orchestrator (FlushInterval, token-signature poll, kv_tier RegisterConfig) |
| 01-instrumentation | COMPLETE | 1 | branches: 66ade4d6e (01-01) + db71c2139 (01-02); F1/F2 GREEN |
| 02-append-only | COMPLETE | 3 | fcb557581 (02-01+02-02 combined, wire-then-land) + d1490704d (02-03); F3-F5 pins green; orchestrator fixes: hook tail-append under frozen mode (masked-tail slice correctness), deadcode probe removals |
| 03-digest-masking | COMPLETE | 3 | c4da9de24 (03-01+03-02 combined) + abc8e8366 (03-03); F6/F7/F8 pins green; held-policy wire-then-land pattern reused |
| 04-progressive | COMPLETE | 4 | ef3b3fcea (all four leaves, wire-then-land); orchestrator fixes: dropped 2 deadcode helpers, DefaultProgressiveConfig normalized into the loop lane build; F9-F12 unit pins green (e2e rows gate-RED pending branches 05/06 symbols) |
| 05-selection | COMPLETE | 4 | ecc9a5d82 (01+02) + leaves 03+04 commit; F13-F16 unit pins green (e2e rows gate-RED pending branch 06 symbols) |
| 06-kv-tier | COMPLETE | 3 | single batch commit; F17-F19 unit pins green; e2e rows gate-RED pending suite compile (branch 06 landed - suite now compiles) |
| 07-guardrails-docs | PENDING | 0 | |
| 08-attention-proxy | PENDING | 0 | spike-gated |

## Execution Budgets

| Leaf/branch | Wall | Tool calls | Thinking | Gate exceptions |
|-------------|------|-----------|----------|-----------------|
| 00T-e2e-suite | 25m | 120 | full | none |
| 01-01 cache-stats | 15m | 60 | full | none |
| 01-02 live surface | 15m | 50 | low | none |
| 02-01 frozen option | 10m | 40 | low | none |
| 02-02 turn snapshot | 25m | 100 | full | none |
| 02-03 frozen lanes | 25m | 100 | full | none |
| 03-01 policy | 15m | 60 | full | none |
| 03-02 masking wiring | 25m | 100 | full | none |
| 03-03 source digests | 25m | 100 | full | none |
| 04-01 prefix blocks | 15m | 60 | full | none |
| 04-02 summarizer | 25m | 110 | full | none |
| 04-03 trigger/epoch | 25m | 110 | full | none |
| 04-04 tree persistence | 20m | 80 | full | none |
| 05-01 scoring | 25m | 110 | full | none |
| 05-02 supersession | 20m | 90 | full | none |
| 05-03 edges | 20m | 90 | full | none |
| 05-04 ring capacity | 15m | 60 | low | none |
| 06-01 slot rewarm | 25m | 100 | full | none |
| 06-02 obsdrop profile | 15m | 60 | low | none |
| 06-03 akv client | 25m | 100 | full | none |
| 07-01 guardrails+docs | 20m | 70 | low | none |
| 08-00 spike | 40m | 150 | full | spike may run a local llama-server (~10m bounded) |
| 08-01/02 conditional | 25m | 110 | full | only on spike PASS |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; children run under a no-progress
stall watchdog, not a wall-clock cap; time-box-steer at ~1.5x declared wall,
audit tool calls at 2x. `low`-tier briefs open with "MECHANICAL LEAF:
minimal deliberation; do not re-derive pinned contracts."

## Integration Test Plan

Branch-complete when its orchestrator's gates pass. Root integration:

```
go build ./...
go vet ./...
go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1   # all GREEN incl. flagoff controls
go test -p 2 ./internal/agent/ ./internal/llm/ ./internal/metrics/ ./internal/config/ ./internal/session/ ./internal/daemon/ -count=1
make agents-check
make lint-ci        # or scoped analyzers on changed packages under sibling traffic
```

Cross-boundary checks: prefix blocks rendered on a RESTORED session (04-04
persistence x C5 render); masking consults C1 stats (03 x 01); KV rewind
fires on prefix publish (06 x 04); AKV probe never fires when disabled
(06-03 flagoff).

## Test Gate

Root gate leaf: `00T-e2e-suite.md` — authors the full suite below, RED.
Branch orchestrators carry per-branch matrices referencing these rows.

| # | Feature | Source | Suite test (e2e/suites/context-engineering/) | Status |
|---|---------|--------|----------------------------------------------|--------|
| F1 | cached/creation/output tokens recorded per call | C1 | telemetry_test.go: TestTelemetryTokensRecorded | PENDING |
| F2 | per-session hit rate + break detector | C1 | telemetry_test.go: TestSessionCacheStats, TestDetectCacheBreak | PENDING |
| F3 | append-only turn prefix byte-stable across iterations | C3 | append_only_test.go: TestTurnPrefixByteStable | PENDING |
| F4 | frozen-prompt firewall bypass + rerender fallback | C2/C3 | append_only_test.go: TestFirewallFrozenBypass, TestOverflowFallbackRerender | PENDING |
| F5 | transform/pii lanes run once per turn | C3 | append_only_test.go: TestLanesFrozenAfterIteration1 | PENDING |
| F6 | batched masking at K'=2K with placeholder | C4 | masking_test.go: TestBatchedMaskingCadence, TestMaskedPlaceholderShape (scenario sets cache_price_ratio=0.5, break_even on - default 0.1 cannot pass break-even; see C4 note) | GREEN (gap tree 20261204-f6-wireloss-gap: root cause was test-evidence channel - suite mustJSON HTML-escaping hid `<<<masked:` from Contains needles; wire was never lossy. Fix: SetEscapeHTML(false) in suite_test.go. Full suite ok incl. R1 digest wiring + R2 AKV probe-400 fixes.) |
| F7 | break-even gate refuses uneconomical mask (low c) | C4 | masking_test.go: TestBreakEvenRefusesAtLowC (scenario at default c=0.1 asserts NO mask; also a c=0.03 row) | PENDING |
| F8 | source digests + spill recall | M5 | digest_test.go: TestSourceDigestAtEntry, TestSpillRecallPointer | GREEN (R1 gap-tree fix 2026-12-04: digest hook threaded to task-scoped loops via RegistryConfig.ToolDigest/ToolDigestSpill) |
| F9 | prefix blocks render system+prefix+tail | C5 | prefix_test.go: TestPrefixBlockRenderOrder | PENDING |
| F10 | background apply off critical path | C6 | prefix_test.go: TestBackgroundApplyNoLatencySpike | PENDING |
| F11 | tau_hard sync fallback + epoch rollover | C6 | prefix_test.go: TestTauHardFallback, TestEpochRollover | PENDING |
| F12 | prefix blocks persist and restore | C5 + session Store API (04-04 GetPrefixBlocks) | prefix_test.go: TestPrefixBlocksRestore | PENDING |
| F13 | protected set never dropped | C8 | selection_test.go: TestProtectedSetSurvives | PENDING |
| F14 | supersession demotes stale blocks | C8 | selection_test.go: TestSupersessionMark | PENDING |
| F15 | one-hop dependency revival | C8 | selection_test.go: TestDependencyRevival | PENDING |
| F16 | ring capacity config + derived share | C7 | ring_test.go: TestWorkingRingCapacityConfig | PENDING |
| F17 | slot erase + re-Warm on publish | C9 | kv_tier_test.go: TestRewindAndWarm (fake llama server) | PENDING |
| F18 | ObsDrop profile opt-in, flag-off byte-identical | M6 | kv_tier_test.go: TestObsDropProfileFlagOff | PENDING |
| F19 | AKV fields probe + fallback on 400 | C10 | akv_test.go: TestAKVProbeFallback, TestAKVDisabledNeverSendsFields | PENDING |
| F20 | guardrails: memory budget pinned, flag-off goldens | M7 | flagoff_test.go: TestFlagOffByteIdentical, TestMemoryBudgetRespected | PENDING |
| F21 | attention-proxy spike verdict | 08 | docs artifact, not a test — 08 orchestrator tracks | PENDING |

Statuses: PENDING | DELTA | VALIDATED. Delta log lives here.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- `CONTEXT_ENGINEERING_REPORT.md` (repo root) is the source assessment;
  branch orchestrators cite its sections. It lives OUTSIDE the tree dir on
  purpose (non-leaf files in a tree dir fail the structural checker).
- Companion doc `../20261202-context-engineering-OPEN-QUESTIONS.md` (sibling
  of this dir) holds residual decisions (decisions D1-D5 ratified
  2026-12-02; questions Q1-Q3 remain OPEN — Q1 is the spike model choice,
  decided by 08-00's verdict; D6 there is the C8 4-arg signature
  deviation).
- Branch 08 is spike-gated: leaves 08-01/08-02 dispatch ONLY on a PASS
  verdict from 08-00 (research-gated tree pattern). A FAIL verdict marks
  the branch BLOCKED-VERDICT with the spike artifact as the record — that
  is completion of the branch's scope, not deferral.
- Meept gate traps for the orchestrator: RED gate files cannot commit alone
  (u1000); deadcode gate flags any exported symbol without production
  callers (wire-then-land ordering matters per branch); `make mutexio` and
  other analyzers may transiently fail in packages siblings are editing —
  scope them.
