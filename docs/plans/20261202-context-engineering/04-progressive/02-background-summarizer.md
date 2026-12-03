# Background Progressive Summarizer — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (prefix_test.go: TestBackgroundApplyNoLatencySpike).
> Do NOT edit gate tests. Do NOT commit. Do NOT use read_file on existing
> source files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C6 — ProgressiveConfig + ProgressiveCompactor type
  (llm-side: segment serialize -> summarize via existing compactor backend
  -> READY block) + WireProgressiveCompactor daemon bus subscriber
  (replace-discard) + config block.
- **Dependencies:** 01-prefix-blocks.md
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 110 | thinking full
- **Budget exceptions:** internal/agent + internal/daemon sweeps ~130s each
- **Concurrency Group:** B

## Goal

A turn.terminal subscriber snapshots the completed turn range and
launches ONE background summarize (max in-flight 1, replace-discard):
new terminal arrives while a job runs -> drop the in-flight result when
it lands, start fresh from the newest range. Summarization reuses the
existing compactor's summary backend (structured prompt, trust markers)
with the existing prefix as context. The foreground turn NEVER waits
(APEC: 85% compaction time overlapped; gate measures no latency spike).

## Context

- Subscriber pattern: internal/daemon/context_assembler_wiring.go:151
  WireWorkingProducer — SubscribeT on agent.TopicTurnTerminal
  (topics.go:14), panic-recovered goroutine per event, never blocks the
  bus. WireProgressiveCompactor mirrors this shape.
- Replace-discard precedent: voice context-warm lane
  (internal/daemon/voice_wiring_contextwarm.go:365-372 region — grep
  RoutePartial).
- Summarizer backend: internal/llm/context_compactor.go Compact (:179)
  + getCompactionPrompt (:708 region) — reuse the prompt + Chatter; the
  segment range serializes messages fetched from session.Store
  (GetMessagePath family — grep the store interface for range reads;
  if only parent-chain reads exist, serialize the range via message IDs
  through GetTree/session store reads — report the chosen accessor).
- Wiring call site: internal/daemon/components.go near the
  WireWorkingProducer call (grep it; ONE appended hunk).
- Chatter availability: the summarizer needs an llm.Chatter — the loop
  builds the compactor today at loop.go:3667 via NewContextCompactor
  (compactor.go:144 — cfg, summarizer Chatter, tokenizer, logger); the
  daemon-side wiring for THIS lane takes the same chatter the loop uses
  (pass through components where the working producer gets its deps;
  segment summarization can call the compactor's
  summarizeMessages path, context_compactor.go:345).

## Verified Anchors

- internal/daemon/context_assembler_wiring.go:151 — WireWorkingProducer
- internal/agent/topics.go:14 — TopicTurnTerminal
- internal/llm/context_compactor.go:179 — Compact
- internal/daemon/voice_wiring_contextwarm.go:365-372 — replace-discard lane region
- internal/llm/context_compactor.go:708 — getCompactionPrompt region

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C6 verbatim (../master.md): ProgressiveConfig fields + defaults;
ProgressiveCompactor with segment-snapshot state (sessionID, fromMsgID,
toMsgID) and READY report; WireProgressiveCompactor(b, store, pc, logger)
*bus.Subscriber.
```

### What This Leaf Consumes

- C5 AppendPrefixBlock (leaf 01); session.Store; existing compactor
  prompt/Chatter; bus patterns.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | ProgressiveConfig + ProgressiveCompactor in internal/llm/progressive.go: segment snapshot (sessionID + ID range), StartSegment (spawns goroutine, in-flight CAS), TryCollect (returns READY block text + range, nil otherwise; replace-discard on newer snapshot), all ctx-aware; summarize via compactor prompt + Chatter with prefix-as-context | Create: internal/llm/progressive.go | `go build ./internal/llm/` | types undefined (gate) | compiles |
| T2 | WireProgressiveCompactor in context_assembler_wiring.go: SubscribeT turn.terminal; per-event recovered goroutine -> pc.StartSegment(range); nil-store/nil-pc => return nil (no subscriber) exactly like WireWorkingProducer | Modify: internal/daemon/context_assembler_wiring.go, internal/daemon/components.go (one wiring hunk) | `go build ./internal/daemon/ && go vet ./internal/daemon/` | symbol undefined | compiles |
| T3 | Config block: [compaction.progressive] fields per C6 + defaults (Enabled false, TauSoft 0.5, TauHard 0.9, SummaryCapTokens 40000, TailBudgetTokens 20000, PrefixSoftCapTokens 136000, MaxInflight 1) + comments citing APEC best config | Modify: internal/config/schema.go | `go build ./internal/config/` | fields undefined | compiles |
| T4 | Package pins appended to existing test files: (a) llm — TryCollect replace-discard (two rapid snapshots -> only newest survives); (b) daemon — subscriber nil-guards (typed-nil rule) | Modify: existing internal/llm/*_test.go, internal/daemon/*_test.go (append) | `go test -p 2 ./internal/llm/ -run TestProgressiveReplaceDiscard -count=1 && go test -p 2 ./internal/daemon/ -run TestProgressiveWiringNilGuards -count=1` | pins absent | green |
| T5 | Gate F10 support: the background apply path measured by the e2e test (FakeLLM slow summarize; turn latency unchanged) — ensure TryCollect is non-blocking and the apply happens between iterations, not inside an LLM call | (integration with 03's apply point — deliver the seam; F10 goes GREEN when 03 lands) | n/a (03 verifies) | seam present | seam reviewed |

## Self-Verification Checklist

- [ ] Builds + vets clean on llm/daemon/config; gofmt clean
- [ ] Max one in-flight job (CAS guard); replace-discard proven (pin)
- [ ] Subscriber never blocks the bus (recovered goroutine pattern)
- [ ] Summarizer failures logged + dropped, never panic to the bus
- [ ] Flag-off: Enabled=false => WireProgressiveCompactor returns nil,
      zero subscribers; gate tests untouched

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (esp. the session
   range accessor chosen); 4. The publish-hook seam location for branch 06.

## Review Checklist (For Review Agent)

- [ ] C6 fields exact + defaults exact
- [ ] No I/O under mutex (spill rule parity — serialize-then-summarize
      outside locks)
- [ ] nil-guard every setter; typed-nil not boxed into interfaces
- [ ] components.go hunk is ONE appended block near working-producer wiring
- [ ] Deadcode: TryCollect/StartSegment have callers (03 will complete the
      loop side; until then the subscriber is the caller — verify it)

Output: APPROVED or specific gaps with file + line references.

## Notes

- The summarizer Chatter call must respect the quota/slot rules of any
  client call (route through the normal Chatter — no bypass lanes).
- Snapshot ranges use message IDs (int64), never offsets — stable across
  concurrent appends.
- If session.Store lacks an ID-range read, ADD a small read helper in
  internal/session (leaf 04 territory — coordinate: keep the accessor in
  THIS leaf only if it is a pure query on an existing interface; else
  STOP and report for orchestrator sequencing with leaf 04).
