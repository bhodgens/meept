# Progressive Compaction — Branch Orchestrator

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (01-prefix-blocks.md, 02-background-summarizer.md,
  03-trigger-epoch.md, 04-tree-persistence.md)
- **Scope:** M3 APEC — append-only prefix of segment summaries (C5),
  background summarization off the critical path (C6), tau_soft/tau_hard
  triggers with epoch rollover, persistence through the tree compaction API.

## Goal

The only summarization path in the post-tree design. Segments of completed
turns are summarized by a background goroutine (turn.terminal subscriber,
replace-discard); READY summaries append to prefixBlocks (C5) rendered
between the system prompt and the tail. The prefix is append-only so its
KV entries stay valid across compaction boundaries (APEC 31.3% post-compaction
hit vs 7-9% monolithic; accuracy +8.7pts; cost -25.3% — report section 1).
tau_hard (0.9) keeps a synchronous fallback as the correctness floor.
When the accumulated prefix itself reaches its cap, one synchronous full
compaction starts a new append-only epoch. The firewall's existing
Compact path demotes to overflow-only fallback.

## Architecture

State: prefixBlocks []llm.ChatMessage on Conversation (C5, leaf 01).
Trigger: loop-side check where iterBudget is computed (loop.go:6066
region) — token count vs tau thresholds against the trigger budget
(context_limit minus output reserve; allocator-derived when the seam is
on, else DerivedConversationBudget firewall.go:574-584 region).
Background lane: WireProgressiveCompactor daemon wiring (leaf 02)
subscribing TopicTurnTerminal (topics.go:14), replace-discard goroutine
(voice-warm pattern, voice_wiring_contextwarm.go:365-372 region).
Apply: next loop iteration observes work READY -> appendPrefixBlock + set
tail start = snapEnd+1. Epoch: prefix tokens >= PrefixSoftCapTokens ->
stop backgrounding; tau_hard breach -> sync full compaction (reuses the
existing compactor summarizer) -> prefix = [new block], new epoch.
Persistence (leaf 04): InsertCompaction/ReparentAfterCompaction
(store_sqlite.go:2612/2672 — zero production callers today) store each
block; restore rehydrates prefixBlocks before the first render.

## Interface Contracts

C5 and C6 verbatim in ../master.md. Owners: 01 (C5), 02 (C6 summarizer),
03 (trigger/epoch consuming both), 04 (persistence consuming C5).

Cross-leaf file ownership (STRICT):
- 01: internal/agent/conversation.go (prefixBlocks + accessors + render
  integration in buildMessageList/GetWindowedMessages), NEW
  internal/agent/prefix_blocks.go.
- 02: NEW internal/llm/progressive.go (ProgressiveConfig,
  ProgressiveCompactor type), internal/daemon/context_assembler_wiring.go
  (WireProgressiveCompactor), internal/daemon/components.go (wiring call
  — ONE hunk, appended near the working-producer wiring).
- 03: internal/agent/loop.go (trigger check + apply + sync fallback),
  internal/llm/context_firewall.go (demote inline Compact to
  overflow-only — gate on overflow, not utilization), config schema
  [compaction.progressive] block.
- 04: internal/session/store_sqlite.go (block persistence via the
  existing API + a read helper), internal/agent/loop.go restore region
  (rehydration), internal/session/session.go MemoryStore twin.

Dispatch order: 01 first (C5 is the render surface). Then 02 || 03? No —
03 edits loop.go which 02 does not; but 03's apply point consumes 02's
ProgressiveCompactor type. ORDER: 01 -> 02 -> 03 -> 04 (03 before 04 is
fine; 04 depends on 01 + store API only — dispatch 04 parallel with 03).

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-prefix-blocks.md | leaf | branch 02 done (render integration touches GetWindowedMessages) | 60K | A |
| 02 | 02-background-summarizer.md | leaf | 01 | 70K | B |
| 03 | 03-trigger-epoch.md | leaf | 01, 02 | 70K | C |
| 04 | 04-tree-persistence.md | leaf | 01 | 60K | C (parallel with 03 — file-disjoint) |

## Dispatch Protocol

Per waves above; briefs include C5/C6 verbatim + worktree path + no-commit
rules. Reviews in-session with the named gate tests; commits per leaf;
report COMPLETE to root. loop.go serialization: 03 holds the loop.go
ownership window for this branch (cross-branch: after 02-append-only
COMPLETE; coordinate with root before dispatching 03 if branch 05 is
also active).

## Review Checklist

- [ ] Prefix blocks render in order [system, blocks..., tail] in BOTH
      buildMessageList and GetWindowedMessages; never truncated/scored/masked
- [ ] Block content shape exact (C5 trust markers)
- [ ] Background apply never blocks the turn (gate: latency unchanged)
- [ ] tau_hard sync fallback works with background lost (gate)
- [ ] Epoch rollover resets prefix to exactly one new block
- [ ] Restore rehydrates blocks (gate F12); legacy sessions without
      blocks restore unchanged
- [ ] Firewall inline Compact only on overflow (utilization trigger removed
      when progressive enabled; byte-identical when disabled)
- [ ] Flag-off byte-identical; gate tests untouched; loop.go hunks minimal

## Coding Conventions

Verbatim from ../master.md Coding Conventions.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | avoid compaction... low/no resolution loss | progressive = the only summarizer; append-only prefix preserves cache | F9-F12 |
| R3 | do not omit | firewall demotion (03 T3) completes the M3 scope | 03 T3 |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-prefix-blocks | VALIDATED | 1 | ef3b3fcea; canonical marker constants; budget-reserved render in both producers |
| 02-background-summarizer | VALIDATED | 1 | ef3b3fcea; SegmentStore narrow interface; replace-discard pin exactly-once |
| 03-trigger-epoch | VALIDATED | 1 | ef3b3fcea; APEC order + high-water mark; firewall demotion via progressiveActive; orchestrator dropped 2 deadcode helpers |
| 04-tree-persistence | VALIDATED | 1 | ef3b3fcea; PASS-THROUGH marker rule; voice restore site included; revives InsertCompaction/ReparentAfterCompaction |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-prefix-blocks | 15m | 60 | full | none |
| 02-background-summarizer | 25m | 110 | full | internal/agent sweep ~130s |
| 03-trigger-epoch | 25m | 110 | full | same |
| 04-tree-persistence | 20m | 80 | full | none |

Dispatch policy per root master.md.

## Integration Test Plan

Root commands scoped to internal/agent/, internal/llm/,
internal/session/, internal/daemon/, e2e rows F9-F12; flagoff GREEN;
restore-with-blocks and restore-without-blocks both exercised.

## Test Gate

Root rows F9, F10, F11, F12. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- The existing synchronous compactor (context_compactor.go Compact) is
  REUSED as the summarizer backend for the background lane and the tau_hard
  fallback — its cut-point logic (findCutPoint :422, KeepRecentTokens)
  already identifies segment boundaries; leaf 02 adapts it for
  segment-range summarization.
- Scap default 40K / tail 20K per the paper's best config (Scap=40K/H=20K,
  85.81% acc); defaults land in config comments citing the report.
- KV rewind on publish is branch 06's C9 — this branch exposes the publish
  HOOK POINT (a daemon-side callback seam in WireProgressiveCompactor);
  06 fills it. Keep the seam nil-safe.
