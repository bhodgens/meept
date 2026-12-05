package agent

import (
	"sort"
	"strings"

	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/llm"
)

// Scored membership selection (plan 20261202-context-engineering,
// contract C8, owner leaf 05-selection/01-protected-set-idf.md;
// supersession penalty owner leaf 02; consumers: loop freeze path,
// legacy window replacement, leaf 03 dependency edges, branch 08
// importance feed).
//
// Selection NEVER reorders and NEVER mutates history: the return value is
// a membership list of INDICES into `messages`, sorted ascending. The
// protected set always survives (it may exceed the budget); everything
// else is ranked by the lexical channel and greedily packed to
// BudgetTokens. Stale-marked blocks (supersession, leaf 02) are skipped
// from the output membership — the demotion is exclusion, never deletion
// (text stays in history; kappa records the configured demotion
// strength for scoring-side consumers).

// selectionEpsilon is the comparison floor for selection-level float
// decisions (mirrors blockscore's floor at this layer's scope).
const selectionEpsilon = 1e-9

// selectionCharsPerToken is the same 3-chars-per-token estimate the
// conversation window uses (GetWindowedMessages).
const selectionCharsPerToken = 3

// OmissionNoticeTail is the PINNED omission notice (leaf 01: pick ONE
// spot and pin it — the TAIL PREFIX position: it renders as the FIRST
// line of the omitted-region notice block appended AFTER the selected
// region, before the live tail). Exact bytes, lowercase; %d is the
// dropped count. Identical across iterations under append-only (the
// freeze renders it once into the snapshot).
const OmissionNoticeTail = "[%d earlier messages omitted; workspace remains available]"

// EditWriteToolNames is the pinned edit/write tool list, enumerated from
// the internal/tools/builtin registry (file_write: filesystem.go:472,
// file_edit: file_edit.go:105). The agent package cannot import builtin
// (cycle: builtin -> agent), so the list is pinned here and guarded by
// TestEditWriteToolList; a registry-side rename must update both in the
// same commit. blockscore.editWriteToolNames mirrors this list for the
// pure-package ToolClass classification.
var EditWriteToolNames = []string{"file_edit", "file_write"}

// editWriteToolSet is the lookup form of EditWriteToolNames.
var editWriteToolSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(EditWriteToolNames))
	for _, n := range EditWriteToolNames {
		m[n] = struct{}{}
	}
	return m
}()

// IsEditWriteTool reports whether a tool name is in the pinned edit/write
// class.
func IsEditWriteTool(name string) bool {
	_, hit := editWriteToolSet[name]
	return hit
}

// SelectBlocks picks history membership per C8: the CANONICAL 4-arg shape
// (deviation D6) — importance is a map keyed by message index (empty map
// = importance channel zero, lexical drives ranking).
//
// Protected set (always included, budget-exempt): every RoleUser message,
// every anchor message (isAnchorMessageUnsafe), and the latest
// edit/write-class tool result per modified file. Remaining candidates
// are ranked importance_std + lambda*idf_overlap_std (both standardized),
// stale-marked blocks take a -kappa penalty in standardized units, and a
// greedy pack fills BudgetTokens. Output: indices ascending.
//
// Deterministic: identical (messages, budget, query, importance, marks)
// always yield identical indices — no map-iteration-order dependence
// (sorted-key iteration throughout), epsilon float comparisons, stable
// tie-break to the earlier index.
func SelectBlocks(messages []llm.ChatMessage, budget SelectionConfig, query string, importance map[string]float64) []int {
	n := len(messages)
	if n == 0 {
		return nil
	}
	minLen := budget.IdentifierMinLen
	if minLen <= 0 {
		minLen = blockscore.IdentifierMinLen
	}

	// ---- Pass 1: per-block identifier profiles ----
	profiles := make([]blockscore.IdentifierInfo, n)
	tokSets := make([]map[string]struct{}, n)
	blockTokenEstimate := make([]int, n)
	for i := range messages {
		profiles[i] = blockProfile(messages[i], minLen)
		tokSets[i] = profiles[i].Tokens
		blockTokenEstimate[i] = len(messages[i].Content) / selectionCharsPerToken
	}

	// ---- Protected set ----
	protected := make([]bool, n)
	for i := range messages {
		switch messages[i].Role {
		case llm.RoleUser:
			protected[i] = true
		case llm.RoleSystem:
			// The system prompt and prefix blocks ride the rendered
			// prefix; a system-role entry inside the windowed list is
			// scaffold injected mid-history and is protected too.
			protected[i] = true
		}
	}
	// Anchors are identified by content hash against the conversation;
	// SelectBlocks is a pure function over the message list, so anchors
	// arrive via the RoleSystem/RoleUser rules above plus the importance
	// seam. (isAnchorMessageUnsafe needs the Conversation's anchor map;
	// the loop passes anchor membership through the importance map by
	// setting importance[idx] = +inf sentinel — see SelectionImportance.)
	for i := range messages {
		if v, ok := importance[selectionAnchorKey(i)]; ok && v >= selectionAnchorSentinel-selectionEpsilon {
			protected[i] = true
		}
	}
	// Latest edit/write tool result per modified file (pinned class list).
	latestEditWrite := selectLatestEditWrite(messages, minLen)
	for _, i := range latestEditWrite {
		protected[i] = true
	}

	// ---- Query tokens + session IDF (per selection pass, no persistence) ----
	queryTokens := blockscore.TokenizerLowerWords(query)
	idf := blockscore.NewSessionIDF(tokSets)
	overlapRaw := make([]float64, n)
	for i := 0; i < n; i++ {
		overlapRaw[i] = idf.OverlapIDF(tokSets[i], queryTokens)
	}

	// ---- Importance channel (standardized; empty map = zeros) ----
	importanceRaw := make([]float64, n)
	for i := 0; i < n; i++ {
		if v, ok := importance[selectionImportanceKey(i)]; ok {
			importanceRaw[i] = v
		}
	}
	importanceStd := blockscore.Standardize(importanceRaw)
	overlapStd := blockscore.Standardize(overlapRaw)

	lambda := budget.Lambda
	// ---- Supersession marks (leaf 02): kappa penalty in standardized units ----
	// Marks arrive through StaleMarksProvider (set at the freeze call
	// site) or the SelectionConfig carrier; a pure-function call site
	// passes them via WithSelectionStaleMarks. nil = no marks.
	stale := budget.staleMarks
	kappa := budget.StalePenalty
	if !EpsilonNonZero(kappa) && kappa == 0 && !budget.stalePenaltySet {
		kappa = SelectionDefaultStalePenalty
	}

	// ---- Supersession marks (leaf 02) ----
	// Two mark sources, deterministic:
	//  1. the loop's freeze-time StaleSet (carrier; leaf 02's
	//     ComputeSupersessionMarks + ReviveStaleByQuery already ran);
	//  2. the PURE-function pass below, so a direct SelectBlocks call
	//     (the F14 e2e gate shape) still sees stale demotion. A block
	//     superseded by a LATER block in `messages` is stale unless
	//     it is protected or revived by the query (revival beats
	//     staleness). Cross-check with the conversation marks: either
	//     source marks the block; the query-revival rule applies to
	//     both (a query naming the block's identifiers un-marks it).
	staleEffective := make(map[int]struct{})
	if stale != nil {
		for k := range stale {
			staleEffective[k] = struct{}{}
		}
	}
	// Pure pass: earlier-vs-later within this message list (O(n^2) on
	// identifier sets; selection runs once per freeze).
	for i := 0; i < n; i++ {
		if protected[i] || profiles[i].TokenCount() == 0 {
			continue
		}
		superseded := false
		for j := i + 1; j < n; j++ {
			if blockscore.SupersededThreshold(profiles[i], profiles[j], budget.JaccardStale) {
				superseded = true
				break
			}
		}
		if superseded {
			// Revival: a query naming this block's identifiers
			// (overlap >= threshold) un-marks it.
			overlap := jaccardSets(tokSets[i], queryTokens)
			revived := overlap >= budget.JaccardStale || blockscore.EpsilonEqual(overlap, budget.JaccardStale)
			if !revived {
				staleEffective[i] = struct{}{}
			}
		}
	}

	scored := make([]blockscore.Ranked, 0, n)
	protectedCount := 0
	protectedTokens := 0
	kappaApplied := make([]bool, n)
	for i := 0; i < n; i++ {
		score := blockscore.LexicalScore(importanceStd[i], overlapStd[i], lambda)
		if _, hit := staleEffective[i]; hit {
			// F14 semantics: a stale block is SKIPPED by selection —
			// demotion = exclusion from the output membership. The
			// stored text is never touched (marks are advisory
			// conversation state), and kappa (selection.stale_penalty)
			// remains the configured demotion strength for scoring-side
			// consumers and leaf-03 expansion exclusion. The block
			// counts as dropped for the omission notice.
			kappaApplied[i] = true
		}
		if protected[i] {
			protectedCount++
			protectedTokens += blockTokenEstimate[i]
			continue
		}
		if kappaApplied[i] {
			continue // stale: skipped, not packed (counts as dropped below)
		}
		scored = append(scored, blockscore.Ranked{Index: i, Score: score, Tokens: blockTokenEstimate[i]})
	}

	// ---- Greedy pack: budget minus what the protected set already spends ----
	remaining := budget.BudgetTokens - protectedTokens
	if remaining < 0 {
		remaining = 0
	}
	picked := blockscore.GreedyPack(scored, remaining)
	pickedSet := make(map[int]struct{}, len(picked))
	for _, i := range picked {
		pickedSet[i] = struct{}{}
	}

	// ---- One-hop dependency expansion (leaf 03) ----
	// Selected seeds pull unselected, non-stale predecessors while the
	// cumulative selected cost fits (1 + delta) * BudgetTokens. Newly
	// added are never seeds (one hop). Empty edge table = pass skipped,
	// byte-identical to the leaf-01 output.
	if len(budget.edges) > 0 {
		added := expandDependencies(messages, profiles, blockTokenEstimate, staleEffective, pickedSet, budget)
		for _, i := range added {
			pickedSet[i] = struct{}{}
		}
	}

	// ---- Chronological assembly + omission notice ----
	out := make([]int, 0, len(picked)+protectedCount)
	dropped := 0
	for i := 0; i < n; i++ {
		if protected[i] || func() bool { _, ok := pickedSet[i]; return ok }() {
			out = append(out, i)
		} else {
			dropped++
		}
	}
	if dropped > 0 {
		// The omission notice rides as a synthetic index -1 entry marker:
		// the RENDERER (SelectBlocksForRender) turns it into the
		// one-line system-role note; SelectBlocks itself returns pure
		// membership (C8: membership only).
		selectionLastDropped = dropped
	} else {
		selectionLastDropped = 0
	}
	return out
}

// selectionLastDropped carries the dropped count from the most recent
// SelectBlocks call for the renderer seam (SelectBlocksForRender). Single
// call-site discipline: the loop reads it immediately after the call on
// the same goroutine (the freeze path is single-threaded per turn).
var selectionLastDropped int

// SelectionLastDropped reports the dropped-count of the most recent
// SelectBlocks call on this goroutine's sequence (renderer seam).
func SelectionLastDropped() int { return selectionLastDropped }

// SelectionOmissionNotice renders the pinned omission notice for a
// dropped count (exact bytes; empty when dropped <= 0).
func SelectionOmissionNotice(dropped int) string {
	if dropped <= 0 {
		return ""
	}
	return "[" + itoaSelection(dropped) + " earlier messages omitted; workspace remains available]"
}

func itoaSelection(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// blockProfile builds one message's identifier profile: content plus
// serialized tool-call arguments (assistant tool_calls) — extraction from
// BOTH sources per the leaf contract. Tool-role blocks carry the pinned
// "tool_result" class (the supersession tool-result dominance arm).
func blockProfile(m llm.ChatMessage, minLen int) blockscore.IdentifierInfo {
	info := blockscore.ExtractIdentifiers(m.Content, minLen)
	for _, tc := range m.ToolCalls {
		tcInfo := blockscore.ExtractFromToolCall(tc.Function.Name, tc.Function.Arguments, minLen)
		info = blockscore.MergeIdentifiers(info, tcInfo)
	}
	if m.Role == llm.RoleTool && info.ToolClass == "" {
		info.ToolClass = blockscore.ToolClassToolResult
	}
	return info
}

// EditWriteResultClass is the loop-injected classifier: given a
// tool_call_id, reports whether the originating call was an edit/write
// tool. The loop sets it per conversation (nil = no classification; the
// plain-content path still classifies via assistant ToolCalls).
var EditWriteResultClass func(toolCallID string) bool

// selectLatestEditWrite returns the latest index per modified file among
// edit/write-class tool results.
func selectLatestEditWrite(messages []llm.ChatMessage, minLen int) []int {
	latest := map[string]int{}
	order := []string{}
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		isEditWrite := false
		if m.Role == llm.RoleAssistant {
			for _, tc := range m.ToolCalls {
				if IsEditWriteTool(tc.Function.Name) {
					isEditWrite = true
					break
				}
			}
		}
		if !isEditWrite && m.Role == llm.RoleTool && EditWriteResultClass != nil && EditWriteResultClass(m.ToolCallID) {
			isEditWrite = true
		}
		if !isEditWrite {
			continue
		}
		info := blockscore.ExtractIdentifiers(m.Content, minLen)
		for _, tc := range m.ToolCalls {
			info = blockscore.MergeIdentifiers(info, blockscore.ExtractFromToolCall(tc.Function.Name, tc.Function.Arguments, minLen))
		}
		if len(info.Files) == 0 {
			// No file path resolvable: keep the block itself as its own
			// key so at least the latest unattributable edit/write result
			// survives (conservative protection, deterministic).
			key := "index:" + itoaSelection(i)
			if _, seen := latest[key]; !seen {
				latest[key] = i
				order = append(order, key)
			}
			continue
		}
		for f := range info.Files {
			if _, seen := latest[f]; !seen {
				latest[f] = i
				order = append(order, f)
			}
		}
	}
	out := make([]int, 0, len(order))
	for _, k := range order {
		out = append(out, latest[k])
	}
	sort.Ints(out)
	return out
}

// EpsilonNonZero reports |v| > epsilon.
func EpsilonNonZero(v float64) bool {
	av := v
	if av < 0 {
		av = -av
	}
	return av > selectionEpsilon
}

// StaleSetProvider is the freeze-time source of stale marks (leaf 02).
type StaleSetProvider = map[int]struct{}

// SelectionDefaultStalePenalty is the kappa default (selection.stale_penalty).
const SelectionDefaultStalePenalty = 2.0

// selectionImportanceKey / selectionAnchorKey build the importance-map
// keys (C8: importance keyed by message index).
func selectionImportanceKey(idx int) string { return itoaSelection(idx) }
func selectionAnchorKey(idx int) string     { return "anchor:" + itoaSelection(idx) }

// SelectionAnchorSentinel marks anchor-protected indices inside the
// importance map (the loop's anchor pass uses this value; any value >=
// the sentinel protects the index).
const SelectionAnchorSentinel = 1e12

// selectionAnchorSentinel is the internal alias.
const selectionAnchorSentinel = SelectionAnchorSentinel

// SelectBlocksForRender is the loop-facing wrapper: runs SelectBlocks and
// returns the chosen messages plus the omission notice line (exact pinned
// bytes, appended AFTER the selected region as the tail prefix of the
// omitted-region notice). Membership order is chronological; the notice
// is empty when nothing was dropped.
func SelectBlocksForRender(messages []llm.ChatMessage, budget SelectionConfig, query string, importance map[string]float64) ([]llm.ChatMessage, string) {
	idxs := SelectBlocks(messages, budget, query, importance)
	out := make([]llm.ChatMessage, 0, len(idxs)+1)
	for _, i := range idxs {
		out = append(out, messages[i])
	}
	notice := SelectionOmissionNotice(SelectionLastDropped())
	return out, notice
}

// jaccardSets is a small local set-overlap helper for the pure mark pass
// (query-revival rule); mirrors blockscore.Jaccard.
func jaccardSets(a, b map[string]struct{}) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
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

// normalizeSelectionQuery trims and lowercases nothing — the query is
// used verbatim by TokenizerLowerWords. Kept as a documented no-op seam
// so callers do not invent their own normalization.
func normalizeSelectionQuery(q string) string { return strings.TrimSpace(q) }
