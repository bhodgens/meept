package agent

import (
	"context"

	"github.com/bhodgens/meept/internal/llm"
)

// Progressive trigger/apply/epoch lane (plan 20261202-context-engineering,
// branch 04-progressive leaf 03; contracts C5/C6; APEC Algorithm 3).
//
// Per reasoningCycle iteration, BEFORE the LLM dispatch, the loop runs
// progressiveTick in the APEC order:
//
//  1. APPLY-FIRST: TryCollect() (non-blocking, never inside an LLM call)
//     delivers the background segment summary; it is appended as an
//     immutable C5 prefix block and the consumed high-water mark
//     advances to the block's ToMsgID so repeated segments never overlap
//     the same range.
//  2. TAU_HARD SYNC FALLBACK: at utilization >= tau_hard with no READY
//     block and a full prefix (prefix >= PrefixSoftCapTokens), ONE
//     synchronous full compaction runs through the EXISTING compactor
//     (llm.Compact — findCutPoint's result shape gives summary + kept
//     tail); the compaction block becomes the new epoch's ONLY block
//     (epoch rollover: prefix = exactly one new block, epoch++ for
//     logs/metrics).
//  3. TAU_SOFT START: at utilization >= tau_soft, with the prefix under
//     PrefixSoftCapTokens and no job in flight, StartSegment snapshots
//     the not-yet-summarized store range [consumedTo+1, leaf] for the
//     background lane.
//
// Utilization is (prefix tokens + snapshot + tail tokens) / trigger
// budget, where the trigger budget = context_limit minus the compaction
// output reserve — resolved via the same model config the firewall
// wiring uses. Prefix tokens use the conversation.go chars/3 heuristic
// convention.
//
// Flag-off ([compaction.progressive].enabled=false or a nil compactor):
// progressiveTick returns immediately — byte-identical legacy.
//
// Apply is deliberately allowed to break the turn's prefix ONCE at the
// next iteration (blocks append after existing blocks; the windowed
// tail shrinks from the front): that is the design's expected cost, and
// the F10 gate proves the SUMMARIZE cost never lands on the hot path.

// progressiveTriggerState is the loop-side lane state (guarded by
// AgentLoop.progMu). ConsumedToMsgID is the high-water mark of store
// message ids already covered by an applied block — the apply side's
// dedup cursor (leaf 02's snapshot starts from the session's FIRST
// message id, so without this cursor repeated segments would re-read
// the same range).
type progressiveTriggerState struct {
	// epoch counts rollovers (tau_hard sync fallback resets); logs and
	// diagnostics only.
	epoch int
	// consumedToMsgID is the highest store message id covered by an
	// applied (or epoch-reset) block; 0 = nothing applied yet.
	consumedToMsgID int64
}

// progressiveSummaryBlock wraps bare summary text in the CANONICAL C5
// block shape (trust markers via PrefixBlockContent — never re-typed
// literals) and returns the ChatMessage to append as a prefix block.
func progressiveSummaryBlock(summary string) llm.ChatMessage {
	return llm.ChatMessage{
		Role:    llm.RoleSystem,
		Content: PrefixBlockContent(summary),
	}
}

// SetProgressiveCompactor attaches the C6 background summarizer lane
// (post-construction daemon wiring). Mirrors the Set* family: nil-guarded,
// safe any time; nil compactor = lane off. When the lane arms and a
// context firewall is present, the firewall's utilization-driven inline
// Compact trigger is DEMOTED (04-03 T4): the progressive lane owns the
// compaction decision and the firewall keeps Compact reachable only via
// the overflow strategies and the explicit API.
func (l *AgentLoop) SetProgressiveCompactor(pc *llm.ProgressiveCompactor) {
	if pc == nil {
		return
	}
	l.mu.Lock()
	l.progressiveCompactor = pc
	enabled := l.config.Compaction.Progressive.Enabled
	l.mu.Unlock()
	if enabled && l.contextFirewall != nil {
		l.contextFirewall.SetProgressiveActive(true)
	}
}

// prefixBlocksTokenEstimate returns the approximate token cost of the
// conversation's prefix blocks (the chars/3 heuristic per the
// conversation.go convention). Lock-free read over the defensive
// PrefixBlocks copy — called between iterations, never under c.mu.
func prefixBlocksTokenEstimate(conv *Conversation) int {
	const charsPerToken = 3
	total := 0
	for _, block := range conv.PrefixBlocks() {
		total += len(block.Content) / charsPerToken
	}
	return total
}

// progressiveTick runs the APEC Algorithm-3 check for one iteration.
// conv is the turn's conversation; sessionID keys the store range
// (accounting session id — the same id the progressive wiring resolves).
// Non-blocking except the tau_hard fallback's ONE synchronous compaction.
// Called from reasoningCycle before the render/dispatch; panics are
// recovered by the caller.
func (l *AgentLoop) progressiveTick(ctx context.Context, conv *Conversation, sessionID string) {
	l.mu.RLock()
	cfg := l.config.Compaction.Progressive
	pc := l.progressiveCompactor
	firewall := l.contextFirewall
	compactionEnabled := l.config.Compaction.Enabled
	reserveTokens := l.config.Compaction.ReserveTokens
	l.mu.RUnlock()
	if !cfg.Enabled || pc == nil || conv == nil {
		return
	}

	// Apply-first (APEC order): collect any READY block off the hot path.
	l.progressiveApply(pc, conv)

	// Trigger budget: context_limit minus the compaction output reserve
	// — the same model accessor the firewall wiring uses (the firewall's
	// model config; falls back to the loop's llmClient config).
	budget := l.progressiveTriggerBudget(reserveTokens)
	if budget <= 0 {
		return
	}

	// Utilization = (prefix + snapshot + tail) / budget over the rendered
	// window shape (same chars/3 convention the budget math uses).
	rendered := conv.GetWindowedMessages(budget)
	windowTokens := 0
	for _, msg := range rendered {
		windowTokens += len(msg.Content) / 3
	}
	prefixTokens := prefixBlocksTokenEstimate(conv)
	utilization := float64(windowTokens) / float64(budget)

	// Tau-hard sync fallback: at tau_hard with a FULL prefix (the
	// background lane cannot help anymore) run ONE synchronous full
	// compaction through the EXISTING compactor, then roll the epoch.
	if utilization >= cfg.TauHard && prefixTokens >= cfg.PrefixSoftCapTokens {
		if l.progressiveEpochRollover(ctx, pc, conv, sessionID, firewall, compactionEnabled, prefixTokens, utilization) {
			return
		}
	}

	// Tau-soft start: launch a background segment when under the prefix
	// cap and nothing is in flight (guarded start; replace-discard
	// upstream keeps MaxInflight effectively 1).
	if utilization >= cfg.TauSoft && prefixTokens < cfg.PrefixSoftCapTokens && !pc.Inflight() {
		l.progressiveStartSegment(pc, conv, sessionID, utilization)
	}
}

// progressiveTriggerBudget resolves the trigger budget: context_limit
// minus the compaction output reserve. The model config comes from the
// same accessor the firewall wiring uses (firewall model, else the
// client config). 0 = unknown limit — the lane stays inert rather than
// inventing a bound.
func (l *AgentLoop) progressiveTriggerBudget(reserveTokens int) int {
	var model *llm.ModelConfig
	if l.contextFirewall != nil {
		model = l.contextFirewall.Config()
	}
	if model == nil && l.llmClient != nil {
		model = l.llmClient.Config()
	}
	limit := 0
	if model != nil {
		limit = model.ContextLimit
	}
	// AgentConfig.ModelContextLimit is the existing explicit override
	// (the compressor consumes the same value); it outranks the resolved
	// model config when set.
	l.mu.RLock()
	cfgLimit := l.config.ModelContextLimit
	l.mu.RUnlock()
	if cfgLimit > 0 {
		limit = cfgLimit
	}
	if limit <= 0 {
		return 0
	}
	reserve := reserveTokens
	if reserve <= 0 {
		reserve = 16384 // DefaultCompactorConfig.ReserveTokens
	}
	budget := limit - reserve
	if budget <= 0 {
		return 0
	}
	return budget
}

// progressiveApply collects a READY block (exactly-once, non-blocking)
// and appends it as a C5 prefix block, advancing the consumed high-water
// mark to the block's ToMsgID so later segments never overlap the range.
// Never called inside an LLM call (F10).
func (l *AgentLoop) progressiveApply(pc *llm.ProgressiveCompactor, conv *Conversation) {
	ready := pc.TryCollect()
	if ready == nil {
		return
	}
	conv.AppendPrefixBlock(progressiveSummaryBlock(ready.Summary))
	l.progMu.Lock()
	if ready.Snapshot.ToMsgID > l.progState.consumedToMsgID {
		l.progState.consumedToMsgID = ready.Snapshot.ToMsgID
	}
	epoch := l.progState.epoch
	l.progMu.Unlock()
	l.logger.Info("progressive: applied background block",
		"tokens_before_block", prefixBlocksTokenEstimate(conv),
		"segment_from", ready.Snapshot.FromMsgID,
		"segment_to", ready.Snapshot.ToMsgID,
		"epoch", epoch,
	)
}

// progressiveStartSegment snapshots the not-yet-summarized store range
// for the background lane: [consumedTo+1, leaf]. The consumed high-water
// mark (not store offsets) is the lower bound, so repeated segments
// never overlap an already-applied range.
func (l *AgentLoop) progressiveStartSegment(pc *llm.ProgressiveCompactor, conv *Conversation, sessionID string, utilization float64) {
	l.progMu.Lock()
	consumed := l.progState.consumedToMsgID
	l.progMu.Unlock()

	to := l.progressiveLeafMsgID(sessionID)
	if to <= 0 || to <= consumed {
		return // nothing new since the last applied block
	}
	from := consumed + 1
	pc.StartSegment(llm.SegmentSnapshot{
		SessionID: sessionID,
		FromMsgID: from,
		ToMsgID:   to,
	})
	l.logger.Info("progressive: segment started",
		"from", from,
		"to", to,
		"utilization", utilization,
	)
}

// progressiveLeafMsgID resolves the session's latest persisted message id
// (the segment's upper bound) through the loop's session store. 0 when no
// store is wired or the read fails — the lane simply skips this tick.
func (l *AgentLoop) progressiveLeafMsgID(sessionID string) int64 {
	l.mu.RLock()
	testLeaf := l.epochTestLeaf
	l.mu.RUnlock()
	if testLeaf != nil {
		return testLeaf(sessionID)
	}
	if l.sessionStore == nil {
		return 0
	}
	// sessionStore (SessionStoreReader + save surface) does not carry the
	// ID-range reads; the leaf read rides the same store through the
	// narrow capability asserted at SetSessionStore time.
	type leafReader interface {
		GetLeafMessageID(sessionID string) (int64, error)
	}
	lr, ok := l.sessionStore.(leafReader)
	if !ok {
		return 0
	}
	leaf, err := lr.GetLeafMessageID(sessionID)
	if err != nil || leaf <= 0 {
		return 0
	}
	return leaf
}

// progressiveEpochRollover runs the tau_hard fallback: ONE synchronous
// full compaction via the EXISTING compactor (llm.Compact — the firewall
// holds it), then the epoch reset: the compaction block becomes the new
// epoch's single prefix block and the consumed mark jumps to the leaf.
// Returns true when the rollover ran (caller skips the soft-start).
func (l *AgentLoop) progressiveEpochRollover(
	ctx context.Context,
	pc *llm.ProgressiveCompactor,
	conv *Conversation,
	sessionID string,
	firewall *llm.ContextFirewall,
	compactionEnabled bool,
	prefixTokens int,
	utilization float64,
) bool {
	// Reach the compactor: the test seam (unit pins) outranks the
	// production path — the firewall's EXISTING compactor, the same
	// Compact the overflow strategies call.
	var compactor progressiveCompactorI
	if l.epochTestCompactor != nil {
		compactor = l.epochTestCompactor
	} else if firewall != nil {
		compactor = firewall.CompactorForProgressive()
	}
	if compactor == nil {
		l.logger.Warn("progressive: tau_hard breach but no compactor reachable; skipping epoch rollover",
			"utilization", utilization,
			"prefix_tokens", prefixTokens,
		)
		return false
	}

	// ONE synchronous full compaction over the whole active window
	// (rendered shape: system + current blocks + tail). Compact returns
	// the findCutPoint-shaped result: [system, summary block, ToKeep...].
	rendered := conv.GetWindowedMessages(l.progressiveTriggerBudget(0))
	cr := compactor.Compact(ctx, rendered)
	if !cr.Compacted || len(cr.Messages) == 0 {
		l.logger.Warn("progressive: epoch rollover compaction returned without compacting",
			"utilization", utilization,
			"prefix_tokens", prefixTokens,
		)
		return false
	}

	// Epoch reset: prefix = EXACTLY ONE new block (the compaction
	// summary). The compaction message is already in the canonical
	// wrapper shape; normalize through PrefixBlockContent so the block
	// bytes match the C5 shape exactly.
	summary := cr.SummaryContent
	if summary == "" {
		summary = compactedContextText(cr.Messages)
	}
	conv.ReplacePrefixBlocks([]llm.ChatMessage{progressiveSummaryBlock(summary)})

	l.progMu.Lock()
	l.progState.epoch++
	// Epoch rollover consumes the WHOLE range through the leaf: the
	// compaction block now summarizes everything up to this point, so
	// the consumed high-water mark jumps to the store leaf (later
	// segments never re-summarize compacted history).
	l.progState.consumedToMsgID = l.progressiveLeafMsgID(sessionID)
	l.progMu.Unlock()

	l.logger.Info("progressive: epoch rollover applied",
		"epoch", l.progState.epoch,
		"tokens_before", cr.TokensBefore,
		"tokens_after", cr.TokensAfter,
		"prefix_tokens_before", prefixTokens,
		"utilization", utilization,
	)
	return true
}

// compactedContextText extracts a summary text from a CompactResult
// message list when SummaryContent is empty: the compaction block is the
// first system-role message after any system prompts.
func compactedContextText(messages []llm.ChatMessage) string {
	for _, m := range messages {
		if m.Role == llm.RoleSystem && len(m.Content) > 0 {
			return m.Content
		}
	}
	return ""
}

// progressiveStoreAdapter adapts the loop's session-store capability (the
// GetMessageIDRange read asserted structurally at construction) to the
// llm.SegmentStore surface the background summarizer needs. Pure reads.
// The session store keys by PRIMARY session id; the segment ids are the
// same store ids the wiring's subscriber snapshots.
type progressiveStoreAdapter struct {
	store interface {
		GetMessageIDRange(sessionID string, fromID, toID int64) ([]llm.SegmentMessage, error)
	}
}

// GetMessageIDRange implements llm.SegmentStore.
func (a progressiveStoreAdapter) GetMessageIDRange(sessionID string, fromID, toID int64) ([]llm.SegmentMessage, error) {
	return a.store.GetMessageIDRange(sessionID, fromID, toID)
}

// progressiveCompactorI is the Compact surface the tau_hard fallback
// consumes: satisfied by *llm.ContextCompactor (production — the
// firewall's existing compactor, its findCutPoint result shape) and by
// the unit-pin fakes.
type progressiveCompactorI interface {
	Compact(ctx context.Context, messages []llm.ChatMessage) llm.CompactResult
}

// epochCompactor is the test-injection alias of the same surface (unit
// pins; production leaves the field nil).
type epochCompactor = progressiveCompactorI

// epochLeafMsgID is the test-injection seam for the segment upper bound
// (unit-level pins): nil in production — progressiveLeafMsgID reads the
// wired session store.
