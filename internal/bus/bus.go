// Package bus provides a channel-based pub/sub message bus.
package bus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/pkg/models"
)

// ErrBusClosed is returned by the blocking publish paths when the bus has
// been shut down: a critical event can never be delivered after Close, and
// the caller must terminalize honestly instead of hanging on the 5s bound.
var ErrBusClosed = errors.New("bus: message bus closed")

// Agent lifecycle event topics.
const (
	EventAgentStarted   = "agent.lifecycle.started"
	EventAgentEnded     = "agent.lifecycle.ended"
	EventAgentIteration = "agent.iteration.completed"

	// EventAgentStateChanged is published when an agent transitions between
	// formal states (see internal/agent/agent_state.go). Payload is
	// agent.StateTransition.
	EventAgentStateChanged = "agent.state.changed"
)

// Session lifecycle event topics.
const (
	EventSessionStart = "session.lifecycle.start"
	EventSessionEnd   = "session.lifecycle.end"
)

// Queue event topics.
const (
	EventQueueSteerAdded       = "agent.queue.steer.added"
	EventQueueFollowUpAdded    = "agent.queue.followup.added"
	EventQueueSteerInjected    = "agent.queue.steer.injected"
	EventQueueFollowUpInjected = "agent.queue.followup.injected"
	EventQueueFollowUpRestored = "agent.queue.followup.restored"
	EventQueuePersisted        = "agent.queue.persisted"
	EventQueueStatus           = "agent.queue.status"
)

// Subscriber represents a channel that receives messages.
type Subscriber struct {
	ID      string
	Topic   string
	Channel chan *models.BusMessage

	// dropped counts messages this subscriber lost because Channel was
	// full at publish time on the non-blocking publish path (both direct
	// and wildcard delivery). Explicit drop accounting: Publish already
	// logs the drop at WARN, and this counter lets poll consumers surface
	// the loss in-band instead of leaving it silent in the log stream.
	dropped atomic.Int64
}

// DroppedCount returns the number of messages dropped for this subscriber
// because its channel was full at publish time. Nil-safe (a nil Subscriber
// has dropped nothing).
func (s *Subscriber) DroppedCount() int64 {
	if s == nil {
		return 0
	}
	return s.dropped.Load()
}

// SubMetadata tracks subscription metadata for debugging dead subscriptions.
type SubMetadata struct {
	Topic     string
	CreatedAt time.Time
	Caller    string // runtime.Caller(2) - where Subscribe was called
}

// MessageBus implements a channel-based publish/subscribe message bus.
type MessageBus struct {
	mu           sync.RWMutex
	subscribers  map[string][]*Subscriber
	bufferSize   int
	closed       bool
	logger       *slog.Logger
	messagesSent atomic.Int64

	// Subscription tracking for debugging dead subscriptions (Phase 1)
	subMeta map[string]SubMetadata // key = channel address (%p format)

	// turnOutbox retains C6 critical terminal outcomes for lost-event
	// recovery (W25). Lazily created on first critical publish; the
	// turn.result query RPC (01-safety/05 T5) reads it via TurnOutbox().
	outboxMu   sync.Mutex
	turnOutbox *TurnOutbox
}

// panicOnUndrainedSubscription enables error-level logging mode for tests.
// When true, Publish() will log at Error level if called on a topic with no subscribers.
var panicOnUndrainedSubscription = false

// SetPanicOnUndrainedSubscription enables/disables error-level logging mode for testing.
// When enabled, Publish() logs at Error level if no subscribers exist for the topic.
func SetPanicOnUndrainedSubscription(enabled bool) {
	panicOnUndrainedSubscription = enabled
}

// Config holds MessageBus configuration.
type Config struct {
	BufferSize int
}

// DefaultConfig returns the default configuration.
func DefaultConfig() *Config {
	return &Config{
		BufferSize: 100,
	}
}

// New creates a new MessageBus.
func New(cfg *Config, logger *slog.Logger) *MessageBus {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &MessageBus{
		subscribers: make(map[string][]*Subscriber),
		bufferSize:  cfg.BufferSize,
		logger:      logger,
		subMeta:     make(map[string]SubMetadata),
	}
}

// Publish sends a message to all subscribers of the topic.
// It also publishes to wildcard subscribers (e.g., "agent.*" matches "agent.status").
// A nil msg is silently dropped to protect subscriber goroutines from
// nil-pointer dereferences when reading the message.
func (b *MessageBus) Publish(topic string, msg *models.BusMessage) int {
	return b.publish(topic, msg, false, false)
}

// PublishBlocking sends a message to all subscribers, blocking until the
// message is enqueued in every subscriber's channel or a 5-second timeout
// elapses. Use this for security-critical events where message drops are
// unacceptable (e.g., approval requests). Returns the number of subscribers
// the message was delivered to.
func (b *MessageBus) PublishBlocking(topic string, msg *models.BusMessage) int {
	n, err := b.PublishBlockingErr(topic, msg)
	if err != nil {
		b.logger.Error("bus: blocking publish failed", "topic", topic, "error", err)
	}
	return n
}

// PublishBlockingErr is PublishBlocking with an explicit error result for
// the C6 critical-delivery path: it returns ErrBusClosed when the bus is
// shut down (before or during the bounded wait) so producers can
// terminalize honestly instead of reporting a silent zero delivery.
// Per-subscriber timeouts still log at Error and simply do not count as
// delivered; the bounded-wait contract (5s per subscriber) is unchanged.
func (b *MessageBus) PublishBlockingErr(topic string, msg *models.BusMessage) (int, error) {
	return b.publishErr(topic, msg, false, true)
}

// PublishExternalOnly is like Publish but marks the "no subscribers" debug log
// as an external-only topic. Use this for fire-and-forget event topics that are
// informational and expected to have no subscriber when no TUI/MCP client is
// connected (e.g., worker.*, chat.message.received).
// The panicOnUndrainedSubscription behavior is unchanged — it now logs at
// Error level instead of panicking, so tests still catch missing wiring.
func (b *MessageBus) PublishExternalOnly(topic string, msg *models.BusMessage) int {
	return b.publish(topic, msg, true, false)
}

// publish is the shared core for Publish, PublishBlocking, and PublishExternalOnly.
// A publish with no subscribers is normal for fire-and-forget informational
// events, so it logs at DEBUG; externalOnly only marks the log line as
// an external-only topic. When blocking is true, sends to subscriber channels
// use a 5-second timeout instead of non-blocking select-default.
//
// M7 (bughunt 2026-09-04): PublishBlocking's contract is "security-critical,
// drops unacceptable" (approval requests) — a no-subscriber publish there is
// a DROPPED event, not a boring one, so it logs at WARN to keep the loss
// visible (the demote in d48d89b7 silenced it along with the informational
// paths).
func (b *MessageBus) publish(topic string, msg *models.BusMessage, externalOnly, blocking bool) int {
	n, err := b.publishErr(topic, msg, externalOnly, blocking)
	if err != nil {
		b.logger.Error("bus: publish failed", "topic", topic, "error", err)
	}
	return n
}

// publishErr is publish with an explicit error result: a blocking publish
// onto a closed bus returns ErrBusClosed (C6 honest terminalization) rather
// than a silent zero delivery.
func (b *MessageBus) publishErr(topic string, msg *models.BusMessage, externalOnly, blocking bool) (int, error) {
	if msg == nil {
		return 0, nil
	}

	b.mu.RLock()
	subs := b.subscribers[topic]

	// Check for zero subscribers - informational (Debug) for fire-and-forget
	// publish; Error only when panic mode is enabled so tests catch missing
	// wiring; WARN for blocking publishes (a dropped security-critical event).
	if len(subs) == 0 {
		// Check wildcard subscribers too
		hasWildcardSubs := false
		for pattern, subList := range b.subscribers {
			if pattern != topic && matchWildcard(pattern, topic) {
				if len(subList) > 0 {
					hasWildcardSubs = true
					break
				}
			}
		}

		if !hasWildcardSubs {
			b.mu.RUnlock()
			switch {
			case blocking:
				b.logger.Warn("bus: PublishBlocking with no subscribers — event dropped",
					"topic", topic,
					"source", msg.Source,
					"msg_id", msg.ID,
				)
			case externalOnly:
				b.logger.Debug("bus: Publish with no subscribers (external-only topic)",
					"topic", topic,
					"source", msg.Source,
					"msg_id", msg.ID,
				)
			default:
				b.logger.Debug("bus: Publish with no subscribers",
					"topic", topic,
					"source", msg.Source,
					"msg_id", msg.ID,
				)
			}
			if panicOnUndrainedSubscription {
				b.logger.Error("bus: Publish with no subscribers (panic mode enabled)",
					"topic", topic,
					"source", msg.Source,
					"msg_id", msg.ID,
				)
			}
			return 0, nil
		}
	}

	// Check for near-full subscriber buffers (early warning)
	for _, sub := range subs {
		if cap(sub.Channel) > 0 && len(sub.Channel) > cap(sub.Channel)*9/10 {
			utilization := float64(len(sub.Channel)) / float64(cap(sub.Channel))
			b.logger.Warn("bus: subscriber buffer near full",
				"topic", topic,
				"subscriber", sub.ID,
				"utilization", utilization,
			)
		}
	}

	b.mu.RUnlock()

	b.mu.RLock()
	defer b.mu.RUnlock()

	if b.closed {
		if blocking {
			return 0, ErrBusClosed
		}
		return 0, nil
	}

	msg.Topic = topic
	delivered := 0
	b.messagesSent.Add(1)

	// C6 publish-side capture: retain critical terminals for lost-event
	// recovery BEFORE delivery attempts, so a full-buffer timeout or a
	// subscriber-less publish still leaves a recoverable outcome.
	b.captureTerminalOutbox(topic, msg)

	// Direct topic subscribers
	for _, sub := range b.subscribers[topic] {
		if blocking {
			select {
			case sub.Channel <- msg:
				delivered++
			case <-time.After(5 * time.Second):
				b.logger.Error("bus: blocking publish timed out (buffer full)",
					"topic", topic,
					"subscriber", sub.ID,
				)
			}
		} else {
			select {
			case sub.Channel <- msg:
				delivered++
			default:
				sub.dropped.Add(1) // drop accounting: surface via Subscriber.DroppedCount
				b.logger.Warn("bus: dropped message (buffer full)",
					"topic", topic,
					"subscriber", sub.ID,
					"total_dropped", sub.DroppedCount(),
				)
			}
		}
	}

	// Wildcard subscribers (e.g., "agent.*")
	for pattern, subs := range b.subscribers {
		if pattern != topic && matchWildcard(pattern, topic) {
			for _, sub := range subs {
				if blocking {
					select {
					case sub.Channel <- msg:
						delivered++
					case <-time.After(5 * time.Second):
						b.logger.Error("bus: blocking publish timed out (buffer full)",
							"topic", topic,
							"subscriber", sub.ID,
						)
					}
				} else {
					select {
					case sub.Channel <- msg:
						delivered++
					default:
						sub.dropped.Add(1) // drop accounting: surface via Subscriber.DroppedCount
						b.logger.Warn("bus: dropped message (buffer full)",
							"topic", topic,
							"subscriber", sub.ID,
							"total_dropped", sub.DroppedCount(),
						)
					}
				}
			}
		}
	}

	return delivered, nil
}

// Subscribe creates a subscription to a topic.
// The topic can contain wildcards: "agent.*" matches "agent.status", "agent.error".
func (b *MessageBus) Subscribe(id, topic string) *Subscriber {
	return b.subscribeWithBuffer(id, topic, b.bufferSize, 3)
}

// SubscribeWithBuffer creates a subscription with an explicit channel
// capacity, overriding the bus-wide default BufferSize (bufferSize <= 0
// falls back to the default). Callers whose consumers drain slower than
// burst producers - e.g. the rpc poll collectors, C6 - size their own
// channel so a flood lands in the caller's bounded ring and its explicit
// drop accounting instead of silently overflowing a default-capacity
// channel on the bus side.
func (b *MessageBus) SubscribeWithBuffer(id, topic string, bufferSize int) *Subscriber {
	if bufferSize <= 0 {
		bufferSize = b.bufferSize
	}
	return b.subscribeWithBuffer(id, topic, bufferSize, 3)
}

func (b *MessageBus) subscribeWithBuffer(id, topic string, bufferSize, callerDepth int) *Subscriber {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		// Return a subscriber with a closed channel so callers' defer Unsubscribe works.
		sub := &Subscriber{ID: id, Topic: topic, Channel: make(chan *models.BusMessage, 1)}
		close(sub.Channel)
		return sub
	}

	sub := &Subscriber{
		ID:      id,
		Topic:   topic,
		Channel: make(chan *models.BusMessage, bufferSize),
	}

	b.subscribers[topic] = append(b.subscribers[topic], sub)

	// Track subscription metadata for debugging
	chAddr := fmt.Sprintf("%p", sub.Channel)
	b.subMeta[chAddr] = SubMetadata{
		Topic:     topic,
		CreatedAt: time.Now(),
		Caller:    callerName(callerDepth),
	}

	b.logger.Debug("bus: new subscriber", "id", id, "topic", topic)
	return sub
}

// callerName returns the function name from runtime.Caller at the given depth.
func callerName(depth int) string {
	pc, _, _, ok := runtime.Caller(depth)
	if !ok {
		return "unknown"
	}
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		return "unknown"
	}
	return fn.Name()
}

// Unsubscribe removes a subscription (package-level form: the G5 gate and
// other test/e2e callers hold the bus as a value; nil-safe).
func Unsubscribe(b *MessageBus, sub *Subscriber) {
	if b == nil || sub == nil {
		return
	}
	b.Unsubscribe(sub)
}

// Unsubscribe removes a subscription.
func (b *MessageBus) Unsubscribe(sub *Subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()

	subs := b.subscribers[sub.Topic]
	for i, s := range subs {
		if s.ID == sub.ID {
			b.subscribers[sub.Topic] = append(subs[:i], subs[i+1:]...)

			// Clean up subscription metadata
			chAddr := fmt.Sprintf("%p", sub.Channel)
			delete(b.subMeta, chAddr)

			close(sub.Channel)
			b.logger.Debug("bus: unsubscribed", "id", sub.ID, "topic", sub.Topic)
			return
		}
	}
}

// Request sends a message and waits for a reply.
func (b *MessageBus) Request(ctx context.Context, topic string, msg *models.BusMessage) (*models.BusMessage, error) {
	// Create a reply channel
	replyTopic := "reply." + msg.ID
	replySub := b.Subscribe(msg.ID, replyTopic)
	defer b.Unsubscribe(replySub)

	msg.ReplyTo = replyTopic
	b.Publish(topic, msg)

	select {
	case reply := <-replySub.Channel:
		return reply, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Close shuts down the message bus and closes all subscriber channels.
func (b *MessageBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return
	}
	b.closed = true

	for _, subs := range b.subscribers {
		for _, sub := range subs {
			close(sub.Channel)
		}
	}
	b.subscribers = nil
	b.logger.Info("bus: closed")
}

// Stats returns current bus statistics.
func (b *MessageBus) Stats() map[string]int {
	b.mu.RLock()
	defer b.mu.RUnlock()

	stats := make(map[string]int)
	total := 0
	queued := 0
	for topic, subs := range b.subscribers {
		stats[topic] = len(subs)
		total += len(subs)
		for _, sub := range subs {
			queued += len(sub.Channel)
		}
	}
	stats["_total"] = total
	stats["_messages_sent"] = int(b.messagesSent.Load())
	stats["_queued"] = queued
	return stats
}

// HasSubscribers reports whether any subscriber (direct or wildcard) is
// registered for the given topic. Use this to skip expensive publishes when
// nobody is listening (e.g., SSE heartbeats in non-streaming mode).
func (b *MessageBus) HasSubscribers(topic string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if len(b.subscribers[topic]) > 0 {
		return true
	}
	for pattern, subs := range b.subscribers {
		if pattern != topic && len(subs) > 0 && matchWildcard(pattern, topic) {
			return true
		}
	}
	return false
}

// MatchWildcard is the exported form of the bus's topic matcher. The TUI's
// topic-overlap guard previously tested a hand-rolled MIRROR of this function,
// so a semantics change here left the guard green while the daemon
// double-delivered (bughunt LOW); consumers must test against this.
func MatchWildcard(pattern, topic string) bool {
	return matchWildcard(pattern, topic)
}

// matchWildcard checks if a pattern matches a topic.
// Pattern "agent.*" matches "agent.status" but not "agent.sub.topic".
func matchWildcard(pattern, topic string) bool {
	if !strings.Contains(pattern, "*") {
		return pattern == topic
	}

	parts := strings.Split(pattern, ".")
	topicParts := strings.Split(topic, ".")

	if len(parts) != len(topicParts) {
		return false
	}

	for i, part := range parts {
		if part != "*" && part != topicParts[i] {
			return false
		}
	}
	return true
}
