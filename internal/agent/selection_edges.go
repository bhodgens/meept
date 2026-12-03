package agent

import (
	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/llm"
)

// Dependency-edge selection integration (plan 20261202-context-engineering,
// contract C8, leaf 05-selection/03-dependency-edges.md; one file so the
// expansion hunk stays reviewable beside loop_selection.go).
//
// One-hop expansion: after the greedy pack, each SELECTED seed block pulls
// its unselected, non-stale predecessors while the cumulative selected
// token cost fits (1 + delta) * BudgetTokens (delta =
// SelectionConfig.DependencyExpansion). Newly added predecessors are NOT
// seeds — exactly one hop (deep chains revive only their first link;
// ReCAP-identical, accepted by the leaf). Stale predecessors are excluded
// via the freeze-time StaleSet (leaf 02; the demotion beats dependency —
// an edge cannot resurrect a superseded block that the query did not
// revive).
//
// Edges arrive in WINDOWED index space (the same indices SelectBlocks
// scores); the loop maps persisted per-session edges from conversation
// index space at the call site (loop_selection.go), mirroring the stale
// marks' offset mapping.

// SelectionDependencyMaxOutDegree is the degree-cap constant pinned by
// leaf 03 (the cap itself lives in blockscore.DeriveEdges — enforced at
// derivation, never re-applied here; the review checklist pins that
// split).
const SelectionDependencyMaxOutDegree = blockscore.MaxOutDegree

// WithSelectionEdges carries the (windowed-index) dependency-edge table
// into SelectBlocks through the SelectionConfig carrier (the C8 canonical
// shape stays 4-arg; same pattern as WithSelectionStaleMarks).
func WithSelectionEdges(budget SelectionConfig, edges []blockscore.Edge) SelectionConfig {
	if len(edges) == 0 {
		return budget
	}
	out := budget
	out.edges = make([]blockscore.Edge, len(edges))
	copy(out.edges, edges)
	return out
}

// expandDependencies runs the one-hop revival pass over the packed
// selection. seedSet is the packed membership (protected + greedy);
// messages supply token estimates; profiles are the per-block identifier
// data (already computed by SelectBlocks — reused, never recomputed).
// Returns the ADDED indices sorted ascending; the caller folds them into
// the output and the dropped count. Edges whose endpoints fall outside
// the message range are ignored (defensive: a window shorter than the
// edge table).
func expandDependencies(
	messages []llm.ChatMessage,
	profiles []blockscore.IdentifierInfo,
	blockTokenEstimate []int,
	stale map[int]struct{},
	seedSet map[int]struct{},
	budget SelectionConfig,
) []int {
	edges := budget.edges
	if len(edges) == 0 {
		return nil
	}
	n := len(messages)

	limit := float64(budget.BudgetTokens) * (1.0 + budget.DependencyExpansion)
	used := 0
	for i := 0; i < n; i++ {
		if _, in := seedSet[i]; in {
			used += blockTokenEstimate[i]
		}
	}

	// Deterministic pass: edges sorted by (FromIdx, ToIdx) — DeriveEdges'
	// output contract; store reads re-sort to the same order. Seeds in
	// chronological order = edge iteration order (FromIdx ascending).
	// Per-seed predecessor pull is chronological via the same sort.
	added := map[int]struct{}{}
	for _, e := range edges {
		from, to := e.FromIdx, e.ToIdx
		if from < 0 || from >= n || to < 0 || to >= n {
			continue
		}
		if _, isSeed := seedSet[to]; !isSeed {
			continue // pull only FROM selected seeds
		}
		if _, isSeed := seedSet[from]; isSeed {
			continue // already in the output
		}
		if _, isNew := added[from]; isNew {
			continue // one hop: newly added are never seeds
		}
		if _, st := stale[from]; st {
			continue // stale predecessors excluded (StaleSet consumed)
		}
		if profiles[from].TokenCount() == 0 {
			continue // nothing to revive (empty profile)
		}
		cost := blockTokenEstimate[from]
		if float64(used)+float64(cost) > limit+selectionEpsilon {
			continue // cumulative (1+delta) budget: skip, keep scanning
		}
		used += cost
		added[from] = struct{}{}
	}

	if len(added) == 0 {
		return nil
	}
	out := make([]int, 0, len(added))
	for i := range added {
		out = append(out, i)
	}
	sortIntsSelection(out)
	return out
}

// sortIntsSelection sorts ascending (insertion sort; the added set is
// bounded by the degree cap in practice).
func sortIntsSelection(v []int) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
