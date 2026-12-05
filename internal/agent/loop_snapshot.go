package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/bhodgens/meept/internal/llm"
)

// Turn prompt snapshot (plan 20261202-context-engineering, contract C3,
// owner leaf 02-append-only/02-turn-snapshot.md; consumers:
// 03-frozen-lanes.md, 04-progressive).
//
// The loop renders the turn prompt ONCE per turn — at reasoningCycle
// iteration 1, through the full legacy pipeline (budget, TruncateByTokens,
// GetWindowedMessages, prefill stash, hook lanes, transforms, PII masking) —
// and freezes exactly the bytes that were sent. Iterations 2..N of the same
// turn must NOT re-render: they append only the new assistant/tool messages
// to the frozen snapshot and dispatch it with llm.WithFrozenPrompt(true), so
// the provider-visible turn prefix is byte-stable across the whole tool loop
// (the prompt-cache win; F3 gate).
//
// The snapshot holds the RENDERED list (post-transform, post-PII, post-
// hooks): it is what the model was sent at iteration 1, not what the
// Conversation stores. Conversation history is untouched.
//
// Lifecycle: cleared at turn START in resetTurnGuards and again at turn END
// by clearTurnSnapshot (deferred in reasoningCycle), so a snapshot never
// persists across turns (D-H3 guard-state class).
//
// Overflow guardrail: validateSnapshotOverflow probes the final outbound
// list against ValidateContextSize before every frozen dispatch; on
// would-be overflow with agent.append_only_prompt.overflow_fallback ==
// "rerender" (default) the loop arms turnLegacyMode (sticky for the REST of
// the turn) and re-renders via the legacy path.

// freezeTurnPrompt freezes the iteration-1 render: it stores a defensive
// copy of messages as the turn's turnPromptSnapshot and computes
// turnPromptHash as the sha256 of the JSON-rendered message bytes.
// Callers must treat the snapshot as immutable; appendTurnMessages is the
// only mutation path.
func (l *AgentLoop) freezeTurnPrompt(messages []llm.ChatMessage) {
	snap := make([]llm.ChatMessage, len(messages))
	copy(snap, messages)
	l.mu.Lock()
	l.turnPromptSnapshot = snap
	l.turnPromptHash = hashRenderedMessages(snap)
	l.mu.Unlock()
}

// appendTurnMessages appends msgs at the SNAPSHOT TAIL in staging order and
// recomputes turnPromptHash. This is the iterations-2..N path: the new
// assistant (tool_calls) entry and its tool results — and any messages a
// PrepareNextTurn hook staged mid-turn, which under append-only land at the
// tail (never prepended mid-list; leaf 03 owns the stage-once discipline).
// No-op on an empty snapshot (frozen mode was never armed this turn).
func (l *AgentLoop) appendTurnMessages(msgs ...llm.ChatMessage) {
	if len(msgs) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turnPromptSnapshot == nil {
		return
	}
	l.turnPromptSnapshot = append(l.turnPromptSnapshot, msgs...)
	l.turnPromptHash = hashRenderedMessages(l.turnPromptSnapshot)
}

// turnSnapshot returns a defensive copy of the frozen snapshot and its
// hash; nil/"" when frozen mode never armed this turn.
func (l *AgentLoop) turnSnapshot() ([]llm.ChatMessage, string) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.turnPromptSnapshot == nil {
		return nil, ""
	}
	snap := make([]llm.ChatMessage, len(l.turnPromptSnapshot))
	copy(snap, l.turnPromptSnapshot)
	return snap, l.turnPromptHash
}

// turnSnapshotSyncLen returns how many conversation messages the snapshot
// already carries (see the field contract in loop.go).
func (l *AgentLoop) turnSnapshotSyncLen() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.turnSnapshotSyncLenCount
}

// setTurnSnapshotSyncLen records the conversation-history length the
// snapshot has synced through.
func (l *AgentLoop) setTurnSnapshotSyncLen(n int) {
	l.mu.Lock()
	l.turnSnapshotSyncLenCount = n
	l.mu.Unlock()
}

// clearTurnSnapshot drops the turn's snapshot, hash, and sticky fallback
// flag. Runs at turn END (reasoningCycle defer) and — for resume safety —
// at turn START in resetTurnGuards; a snapshot must never persist across
// turns.
func (l *AgentLoop) clearTurnSnapshot() {
	l.mu.Lock()
	l.turnPromptSnapshot = nil
	l.turnPromptHash = ""
	l.turnSnapshotSyncLenCount = 0
	l.turnLegacyMode = false
	l.mu.Unlock()
}

// validateSnapshotOverflow probes the final outbound message list against
// the context firewall's ValidateContextSize (same estimator the firewall
// itself uses at dispatch — parity over re-implementation). A nil firewall
// (feature off / no model limit) can never overflow.
func (l *AgentLoop) validateSnapshotOverflow(messages []llm.ChatMessage) error {
	if l.contextFirewall == nil {
		return nil
	}
	return l.contextFirewall.ValidateContextSize(messages)
}

// hashRenderedMessages is the snapshot hash: sha256 over the JSON encoding
// of the rendered list. Recomputed on every freeze and append.
func hashRenderedMessages(messages []llm.ChatMessage) string {
	// json.Marshal of []llm.ChatMessage — deterministic (plain struct
	// fields, no maps on the wire shape).
	b, err := json.Marshal(messages)
	if err != nil {
		// ChatMessage is plain data (strings/slices); marshal cannot fail
		// in practice. Fall back to a positional string render so the hash
		// still distinguishes snapshots.
		fallback := ""
		for _, m := range messages {
			fallback += string(m.Role) + "\x00" + m.Content + "\x00" + m.ToolCallID + "\x00"
		}
		b = []byte(fallback)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
