package agent

import (
	"context"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

// publishAction publishes an agent action event.
func (l *AgentLoop) publishAction(conversationID string, iteration int, toolCalls []llm.ToolCall) {
	if l.bus == nil {
		return
	}

	calls := make([]map[string]any, len(toolCalls))
	for i, tc := range toolCalls {
		calls[i] = map[string]any{
			"name":      tc.Function.Name,
			"arguments": tc.Function.Arguments,
		}
	}

	payload := map[string]any{
		"conversation_id": conversationID,
		"iteration":       iteration,
		"tool_calls":      calls,
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create bus message", "error", err)
		return
	}

	l.bus.Publish("agent.action", msg)
}

// publishResult publishes an agent result event.
func (l *AgentLoop) publishResult(conversationID string, iteration int, results []*ExecutionResult) {
	if l.bus == nil {
		return
	}

	resultsData := make([]map[string]any, len(results))
	for i, r := range results {
		resultsData[i] = map[string]any{
			"tool_call_id": r.ToolCallID,
			"success":      r.Success,
			"content":      r.ToJSON(),
		}
	}

	payload := map[string]any{
		"conversation_id": conversationID,
		"iteration":       iteration,
		"results":         resultsData,
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create bus message", "error", err)
		return
	}

	l.bus.Publish("agent.result", msg)
}

// publishProgress publishes a progress event to the message bus.
func (l *AgentLoop) publishProgress(conversationID string, iteration int, stage string, detail string, tokenCount int) {
	// Skip if progress disabled or no bus
	if !l.progressEnabled || l.bus == nil {
		l.logger.Debug("Progress skipped", "enabled", l.progressEnabled, "bus_nil", l.bus == nil)
		return
	}

	l.logger.Info("Publishing progress event",
		"conversation", conversationID,
		"iteration", iteration,
		"stage", stage,
		"detail", detail,
		"tokens", tokenCount,
	)

	payload := map[string]any{
		"conversation_id": conversationID,
		"iteration":       iteration,
		"stage":           stage,
		"detail":          detail,
		"token_count":     tokenCount,
		"timestamp":       time.Now().UTC().Format(time.RFC3339),
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create progress bus message", "error", err)
		return
	}

	// Publish - don't care if nobody is listening
	delivered := l.bus.Publish("agent.progress", msg)
	if delivered == 0 {
		l.logger.Debug("Progress event published (no subscribers)", "stage", stage)
	}
}

// streamDeltaThrottleInterval is the minimum gap between streaming-delta
// progress publishes. Raw LLM deltas arrive every few ms; publishing each
// one would flood the bus and trip the WS progress rate limiter.
const streamDeltaThrottleInterval = 250 * time.Millisecond

// publishStreamDelta forwards accumulated assistant text to the bus as an
// agent.progress event with stage "streaming". detail carries the FULL text
// so far (not just the delta), so clients can render a growing preview
// without keeping per-conversation accumulation state. Throttled to at most
// one publish per streamDeltaThrottleInterval; the final flush happens via
// the trailing timer so the tail of a response is never dropped.
func (l *AgentLoop) publishStreamDelta(conversationID string, iteration int, accumulated *string) {
	if !l.progressEnabled || l.bus == nil {
		return
	}
	now := time.Now()
	last := time.Unix(0, l.lastStreamPublish.Load())
	if now.Sub(last) < streamDeltaThrottleInterval {
		// Schedule a single trailing flush if none is pending.
		if l.streamFlushPending.CompareAndSwap(false, true) {
			time.AfterFunc(streamDeltaThrottleInterval, func() {
				l.streamFlushPending.Store(false)
				if *accumulated != "" && !l.closed.Load() {
					l.publishStreamDeltaNow(conversationID, iteration, *accumulated)
				}
			})
		}
		return
	}
	l.lastStreamPublish.Store(now.UnixNano())
	l.publishStreamDeltaNow(conversationID, iteration, *accumulated)
}

func (l *AgentLoop) publishStreamDeltaNow(conversationID string, iteration int, text string) {
	payload := map[string]any{
		"conversation_id": conversationID,
		"iteration":       iteration,
		"stage":           "streaming",
		"detail":          "streaming response…",
		"text_so_far":     text,
		"token_count":     0,
		"timestamp":       time.Now().UTC().Format(time.RFC3339),
	}
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create stream delta bus message", "error", err)
		return
	}
	l.bus.Publish("agent.progress", msg)
}

// tierMetadataFromResponse extracts the tier signaling keys (Contract C3)
// from a completed llm.Response for the step-surface bridge. Returns the
// zero triple when the response carries no metadata (tier feature off) —
// callers omit the keys from map payloads and leave struct fields zero.
func tierMetadataFromResponse(resp *llm.Response) (tier string, degraded bool, depth int) {
	if resp == nil || resp.Metadata == nil {
		return "", false, 0
	}
	if v, ok := resp.Metadata[llm.MetaKeyLLMTier].(string); ok {
		tier = v
	}
	if v, ok := resp.Metadata[llm.MetaKeyLLMTierDegraded].(bool); ok {
		degraded = v
	}
	if v, ok := resp.Metadata[llm.MetaKeyLLMTierDepth].(int); ok {
		depth = v
	}
	return tier, degraded, depth
}

// publishCompressSaved emits the compress.saved bus event for the tokens
// the context firewall saved since the last publish (mission-control-
// foundation C5, leaf 11). Called once per turn at the turn-terminal
// boundary — never per message — and a zero delta (no compression this
// turn) publishes nothing. Nil bus/firewall = no publish, no panic. The
// payload keys are the C5-frozen {"tokens_saved":N,"session_id":S} pair the
// metrics collector's recordCompression parses; see TopicCompressSaved.
func (l *AgentLoop) publishCompressSaved() {
	if l.bus == nil || l.contextFirewall == nil {
		return
	}
	total := l.contextFirewall.Stats().CompressionTokensSaved

	l.mu.Lock()
	var delta uint64
	if total > l.compressSavedPublished {
		delta = total - l.compressSavedPublished
	}
	l.compressSavedPublished = total
	l.mu.Unlock()

	if delta == 0 {
		return
	}
	delivered := bus.PublishT(l.bus, TopicCompressSaved, "agent-loop", CompressSavedEvent{
		TokensSaved: int64(delta),
		SessionID:   l.SessionID(),
	})
	if delivered == 0 {
		l.logger.Debug("compress.saved event published (no subscribers)")
	}
}

// publishTokenUsage publishes token usage to the message bus. The tier
// signaling keys (llm_tier / llm_tier_degraded / llm_tier_depth) ride the
// payload only when the response actually carried them (tier feature on) —
// feature-off payloads stay byte-identical to the pre-TIER-1 shape.
func (l *AgentLoop) publishTokenUsage(conversationID string, totalTokens int, tier string, tierDegraded bool, tierDepth int) {
	if l.bus == nil {
		return
	}

	payload := map[string]any{
		"conversation_id": conversationID,
		"total_tokens":    totalTokens,
	}
	if tier != "" {
		// Key names PINNED to the internal/llm constants (Contract C3).
		payload[llm.MetaKeyLLMTier] = tier
		payload[llm.MetaKeyLLMTierDegraded] = tierDegraded
		payload[llm.MetaKeyLLMTierDepth] = tierDepth
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create token usage bus message", "error", err)
		return
	}

	delivered := l.bus.Publish("llm.tokens.used", msg)
	if delivered == 0 {
		l.logger.Debug("Token usage event published (no subscribers)")
	}
}

// publishSteeringInjected publishes an event when steering queue messages
// are injected into a conversation by the agent loop.
func (l *AgentLoop) publishSteeringInjected(conversationID string, msgs []QueuedMessage) {
	if l.bus == nil {
		return
	}
	var messageIDs []string
	for _, m := range msgs {
		messageIDs = append(messageIDs, m.ID)
	}
	payload := map[string]any{
		"conversation_id": conversationID,
		"queue_type":      string(QueueTypeSteer),
		"count":           len(msgs),
		"message_ids":     messageIDs,
	}
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create steering injected bus message", "error", err)
		return
	}
	l.bus.Publish(bus.EventQueueSteerInjected, msg)
}

// publishFollowUpInjected publishes an event when follow-up queue messages
// are injected into a conversation by the agent loop.
func (l *AgentLoop) publishFollowUpInjected(conversationID string, msgs []QueuedMessage) {
	if l.bus == nil {
		return
	}
	var messageIDs []string
	for _, m := range msgs {
		messageIDs = append(messageIDs, m.ID)
	}
	payload := map[string]any{
		"conversation_id": conversationID,
		"queue_type":      string(QueueTypeFollowUp),
		"count":           len(msgs),
		"message_ids":     messageIDs,
	}
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create follow-up injected bus message", "error", err)
		return
	}
	l.bus.Publish(bus.EventQueueFollowUpInjected, msg)
}

// publishIteration publishes an event after each reasoning cycle iteration completes.
func (l *AgentLoop) publishIteration(conversationID string, iteration int) {
	if l.bus == nil {
		return
	}
	payload := map[string]any{
		"conversation_id": conversationID,
		"agent_id":        l.agentID,
		"iteration":       iteration,
	}
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload)
	if err != nil {
		l.logger.Warn("Failed to create iteration bus message", "error", err)
		return
	}
	l.bus.Publish(bus.EventAgentIteration, msg)
}

// publishTurnEndEvent emits a TurnEnd event through the event emitter with
// cache data and tool call tracking.
func (l *AgentLoop) publishTurnEndEvent(ctx context.Context, conversationID string, iteration int, hadToolCalls bool, toolCallCount int, responseTokens int, cachedTokens int, stoppedBy string) {
	if l.eventEmitter == nil {
		return
	}

	// Increment turn counter and trigger periodic title refresh.
	// A2-3 (bughunt 2026-11-25): counter is atomic; the refresh decision
	// fires on the exact multiple. A2-4: the goroutine rides l.wg so
	// Stop()/Close() cannot return while its LLM call is in flight
	// (the loop's own use-after-close contract).
	turn := l.turnCounter.Add(1)
	const titleRefreshInterval = 5 // Refresh title every 5 turns
	l.mu.RLock()
	identitySession := l.currentSessionID
	l.mu.RUnlock()
	if l.sessionRefresher != nil && turn%titleRefreshInterval == 0 && identitySession != "" {
		l.wg.Go(func() { l.triggerTitleRefresh(ctx, conversationID) })
	}

	l.eventEmitter.EmitWithFields(ctx, AgentEvent{
		Type:           AgentEventTurnEnd,
		ConversationID: conversationID,
		Iteration:      iteration,
		Data: TurnEndData{
			TurnNumber:     iteration,
			HadToolCalls:   hadToolCalls,
			ToolCallCount:  toolCallCount,
			ResponseTokens: responseTokens,
			CachedTokens:   cachedTokens,
			StoppedBy:      stoppedBy,
		},
	})
}
