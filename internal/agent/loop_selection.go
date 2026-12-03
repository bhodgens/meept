package agent

import (
	"sync"

	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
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
// derives the dependency edges (leaf 03, freeze-time persistence), builds
// the importance map (anchors at the sentinel), calls SelectBlocks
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

	// Dependency edges (leaf 03): derive at freeze over the WINDOWED
	// blocks (the same index space SelectBlocks scores — the persisted
	// per-session table is the restart-surviving copy of exactly this
	// derivation, written through the store seam below), then feed the
	// carrier. Persistence is best-effort: a store failure logs and
	// the in-memory derivation still drives this turn's expansion.
	profiles := make([]blockscore.IdentifierInfo, len(windowed))
	for i := range windowed {
		profiles[i] = blockProfile(windowed[i], cfg.IdentifierMinLen)
	}
	edges := blockscore.DeriveEdges(profiles, SelectionDependencyMaxOutDegree)
	if l.messageEdges != nil {
		sessEdges := make([]session.MessageEdge, 0, len(edges))
		for _, e := range edges {
			sessEdges = append(sessEdges, session.MessageEdge{FromIdx: int64(e.FromIdx), ToIdx: int64(e.ToIdx)})
		}
		accounting := l.turnAccountingSessionID
		if accounting == "" {
			accounting = l.sessionID
		}
		if accounting != "" {
			// Persist at freeze (replace-on-write; restart survival),
			// then read the PERSISTED table back as the expansion input
			// — the store is the single source for what SelectBlocks
			// consumes (a read failure falls back to the fresh
			// derivation, logged; the pass never silently vanishes).
			if err := l.messageEdges.SetMessageEdges(accounting, sessEdges); err != nil {
				if l.logger != nil {
					l.logger.Warn("selection: message edge persistence failed (advisory)",
						"session_id", accounting, "error", err)
				}
			}
			if stored, rerr := l.messageEdges.GetMessageEdges(accounting); rerr == nil {
				edges = edges[:0]
				for _, se := range stored {
					edges = append(edges, blockscore.Edge{FromIdx: int(se.FromIdx), ToIdx: int(se.ToIdx)})
				}
			} else if l.logger != nil {
				l.logger.Debug("selection: message edge read failed; using fresh derivation",
					"session_id", accounting, "error", rerr)
			}
		}
	}

	// Importance map: anchors at the protection sentinel; every other
	// index absent (importance channel zero — branch 08 feeds real
	// values later).
	importance := map[string]float64{}
	staleWindowed := map[int]struct{}{}
	offset := offsetFor(windowed, conv)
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
	selCfg = WithSelectionEdges(selCfg, edges)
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

// offsetFor returns the windowed->raw offset (the count of prepended
// system/prefix entries ahead of the conversation tail). Extracted so
// the edge-derivation region can name the boundary before the main
// offset computation below (same arithmetic, single source).
func offsetFor(windowed []llm.ChatMessage, conv *Conversation) int {
	offset := len(windowed) - conv.Len()
	if offset < 0 {
		offset = 0
	}
	return offset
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
