package agent

import (
	"sort"

	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/llm"
)

// Supersession stale marks (plan 20261202-context-engineering, leaf
// 05-selection/02-supersession.md; consumers: SelectBlocks kappa penalty,
// leaf 03 dependency-expansion exclusion via StaleSet).
//
// Marks are advisory, IN-MEMORY ONLY, keyed by conversation message index
// (the index space of c.messages, NOT the rendered buildMessageList
// which prepends system+prefix blocks). They never delete or alter
// stored text — selection only demotes. Not persisted: session lifetime
// only; a restored conversation starts clean (acceptable: marks are
// advisory and are recomputed at every freeze).

// staleMarks is the per-conversation mark set. Fields live ON
// Conversation (see the staleMu/staleSet additions there); this comment
// documents the design: marks are advisory, in-memory, guarded by their
// own mutex so mark reads from the selection path never contend with
// conversation history writes (no I/O under mutex per root AGENTS.md —
// this is pure memory).

// MarkStale marks the message at conversation index idx stale (idempotent).
func (c *Conversation) MarkStale(idx int) {
	c.staleMu.Lock()
	defer c.staleMu.Unlock()
	if c.staleSet == nil {
		c.staleSet = map[int]struct{}{}
	}
	c.staleSet[idx] = struct{}{}
}

// ClearStale removes the mark on idx (no-op when unmarked).
func (c *Conversation) ClearStale(idx int) {
	c.staleMu.Lock()
	defer c.staleMu.Unlock()
	delete(c.staleSet, idx)
}

// StaleSet returns a COPY of the current stale index set (callers must
// not mutate conversation state through the return value).
func (c *Conversation) StaleSet() map[int]struct{} {
	c.staleMu.RLock()
	defer c.staleMu.RUnlock()
	out := make(map[int]struct{}, len(c.staleSet))
	for k := range c.staleSet {
		out[k] = struct{}{}
	}
	return out
}

// IsStale reports whether idx is currently marked stale.
func (c *Conversation) IsStale(idx int) bool {
	c.staleMu.RLock()
	defer c.staleMu.RUnlock()
	_, hit := c.staleSet[idx]
	return hit
}

// ComputeSupersessionMarks runs the leaf-02 mark pass over the current
// message list: for every pair (earlier i, later j>i) where
// blockscore.SupersededThreshold fires (Jaccard >= threshold AND the
// dominance proxy), MarkStale(i). The pass is recomputed fresh at each
// freeze (clear-then-mark), so marks never outlive their evidence and
// revivals survive the recompute. Never deletes or alters text.
func (c *Conversation) ComputeSupersessionMarks(minLen int, threshold float64) {
	msgs := c.messageSliceUnsafe()
	c.staleMu.Lock()
	c.staleSet = map[int]struct{}{} // fresh pass; revival happens after
	c.staleMu.Unlock()
	for i := 0; i < len(msgs); i++ {
		earlier := blockscore.ExtractIdentifiers(msgs[i].Content, minLen)
		if earlier.TokenCount() == 0 {
			continue
		}
		if msgs[i].Role == llm.RoleTool && earlier.ToolClass == "" {
			earlier.ToolClass = blockscore.ToolClassToolResult
		}
		for j := i + 1; j < len(msgs); j++ {
			later := blockscore.ExtractIdentifiers(msgs[j].Content, minLen)
			if msgs[j].Role == llm.RoleTool && later.ToolClass == "" {
				later.ToolClass = blockscore.ToolClassToolResult
			}
			superseded := false
			if threshold == blockscore.SupersededThresholdDefault {
				// Default threshold: the contract entry point.
				superseded = blockscore.Superseded(earlier, later)
			} else {
				superseded = blockscore.SupersededThreshold(earlier, later, threshold)
			}
			if superseded {
				c.MarkStale(i)
				break // i is already stale; one witness suffices
			}
		}
	}
}

// messageSliceUnsafe returns the raw message slice WITHOUT the history
// lock. Callers must only read Content of indices they already captured
// (the freeze-time mark pass runs on an immutable-by-convention tail;
// conversation marks never write history). Documented seam, kept
// unexported: GetMessages prepends system+prefix blocks, which would
// shift every stale index.
func (c *Conversation) messageSliceUnsafe() []llm.ChatMessage {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]llm.ChatMessage, len(c.messages))
	copy(out, c.messages)
	return out
}

// ReviveStaleByQuery clears the mark on every stale block whose
// identifier set overlaps the query token set at >= threshold (inclusive,
// epsilon-safe): a newer query naming a stale block's identifiers is
// REVIVAL — it beats staleness. Returns the cleared indices (sorted
// ascending) for logging/tests.
func (c *Conversation) ReviveStaleByQuery(queryTokens map[string]struct{}, threshold float64, minLen int) []int {
	c.staleMu.RLock()
	hasMarks := len(c.staleSet) > 0
	c.staleMu.RUnlock()
	if !hasMarks || len(queryTokens) == 0 {
		return nil
	}
	marks := c.StaleSet()
	if len(marks) == 0 {
		return nil
	}
	msgs := c.messageSliceUnsafe()
	cleared := make([]int, 0, len(marks))
	// Sorted index iteration (pitfall 26) for deterministic output order.
	idxs := make([]int, 0, len(marks))
	for i := range marks {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for _, i := range idxs {
		if i < 0 || i >= len(msgs) {
			continue
		}
		info := blockscore.ExtractIdentifiers(msgs[i].Content, minLen)
		overlap := blockscore.Jaccard(info.Tokens, queryTokens)
		if overlap >= threshold || blockscore.EpsilonEqual(overlap, threshold) {
			c.ClearStale(i)
			cleared = append(cleared, i)
		}
	}
	if len(cleared) == 0 {
		return nil
	}
	sort.Ints(cleared)
	return cleared
}
