package agent

import (
	"log/slog"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

// Prefix blocks (context-engineering branch 04, contract C5): an ordered,
// append-only list of immutable summary blocks on the Conversation, rendered
// between the system prompt and the windowed tail in EVERY message-list
// producer (buildMessageList and GetWindowedMessages).
//
// Blocks are never truncated, scored, masked, or dropped by any existing
// mechanism: they live OUTSIDE c.messages, so the truncation/truncation-by-
// tokens/anchor-scoring paths — which all operate on c.messages — can never
// reach them structurally. The token budget in GetWindowedMessages treats
// them as RESERVED: blocks are subtracted from the available budget before
// tail selection, so the windowed tail shrinks instead; a block is never
// dropped by budget pressure.
//
// Block content uses the CANONICAL trust-marker constants from
// internal/llm/context_firewall.go (ContextSummaryStart /
// ContextSummaryEnd, PLAIN variant per amended master C5) — the literals
// are never re-typed here.

// PrefixBlockContent builds the C5 content shape for a prefix block from
// summary text: ContextSummaryStart + "\n" + text + "\n" + ContextSummaryEnd,
// using the canonical constants (never re-typed literals).
func PrefixBlockContent(summary string) string {
	return llm.ContextSummaryStart + "\n" + summary + "\n" + llm.ContextSummaryEnd
}

// AppendPrefixBlock appends a copy of block to the prefix-block list.
// Nil/empty blocks (nil pointer through the interface, or empty content) are
// logged and ignored (nil-guard rule, never a panic). Blocks are immutable
// after append: the stored list holds a defensive copy of the caller's
// message, so later mutation of the caller's copy cannot change stored state.
func (c *Conversation) AppendPrefixBlock(block llm.ChatMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if block.Content == "" {
		// Nil-guard rule: a zero-value ChatMessage (or one with no content)
		// is logged and ignored, never a panic. Content is the only field a
		// prefix block carries meaning in.
		slog.Warn("ignoring empty prefix block", "component", "prefix_blocks")
		return
	}

	stored := block // llm.ChatMessage carries slices (Parts, ToolCalls); a
	// prefix block never carries them, but copy defensively anyway.
	storedCopy := llm.ChatMessage{
		Role:       stored.Role,
		Content:    stored.Content,
		Parts:      append([]llm.ContentPart(nil), stored.Parts...),
		Name:       stored.Name,
		ToolCalls:  append([]llm.ToolCall(nil), stored.ToolCalls...),
		ToolCallID: stored.ToolCallID,
	}
	c.prefixBlocks = append(c.prefixBlocks, storedCopy)
}

// PrefixBlocks returns a copy of the prefix-block list. Mutating the
// returned slice or its elements does not affect stored state (defensive
// copy out).
func (c *Conversation) PrefixBlocks() []llm.ChatMessage {
	c.mu.RLock()
	defer c.mu.RUnlock()

	out := make([]llm.ChatMessage, len(c.prefixBlocks))
	for i, block := range c.prefixBlocks {
		out[i] = llm.ChatMessage{
			Role:       block.Role,
			Content:    block.Content,
			Parts:      append([]llm.ContentPart(nil), block.Parts...),
			Name:       block.Name,
			ToolCalls:  append([]llm.ToolCall(nil), block.ToolCalls...),
			ToolCallID: block.ToolCallID,
		}
	}
	return out
}

// ReplacePrefixBlocks swaps the whole prefix-block list (progressive
// epoch rollover, context-engineering 04-03 T3: after a tau_hard sync
// compaction the new epoch's prefix is EXACTLY ONE block). Nil/empty
// lists are logged and ignored — an epoch reset never leaves zero blocks.
// Defensive-copy semantics match AppendPrefixBlock; readers (the render
// sites) stay under the same lock family.
func (c *Conversation) ReplacePrefixBlocks(blocks []llm.ChatMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(blocks) == 0 {
		slog.Warn("ignoring empty prefix-block replacement", "component", "prefix_blocks")
		return
	}
	stored := make([]llm.ChatMessage, 0, len(blocks))
	for _, block := range blocks {
		if block.Content == "" {
			slog.Warn("ignoring empty prefix block", "component", "prefix_blocks")
			continue
		}
		storedCopy := llm.ChatMessage{
			Role:       block.Role,
			Content:    block.Content,
			Parts:      append([]llm.ContentPart(nil), block.Parts...),
			Name:       block.Name,
			ToolCalls:  append([]llm.ToolCall(nil), block.ToolCalls...),
			ToolCallID: block.ToolCallID,
		}
		stored = append(stored, storedCopy)
	}
	if len(stored) == 0 {
		return
	}
	c.prefixBlocks = stored
}

// prefixBlocksTokens returns the total approximate token cost of the prefix
// blocks (the same chars/3 estimate the windowing math uses). Must be called
// with at least a read lock held.
func (c *Conversation) prefixBlocksTokens(charsPerToken int) int {
	total := 0
	for _, block := range c.prefixBlocks {
		total += len(block.Content) / charsPerToken
	}
	return total
}

// renderPrefixBlocks appends the prefix blocks to result (after the system
// prompt, before the tail). Must be called with at least a read lock held.
func (c *Conversation) renderPrefixBlocks(result []llm.ChatMessage) []llm.ChatMessage {
	if len(c.prefixBlocks) == 0 {
		return result
	}
	result = append(result, c.prefixBlocks...)
	return result
}

// rehydratePrefixBlocks appends one prefix block per persisted summary text
// (context-engineering 04-04 restore rehydration), wrapping each in the C5
// marker shape IDEMPOTENTLY: content that already carries a complete
// ContextSummaryStart...ContextSummaryEnd wrapper is appended byte-identical
// (never double-wrapped); bare summary text is wrapped with the canonical
// constants via PrefixBlockContent. Blocks render RoleSystem. Nil/empty
// input appends nothing. Order is the caller's chronological order — the
// blocks are append-only, exactly as they were produced.
func (c *Conversation) rehydratePrefixBlocks(summaries []string) {
	for _, summary := range summaries {
		if strings.TrimSpace(summary) == "" {
			continue
		}
		c.AppendPrefixBlock(llm.ChatMessage{
			Role:    llm.RoleSystem,
			Content: PrefixBlockContentIdempotent(summary),
		})
	}
}

// stripPrefixBlockMarkers is intentionally absent: the rehydration rule is
// PASS-THROUGH, not strip-then-rewrap. Content already carrying both
// canonical markers is appended byte-identical (F12 pins the same block
// bytes pre/post restart), so stripping would only risk mangling content
// that legitimately contains marker-shaped text.

// PrefixBlockContentIdempotent builds the C5 block content for summary text
// without double-wrapping: text already carrying the canonical marker pair
// is returned unchanged; bare text is wrapped via PrefixBlockContent
// (canonical constants, never re-typed literals).
func PrefixBlockContentIdempotent(summary string) string {
	if strings.Contains(summary, llm.ContextSummaryStart) &&
		strings.Contains(summary, llm.ContextSummaryEnd) {
		return summary
	}
	return PrefixBlockContent(summary)
}
