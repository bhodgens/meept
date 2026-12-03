package agent

import (
	"sync"

	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/llm"
)

// Loop-side selection integration (plan 20261202-context-engineering,
// contract C8, leaf 05-selection/01+02; one file so the loop hunks stay
// reviewable).
//
// Selection runs on the render path when [agent.selection].enabled:
//   - append-only mode: at FREEZE (iteration 1) — the picked membership
//     is what gets frozen into the turn snapshot; iterations 2..N keep
//     the frozen bytes (mid-turn appends are the live tail, bypassing
//     selection per the leaf contract).
//   - legacy mode: replaces GetWindowedMessages' membership.
// Both paths call the same SelectBlocks. Query = the turn's user message
// (the freeze-time trigger input).

// runSelectionMembership applies SelectBlocks membership to the windowed
// render: computes the supersession marks + revival pass (leaf 02),
// builds the importance map (anchors at the sentinel), calls SelectBlocks
// through SelectionConfigFromAgentConfig, and appends the pinned omission
// notice when blocks were dropped. The returned slice is chronological.
func (l *AgentLoop) runSelectionMembership(conv *Conversation, windowed []llm.ChatMessage, cfg SelectionAgentConfig, query string) []llm.ChatMessage {
	if conv == nil || len(windowed) == 0 {
		return windowed
	}

	// Supersession marks (leaf 02): compute at freeze over the
	// conversation's RAW message list, then map to windowed positions.
	// The windowed list prepends system + prefix blocks, so raw index r
	// sits at windowed position offset+r. Marks ride the Conversation
	// (conversation_marks.go, in-memory); SelectBlocks consumes them
	// through the SelectionConfig carrier (C8 stays 4-arg).
	conv.ComputeSupersessionMarks(cfg.IdentifierMinLen, cfg.JaccardStale)

	// Revival (leaf 02 T3): the newer query naming a stale block's
	// identifiers clears that mark before scoring.
	if qt := blockscore.TokenizerLowerWords(query); len(qt) > 0 {
		conv.ReviveStaleByQuery(qt, cfg.JaccardStale, cfg.IdentifierMinLen)
	}

	stale := conv.StaleSet()

	// Importance map: anchors at the protection sentinel; every other
	// index absent (importance channel zero — branch 08 feeds real
	// values later).
	importance := map[string]float64{}
	staleWindowed := map[int]struct{}{}
	offset := len(windowed) - conv.Len()
	if offset < 0 {
		offset = 0
	}
	for i, m := range windowed {
		if conv.IsAnchorMessage(m.Content) {
			importance[selectionAnchorKey(i)] = SelectionAnchorSentinel
		}
	}
	for raw := range stale {
		w := raw + offset
		if w >= 0 && w < len(windowed) {
			staleWindowed[w] = struct{}{}
		}
	}

	selCfg := SelectionConfigFromAgentConfig(cfg, staleWindowed)
	// Normalize zero fields to the C8 defaults once, here - every
	// downstream consumer (SelectBlocks, pins) sees resolved values.
	selCfg = selCfg.Normalized()
	selected, notice := SelectBlocksForRender(windowed, selCfg, query, importance)

	if notice != "" {
		selected = append(selected, llm.ChatMessage{
			Role:    llm.RoleSystem,
			Content: notice,
		})
		l.logger.Debug("selection omission notice appended",
			"dropped", SelectionLastDropped(),
			"selected", len(selected)-1,
		)
	}
	return selected
}

// selectionToolCallIDs is the loop-level registry of tool_call_id ->
// tool name for the edit/write result classification seam
// (selection.EditWriteResultClass). Guarded by its own mutex; entries
// accumulate per turn and are bounded by the conversation lifetime.
var selectionToolCallIDs = struct {
	mu sync.RWMutex
	m  map[string]string
}{m: map[string]string{}}

// RegisterSelectionToolCall records a tool call id -> name mapping for
// the edit/write classification seam. Called by the executor path when
// tool calls are dispatched.
func RegisterSelectionToolCall(callID, toolName string) {
	selectionToolCallIDs.mu.Lock()
	defer selectionToolCallIDs.mu.Unlock()
	if selectionToolCallIDs.m == nil {
		selectionToolCallIDs.m = map[string]string{}
	}
	selectionToolCallIDs.m[callID] = toolName
}

// lookupSelectionToolName resolves a tool_call_id to its tool name.
func lookupSelectionToolName(callID string) (string, bool) {
	selectionToolCallIDs.mu.RLock()
	defer selectionToolCallIDs.mu.RUnlock()
	n, ok := selectionToolCallIDs.m[callID]
	return n, ok
}

// init wires the package-level edit/write result classifier to the loop
// registry. SelectBlocks is a pure function, but the tool-call-id -> tool
// name mapping can only come from the loop's dispatch records; the
// classifier falls back to content-derived file evidence when the id is
// unknown (deterministic: unknown id = no classification).
func init() {
	EditWriteResultClass = func(toolCallID string) bool {
		name, ok := lookupSelectionToolName(toolCallID)
		if !ok {
			return false
		}
		return IsEditWriteTool(name)
	}
}
