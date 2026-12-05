package blockscore

import "sort"

// scoreEpsilon is the comparison floor for every float comparison in the
// scoring path (leaf rule: float epsilon everywhere in scores).
const scoreEpsilon = 1e-9

// EpsilonEqual reports |a-b| <= epsilon.
func EpsilonEqual(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= scoreEpsilon
}

// Standardize mean-center + spread-normalize a score slice (importance
// or any channel). Zero/near-zero spread (|std| <= epsilon) returns all
// zeros — a constant channel contributes nothing. Deterministic: input
// order is the output order.
func Standardize(values []float64) []float64 {
	n := len(values)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(n)
	variance := 0.0
	for _, v := range values {
		d := v - mean
		variance += d * d
	}
	std := sqrtFloat(variance / float64(n))
	if std <= scoreEpsilon {
		return out // constant channel -> zeros
	}
	for i, v := range values {
		out[i] = (v - mean) / std
	}
	return out
}

// LexicalScore computes the C8 lexical channel for one block:
// importance_std + lambda * idf_overlap_std. All float comparisons
// downstream go through EpsilonEqual.
func LexicalScore(importanceStd, idfOverlapStd, lambda float64) float64 {
	return importanceStd + lambda*idfOverlapStd
}

// Ranked is one scored candidate block.
type Ranked struct {
	Index  int
	Score  float64
	Tokens int // token estimate (chars/3), used by the greedy pack
}

// GreedyPack packs candidates into the token budget by descending score;
// ties break to the EARLIER index (pitfall: sort.Slice is not stable by
// itself — the explicit index comparison makes it deterministic).
// Returns the picked indices in pack order; the caller re-sorts
// chronologically before returning to the model.
func GreedyPack(candidates []Ranked, budgetTokens int) []int {
	picked := make([]Ranked, len(candidates))
	copy(picked, candidates)
	sort.SliceStable(picked, func(i, j int) bool {
		a, b := picked[i], picked[j]
		if !EpsilonEqual(a.Score, b.Score) {
			return a.Score > b.Score
		}
		return a.Index < b.Index // tie -> earlier index wins
	})
	used := 0
	out := make([]int, 0, len(picked))
	for _, c := range picked {
		if c.Tokens > budgetTokens-used {
			continue // skip and try the next (smaller) candidate
		}
		used += c.Tokens
		out = append(out, c.Index)
	}
	return out
}

func sqrtFloat(x float64) float64 {
	// Newton iteration keeps the package free of a math import here;
	// deterministic to epsilon.
	if x <= scoreEpsilon {
		return 0
	}
	z := x
	for i := 0; i < 40; i++ {
		nz := 0.5 * (z + x/z)
		d := nz - z
		if d < 0 {
			d = -d
		}
		if d <= scoreEpsilon*4 {
			return nz
		}
		z = nz
	}
	return z
}
