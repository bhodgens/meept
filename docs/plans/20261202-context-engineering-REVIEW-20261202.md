# Context-Engineering Tree — Pre-Dispatch Design Review (2026-12-02)

Reviewed: `docs/plans/20261202-context-engineering/` (master.md + 8 branch
orchestrators + 24 leaves) against repo HEAD (a7727b00e, clean for all
cited files; sibling uncommitted edits touch only
`internal/config/schema.go` / `config/meept.json5` / `stt_rumble.go`,
4-line diffs, no cited anchors).

Verdict: the tree is unusually well pinned — nearly every `file:line`
anchor is exact. 5 majors and 12 minors must be fixed before dispatch;
none require redesign, only document reconciliation.

## MAJORS

M-1. F6 gate contradicts C4 economics at the operating point.
  C4 rule (master.md:179): mask iff `R*c*B > (1-c)*S` AND
  `B >= 20000`. Removed tokens B are always a subset of the suffix S
  (masked blocks are older than the cut), so `B <= S`. With defaults
  c=0.1, R=4 (static_remaining_calls default, 03-digest-masking
  orchestrator.md:131), the rule needs `B > 2.25*S` — impossible.
  At any R <= 9 and B<=S the inequality can never hold. Yet
  00T-e2e-suite.md T4 asserts a mask event at step 16 with no config
  override. Per plan-authoring rule (config-dependent scenario rows must
  name the override inline): either the F6 row pins
  `cache_price_ratio` high (e.g. 0.5) or `break_even=false`, or the
  floor/defaults change. Decide at master, not at dispatch.

M-2. R (remaining calls) unit conflation in 03-02.
  03-digest-masking/02-observation-masking.md:48-49 sources R from
  `AvailableBudgetForTurn` (internal/agent/conversation.go:90 — returns
  a TOKEN budget) else `static_remaining_calls` (a CALL count, default 4),
  and passes both into `Decide(..., remainingCalls int)`. Two different
  units feed one variable; the token path (tens of thousands) would mask
  almost always, the call path never (see M-1). Pin one semantic: calls.
  If a token-budget→calls conversion exists it must be written into the
  leaf.

M-3. C5 block-marker bytes do not match the existing trust markers.
  master.md:199-200 freezes block content as
  `<<<CONTEXT_SUMMARY>>` + text + `\n<<<END_CONTEXT_SUMMARY>>` and claims
  "marker literals already exist in context_firewall.go:24-36". They do
  not: the real constants are `ContextSummaryStart = "<<<CONTEXT_SUMMARY"`
  (no `>`) and `ContextSummaryEnd = "<<<END_CONTEXT_SUMMARY>>>"` (three
  `>`), and the firewall's wrapper emits
  `<<<CONTEXT_SUMMARY:turns_%d_to_%d>>>` (context_firewall.go:25-26,
  formatContextSummaryWrapper :33-36). C5's pinned literals would create
  a second marker dialect that the firewall boundary logic
  (context_firewall.go:47, :1063 markers-consumers) and 04-04's
  strip/rewrap idempotency rule never recognize. Fix: C5 either reuses
  `ContextSummaryStart/End` verbatim (recommended; then the leaf defines
  the exported bytes) or explicitly defines NEW literals and names the
  consumer updates. 04-progressive/01-prefix-blocks.md:41-46 already
  hedges ("if the marker exists only inside prompt template text...") —
  resolve it in master before dispatch.

M-4. C8 signature drift: master 3-arg vs leaf 4-arg.
  master.md:258 pins `SelectBlocks(messages, budget, query) []int`.
  05-selection/01-protected-set-idf.md:65-68 ships a 4-arg shape
  (+`importance map[string]float64`) and calls it "root-approved
  deviation D6". D6 exists nowhere (OPEN-QUESTIONS has D1-D5, Q1-Q3).
  Branch 08 consumes the 4-arg seam (08-attention-proxy
  01-importance-feed.md). Dispatch context carries master contracts
  verbatim — implementers would get the conflicting signature. Fix:
  amend master C8 to the 4-arg shape (work lands in the leaf, so master
  follows the leaf) and either add the deviation to OPEN-QUESTIONS as a
  real D#/note or drop the ID.

M-5. Masking config key family spelled four ways across docs.
  - master.md:234 (C7): CompactionConfig "gains masking/digest/
    progressive sub-blocks" at schema.go:972.
  - 03-02:44-62: explicitly REJECTS `[compaction.masking]`, ships
    `[agent.prompt_masking]` near schema.go:2818.
  - OPEN-QUESTIONS D3: `compaction.masking.cache_price_ratio`.
  - 03 orchestrator Notes: `masking.static_remaining_calls`.
  A leaf dispatched against master writes into the CompactionConfig
  block; the same feature's key is referenced three other ways. Pin one
  block name (`[agent.prompt_masking]` per the leaf's argument), fix
  master C7 line 234 and D3, and grep the tree for the old spellings.

## MINORS

m-1. loop.go ownership list incomplete. master.md:358-360 lists owners as
  02 → 04(04-03) → 05 read-only. In fact branch 03 also edits loop.go
  (03-02 T1/T3, 03-03 T3 budget region), 04-04 edits the loop.go restore
  region, 06-03 T1 adds a loop.go mapping hunk, 08-01 T2 a freeze hunk.
  And 05-01/02 are NOT read-only — 05-01 T3 modifies loop.go +
  conversation.go. Restate the sequence with all loop.go-editing leaves.

m-2. `internal/daemon/components.go` is touched by 04-02, 04-04, 06-01
  and 08-01 (one hunk each) with no serialization rule in master's
  cross-branch overrides. Same for `context_assembler_wiring.go`: 04-02
  adds WireProgressiveCompactor, 05-04 changes assemblerWorkConfig
  signature + caller (:79, :129), while master's dependency table says
  branch 05 depends only on 02 — allowing a 04||05 overlap on the file.

m-3. master.md:550 "Q1-Q5 answered 2026-12-02" is wrong on both axes:
  the OPEN-QUESTIONS decided table is D1-D5; Q1-Q3 are still OPEN (Q1 is
  exactly the spike model choice the same sentence names as open).

m-4. 00T manifest shape claim. 00T:34-35 says suites entries are
  `{name,dir,status}`; live entries also carry `diff`, `scenarios`,
  `note` (verified in e2e/manifest.json). Paraphrased schema — paste one
  real entry's field list instead.

m-5. 00T path_map claim stale for internal/llm/: listed 5 suites; live
  has 10 (adds dynamic-tools, llm-hop-tracing, llm-serving-tiers,
  context_warm, sovereign-parity). master.md:341 hedges with "e.g.",
  00T states it as the full list.

m-6. 01-02 anchor `docs/reference/http-api.md:537` — :537 is inside the
  /metrics/firewall section; the /metrics/live row is :522.

m-7. Anchor drift of a few lines (file:line claims vs HEAD):
  - 02-01: "boundOversizedSystemMessages call site :612" → actual :615.
  - 02-02: "loop holds loop.contextFirewall (loop.go:3673)" → :3678.
  - 06-02: "ModelDef construction site :737-740" → ModelDef struct is
    :74; :737 region is inside the mapping (leaf says grep-verify; the
    03 orchestrator's Notes cite it as a pattern anchor).

m-8. master.md:111-115 (C1) states cache_creation_tokens is "recorded
  from TokenUsage (write site internal/llm/client.go:2899-2902)". The
  client.go write site sets TokensSent/TokensRecv/TokensCached/
  ReasoningTokens only — LLMCallRecord.CacheCreationTokens has ZERO
  non-test writers outside anthropic.go (5 sites: :319/:1610/:2028/
  :2128/:2234). The OpenAI-compatible path never fills the column. This
  is exactly the parse gap branch 01 was built to find, but C1's prose
  overstates ("already ... recorded"); soften or pre-note the gap.

m-9. 06-02 Goal (c) says the profile "verifies via usage echoes"; its
  own Context (:46-50) says ObsDrop defines no usage echoes (that is
  AKV) and verification is TTFT-only. Drop the echo clause from Goal.

m-10. C4 reason string "cadence" can never be returned by Decide —
  cadence is wiring's job (03-01:31-32). Either mark it wiring-emitted in
  the contract or remove it from MaskDecision's value set.

m-11. F12 Test Gate source column says "C5/C7"; prefix persistence is
  C5 + the new session Store API (GetPrefixBlocks). C7 is the config
  schema contract. Re-cite.

m-12. 03 orchestrator ownership (line 52-54) says the digest hook lives
  in internal/agent/conversation.go; leaf 03-03 T3 modifies
  internal/agent/loop.go (budget region). Align the ownership list.

## VERIFIED ACCURATE (representative sample — full sweep run 2026-12-02)

- loop.go render pins: :6066 iterationBudgetViaSeam, :6073
  TruncateByTokens, :6086 GetWindowedMessages, :6095-6101 prefillStash,
  :6113-6153 hook prepend (append(pending,...) at :6151), :6155
  few-shot iteration==1 gate, :6211 MaskOutboundScoped, :6218-6227
  vision preflight, :2970 cloneMessagesForTransform, :6237 chatOpts
  assembly, :5669 ToolResultMaxTokens=3000, :6981-7001 dynamic tool
  budget region, :11245/:11446-11467 config-clone +
  buildConversationRestoreFn, :3651-3678 SetCompactor/firewall wiring.
- metrics/store.go: :271/:273 columns, :859 LLMCallRecord, :901
  RecordLLMCall, :1034-1036 SUM style, :998 AvgTTFTMs struct-field
  region.
- llm: models.go :168-175 TokenUsage, :675 PromptTokensDetails,
  client.go :1656 chatOptions, :1803 ChatOption, :1014 prompt_cache_key,
  11 CachedTokens sites all match; anthropic.go :1610 mapping;
  context_firewall.go :495/:514/:533 entrypoints, :599 processMessages,
  :623-625 disabled early-return, :637-664 inline compactor trigger,
  :669/:738 compressor/chunking, :574 DerivedConversationBudget;
  context_compactor.go :179/:422/:708/:814-817; warm.go :146;
  teardown.go :50/:130; runtime_manager.go :1153; spill.go :67/:98;
  slot_gate.go exists.
- agent/session: conversation.go :512/:683/:919/:90/:132/:695/:703/
  :1118, topics.go :14; store_sqlite.go :2134/:2612/:2672/:2698;
  session.go :1304; InsertCompaction/ReparentAfterCompaction confirmed
  ZERO non-test production callers (revival premise holds);
  CompactSession calls GetMessagePath only.
- config: schema.go :972/:1539/:2818/:2521, context_assembler_config.go
  :23 (Enabled default false — the F16 derived-share gate must set
  agent.context_assembler.enabled=true in-row; same defect class as
  M-1).
- daemon/memory: context_assembler_wiring.go :114-132/:151, exactly two
  assemblerWorkConfig callers (:79, :129); engine.go :449-453;
  allocator Memory=0.20; working/store.go :44-52/:68/:154/:259/:272.
- e2e: manifest 277 path_map keys; internal/metrics/ map matches the
  5 listed; suite dirs context_warm + sovereign-parity exist
  (sovereign-parity owns flagoff_test.go idiom); fakellm.go :106/:220/
  :516 exact.
- docs claims: agent-loop-tools.md:398-401 stale "skip TruncateByTokens"
  claim real; session_service.go:546 maybeCompact comment real,
  maybeCompact function truly absent; MaxMemoryContextTokens=2000 at
  conversation.go:33-34; EnforceMemoryItemBudget exists (loop.go:9232).
- Absence check: none of C1-C10 symbols pre-exist; tree is unambiguously
  PLANNED. Fence parity across all 33 docs: clean. Counts (8 branches,
  9 tracking rows, F1-F21) consistent.

## DISPOSITION

Majors M-1..M-5 and minors m-1..m-5, m-12 need doc edits before wave 0.
m-6..m-11 are cheap corrections in the same pass. No structural
re-design needed; fix order per plan-review posture: master.md first
(contracts C4/C5/C7/C8), then 00T rows, then branch leaves.
