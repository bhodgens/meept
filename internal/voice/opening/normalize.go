package opening

import "strings"

// NormalizeLine is the ONE text-normalization site for opening lines. It
// trims outer whitespace, collapses internal whitespace runs to a single
// space and strips a trailing newline; it does nothing else.
//
// It is applied exactly once, inside Compose, before the text reaches the
// render path AND the say path: clipstore.ClipKey hashes the text verbatim,
// so normalizing in one place and not the other is a permanent cache miss.
//
// Idempotence is required (gate-tested): NormalizeLine(NormalizeLine(s)) ==
// NormalizeLine(s) for every input, so a later defensive call cannot change
// the bytes ClipKey sees.
func NormalizeLine(s string) string {
	// strings.Fields splits on any whitespace run and drops leading/trailing
	// whitespace, including a trailing newline; joining with one space
	// collapses internal runs. Idempotent by construction.
	return strings.Join(strings.Fields(s), " ")
}

// truncateLine cuts s to at most maxChars runes at the last word boundary at
// or before the cap. A cut never splits a word, never adds characters (no
// ellipsis) and never leaves a trailing space. A single word longer than the
// cap is cut hard, since no word boundary exists.
func truncateLine(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	cut := -1
	for i := maxChars; i > 0; i-- {
		if r[i] == ' ' {
			cut = i
			break
		}
	}
	if cut <= 0 {
		// No boundary at or before the cap: the line is one long token.
		return strings.TrimRight(string(r[:maxChars]), " ")
	}
	return strings.TrimRight(string(r[:cut]), " ")
}
