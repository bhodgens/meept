# Selection-Based Windowing — Branch Orchestrator

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (01-protected-set-idf.md, 02-supersession.md,
  03-dependency-edges.md, 04-ring-capacity.md)
- **Scope:** M4 ReCAP tier-1 — scored history selection (protected set,
  session-IDF query overlap, supersession marks, one-hop dependency
  revival) + the working-ring capacity upgrades from the report follow-ups.

## Goal

Replace pure-recency windowing membership with scored selection: blocks
are picked for the resend view by (a) protection (user messages, anchors,
latest edit/write per file), (b) IDF-weighted identifier overlap with the
turn query, (c) stale-mark demotion (Jaccard supersession), (d) one-hop
dependency revival. Membership only — chronological order never changes
(prefix stability). ReCAP no-attention evidence: beats full history and
summarization on conversation-heavy tasks at ~8% of the context tokens
(report section 1). Plus the four ring upgrades already ranked in the
repo's context-reduction follow-ups (allocator-derived capacity, config
knob, importance-weighted eviction, evicted-turn sketches).

## Architecture

New package internal/agent/blockscore (pure scoring: identifiers, IDF,
Jaccard, scores) + selection integration at the render seam (leaf 01
owns the SelectBlocks entry; leaf 02 adds stale marks; leaf 03 adds the
depends_on edge table + revival). Selection runs ONCE per turn at
freeze (branch-02 integration) or per-render in legacy mode; output =
chronological index list. Omission notice appended when blocks drop.
Ring leaf (04) is independent (memory tier, config + eviction semantics)
and runs parallel with 01-02.

## Interface Contracts

C8 verbatim in ../master.md. Owner: 01. Consumers: 02, 03.

Cross-leaf file ownership (STRICT):
- 01: NEW internal/agent/blockscore/ (package: identifiers.go, idf.go,
  scores.go), internal/agent/loop.go selection hook (after branch-02+
-03 land; loop.go ownership window coordinated by root), config
  [agent.selection] block.
- 02: internal/agent/blockscore/supersession.go (new file, same package —
  file-disjoint from 01), conversation-side stale-flag storage (new
  field + accessor on Conversation in prefix_blocks.go-adjacent NEW file
  conversation_marks.go — file-disjoint).
- 03: internal/agent/blockscore/edges.go (new file), depends_on derived
  table in internal/session (NEW file store_edges.go + Store interface
  addition — coordinate with root: store interface changes serialize
  against branch 04 leaf 04's interface addition; different methods, both
  additive — dispatch 03 after 04-04 to keep the interface file clean).
- 04: internal/memory/working/store.go, internal/daemon/context_assembler_wiring.go
  (assemblerWorkConfig), internal/config/context_assembler_config.go.
  NOTE: context_assembler_wiring.go is SHARED with branch 04 leaf 02 —
  dispatch this leaf only after 04-02 lands (master cross-branch
  ownership overrides the branch table for this file).

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-protected-set-idf.md | leaf | branches 02,03 done (loop hook) | 70K | A |
| 02 | 02-supersession.md | leaf | 01 (blockscore package exists) | 60K | B |
| 03 | 03-dependency-edges.md | leaf | 01, 02, 04-04 | 60K | C |
| 04 | 04-ring-capacity.md | leaf | none | 50K | A (parallel with 01) |

## Dispatch Protocol

Wave A: 01 || 04 (file-disjoint). Wave B: 02. Wave C: 03 (after 04-04
COMPLETE for the Store interface file). Reviews in-session; commits per
leaf; loop.go window for 01 coordinated by root (after branch 03 COMPLETE).

## Review Checklist

- [ ] C8 SelectBlocks exact; chronological output; membership-only
- [ ] Protected set never dropped even over budget (gate F13)
- [ ] Stale marks reversible (config/flag), never delete text
- [ ] Revival one-hop bounded by delta budget (gate F15)
- [ ] Omission notice lowercase, appended at tail
- [ ] Ring: config knob honored; 0 = derived share; sketches resident;
      eviction order importance-aware; flush queue never drops
- [ ] Flag-off byte-identical both features; gate tests untouched;
      -count=10 determinism on all scoring tests

## Coding Conventions

Verbatim from ../master.md Coding Conventions. Add: float epsilon
everywhere in scores; sort map keys before iteration (pitfall 26);
blockscore package has NO imports beyond stdlib (pure).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | small + efficient + low/no resolution loss | selection = ReCAP tier-1 (no-attention approx beats full history) | F13-F15 |
| R3 | do not omit | ring upgrades (report follow-up list items 1-4) | F16 |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-protected-set-idf | VALIDATED | 1 | landed with 02 (wire-then-land); orchestrator wired RegisterSelectionToolCall + Normalized + Superseded into production call sites |
| 02-supersession | VALIDATED | 1 | three-arm dominance proxy documented; stale = membership exclusion (F14 semantics) |
| 03-dependency-edges | VALIDATED | 1 | indices key space end-to-end; mutexio nolints per house pattern; orchestrator wired offsetFor |
| 04-ring-capacity | VALIDATED | 1 | derived 0.20*window flows to tierpolicy ceiling; sketches count against MaxTokens; Flush filters, never drops |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-protected-set-idf | 25m | 110 | full | internal/agent sweep ~130s |
| 02-supersession | 20m | 90 | full | same |
| 03-dependency-edges | 20m | 90 | full | same |
| 04-ring-capacity | 15m | 60 | low | internal/memory sweep |

Dispatch policy per root master.md.

## Integration Test Plan

Root commands scoped to internal/agent/, internal/memory/,
internal/session/, internal/config/, e2e rows F13-F16; flagoff GREEN;
determinism -count=10 on selection outputs.

## Test Gate

Root rows F13, F14, F15, F16. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- Identifiers: code-like tokens >= 4 chars + dotted paths, short stop
  list, session-scoped document frequencies (ReCAP Table 5 via report
  section: beta 0.1, lambda 0.5, Jaccard 0.5, delta 0.1 — C8 defaults
  mirror these; keep them config-overridable).
- Edit/write detection: file paths from edit/write tool-call arguments
  (grep the tool names in internal/tools/builtin — the leaf enumerates
  which tools count as edit/write and pins the list in the test).
- Attention-proxy (branch 08) feeds importance scores LATER — leaf 01
  leaves a score-channel seam (importance map input, default empty) so
  08 plugs in without re-plumbing.
