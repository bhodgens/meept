package blockscore

// Supersession detection (plan 20261202-context-engineering, contract C8
// consumer leaf 05-selection/02-supersession.md).
//
// ReCAP rule: a later block supersedes an earlier block when their
// identifier sets overlap at Jaccard >= JaccardStale (default 0.5) AND
// the later block DOMINATES. Attention dominance is not observable in
// this harness; the pinned proxy (documented divergence, leaf-02 T5):
//   later.RawTokens > earlier.RawTokens * 1.5  (lexical volume), OR
//   later.ToolClass == "edit_write" AND later/earlier share a file path.
// Identical blocks (same token sets) are NOT superseded: Jaccard is 1.0
// but the dominance proxy fails both arms (equal volume, and an
// edit/write rewrite shares the file while a same-size copy does not
// dominate).

// JaccardStaleDefault is the inclusive overlap threshold: exactly 0.5
// counts (boundary pinned in TestSuperseded).
const JaccardStaleDefault = 0.5

// DominanceVolumeFactor is the lexical-volume dominance multiplier
// (later.RawTokens > earlier.RawTokens * 1.5).
const DominanceVolumeFactor = 1.5

// Jaccard returns |A∩B| / |A∪B| (0 when both sets are empty). Pure.
func Jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	// Iterate the smaller set for the intersection count.
	small, large := a, b
	if len(b) < len(a) {
		small, large = b, a
	}
	inter := 0
	for t := range small {
		if _, hit := large[t]; hit {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// Superseded reports whether the later block supersedes the earlier one:
// Jaccard >= threshold (inclusive; EpsilonEqual-aware so exactly 0.5
// counts) AND the dominance proxy fires. Dominance arms (pinned; the
// class set is the leaf goal's "edit/write/tool-result"):
//
//  1. lexical volume: later.RawTokens > earlier.RawTokens * 1.5;
//  2. edit/write class referencing the same file;
//  3. tool-result class with STRICT volume growth (later.RawTokens >
//     earlier.RawTokens): a re-run that produced more output on the
//     same subject supersedes the earlier observation (the F14 harness
//     rewrite scenario). Equal volume = no dominance — identical blocks
//     are never superseded.
func Superseded(earlier, later IdentifierInfo) bool {
	return SupersededThreshold(earlier, later, SupersededThresholdDefault)
}

// ToolClass values (IdentifierInfo.ToolClass). "edit_write" is set by
// ExtractFromToolCall for the pinned tool list; "tool_result" is set by
// the agent layer for tool-role result blocks.
const (
	ToolClassEditWrite  = "edit_write"
	ToolClassToolResult = "tool_result"
)

// SupersededThresholdDefault is the C8 Jaccard stale threshold (0.5,
// inclusive boundary); Superseded uses it so callers without a config
// knob get the contract default.
const SupersededThresholdDefault = 0.5

// SupersededThreshold is Superseded with an explicit threshold (the
// caller passes selection.JaccardStale so config stays the single knob).
func SupersededThreshold(earlier, later IdentifierInfo, threshold float64) bool {
	j := Jaccard(earlier.Tokens, later.Tokens)
	if !(j >= threshold || EpsilonEqual(j, threshold)) {
		return false
	}
	// Dominance proxy arm 1: lexical volume.
	if float64(later.RawTokens) > float64(earlier.RawTokens)*DominanceVolumeFactor {
		return true
	}
	// Dominance proxy arm 2: edit/write class referencing the same file.
	if later.ToolClass == ToolClassEditWrite && sharesFile(earlier, later) {
		return true
	}
	// Dominance proxy arm 3: tool-result class with strict volume
	// growth (equal volume — identical blocks — never dominates).
	if later.ToolClass == ToolClassToolResult && later.RawTokens > earlier.RawTokens {
		return true
	}
	return false
}

func sharesFile(a, b IdentifierInfo) bool {
	for f := range a.Files {
		if _, hit := b.Files[f]; hit {
			return true
		}
	}
	return false
}
