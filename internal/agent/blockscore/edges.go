package blockscore

import "sort"

// Dependency edges (plan 20261202-context-engineering, contract C8
// consumer leaf 05-selection/03-dependency-edges.md).
//
// ReCAP attention edges are not observable in this harness; the pinned
// proxy: block b substantively built on block a when b's identifiers hit
// a's FIRST-APPEARANCE set (the identifier was seen first in a) — the
// "file handoffs" / "verify what I grepped" shapes. Edges point
// chronologically backward (a earlier, b later) and are pure data: the
// degree cap lives HERE (not in selection), the consumer applies the
// one-hop budget.
//
// Pure, stdlib-only, deterministic: blocks are processed in index order,
// tokens in sorted order (pitfall 26 — never iterate a token map
// directly), and the returned slice is sorted by (FromIdx, ToIdx).

// MaxOutDegree caps a block's outgoing edges (ReCAP observed ~6.5 avg;
// the cap prevents explosion on hub blocks that cite many earlier
// identifiers). Pinned constant — selection never re-caps.
const MaxOutDegree = 8

// Edge is one derived dependency edge: FromIdx (chronologically earlier)
// built on by ToIdx. Indices are positions in the caller's block slice.
type Edge struct {
	FromIdx int
	ToIdx   int
}

// DeriveEdges derives the dependency-edge table for a block sequence:
// for each block b, each identifier in b that ALSO appears in exactly one
// earlier block a's first-appearance set contributes the edge a->b (one
// edge per (a, b) pair regardless of how many shared identifiers). A
// block's outgoing degree is capped at maxOutDegree (<= 0 resolves to
// MaxOutDegree): candidates are considered in sorted (FromIdx, ToIdx)
// order and the cap truncates deterministically. Returns edges sorted by
// (FromIdx, ToIdx); nil when no dependencies exist.
func DeriveEdges(blocks []IdentifierInfo, maxOutDegree int) []Edge {
	if maxOutDegree <= 0 {
		maxOutDegree = MaxOutDegree
	}
	if len(blocks) == 0 {
		return nil
	}

	// firstAppearance maps an identifier to the FIRST block index that
	// carries it. Registration for block i happens AFTER block i's own
	// candidate scan, so a token inside block i maps to an earlier block
	// (never to i itself).
	firstAppearance := make(map[string]int)
	outDegree := make(map[int]int)
	var edges []Edge

	for i, info := range blocks {
		if len(info.Tokens) == 0 {
			continue
		}
		tokens := SortTokens(info.Tokens)

		// Candidate sources for this block: dedupe (a, i) pairs — two
		// identifiers first seen in the same earlier block a yield ONE
		// edge a->i, and the dedupe happens BEFORE the cap so a pair is
		// never double-charged against a's degree.
		candSet := make(map[[2]int]struct{}, len(tokens))
		for _, t := range tokens {
			a, ok := firstAppearance[t]
			if !ok || a == i {
				continue
			}
			candSet[[2]int{a, i}] = struct{}{}
		}
		if len(candSet) > 0 {
			cands := make([][2]int, 0, len(candSet))
			for k := range candSet {
				cands = append(cands, k)
			}
			sort.Slice(cands, func(x, y int) bool {
				if cands[x][0] != cands[y][0] {
					return cands[x][0] < cands[y][0]
				}
				return cands[x][1] < cands[y][1]
			})
			for _, k := range cands {
				if outDegree[k[0]] >= maxOutDegree {
					continue // cap: deterministic truncation, sorted order
				}
				edges = append(edges, Edge{FromIdx: k[0], ToIdx: k[1]})
				outDegree[k[0]]++
			}
		}

		// Register first appearances for this block after its own scan.
		for _, t := range tokens {
			if _, seen := firstAppearance[t]; !seen {
				firstAppearance[t] = i
			}
		}
	}

	if len(edges) == 0 {
		return nil
	}
	sort.Slice(edges, func(x, y int) bool {
		if edges[x].FromIdx != edges[y].FromIdx {
			return edges[x].FromIdx < edges[y].FromIdx
		}
		return edges[x].ToIdx < edges[y].ToIdx
	})
	return edges
}
