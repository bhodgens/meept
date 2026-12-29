package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// ProxyHandler forwards RPC requests to the message bus and waits for responses.
// This enables Python agents to handle RPC methods by subscribing to bus topics.
type ProxyHandler struct {
	bus           *bus.MessageBus
	pending       sync.Map // map[string]chan *models.BusMessage
	subscriptions sync.Map // map[string]*busSubscription for TUI event streaming

	// chatTimeout bounds the "chat" RPC proxy (chat.request → chat.response).
	// Default 120s; the daemon raises it to max(120s, sync_wait_max + 15s)
	// via SetChatProxyTimeout so the legacy sync wait's graceful
	// still-running reply lands before the transport gives up.
	chatTimeout time.Duration

	// submitHandler serves chat.submit (async-turn-migration leaf 02).
	// Constructed lazily per NewProxyHandler; registry stays nil there so
	// the plain-proxy construction path gains no new dependencies.
	submitHandler *SubmitHandler

	// groupsHandler serves the C5 membership mutation gate (agent-groups
	// 03-mutation-gate). Nil until SetGroupsHandler; when nil the four
	// groups.* methods are NOT registered so callers get method-not-found
	// (the RED anchor shape) rather than a dead-handler error.
	groupsHandler *GroupsHandler
}

// busSubscription holds state for a bus subscription.
type busSubscription struct {
	ID         string
	Topics     []string
	Subscriber *bus.Subscriber
	TopicSubs  []*bus.Subscriber // per-topic subscribers
	Events     []*busEventRecord
	MaxEvents  int
	// CriticalEvents is the C6 critical ring: per-task/plan-once terminal
	// topics (bus.IsCriticalTopic) live here, exempt from the MaxEvents
	// drop-oldest trim that protects progress polling. Bounded separately
	// (MaxCriticalEvents) so a critical flood cannot starve the progress
	// ring either. Seq is assigned from the SAME nextSeq counter as
	// Events, so a merged poll page stays strictly seq-increasing and a
	// terminal keeps its original assignment seq across the ring split.
	CriticalEvents    []*busEventRecord
	MaxCriticalEvents int
	// nextSeq is the sequence number assigned to the most recent event
	// appended to Events (monotonic per subscription). It is the poll
	// cursor: bus.poll with since_seq returns records with Seq > since_seq,
	// which — unlike the legacy wall-clock `since` filter — can never skip
	// an event that was buffered before the client observed its cursor.
	nextSeq int64
	// polledSeq is the highest seq the client has actually consumed via
	// bus.poll. Trim accounting in handleBusPoll must not count a record
	// that was already delivered as dropped — doing so double-counts it
	// and breaks the buffered+dropped==published identity.
	polledSeq int64
	// trimmed counts records discarded from the tail of Events by the
	// MaxEvents drop-oldest trim that the client never polled. Drop
	// accounting: surfaced in the bus.poll response so buffer overflow is
	// never silent.
	trimmed int64
	// criticalTrimmed counts records discarded from the critical ring by
	// its own (much larger) overflow trim. Kept separate from trimmed so
	// the C6 accounting invariant holds: progress overflow never counts
	// critical loss, and a delivered critical event is never counted
	// dropped. Reported in-band alongside trimmed.
	criticalTrimmed int64
	mu              sync.Mutex
	cancelFunc      context.CancelFunc // cancels goroutines when client disconnects
}

// busEventRecord is an event captured for polling.
type busEventRecord struct {
	Topic     string    `json:"topic"`
	Type      string    `json:"type"`
	Source    string    `json:"source"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload"`
	// Seq is the per-subscription delivery sequence number (1-based,
	// assignment order = collector receive order). The poll cursor
	// (since_seq / next_seq) is built on it.
	Seq int64 `json:"seq"`
}

// collectorChannelSlack is added to the per-topic collector channel
// capacity on top of the combined ring capacity (MaxEvents +
// MaxCriticalEvents) so records the collector is mid-trim on, or events
// that arrive while the channel is momentarily full, still have a landing
// slot before bus-level drops begin.
const collectorChannelSlack = 64

// NewProxyHandler creates a new proxy handler.
func NewProxyHandler(msgBus *bus.MessageBus) *ProxyHandler {
	return &ProxyHandler{bus: msgBus, submitHandler: NewSubmitHandler(msgBus, nil, nil), chatTimeout: 120 * time.Second}
}

// SetChatProxyTimeout overrides the "chat" proxy's wait bound. Nil-guarded
// per the setter convention; non-positive values are ignored so the 120s
// default always survives a zero-value config field.
func (p *ProxyHandler) SetChatProxyTimeout(d time.Duration) {
	if p != nil && d > 0 {
		p.chatTimeout = d
	}
}

// SetSubmitHandler replaces the default submit handler (constructed with a
// nil registry by NewProxyHandler). The daemon calls this BEFORE
// RegisterProxyMethods so chat.submit picks up the shared turn registry for
// idempotent-retry dedupe. Nil-guarded per the setter convention.
func (p *ProxyHandler) SetSubmitHandler(h *SubmitHandler) {
	if p == nil {
		return
	}
	if h != nil {
		p.submitHandler = h
	}
}

// SetGroupsHandler wires the C5 membership mutation gate (agent-groups
// 03-mutation-gate). The daemon calls this BEFORE RegisterProxyMethods so
// the four groups.* methods register through the handler's nil-safe
// construction. Nil-guarded per the setter convention.
func (p *ProxyHandler) SetGroupsHandler(h *GroupsHandler) {
	if p == nil {
		return
	}
	if h != nil {
		p.groupsHandler = h
	}
}

// RegisterGroupsMethods registers the groups.* surface through the wired
// handler. Exposed so a daemon that does not use ProxyHandler registration
// (embedders) can still attach the gate. Nil-handler is a no-op.
func (p *ProxyHandler) RegisterGroupsMethods(server *Server) {
	if p == nil || p.groupsHandler == nil {
		return
	}
	p.groupsHandler.RegisterGroupsMethods(server)
}

// RegisterProxyMethods registers all proxy methods that forward to the bus.
func (p *ProxyHandler) RegisterProxyMethods(server *Server) {
	// Chat methods. The timeout must exceed the legacy sync wait's ceiling
	// (sync_wait_max + 15s margin, floor 120s) so waitForTaskCompletion's
	// graceful still-running reply lands before the proxy gives up — see
	// SetChatProxyTimeout, wired from orchestrator.sync_wait_max in the
	// daemon.
	server.RegisterHandler("chat", p.makeProxy("chat.request", "chat.response", p.chatTimeout))

	// Async chat submit (async-turn-migration leaf 02): fire-and-forget
	// submit that acks BEFORE any agent work. Direct handler, not a proxy —
	// it never waits on a response topic. The existing `chat` proxy above
	// is untouched.
	p.submitHandler.RegisterSubmitMethods(server)

	// Status methods
	server.RegisterHandler("status", p.makeProxy("status.request", "status.response", 10*time.Second))

	// Memory methods — memory.query, memory.recent, memory.export and
	// memory.vector.search are covered by direct handlers registered in
	// internal/daemon/memory_rpc.go (daemon.go) or live bus subscribers
	// (internal/memory/handler.go subscribes memory.query/memory.recent).
	// Dead proxies for memory.vector.stats and memory.export were removed:
	// nothing subscribed to "memory.result" for them, so calls timed out
	// instead of returning method-not-found. memory.vector.stats now has a
	// direct handler wrapping MemoryService.VectorStats.
	server.RegisterHandler("memory.query", p.makeProxy("memory.query", "memory.result", 30*time.Second))
	server.RegisterHandler("memory.recent", p.makeProxy("memory.recent", "memory.result", 10*time.Second))

	// Scheduler methods — the full scheduler surface (list_jobs, add_job,
	// status, etc.) is registered as direct Go handlers by
	// scheduler.RegisterRPCHandlers (internal/scheduler/rpc.go, daemon.go).
	// The dead scheduler.* proxies (list_jobs/add_job/schedule_agent_task)
	// were removed: they were fully shadowed by the direct handlers, and
	// schedule_agent_task additionally proxied to the WRONG request topic
	// (published "scheduler.add_job" on the bus, which has zero bus
	// subscribers) — any caller would have blocked 10s then timed out.
	// "scheduler.result" has no bus subscriber. If the schedule_agent_task
	// API name is wanted, register it as a direct alias for handler.AddJob
	// in internal/scheduler/rpc.go.

	// Config methods
	server.RegisterHandler("config.reload", p.makeFireAndForget("config.reload"))

	// Security methods — query_log/get_stats/record_override/approve_action
	// proxies were removed: no component subscribes to "security.result" (or
	// handles approve_action), so every call timed out for 10s and then
	// failed. security.Engine (the would-be backend) has no callers, so
	// there is nothing real to wire these to; delete them rather than leave
	// 10s-timeout traps. Direct check methods are registered by
	// SecurityHandler.RegisterSecurityMethods (internal/rpc/security.go).

	// Note: skills methods are NOT proxied here.
	// Direct RPC handlers are registered by RegisterSkillsHandlers (internal/rpc/skills.go)
	// in daemon.go when skills are enabled. When disabled, no handler is registered,
	// and the RPC server will return "method not found" instead of timing out.

	// Agent/Worker methods
	server.RegisterHandler("agent.workers.list", p.makeProxy("agent.workers.list", "agent.workers.result", 10*time.Second))

	// Session methods: the session handler answers on session.result and
	// marshals failures as an {"error": "..."} payload, so EVERY session.*
	// proxy uses sessionErrorProxy to promote that envelope to a Go error and
	// give RPC callers a real JSON-RPC error response (gh#539). sessions.designated
	// shares the same handler/response topic and gets the same treatment.
	server.RegisterHandler("session.create", p.sessionErrorProxy("session.create", "session.result", 10*time.Second))
	server.RegisterHandler("session.list", p.sessionErrorProxy("session.list", "session.result", 10*time.Second))
	server.RegisterHandler("session.get", p.sessionErrorProxy("session.get", "session.result", 10*time.Second))
	server.RegisterHandler("session.attach", p.sessionErrorProxy("session.attach", "session.result", 10*time.Second))
	server.RegisterHandler("session.detach", p.sessionErrorProxy("session.detach", "session.result", 10*time.Second))
	server.RegisterHandler("session.delete", p.sessionErrorProxy("session.delete", "session.result", 10*time.Second))
	server.RegisterHandler("session.messages.save", p.sessionErrorProxy("session.messages.save", "session.result", 10*time.Second))
	server.RegisterHandler("session.messages.get", p.sessionErrorProxy("session.messages.get", "session.result", 10*time.Second))
	server.RegisterHandler("session.update_description", p.sessionErrorProxy("session.update_description", "session.result", 10*time.Second))
	server.RegisterHandler("session.generate_description", p.sessionErrorProxy("session.generate_description", "session.result", 20*time.Second))
	server.RegisterHandler("sessions.designated", p.sessionErrorProxy("sessions.designated", "session.result", 10*time.Second))
	server.RegisterHandler("session.get_most_recent", p.sessionErrorProxy("session.get_most_recent", "session.result", 10*time.Second))
	server.RegisterHandler("session.stop", p.sessionErrorProxy("session.stop", "session.result", 10*time.Second))
	server.RegisterHandler("session.refresh_title", p.sessionErrorProxy("session.refresh_title", "session.result", 60*time.Second))
	server.RegisterHandler("session.set_nofence", p.sessionErrorProxy("session.set_nofence", "session.result", 10*time.Second))
	server.RegisterHandler("session.set_foreground", p.sessionErrorProxy("session.set_foreground", "session.result", 10*time.Second))
	server.RegisterHandler("session.set_last_user_message", p.sessionErrorProxy("session.set_last_user_message", "session.result", 10*time.Second))
	server.RegisterHandler("session.set_end_reason", p.sessionErrorProxy("session.set_end_reason", "session.result", 10*time.Second))
	server.RegisterHandler("session.get_child_tasks", p.sessionErrorProxy("session.get_child_tasks", "session.result", 10*time.Second))
	server.RegisterHandler("session.lineage", p.sessionErrorProxy("session.lineage", "session.result", 10*time.Second))
	server.RegisterHandler("session.export", p.sessionErrorProxy("session.export", "session.result", 30*time.Second))
	server.RegisterHandler("session.import", p.sessionErrorProxy("session.import", "session.result", 30*time.Second))
	server.RegisterHandler("session.verify", p.sessionErrorProxy("session.verify", "session.result", 10*time.Second))
	server.RegisterHandler("session.branch.navigate", p.sessionErrorProxy("session.branch.navigate", "session.result", 10*time.Second))
	server.RegisterHandler("session.branches.list", p.sessionErrorProxy("session.branches.list", "session.result", 10*time.Second))
	server.RegisterHandler("session.fork", p.sessionErrorProxy("session.fork", "session.result", 20*time.Second))
	server.RegisterHandler("session.tree.get", p.sessionErrorProxy("session.tree.get", "session.result", 10*time.Second))
	// Session collections (session-collections C4; promoted like every other
	// session.* proxy above).
	server.RegisterHandler("session.collection.list", p.sessionErrorProxy("session.collection.list", "session.result", 10*time.Second))
	server.RegisterHandler("session.collection.get", p.sessionErrorProxy("session.collection.get", "session.result", 10*time.Second))
	server.RegisterHandler("session.collection.create", p.sessionErrorProxy("session.collection.create", "session.result", 10*time.Second))
	server.RegisterHandler("session.collection.update", p.sessionErrorProxy("session.collection.update", "session.result", 10*time.Second))
	server.RegisterHandler("session.collection.delete", p.sessionErrorProxy("session.collection.delete", "session.result", 10*time.Second))
	server.RegisterHandler("session.collection.add_member", p.sessionErrorProxy("session.collection.add_member", "session.result", 10*time.Second))
	server.RegisterHandler("session.collection.remove_member", p.sessionErrorProxy("session.collection.remove_member", "session.result", 10*time.Second))

	// Task methods
	server.RegisterHandler("task.create", p.makeProxy("task.create", "task.result", 10*time.Second))
	server.RegisterHandler("task.get", p.makeProxy("task.get", "task.result", 10*time.Second))
	server.RegisterHandler("task.list", p.makeProxy("task.list", "task.result", 10*time.Second))
	server.RegisterHandler("task.list_extended", p.makeProxy("task.list_extended", "task.result", 10*time.Second))
	server.RegisterHandler("task.update", p.makeProxy("task.update", "task.result", 10*time.Second))
	server.RegisterHandler("task.cancel", p.makeProxy("task.cancel", "task.result", 10*time.Second))
	server.RegisterHandler("task.delete", p.makeProxy("task.delete", "task.result", 10*time.Second))
	server.RegisterHandler("task.link", p.makeProxy("task.link", "task.result", 10*time.Second))
	server.RegisterHandler("task.unlink", p.makeProxy("task.unlink", "task.result", 10*time.Second))
	server.RegisterHandler("task.steps", p.makeProxy("task.steps", "task.result", 10*time.Second))

	// Queue methods
	server.RegisterHandler("queue.enqueue", p.makeProxy("queue.enqueue", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.claim", p.makeProxy("queue.claim", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.complete", p.makeProxy("queue.complete", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.fail", p.makeProxy("queue.fail", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.retry", p.makeProxy("queue.retry", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.get", p.makeProxy("queue.get", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.list", p.makeProxy("queue.list", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.stats", p.makeProxy("queue.stats", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.recover", p.makeProxy("queue.recover", "queue.result", 30*time.Second))
	server.RegisterHandler("queue.dead_letter", p.makeProxy("queue.dead_letter", "queue.result", 10*time.Second))
	server.RegisterHandler("queue.dead_stats", p.makeProxy("queue.dead_stats", "queue.result", 10*time.Second))

	// Worker methods
	server.RegisterHandler("worker.add", p.makeProxy("worker.add", "worker.result", 10*time.Second))
	server.RegisterHandler("worker.remove", p.makeProxy("worker.remove", "worker.result", 10*time.Second))
	server.RegisterHandler("worker.list", p.makeProxy("worker.list", "worker.result", 10*time.Second))
	server.RegisterHandler("worker.stats", p.makeProxy("worker.stats", "worker.result", 10*time.Second))
	server.RegisterHandler("worker.scale", p.makeProxy("worker.scale", "worker.result", 10*time.Second))

	// Pipeline methods — the pipeline.status proxy was removed: nothing
	// subscribes to "pipeline.result" and no component handles the request,
	// so callers blocked 10s and then got a timeout error. The CLI learning
	// status command (cmd/meept/learning.go) reads local files directly and
	// never called this method. services.PipelineService.Status exists but is
	// not constructed anywhere, so there is nothing real to wire to.
	// Re-add only together with a real pipeline status backend.

	// Cache methods — direct handlers in internal/rpc/cache.go are
	// registered unconditionally in daemon.go (RegisterCacheMethods), so
	// these proxies were fully shadowed and unreachable. The dead proxy
	// registrations were removed; "cache.result" has no bus subscriber.
	// With the proxies gone a nil TokenCache yields "method not found"
	// from handleStats rather than a 10s timeout.

	// Self-improvement methods are registered as native Go handlers by
	// SelfImproveHandler (see selfimprove.go) because the Controller lives
	// inside the Go daemon and does not need a bus proxy round-trip.

	// Bus subscription methods for TUI event streaming
	server.RegisterHandler("bus.subscribe", p.handleBusSubscribe)
	server.RegisterHandler("bus.poll", p.handleBusPoll)
	server.RegisterHandler("bus.unsubscribe", p.handleBusUnsubscribe)
}

// sessionErrorProxy is makeProxy plus promotion of the session handler's
// error envelope: sendResponse marshals a failed session.* call as
// {"error": "..."} on session.result, which makeProxy would hand back as a
// successful result. Collection RPC callers (C4) expect a JSON-RPC error, so
// the envelope becomes a Go error here. Successful payloads pass through
// unchanged.
func (p *ProxyHandler) sessionErrorProxy(requestTopic, responseTopic string, timeout time.Duration) Handler {
	base := p.makeProxy(requestTopic, responseTopic, timeout)
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		result, err := base(ctx, params)
		if err != nil {
			return nil, err
		}
		if m, ok := result.(map[string]any); ok {
			if raw, has := m["error"]; has && raw != nil {
				return nil, fmt.Errorf("%v", raw)
			}
		}
		return result, nil
	}
}

// makeProxy creates a handler that forwards to requestTopic and waits on responseTopic.
func (p *ProxyHandler) makeProxy(requestTopic, responseTopic string, timeout time.Duration) Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		// Create request message
		msgID := id.Generate("proxy-")
		msg := &models.BusMessage{
			ID:      msgID,
			Type:    models.MessageTypeRequest,
			Topic:   requestTopic,
			Source:  "rpc.proxy",
			Payload: params,
			ReplyTo: responseTopic,
		}

		// Create response channel
		respChan := make(chan *models.BusMessage, 1)
		p.pending.Store(msgID, respChan)
		defer p.pending.Delete(msgID)

		// Subscribe to response topic
		sub := p.bus.Subscribe(msgID, responseTopic)
		defer p.bus.Unsubscribe(sub)

		// Done channel signals watcher goroutine to exit
		done := make(chan struct{})
		defer close(done)

		// Start goroutine to watch for responses
		// This goroutine is context-aware and will exit when:
		// 1. A matching response is received
		// 2. The subscription channel is closed
		// 3. The context is cancelled (client disconnected)
		// 4. The done channel is closed (function returns)
		go func() {
			for {
				select {
				case resp, ok := <-sub.Channel:
					if !ok {
						// Subscription channel closed
						return
					}
					if resp.ReplyTo == msgID {
						// FIX #0038: Validate response topic to prevent cross-talk
						if resp.Topic != "" && resp.Topic != responseTopic {
							slog.Debug("proxy: discarding response from wrong topic",
								"expected", responseTopic,
								"actual", resp.Topic,
								"msg_id", msgID,
							)
							continue
						}
						select {
						case respChan <- resp:
						default:
						}
						return
					}
				case <-ctx.Done():
					// Context cancelled (client disconnected)
					return
				case <-done:
					// Parent function returning
					return
				}
			}
		}()

		// Publish request
		p.bus.Publish(requestTopic, msg)

		// Wait for response
		timer := time.NewTimer(timeout)
		defer timer.Stop()

		select {
		case resp := <-respChan:
			var result any
			if err := json.Unmarshal(resp.Payload, &result); err != nil {
				return resp.Payload, nil // Return raw if can't unmarshal
			}
			return result, nil
		case <-timer.C:
			return nil, fmt.Errorf("timeout waiting for response on %s", responseTopic)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// isCriticalTopic returns true for topics whose messages must never be
// silently dropped due to a full subscriber buffer.
// C-09 FIX: security approvals and related events are routed via
// makeFireAndForget; without this guard they hit the non-blocking Publish
// path and are silently discarded when buffers fill.
func isCriticalTopic(topic string) bool {
	return strings.HasPrefix(topic, "security.") ||
		strings.HasPrefix(topic, "approval.")
}

// makeFireAndForget creates a handler that publishes to a topic without waiting.
// For security-critical topic prefixes (security.*, approval.*), it uses
// PublishBlocking to guarantee delivery even when subscriber buffers are full.
// C-09 FIX: previously all fire-and-forget calls used non-blocking Publish,
// causing security approval messages to be silently dropped on full buffers.
func (p *ProxyHandler) makeFireAndForget(topic string) Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		msg := &models.BusMessage{
			ID:      id.Generate("fire-"),
			Type:    models.MessageTypeEvent,
			Topic:   topic,
			Source:  "rpc.proxy",
			Payload: params,
		}
		// C-09 FIX: route critical topics through PublishBlocking so they
		// are not silently dropped when subscriber buffers are full.
		var delivered int
		if isCriticalTopic(topic) {
			delivered = p.bus.PublishBlocking(topic, msg)
		} else {
			delivered = p.bus.Publish(topic, msg)
		}
		status := "published"
		if delivered == 0 {
			status = "dropped"
		}
		return map[string]any{
			RPCKeyStatus: status,
			"topic":      topic,
			"delivered":  delivered,
		}, nil
	}
}

// handleBusSubscribe creates a subscription to one or more bus topics.
func (p *ProxyHandler) handleBusSubscribe(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		Topics []string `json:"topics"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	if len(req.Topics) == 0 {
		return nil, fmt.Errorf("no topics specified")
	}

	// Create subscription ID
	subID := id.Generate("sub-")

	// Extract the connection-scoped done channel injected by server.dispatch.
	// This allows us to create a subscription context that is cancelled when
	// the client disconnects, preventing subscription leaks (Bug C8).
	connDoneCh, _ := ctx.Value(connectionDoneKey{}).(<-chan struct{})

	subCtx, cancelFunc := context.WithCancel(context.Background())

	// Subscriptions must outlive the subscribe RPC that created them. When
	// the connection-done channel is available we watch ONLY that channel:
	// ctx (opCtx) is request-scoped and is cancelled the moment this handler
	// returns, so selecting on it here killed every subscription immediately
	// after bus.subscribe returned — bus.poll then found no subscription
	// ("subscription not found") and bench/TUI event traces stayed empty.
	// Without connDoneCh (direct proxy calls, not via server.dispatch) we
	// have no disconnect signal, so fall back to ctx.Done() as before.
	if connDoneCh != nil {
		go func() {
			<-connDoneCh
			cancelFunc()
		}()
	} else {
		go func() {
			<-ctx.Done()
			cancelFunc()
		}()
	}

	// Create internal subscription state
	sub := &busSubscription{
		ID:                subID,
		Topics:            req.Topics,
		Events:            make([]*busEventRecord, 0),
		MaxEvents:         100, // Keep last 100 progress events
		CriticalEvents:    make([]*busEventRecord, 0),
		MaxCriticalEvents: 256, // C6 critical ring: terminals exempt from progress trim
		TopicSubs:         make([]*bus.Subscriber, 0, len(req.Topics)),
		cancelFunc:        cancelFunc,
	}

	// Subscribe to all topics (using wildcard support)
	// We use a combined subscriber that receives all matching topics
	combinedTopic := "tui.sub." + subID
	subscriber := p.bus.Subscribe(subID, combinedTopic)
	sub.Subscriber = subscriber

	// Start goroutine to collect events from all topics
	// This goroutine monitors context cancellation for cleanup.
	// Note: handleBusUnsubscribe also performs synchronous cleanup, so this
	// goroutine acts as a fallback for client disconnects where the explicit
	// unsubscribe call is never made.
	go func() {
		// Wait for context cancellation (client disconnect)
		<-subCtx.Done()

		// Unsubscribe the combined subscriber (tui.sub.<subID>)
		if sub.Subscriber != nil {
			p.bus.Unsubscribe(sub.Subscriber)
			sub.Subscriber = nil
		}

		// Unsubscribe all topic subscriptions
		sub.mu.Lock()
		for _, ts := range sub.TopicSubs {
			p.bus.Unsubscribe(ts)
		}
		sub.TopicSubs = nil
		sub.mu.Unlock()

		// Unsubscribe the combined subscriber (tui.sub.X) as well so it
		// doesn't leak on the bus when the client disconnects without
		// calling bus.unsubscribe. handleBusUnsubscribe already does
		// this explicitly on the synchronous path; this covers the
		// async disconnect path.
		if sub.Subscriber != nil {
			p.bus.Unsubscribe(sub.Subscriber)
			sub.Subscriber = nil
		}

		// Remove from subscriptions map
		p.subscriptions.Delete(subID)
		slog.Debug("Cleaned up subscription on context cancellation", "subscription_id", subID)
	}()

	// Start collector goroutines for each topic
	// C6 channel sizing: the per-topic collector channel is sized ABOVE
	// the combined ring capacity (MaxEvents 100 + MaxCriticalEvents 256)
	// so a flood like the observed defect (300 progress events + one
	// terminal) lands in the caller's bounded rings - where the
	// drop-oldest trim counts it in `dropped` - instead of overflowing a
	// default-capacity (100) bus channel and starving seq assignment.
	// Drops on this channel are still counted (Subscriber.DroppedCount)
	// and surface in bus.poll, so the buffered+dropped==published
	// identity holds at ANY flood size; the sizing just moves ordinary
	// floods into the precisely-accounted ring path.
	collectorCap := sub.MaxEvents + sub.MaxCriticalEvents + collectorChannelSlack
	for _, topic := range req.Topics {
		slog.Debug("Creating bus subscription for TUI", "subscription_id", subID, "topic", topic)
		topicSub := p.bus.SubscribeWithBuffer(subID+"-"+topic, topic, collectorCap)

		sub.mu.Lock()
		sub.TopicSubs = append(sub.TopicSubs, topicSub)
		sub.mu.Unlock()

		go func(ts *bus.Subscriber, topicName string) {
			slog.Debug("Started event collector for topic", "topic", topicName)
			for {
				select {
				case <-subCtx.Done():
					slog.Debug("Event collector stopped by context", "topic", topicName)
					return
				case msg, ok := <-ts.Channel:
					if !ok {
						slog.Debug("Event collector stopped for topic", "topic", topicName)
						return
					}
					slog.Debug("TUI subscription received event",
						"subscription_id", subID,
						"subscribed_topic", topicName,
						"msg_topic", msg.Topic,
						"msg_source", msg.Source,
					)
					// Parse the payload OUTSIDE sub.mu: json.Unmarshal is
					// the slow part of record construction and the poll
					// path holds the same mutex — holding it here stalls
					// polls and backs up the subscriber channel, which
					// turns load into silent bus-level drops.
					var payload any
					if msg.Payload != nil {
						var decoded any
						if err := json.Unmarshal(msg.Payload, &decoded); err == nil {
							payload = decoded
						}
					}
					event := &busEventRecord{
						Topic:     msg.Topic,
						Type:      string(msg.Type),
						Source:    msg.Source,
						Timestamp: time.Now(),
						Payload:   payload,
					}
					sub.mu.Lock()
					// Monotonic per-subscription sequence: the poll cursor
					// (since_seq/next_seq) never skips a buffered event the
					// way a wall-clock client cursor can. ONE counter feeds
					// both rings (C6) so merged poll pages stay strictly
					// seq-increasing and records keep their assignment seq.
					sub.nextSeq++
					event.Seq = sub.nextSeq
					if bus.IsCriticalTopic(msg.Topic) {
						// C6 critical ring: terminal events are exempt
						// from the progress drop-oldest trim. Bounded at
						// MaxCriticalEvents; overflow trims drop-oldest
						// within the ring and is counted separately.
						sub.CriticalEvents = append(sub.CriticalEvents, event)
						if over := len(sub.CriticalEvents) - sub.MaxCriticalEvents; over > 0 {
							sub.CriticalEvents = sub.CriticalEvents[over:]
							sub.criticalTrimmed += int64(over)
						}
					} else {
						sub.Events = append(sub.Events, event)
						// Trim to max size -- drop-oldest. Count only records
						// the client has NOT already polled; a delivered
						// record evicted from the ring is not a drop.
						if over := len(sub.Events) - sub.MaxEvents; over > 0 {
							lost := 0
							for _, ev := range sub.Events[:over] {
								if ev.Seq > sub.polledSeq {
									lost++
								}
							}
							sub.Events = sub.Events[over:]
							sub.trimmed += int64(lost)
						}
					}
					slog.Debug("Added event to subscription buffer",
						"subscription_id", subID,
						"event_count", len(sub.Events)+len(sub.CriticalEvents),
						"seq", event.Seq,
					)
					sub.mu.Unlock()
				}
			}
		}(topicSub, topic)
	}

	p.subscriptions.Store(subID, sub)

	slog.Info("Created TUI event subscription",
		"subscription_id", subID,
		"topics", req.Topics,
	)

	return map[string]any{
		"subscription_id": subID,
		"topics":          req.Topics,
	}, nil
}

// handleBusPoll returns events since the last poll.
//
// Cursor semantics: the request may carry `since_seq` (the `next_seq` value
// from a previous poll response). Seq-cursor filtering compares per-record
// sequence numbers and can NEVER skip an unread buffered event; the legacy
// `since` RFC3339 wall-clock filter is kept for old clients but is lossy
// under load — a client-side time.Now() cursor recorded after a poll
// response lands strictly after events that were buffered between the
// server's snapshot and the cursor assignment, and the strict
// Timestamp.After comparison then excluded them forever (the observed
// "success with empty buffers" drop). The response always carries
// `next_seq` (the cursor to echo back) and `dropped` (records lost to
// buffer overflow or full collector channels — never silent).
func (p *ProxyHandler) handleBusPoll(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SubscriptionID string `json:"subscription_id"`
		Since          string `json:"since"`     // RFC3339 timestamp (legacy cursor)
		SinceSeq       int64  `json:"since_seq"` // monotonic seq cursor (preferred)
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	subVal, ok := p.subscriptions.Load(req.SubscriptionID)
	if !ok {
		slog.Debug("Poll for unknown subscription", "subscription_id", req.SubscriptionID)
		return nil, fmt.Errorf("subscription not found: %s", req.SubscriptionID)
	}

	sub := subVal.(*busSubscription)

	// Parse since timestamp (legacy cursor)
	var since time.Time
	if req.Since != "" {
		var err error
		since, err = time.Parse(time.RFC3339Nano, req.Since)
		if err != nil {
			since = time.Time{} // Return all events if parsing fails
		}
	}

	// Collect events + drop accounting under one lock snapshot.
	sub.mu.Lock()
	defer sub.mu.Unlock()

	useSeq := req.SinceSeq > 0
	// C6: merge the progress ring and the critical ring into ONE poll
	// page ordered by the shared assignment seq. Both rings draw from the
	// same nextSeq counter, so the merged page is strictly seq-increasing
	// and each record keeps its original seq (the terminal buffered first
	// stays seq 1 even after a progress flood trims the progress ring).
	merged := make([]*busEventRecord, 0, len(sub.Events)+len(sub.CriticalEvents))
	merged = append(merged, sub.Events...)
	merged = append(merged, sub.CriticalEvents...)
	sort.Slice(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	events := make([]*busEventRecord, 0)
	for _, e := range merged {
		if useSeq {
			if e.Seq > req.SinceSeq {
				events = append(events, e)
			}
		} else if e.Timestamp.After(since) {
			events = append(events, e)
		}
	}

	// Advance the consumed cursor to the highest seq this poll actually
	// returns, in BOTH cursor modes. Only the seq cursor has
	// consumed-once semantics for the RESPONSE filter, but polledSeq
	// feeds the drop-accounting filter (collector trim), and a record
	// delivered by a legacy since=0 first poll is just as consumed as
	// one delivered by a seq poll. Gating this on useSeq made the first
	// (cursor 0 -> legacy path) page's 100 delivered records count as
	// drops when later trimmed: delivered=200 + dropped=400 for 500
	// published, the exact CI race-tier failure of
	// TestBusPollStressFastProducerSlowPoller on 1be09f21 (twice,
	// identical numbers).
	for _, e := range events {
		if e.Seq > sub.polledSeq {
			sub.polledSeq = e.Seq
		}
	}

	// Dropped = records trimmed from the progress ring that the client
	// never consumed + bus-level drops from a full collector channel.
	// A trimmed record with Seq <= polledSeq was already delivered and
	// is NOT a drop — counting it here double-counts it and breaks the
	// delivered+dropped==published identity under a slow poller.
	dropped := sub.trimmed + sub.criticalTrimmed
	for _, ts := range sub.TopicSubs {
		dropped += ts.DroppedCount()
	}

	if len(events) > 0 || dropped > 0 {
		slog.Debug("Poll returning events",
			"subscription_id", req.SubscriptionID,
			"total_buffered", len(sub.Events),
			"events_returned", len(events),
			"cursor", req.SinceSeq,
			"next_seq", sub.nextSeq,
			"dropped", dropped,
		)
	}

	return map[string]any{
		"events":   events,
		"next_seq": sub.nextSeq,
		"dropped":  dropped,
	}, nil
}

// handleBusUnsubscribe removes a subscription.
func (p *ProxyHandler) handleBusUnsubscribe(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SubscriptionID string `json:"subscription_id"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	subVal, ok := p.subscriptions.Load(req.SubscriptionID)
	if !ok {
		return nil, fmt.Errorf("subscription not found: %s", req.SubscriptionID)
	}

	sub := subVal.(*busSubscription)

	// Cancel the context to trigger cleanup of goroutines.
	if sub.cancelFunc != nil {
		sub.cancelFunc()
	}

	// Unsubscribe the combined subscriber
	if sub.Subscriber != nil {
		p.bus.Unsubscribe(sub.Subscriber)
	}

	// Synchronously remove topic subscriptions and delete from the map
	// so that after this call returns, the subscription is fully gone.
	sub.mu.Lock()
	for _, ts := range sub.TopicSubs {
		p.bus.Unsubscribe(ts)
	}
	sub.TopicSubs = nil
	sub.mu.Unlock()

	p.subscriptions.Delete(req.SubscriptionID)

	return map[string]any{
		RPCKeyStatus: "unsubscribed",
	}, nil
}
