package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// ChatService handles chat operations.
type ChatService struct {
	bus           *bus.MessageBus
	agentRegistry *agent.AgentRegistry
	sessionStore  session.Store
	logger        *slog.Logger
	timeout       time.Duration
}

// ChatRequest contains chat input.
type ChatRequest struct {
	Message        string            `json:"message"`
	Parts          []llm.ContentPart `json:"parts,omitempty"`
	ConversationID string            `json:"conversation_id"`
	AgentID        string            `json:"agent_id,omitempty"`
	// Model optionally names the model that serves THIS turn: a
	// "provider/model-id" ref or a models.json5 alias name. It rides the
	// chat.request payload into the agent loop's one-shot model-override
	// seam (the same precedence slot as a parsed user directive:
	// request model / user directive > alias resolution > default) and is
	// consumed by the turn that carries it — it never persists into the
	// config. Empty = turn uses the alias/default chain unchanged.
	Model string `json:"model,omitempty"`
}

// ChatSubmitRequest is the POST /api/v1/chat/submit body (async-turn
// migration leaf 04). JSON keys match agent.ChatRequest's wire shape so the
// HTTP body passes through the shared chat.submit ack function unchanged;
// Parts stay raw JSON because the http package passes them opaquely.
type ChatSubmitRequest struct {
	Message        string            `json:"message"`
	SessionID      string            `json:"session_id,omitempty"`
	ConversationID string            `json:"conversation_id,omitempty"`
	AgentID        string            `json:"agent_id,omitempty"`
	SourceClient   string            `json:"source_client,omitempty"`
	Parts          []json.RawMessage `json:"parts,omitempty"`
	Model          string            `json:"model,omitempty"`
	TurnID         string            `json:"turn_id,omitempty"`
}

// ChatResponse contains chat output.
type ChatResponse struct {
	Reply      string `json:"reply"`
	Model      string `json:"model,omitempty"`
	TokensUsed int    `json:"tokens_used,omitempty"`
	Error      string `json:"error,omitempty"`
}

// NewChatService creates a chat service.
func NewChatService(msgBus *bus.MessageBus, agentReg *agent.AgentRegistry, logger *slog.Logger, opts ...ChatServiceOption) *ChatService {
	if logger == nil {
		logger = slog.Default()
	}
	s := &ChatService{
		bus:           msgBus,
		agentRegistry: agentReg,
		logger:        logger,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ChatServiceOption configures a ChatService.
type ChatServiceOption func(*ChatService)

// WithSessionStore sets the session store for conversation ID resolution.
func WithSessionStore(store session.Store) ChatServiceOption {
	return func(s *ChatService) {
		s.sessionStore = store
	}
}

// WithChatTimeout sets the response wait timeout for chat requests.
// If d is zero or negative, the default (2 minutes) is used.
func WithChatTimeout(d time.Duration) ChatServiceOption {
	return func(s *ChatService) {
		if d > 0 {
			s.timeout = d
		}
	}
}

// Chat sends a message and waits for a response.
func (s *ChatService) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	if s.bus == nil {
		return nil, wrapError("chat", "Chat", ErrUnavailable)
	}
	if req.Message == "" {
		return nil, wrapError("chat", "Chat", ErrInvalidInput)
	}
	if req.ConversationID == "" {
		return nil, wrapError("chat", "Chat", ErrInvalidInput)
	}

	conversationID := req.ConversationID

	// The Flutter client sends the session's primary ID (e.g.
	// "session-abc123") in the conversation_id field. Resolve it to
	// the session's internal conversation ID (e.g. "conv-xyz789") so
	// that agent-side persistence writes to the correct session.
	//
	// NOTE: Get() searches by primary key (session ID), which is what
	// the client actually sends despite the field being named
	// "conversation_id". This works by accident — the field name is
	// misleading. GetByConversationID is tried as a fallback for
	// clients that may send the actual conversation ID instead.
	if s.sessionStore != nil {
		if sess := s.sessionStore.Get(req.ConversationID); sess != nil && sess.ConversationID != "" {
			conversationID = sess.ConversationID
			s.logger.Debug("resolved conversation_id from session store",
				"session_id", req.ConversationID,
				"conversation_id", conversationID,
			)
		} else if sess := s.sessionStore.GetByConversationID(req.ConversationID); sess != nil && sess.ConversationID != "" {
			// Fallback: client may have sent the actual conversation ID
			// rather than the session primary key.
			conversationID = sess.ConversationID
			s.logger.Debug("resolved conversation_id via GetByConversationID fallback",
				"input", req.ConversationID,
				"conversation_id", conversationID,
			)
		}
	}

	// Create request message
	// Log agent ID if provided by client
	if req.AgentID != "" {
		s.logger.Info("Chat request with agent override", "agent_id", req.AgentID, "conversation_id", conversationID)
	}

	msgID := id.Generate("svc-chat-")
	payload := map[string]any{
		"message":         req.Message,
		"conversation_id": conversationID,
		"session_id":      req.ConversationID, // original session ID for persistence
		"agent_id":        req.AgentID,
	}
	if req.Model != "" {
		payload["model"] = req.Model
	}
	if len(req.Parts) > 0 {
		payload["parts"] = req.Parts
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		// Marshal failures on a simple map literal are extremely unlikely,
		// but if it happens, fail loudly rather than publishing an empty
		// payload that hangs the request until the 2-minute timeout.
		return nil, wrapError("chat", "Chat", fmt.Errorf("marshal chat payload: %w", err))
	}
	msg := &models.BusMessage{
		ID:      msgID,
		Type:    models.MessageTypeRequest,
		Topic:   "chat.request",
		Source:  "svc.chat",
		Payload: payloadBytes,
		ReplyTo: "chat.response",
	}

	// Create response channel
	respChan := make(chan *models.BusMessage, 1)
	// FIX: subscribe to the same topic the ChatHandler publishes on
	replyTopic := "chat.response"
	sub := s.bus.Subscribe(msgID, replyTopic)
	defer s.bus.Unsubscribe(sub)

	// Watch for responses (context-aware, with deterministic cleanup)
	watcherCtx, cancelWatcher := context.WithCancel(ctx)
	var watcherWG sync.WaitGroup

	watcherWG.Go(func() {
		for {
			select {
			case resp, ok := <-sub.Channel:
				if !ok {
					return
				}
				if resp.ReplyTo == msgID {
					select {
					case respChan <- resp:
					default:
					}
					return
				}
			case <-watcherCtx.Done():
				return
			}
		}
	})

	// Ensure the watcher goroutine exits before we return.
	defer func() {
		cancelWatcher()
		watcherWG.Wait()
	}()

	// Publish request
	s.bus.Publish("chat.request", msg)

	// Start heartbeat goroutine: publishes periodic chat.progress events
	// so SSE clients know the request is still being processed.
	heartbeatCtx, cancelHeartbeat := context.WithCancel(ctx)
	var heartbeatWG sync.WaitGroup
	heartbeatWG.Add(1)
	startTime := time.Now()
	go func() {
		defer heartbeatWG.Done()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				// Skip the publish entirely when no SSE client is
				// subscribed to chat.progress. In the common
				// blocking-POST path this avoids a wasted bus
				// publish (and WARN log) every 5 seconds.
				if !s.bus.HasSubscribers("chat.progress") {
					continue
				}
				elapsed := time.Since(startTime).Milliseconds()
				hbPayload, _ := json.Marshal(map[string]any{
					"request_id": msgID,
					"status":     "processing",
					"elapsed_ms": elapsed,
				})
				hbMsg := &models.BusMessage{
					ID:        id.Generate("hb-"),
					Type:      models.MessageTypeEvent,
					Topic:     "chat.progress",
					Source:    "svc.chat",
					Timestamp: time.Now().UTC(),
					Payload:   hbPayload,
					ReplyTo:   msgID,
				}
				s.bus.Publish("chat.progress", hbMsg)
			}
		}
	}()
	defer func() {
		cancelHeartbeat()
		heartbeatWG.Wait()
	}()

	// Wait for response
	timeout := s.timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case resp := <-respChan:
		var reply struct {
			Reply      string `json:"reply"`
			Model      string `json:"model,omitempty"`
			TokensUsed int    `json:"tokens_used,omitempty"`
			Error      string `json:"error,omitempty"`
		}
		if err := json.Unmarshal(resp.Payload, &reply); err != nil {
			return &ChatResponse{Reply: string(resp.Payload)}, nil
		}
		return &ChatResponse{
			Reply:      reply.Reply,
			Model:      reply.Model,
			TokensUsed: reply.TokensUsed,
			Error:      reply.Error,
		}, nil
	case <-timer.C:
		return nil, wrapError("chat", "Chat", ErrTimeout)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SteerRequest contains a steering message.
type SteerRequest struct {
	Message        string `json:"message"`
	ConversationID string `json:"conversation_id"`
	Source         string `json:"source,omitempty"`
}

// FollowUpRequest contains a follow-up message.
type FollowUpRequest struct {
	Message        string `json:"message"`
	ConversationID string `json:"conversation_id"`
	Source         string `json:"source,omitempty"`
}

// QueueStatusRequest queries the current queue state.
type QueueStatusRequest struct {
	ConversationID string `json:"conversation_id"`
}

// QueueStatusResponse is the response from GetQueueStatus.
type QueueStatusResponse struct {
	SteeringDepth int    `json:"steering_depth"`
	FollowUpDepth int    `json:"followup_depth"`
	IsActive      bool   `json:"is_active"`
	Generation    uint64 `json:"generation"`
}

// Steer injects a message into the steering queue of an active agent loop.
func (s *ChatService) Steer(ctx context.Context, req SteerRequest) error {
	if req.Message == "" {
		return wrapError("steer", "Steer", ErrInvalidInput)
	}
	if s.agentRegistry == nil {
		return wrapError("steer", "Steer", ErrUnavailable)
	}
	queue, err := s.resolveActiveQueue(req.ConversationID)
	if err != nil || queue == nil {
		return queueResolutionError(req.ConversationID, err)
	}
	if err := queue.Steer(ctx, req.Message, req.Source); err != nil {
		return fmt.Errorf("failed to steer: %w", err)
	}
	return nil
}

// FollowUp injects a message into the follow-up queue of an active agent loop.
func (s *ChatService) FollowUp(ctx context.Context, req FollowUpRequest) error {
	if req.Message == "" {
		return wrapError("followup", "FollowUp", ErrInvalidInput)
	}
	if s.agentRegistry == nil {
		return wrapError("followup", "FollowUp", ErrUnavailable)
	}
	queue, err := s.resolveActiveQueue(req.ConversationID)
	if err != nil || queue == nil {
		return queueResolutionError(req.ConversationID, err)
	}
	if err := queue.FollowUp(ctx, req.Message, req.Source); err != nil {
		return fmt.Errorf("failed to enqueue follow-up: %w", err)
	}
	return nil
}

// GetQueueStatus returns the current queue state for a conversation.
func (s *ChatService) GetQueueStatus(ctx context.Context, req QueueStatusRequest) (*QueueStatusResponse, error) {
	if s.agentRegistry == nil {
		return &QueueStatusResponse{
			SteeringDepth: 0,
			FollowUpDepth: 0,
			IsActive:      false,
			Generation:    0,
		}, nil
	}
	queue, err := s.resolveActiveQueue(req.ConversationID)
	if err != nil && errors.Is(err, agent.ErrAmbiguousQueue) {
		return nil, queueResolutionError(req.ConversationID, err)
	}
	if err != nil || queue == nil {
		return &QueueStatusResponse{
			SteeringDepth: 0,
			FollowUpDepth: 0,
			IsActive:      false,
			Generation:    0,
		}, nil
	}

	status := queue.Status()
	return &QueueStatusResponse{
		SteeringDepth: status.SteeringDepth,
		FollowUpDepth: status.FollowUpDepth,
		IsActive:      status.IsActive,
		Generation:    status.Generation,
	}, nil
}

// queueResolutionError maps a resolveActiveQueue failure to a client-actionable
// error. An ambiguous multi-thread match is NOT a missing queue: it means the
// caller addressed the session-level id while multiple live thread queues
// match. Surface the resolver's "use the full thread id" guidance with an
// ErrInvalidInput marker so the HTTP boundary answers 400 (instead of the
// misleading 404 that ErrQueueNotFound produces); keep true not-found as
// ErrQueueNotFound so the 404 contract is unchanged.
func queueResolutionError(conversationID string, err error) error {
	if errors.Is(err, agent.ErrAmbiguousQueue) {
		return fmt.Errorf("ambiguous active queue for conversation %s: %w", conversationID, errors.Join(ErrInvalidInput, err))
	}
	return fmt.Errorf("no active agent for conversation %s: %w", conversationID, agent.ErrQueueNotFound)
}

// resolveActiveQueue resolves the live queue for ANY of the session's
// identity shapes (primary session id, conversation id, thread-scoped
// conversation id, or a registered queue key). Identity canonicalization
// (20261121-interactive-usability leaf 01): the GUI sends the raw session
// id as conversation_id while the loop registers under its RESOLVED conv
// id - the session-aware chain closes that gap. A nil session store keeps
// the queue-key-only resolution (read-only lookups; no mutation).
func (s *ChatService) resolveActiveQueue(conversationID string) (*agent.MessageQueue, error) {
	if s.sessionStore == nil {
		return s.agentRegistry.ResolveActiveQueue(conversationID)
	}
	return s.agentRegistry.ResolveActiveQueueWithSession(
		conversationID,
		s.sessionStore.GetByConversationID,
		s.sessionStore.Get,
	)
}
