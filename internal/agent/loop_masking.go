package agent

import (
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

// Loop masking pass (plan 20261202-context-engineering, contract C4, leaf
// 03-02). At steps where the turn-scoped step counter t satisfies
// t mod K' == 0 with K' = CadenceMultiplier*KeepRecent, the older-than-K
// tool observations are evaluated against the break-even policy
// (llm.MaskingPolicyConfig.Decide) and, when Decide says mask, their
// fence-INNER content is rewritten to the one-line placeholder
// `<<<masked: N tokens>>>` in the RESEND VIEW only:
//
//   - under the append-only frozen lane, the rewrite lands in the turn
//     snapshot (appendTurnMessages-era messages) and the snapshot hash is
//     recomputed through the existing append path;
//   - under the legacy path, the same helper post-processes the
//     GetWindowedMessages output (the "messages" list this iteration).
//
// Masked spans STAY masked on every subsequent iteration (the rewrite is
// idempotent: an already-masked fence is not a candidate again), so the
// one deliberate prefix break is followed by stable bytes.
//
// Never masked: system/user messages, assistant reasoning, assistant
// tool_calls entries — only Role==RoleTool messages whose content carries
// the tool-output fence (the paper's "observation").
//
// The fence literals <<<TOOL_OUTPUT:id>>> / <<<END_TOOL_OUTPUT>>> are
// preserved byte-identically (identity rule); R is a CALL count (never a
// token count — AvailableBudgetForTurn returns tokens and is only ever
// converted via an estimated per-call prompt size, falling back to
// StaticRemainingCalls when the tracker is absent).

// maskedPlaceholder renders the FROZEN placeholder shape (C4): one line,
// lowercase, token count interpolated as N: `<<<masked: N tokens>>>`.
func maskedPlaceholder(tokens int) string {
	return fmt.Sprintf("<<<masked: %d tokens>>>", tokens)
}

// maskedFencePrefix / maskedFenceSuffix are the fence literals the rewrite
// preserves byte-identically. They are read from the llm package's marker
// constants — the single source of truth (tool_output_markers.go) — so the
// rewrite can never drift from AddToolResult's wrapping.
var (
	maskedFencePrefix = "<<<TOOL_OUTPUT:"
	maskedFenceSuffix = llm.ToolOutputMarkerEnd
)

// splitToolOutputFence splits a fenced tool-output content into
// (start fence line, inner content, end fence line, ok). ok is false when
// the content is not a well-formed fence. The fence lines are returned
// verbatim so a rewrite can reassemble them byte-identically.
func splitToolOutputFence(content string) (start, inner, end string, ok bool) {
	if !strings.HasPrefix(content, maskedFencePrefix) {
		return "", "", "", false
	}
	if !strings.HasSuffix(content, maskedFenceSuffix) {
		return "", "", "", false
	}
	// The start line ends at the first ">>>" after the id anchor.
	head := content[:len(content)-len(maskedFenceSuffix)]
	idx := strings.Index(head, ">>>")
	if idx < 0 {
		return "", "", "", false
	}
	startLine := head[:idx+3]
	inner = head[idx+3:]
	// The inner content starts after the newline that followed the start
	// line (WrapToolOutputMarkers renders "start\ninner\nend").
	inner = strings.TrimPrefix(inner, "\n")
	end = maskedFenceSuffix
	return startLine, inner, end, true
}

// joinToolOutputFence reassembles a fence from verbatim start/end lines and
// replacement inner content — the byte-identity guarantee for the literals.
func joinToolOutputFence(startLine, inner, end string) string {
	if inner == "" {
		return startLine + "\n" + end
	}
	return startLine + "\n" + inner + "\n" + end
}

// estimateTokens applies the repo-standard 3 chars/token heuristic
// (consistent with conversation.go's token estimation and the digest
// threshold math).
func estimateTokens(s string) int {
	return len(s) / 3
}

// maskCandidate is one older-than-K tool observation eligible for masking.
type maskCandidate struct {
	index  int // position in the message list under rewrite
	tokens int
}

// collectMaskCandidates returns the candidates for a masking pass over msgs:
// Role==RoleTool messages with a well-formed fence, EXCLUDING the newest K
// (KeepRecent) such observations and excluding anything already masked
// (masked spans stay masked — the rewrite is one-way and idempotent).
// Candidates are returned oldest-first.
func collectMaskCandidates(msgs []llm.ChatMessage, keepRecent int) []maskCandidate {
	// Observation positions oldest-first.
	var obs []int
	for i, m := range msgs {
		if m.Role != llm.RoleTool {
			continue
		}
		_, _, _, fenceOK := splitToolOutputFence(m.Content)
		if !fenceOK {
			continue
		}
		// Already-masked spans are not candidates again (stability, and
		// issue #236 defense in depth: an already-masked observation is
		// never a candidate, whether it arrived masked via the carry or
		// was masked earlier in THIS view).
		if isMaskedFence(m.Content) {
			continue
		}
		obs = append(obs, i)
	}
	if len(obs) <= keepRecent {
		return nil
	}
	cutoff := len(obs) - keepRecent // candidates are obs[0:cutoff]
	cands := make([]maskCandidate, 0, cutoff)
	for _, i := range obs[:cutoff] {
		_, innerContent, _, _ := splitToolOutputFence(msgs[i].Content)
		cands = append(cands, maskCandidate{index: i, tokens: estimateTokens(innerContent)})
	}
	return cands
}

// rewriteMaskedFence replaces ONLY the inner content of a fenced tool
// output with the placeholder, preserving both fence lines byte-identically.
// Non-fenced content is returned unchanged. IDEMPOTENT (issue #236 defense
// in depth): content whose inner is already exactly one placeholder is
// returned byte-identical — re-masking never nests placeholders.
func rewriteMaskedFence(content string, tokens int) string {
	startLine, inner, endLine, ok := splitToolOutputFence(content)
	if !ok {
		return content
	}
	if inner == maskedPlaceholder(tokens) {
		return content
	}
	return joinToolOutputFence(startLine, maskedPlaceholder(tokens), endLine)
}

// isMaskedFence reports whether content is a well-formed fence whose inner
// content is EXACTLY one frozen placeholder (the post-rewrite shape).
func isMaskedFence(content string) bool {
	_, inner, _, ok := splitToolOutputFence(content)
	if !ok {
		return false
	}
	ph := strings.Trim(inner, "\n")
	if !strings.HasPrefix(ph, "<<<masked: ") || !strings.HasSuffix(ph, ">>>") {
		return false
	}
	n := strings.TrimSuffix(strings.TrimPrefix(ph, "<<<masked: "), " tokens>>>")
	return isAllDigits(n)
}

// isAllDigits reports whether s is a non-empty ASCII digit string.
func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// runPromptMaskingPass evaluates the break-even policy over the
// older-than-K candidates in msgs and rewrites the masked ones IN PLACE
// (msgs is the caller's working copy of the resend view — under the frozen
// lane the caller re-syncs the snapshot from it). It returns (masked count,
// tokens removed). policy must be the loop-built llm.MaskingPolicyConfig
// with Enabled already resolved; the cadence gate (t mod K' == 0) is the
// CALLER's job (loop.go) — this helper is the economics + rewrite half.
//
// B (tokensRemoved) is the sum of the candidate block's token estimate;
// S (suffixTokens) is the token estimate of everything AFTER the FIRST
// (oldest) candidate message. R is a CALL count from the tracker-derived
// remainingCalls parameter (static fallback computed by the caller).
func (l *AgentLoop) runPromptMaskingPass(msgs []llm.ChatMessage, policy llm.MaskingPolicyConfig, remainingCalls int) (int, int) {
	if !policy.Enabled || len(msgs) == 0 {
		return 0, 0
	}
	// NOTE: runs with l.mu already held when called from
	// maskSnapshotInPlace (the only snapshot entry) and lock-free on the
	// legacy lane's windowed view; it reads l.logger only — no locking
	// of its own.
	cands := collectMaskCandidates(msgs, policy.KeepRecent)
	if len(cands) == 0 {
		return 0, 0
	}
	// B: tokens the rewrite removes (the whole candidate block).
	b := 0
	for _, c := range cands {
		b += c.tokens
	}
	// S: tokens after the FIRST (oldest) candidate message.
	first := cands[0].index
	s := 0
	for _, m := range msgs[first+1:] {
		s += estimateTokens(m.Content)
	}
	decision := policy.Decide(b, s, remainingCalls)
	// Log EVERY decision with its frozen Reason string (ops visibility).
	l.logger.Info("prompt masking decision",
		"should_mask", decision.ShouldMask,
		"reason", decision.Reason,
		"tokens_removed_b", b,
		"suffix_tokens_s", s,
		"remaining_calls_r", remainingCalls,
		"candidates", len(cands),
		"cache_price_ratio", policy.CachePriceRatio,
	)
	if !decision.ShouldMask {
		return 0, 0
	}
	masked := 0
	for _, c := range cands {
		msgs[c.index].Content = rewriteMaskedFence(msgs[c.index].Content, c.tokens)
		masked++
	}
	return masked, b
}

// maybeMaskObservations is the loop-side entry for the masking pass:
// cadence gate + policy assembly + view rewrite. Called from reasoningCycle
// after message assembly, before dispatch. No-op (byte-identical) when
// [agent.prompt_masking] is disabled or the cadence does not fire.
//
// Frozen lane: the rewrite lands in the SNAPSHOT (appendTurnMessages-era
// messages) via maskSnapshotInPlace — hash recomputed through the same
// sha256 path appendTurnMessages uses — and the dispatch copy is refreshed
// from it, so iteration N+1 sees the masked bytes and NO later iteration
// re-breaks the prefix (masked spans stay masked: one deliberate break,
// then stable bytes). Legacy lane: the rewrite applies to this iteration's
// GetWindowedMessages view in place (same helper, both paths).
func (l *AgentLoop) maybeMaskObservations(messages *[]llm.ChatMessage, frozenMode bool) {
	l.mu.RLock()
	cfg := l.config.PromptMasking.Normalized()
	step := l.turnStepCount
	l.mu.RUnlock()
	if !cfg.Enabled {
		return
	}
	// Cadence: K' = CadenceMultiplier*K; fire at t mod K' == 0 with t > 0
	// (step 0 is turn start — nothing older than K exists yet anyway).
	kPrime := cfg.CadenceMultiplier * cfg.KeepRecent
	if kPrime <= 0 || step <= 0 || step%kPrime != 0 {
		return
	}
	// R: REMAINING CALLS, never tokens. The budget tracker (if wired)
	// reports a TOKEN budget (AvailableBudgetForTurn) — convert with an
	// estimated per-call prompt size, else fall back to the static
	// call estimate (default 4). Never feed a token number straight in:
	// at token scale the rule would mask on every cadence step.
	remainingCalls := cfg.StaticRemainingCalls
	if l.budgetTracker != nil {
		const estimatedCallTokens = 20000
		if budget := l.budgetTracker.AvailableBudgetForTurn(); budget > 0 {
			if converted := budget / estimatedCallTokens; converted > 0 {
				remainingCalls = converted
			}
		}
	}
	// Per-model cache price override wins over the global config (T2
	// resolution order: model override > 0, else global).
	policy := llm.MaskingPolicyConfig{
		Enabled:               true,
		KeepRecent:            cfg.KeepRecent,
		CadenceMultiplier:     cfg.CadenceMultiplier,
		CachePriceRatio:       cfg.CachePriceRatio,
		BreakEven:             cfg.BreakEven,
		MinSavingsFloorTokens: cfg.MinSavingsFloorTokens,
	}
	if client := l.chatterConfig(); client != nil && client.CachePriceRatio > 0 {
		policy.CachePriceRatio = client.CachePriceRatio
	}
	if frozenMode {
		masked, _ := l.maskSnapshotInPlace(policy, remainingCalls)
		if masked > 0 {
			// Refresh the dispatch copy: it was taken from the
			// snapshot before the rewrite.
			if snap, _ := l.turnSnapshot(); snap != nil {
				*messages = snap
			}
		}
		return
	}
	// Legacy lane (issue #236): conversation history keeps ORIGINAL
	// bytes, so this iteration's windowed view is re-sourced fresh each
	// time and an earlier iteration's rewrite would be lost — the
	// turn-scoped masked-fence cache re-applies the masked bytes BEFORE
	// the candidate pass, so the rewrite fires ONCE per fence (already-
	// masked content then skips the pass: masked spans stay masked).
	l.reapplyMaskedFences(*messages, policy.KeepRecent)
	// A-MED-2: snapshot the PRE-mask bytes (history non-mutation keeps
	// every fence byte-original here) so recordMaskedFences can pin the
	// carry's byte-consistency restore to the recorded original.
	originals := fenceOriginals(*messages)
	rewrote, _ := l.runPromptMaskingPass(*messages, policy, remainingCalls)
	if rewrote > 0 {
		// Persist the masked bytes for the NEXT iteration's freshly-
		// sourced view (the cache is the persistence; history stays
		// byte-original per HISTORY NON-MUTATION).
		l.recordMaskedFences(*messages, policy.KeepRecent, originals)
	}
}

// maskedFenceRecord is one turn-scoped cached masked fence (issue #236
// carry, amended by A-MED-2, 2026-12-06 regression review MED-2): the exact
// post-rewrite bytes, the fence observation's ORIGINAL pre-mask bytes (the
// byte-consistency restore only fires onto an observation still carrying
// them), and the observation's recorded AGE — its distance beyond the
// keepRecent boundary at record time (newer-observation count minus
// keepRecent, clamped at 0). The age is what lets reapplyMaskedFences
// refuse to apply the carry when the fence has fallen back into the
// CURRENT (possibly shrunk) keepRecent window's ownership.
type maskedFenceRecord struct {
	content  string
	original string
	age      int
}

// reapplyMaskedFences restores masked bytes into a freshly-sourced windowed
// view: any tool message whose fence START line matches a cached masked
// fence gets the cached masked content back. Byte-identical restore — the
// cache stores the exact post-rewrite content. Observations within the
// newest keepRecent are NOT restored (the candidate pass deliberately
// keeps the newest K unmasked; a same-call-id re-execution must not have
// its fresh observation masked early by the carry).
//
// A-MED-2: the restore is further gated so a carried fence can never land
// on an observation the current window owns:
//
//   - AGE GATE — the fence's CURRENT distance beyond the keepRecent
//     boundary must be at least its recorded age. A smaller current
//     distance means the fence's recorded age is now within the current
//     (possibly shrunk) window's span: the presented instance is fresher
//     than the one the cached bytes were recorded from (a same-call-id
//     re-execution, or the windowed view shrank under the fence). The
//     restore is skipped and the observation re-enters the normal
//     candidate path, which re-masks it through the idempotent rewrite —
//     exactly once, byte-equal to a never-carried run.
//   - BYTE CONSISTENCY — the restore fires only onto an observation still
//     carrying the recorded ORIGINAL pre-mask bytes. Fresh bytes under a
//     colliding start line are never clobbered by stale masked bytes.
func (l *AgentLoop) reapplyMaskedFences(msgs []llm.ChatMessage, keepRecent int) {
	l.mu.RLock()
	cache := l.turnMaskedFences
	l.mu.RUnlock()
	if len(cache) == 0 {
		return
	}
	// Observation positions oldest-first; the newest keepRecent are
	// exempt from restoration.
	var obs []int
	for i, m := range msgs {
		if m.Role != llm.RoleTool {
			continue
		}
		if _, _, _, ok := splitToolOutputFence(m.Content); ok {
			obs = append(obs, i)
		}
	}
	restoreLimit := len(obs) - keepRecent
	if restoreLimit <= 0 {
		return
	}
	// The newest keepRecent observations are exempt from restoration by
	// construction: the loop below bounds iteration at restoreLimit.
	for obsPos := 0; obsPos < restoreLimit; obsPos++ {
		i := obs[obsPos]
		m := msgs[i]
		start, _, _, ok := splitToolOutputFence(m.Content)
		if !ok {
			continue
		}
		rec, hit := cache[start]
		if !hit {
			continue
		}
		// A-MED-2 age gate: current beyond-boundary distance must be at
		// least the recorded age (see the function contract above).
		currentDepth := (len(obs) - 1 - obsPos) - keepRecent
		if currentDepth < rec.age {
			continue
		}
		// A-MED-2 byte consistency: never clobber bytes that differ from
		// the recorded pre-mask content (an empty recorded original —
		// impossible on the wired path — degrades to no restore, which is
		// the safe direction: the candidate pass owns the fence).
		if m.Content != rec.original {
			continue
		}
		msgs[i].Content = rec.content
	}
}

// fenceOriginals snapshots the PRE-mask content of every fenced tool
// observation in msgs, keyed by fence START line. Called immediately before
// the masking pass, so history non-mutation guarantees every fence still
// carries its original bytes (later same-start instances overwrite earlier
// ones, latest-wins — matching the cache's own overwrite order).
func fenceOriginals(msgs []llm.ChatMessage) map[string]string {
	originals := make(map[string]string)
	for _, m := range msgs {
		if m.Role != llm.RoleTool {
			continue
		}
		start, _, _, ok := splitToolOutputFence(m.Content)
		if !ok {
			continue
		}
		originals[start] = m.Content
	}
	return originals
}

// recordMaskedFences snapshots the masked fences of a just-rewritten view
// into the turn-scoped cache: for every tool message already carrying a
// placeholder, the fence START line maps to the exact masked content, the
// pre-mask original bytes, and the fence observation's recorded age (its
// distance beyond the keepRecent boundary at record time — A-MED-2).
func (l *AgentLoop) recordMaskedFences(msgs []llm.ChatMessage, keepRecent int, originals map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Observation positions oldest-first, for the age computation.
	var obs []int
	for i, m := range msgs {
		if m.Role != llm.RoleTool {
			continue
		}
		if _, _, _, ok := splitToolOutputFence(m.Content); ok {
			obs = append(obs, i)
		}
	}
	obsPosOf := make(map[int]int, len(obs))
	for pos, i := range obs {
		obsPosOf[i] = pos
	}
	for i, m := range msgs {
		if m.Role != llm.RoleTool || !isMaskedFence(m.Content) {
			continue
		}
		start, _, _, ok := splitToolOutputFence(m.Content)
		if !ok {
			continue
		}
		age := (len(obs) - 1 - obsPosOf[i]) - keepRecent
		if age < 0 {
			age = 0
		}
		if l.turnMaskedFences == nil {
			l.turnMaskedFences = make(map[string]maskedFenceRecord)
		}
		// Same-start re-presentations overwrite latest-wins: the newest
		// masked instance's bytes and age are the carry state. The
		// ORIGINAL bytes must stay the TRUE pre-mask content: a fence
		// restored by the carry in this view was already masked BEFORE
		// the pass, so originals[start] holds masked bytes for it —
		// carry the previous record's original forward (byte-consistency
		// would otherwise block every future restore of this fence).
		rec := maskedFenceRecord{
			content:  m.Content,
			original: originals[start],
			age:      age,
		}
		if isMaskedFence(rec.original) || rec.original == "" {
			if prev, ok := l.turnMaskedFences[start]; ok && !isMaskedFence(prev.original) && prev.original != "" {
				rec.original = prev.original
			}
		}
		l.turnMaskedFences[start] = rec
	}
}

// maskSnapshotInPlace runs the masking pass over the FROZEN snapshot under
// the loop lock and recomputes turnPromptHash when anything was rewritten
// (the same hashRenderedMessages path appendTurnMessages uses).
func (l *AgentLoop) maskSnapshotInPlace(policy llm.MaskingPolicyConfig, remainingCalls int) (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turnPromptSnapshot == nil {
		return 0, 0
	}
	masked, removed := l.runPromptMaskingPass(l.turnPromptSnapshot, policy, remainingCalls)
	if masked > 0 {
		l.turnPromptHash = hashRenderedMessages(l.turnPromptSnapshot)
	}
	return masked, removed
}

// bumpTurnStepCount advances the turn-scoped masking step counter. Called
// at each tool-result append (the loop's per-result recording site).
func (l *AgentLoop) bumpTurnStepCount() {
	l.mu.Lock()
	l.turnStepCount++
	l.mu.Unlock()
}

// chatterConfig returns the ModelConfig of the wired chatter when it
// exposes one directly (Client-shaped); ProviderManager chatters return nil
// (the per-model override then rides the resolved model per request — the
// global ratio applies at this seam).
func (l *AgentLoop) chatterConfig() *llm.ModelConfig {
	if l.llm == nil {
		return nil
	}
	type configer interface{ Config() *llm.ModelConfig }
	if c, ok := l.llm.(configer); ok {
		return c.Config()
	}
	return nil
}
