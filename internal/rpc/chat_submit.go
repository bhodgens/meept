package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// chatSubmitAck is the shape of the chat.submit ack. NEVER blocks on agent
// work — the result reaches clients later via the turn.terminal event
// (async-turn-migration leaf 01).
//
// The map key order below is the documented wire contract; JSON objects are
// unordered so only the KEY SET is binding:
//
//	{"turn_id", "conversation_id", "session_id", "accepted", "note"}
//
// Shared by the "chat.submit" RPC handler and the HTTP POST
// /api/v1/chat/submit endpoint (leaf 04 of the same plan) — both call
// BuildChatSubmitAck so validation and ack semantics stay identical.
//
// Wire note (import direction): the payload is built as a map with exactly
// agent.ChatRequest's JSON keys — internal/rpc must NOT import
// internal/agent, and makeProxy already passes opaque payloads, so the JSON
// key set IS the wire contract.

// ChatSubmitRequest is the parsed chat.submit params. Field names mirror
// agent.ChatRequest's JSON keys one-for-one.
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

// chatSubmitRegistry is the slice of TurnRegistry behavior the submit path
// needs, defined locally so internal/rpc never imports internal/agent (the
// *agent.TurnRegistry satisfies it structurally in the daemon wiring).
type chatSubmitRegistry interface {
	Register(turnID, conversationID string) bool
}

// chatSubmitSessionStore is the slice of session.Store behavior the submit
// path needs, defined locally so internal/rpc keeps no hard dependency on
// internal/session wiring details.
type chatSubmitSessionStore interface {
	Get(id string) *session.Session
	GetByConversationID(conversationID string) *session.Session
}

// SubmitHandler serves the fire-and-forget chat submit surface
// ("chat.submit" RPC). It publishes a chat.request on the bus and returns
// the ack immediately — the ack path has no bus subscribe and no wait.
type SubmitHandler struct {
	bus          *bus.MessageBus
	registry     chatSubmitRegistry     // optional; nil disables dedupe registration
	sessionStore chatSubmitSessionStore // optional; nil disables session conversation resolution
	logger       *slog.Logger
}

// NewSubmitHandler creates a new handler. bus must be non-nil for useful
// behavior (publish is a no-op-ish drop without subscribers, but nil bus is
// still tolerated by BuildChatSubmitAck callers that only validate).
func NewSubmitHandler(msgBus *bus.MessageBus, registry chatSubmitRegistry, logger *slog.Logger) *SubmitHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &SubmitHandler{bus: msgBus, registry: registry, logger: logger}
}

// SetSessionStore wires the session store used to resolve a submit's
// session_id into the session's own conversation id. Nil store is ignored
// (setter convention): resolution is then skipped and the legacy minted
// conversation id applies.
func (h *SubmitHandler) SetSessionStore(store chatSubmitSessionStore) {
	if h == nil {
		return
	}
	if store != nil {
		h.sessionStore = store
	}
}

// RegisterSubmitMethods registers chat.submit on the RPC server.
func (h *SubmitHandler) RegisterSubmitMethods(server *Server) {
	server.RegisterHandler("chat.submit", h.handleChatSubmit)
}

// Submit implements http.ChatSubmitter.
func (h *SubmitHandler) Submit(ctx context.Context, params json.RawMessage) (any, error) {
	return h.BuildChatSubmitAck(ctx, params)
}

// handleChatSubmit validates params, publishes chat.request (with turn_id),
// and returns the ack synchronously. It never waits for a response.
func (h *SubmitHandler) handleChatSubmit(ctx context.Context, params json.RawMessage) (any, error) {
	return h.BuildChatSubmitAck(ctx, params)
}

// BuildChatSubmitAck is the single shared validation+publish+ack function
// used by BOTH the RPC handler and the HTTP endpoint (leaf 04). It performs
// no bus subscription and never blocks on agent work.
func (h *SubmitHandler) BuildChatSubmitAck(ctx context.Context, params json.RawMessage) (any, error) {
	var req ChatSubmitRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	return h.buildAck(req)
}

// buildAck carries the real work of BuildChatSubmitAck.
func (h *SubmitHandler) buildAck(req ChatSubmitRequest) (any, error) {
	// Validation first: an invalid submit must NOT publish anything and
	// must NOT consume/mint a turn id.
	if strings.TrimSpace(req.Message) == "" {
		return map[string]any{
			"turn_id":         "",
			"conversation_id": req.ConversationID,
			"session_id":      req.SessionID,
			"accepted":        false,
			"note":            "message is required",
		}, nil
	}

	// Turn id: client-supplied explicit turn ids enable idempotent retry
	// dedupe (re-submitting the same turn_id returns the same ack without
	// double-publishing); otherwise a fresh id is minted.
	turnID := req.TurnID
	if turnID == "" {
		turnID = id.Generate("turn-")
	}

	// Conversation id resolution + identity validation (C4, 03-context
	// leaf 01, F-ORCH-22/W11): the client may pass conversation_id
	// directly, but the common CLI/GUI shape passes ONLY session_id. In
	// that case resolve the session's OWN conversation id — minting a fresh
	// conv id here orphans the turn from its session: the session loop
	// binds no working directory (spreadsheet_write-class tools then
	// hard-refuse), the dispatcher's task links to a conversation no
	// session row backs, and the dispatch step lane can never recover the
	// session working dir. Mirrors ChatService.Chat's dual resolution.
	//
	// When a session store is wired, submit-time ids are VALIDATED before
	// anything is minted, registered or published: an unknown session or
	// conversation id is rejected with an actionable note (never a phantom
	// session), and a both-ids pair is membership-checked and corrected to
	// the session's owning conversation. Thread-scoped conversation ids
	// ("<base>-thread-<topic>-<n>") are unwrapped to their owning session
	// before validation and never rejected. The nil-store path keeps the
	// legacy resolution/mint shape byte-for-byte.
	conversationID := req.ConversationID
	// ownerSessionID is the PRIMARY id of the session that owns this turn,
	// resolved below whenever a session store is wired (bughunt wave2,
	// finding 3). The published chat.request payload stamps it into
	// session_id: a GUI-shaped submit carries an EMPTY req.SessionID
	// (Flutter sends only conversation_id = the session primary id), and
	// before this fix the payload kept the empty value — ChatHandler then
	// persisted under persistID=conversationID, keying session_messages
	// under conv-... while history readers query the session primary id
	// (the GUI transcript lost its own turns on reload), and WS frames
	// carried the empty/conv id against grant sets keyed by the session
	// id. The ack's own fields stay unchanged (req.SessionID verbatim).
	ownerSessionID := ""
	if h.sessionStore != nil {
		var sess *session.Session
		if req.SessionID != "" {
			sess = session.ResolveThreadConversationID(req.SessionID,
				h.sessionStore.GetByConversationID, h.sessionStore.Get)
			if sess == nil {
				return map[string]any{
					"turn_id":         "",
					"conversation_id": req.ConversationID,
					"session_id":      req.SessionID,
					"accepted":        false,
					"note":            fmt.Sprintf("unknown session id %q - create a session first (session.create), then resubmit", req.SessionID),
				}, nil
			}
		}
		if conversationID != "" {
			convSess := session.ResolveThreadConversationID(conversationID,
				h.sessionStore.GetByConversationID, h.sessionStore.Get)
			if convSess == nil {
				return map[string]any{
					"turn_id":         "",
					"conversation_id": req.ConversationID,
					"session_id":      req.SessionID,
					"accepted":        false,
					"note":            fmt.Sprintf("unknown conversation id %q - create a session first (session.create), then resubmit", conversationID),
				}, nil
			}
			if sess == nil {
				// GUI-shaped submit: conversation_id resolved (possibly
				// from a raw primary session id) to its owning session —
				// that session owns the turn's identity (finding 3).
				sess = convSess
			} else if convSess.ID != sess.ID {
				// Both-ids membership check: the pair does not belong
				// together. Correct to the session's owning conversation
				// rather than silently accepting the submitted pair.
				h.logger.Warn("chat.submit both-ids mismatch corrected to owning conversation",
					"session_id", req.SessionID,
					"submitted_conversation_id", conversationID,
					"owning_conversation_id", sess.ConversationID,
				)
			}
			// GUI-shaped canonicalization (leaf 01,
			// 20261121-interactive-usability): when the client sent ONLY
			// conversation_id and it carries the raw PRIMARY session id,
			// the lookup above already resolved the owning session -
			// canonicalize the ack (and the turn) to the session's OWN
			// conversation id, exactly as the session_id-shaped submit
			// does. Without this the ack echoes session-... while the
			// loop runs under a minted conv id: steer/followup addressed
			// to the session's identity miss the queue registration (the
			// 404 class), and agent_progress rides an id no session
			// subscriber matches.
			if sess == nil && convSess.ConversationID != "" {
				conversationID = convSess.ConversationID
			}
		}
		if sess != nil && sess.ConversationID != "" {
			// Owning-conversation correction is idempotent for a
			// consistent pair and for thread-scoped ids (the thread id
			// stays on the session conversation the loop binds).
			conversationID = sess.ConversationID
		}
		if sess != nil {
			// The resolved owner's PRIMARY id is what downstream
			// consumers (persistence keys, WS grant sets) speak in
			// (finding 3).
			ownerSessionID = sess.ID
		}
	}
	if conversationID == "" {
		conversationID = id.Generate("conv-")
	}

	if h.registry != nil {
		if existing := h.registry.Register(turnID, conversationID); existing {
			// Idempotent retry: the turn is already tracked. Do NOT
			// re-publish chat.request — the original submission is either
			// running or queued, and a duplicate would run the work twice.
			h.logger.Info("chat.submit idempotent retry suppressed",
				"turn_id", turnID,
				"conversation_id", conversationID,
			)
			return map[string]any{
				"turn_id":         turnID,
				"conversation_id": conversationID,
				"session_id":      req.SessionID,
				"accepted":        true,
				"note":            "turn already submitted; result arrives via turn.terminal",
			}, nil
		}
	}

	// chat.request payload: exactly agent.ChatRequest's JSON keys. The
	// legacy `chat` consumer (ChatHandler) parses this payload — adding
	// turn_id is additive; every key is set explicitly rather than
	// marshaling the struct so the wire shape is auditable here.
	//
	// session_id carries the RESOLVED owner session's PRIMARY id when a
	// session store resolved one (finding 3): a GUI-shaped submit has an
	// empty req.SessionID, and persisting under the empty value keyed
	// session_messages under the conversation id while history readers
	// query the session primary id. Falls back to req.SessionID verbatim
	// when no store is wired or no session resolved (legacy shape).
	payloadSessionID := req.SessionID
	if ownerSessionID != "" {
		payloadSessionID = ownerSessionID
	}
	// Bughunt 11-24 H9: the canonicalization/validation above resolves a
	// thread-scoped id ("<base>-thread-<topic>-<n>") to its OWNING
	// session, so both conversation_id and session_id in this payload are
	// the collapsed BASE shapes. ChatHandler.handleRequest carries a
	// 2026-11-23 exemption for '-thread-' ids (the thread's LLM
	// continuity lane is keyed by the full thread id) — but it never
	// sees one coming from chat.submit: the exemption was structurally
	// unreachable through this path and thread submits collapsed to the
	// parent conversation (live class: GUI/TUI submits into a thread).
	// Stamp the ORIGINAL thread-scoped id (whichever input carried it,
	// session_id preferred) into thread_session_id so handleRequest can
	// restore the lane. Additive + omitted unless present: a NON-thread
	// submit's payload bytes stay byte-identical.
	threadScoped := ""
	if strings.Contains(req.SessionID, session.ThreadIDSeparator) {
		threadScoped = req.SessionID
	} else if strings.Contains(req.ConversationID, session.ThreadIDSeparator) {
		threadScoped = req.ConversationID
	}
	payload := map[string]any{
		"message":         req.Message,
		"conversation_id": conversationID,
		"session_id":      payloadSessionID,
		"agent_id":        req.AgentID,
		"source_client":   req.SourceClient,
		"model":           req.Model,
		"turn_id":         turnID,
	}
	if threadScoped != "" {
		payload["thread_session_id"] = threadScoped
	}
	if len(req.Parts) > 0 {
		payload["parts"] = req.Parts
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal chat.submit payload: %w", err)
	}

	if h.bus != nil {
		msg := &models.BusMessage{
			ID:      id.Generate("submit-"),
			Type:    models.MessageTypeRequest,
			Topic:   "chat.request",
			Source:  "rpc.submit",
			Payload: payloadBytes,
			ReplyTo: "chat.response",
		}
		h.bus.Publish("chat.request", msg)
	}

	h.logger.Info("chat.submit accepted",
		"turn_id", turnID,
		"conversation_id", conversationID,
		"session_id", req.SessionID,
	)

	return map[string]any{
		"turn_id":         turnID,
		"conversation_id": conversationID,
		"session_id":      req.SessionID,
		"accepted":        true,
		"note":            "accepted; result arrives via turn.terminal",
	}, nil
}
