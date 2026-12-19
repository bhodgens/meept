// Package metrics provides metrics collection and storage for Meept.
package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/jmoiron/sqlx"
)

// AgentEventType identifies a typed agent event. This mirrors the type from
// internal/agent/events.go to avoid an import cycle (agent -> metrics).
type AgentEventType string

// Dimension key constants for metric labels.
const (
	DimModel    = "model"
	DimReviewer = "reviewer"
	DimOutcome  = "outcome"
)

// Typed event type constants used by the metrics collector.
const (
	AgentEventAfterProviderResponse AgentEventType = "after_provider_response"
	AgentEventTurnEnd               AgentEventType = "turn_end"
	AgentEventSessionEnd            AgentEventType = "session_end"
	AgentEventToolExecutionStart    AgentEventType = "tool_execution_start"
	AgentEventToolExecutionEnd      AgentEventType = "tool_execution_end"
)

// AgentEventData is the interface all event payloads implement.
// This mirrors the interface from internal/agent/events.go to avoid an import cycle.
type AgentEventData interface {
	agentEventData()
}

// AgentEvent is the envelope for typed agent events.
type AgentEvent struct {
	Type           AgentEventType `json:"type"`
	Timestamp      time.Time      `json:"timestamp"`
	AgentID        string         `json:"agent_id"`
	ConversationID string         `json:"conversation_id"`
	Iteration      int            `json:"iteration"`
	Data           any            `json:"data"`
}

// --- Event data types used by the metrics collector ---
// These mirror the types from internal/agent/events.go.

// AfterProviderResponseData is emitted after receiving an LLM provider response.
type AfterProviderResponseData struct {
	ModelID        string        `json:"model_id"`
	StatusCode     int           `json:"status_code"`
	ResponseTokens int           `json:"response_tokens"`
	Latency        time.Duration `json:"latency"`
	Cached         bool          `json:"cached"`
	Error          string        `json:"error,omitempty"`
	// Tier signaling (TIER-1 residual, mirror of agent.AfterProviderResponseData):
	// the llm.Response metadata keys bridged onto the per-step event surface so
	// llm.calls metric rows can carry the tier. Key names MUST stay identical to
	// the internal/llm constants (llm.MetaKeyLLMTier*). The string is omitted
	// when empty (tier feature off); the bool/int stay zero-valued, matching
	// the response's own disabled posture ("not degraded"/"depth 0").
	LLMTier         string `json:"llm_tier,omitempty"`
	LLMTierDegraded bool   `json:"llm_tier_degraded"`
	LLMTierDepth    int    `json:"llm_tier_depth"`
}

func (AfterProviderResponseData) agentEventData() {}

// TurnEndData is emitted at the end of each loop iteration.
type TurnEndData struct {
	TurnNumber     int    `json:"turn_number"`
	HadToolCalls   bool   `json:"had_tool_calls"`
	ToolCallCount  int    `json:"tool_call_count"`
	ResponseTokens int    `json:"response_tokens"`
	StoppedBy      string `json:"stopped_by"`
}

func (TurnEndData) agentEventData() {}

// SessionEndData is emitted when an agent session ends.
type SessionEndData struct {
	SessionID   string        `json:"session_id"`
	Outcome     string        `json:"outcome"`
	Duration    time.Duration `json:"duration"`
	TotalTokens int           `json:"total_tokens"`
	TotalIter   int           `json:"total_iter"`
	Error       string        `json:"error,omitempty"`
}

func (SessionEndData) agentEventData() {}

// ToolExecutionStartData is emitted before a tool is executed.
type ToolExecutionStartData struct {
	ToolCallID string `json:"tool_call_id"`
	ToolName   string `json:"tool_name"`
	Arguments  string `json:"arguments"`
}

func (ToolExecutionStartData) agentEventData() {}

// ToolExecutionEndData is emitted after a tool execution completes.
// TraceID/SpanID/ArgumentsKeys/ArgumentsBytes (llm-hop-tracing leaf 01,
// mirror of agent.ToolExecutionEndData): the turn's trace correlation, the
// per-call span, and the SHAPE-ONLY argument fingerprint (sorted key names +
// raw byte length; raw argument VALUES never ride these fields).
type ToolExecutionEndData struct {
	ToolCallID     string        `json:"tool_call_id"`
	ToolName       string        `json:"tool_name"`
	Success        bool          `json:"success"`
	Result         string        `json:"result"`
	Error          string        `json:"error,omitempty"`
	Cached         bool          `json:"cached"`
	Duration       time.Duration `json:"duration"`
	Blocked        bool          `json:"blocked"`
	BlockReason    string        `json:"block_reason,omitempty"`
	TraceID        string        `json:"trace_id,omitempty"`
	SpanID         string        `json:"span_id,omitempty"`
	ArgumentsKeys  string        `json:"arguments_keys,omitempty"`
	ArgumentsBytes int           `json:"arguments_bytes,omitempty"`
}

func (ToolExecutionEndData) agentEventData() {}

// TypedEventEmitter is the interface satisfied by agent.EventEmitter.
// Defined here to avoid an import cycle (agent -> metrics).
type TypedEventEmitter interface {
	// On registers a synchronous listener for a specific event type.
	On(eventType AgentEventType, name string, listener func(ctx context.Context, event AgentEvent))
	// OnAsync registers an asynchronous listener for a specific event type.
	OnAsync(eventType AgentEventType, name string, listener func(ctx context.Context, event AgentEvent))
}

// Collector collects metrics from various sources.
type Collector struct {
	subs            []*bus.Subscriber
	store           *Store
	bus             *bus.MessageBus
	stopChan        chan struct{}
	wg              sync.WaitGroup
	getQueueDepth   func() int
	getActiveAgents func() int
	logger          *slog.Logger
}

// CollectorConfig configures the metrics collector.
type CollectorConfig struct {
	CollectionInterval time.Duration
	Enabled            bool
	GetQueueDepth      func() int // Returns total pending + claimed jobs
	GetActiveAgents    func() int // Returns active agent count
}

// DefaultCollectorConfig returns default collector configuration.
func DefaultCollectorConfig() *CollectorConfig {
	return &CollectorConfig{
		CollectionInterval: 5 * time.Second,
		Enabled:            true,
	}
}

// NewCollector creates a new metrics collector.
func NewCollector(store *Store, messageBus *bus.MessageBus, cfg *CollectorConfig) *Collector {
	if cfg == nil {
		cfg = DefaultCollectorConfig()
	}

	c := &Collector{
		store:           store,
		bus:             messageBus,
		stopChan:        make(chan struct{}),
		getQueueDepth:   cfg.GetQueueDepth,
		getActiveAgents: cfg.GetActiveAgents,
		logger:          slog.Default().With("component", "metrics-collector"),
	}

	if cfg.Enabled {
		c.startCollection(cfg.CollectionInterval)
		c.subscribeToBus()
	}

	return c
}

// startCollection starts the background collection goroutine.
func (c *Collector) startCollection(interval time.Duration) {
	c.wg.Go(func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				c.collect()
			case <-c.stopChan:
				return
			}
		}
	})
}

// subscribeToBus subscribes to relevant bus messages for metrics.
func (c *Collector) subscribeToBus() {
	if c.bus == nil {
		return
	}

	// NOTE: The "metrics" topic subscription was removed: nothing publishes
	// that literal topic. Live event metrics arrive via step.*, worker.*,
	// and llm.tokens.used.

	// Subscribe to review events for review metrics
	reviewSub := c.bus.Subscribe("metrics-collector-review", "step.*")
	c.subs = append(c.subs, reviewSub)
	c.wg.Go(func() {
		for msg := range reviewSub.Channel {
			c.handleBusMessage(msg)
		}
	})

	// Subscribe to worker lifecycle events (worker.started, worker.completed,
	// worker.stopped, worker.state_changed, worker.status, etc.). These are
	// published by internal/worker/pool.go (source "worker-pool") and
	// internal/agent/handler.go (source "chat-handler"). Without a subscriber
	// every publish trips the "bus: Publish with no subscribers" warning.
	workerSub := c.bus.Subscribe("metrics-collector-worker", "worker.*")
	c.subs = append(c.subs, workerSub)
	c.wg.Go(func() {
		for msg := range workerSub.Channel {
			c.handleBusMessage(msg)
		}
	})

	// Token usage from AgentLoop.publishTokenUsage. Without this
	// subscription the event has no in-process consumer when the TUI is
	// not connected, and the collector never records LLM token volume.
	tokenSub := c.bus.Subscribe("metrics-collector-tokens", "llm.tokens.used")
	c.subs = append(c.subs, tokenSub)
	c.wg.Go(func() {
		for msg := range tokenSub.Channel {
			c.handleBusMessage(msg)
		}
	})

	// Compression savings from AgentLoop.publishCompressSaved
	// (mission-control-foundation C5, leaf 11). The 'case
	// "compress.saved"' dispatch below was dead code before this
	// subscription existed: no subscription pattern routed the topic, so
	// even a published event dropped on the floor.
	compressSub := c.bus.Subscribe("metrics-collector-compress", "compress.saved")
	c.subs = append(c.subs, compressSub)
	c.wg.Go(func() {
		for msg := range compressSub.Channel {
			c.handleBusMessage(msg)
		}
	})
}

// handleBusMessage processes bus messages for metrics collection.
func (c *Collector) handleBusMessage(msg *models.BusMessage) {
	switch msg.Topic {
	case "step.review_completed":
		c.recordReviewMetrics(msg)
	case "compress.saved":
		c.recordCompression(msg)
	case "worker.started", "worker.completed", "worker.stopped",
		"worker.state_changed", "worker.status",
		"worker.pool.started", "worker.pool.stopped":
		c.recordWorkerMetrics(msg)
	case "llm.tokens.used":
		c.recordTokenUsage(msg)
	}
}

// collect collects system-wide metrics.
func (c *Collector) collect() {
	// Collect queue depth if getter is available
	queueDepth := 0
	if c.getQueueDepth != nil {
		queueDepth = c.getQueueDepth()
	}
	c.store.Record("queue.depth", float64(queueDepth), nil)

	// Collect active agents count if getter is available
	activeAgents := 0
	if c.getActiveAgents != nil {
		activeAgents = c.getActiveAgents()
	}
	c.store.Record("agent.active", float64(activeAgents), nil)

	// Collect memory usage
	// c.store.Record("memory.entities", count, nil)

	// Collect scheduler jobs
	// c.store.Record("scheduler.jobs", count, nil)
}

// RecordLLMCall records an LLM API call. The optional tier tags (TIER-1
// residual) ride the metrics_live tags JSON only when llmTier is non-empty —
// a feature-off posture writes byte-identical rows to the pre-tier shape.
func (c *Collector) RecordLLMCall(model string, inputTokens, outputTokens int, latency time.Duration, llmTier string) {
	tags := map[string]string{
		DimModel: model,
	}
	if llmTier != "" {
		// Tag key pinned to the internal/llm metadata constant
		// (llm.MetaKeyLLMTier).
		tags["llm_tier"] = llmTier
	}
	c.store.Record("llm.calls", 1, tags)
	c.store.Record("tokens.input", float64(inputTokens), tags)
	c.store.Record("tokens.output", float64(outputTokens), tags)
	c.store.Record("llm.latency", latency.Seconds(), tags)
}

// RecordCompression records a compression event.
func (c *Collector) RecordCompression(tokensSaved int, strategy string) {
	tags := map[string]string{
		DimModel:    strategy,
		"tool_name": "compress",
	}
	c.store.Record("compression.tokens_saved", float64(tokensSaved), tags)
	c.store.Record("compression.calls", 1, tags)
}

// recordCompression extracts compression metrics from a bus message.
//
// Payload shape is the C5-frozen compress.saved contract
// (mission-control-foundation leaf 11): {"tokens_saved": N, "session_id": S}.
// The legacy {"event":{"tokens_before","tokens_after"}} shape this parser
// used to read had NO publisher anywhere in the repo (pitfall-49 audit), so
// the frozen keys replace it outright — strategy stays optional (absent ->
// "unknown") and rides the DimModel tag like RecordCompression's direct API.
func (c *Collector) recordCompression(msg *models.BusMessage) {
	var payload struct {
		TokensSaved int64  `json:"tokens_saved"`
		SessionID   string `json:"session_id"`
		Strategy    string `json:"strategy"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		c.logger.Error("failed to unmarshal compression payload", "error", err)
		return
	}

	strategy := payload.Strategy
	if strategy == "" {
		strategy = "unknown"
	}
	tokensSaved := max(payload.TokensSaved, 0)

	c.store.RecordEvent("compression.saved", "info",
		fmt.Sprintf("Compressed content: %d tokens saved (%s)", tokensSaved, strategy),
		map[string]any{
			DimModel:       strategy,
			"tool_name":    "compress",
			"tokens_saved": tokensSaved,
			"session_id":   payload.SessionID,
		},
	)

	c.RecordCompression(int(tokensSaved), strategy)
}

// RecordAgentIteration records an agent iteration.
func (c *Collector) RecordAgentIteration(agentID string) {
	c.store.Record("agent.iterations", 1, map[string]string{
		"agent_id": agentID,
	})
}

// RecordToolCall records a tool execution.
func (c *Collector) RecordToolCall(toolName string, duration time.Duration, success bool) {
	tags := map[string]string{
		"tool_name": toolName,
	}
	if !success {
		tags["error"] = "true"
	}

	c.store.Record("tool.calls", 1, tags)
	c.store.Record("tool.duration", duration.Seconds(), tags)

	if !success {
		c.store.RecordEvent("tool.error", "error", "Tool call failed", map[string]any{
			"tool": toolName,
		})
	}
}

// RecordReviewResult records a review result metric.
func (c *Collector) RecordReviewResult(status, reviewerID string, confidence float64) {
	c.store.Record("review.completed", 1, map[string]string{
		"status":    status,
		DimReviewer: reviewerID,
	})
	c.store.Record("review.confidence", confidence, map[string]string{
		DimReviewer: reviewerID,
	})

	switch status {
	case "approved":
		c.store.Record("review.pass_rate", 1, nil)
	case "rejected":
		c.store.Record("review.revision_rate", 1, nil)
	case "needs_info":
		c.store.Record("review.escalation_rate", 1, nil)
	}
}

// recordReviewMetrics extracts review metrics from a bus message.
//
// C4 (model-rating-metrics-plan): the enriched payload carries verdicts +
// identity/cycle/finality keys. Verdict rows persist via
// Store.RecordReviewVerdict — one row per verdict — and a store failure is a
// Warn that NEVER fails the review path (the event is fire-and-forget; the
// collector degrades, the producer does not care). trace_id rides the
// payload verbatim ("" until leaf 02 stamps it — the column exists from
// day one).
func (c *Collector) recordReviewMetrics(msg *models.BusMessage) {
	var payload struct {
		Status              string  `json:"status"`
		Reviewer            string  `json:"reviewer"`
		Confidence          float64 `json:"confidence"`
		RevisionCount       int     `json:"revision_count"`
		StepID              string  `json:"step_id"`
		TaskID              string  `json:"task_id"`
		ReviewedModelID     string  `json:"reviewed_model_id"`
		ReviewedAgentID     string  `json:"reviewed_agent_id"`
		JudgeAgentID        string  `json:"judge_agent_id"`
		JudgeModelID        string  `json:"judge_model_id"`
		OrchestratorAgentID string  `json:"orchestrator_agent_id"`
		OrchestratorModelID string  `json:"orchestrator_model_id"`
		TraceID             string  `json:"trace_id"`
		Cycle               int     `json:"cycle"`
		IsFinal             bool    `json:"is_final"`
		Verdicts            []struct {
			RubricID   string  `json:"rubric_id"`
			Scope      string  `json:"scope"`
			Category   string  `json:"category"`
			Severity   string  `json:"severity"`
			Detail     string  `json:"detail"`
			Confidence float64 `json:"confidence"`
		} `json:"verdicts"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		c.logger.Error("failed to unmarshal review metrics payload", "error", err)
		return
	}

	// L1 (bughunt 2026-11-27): the legacy counter lane counts FINAL review
	// cycles only. 713b26e4 routes pair rounds and adversarial hook verdicts
	// onto this same bus lane with is_final=false (superseded rounds,
	// re-verifications); the L7 SQL rollups already honour is_final, so the
	// counters must not count what the rollups exclude. The verdict
	// persistence below keeps every row (final or not) verbatim.
	if payload.IsFinal {
		c.RecordReviewResult(payload.Status, payload.Reviewer, payload.Confidence)
	}

	// Track average revision cycles — same L1 filter as the counters
	// above: superseded rounds' revision counts must not enter the lane.
	if payload.IsFinal && payload.RevisionCount > 0 {
		c.store.Record("review.revision_cycles", float64(payload.RevisionCount), map[string]string{
			DimReviewer: payload.Reviewer,
		})
	}

	// C4 persistence: one verdict row per payload verdict, identities
	// verbatim. The judge agent falls back to the legacy `reviewer` key
	// (producers that enriched before judge_agent_id existed still
	// attribute). Lenient rows: an unknown rubric id is kept (RubricID "")
	// with the raw text preserved in Detail — rows are never dropped.
	judgeAgent := payload.JudgeAgentID
	if judgeAgent == "" {
		judgeAgent = payload.Reviewer
	}
	now := time.Now().UTC()
	for _, v := range payload.Verdicts {
		rec := ReviewVerdictRecord{
			StepID:          payload.StepID,
			TaskID:          payload.TaskID,
			Cycle:           payload.Cycle,
			IsFinal:         payload.IsFinal,
			RubricID:        v.RubricID,
			Scope:           v.Scope,
			Category:        v.Category,
			Severity:        v.Severity,
			ReviewedModelID: payload.ReviewedModelID,
			// L6 model x agent dimension: the EXECUTING agent of the
			// graded work, verbatim from the payload. "" (legacy
			// producers, unknown) stores as "" — the surfaces group
			// it, never guess it.
			AgentID:             payload.ReviewedAgentID,
			JudgeAgentID:        judgeAgent,
			JudgeModelID:        payload.JudgeModelID,
			OrchestratorAgentID: payload.OrchestratorAgentID,
			OrchestratorModelID: payload.OrchestratorModelID,
			Confidence:          v.Confidence,
			TraceID:             payload.TraceID,
			Timestamp:           now,
		}
		if err := c.store.RecordReviewVerdict(rec); err != nil {
			// Vocabulary/insert rejection: degrade, never fail the review
			// path. The producer already returned to the agent loop.
			c.logger.Warn("review verdict persistence degraded (row not stored)",
				"error", err,
				"step_id", rec.StepID,
				"rubric_id", rec.RubricID,
			)
		}
	}

	c.store.RecordEvent("review.completed", "info",
		fmt.Sprintf("Review %s by %s (confidence %.2f, revisions %d)", payload.Status, payload.Reviewer, payload.Confidence, payload.RevisionCount),
		map[string]any{
			"status":         payload.Status,
			DimReviewer:      payload.Reviewer,
			"confidence":     payload.Confidence,
			"revision_count": payload.RevisionCount,
		},
	)
}

// recordWorkerMetrics records basic counters for worker lifecycle events.
// It is defensive — malformed payloads are logged and dropped rather than
// panicking. The "source" tag distinguishes events from the worker pool
// (source "worker-pool") vs the chat handler (source "chat-handler").
//
// The event_type tag is derived from the topic suffix:
//   - worker.started        → "started"
//   - worker.completed      → "completed"
//   - worker.stopped        → "stopped"
//   - worker.state_changed  → "state_changed"
//   - worker.status         → "status"
//   - worker.pool.started   → "pool_started"
//   - worker.pool.stopped   → "pool_stopped"
func (c *Collector) recordWorkerMetrics(msg *models.BusMessage) {
	eventType := strings.TrimPrefix(msg.Topic, "worker.")

	source := msg.Source
	if source == "" {
		source = "unknown"
	}

	tags := map[string]string{
		"event_type": eventType,
		"source":     source,
	}

	c.store.Record("worker.events_total", 1, tags)

	// Record an event log entry with payload context for observability. Keep
	// the context lightweight — extract a worker ID if present so operators
	// can correlate events to specific workers, but do not attempt full
	// payload parsing (shapes differ between pool and chat handler).
	eventContext := map[string]any{
		"topic":  msg.Topic,
		"source": source,
	}
	if workerID := extractWorkerID(msg.Payload); workerID != "" {
		eventContext["worker_id"] = workerID
	}

	c.store.RecordEvent("worker.event", "info",
		fmt.Sprintf("worker %s (%s)", eventType, source),
		eventContext,
	)
}

// recordTokenUsage records AgentLoop token-usage events onto the metrics store.
func (c *Collector) recordTokenUsage(msg *models.BusMessage) {
	tokens := 0.0
	if len(msg.Payload) > 0 {
		var payload map[string]any
		if err := json.Unmarshal(msg.Payload, &payload); err == nil {
			switch v := payload["total_tokens"].(type) {
			case float64:
				tokens = v
			case int:
				tokens = float64(v)
			}
		}
	}
	c.store.Record("llm.tokens_used", tokens, map[string]string{
		"source": msg.Source,
	})
}

// extractWorkerID attempts to read a worker ID from a JSON payload using
// multiple known key names. It returns "" if no key is found or the payload
// is not valid JSON.
func extractWorkerID(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}

	var generic map[string]any
	if err := json.Unmarshal(payload, &generic); err != nil {
		return ""
	}

	for _, key := range []string{"worker_id", "id"} {
		if v, ok := generic[key]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// RegisterEventListeners subscribes the collector to typed agent events via an
// EventEmitter. This supplements the existing bus subscriptions so the collector
// works with both legacy bus topics and the new typed event system.
//
// All listeners are registered as async since metrics collection should not
// block the agent loop.
func (c *Collector) RegisterEventListeners(emitter TypedEventEmitter) {
	// Track LLM token usage from provider responses.
	emitter.OnAsync(AgentEventAfterProviderResponse, "metrics.token-tracking",
		func(ctx context.Context, event AgentEvent) {
			data, ok := event.Data.(AfterProviderResponseData)
			if !ok {
				return
			}

			if data.Error != "" {
				c.store.RecordEvent("llm.error", "error", "LLM request failed",
					map[string]any{
						DimModel: data.ModelID,
						"error":  data.Error,
					},
				)
				return
			}

			if data.Cached {
				c.store.Record("llm.cache_hits", 1, map[string]string{
					DimModel: data.ModelID,
				})
			}

			c.RecordLLMCall(data.ModelID, 0, data.ResponseTokens, data.Latency, data.LLMTier)
		},
	)

	// Track agent iterations at turn boundaries.
	emitter.OnAsync(AgentEventTurnEnd, "metrics.turn-tracking",
		func(ctx context.Context, event AgentEvent) {
			data, ok := event.Data.(TurnEndData)
			if !ok {
				return
			}

			agentID := event.AgentID
			if agentID == "" {
				agentID = "unknown"
			}
			c.RecordAgentIteration(agentID)

			if data.HadToolCalls {
				c.store.Record("agent.tool_turns", 1, map[string]string{
					"agent_id": agentID,
				})
			}
		},
	)

	// Track session-level metrics when sessions complete.
	emitter.OnAsync(AgentEventSessionEnd, "metrics.session-tracking",
		func(ctx context.Context, event AgentEvent) {
			data, ok := event.Data.(SessionEndData)
			if !ok {
				return
			}

			c.store.Record("session.duration", data.Duration.Seconds(), map[string]string{
				DimOutcome: data.Outcome,
			})
			c.store.Record("session.tokens", float64(data.TotalTokens), map[string]string{
				DimOutcome: data.Outcome,
			})
			c.store.Record("session.iterations", float64(data.TotalIter), map[string]string{
				DimOutcome: data.Outcome,
			})

			if data.Error != "" {
				c.store.RecordEvent("session.error", "error", "Session ended with error",
					map[string]any{
						"session_id": data.SessionID,
						DimOutcome:   data.Outcome,
						"error":      data.Error,
					},
				)
			}

			c.store.RecordEvent("session.completed", "info",
				fmt.Sprintf("Session %s ended (%s, %d tokens, %d iterations)",
					data.SessionID, data.Outcome, data.TotalTokens, data.TotalIter),
				map[string]any{
					"session_id":   data.SessionID,
					DimOutcome:     data.Outcome,
					"total_tokens": data.TotalTokens,
					"total_iter":   data.TotalIter,
					"duration":     data.Duration.String(),
				},
			)
		},
	)

	// Track tool execution start for tool call counting.
	emitter.OnAsync(AgentEventToolExecutionStart, "metrics.tool-start",
		func(ctx context.Context, event AgentEvent) {
			data, ok := event.Data.(ToolExecutionStartData)
			if !ok {
				return
			}
			c.store.Record("tool.calls", 1, map[string]string{
				"tool_name": data.ToolName,
			})
		},
	)

	// Track tool execution end for duration and success/failure.
	emitter.OnAsync(AgentEventToolExecutionEnd, "metrics.tool-end",
		func(ctx context.Context, event AgentEvent) {
			data, ok := event.Data.(ToolExecutionEndData)
			if !ok {
				return
			}
			c.RecordToolCall(data.ToolName, data.Duration, data.Success)
		},
	)
}

// Shutdown stops the collector.
func (c *Collector) Shutdown() {
	select {
	case <-c.stopChan:
		// Already closed
	default:
		close(c.stopChan)
	}

	// Clean up bus subscriptions first so the subscriber goroutines' range
	// loops exit, then wait for all goroutines (collection + subscribers) to
	// finish.
	for _, sub := range c.subs {
		c.bus.Unsubscribe(sub)
	}
	c.wg.Wait()
}

// RegisterOTLPExporter subscribes exporter Record* calls to the same typed
// event emitter the collector listens on: when the OTLP exporter is wired
// (metrics.otlp), agent events also feed the exporter so metrics actually
// leave the host. The emitter reference is passed explicitly because the
// collector stores no emitter field. A nil exporter or nil emitter (no
// agent loop — tests) is a no-op. Listeners are async: the agent loop
// never blocks on export.
func (c *Collector) RegisterOTLPExporter(exp *OTLPExporter, emitter TypedEventEmitter) {
	if exp == nil || emitter == nil {
		return
	}

	// Tool executions -> agent.tool.calls.
	emitter.OnAsync(AgentEventToolExecutionEnd, "otlp.tool-calls",
		func(_ context.Context, event AgentEvent) {
			data, ok := event.Data.(ToolExecutionEndData)
			if !ok {
				return
			}
			exp.RecordToolCall(data.ToolName)
		},
	)

	// Turn ends -> agent.turns.count (per session) + agent.token.usage.
	emitter.OnAsync(AgentEventTurnEnd, "otlp.turns",
		func(_ context.Context, event AgentEvent) {
			data, ok := event.Data.(TurnEndData)
			if !ok {
				return
			}
			exp.RecordTurn("default", event.ConversationID)
			if data.ResponseTokens > 0 {
				exp.RecordTokenUsage(data.ResponseTokens)
			}
		},
	)
}

// AgentTaskMetrics represents metrics for a single agent task execution.
type AgentTaskMetrics struct {
	TaskID               string
	AgentID              string
	SkillName            string
	Status               string // completed, failed, timeout, abandoned
	Success              bool
	Iterations           int
	DurationMs           int64
	TokensInput          int
	TokensOutput         int
	EstimatedCostCents   float64
	ResponseWellFormed   bool
	SyntaxErrors         int
	IndentationErrors    int
	LazyResponse         bool
	ContextExhausted     bool
	ReflectionIterations int
	ReflectionSuccess    bool
	UserInterventions    int
	UserSatisfaction     int
	ModelID              string
	EditFormat           string
}

// TaskCollector collects agent task metrics with async flush.
type TaskCollector struct {
	db          *sqlx.DB
	logger      *slog.Logger
	flushQueue  chan *AgentTaskMetrics
	flushTicker *time.Ticker
	stopChan    chan struct{}
	wg          sync.WaitGroup
	ownsDB      bool // whether NewTaskCollector opened its own DB (vs NewTaskCollectorWithDB)
}

// NewTaskCollector creates a new task metrics collector.
// It opens the database at dbPath and starts background flush goroutines.
func NewTaskCollector(dbPath string, logger *slog.Logger) (*TaskCollector, error) {
	// Expand path
	expandedPath := expandPath(dbPath)

	// Ensure directory exists
	dir := filepath.Dir(expandedPath)
	//nolint:gosec // user config directory/file permissions
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create metrics directory: %w", err)
	}

	// Open database
	rawDB, err := sql.Open("sqlite", expandedPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	db := sqlx.NewDb(rawDB, "sqlite")

	// Set connection pool settings
	db.SetMaxOpenConns(1) // SQLite writes must be serialized
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Hour)

	// Apply SQLite pragmas for concurrent safety — WAL mode allows readers
	// and a single writer to coexist; busy_timeout makes connection attempts
	// wait rather than failing immediately when another connection holds a
	// lock (belt-and-suspenders alongside SetMaxOpenConns(1) above).
	if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to set WAL journal mode: %w", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to set busy_timeout: %w", err)
	}

	// Initialize schema for agent_task_outcomes
	if err := initAgentTaskSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize agent task schema: %w", err)
	}

	if logger == nil {
		logger = slog.Default()
	}

	c := &TaskCollector{
		db:          db,
		logger:      logger.With("component", "task-collector"),
		flushQueue:  make(chan *AgentTaskMetrics, 1000),
		flushTicker: time.NewTicker(5 * time.Second),
		stopChan:    make(chan struct{}),
		ownsDB:      true, // path-based open owns the underlying DB
	}

	// Start background flush loop
	c.wg.Add(1)
	go c.flushLoop()

	return c, nil
}

// NewTaskCollectorWithDB creates a task collector using an existing
// *sqlite database handle, sharing a single connection between Store
// and TaskCollector to avoid SQLite locking conflicts on the same file.
//
// The caller that passes in the DB handle (typically via metrics.Store.DB())
// retains ownership of closing the connection. The returned TaskCollector's
// Shutdown() will NOT close the database handle.
func NewTaskCollectorWithDB(db *sqlx.DB, logger *slog.Logger) (*TaskCollector, error) {
	if db == nil {
		return nil, fmt.Errorf("NewTaskCollectorWithDB: db must not be nil")
	}

	// Apply the same pragmas to the shared connection. In WAL mode the
	// pragmas are process-global per database file, so re-applying them
	// on a shared handle is a no-op if already set.
	if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
		return nil, fmt.Errorf("failed to set WAL journal mode: %w", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000;"); err != nil {
		return nil, fmt.Errorf("failed to set busy_timeout: %w", err)
	}

	// Initialize schema for agent_task_outcomes
	if err := initAgentTaskSchema(db); err != nil {
		return nil, fmt.Errorf("failed to initialize agent task schema: %w", err)
	}

	if logger == nil {
		logger = slog.Default()
	}

	c := &TaskCollector{
		db:          db,
		logger:      logger.With("component", "task-collector"),
		flushQueue:  make(chan *AgentTaskMetrics, 1000),
		flushTicker: time.NewTicker(5 * time.Second),
		stopChan:    make(chan struct{}),
		ownsDB:      false, // caller owns the DB lifecycle
	}

	// Start background flush loop
	c.wg.Add(1)
	go c.flushLoop()

	return c, nil
}

// initAgentTaskSchema creates the agent_task_outcomes table if it doesn't exist.
func initAgentTaskSchema(db *sqlx.DB) error {
	schema := `
CREATE TABLE IF NOT EXISTS agent_task_outcomes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp TEXT DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    task_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    skill_name TEXT,
    status TEXT,
    success BOOLEAN,
    iterations INTEGER,
    duration_ms INTEGER,
    tokens_input INTEGER,
    tokens_output INTEGER,
    estimated_cost_cents REAL,
    response_well_formed BOOLEAN,
    syntax_errors_count INTEGER,
    indentation_errors_count INTEGER,
    lazy_response_detected BOOLEAN,
    context_exhausted BOOLEAN,
    reflection_iterations INTEGER,
    reflection_successful BOOLEAN,
    user_interventions INTEGER,
    user_satisfaction INTEGER,
    model_id TEXT,
    edit_format TEXT
);
CREATE INDEX IF NOT EXISTS idx_agent_task_outcomes_task_id ON agent_task_outcomes(task_id);
CREATE INDEX IF NOT EXISTS idx_agent_task_outcomes_agent_id ON agent_task_outcomes(agent_id);
CREATE INDEX IF NOT EXISTS idx_agent_task_outcomes_timestamp ON agent_task_outcomes(timestamp);
`
	_, err := db.Exec(schema)
	if err != nil {
		return err
	}

	// Create agent_errors table for error tracking
	errorsSchema := `
CREATE TABLE IF NOT EXISTS agent_errors (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp TEXT DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    task_id TEXT,
    agent_id TEXT,
    error_type TEXT,
    error_message TEXT,
    file_path TEXT,
    line_number INTEGER,
    stack_trace TEXT,
    resolved BOOLEAN,
    resolution_method TEXT
);
CREATE INDEX IF NOT EXISTS idx_agent_errors_task_id ON agent_errors(task_id);
CREATE INDEX IF NOT EXISTS idx_agent_errors_agent_id ON agent_errors(agent_id);
CREATE INDEX IF NOT EXISTS idx_agent_errors_timestamp ON agent_errors(timestamp);
`
	_, err = db.Exec(errorsSchema)
	return err
}

// RecordAgentTask queues an agent task metric for asynchronous writing.
func (c *TaskCollector) RecordAgentTask(m *AgentTaskMetrics) error {
	select {
	case c.flushQueue <- m:
		return nil
	default:
		c.logger.Warn("flush queue full, dropping metric")
		return fmt.Errorf("flush queue full")
	}
}

// flushLoop runs the background flush loop.
func (c *TaskCollector) flushLoop() {
	defer c.wg.Done()
	for {
		select {
		case <-c.flushTicker.C:
			c.flush()
		case <-c.stopChan:
			c.flush() // Final flush
			return
		}
	}
}

// flush writes queued metrics to the database.
func (c *TaskCollector) flush() {
	var metrics []*AgentTaskMetrics

	// Drain the queue
	for {
		select {
		case m := <-c.flushQueue:
			metrics = append(metrics, m)
		default:
			goto flush
		}
	}

flush:
	if len(metrics) == 0 {
		return
	}

	tx, err := c.db.Begin()
	if err != nil {
		c.logger.Error("failed to begin transaction", "error", err)
		return
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO agent_task_outcomes (
			task_id, agent_id, skill_name, status, success,
			iterations, duration_ms, tokens_input, tokens_output,
			estimated_cost_cents, response_well_formed, syntax_errors_count,
			indentation_errors_count, lazy_response_detected, context_exhausted,
			reflection_iterations, reflection_successful, user_interventions,
			model_id, edit_format
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		c.logger.Error("failed to prepare statement", "error", err)
		return
	}
	defer stmt.Close()

	for _, m := range metrics {
		_, err := stmt.Exec(
			m.TaskID, m.AgentID, m.SkillName, m.Status, m.Success,
			m.Iterations, m.DurationMs, m.TokensInput, m.TokensOutput,
			m.EstimatedCostCents, m.ResponseWellFormed, m.SyntaxErrors,
			m.IndentationErrors, m.LazyResponse, m.ContextExhausted,
			m.ReflectionIterations, m.ReflectionSuccess, m.UserInterventions,
			m.ModelID, m.EditFormat,
		)
		if err != nil {
			c.logger.Error("failed to insert metric", "task_id", m.TaskID, "error", err)
		}
	}

	if err := tx.Commit(); err != nil {
		c.logger.Error("failed to commit transaction", "error", err)
	}
}

// Shutdown stops the task collector and flushes pending metrics.
// If NewTaskCollector opened its own DB, Shutdown will checkpoint the WAL
// and close the handle. If NewTaskCollectorWithDB was used (sharing a DB),
// only the flush goroutine is stopped — the caller owns DB closure.
func (c *TaskCollector) Shutdown() {
	select {
	case <-c.stopChan:
		// Already closed
	default:
		close(c.stopChan)
	}
	c.flushTicker.Stop()
	c.wg.Wait()
	if c.ownsDB {
		// Checkpoint the WAL before closing so that any pending
		// writes in the write-ahead log are persisted to the main
		// DB file. Ignore errors — Closing the connection will
		// trigger an automatic checkpoint anyway.
		_, _ = c.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);")
		_ = c.db.Close()
	}
}
