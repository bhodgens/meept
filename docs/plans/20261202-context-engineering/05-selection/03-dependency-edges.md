# Dependency Edges + One-Hop Revival — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (selection_test.go: TestDependencyRevival). Do NOT edit
> gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** depends_on derived edge table (session store) + one-hop
  expansion in SelectBlocks: each selected block pulls unselected,
  non-stale predecessors under a (1+delta) budget.
- **Dependencies:** 01, 02, and branch 04-04 (Store interface file clean)
- **Estimated Context:** 60K
- **Budget:** wall 20m | calls 90 | thinking full
- **Budget exceptions:** internal/agent sweep ~130s
- **Concurrency Group:** C

## Goal

Edges record "block b substantively built on block a" via the harness
proxy for ReCAP attention edges: b's tool-call arguments or result cite
identifiers that first appeared in a (file handoffs, "verify what I
grepped" shapes). Edges persist per session (derived table — survives
restart, unlike stale marks). At selection, each selected seed pulls
one-hop predecessors (chronologically earlier, non-stale) while
c(C) <= (1+delta)*B_t; newly added predecessors are not seeds (one hop
only).

## Context

- Store surface: internal/session Store interface + SQLiteStore +
  MemoryStore. Additive methods: SetMessageEdges(sessionID, edges
  []MessageEdge), GetMessageEdges(sessionID) ([]MessageEdge, error) with
  MessageEdge{FromIdx, ToIdx int64} (indices into the session's message
  sequence — message IDs where available; see T1 note). NEW file
  store_edges.go + one interface line + migration-free table (CREATE
  TABLE IF NOT EXISTS on first use, following the store's existing
  lazy-table pattern — grep how session_store creates side tables).
- Edge computation: at freeze, for each tool-call/assistant block b,
  for each identifier in b that ALSO appears in exactly one earlier
  block a's FIRST-APPEARANCE set (identifier seen first in a), add
  edge a->b. Cap degree: max 8 outgoing edges per block (ReCAP observed
  ~6.5 avg; cap prevents explosion). Pure function in
  blockscore/edges.go.
- SelectBlocks integration: after the greedy pack (leaf 01), one-hop
  expansion pass: for each selected seed in chronological order, for each
  non-selected, non-stale predecessor a with c(C)+c(a) <= (1+delta)*B,
  add a. Newly added are NOT seeds. delta = SelectionConfig.DependencyExpansion.

## Verified Anchors

- internal/session/store_sqlite.go — side-table creation pattern (grep
  `CREATE TABLE IF NOT EXISTS` at dispatch)
- internal/agent/selection.go — leaf-01 SelectBlocks (expansion hunk)
- internal/agent/blockscore/ — leaf-01/02 package

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package blockscore
type Edge struct{ FromIdx, ToIdx int }
func DeriveEdges(blocks []IdentifierInfo, maxOutDegree int) []Edge
package session (Store interface + both stores, store_edges.go)
type MessageEdge struct{ FromIdx, ToIdx int64 }
SetMessageEdges(sessionID string, edges []MessageEdge) error
GetMessageEdges(sessionID string) ([]MessageEdge, error)
// SelectBlocks consumes edges: expansion pass per Goal.
```

### What This Leaf Consumes

- C8 SelectBlocks (leaf 01); StaleSet (leaf 02); blockscore identifiers.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | blockscore/edges.go: first-appearance map + DeriveEdges (pure, degree-capped, deterministic order — sort by (FromIdx, ToIdx)) + pin -count=10 appended to existing test file | Create: internal/agent/blockscore/edges.go; Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/blockscore/ -run TestDeriveEdges -count=10` | absent | green x10 |
| T2 | Store edges: store_edges.go (SQLite lazy table + MemoryStore map), Store interface additions, round-trip pin appended to existing internal/session test file | Create: internal/session/store_edges.go; Modify: Store interface file, store_sqlite.go (method receiver file — grep where partial methods live; keep methods in store_edges.go), internal/session/session.go | `go test -p 2 ./internal/session/ -run TestMessageEdgesRoundTrip -count=1` | methods undefined | green |
| T3 | Selection expansion pass per Goal ((1+delta) budget, one-hop, non-stale, not-seeds) + loop wiring: persist DeriveEdges output at freeze via SetMessageEdges; feed GetMessageEdges into SelectBlocks | Modify: internal/agent/selection.go, internal/agent/loop.go, internal/agent/loop_progressive.go (freeze hunk — coordinate with branch 04 if concurrent; edges persist through the sink seam? NO — direct store call where the loop holds the store; grep how the loop reaches session.Store today; if it does not, route through the daemon sink pattern and report) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestDependencyRevival -count=1` | gate RED | GREEN |
| T4 | Config: DependencyExpansion already in C8 (0.1) — verify wired; degree cap constant pinned (8) | Modify: internal/config/schema.go (only if missing) | `go build ./internal/config/` | n/a | compiles |
| T5 | Docs: edges subsection (proxy rule, degree cap, persistence, one-hop math) | Modify: docs/workflows/<loop doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F15 GREEN; sweeps green; build/vet/gofmt clean; -count=10 pins
- [ ] One hop only (newly added never seed); delta budget enforced
- [ ] Edges deterministic; store round-trip both stores
- [ ] Flag-off byte-identical; gate edits absent

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (esp. how the loop
reaches the store for edge persistence); 4. First-appearance rule exact.

## Review Checklist (For Review Agent)

- [ ] Degree cap enforced in DeriveEdges (not in selection)
- [ ] Stale predecessors excluded (StaleSet consumed)
- [ ] Expansion respects (1+delta) on cumulative c(C), not per-edge
- [ ] Store methods have production callers (deadcode)
- [ ] No interface-breaking changes (additive only)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Index vs message-ID: the tree uses parent pointers; edges reference
  session-sequence indices — if the store's natural key is row ID, use
  IDs and document the mapping; keep ONE key space (mixing breaks
  round-trips).
- Deep chains (search -> diagnosis -> edit -> test) revive only one hop —
  accepted (ReCAP same); multi-hop is future work ONLY IF 08 lands with
  importance data showing misses (not in this tree).
