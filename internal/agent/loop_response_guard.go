package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// AgentResponse represents the agent's response.
type AgentResponse struct {
	ConversationID string `json:"conversation_id"`
	Content        string `json:"content"`
	Error          error  `json:"error,omitempty"`
	ReplyTo        string `json:"reply_to,omitempty"`
}

// resolveInferenceParams builds chat options that merge model defaults with agent overrides.
//
// Issue #316 revived this lane (registry loops now carry a spec — it had NO
// production caller before, so agent-tier constraints never reached the
// wire). Precedence ruling at revival: a resolved model config that DECLARES
// a sampling value (Temperature/TopP > 0, non-zero penalties, non-empty
// stops) keeps its value — the model tier is where measured per-model
// sampling pins live (issue #57: LFM2.5 tool-call format is fragile above
// temp 0.1, pinned in models.json5 for exactly that reason). An agent-tier
// constraint then fills in only where the model is SILENT, and model
// config defaults fill the rest. This mirrors the tool_choice contract: the
// model opts in, the caller marks the turn — the wire value needs both.
// modelCfg may be nil (no resolution yet / unwired client): every agent
// constraint then applies.
func (l *AgentLoop) resolveInferenceParams(modelCfg *llm.ModelConfig) []llm.ChatOption {
	var opts []llm.ChatOption

	// If no spec, return empty options (model defaults will be used)
	if l.spec == nil {
		return opts
	}

	constraints := &l.spec.Constraints

	// Apply inference parameter overrides from agent constraints (gated on
	// the resolved model's own declarations, see precedence note above).
	if constraints.Temperature != nil && !(modelCfg != nil && modelCfg.Temperature > 0) {
		opts = append(opts, llm.WithTemperature(*constraints.Temperature))
	}
	if constraints.TopP != nil && !(modelCfg != nil && modelCfg.TopP > 0) {
		opts = append(opts, llm.WithTopP(*constraints.TopP))
	}
	if constraints.FrequencyPenalty != nil && !(modelCfg != nil && modelCfg.FrequencyPenalty != 0) {
		opts = append(opts, llm.WithFrequencyPenalty(*constraints.FrequencyPenalty))
	}
	if constraints.PresencePenalty != nil && !(modelCfg != nil && modelCfg.PresencePenalty != 0) {
		opts = append(opts, llm.WithPresencePenalty(*constraints.PresencePenalty))
	}
	if len(constraints.StopSequences) > 0 && !(modelCfg != nil && len(modelCfg.StopSequences) > 0) {
		opts = append(opts, llm.WithStopSequences(constraints.StopSequences))
	}

	return opts
}

// currentModelConfig returns the effective model config for sampling
// precedence (issue #316): the concrete client's config first (it carries
// the SwitchModel state under single-client wiring), else this turn's
// request-scoped resolved model (multi-provider wiring), else the chatter's
// own Config (ProviderManager primary), else nil. Same fallback tiers as
// currentModelInfo.
func (l *AgentLoop) currentModelConfig() *llm.ModelConfig {
	l.modelMu.Lock()
	llmClientSnap := l.llmClient
	l.modelMu.Unlock()
	if llmClientSnap != nil {
		if cfg := llmClientSnap.Config(); cfg != nil {
			return cfg
		}
	}
	l.mu.RLock()
	resolved := l.lastResolvedModel
	chatter := l.llm
	l.mu.RUnlock()
	if resolved != nil {
		return resolved
	}
	return chatterIdentityConfig(chatter)
}

// SetGuardFallback arms the reply-guard fallback for the next response
// assembly: when the guard replaces a machine-shaped reply, this digest
// answer is returned to the user instead of the generic canned line. The
// dispatcher sets it when the turn's prompt carries a session digest; it is
// consumed once (set to "" after the guard runs).
func (l *AgentLoop) SetGuardFallback(digestBlock string) {
	if digestBlock == "" {
		return
	}
	l.mu.Lock()
	l.guardFallback = digestBlock
	l.mu.Unlock()
}

// currentModelInfo returns the current model ID and provider ID for logging.
//
// Issue #316 identity fallback: under the multi-provider daemon wiring the
// chatter is the ProviderManager (l.llmClient stays nil), so the concrete-
// client read alone reported ("unknown","unknown") and the LFM-family gates
// (exemplar section, nudge-time prefill retry) could never fire. Precedence:
//  1. the concrete client's config (exact for single-client wiring),
//  2. the model THIS turn's alias resolution picked (request-scoped
//     resolved model, stamped below at both resolve sites),
//  3. the chatter's own Config() — the ProviderManager returns its primary
//     provider's config, a best-effort identity when no resolution ran.
func (l *AgentLoop) currentModelInfo() (modelID, providerID string) {
	l.modelMu.Lock()
	llmClientSnap := l.llmClient
	l.modelMu.Unlock()
	if llmClientSnap != nil {
		if cfg := llmClientSnap.Config(); cfg != nil {
			return cfg.ModelID, cfg.ProviderID
		}
	}
	l.mu.RLock()
	resolved := l.lastResolvedModel
	chatter := l.llm
	l.mu.RUnlock()
	if resolved != nil && (resolved.ModelID != "" || resolved.ProviderID != "") {
		return resolved.ModelID, resolved.ProviderID
	}
	if cfg := chatterIdentityConfig(chatter); cfg != nil {
		return cfg.ModelID, cfg.ProviderID
	}
	return "unknown", "unknown"
}

// chatterIdentityConfig returns the model identity a chatter reports,
// unwrapping the ContextFirewall wrapper (its own .model slot can hold a
// zero config while the inner client/manager carries the real identity) and
// rejecting configs with no usable identity so the caller can fall through.
// Nil-safe on every tier.
func chatterIdentityConfig(chatter llm.Chatter) *llm.ModelConfig {
	for chatter != nil {
		if fw, ok := chatter.(interface{ Inner() llm.Chatter }); ok {
			if inner := fw.Inner(); inner != nil && inner != chatter {
				chatter = inner
				continue
			}
		}
		cfg := chatter.Config()
		if cfg != nil && (cfg.ModelID != "" || cfg.ProviderID != "") {
			return cfg
		}
		return nil
	}
	return nil
}

// setLastResolvedModel records the model config this turn's alias resolution
// picked, for the currentModelInfo identity fallback (issue #316). Guarded by
// l.mu like the other loop fields; nil-safe (unset stays unset).
func (l *AgentLoop) setLastResolvedModel(mc *llm.ModelConfig) {
	if mc == nil {
		return
	}
	l.mu.Lock()
	l.lastResolvedModel = mc
	l.mu.Unlock()
}

// applyTerminateReplyGuard runs the reply guard's classification over the
// terminating-tool lane's final reply (the buildTerminateResponse product)
// and, when it trips, earns ONE bounded rewrite retry on the SAME seam the
// loop's response-assembly guard uses (guardRetried's twin,
// terminateGuardRetried): the raw dump plus replyGuardRewriteNudge re-enters
// reasoningCycle, whose next completion replaces the dump as the reply. A
// second trip (or an errored retry) ships the digest-aware fallback when the
// dispatcher armed one, else the canned replacement — the pre-fix behavior —
// so the worst case stays one bounded extra reasoning cycle (a full fresh
// cycle with its own iteration budget, not a single model call).
//
// Why the retry lives HERE and not at RunOnceWithParts: the terminate path
// short-circuits the reasoning cycle (reason "tool_requested_termination")
// and returns straight to the caller, so the loop seam's guard never sees
// the dump, and the LLM layer's empty-completion hardening cannot catch it
// either (a non-empty machine-shaped payload is valid content by that
// layer's definition). conv is the live conversation of the cycle that just
// terminated; the assistant(tool_calls) + tool(result) pairing is already
// recorded by the normal iteration flow above, so appending the assistant
// dump + user nudge keeps the protocol intact for the rewrite call.
func (l *AgentLoop) applyTerminateReplyGuard(ctx context.Context, conv *Conversation, conversationID, response string) string {
	guarded, guardMatch, guardReplaced := classifyReplyGuard(response)
	if !guardReplaced {
		return response
	}
	l.mu.Lock()
	retried := l.terminateGuardRetried
	l.terminateGuardRetried = true
	l.mu.Unlock()
	if retried {
		// The per-turn rewrite budget is spent: ship the canned
		// replacement with the standard single-shot WARN (same
		// observability seam as every other guard replacement).
		return applyReplyGuardLogged(response, l.logger, replyGuardContext{
			Agent:          l.agentID,
			ConversationID: conversationID,
		})
	}
	l.logger.Warn("reply guard replaced a terminating-tool reply; retrying once with a rewrite nudge",
		"rule", guardMatch.Rule,
		"matched", guardMatch.Matched,
		"agent", l.agentID,
		"conversation_id", conversationID,
	)
	// Preserve the loop protocol the terminated cycle left behind: the
	// assistant's machine-shaped reply plus a user-role system nudge —
	// the same shape the loop seam's rewrite retry uses (strict
	// providers reject assistant→assistant transitions).
	conv.AddAssistantMessage(response)
	conv.AddUserMessage(replyGuardRewriteNudge)
	conv.Truncate()
	retryResponse, retryErr := l.reasoningCycle(ctx, conv, conversationID)
	if retryErr != nil {
		l.logger.Warn("terminating-tool reply-guard rewrite retry failed; shipping the guarded replacement",
			"conversation_id", conversationID,
			"error", retryErr,
		)
		// Digest-aware fallback: a dispatcher-armed session digest answer
		// beats the canned line on this exit too (M2's terminate twin).
		if shipped := applyReplyGuardWithFallback(response, l.logger, replyGuardContext{
			Agent:          l.agentID,
			ConversationID: conversationID,
		}, l.guardFallback); shipped != guarded {
			return shipped
		}
		return guarded
	}
	// M3 (bughunt 2026-09-29): the rewrite re-entry itself can PARK on a
	// provider wait — reasoningCycle returns ("", nil) with StateQuotaWait.
	// A parked turn is not a completed turn: fall through to the caller's
	// parked-turn handling by shipping the parked shape, never a canned
	// line masquerading as an answer. The StateQuotaWait transition
	// already carried the park reason (throttle_wait).
	// F6 (tree 04 leaf 02): the marker read is the primary signal — with a
	// nil state machine the parked rewrite must still ship "" (the parked
	// shape), never a canned line.
	if strings.TrimSpace(retryResponse) == "" &&
		(turnParkedInContext(ctx) ||
			(l.stateMachine != nil && l.stateMachine.CurrentState() == StateQuotaWait)) {
		l.logger.Info("terminating-tool reply-guard rewrite parked on provider wait",
			"conversation_id", conversationID,
		)
		return ""
	}
	// Re-run the guard on the retried reply. A second trip means the
	// model rewrote into machine shape again — the budget is spent, so
	// the digest-aware fallback (when armed) or this replacement ships
	// as-is (bounded, with its WARN).
	_, _, retryReplaced := classifyReplyGuard(retryResponse)
	if retryReplaced {
		return applyReplyGuardWithFallback(retryResponse, l.logger, replyGuardContext{
			Agent:          l.agentID,
			ConversationID: conversationID,
		}, l.guardFallback)
	}
	return retryResponse
}

// buildTerminateResponse builds a response string from tool execution results.
// Successful results are joined; string results are used directly (no JSON encoding)
// to preserve formatting. Non-string results are formatted as human-readable text
// via formatToolResult to avoid dumping raw JSON to the user. If all results
// failed, returns "done".
func (l *AgentLoop) buildTerminateResponse(results []*ExecutionResult) string {
	var parts []string
	for _, r := range results {
		if r == nil || !r.Success {
			continue
		}
		// String results are used as-is to preserve markdown/text formatting.
		// JSON-encoding them would produce escaped \n and wrapping quotes.
		if s, ok := r.Result.(string); ok {
			parts = append(parts, s)
			continue
		}
		parts = append(parts, formatToolResult(r.Result))
	}
	if len(parts) == 0 {
		return "done"
	}
	return strings.Join(parts, "\n")
}

// formatToolResult converts a structured tool result (map[string]any, etc.)
// into a human-readable summary. This prevents raw JSON from reaching the
// user when a terminating tool returns structured data.
func formatToolResult(result any) string {
	if m, ok := result.(map[string]any); ok {
		// platform agents return {"agents": [{"name": "..."}, ...]}
		if agents, ok := m["agents"].([]any); ok {
			var names []string
			for _, a := range agents {
				if am, ok := a.(map[string]any); ok {
					if name, ok := am["name"].(string); ok {
						names = append(names, name)
					}
				}
			}
			if len(names) > 0 {
				return fmt.Sprintf("available agents: %s", strings.Join(names, ", "))
			}
		}
		// platform tools return {"tools": [{"name": "..."}, ...]}
		if tools, ok := m["tools"].([]any); ok {
			var names []string
			for _, t := range tools {
				if tm, ok := t.(map[string]any); ok {
					if name, ok := tm["name"].(string); ok {
						names = append(names, name)
					}
				}
			}
			if len(names) > 0 {
				return fmt.Sprintf("available tools: %s", strings.Join(names, ", "))
			}
		}
	}
	// fallback: indented JSON for unrecognised structured data
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Sprintf("%v", result)
	}
	return string(data)
}

// recordTaskMetrics records task execution metrics to the task collector.
func (l *AgentLoop) recordTaskMetrics(t *task.Task, modelID string, success bool, iterations int, durationMs int64, tokensIn, tokensOut int, response string) {
	if l.taskCollector == nil {
		return
	}

	// Analyze response quality
	var responseWellFormed bool
	var isLazy bool
	if l.responseAnalyzer != nil && response != "" {
		// Estimate token count from response length (rough approximation)
		tokenCount := len(response) / 4
		quality := l.responseAnalyzer.Analyze(response, tokenCount)
		responseWellFormed = quality.WellFormed
		isLazy = quality.IsLazy
	}

	// Determine status
	status := "completed"
	if !success {
		status = "failed"
	}

	// Get skill name from task metadata if available
	skillName := ""
	if len(t.Metadata) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(t.Metadata, &meta); err == nil {
			if sn, ok := meta["skill_name"].(string); ok {
				skillName = sn
			}
		}
	}

	metrics := &metrics.AgentTaskMetrics{
		TaskID:             t.ID,
		AgentID:            l.agentID,
		SkillName:          skillName,
		Status:             status,
		Success:            success,
		Iterations:         iterations,
		DurationMs:         durationMs,
		TokensInput:        tokensIn,
		TokensOutput:       tokensOut,
		ResponseWellFormed: responseWellFormed,
		LazyResponse:       isLazy,
		ModelID:            modelID,
	}

	if err := l.taskCollector.RecordAgentTask(metrics); err != nil {
		l.logger.Warn("Failed to record task metrics", "task_id", t.ID, "error", err)
	}
}

// updateSessionDesignation updates the session's designation status (Plan 4.2).
// When the designation changes to waiting_human, a notification is published
// to alert the user that the session needs their input.
func (l *AgentLoop) updateSessionDesignation(status session.DesignationStatus, reason, priority string) {
	// H2 hardening: snapshot the session-identity id under the loop mutex;
	// the task path writes it concurrently. Empty on interactive turns —
	// designation updates are session-bound and must never carry conv-* ids.
	l.mu.RLock()
	sessionID := l.currentSessionID
	l.mu.RUnlock()
	if l.sessionStore == nil || sessionID == "" {
		return
	}
	if err := l.sessionStore.UpdateDesignation(sessionID, status, reason, priority); err != nil {
		l.logger.Warn("failed to update session designation",
			"session_id", sessionID, "status", status, "error", err)
	}

	// Publish notification when session enters "waiting_human" state (Plan 4.3).
	if status == session.DesignationWaitingHuman && l.notificationPublisher != nil {
		l.notificationPublisher.PublishSessionNotification(
			sessionID, l.agentID, "info",
			"Awaiting Your Response", reason,
		)
	}
}

// clearSessionDesignation clears the session's designation (Plan 4.2).
func (l *AgentLoop) clearSessionDesignation() {
	// H2 hardening: mutex-guarded snapshot, same rationale as
	// updateSessionDesignation.
	l.mu.RLock()
	sessionID := l.currentSessionID
	l.mu.RUnlock()
	if l.sessionStore == nil || sessionID == "" {
		return
	}
	if err := l.sessionStore.ClearDesignation(sessionID); err != nil {
		l.logger.Warn("failed to clear session designation",
			"session_id", sessionID, "error", err)
	}
}

// triggerTitleRefresh triggers a session title refresh via the bus.
// Runs in a goroutine to avoid blocking the agent loop.
func (l *AgentLoop) triggerTitleRefresh(ctx context.Context, conversationID string) {
	// H2 hardening: mutex-guarded snapshot; empty on interactive turns so a
	// refresh is never requested for (nor an event published with) a conv-*
	// id (AUDIT FIX H11 — 'session not found' warns).
	l.mu.RLock()
	sessionID := l.currentSessionID
	agentID := l.agentID
	l.mu.RUnlock()
	turnCount := int(l.turnCounter.Load()) // A2-3: atomic, not under l.mu
	if l.sessionRefresher == nil || sessionID == "" {
		return
	}

	l.logger.Debug("Triggering periodic session title refresh",
		"session_id", sessionID,
		"turn_count", turnCount,
	)

	// Build refresh request with keywords from conversation
	var keywords []string
	if conv := l.conversations.Get(conversationID); conv != nil {
		// Extract simple keywords from conversation messages
		msgs := conv.GetMessages()
		if len(msgs) > 0 {
			// Concatenate recent message content for keyword extraction
			var textParts []string
			start := 0
			if len(msgs) > 10 {
				start = len(msgs) - 10
			}
			for _, msg := range msgs[start:] {
				if len(msg.Content) > 0 {
					textParts = append(textParts, msg.Content)
				}
			}
			keywords = extractKeywords(strings.Join(textParts, " "))
		}
	}

	req := session.RefreshRequest{
		SessionID: sessionID,
		TurnCount: turnCount,
		Keywords:  keywords,
	}

	// Call attribution (session-fidelity C-D1): the refresher's LLM call
	// runs under the session's canonical id so the title generation row is
	// attributed like the rest of the session's work.
	refreshScope := llm.CallScopeFromContext(ctx)
	if refreshScope.SessionID == "" || strings.HasPrefix(refreshScope.SessionID, "conv-") {
		refreshScope.SessionID = sessionID
	}
	if refreshScope.AgentID == "" {
		refreshScope.AgentID = agentID
	}
	refreshCtx := llm.WithCallScope(ctx, refreshScope)

	// Call the refresher
	result, err := l.sessionRefresher.Refresh(refreshCtx, req)
	if err != nil {
		l.logger.Warn("Periodic title refresh failed",
			"session_id", sessionID,
			"error", err,
		)
		return
	}

	// User-rename durability (bughunt 2026-11-19 wave 2): this path publishes
	// only (the store write lives in the session handler's refresh_title
	// lane), but the event feeds live GUI title updates - publishing the
	// GENERATED description would visually revert a user rename. When the
	// stored description is user-set, publish the user's text instead. The
	// auto name still refreshes. A missing store/read keeps legacy behavior.
	if l.sessionStore != nil {
		if sess := l.sessionStore.Get(sessionID); sess != nil && sess.DescriptionUserSet {
			result.Description = sess.Description
		}
	}

	// Publish event for GUI updates
	if l.bus != nil {
		payload, mErr := json.Marshal(map[string]any{
			"session_id":  sessionID,
			"name":        result.Name,
			"description": result.Description,
		})
		if mErr != nil {
			l.logger.Warn("Failed to marshal title refresh payload", "error", mErr)
			return
		}
		l.bus.Publish("session.title_updated", &models.BusMessage{
			ID:        id.Generate("title-refresh-"),
			Type:      models.MessageTypeEvent,
			Topic:     "session.title_updated",
			Source:    "agent-loop",
			Timestamp: time.Now().UTC(),
			Payload:   payload,
		})
	}

	l.logger.Info("Periodic session title refreshed",
		"session_id", sessionID,
		"name", result.Name,
		"description", result.Description,
	)
}

// lastUserMessageText scans messages in reverse and returns the Content
// of the last message with role "user". Returns "" if none is found.
// Used by chatWithFailoverRaw for domain classification input.
func lastUserMessageText(messages []llm.ChatMessage) string {
	for _, m := range slices.Backward(messages) {
		if m.Role == llm.RoleUser {
			return m.Content
		}
	}
	return ""
}

// toolNamesSinceLastUser returns tool function names invoked after the last
// user message in the conversation. Used by LoRA trajectory capture so that
// multi-turn history does not accumulate prior turns' tools into the current
// example's tool_path. Returns nil when there is no user message or no tools.
func toolNamesSinceLastUser(messages []llm.ChatMessage) []string {
	lastUserIdx := -1
	for i, m := range slices.Backward(messages) {
		if m.Role == llm.RoleUser {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return nil
	}
	var names []string
	for _, m := range messages[lastUserIdx+1:] {
		if m.Role != llm.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc.Function.Name != "" {
				names = append(names, tc.Function.Name)
			}
		}
	}
	return names
}

// replyToolNotifiedThisTurn reports whether the model already invoked the
// reply_to_user tool since the last user message (leaf 11 Task 4 dedup).
// The agent package cannot import internal/tools/builtin (import cycle:
// builtin imports agent for the agent-message bridge), so detection is by
// tool-call name over the current turn's messages — the same scan the
// roster gate uses. If the model called the tool with an empty text the
// delivery no-ops and this returns true; the final-text notify is still
// skipped, which matches the "at most one notify per turn" rule.
func (l *AgentLoop) replyToolNotifiedThisTurn(conv *Conversation) bool {
	if conv == nil {
		return false
	}
	return slices.Contains(toolNamesSinceLastUser(conv.GetMessages()), "reply_to_user")
}
