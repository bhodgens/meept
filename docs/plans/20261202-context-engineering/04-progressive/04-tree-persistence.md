# Prefix Block Tree Persistence — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate test exists (prefix_test.go: TestPrefixBlocksRestore). Do NOT edit
> gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Persist prefix blocks through the existing tree-compaction
  API (revives dead code) + restore-time rehydration into prefixBlocks.
- **Dependencies:** 01-prefix-blocks.md
- **Estimated Context:** 60K
- **Budget:** wall 20m | calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C (parallel with 03 — file-disjoint)

## Goal

Each appended prefix block persists as a compaction node in the SQLite
message tree (InsertCompaction store_sqlite.go:2612 + ReparentAfterCompaction
:2672 — currently zero production callers), and session restore rehydrates
the blocks into prefixBlocks before the first render, so a daemon restart
keeps the compacted prefix. Sessions restored WITHOUT blocks restore
byte-identically to today.

## Context

- InsertCompaction(sessionID, parentID, summary string, compressedIDs []int64)
  inserts an entry_type='compaction' row; ReparentAfterCompaction
  re-parents newer messages under it so GetMessagePath (store_sqlite.go:2134)
  walks through the summary. MemoryStore twin: internal/session/session.go:1304.
- The dead-code trap: reviving both functions creates production callers
  (deadcode gate satisfied). Call each on the APPLY path? No — apply is
  agent-side without a store handle. Persistence belongs daemon-side: the
  WireProgressiveCompactor subscriber (leaf 02) or the apply reporting
  path must carry (sessionID, block text, compressedIDs) back to a
  store-wired component. This leaf adds a store-facing API on the
  progressive compactor: SetBlockSink(func(sessionID, block, range) error)
  — the daemon wires a sink that calls InsertCompaction +
  ReparentAfterCompaction; agent-side apply reports the block through the
  same sink seam (nil-safe: no sink = in-memory only, still works).
- Restore: buildConversationRestoreFn (loop.go:11491 region — grep at
  dispatch) filters to entry_type=="message" rows; compaction rows are
  excluded from model-visible history — correct: the RESTORE path must
  separately read compaction rows (GetCompactionEntries,
  store_sqlite.go:2698+ region — grep) and pre-load prefixBlocks.
- Content round-trip: store the block CONTENT (the C5-shaped text) as the
  compaction summary; rehydrate wraps it identically (idempotent shape —
  do not double-wrap markers; strip-then-rewrap or store raw text: decide
  once, pin in test).

## Verified Anchors

- internal/session/store_sqlite.go:2612 — InsertCompaction
- internal/session/store_sqlite.go:2672 — ReparentAfterCompaction
- internal/session/store_sqlite.go:2698 region — GetCompactionEntries (grep)
- internal/session/session.go:1304 — MemoryStore InsertCompaction twin
- internal/agent/loop.go:11491 region — buildConversationRestoreFn (grep at dispatch)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package llm  (on ProgressiveCompactor, leaf-02 type)
func (pc *ProgressiveCompactor) SetBlockSink(sink func(BlockPersist) error) // nil-safe
type BlockPersist struct { SessionID string; BlockText string; FromMsgID, ToMsgID int64 }
package session (Store interface + both stores)
// GetPrefixBlocks(sessionID string) ([]string, error) — ordered compaction
// block texts for the session (new query over entry_type='compaction'
// rows, chronological).
```

### What This Leaf Consumes

- C5 prefixBlocks (leaf 01); leaf-02 ProgressiveCompactor; existing store
  compaction API.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|---------|----------------|------------|------------|
| T1 | Store: GetPrefixBlocks on the Store interface + SQLiteStore (SELECT over entry_type='compaction' ORDER BY id) + MemoryStore twin; both stores get production callers via restore | Modify: internal/session/store_sqlite.go, internal/session/session.go (+ store interface file — grep `type Store interface`) | `go build ./internal/session/` | method undefined | compiles |
| T2 | Sink seam on ProgressiveCompactor (SetBlockSink nil-safe + BlockPersist) + daemon wiring: components.go sink closure calling InsertCompaction + ReparentAfterCompaction (compressedIDs = the snapshotted range IDs — wire the range from the snapshot state; if the subscriber lacks IDs, thread them through StartSegment state from leaf 02 — SMALL interface addition allowed, report it) | Modify: internal/llm/progressive.go, internal/daemon/components.go | `go build ./internal/daemon/` | SetBlockSink undefined | compiles |
| T3 | Restore rehydration: buildConversationRestoreFn (or the loop restore path that builds the Conversation) reads GetPrefixBlocks and calls AppendPrefixBlock for each, wrapping text in the C5 shape idempotently (strip existing markers before wrap; pin proves no double-wrap) | Modify: internal/agent/loop.go (restore region) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestPrefixBlocksRestore -count=1` | gate RED | GREEN |
| T4 | Pins appended to existing test files: (a) internal/session — GetPrefixBlocks ordering + empty sessions; (b) internal/agent — no-blocks restore unchanged (byte-identical restore path when GetPrefixBlocks returns empty) | Modify: existing internal/session/*_test.go, internal/agent/*_test.go (append) | `go test -p 2 ./internal/session/ -count=1 && go test -p 2 ./internal/agent/ -run TestRestoreWithoutBlocksUnchanged -count=1` | pins absent | green |
| T5 | Docs: persistence + restore semantics in the loop/session workflow docs (one paragraph each; cite the revived API) | Modify: docs/workflows/<loop doc>.md, docs/workflows/<session doc if any> | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F12 GREEN; package tests green; build/vet/gofmt clean
- [ ] InsertCompaction/ReparentAfterCompaction now have production callers
      (deadcode gate; grep proves it)
- [ ] No double-wrapped CONTEXT_SUMMARY markers (idempotent pin)
- [ ] Sessions without blocks restore byte-identically (pin)
- [ ] Sink nil-safe; no sink => in-memory only, no error
- [ ] Flag-off byte-identical (block persistence only under progressive
      enabled)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (esp. any leaf-02
   interface addition); 4. Marker idempotency rule chosen.

## Review Checklist (For Review Agent)

- [ ] ReparentAfterCompaction called on the persist path (otherwise
      GetMessagePath never walks through the block — verify the re-parent
      target matches the block row)
- [ ] Restore ordering chronological; multi-epoch sessions keep all blocks
- [ ] MemoryStore twin consistent (tests use both stores where cheap)
- [ ] No debug artifacts; gofmt clean

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do NOT change the compaction-row schema or write path — the existing
  InsertCompaction JSON content shape (CompactionContent) stays; blocks
  reuse it (summary text + compressedIDs = range).
- If GetMessagePath rerouting changes existing tree reads, run the full
  internal/session package (it has compaction tests from the original
  feature — memorystore_reparent_test.go :176 region references the
  shape).
