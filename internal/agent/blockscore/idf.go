package blockscore

import (
	"math"
)

// SessionIDF computes document frequencies per identifier across the
// session's blocks. It is rebuilt per selection pass (tier-1: no
// persistence) and stays deterministic: identical block inputs always
// yield identical scores.
type SessionIDF struct {
	df map[string]int
	n  int
}

// NewSessionIDF builds the document-frequency table from one pass over
// the session's block identifier sets. Blocks with empty sets still count
// toward N (a missing identifier's idf then reflects the full document
// count, not an artificially small denominator).
func NewSessionIDF(blockTokens []map[string]struct{}) *SessionIDF {
	s := &SessionIDF{df: make(map[string]int)}
	s.n = len(blockTokens)
	for _, toks := range blockTokens {
		for t := range toks {
			s.df[t]++
		}
	}
	return s
}

// IDF returns the inverse document frequency of one identifier:
// ln((N+1)/(df+1)) + 1 (smoothed so unseen identifiers get the max
// weight instead of a division-by-zero). Deterministic pure math.
func (s *SessionIDF) IDF(token string) float64 {
	if s == nil {
		return 1
	}
	df := 0
	if s.n > 0 {
		if d, ok := s.df[token]; ok {
			df = d
		}
	}
	return lnFloat(float64(s.n+1)/float64(df+1)) + 1
}

// OverlapIDF scores the weighted overlap between a block's identifiers
// and the query token set: sum(idf(t) for t in block∩query), normalized
// by sum(idf(t) for t in query) so queries with many tokens do not
// inflate the channel. Empty query -> 0 (lexical channel zero per C8).
func (s *SessionIDF) OverlapIDF(blockTokens map[string]struct{}, queryTokens map[string]struct{}) float64 {
	if len(queryTokens) == 0 || len(blockTokens) == 0 {
		return 0
	}
	num := 0.0
	den := 0.0
	// Sort keys before iteration (pitfall 26): summation order is part
	// of the deterministic contract even though addition is commutative
	// in exact math — float rounding must not drift.
	qt := SortTokens(queryTokens)
	for _, t := range qt {
		w := s.IDF(t)
		den += w
		if _, hit := blockTokens[t]; hit {
			num += w
		}
	}
	if den <= 0 {
		return 0
	}
	return num / den
}

func lnFloat(x float64) float64 {
	return math.Log(x)
}
