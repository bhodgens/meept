package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	configCli "github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// DispatchSubmitter is the interface for cross-daemon task dispatch.
// Defined locally to avoid an import cycle (rpc -> http would be problematic).
// The daemon writes an adapter that satisfies both the rpc and http interfaces
// from the same concrete type.
type DispatchSubmitter interface {
	// DispatchSubmit dispatches a job to a remote node.
	DispatchSubmit(ctx context.Context, req DispatchJobRequest) (DispatchJobAck, error)
	// DispatchStatus queries the state of a previously submitted job.
	DispatchStatus(ctx context.Context, jobID string) (DispatchJobResponse, error)
	// DispatchResults fetches completed results for a finished job.
	DispatchResults(ctx context.Context, jobID string) ([]DispatchResultEntry, error)
}

// DispatchJobRequest mirrors rpc.DispatchJobRequest for HTTP API use.
type DispatchJobRequest struct {
	TargetNode        string         `json:"target_node"`
	AgentID           string         `json:"agent_id"`
	TaskDescription   string         `json:"task_description"`
	RequiredResources []string       `json:"required_resources,omitempty"`
	Workspace         map[string]any `json:"workspace,omitempty"`
	Priority          int            `json:"priority,omitempty"`
}

// DispatchJobAck mirrors rpc.DispatchJobAck for HTTP API use.
type DispatchJobAck struct {
	JobID    string `json:"job_id"`
	Accepted bool   `json:"accepted"`
	Message  string `json:"message,omitempty"`
}

// DispatchJobResponse mirrors rpc.JobStatus for HTTP API use.
type DispatchJobResponse struct {
	JobID     string `json:"job_id"`
	State     string `json:"state"`
	StartedAt int64  `json:"started_at,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
	Error     string `json:"error,omitempty"`
}

// DispatchResultEntry mirrors rpc.DispatchResult for HTTP API use.
type DispatchResultEntry struct {
	JobID       string         `json:"job_id"`
	OutputRef   string         `json:"output_ref,omitempty"`
	Workspace   map[string]any `json:"workspace,omitempty"`
	Error       string         `json:"error,omitempty"`
	CompletedAt int64          `json:"completed_at,omitempty"`
}

// ===== Dispatch Endpoints =====

// handleDispatchSubmit handles POST /api/v1/dispatch.
func (s *Server) handleDispatchSubmit(w http.ResponseWriter, r *http.Request) {
	if s.dispatchSubmitter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "dispatch feature not enabled")
		return
	}

	var req DispatchJobRequest
	if !s.readJSON(w, r, &req) {
		return
	}
	if req.TargetNode == "" {
		s.writeError(w, http.StatusBadRequest, "target_node is required")
		return
	}
	if req.AgentID == "" {
		s.writeError(w, http.StatusBadRequest, "agent_id is required")
		return
	}
	if req.TaskDescription == "" {
		s.writeError(w, http.StatusBadRequest, "task_description is required")
		return
	}

	ack, err := s.dispatchSubmitter.DispatchSubmit(r.Context(), req)
	if err != nil {
		s.logger.Error("dispatch submit failed",
			"target_node", req.TargetNode,
			"agent_id", req.AgentID,
			"error", err)
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, ack)
}

// handleDispatchStatus handles GET /api/v1/dispatch/{id}/status.
func (s *Server) handleDispatchStatus(w http.ResponseWriter, r *http.Request) {
	if s.dispatchSubmitter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "dispatch feature not enabled")
		return
	}

	jobID := r.PathValue("id")
	if jobID == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	status, err := s.dispatchSubmitter.DispatchStatus(r.Context(), jobID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, status)
}

// handleDispatchResults handles GET /api/v1/dispatch/{id}/results.
func (s *Server) handleDispatchResults(w http.ResponseWriter, r *http.Request) {
	if s.dispatchSubmitter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "dispatch feature not enabled")
		return
	}

	jobID := r.PathValue("id")
	if jobID == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	results, err := s.dispatchSubmitter.DispatchResults(r.Context(), jobID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if results == nil {
		results = []DispatchResultEntry{}
	}
	s.writeJSON(w, http.StatusOK, results)
}

// Response payload key constants.
const (
	KeyStatus = "status"
	KeyCount  = "count"
	KeySaved  = "saved"
	KeyQueued = "queued"
)

// parseIntParam parses an integer query parameter with validation.
// Returns the parsed value or defaultValue if not present/invalid.
// Validates that the value is within [min, max] range.
func parseIntParam(r *http.Request, key string, defaultValue, min, max int) (int, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return defaultValue, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid %s parameter: must be an integer", key)
	}
	if v < min || v > max {
		return 0, fmt.Errorf("invalid %s parameter: must be between %d and %d", key, min, max)
	}
	return v, nil
}

// parseRFC3339Param returns the raw value of an optional RFC3339 query
// parameter. Absent or empty keys yield "" with no error. A present-but-invalid
// value yields a descriptive error so the HTTP boundary can answer 400 instead
// of forwarding a client fault to an RPC that maps every error to 500. The
// parser matches the RPC boundary exactly (time.Parse(time.RFC3339, ...)), so
// HTTP and RPC agree on validity; Go's RFC3339 layout also accepts fractional
// seconds.
func parseRFC3339Param(r *http.Request, key string) (string, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return "", nil
	}
	if _, err := time.Parse(time.RFC3339, s); err != nil {
		return "", fmt.Errorf("invalid %s parameter: use RFC3339 format", key)
	}
	return s, nil
}

// handleServiceError writes appropriate HTTP response based on service error type.
func (s *Server) handleServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrNotFound):
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, services.ErrAlreadyExists):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, services.ErrInvalidInput):
		s.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, services.ErrUnauthorized):
		s.writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, services.ErrTimeout):
		s.writeError(w, http.StatusGatewayTimeout, err.Error())
	case errors.Is(err, services.ErrUnavailable):
		s.writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, security.ErrCommandBlocked):
		// A security guard (fence, risk classifier, permission table,
		// scanner) refused the command BEFORE execution. That is an
		// authorization outcome, not a server fault: 403, matching the
		// PTY endpoint's fence rejection (pty_handler.go).
		s.writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, tools.ErrNoWorkingDir):
		// The tool refused because this caller has no bound working
		// directory (issue #136 posture: actionable refusal, never a
		// daemon-wide $HOME guess). That is a request the client can fix
		// (pass working_dir / bind the session): 400 with the sentinel's
		// own guidance, not a 500.
		s.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, agent.ErrQueueNotFound):
		// C3 (01-safety/02-queue-lifecycle): steering/follow-up into a
		// conversation with no ACTIVE turn is a client-correctable state
		// (the turn ended or never started), not a server fault. 404 with
		// the sentinel's reason so the client can start a new turn instead
		// of seeing an opaque 500 (F-NEW-11 / W2).
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, queue.ErrJobNotClaimable):
		// Completing a job that is not claimed/processing (pending, failed,
		// already completed — e.g. requeued for another attempt) is a state
		// conflict, not a server fault.
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, queue.ErrRetryBudgetExhausted):
		// Operator retry of a budget-exhausted job (audit 2026-11-09 F9) is
		// a state conflict, not a server fault — the queue refused and left
		// the row unchanged.
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, services.ErrInternal):
		s.logger.Error("service error", "error", err)
		s.writeError(w, http.StatusInternalServerError, "internal server error")
	default:
		s.logger.Error("service error", "error", err)
		s.writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

// ===== Chat Endpoints =====

// handleChat handles POST /api/v1/chat.
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req services.ChatRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	resp, err := s.services.Chat.Chat(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	// Agent-side errors (LLM failures, etc.) come back as HTTP 200 with an error field
	// so the client can display the error message rather than getting a generic 500.
	s.writeJSON(w, http.StatusOK, resp)
}

// handleChatStream handles GET /api/v1/chat/stream?session_id=<id>.
// It provides an SSE endpoint for real-time tool progress and agent events.
//
// When session_id (or conversation_id, accepted as a fallback alias per the
// session_id/conversation_id duality invariant) is provided, only bus events
// whose payload carries a matching session_id or conversation_id are
// forwarded. Without a session param, all sessions' events are streamed
// (legacy broadcast behavior).
func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Bus == nil {
		s.writeError(w, http.StatusServiceUnavailable, "bus service not available")
		return
	}

	// Optional per-session filtering: when the client supplies ?session_id=
	// (or conversation_id as a fallback alias), only events whose payload
	// carries a matching session_id or conversation_id are forwarded.
	// Empty filter = broadcast mode (all sessions), preserving legacy behavior.
	filter := r.URL.Query().Get("session_id")
	if filter == "" {
		filter = r.URL.Query().Get("conversation_id")
	}

	sse, err := NewSSEWriter(w)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	// Subscribe to tool progress and agent events
	subID := id.Generate("sse-chat-")
	sub, unsub := s.services.Bus.Subscribe(subID, "tool.execution.progress")
	if sub == nil {
		if err := sse.SendError("bus subscription failed"); err != nil {
			s.logger.Warn("failed to send SSE error", "error", err)
		}
		return
	}
	defer unsub()

	// Also subscribe to agent progress events
	agentSub, agentUnsub := s.services.Bus.Subscribe(subID+"-agent", "agent.progress")
	if agentSub != nil {
		defer agentUnsub()
	}

	// Subscribe to synthesized agent progress events (emitted on agent.progress.synthesized)
	synthSub, synthUnsub := s.services.Bus.Subscribe(subID+"-synth", "agent.progress.synthesized")
	if synthSub != nil {
		defer synthUnsub()
	}

	// Subscribe to tool completion events
	completeSub, completeUnsub := s.services.Bus.Subscribe(subID+"-complete", "tool.execution.complete")
	if completeSub != nil {
		defer completeUnsub()
	}

	// Subscribe to chat heartbeat/progress events (published by ChatService)
	chatProgressSub, chatProgressUnsub := s.services.Bus.Subscribe(subID+"-chatprogress", "chat.progress")
	if chatProgressSub != nil {
		defer chatProgressUnsub()
	}

	// Subscribe to chat.processing events (published by ChatHandler on receipt)
	chatProcessingSub, chatProcessingUnsub := s.services.Bus.Subscribe(subID+"-chatprocessing", "chat.processing")
	if chatProcessingSub != nil {
		defer chatProcessingUnsub()
	}

	// Extract channels for select, guarding against nil subscriptions
	var agentCh, synthCh, completeCh, chatProgressCh, chatProcessingCh <-chan *models.BusMessage
	if agentSub != nil {
		agentCh = agentSub.Channel
	}
	if synthSub != nil {
		synthCh = synthSub.Channel
	}
	if completeSub != nil {
		completeCh = completeSub.Channel
	}
	if chatProgressSub != nil {
		chatProgressCh = chatProgressSub.Channel
	}
	if chatProcessingSub != nil {
		chatProcessingCh = chatProcessingSub.Channel
	}

	// Send initial connection event
	if err := sse.SendEvent("connected", map[string]string{KeyStatus: "ok"}); err != nil {
		return
	}

	// Heartbeat ticker
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	// Event loop: forward bus events as SSE, send heartbeats, detect disconnect
	for {
		select {
		case <-r.Context().Done():
			// Client disconnected
			return

		case msg, ok := <-sub.Channel:
			if !ok {
				return
			}
			// Forward tool progress as SSE
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if !sseSessionMatches(payload, filter) {
				continue // Event belongs to a different session
			}
			if err := sse.SendEvent("tool_progress", payload); err != nil {
				return // Client disconnected
			}

		case msg, ok := <-agentCh:
			if !ok {
				return
			}
			// Forward agent progress as SSE
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if !sseSessionMatches(payload, filter) {
				continue // Event belongs to a different session
			}
			if err := sse.SendEvent("agent_progress", payload); err != nil {
				return
			}

		case msg, ok := <-synthCh:
			if !ok {
				return
			}
			// Forward synthesized agent progress as SSE
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if !sseSessionMatches(payload, filter) {
				continue // Event belongs to a different session
			}
			if err := sse.SendEvent("agent_progress", payload); err != nil {
				return
			}

		case msg, ok := <-completeCh:
			if !ok {
				return
			}
			// Forward tool completion as SSE
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if !sseSessionMatches(payload, filter) {
				continue // Event belongs to a different session
			}
			// SEC-1: strip the sensitive IC1 ledger fields before the
			// unfiltered broadcast stream forwards this event.
			payload = sanitizeToolCompletePayload(payload)
			if err := sse.SendEvent("tool_complete", payload); err != nil {
				return
			}

		case msg, ok := <-chatProgressCh:
			if !ok {
				return
			}
			// Forward chat heartbeat/progress as SSE
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if !sseSessionMatches(payload, filter) {
				continue // Event belongs to a different session
			}
			if err := sse.SendEvent("chat_progress", payload); err != nil {
				return
			}

		case msg, ok := <-chatProcessingCh:
			if !ok {
				return
			}
			// Forward chat.processing (request received) as SSE
			var payload map[string]any
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				continue
			}
			if !sseSessionMatches(payload, filter) {
				continue // Event belongs to a different session
			}
			if err := sse.SendEvent("chat_processing", payload); err != nil {
				return
			}

		case <-heartbeat.C:
			if err := sse.SendComment(); err != nil {
				return // Client disconnected
			}
		}
	}
}

// sanitizeToolCompletePayload strips the sensitive ledger fields the IC1
// change added to tool.execution.complete (SEC-1): raw tool-argument text
// (args_summary), tool error text (error) and any raw result text keys. The
// SSE chat stream is broadcast to any authenticated caller and is not
// viewer-scoped, so these must never leave the daemon on it. Prior forwarded
// keys (tool_call_id, tool_name, success, cached, duration_ms, timestamp,
// agent_id, conversation_id, evidence, edited_files) are kept as-is.
func sanitizeToolCompletePayload(payload map[string]any) map[string]any {
	for _, key := range []string{"args_summary", "error", "result", "result_text"} {
		delete(payload, key)
	}
	return payload
}

// sseSessionMatches reports whether a bus payload should be forwarded to an
// SSE client filtered on `filter`. Empty filter = broadcast (forward all).
// Mirrors the WS filter in server.go: prefer session_id in the payload,
// fall back to conversation_id (the session_id/conversation_id duality).
func sseSessionMatches(payload map[string]any, filter string) bool {
	if filter == "" {
		return true
	}
	if sid, ok := payload["session_id"].(string); ok && sid == filter {
		return true
	}
	if cid, ok := payload["conversation_id"].(string); ok && cid == filter {
		return true
	}
	return false
}

// ===== Memory Endpoints =====

// handleMemoryQuery handles POST /api/v1/memory/query.
func (s *Server) handleMemoryQuery(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	var req services.MemoryQueryRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	results, err := s.services.Memory.Query(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"memories": results,
		KeyCount:   len(results),
	})
}

// handleMemoryRecent handles GET /api/v1/memory/recent.
func (s *Server) handleMemoryRecent(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	limit, err := parseIntParam(r, "limit", 10, 1, 100)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	results, err := s.services.Memory.Recent(r.Context(), limit)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"memories": results,
		KeyCount:   len(results),
	})
}

// handleMemoryFacts handles GET /api/v1/memory/facts.
// Returns active user-memory facts with optional kind filter and query substring.
func (s *Server) handleMemoryFacts(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	kind := r.URL.Query().Get("kind")
	query := r.URL.Query().Get("query")

	store := s.services.Memory.GetFactStore()
	if store == nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"facts": []any{}, "count": 0})
		return
	}

	facts, err := store.Search(r.Context(), "", query, kind)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	type factRow struct {
		Key       string `json:"key"`
		Value     string `json:"value"`
		Kind      string `json:"kind"`
		UpdatedAt string `json:"updated_at"`
	}

	rows := make([]factRow, 0, len(facts))
	for _, f := range facts {
		rows = append(rows, factRow{
			Key:       f.Key,
			Value:     f.Value,
			Kind:      string(f.Kind),
			UpdatedAt: f.UpdatedAt.Format(time.RFC3339),
		})
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"facts": rows,
		"count": len(rows),
	})
}

// handleMemoryExport handles POST /api/v1/memory/export.
func (s *Server) handleMemoryExport(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	var req struct {
		Format   string `json:"format"`
		Category string `json:"category"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Format == "" {
		req.Format = "json"
	}

	data, err := s.services.Memory.Export(r.Context(), req.Format, req.Category)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		s.logger.Debug("memory export write failed", "error", err)
	}
}

// ===== Queue Endpoints =====

// handleQueueEnqueue handles POST /api/v1/queue/jobs.
func (s *Server) handleQueueEnqueue(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	var req services.EnqueueRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	job, err := s.services.Queue.Enqueue(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, job)
}

// handleQueueList handles GET /api/v1/queue/jobs.
func (s *Server) handleQueueList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	state := r.URL.Query().Get("state")
	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	jobs, err := s.services.Queue.ListByState(r.Context(), services.ListRequest{
		State: state,
		Limit: limit,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"jobs":   jobs,
		KeyCount: len(jobs),
	})
}

// handleQueueStats handles GET /api/v1/queue/stats.
func (s *Server) handleQueueStats(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	stats, err := s.services.Queue.Stats(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// ===== Task Endpoints =====

// handleTaskCreate handles POST /api/v1/tasks.
func (s *Server) handleTaskCreate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	var req services.CreateTaskRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	task, err := s.services.Task.Create(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, task)
}

// handleTaskList handles GET /api/v1/tasks.
func (s *Server) handleTaskList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	sessionID := r.URL.Query().Get("session_id")

	// Task list include_lineage.
	includeLineage := false
	if raw := r.URL.Query().Get("include_lineage"); raw != "" {
		b, perr := strconv.ParseBool(raw)
		if perr != nil {
			s.writeError(w, http.StatusBadRequest, "invalid include_lineage parameter")
			return
		}
		includeLineage = b
	}

	tasks, err := s.services.Task.List(r.Context(), services.TaskListRequest{
		Limit:          limit,
		SessionID:      sessionID,
		IncludeLineage: includeLineage,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"tasks":  tasks,
		KeyCount: len(tasks),
	})
}

// handleTaskGet handles GET /api/v1/tasks/{id}.
func (s *Server) handleTaskGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	tk, err := s.services.Task.Get(r.Context(), services.GetTaskRequest{ID: id})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	// C-F3 (task evidence surface): the task get payload carries the step
	// rows (evidence/claims/review/validation state) additively alongside
	// the bare task fields. A step read failure leaves the task row intact.
	resp := &task.TaskGetResponse{Task: tk}
	steps, stepErr := s.services.Task.GetSteps(r.Context(), services.GetTaskStepsRequest{ID: id})
	if stepErr != nil {
		// G-04: mirror task.Registry's RPC twin (setSteps) — surface the
		// failure as steps_error so the GUI can tell "no steps" from
		// "step listing failed" instead of seeing a silent empty list.
		s.logger.Warn("task get: step listing failed; returning task with steps_error",
			"task_id", id, "error", stepErr)
		resp.StepsError = stepErr.Error()
	} else {
		resp.Steps = steps
	}

	s.writeJSON(w, http.StatusOK, resp)
}

// handleTaskUpdate handles PUT /api/v1/tasks/{id}.
func (s *Server) handleTaskUpdate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	var req services.UpdateTaskRequest
	if !s.readJSON(w, r, &req) {
		return
	}
	req.ID = id

	task, err := s.services.Task.Update(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, task)
}

// handleTaskDelete handles DELETE /api/v1/tasks/{id}.
func (s *Server) handleTaskDelete(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	if err := s.services.Task.Delete(r.Context(), services.DeleteTaskRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "deleted"})
}

// ===== Session Endpoints =====

// handleSessionCreate handles POST /api/v1/sessions.
func (s *Server) handleSessionCreate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	var req services.CreateSessionRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	// Multi-user: stamp the authenticated identity's user id as owner.
	// Legacy mode has no identity in context and leaves OwnerID empty.
	if identity, ok := IdentityFromContext(r.Context()); ok && identity != nil {
		req.OwnerID = identity.UserID
	}

	// session-origin-views: POST /api/v1/sessions is the GUI's create
	// route — every row it mints is stamped origin "gui" (leaf 02 ruling
	// T2). A client-supplied origin is not honored on this route.
	req.Origin = session.OriginGUI

	session, err := s.services.Session.CreateSession(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, session)
}

// handleSessionList handles GET /api/v1/sessions.
func (s *Server) handleSessionList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	opts := parseSessionListQuery(r)

	// Unknown origin values are rejected (bughunt 2026-12-08 D F1): 400
	// naming the valid set, never a silent zero-row listing.
	if opts.OriginError != nil {
		s.writeError(w, http.StatusBadRequest, opts.OriginError.Error())
		return
	}
	if opts.EndReasonError != nil {
		s.writeError(w, http.StatusBadRequest, opts.EndReasonError.Error())
		return
	}
	if opts.IncludeArchivesError != nil {
		s.writeError(w, http.StatusBadRequest, opts.IncludeArchivesError.Error())
		return
	}

	// Multi-user: scope the listing to the caller's identity. Legacy mode
	// passes a nil viewer = unfiltered (byte-identical behavior).
	// OriginAny (from ?origin=a,b) ANDs with the other scoping; absent =
	// ALL rows (session-origin-views C2 legacy identity).
	sessions, err := s.services.Session.List(r.Context(), services.ListSessionsRequest{
		Limit:           opts.Limit,
		Designation:     opts.Designation,
		OriginAny:       opts.OriginAny,
		EndReason:       opts.EndReason,
		IncludeArchives: opts.IncludeArchives,
		Viewer:          viewerFromContext(r.Context()),
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"sessions": sessions,
		KeyCount:   len(sessions),
	})
}

// handleSessionGet handles GET /api/v1/sessions/{id}.
func (s *Server) handleSessionGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	session, err := s.services.Session.GetSessionViewable(r.Context(), services.GetSessionRequest{ID: id}, viewerFromContext(r.Context()))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, session)
}

// handleSessionLineage handles GET /api/v1/sessions/{id}/lineage.
func (s *Server) handleSessionLineage(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	// Ownership filter (C-03): the sibling GET /sessions/{id} resolves through
	// GetSessionViewable, so another owner's lineage must not be readable here.
	// Refusal is the route's own missing-session shape (404).
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}
	lin, err := s.services.Session.GetLineage(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, lin)
}

// handleSessionDelete handles DELETE /api/v1/sessions/{id}.
func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): DELETE is session-id addressed like PATCH, so
	// it takes the same shared viewer guard. A session owned by another user
	// answers exactly like a missing one (404, no existence oracle).
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	if err := s.services.Session.DeleteSession(r.Context(), services.DeleteSessionRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "deleted"})
}

// handleSessionArchive handles PATCH /api/v1/sessions/{id}.
//
// Body: {"archived": true|false}
// Response: 204 No Content on success, 400 on malformed body or unknown
// fields, 404 if the session doesn't exist.
func (s *Server) handleSessionArchive(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	// Ownership filter (C-03 follow-up): the archive/rename lane reads and
	// writes a session by id, so it takes the SAME shared
	// GetSessionViewable call that sessionReadableByViewer and the sibling
	// GET /sessions/{id} use. The error is taken verbatim rather than
	// re-worded: this route's missing-session shape is the wrapped
	// ErrNotFound 404, and a viewer-refused session must produce the
	// byte-identical body (no existence oracle). A nil viewer (legacy
	// unauthenticated caller) stays unfiltered, as everywhere else.
	if _, verr := s.services.Session.GetSessionViewable(r.Context(),
		services.GetSessionRequest{ID: id}, viewerFromContext(r.Context())); verr != nil {
		s.handleServiceError(w, verr)
		return
	}

	// Strict decoding: reject any field that isn't "archived" or
	// "description". Both are optional; at least one must be present.
	var body struct {
		Archived    *bool   `json:"archived"`
		Description *string `json:"description"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if body.Archived == nil && body.Description == nil {
		s.writeError(w, http.StatusBadRequest,
			`"archived" or "description" field is required`)
		return
	}
	if body.Archived != nil {
		// ArchiveSession maps store "not found" to services.ErrNotFound already;
		// handleServiceError translates ErrNotFound -> 404.
		if err := s.services.Session.ArchiveSession(r.Context(), services.ArchiveSessionRequest{ID: id, Archived: *body.Archived}); err != nil {
			s.handleServiceError(w, err)
			return
		}
	}
	sess := (*session.Session)(nil)
	if body.Description != nil {
		updated, err := s.services.Session.UpdateDescription(r.Context(), services.UpdateDescriptionRequest{ID: id, Description: *body.Description})
		if err != nil {
			s.handleServiceError(w, err)
			return
		}
		sess = updated
	}

	// Preserve the historical archive-only contract (204 No Content).
	// Return the updated session body only when the description changed,
	// so clients don't need a follow-up GET in that case.
	if sess != nil {
		s.writeJSON(w, http.StatusOK, sess)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionMessages handles GET /api/v1/sessions/{id}/messages.
func (s *Server) handleSessionMessages(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	// Ownership filter (C-03 follow-up): the sibling GET /sessions/{id}
	// resolves through GetSessionViewable, so another owner's messages must
	// not be readable here. This route's missing-session shape is a 200 with
	// an empty page (the store answers empty for an unknown id), so the
	// refusal answers that identical body — an invisible session stays
	// indistinguishable from an absent one (no existence oracle). Checked
	// before the query-param parse so a bad `limit` cannot become the oracle
	// instead.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"messages": []session.Message{},
			"total":    0,
		})
		return
	}

	offset := 0
	if o := r.URL.Query().Get("offset"); o != "" {
		if v, err := strconv.Atoi(o); err == nil {
			offset = v
		}
	}

	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	messages, err := s.services.Session.GetMessages(r.Context(), services.GetMessagesRequest{
		ID:     id,
		Offset: offset,
		Limit:  limit,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	// Guarantee a JSON array (not null) so clients can always iterate.
	if messages == nil {
		messages = []session.Message{}
	}
	// total is the SESSION's full message count, not this page's length.
	// Clients use it to decide whether older pages exist for scroll-back
	// pagination. A best-effort count; on error fall back to the page len
	// so the response shape is unchanged.
	total := len(messages)
	if count, cerr := s.services.Session.GetMessageCount(r.Context(), id); cerr == nil {
		total = count
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"messages": messages,
		"total":    total,
	})
}

// ===== Worker Endpoints =====

// handleWorkerStats handles GET /api/v1/workers/stats.
func (s *Server) handleWorkerStats(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Worker == nil {
		s.writeError(w, http.StatusServiceUnavailable, "worker service not available")
		return
	}

	stats, err := s.services.Worker.Stats(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// ===== Skills Endpoints =====

// handleSkillsList handles GET /api/v1/skills.
func (s *Server) handleSkillsList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Skills == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}

	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	skills, err := s.services.Skills.List(r.Context(), services.SkillsListRequest{
		Limit: limit,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"skills": skills,
		KeyCount: len(skills),
	})
}

// handleSkillsGet handles GET /api/v1/skills/{slug}.
func (s *Server) handleSkillsGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Skills == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}

	slug := r.PathValue("slug")
	if slug == "" {
		s.writeError(w, http.StatusBadRequest, "skill slug is required")
		return
	}

	skill, err := s.services.Skills.Get(r.Context(), services.SkillsGetRequest{Slug: slug})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, skill)
}

// handleSkillsExecute handles POST /api/v1/skills/{slug}/execute.
func (s *Server) handleSkillsExecute(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Skills == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}

	slug := r.PathValue("slug")
	if slug == "" {
		s.writeError(w, http.StatusBadRequest, "skill slug is required")
		return
	}

	var req services.ExecuteRequest
	if !s.readJSON(w, r, &req) {
		return
	}
	req.Slug = slug

	result, err := s.services.Skills.Execute(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// ===== Self-Improve Endpoints =====

// handleSelfImproveStatus handles GET /api/v1/selfimprove/status.
func (s *Server) handleSelfImproveStatus(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	status, err := s.services.SelfImprove.Status(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, status)
}

// handleSelfImproveTrigger handles POST /api/v1/selfimprove/trigger.
func (s *Server) handleSelfImproveTrigger(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	var req services.TriggerRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.SelfImprove.Trigger(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "triggered"})
}

// ===== Cache Endpoints =====

// handleCacheStats handles GET /api/v1/cache/stats.
func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Cache == nil {
		s.writeError(w, http.StatusServiceUnavailable, "cache service not available")
		return
	}

	stats, err := s.services.Cache.Stats(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// handleCacheClear handles POST /api/v1/cache/clear.
func (s *Server) handleCacheClear(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Cache == nil {
		s.writeError(w, http.StatusServiceUnavailable, "cache service not available")
		return
	}

	var req services.ClearCacheRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Cache.Clear(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "cleared"})
}

// handleCacheInvalidate handles POST /api/v1/cache/invalidate.
func (s *Server) handleCacheInvalidate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Cache == nil {
		s.writeError(w, http.StatusServiceUnavailable, "cache service not available")
		return
	}

	var req services.InvalidateRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Cache.Invalidate(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "invalidated"})
}

// handleCacheInspect handles GET /api/v1/cache/inspect.
func (s *Server) handleCacheInspect(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Cache == nil {
		s.writeError(w, http.StatusServiceUnavailable, "cache service not available")
		return
	}

	hash := r.URL.Query().Get("hash")
	if hash == "" {
		s.writeError(w, http.StatusBadRequest, "missing hash query parameter")
		return
	}

	results, err := s.services.Cache.Inspect(r.Context(), hash)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, results)
}

// ===== Security Endpoints =====

// handleSecurityCheck handles POST /api/v1/security/check.
func (s *Server) handleSecurityCheck(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Security == nil {
		s.writeError(w, http.StatusServiceUnavailable, "security service not available")
		return
	}

	var req services.CheckRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	result, err := s.services.Security.Check(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// ===== Scheduler Endpoints =====

// handleSchedulerListJobs handles GET /api/v1/scheduler/jobs.
func (s *Server) handleSchedulerListJobs(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	jobs, err := s.services.Scheduler.ListJobs(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"jobs":   jobs,
		KeyCount: len(jobs),
	})
}

// handleSchedulerAddJob handles POST /api/v1/scheduler/jobs.
func (s *Server) handleSchedulerAddJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	var req services.AddJobRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	job, err := s.services.Scheduler.AddJob(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, job)
}

// handleSchedulerRemoveJob handles DELETE /api/v1/scheduler/jobs/{id}.
func (s *Server) handleSchedulerRemoveJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.services.Scheduler.RemoveJob(r.Context(), services.RemoveJobRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "removed"})
}

// handleSchedulerEnableJob handles POST /api/v1/scheduler/jobs/{id}/enable.
func (s *Server) handleSchedulerEnableJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Scheduler.EnableJob(r.Context(), services.EnableJobRequest{
		ID:      id,
		Enabled: req.Enabled,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "updated"})
}

// handleSchedulerPauseJob handles POST /api/v1/scheduler/jobs/{id}/pause.
func (s *Server) handleSchedulerPauseJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.services.Scheduler.PauseJob(r.Context(), services.PauseJobRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "paused"})
}

// handleSchedulerResumeJob handles POST /api/v1/scheduler/jobs/{id}/resume.
func (s *Server) handleSchedulerResumeJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.services.Scheduler.ResumeJob(r.Context(), services.ResumeJobRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "resumed"})
}

// serviceInnerErrorMessage unwraps a services.ServiceError down to the
// inner transport-neutral message (e.g. the verbatim Scheduler.RunNow
// error) so the run/history envelopes carry the lower-layer text the
// frozen C5 contract promises, without the "scheduler.Op: " prefix.
func serviceInnerErrorMessage(err error) string {
	var se *services.ServiceError
	if errors.As(err, &se) {
		return se.Err.Error()
	}
	return err.Error()
}

// handleSchedulerRunJob handles POST /api/v1/scheduler/jobs/{id}/run.
// RunNow owns every guard (overlap, C4 delivery floor); this handler only
// classifies the error text into the frozen status matrix:
// 200 success, 404 job not found, 409 state conflict (already running /
// floor refusal), 503 scheduler not running (shutdown or not yet started —
// a retryable not-available condition, A7 bughunt 2026-12-27), 500 anything
// else. The mapping is substring-based because Scheduler.RunNow returns
// plain errors (checked: internal/scheduler exports no typed error for
// these guards), so internal/scheduler's pinned texts are the contract.
func (s *Server) handleSchedulerRunJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.services.Scheduler.RunJob(r.Context(), services.RunJobRequest{ID: id}); err != nil {
		inner := serviceInnerErrorMessage(err)
		code := http.StatusInternalServerError
		switch {
		case errors.Is(err, services.ErrNotFound), strings.Contains(inner, "job not found"):
			code = http.StatusNotFound
			inner = "job not found: " + id
		case strings.Contains(inner, "already running"), strings.Contains(inner, "delivery floor active"):
			// State conflict the client can retry later (overlap guard or
			// the C4 floor refusal landing in branch 01).
			code = http.StatusConflict
		case strings.Contains(inner, "scheduler not running"):
			// Not-available: shutdown in progress or never started. Retryable
			// once the daemon is up — a 503, not a 500 (A7).
			code = http.StatusServiceUnavailable
		}
		if code == http.StatusInternalServerError {
			s.logger.Error("scheduler run-now failed", "job_id", id, "error", err)
		}
		s.writeJSON(w, code, map[string]any{
			"success": false,
			"job_id":  id,
			"error":   inner,
		})
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"job_id":  id,
	})
}

// handleSchedulerGetJob handles GET /api/v1/scheduler/jobs/{id} —
// the {job, config} envelope mirroring RPC scheduler.get_job (rpc.go).
func (s *Server) handleSchedulerGetJob(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	detail, err := s.services.Scheduler.GetJobDetail(r.Context(), id)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			s.writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "job not found: " + id,
			})
			return
		}
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, detail)
}

// handleSchedulerJobHistory handles
// GET /api/v1/scheduler/jobs/{id}/history?limit=&before=. limit defaults
// to 20, is clamped to 100; before is an exclusive MessageID cursor into
// the newest-first paging. Receipts pass through verbatim — the Dart
// detail/records leaves (04/03) parse the ScheduleDeliveryReceipt keys
// literally, so no renaming here.
func (s *Server) handleSchedulerJobHistory(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			s.writeError(w, http.StatusBadRequest, "invalid limit parameter: must be a non-negative integer")
			return
		}
		limit = n
	}
	before := r.URL.Query().Get("before")

	hist, err := s.services.Scheduler.JobHistory(r.Context(), id, limit, before)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			s.writeJSON(w, http.StatusNotFound, map[string]any{
				"success": false,
				"job_id":  id,
				"error":   "job not found: " + id,
			})
			return
		}
		if errors.Is(err, services.ErrInvalidInput) {
			s.writeJSON(w, http.StatusBadRequest, map[string]any{
				"success": false,
				"job_id":  id,
				"error":   serviceInnerErrorMessage(err),
			})
			return
		}
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"success":                     true,
		"job_id":                      hist.JobID,
		"deliveries":                  hist.Deliveries,
		"next_before":                 hist.NextBefore,
		"earlier_records_unavailable": hist.EarlierRecordsUnavailable,
		"error":                       "",
	})
}

// ===== Model Endpoints =====

// handleModelsList handles GET /api/v1/models.
func (s *Server) handleModelsList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	models, err := s.services.Model.List(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"models": models,
		"count":  len(models),
	})
}

// handleModelsProviders handles GET /api/v1/models/providers.
func (s *Server) handleModelsProviders(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	providers, err := s.services.Model.Providers(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"providers": providers,
		"count":     len(providers),
	})
}

// handleModelsGetDefault handles GET /api/v1/models/default.
func (s *Server) handleModelsGetDefault(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	model, err := s.services.Model.GetDefault(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, model)
}

// handleModelsSetDefault handles POST /api/v1/models/default.
func (s *Server) handleModelsSetDefault(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	var req struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Model.SetDefault(r.Context(), req.Provider, req.Model); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// handleModelsRemove handles DELETE /api/v1/models/{provider}/{model}.
func (s *Server) handleModelsRemove(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	provider := r.PathValue("provider")
	model := r.PathValue("model")

	if provider == "" || model == "" {
		s.writeError(w, http.StatusBadRequest, "provider and model are required")
		return
	}

	if err := s.services.Model.Remove(r.Context(), provider, model); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// handleModelsGetCredential handles GET /api/v1/models/credentials/{provider}.
func (s *Server) handleModelsGetCredential(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	provider := r.PathValue("provider")
	if provider == "" {
		s.writeError(w, http.StatusBadRequest, "provider is required")
		return
	}

	cred, err := s.services.Model.GetCredential(r.Context(), provider)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	// C-12 FIX: never return raw credentials over HTTP. Return a masked
	// preview (last 4 chars) and a boolean indicating presence.
	s.writeJSON(w, http.StatusOK, map[string]any{
		"provider":          provider,
		"credential_masked": maskCredential(cred),
		"has_credential":    cred != "",
	})
}

// maskCredential returns a masked version of a credential string, showing
// only the last 4 characters with the rest replaced by '*'.
// C-12 FIX: prevents raw credential leakage over HTTP API responses.
func maskCredential(cred string) string {
	if len(cred) <= 4 {
		return "****"
	}
	return strings.Repeat("*", len(cred)-4) + cred[len(cred)-4:]
}

// maskMCPServerSecretsInResponse re-encodes an mcp.* RPC result through a
// generic JSON view with every server config's credential-bearing VALUES —
// headers, env, URL userinfo, and credential flags in a stdio command —
// replaced by "***".
//
// The walker lives in internal/tools/mcp (MaskServerStatusSecrets) so the
// RPC surfaces serve the same masked payload instead of this being an HTTP-only
// guarantee (delta-C C-06): mcp.list and mcp.set_enabled mask at the handler,
// and this wrapper keeps the HTTP read paths — which relay the RPC result —
// covered by the same implementation.
//
// MCP header values are credential-shaped by nature (Authorization bearer
// tokens, API keys) and stdio servers keep the same secrets in env
// (GITHUB_TOKEN, SLACK_BOT_TOKEN, BRAVE_API_KEY, ...), so the read-side
// surfaces must never serve either map's values (F4-mask, plan
// 20261224-n8n-promotion; A1/B-M1 bughunt 2026-12-27 closed the env half).
// KEY names stay visible so operators can still see which auth a server
// uses; nil/absent maps pass through. Any shape the walker doesn't
// understand is returned unchanged: masking is best-effort and never turns
// a listing into a request failure.
func maskMCPServerSecretsInResponse(result any) any {
	return mcp.MaskServerStatusSecrets(result)
}

// handleModelsSetCredential handles POST /api/v1/models/credentials/{provider}.
func (s *Server) handleModelsSetCredential(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	provider := r.PathValue("provider")
	if provider == "" {
		s.writeError(w, http.StatusBadRequest, "provider is required")
		return
	}

	var req struct {
		APIKey string `json:"api_key"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Model.SetCredential(r.Context(), provider, req.APIKey); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// handleModelsDeleteCredential handles DELETE /api/v1/models/credentials/{provider}.
func (s *Server) handleModelsDeleteCredential(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Model == nil {
		s.writeError(w, http.StatusServiceUnavailable, "model service not available")
		return
	}

	provider := r.PathValue("provider")
	if provider == "" {
		s.writeError(w, http.StatusBadRequest, "provider is required")
		return
	}

	if err := s.services.Model.DeleteCredential(r.Context(), provider); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ===== Bus Endpoints =====

// handleBusCall handles POST /api/v1/bus/call.
// It dispatches RPC-style method calls ({"method": "...", "params": {...}})
// to the RPC handler registry, enabling the HTTP transport to proxy any
// RPC method that the CLI would normally send over the Unix socket.
func (s *Server) handleBusCall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Method == "" {
		s.writeError(w, http.StatusBadRequest, "method is required")
		return
	}

	result, err := s.rpcCall(r.Context(), req.Method, req.Params)
	if err != nil {
		s.writeBusCallError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"result": result,
	})
}

// writeBusCallError maps an RPC error from the bus/call bridge onto an HTTP
// status without discarding its message (G-02). Typed service sentinels keep
// the shared handleServiceError ladder; plain RPC errors — such as the
// session handler's {"error": "..."} envelope that sessionErrorProxy
// promotes — carry the caller-facing handler text, so they are answered with
// that text and an RPC-ish status instead of the catch-all 500.
func (s *Server) writeBusCallError(w http.ResponseWriter, err error) {
	if isTypedBusCallError(err) {
		s.handleServiceError(w, err)
		return
	}
	status := http.StatusBadGateway
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "not found"):
		status = http.StatusNotFound
	case strings.Contains(lower, "is required"),
		strings.Contains(lower, "must not be empty"),
		strings.Contains(lower, "invalid input"),
		strings.Contains(lower, "invalid "):
		status = http.StatusBadRequest
	}
	// G-02 regression (R3-08): non-typed RPC failures used to flow through
	// handleServiceError, whose default branch logged "service error". Log
	// them here so ordinary bridge failures stay observable in the daemon
	// log; server-side statuses keep Error, client-side ones Warn.
	if s.logger != nil {
		if status >= http.StatusInternalServerError {
			s.logger.Error("bus call rpc error", "status", status, "error", err)
		} else {
			s.logger.Warn("bus call rpc error", "status", status, "error", err)
		}
	}
	s.writeError(w, status, err.Error())
}

// isTypedBusCallError reports whether err matches a sentinel that
// handleServiceError classifies. Anything else is a raw RPC error whose text
// must reach the client verbatim.
func isTypedBusCallError(err error) bool {
	return errors.Is(err, services.ErrNotFound) ||
		errors.Is(err, services.ErrAlreadyExists) ||
		errors.Is(err, services.ErrInvalidInput) ||
		errors.Is(err, services.ErrUnauthorized) ||
		errors.Is(err, services.ErrTimeout) ||
		errors.Is(err, services.ErrUnavailable) ||
		errors.Is(err, services.ErrInternal) ||
		errors.Is(err, security.ErrCommandBlocked) ||
		errors.Is(err, tools.ErrNoWorkingDir) ||
		errors.Is(err, agent.ErrQueueNotFound) ||
		errors.Is(err, queue.ErrJobNotClaimable) ||
		errors.Is(err, queue.ErrRetryBudgetExhausted)
}

// handleBusPublish handles POST /api/v1/bus/publish.
func (s *Server) handleBusPublish(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Bus == nil {
		s.writeError(w, http.StatusServiceUnavailable, "bus service not available")
		return
	}

	var req services.PublishRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Bus.Publish(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "published"})
}

// handleBusStats handles GET /api/v1/bus/stats.
func (s *Server) handleBusStats(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Bus == nil {
		s.writeError(w, http.StatusServiceUnavailable, "bus service not available")
		return
	}

	stats, err := s.services.Bus.Stats(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// handleFirewallStats handles GET /api/v1/metrics/firewall.
func (s *Server) handleFirewallStats(w http.ResponseWriter, r *http.Request) {
	if s.FirewallStatsGetter == nil {
		s.writeJSON(w, http.StatusOK, map[string]any{})
		return
	}

	stats := s.FirewallStatsGetter()
	if stats == nil {
		stats = map[string]any{}
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// handleClusterMetrics handles GET /api/v1/cluster/metrics (Task 4.8).
// Returns gossip-engine observability counters. When no cluster is
// configured or the daemon hasn't wired metrics, the endpoint returns an
// empty object so clients can rely on a stable shape.
func (s *Server) handleClusterMetrics(w http.ResponseWriter, _ *http.Request) {
	if s.ClusterMetricsGetter == nil {
		s.writeJSON(w, http.StatusOK, map[string]any{})
		return
	}

	stats := s.ClusterMetricsGetter()
	if stats == nil {
		stats = map[string]any{}
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// handleRateLimitSummary handles GET /api/v1/metrics/rate-limits.
func (s *Server) handleRateLimitSummary(w http.ResponseWriter, r *http.Request) {
	if s.RateLimitSummaryGetter == nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"rate_limits": nil})
		return
	}

	// D12 completion: bound ?limit= to prevent memory exhaustion (was unbounded).
	limit, err := parseIntParam(r, "limit", 20, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	summary, err := s.RateLimitSummaryGetter(r.Context(), limit)
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{"rate_limits": summary})
}

// ===== Additional Queue Endpoints =====

// handleQueueGet handles GET /api/v1/queue/jobs/{id}.
func (s *Server) handleQueueGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	job, err := s.services.Queue.Get(r.Context(), services.GetRequest{JobID: id})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, job)
}

// handleQueueClaim handles POST /api/v1/queue/claim.
// Claims the next available job for a worker.
func (s *Server) handleQueueClaim(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	var req services.ClaimRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	job, err := s.services.Queue.Claim(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, job)
}

// handleQueueComplete handles POST /api/v1/queue/jobs/{id}/complete.
func (s *Server) handleQueueComplete(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	var req struct {
		Result any `json:"result"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Queue.Complete(r.Context(), services.CompleteRequest{
		JobID:  id,
		Result: req.Result,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "completed"})
}

// handleQueueFail handles POST /api/v1/queue/jobs/{id}/fail.
func (s *Server) handleQueueFail(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	var req struct {
		Error string `json:"error"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Queue.Fail(r.Context(), services.FailRequest{
		JobID: id,
		Error: req.Error,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "failed"})
}

// handleQueueRetry handles POST /api/v1/queue/jobs/{id}/retry.
func (s *Server) handleQueueRetry(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Queue == nil {
		s.writeError(w, http.StatusServiceUnavailable, "queue service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.services.Queue.Retry(r.Context(), services.RetryRequest{JobID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "retried"})
}

// ===== Additional Task Endpoints =====

// handleTaskCancel handles POST /api/v1/tasks/{id}/cancel.
func (s *Server) handleTaskCancel(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	if err := s.services.Task.Cancel(r.Context(), services.CancelTaskRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "cancelled"})
}

// handleTaskSteps handles GET /api/v1/tasks/{id}/steps.
func (s *Server) handleTaskSteps(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	steps, err := s.services.Task.GetSteps(r.Context(), services.GetTaskStepsRequest{ID: id})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"steps":  steps,
		KeyCount: len(steps),
	})
}

// ===== Additional Session Endpoints =====

// handleSessionAttach handles POST /api/v1/sessions/{id}/attach.
func (s *Server) handleSessionAttach(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	var req struct {
		AgentID string `json:"agent_id"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	session, err := s.services.Session.Attach(r.Context(), services.AttachSessionRequest{
		ID:      id,
		AgentID: req.AgentID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, session)
}

// handleSessionDetach handles POST /api/v1/sessions/{id}/detach.
func (s *Server) handleSessionDetach(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	var req struct {
		AgentID string `json:"agent_id"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	session, err := s.services.Session.Detach(r.Context(), services.DetachSessionRequest{
		ID:      id,
		AgentID: req.AgentID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, session)
}

// handleSessionResume handles POST /api/v1/sessions/{id}/resume.
// Restores a session into active memory.
func (s *Server) handleSessionResume(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	session, err := s.services.Session.ResumeSession(r.Context(), services.ResumeSessionRequest{
		ID: id,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, session)
}

// handleSessionBranch handles POST /api/v1/sessions/{id}/branch.
// Navigates to a branch point in the session tree.
func (s *Server) handleSessionBranch(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	var req struct {
		TargetMessageID int64 `json:"target_message_id"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	session, err := s.services.Session.BranchSession(r.Context(), services.BranchSessionRequest{
		ID:              id,
		TargetMessageID: req.TargetMessageID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, session)
}

// handleSessionBranches handles GET /api/v1/sessions/{id}/branches.
// Lists all branches for a session.
func (s *Server) handleSessionBranches(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	// Ownership filter (C-03 follow-up): same viewer filter as the sibling
	// GET /sessions/{id}. An unknown id answers 200 with an empty branch
	// list, so the refusal answers that same body (no existence oracle).
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"branches": []session.Branch{},
			KeyCount:   0,
		})
		return
	}

	branches, err := s.services.Session.ListBranches(r.Context(), services.ListBranchesRequest{
		ID: id,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"branches": branches,
		KeyCount:   len(branches),
	})
}

// handleSessionFork handles POST /api/v1/sessions/{id}/fork.
// Forks a session from a specific message.
func (s *Server) handleSessionFork(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	var req struct {
		FromMessageID int64  `json:"from_message_id"`
		Name          string `json:"name,omitempty"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	newSession, err := s.services.Session.ForkSession(r.Context(), services.ForkSessionRequest{
		SessionID:     id,
		FromMessageID: req.FromMessageID,
		Name:          req.Name,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, newSession)
}

// handleSessionTree handles GET /api/v1/sessions/{id}/tree.
// Returns the tree structure for a session.
func (s *Server) handleSessionTree(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	// Ownership filter (C-03 follow-up): same viewer filter as the sibling
	// GET /sessions/{id}. An unknown id answers 200 with an empty node list,
	// so the refusal answers that same body (no existence oracle).
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"nodes":  []session.TreeNode{},
			KeyCount: 0,
		})
		return
	}

	nodes, err := s.services.Session.GetTree(r.Context(), services.GetTreeRequest{
		ID: id,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"nodes":  nodes,
		KeyCount: len(nodes),
	})
}

// handleSessionCompact handles POST /api/v1/sessions/{id}/compact.
// Triggers compaction on a session.
func (s *Server) handleSessionCompact(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	result, err := s.services.Session.CompactSession(r.Context(), services.CompactSessionRequest{
		ID: id,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// ===== Additional Worker Endpoints =====

// handleWorkerAdd handles POST /api/v1/workers.
func (s *Server) handleWorkerAdd(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Worker == nil {
		s.writeError(w, http.StatusServiceUnavailable, "worker service not available")
		return
	}

	var req struct {
		ID           string   `json:"id"`
		Capabilities []string `json:"capabilities"`
		AgentID      string   `json:"agent_id,omitempty"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	worker, err := s.services.Worker.Add(r.Context(), services.AddWorkerRequest{
		ID:           req.ID,
		Capabilities: req.Capabilities,
		AgentID:      req.AgentID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, worker)
}

// handleWorkerRemove handles DELETE /api/v1/workers/{id}.
func (s *Server) handleWorkerRemove(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Worker == nil {
		s.writeError(w, http.StatusServiceUnavailable, "worker service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "worker id is required")
		return
	}

	if err := s.services.Worker.Remove(r.Context(), services.RemoveWorkerRequest{ID: id}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "removed"})
}

// handleWorkerScale handles POST /api/v1/workers/scale.
func (s *Server) handleWorkerScale(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Worker == nil {
		s.writeError(w, http.StatusServiceUnavailable, "worker service not available")
		return
	}

	var req struct {
		DesiredCount int `json:"desired_count"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Worker.Scale(r.Context(), services.ScaleWorkersRequest{
		DesiredCount: req.DesiredCount,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "scaled"})
}

// ===== Additional Self-Improve Endpoints =====

// handleSelfImproveAnalyze handles POST /api/v1/selfimprove/analyze.
func (s *Server) handleSelfImproveAnalyze(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	if err := s.services.SelfImprove.Analyze(r.Context()); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "analyzed"})
}

// handleSelfImproveGenerate handles POST /api/v1/selfimprove/generate.
func (s *Server) handleSelfImproveGenerate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	var req struct {
		ImprovementID string `json:"improvement_id"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.SelfImprove.Generate(r.Context(), services.GenerateImprovementRequest{
		ImprovementID: req.ImprovementID,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "generated"})
}

// handleSelfImproveValidate handles POST /api/v1/selfimprove/validate.
func (s *Server) handleSelfImproveValidate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	var req struct {
		ImprovementID string `json:"improvement_id"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	result, err := s.services.SelfImprove.Validate(r.Context(), services.ValidateImprovementRequest{
		ImprovementID: req.ImprovementID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleSelfImproveApply handles POST /api/v1/selfimprove/apply.
func (s *Server) handleSelfImproveApply(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	var req struct {
		ImprovementID string `json:"improvement_id"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.SelfImprove.Apply(r.Context(), services.ApplyImprovementRequest{
		ImprovementID: req.ImprovementID,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "applied"})
}

// handleSelfImproveReject handles POST /api/v1/selfimprove/reject.
func (s *Server) handleSelfImproveReject(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.SelfImprove == nil {
		s.writeError(w, http.StatusServiceUnavailable, "self-improve service not available")
		return
	}

	var req struct {
		ImprovementID string `json:"improvement_id"`
		Reason        string `json:"reason"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.SelfImprove.Reject(r.Context(), services.RejectImprovementRequest{
		ImprovementID: req.ImprovementID,
		Reason:        req.Reason,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "rejected"})
}

// ===== Chat Steering Endpoints =====

// handleChatSubmit handles POST /api/v1/chat/submit (async-turn-migration
// leaf 04). Same ack JSON as the chat.submit RPC: it delegates to the SAME
// shared validation+publish+ack function (SubmitHandler.BuildChatSubmitAck)
// so RPC and HTTP semantics can't drift. Like the RPC, it never blocks on
// agent work — the result arrives via the turn.terminal event.
func (s *Server) handleChatSubmit(w http.ResponseWriter, r *http.Request) {
	if s.chatSubmitter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat submit service not available")
		return
	}

	var req services.ChatSubmitRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	params, err := json.Marshal(req)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	ack, err := s.chatSubmitter.Submit(r.Context(), params)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, ack)
}

// handleChatSteer handles POST /api/v1/chat/steer.
func (s *Server) handleChatSteer(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req services.SteerRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Chat.Steer(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeyQueued})
}

// handleChatSteerExplicit handles POST /api/v1/chat/steer-explicit.
// This is the ctrl+s equivalent -- forces steering regardless of intent classification.
func (s *Server) handleChatSteerExplicit(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req services.SteerRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Chat.Steer(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{
		KeyStatus: KeyQueued,
		"mode":    "explicit",
	})
}

// handleChatFollowUp handles POST /api/v1/chat/followup.
func (s *Server) handleChatFollowUp(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req services.FollowUpRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Chat.FollowUp(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeyQueued})
}

// handleChatQueueStatus handles GET /api/v1/chat/queue/{id}.
func (s *Server) handleChatQueueStatus(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	// Only allow GET
	conversationID := r.PathValue("id")
	if conversationID == "" {
		s.writeError(w, http.StatusBadRequest, "conversation_id is required")
		return
	}

	status, err := s.services.Chat.GetQueueStatus(r.Context(), services.QueueStatusRequest{
		ConversationID: conversationID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, status)
}

// ===== Queue Routing Endpoints =====

// handleQueueSteerRoute handles POST /api/v1/queue/steer.
// This is a convenience alias that routes steering messages through the standard queue API.
func (s *Server) handleQueueSteerRoute(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req services.SteerRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Chat.Steer(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeyQueued})
}

// handleQueueFollowUpRoute handles POST /api/v1/queue/followup.
// This is a convenience alias that routes follow-up messages through the standard queue API.
func (s *Server) handleQueueFollowUpRoute(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req services.FollowUpRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Chat.FollowUp(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeyQueued})
}

// handleQueueStatusRoute handles GET /api/v1/queue/status/{id}.
// This is a convenience alias that returns the queue status for a conversation.
func (s *Server) handleQueueStatusRoute(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	conversationID := r.PathValue("id")
	if conversationID == "" {
		// Fallback for routers that don't support PathValue
		conversationID = strings.TrimPrefix(r.URL.Path, "/api/v1/queue/status/")
	}
	if conversationID == "" {
		s.writeError(w, http.StatusBadRequest, "conversation_id is required")
		return
	}

	status, err := s.services.Chat.GetQueueStatus(r.Context(), services.QueueStatusRequest{
		ConversationID: conversationID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, status)
}

// handleChatWithAgent handles POST /api/v1/chat/with-agent.
// Routes a steering message to a specific agent (e.g., coder, debugger, planner).
func (s *Server) handleChatWithAgent(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Chat == nil {
		s.writeError(w, http.StatusServiceUnavailable, "chat service not available")
		return
	}

	var req struct {
		Message        string `json:"message"`
		ConversationID string `json:"conversation_id"`
		Source         string `json:"source,omitempty"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if err := s.services.Chat.Steer(r.Context(), services.SteerRequest{
		Message:        req.Message,
		ConversationID: req.ConversationID,
		Source:         req.Source,
	}); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeyQueued})
}

// ===== Calendar Endpoints =====

// handleCalendarList handles GET /api/v1/calendar/events.
func (s *Server) handleCalendarList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	timeMin := r.URL.Query().Get("time_min")
	timeMax := r.URL.Query().Get("time_max")
	// HTTP-H1: bound max_results (was unbounded — DoS via resource exhaustion).
	maxResults, err := parseIntParam(r, "max_results", 50, 1, 250)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var tMin, tMax time.Time
	if timeMin != "" {
		var err error
		tMin, err = time.Parse(time.RFC3339, timeMin)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid time_min format")
			return
		}
	}
	if timeMax != "" {
		var err error
		tMax, err = time.Parse(time.RFC3339, timeMax)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid time_max format")
			return
		}
	}

	req := services.ListEventsRequest{
		TimeMin:    tMin,
		TimeMax:    tMax,
		MaxResults: maxResults,
	}

	resp, err := s.services.Calendar.ListEvents(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, resp)
}

// handleCalendarGet handles GET /api/v1/calendar/events/{id}.
func (s *Server) handleCalendarGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	eventID := r.PathValue("id")
	if eventID == "" {
		s.writeError(w, http.StatusBadRequest, "event id required")
		return
	}

	event, err := s.services.Calendar.GetEvent(r.Context(), eventID)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, event)
}

// handleCalendarCreate handles POST /api/v1/calendar/events.
func (s *Server) handleCalendarCreate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	var req services.CreateEventRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	event, err := s.services.Calendar.CreateEvent(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, event)
}

// handleCalendarUpdate handles PUT /api/v1/calendar/events/{id}.
func (s *Server) handleCalendarUpdate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	eventID := r.PathValue("id")
	if eventID == "" {
		s.writeError(w, http.StatusBadRequest, "event id required")
		return
	}

	var req services.UpdateEventRequest
	if !s.readJSON(w, r, &req) {
		return
	}
	req.ID = eventID

	event, err := s.services.Calendar.UpdateEvent(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, event)
}

// handleCalendarDelete handles DELETE /api/v1/calendar/events/{id}.
func (s *Server) handleCalendarDelete(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	eventID := r.PathValue("id")
	if eventID == "" {
		s.writeError(w, http.StatusBadRequest, "event id required")
		return
	}

	if err := s.services.Calendar.DeleteEvent(r.Context(), eventID); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleCalendarToday handles GET /api/v1/calendar/today.
func (s *Server) handleCalendarToday(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	resp, err := s.services.Calendar.GetToday(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, resp)
}

// handleCalendarUpcoming handles GET /api/v1/calendar/upcoming.
func (s *Server) handleCalendarUpcoming(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	duration := 24 * time.Hour
	if d := r.URL.Query().Get("duration"); d != "" {
		if parsed, err := time.ParseDuration(d); err == nil {
			duration = parsed
		}
	}

	// HTTP-H1: bound max_results (was unbounded — DoS via resource exhaustion).
	maxResults, err := parseIntParam(r, "max_results", 10, 1, 250)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp, err := s.services.Calendar.GetUpcoming(r.Context(), duration, maxResults)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, resp)
}

// handleCalendarQuickAdd handles POST /api/v1/calendar/quickadd.
func (s *Server) handleCalendarQuickAdd(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Calendar == nil {
		s.writeError(w, http.StatusServiceUnavailable, "calendar service not available")
		return
	}

	var req struct {
		Text string `json:"text"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Text == "" {
		s.writeError(w, http.StatusBadRequest, "text required")
		return
	}

	event, err := s.services.Calendar.QuickAdd(r.Context(), req.Text)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, event)
}

// ===== Terminal Endpoints =====

// handleTerminalHistory handles GET /api/v1/terminal/history.
func (s *Server) handleTerminalHistory(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Terminal == nil {
		s.writeError(w, http.StatusServiceUnavailable, "terminal service not available")
		return
	}

	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	history := s.services.Terminal.GetHistory(limit)

	s.writeJSON(w, http.StatusOK, map[string]any{
		"history": history,
		"count":   len(history),
	})
}

// handleTerminalExec handles POST /api/v1/terminal/exec.
func (s *Server) handleTerminalExec(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Terminal == nil {
		s.writeError(w, http.StatusServiceUnavailable, "terminal service not available")
		return
	}

	var req struct {
		Command    string `json:"command"`
		WorkingDir string `json:"working_dir,omitempty"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if strings.TrimSpace(req.Command) == "" {
		s.writeError(w, http.StatusBadRequest, "command required")
		return
	}

	result, err := s.services.Terminal.ExecuteCommand(r.Context(), req.Command, req.WorkingDir)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleTerminalSessions handles GET /api/v1/terminal/sessions.
func (s *Server) handleTerminalSessions(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Terminal == nil {
		s.writeError(w, http.StatusServiceUnavailable, "terminal service not available")
		return
	}

	sessions := s.services.Terminal.ListSessions()

	s.writeJSON(w, http.StatusOK, map[string]any{
		"sessions": sessions,
		"count":    len(sessions),
	})
}

// handleTerminalClear handles POST /api/v1/terminal/clear.
func (s *Server) handleTerminalClear(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Terminal == nil {
		s.writeError(w, http.StatusServiceUnavailable, "terminal service not available")
		return
	}

	s.services.Terminal.ClearHistory()

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "cleared"})
}

// ===== Project Endpoints =====

// handleProjectList handles GET /api/v1/projects.
func (s *Server) handleProjectList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	projects, err := s.services.Project.ListProjects(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"projects": projects,
		KeyCount:   len(projects),
	})
}

// handleProjectGet handles GET /api/v1/projects/{id}.
func (s *Server) handleProjectGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	project, err := s.services.Project.GetProject(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, project)
}

// handleProjectRegister handles POST /api/v1/projects.
func (s *Server) handleProjectRegister(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	var req services.RegisterProjectRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	project, err := s.services.Project.RegisterProject(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, project)
}

// handleProjectUnregister handles DELETE /api/v1/projects/{id}.
func (s *Server) handleProjectUnregister(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	if err := s.services.Project.UnregisterProject(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "unregistered"})
}

// handleProjectSync handles POST /api/v1/projects/{id}/sync.
func (s *Server) handleProjectSync(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	if err := s.services.Project.SyncProject(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "synced"})
}

// handleProjectStatus handles GET /api/v1/projects/{id}/status.
func (s *Server) handleProjectStatus(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	status, err := s.services.Project.GetProjectStatus(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, status)
}

// handleProjectDetect handles POST /api/v1/projects/detect.
func (s *Server) handleProjectDetect(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	var req struct {
		Path string `json:"path"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	project, err := s.services.Project.DetectProject(r.Context(), req.Path)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, project)
}

// ===== Project Branch Endpoints =====

// handleProjectBranches handles GET /api/v1/projects/{id}/branches.
func (s *Server) handleProjectBranches(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	branches, err := s.services.Project.ListBranches(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"branches": branches,
		KeyCount:   len(branches),
	})
}

// handleProjectCheckout handles POST /api/v1/projects/{id}/checkout.
func (s *Server) handleProjectCheckout(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Project == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	var req struct {
		Branch string `json:"branch"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Branch == "" {
		s.writeError(w, http.StatusBadRequest, "branch name is required")
		return
	}

	if err := s.services.Project.CheckoutBranch(r.Context(), id, req.Branch); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "checked out"})
}

// handleProjectRename handles POST /api/v1/projects/{id}/rename.
func (s *Server) handleProjectRename(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	var body struct {
		NewName string `json:"new_name"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if body.NewName == "" {
		s.writeError(w, http.StatusBadRequest, "new_name is required")
		return
	}

	params, err := json.Marshal(map[string]string{
		"id":       id,
		"new_name": body.NewName,
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}

	result, err := s.rpcCall(r.Context(), "project.rename", params)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleProjectRebind handles POST /api/v1/projects/{id}/rebind — the HTTP
// mirror of the project.rebind RPC: repoints a project's directory binding
// at a different local path (metadata-only store-row update; the daemon
// refuses while any session with live work is bound, and idle bound
// sessions follow the project to the new path).
func (s *Server) handleProjectRebind(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "project id is required")
		return
	}

	var body struct {
		Path string `json:"path"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if body.Path == "" {
		s.writeError(w, http.StatusBadRequest, "path is required")
		return
	}

	params, err := json.Marshal(map[string]string{
		"id":   id,
		"path": body.Path,
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}

	result, err := s.rpcCall(r.Context(), "project.rebind", params)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleStepToolCalls handles GET /api/v1/tasks/steps/{step_id}/tool-calls —
// the IC1 per-step tool-call ledger route (tasks-visualization-fidelity
// leaf 01). Primary source: the step row's persisted per-step ledger
// (step.ToolCalls). Fallback (IC1 amendment rule 3): when the row carries no
// persisted calls and step.ConversationID resolves to a session row, read
// the session messages store's tool calls through the same service query
// GET /api/v1/sessions/{id}/messages include_tool_calls uses. Session tool
// calls have no measured duration/size, so result_size=0 and duration_ms=0
// with args_summary bounded from the raw arguments. The response's "source"
// field names the lane that served the calls: "step-ledger" for the step
// row's persisted ledger (including an empty ledger) and "session-fallback"
// when the session-store fallback supplied rows (A5, bughunt 2026-12-27).
// Unknown step -> 404; step with no conversation and no calls -> empty calls
// array.
func (s *Server) handleStepToolCalls(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	stepID := r.PathValue("step_id")
	if stepID == "" {
		s.writeError(w, http.StatusBadRequest, "step id is required")
		return
	}

	step, err := s.services.Task.GetStepByID(r.Context(), services.GetStepByIDRequest{ID: stepID})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	// SEC-2: ownership check for viewer-present (store-backed multi-user)
	// requests. Steps carry no owner field, so visibility inherits from the
	// owning task's linked sessions; an invisible step is indistinguishable
	// from an unknown one (404, no oracle).
	viewer := viewerFromContext(r.Context())
	if !s.stepViewableByViewer(r.Context(), step, viewer) {
		s.handleServiceError(w, services.ErrNotFound)
		return
	}

	calls := make([]task.StepToolCall, 0, len(step.ToolCalls))
	calls = append(calls, step.ToolCalls...)
	// source reports WHICH lane served the calls (A5, bughunt 2026-12-27).
	// The two lanes differ in meaning: fallback rows carry no measured
	// duration/size (both 0), so a client that shows timings must be able to
	// tell them apart instead of trusting a constant.
	source := "step-ledger"

	if len(calls) == 0 && step.ConversationID != "" && s.services.Session != nil {
		sess, serr := s.services.Session.GetSessionByConversationID(r.Context(), services.GetSessionByConversationIDRequest{
			ConversationID: step.ConversationID,
		})
		// SEC-2: the fallback inherits the session owner contract
		// (GetSessionViewable): a session not visible to the viewer is
		// treated as absent (no oracle).
		if serr == nil && sess != nil && session.VisibleTo(sess, viewer) {
			tcs, terr := s.services.Session.GetSessionToolCalls(r.Context(), sess.ID)
			if terr != nil {
				if s.logger != nil {
					s.logger.Debug("step tool-calls fallback: session tool-call read failed",
						"step_id", step.ID, "session_id", sess.ID, "error", terr)
				}
			} else {
				for _, tc := range tcs {
					calls = append(calls, task.StepToolCall{
						Tool:        tc.ToolName,
						ArgsSummary: truncateStepToolCallArgs(tc.Arguments),
						ResultSize:  0,
						DurationMS:  0,
						Timestamp:   tc.Timestamp,
					})
				}
				if len(tcs) > 0 {
					// The fallback actually served these rows: report it.
					source = "session-fallback"
				}
			}
		}
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"step_id":         step.ID,
		"conversation_id": step.ConversationID,
		"calls":           calls,
		"source":          source,
	})
}

// stepViewableByViewer reports whether viewer may read the step's ledger
// (SEC-2). A nil viewer (legacy single-key mode) sees everything. For a
// set viewer, ownership is inherited from the owning task's linked sessions:
// each linked session id that resolves to a session row contributes its
// owner; the step is viewable when ANY resolved linked session is visible to
// the viewer, and when no linked session resolves to a row (unscoped
// legacy steps). An unresolvable owning task for a viewer-present request
// fails closed (not viewable).
func (s *Server) stepViewableByViewer(ctx context.Context, step *task.TaskStep, viewer *session.Viewer) bool {
	if viewer == nil {
		return true
	}
	if s.services.Session == nil {
		// No session store to attribute ownership through; cannot resolve
		// any linked session, so the unscoped-step rule applies.
		return true
	}
	tk, err := s.services.Task.Get(ctx, services.GetTaskRequest{ID: step.TaskID})
	if err != nil || tk == nil {
		return false
	}
	resolved := 0
	for _, sid := range tk.LinkedSessions {
		if sid == "" {
			continue
		}
		sess, serr := s.services.Session.GetSession(ctx, services.GetSessionRequest{ID: sid})
		if serr != nil || sess == nil {
			continue
		}
		resolved++
		if session.VisibleTo(sess, viewer) {
			return true
		}
	}
	return resolved == 0
}

// truncateStepToolCallArgs bounds a session-store tool-call argument string
// to the IC1 args_summary preview length (200 runes, rune-safe) for the
// session-store fallback of handleStepToolCalls.
func truncateStepToolCallArgs(s string) string {
	const maxRunes = 200
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}

// handleProjectMkdir handles POST /api/v1/projects/mkdir — the HTTP mirror
// of the project.mkdir RPC: creates a directory under the daemon's
// projects.base_dir root for the GUI directory browser (traversal outside
// the root is rejected daemon-side; an existing directory is success).
func (s *Server) handleProjectMkdir(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	var body struct {
		Path string `json:"path"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if body.Path == "" {
		s.writeError(w, http.StatusBadRequest, "path is required")
		return
	}

	params, err := json.Marshal(map[string]string{
		"path": body.Path,
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}

	result, err := s.rpcCall(r.Context(), "project.mkdir", params)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleProjectMissions handles GET /api/v1/projects/{id}/missions — the
// OW-C1 HTTP mirror of the project.missions RPC (overwatch-tab leaf 01;
// pattern: handleIntakeStatus — dispatch via rpcCall, echo the result
// verbatim so the frozen cross-surface JSON keys ride through untouched).
// The all-scope form (project_id "") is NOT expressible as a path param
// here; use GET /api/v1/missions below or the RPC.
func (s *Server) handleProjectMissions(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	params, err := json.Marshal(map[string]string{
		"project_id": r.PathValue("id"),
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}

	result, err := s.rpcCall(r.Context(), "project.missions", params)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleMissionsAll handles GET /api/v1/missions — the all-scope
// project.missions form (OW-C1: project_id "" => all projects +
// Unassigned bucket) for HTTP clients.
func (s *Server) handleMissionsAll(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "project service not available")
		return
	}

	result, err := s.rpcCall(r.Context(), "project.missions", json.RawMessage(`{"project_id": ""}`))
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleAttentionList handles GET /api/v1/attention — the OW-C2 HTTP
// mirror of the attention.list RPC (overwatch-tab leaf 02; pattern:
// handleMissionsAll — dispatch via rpcCall, echo the result verbatim so
// the frozen item keys ride through untouched). The optional
// ?project_id= query param scopes the feed (absent/empty = all).
func (s *Server) handleAttentionList(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "attention service not available")
		return
	}

	params, err := json.Marshal(map[string]string{
		"project_id": r.URL.Query().Get("project_id"),
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}

	result, err := s.rpcCall(r.Context(), "attention.list", params)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// ===== Plan Endpoints =====

// handlePlanList handles GET /api/v1/plans.
func (s *Server) handlePlanList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	projectID := r.URL.Query().Get("project_id")
	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	plans, err := s.services.Plan.List(r.Context(), projectID, limit)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"plans":  plans,
		KeyCount: len(plans),
	})
}

// handlePlanCreate handles POST /api/v1/plans.
func (s *Server) handlePlanCreate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	var req services.CreatePlanRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	plan, err := s.services.Plan.Create(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusCreated, plan)
}

// handlePlanGet handles GET /api/v1/plans/{id}.
func (s *Server) handlePlanGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	plan, err := s.services.Plan.Get(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, plan)
}

// handlePlanPhases handles GET /api/v1/plans/{id}/phases.
func (s *Server) handlePlanPhases(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	phases, err := s.services.Plan.Phases(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{"phases": phases})
}

// handlePlanHandoffs handles GET /api/v1/plans/{id}/handoffs.
// MVP: returns the list of structured step handoffs. Currently returns null
// because handoff content lives in step.AccumulatedContext, not a separate
// persistence layer.
func (s *Server) handlePlanHandoffs(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	handoffs, err := s.services.Plan.Handoffs(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{"handoffs": handoffs})
}

// handlePlanApprove handles POST /api/v1/plans/{id}/approve.
func (s *Server) handlePlanApprove(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	var req struct {
		SessionID  string `json:"session_id"`
		By         string `json:"by"`
		ApproverID string `json:"approver_id"` // S6: preferred over "by"
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	// S6: approver_id is preferred (explicit naming); fall back to "by" for
	// backward compatibility.
	approver := req.ApproverID
	if approver == "" {
		approver = req.By
	}
	plan, err := s.services.Plan.Approve(r.Context(), services.ApprovePlanRequest{
		PlanID:    id,
		SessionID: req.SessionID,
		By:        approver,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, plan)
}

// handlePlanReject handles POST /api/v1/plans/{id}/reject.
func (s *Server) handlePlanReject(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	var req struct {
		SessionID  string `json:"session_id"`
		By         string `json:"by"`
		ApproverID string `json:"approver_id"` // S6: preferred over "by"
		Reason     string `json:"reason"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	// S6: approver_id is preferred (explicit naming); fall back to "by" for
	// backward compatibility, mirroring handlePlanApprove.
	approver := req.ApproverID
	if approver == "" {
		approver = req.By
	}
	plan, err := s.services.Plan.Reject(r.Context(), services.RejectPlanRequest{
		PlanID:    id,
		SessionID: req.SessionID,
		By:        approver,
		Reason:    req.Reason,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, plan)
}

// handlePlanConfirm handles POST /api/v1/plans/{id}/confirm.
func (s *Server) handlePlanConfirm(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
		By        string `json:"by"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	plan, err := s.services.Plan.Confirm(r.Context(), services.ConfirmPlanRequest{
		PlanID:    id,
		SessionID: req.SessionID,
		By:        req.By,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, plan)
}

// handlePlanRevise handles POST /api/v1/plans/{id}/revise.
func (s *Server) handlePlanRevise(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "plan id is required")
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
		Feedback  string `json:"feedback"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}

	plan, err := s.services.Plan.Revise(r.Context(), services.RevisePlanRequest{
		PlanID:    id,
		SessionID: req.SessionID,
		Feedback:  req.Feedback,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, plan)
}

// handleSessionPlans handles GET /api/v1/sessions/{id}/plans.
func (s *Server) handleSessionPlans(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Plan == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plan service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	// Ownership filter (R3-02 / G-01 sibling): this session-id read takes the
	// same viewer guard as GET/PATCH/DELETE /sessions/{id}. A foreign session
	// must answer the route's own missing-session shape (an empty list — the
	// same body an unknown id produces through ListBySession), never another
	// owner's plans.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeJSON(w, http.StatusOK, map[string]any{"plans": []*plan.Plan{}})
		return
	}

	plans, err := s.services.Plan.ListBySession(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	if plans == nil {
		plans = []*plan.Plan{}
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"plans": plans,
	})
}

// ===== Memory Vector Endpoints =====

// handleMemoryVectorSearch handles POST /api/v1/memory/vector/search.
func (s *Server) handleMemoryVectorSearch(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	var req services.VectorSearchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBodySize)).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	results, err := s.services.Memory.VectorSearch(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string][]services.VectorSearchResult{"results": results})
}

// handleMemoryVectorStore handles POST /api/v1/memory/vector/store.
func (s *Server) handleMemoryVectorStore(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	var req services.VectorStoreRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBodySize)).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := s.services.Memory.VectorStore(r.Context(), req); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "stored"})
}

// handleMemoryVectorDelete handles DELETE /api/v1/memory/vector/:id.
func (s *Server) handleMemoryVectorDelete(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	// Use r.PathValue instead of TrimPrefix: the route is registered as
	// "DELETE /api/v1/memory/vector/{id}" so the framework handles parsing.
	memoryID := r.PathValue("id")
	if memoryID == "" {
		s.writeError(w, http.StatusBadRequest, "memory ID required")
		return
	}

	if err := s.services.Memory.VectorDelete(r.Context(), memoryID); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleMemoryVectorStats handles GET /api/v1/memory/vector/stats.
func (s *Server) handleMemoryVectorStats(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Memory == nil {
		s.writeError(w, http.StatusServiceUnavailable, "memory service not available")
		return
	}

	stats, err := s.services.Memory.VectorStats()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// ===== Search Endpoint =====

// handleSearch handles POST /api/v1/search.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Search == nil {
		s.writeError(w, http.StatusServiceUnavailable, "search service not available")
		return
	}

	var req services.SearchRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	results, err := s.services.Search.Search(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		KeyCount:  len(results),
	})
}

// handleSearchSemantic handles POST /api/v1/search/semantic.
// Performs semantic (vector) search with keyword fallback.
func (s *Server) handleSearchSemantic(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Search == nil {
		s.writeError(w, http.StatusServiceUnavailable, "search service not available")
		return
	}

	var req services.SemanticSearchRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	resp, err := s.services.Search.SearchSemantic(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, resp)
}

// ===== Skill UI Endpoint =====

// handleSkillUI handles GET /api/v1/skills/{slug}/ui.
func (s *Server) handleSkillUI(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Skills == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}

	slug := r.PathValue("slug")
	if slug == "" {
		s.writeError(w, http.StatusBadRequest, "skill slug is required")
		return
	}

	descriptor, err := s.services.Skills.GetUIDescriptor(r.Context(), services.SkillsGetRequest{Slug: slug})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, descriptor)
}

// ===== Template Endpoints =====

// handleTemplatesList handles GET /api/v1/templates.
func (s *Server) handleTemplatesList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Templates == nil {
		s.writeError(w, http.StatusServiceUnavailable, "templates service not available")
		return
	}

	limit, err := parseIntParam(r, "limit", 50, 1, 1000)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.services.Templates.List(r.Context(), services.TemplatesListRequest{Limit: limit})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleTemplatesGet handles GET /api/v1/templates/{name}.
func (s *Server) handleTemplatesGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Templates == nil {
		s.writeError(w, http.StatusServiceUnavailable, "templates service not available")
		return
	}

	name := r.PathValue("name")
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "template name is required")
		return
	}

	result, err := s.services.Templates.Get(r.Context(), services.TemplatesGetRequest{Name: name})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleTemplatesInvoke handles POST /api/v1/templates/{name}/invoke.
func (s *Server) handleTemplatesInvoke(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Templates == nil {
		s.writeError(w, http.StatusServiceUnavailable, "templates service not available")
		return
	}

	name := r.PathValue("name")
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "template name is required")
		return
	}

	var req services.TemplatesInvokeRequest
	if !s.readJSON(w, r, &req) {
		return
	}
	req.Name = name

	result, err := s.services.Templates.Invoke(r.Context(), req)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleTemplatesClear handles DELETE /api/v1/templates/{name}.
func (s *Server) handleTemplatesClear(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Templates == nil {
		s.writeError(w, http.StatusServiceUnavailable, "templates service not available")
		return
	}

	name := r.PathValue("name")
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "template name is required")
		return
	}

	// Use conversation_id from query to identify session-scoped templates.
	conversationID := r.URL.Query().Get("conversation_id")

	result, err := s.services.Templates.ClearSession(r.Context(), services.TemplatesClearRequest{
		ConversationID: conversationID,
		Name:           name,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// ===== Task Link/Unlink Session Endpoints =====

// handleTaskLinkSession handles POST /api/v1/tasks/{id}/link-session.
func (s *Server) handleTaskLinkSession(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	var body struct {
		SessionID string `json:"session_id"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if body.SessionID == "" {
		s.writeError(w, http.StatusBadRequest, "session_id is required")
		return
	}

	err := s.services.Task.LinkSession(r.Context(), services.LinkSessionRequest{
		TaskID:    id,
		SessionID: body.SessionID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "linked"})
}

// handleTaskUnlinkSession handles POST /api/v1/tasks/{id}/unlink-session.
func (s *Server) handleTaskUnlinkSession(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Task == nil {
		s.writeError(w, http.StatusServiceUnavailable, "task service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "task id is required")
		return
	}

	var body struct {
		SessionID string `json:"session_id"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if body.SessionID == "" {
		s.writeError(w, http.StatusBadRequest, "session_id is required")
		return
	}

	err := s.services.Task.UnlinkSession(r.Context(), services.UnlinkSessionRequest{
		TaskID:    id,
		SessionID: body.SessionID,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "unlinked"})
}

// ===== Session Most Recent Endpoint =====

// handleSessionMostRecent handles GET /api/v1/sessions/most-recent.
func (s *Server) handleSessionMostRecent(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	sess, err := s.services.Session.GetMostRecent(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, sess)
}

// ===== Worker List Endpoint =====

// handleWorkerList handles GET /api/v1/workers.
func (s *Server) handleWorkerList(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Worker == nil {
		s.writeError(w, http.StatusServiceUnavailable, "worker service not available")
		return
	}

	result, err := s.services.Worker.List(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, result)
}

// handleMCPServersList handles GET /api/v1/mcp/servers.
// Returns the full list of configured MCP servers with their runtime stats.
// Dispatches through the RPC registry so the MCPManager lives in one place.
func (s *Server) handleMCPServersList(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "mcp service not available")
		return
	}
	result, err := s.rpcCall(r.Context(), "mcp.list", json.RawMessage("{}"))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, maskMCPServerSecretsInResponse(result))
}

// handleMCPServerSetEnabled handles PUT /api/v1/mcp/servers/{name}/enabled.
// Body: {"enabled": bool}. Persists the change atomically to mcp_servers.json5
// and triggers a manager reload, returning the updated ServerStatusEntry.
func (s *Server) handleMCPServerSetEnabled(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "mcp service not available")
		return
	}
	name := r.PathValue("name")
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "server name is required")
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	params, err := json.Marshal(map[string]any{"name": name, "enabled": body.Enabled})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "mcp.set_enabled", params)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, maskMCPServerSecretsInResponse(result))
}

// writeMCPError maps MCP CRUD sentinel errors onto HTTP statuses:
// ErrMCPNotFound -> 404, ErrMCPAlreadyExists -> 409,
// ErrMCPInvalidConfig -> 400, everything else -> 500.
func (s *Server) writeMCPError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rpc.ErrMCPNotFound):
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, rpc.ErrMCPAlreadyExists):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, rpc.ErrMCPInvalidConfig):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// handleMCPServersCreate handles POST /api/v1/mcp/servers.
// Body: {"config": ServerConfig}. Creates the server entry, persists it,
// reloads the manager, and returns the masked ServerStatusEntry.
func (s *Server) handleMCPServersCreate(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "mcp service not available")
		return
	}
	var body struct {
		Config json.RawMessage `json:"config"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}
	if len(body.Config) == 0 || strings.TrimSpace(string(body.Config)) == "null" {
		s.writeError(w, http.StatusBadRequest, "config is required")
		return
	}
	params, err := json.Marshal(map[string]any{"config": body.Config})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "mcp.create", params)
	if err != nil {
		s.writeMCPError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, maskMCPServerSecretsInResponse(result))
}

// handleMCPServerUpdate handles PUT /api/v1/mcp/servers/{name}.
// Body: {"config": ServerConfig}. Replaces the server entry's fields
// (masked values restore the stored on-disk secrets) and returns the masked
// ServerStatusEntry.
func (s *Server) handleMCPServerUpdate(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "mcp service not available")
		return
	}
	name := r.PathValue("name")
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "server name is required")
		return
	}
	var body struct {
		Config json.RawMessage `json:"config"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}
	if len(body.Config) == 0 || strings.TrimSpace(string(body.Config)) == "null" {
		s.writeError(w, http.StatusBadRequest, "config is required")
		return
	}
	params, err := json.Marshal(map[string]any{"name": name, "config": body.Config})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "mcp.update", params)
	if err != nil {
		s.writeMCPError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, maskMCPServerSecretsInResponse(result))
}

// handleMCPServerDelete handles DELETE /api/v1/mcp/servers/{name}.
// Removes the server entry and returns {"deleted": name}.
func (s *Server) handleMCPServerDelete(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "mcp service not available")
		return
	}
	name := r.PathValue("name")
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "server name is required")
		return
	}
	params, err := json.Marshal(map[string]any{"name": name})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "mcp.delete", params)
	if err != nil {
		s.writeMCPError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, maskMCPServerSecretsInResponse(result))
}

// handleCompressionStats handles GET /api/v1/compression/stats.
// Returns: {entry_count, total_saved, retrieval_count, by_strategy}.
func (s *Server) handleCompressionStats(w http.ResponseWriter, r *http.Request) {
	if s.CompressionStatsGetter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "compression service not available")
		return
	}

	stats := s.CompressionStatsGetter()
	if stats == nil {
		stats = map[string]any{}
	}

	s.writeJSON(w, http.StatusOK, stats)
}

// --- Epistemic Memory Endpoints ---
// All dispatch through s.rpcCall to the RPC handlers registered by
// internal/rpc/epistemic.go.

func (s *Server) epistemicRPC(w http.ResponseWriter, r *http.Request, method string, params any) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "epistemic service not available")
		return
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, "failed to encode request")
			return
		}
		raw = b
	} else {
		raw = json.RawMessage("{}")
	}
	result, err := s.rpcCall(r.Context(), method, raw)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// Typed HTTP request bodies for the epistemic proxy handlers. Field JSON
// keys mirror the matching memory.* RPC param structs in
// internal/rpc/epistemic.go.
type retainClaimBody struct {
	Text       string   `json:"text"`
	Premises   []string `json:"premises,omitempty"`
	Source     string   `json:"source,omitempty"`
	Confidence float64  `json:"confidence,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

type retainDecisionBody struct {
	Call            string     `json:"call"`
	Alternatives    []string   `json:"alternatives,omitempty"`
	ExpectedOutcome string     `json:"expected_outcome,omitempty"`
	ReviewAt        *time.Time `json:"review_at,omitempty"`
	Premises        []string   `json:"premises,omitempty"`
}

type retainPredictionBody struct {
	Forecast        string    `json:"forecast"`
	Horizon         time.Time `json:"horizon"`
	RelatedDecision string    `json:"related_decision,omitempty"`
}

type recordReviewBody struct {
	DecisionID    string `json:"decision_id"`
	ActualOutcome string `json:"actual_outcome"`
}

type markResolvedBody struct {
	PredictionID string `json:"prediction_id"`
	Outcome      string `json:"outcome"`
}

type markSupersededBody struct {
	OldID string `json:"old_id"`
	NewID string `json:"new_id"`
}

type purgeAutoClaimsBody struct {
	OlderThanDays int  `json:"older_than_days"`
	Limit         int  `json:"limit"`
	Confirmed     bool `json:"confirmed"`
}

func (s *Server) handleEpistemicRetainClaim(w http.ResponseWriter, r *http.Request) {
	var body retainClaimBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	s.epistemicRPC(w, r, "memory.retainClaim", body)
}

func (s *Server) handleEpistemicRetainDecision(w http.ResponseWriter, r *http.Request) {
	var body retainDecisionBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	s.epistemicRPC(w, r, "memory.retainDecision", body)
}

func (s *Server) handleEpistemicRetainPrediction(w http.ResponseWriter, r *http.Request) {
	var body retainPredictionBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	s.epistemicRPC(w, r, "memory.retainPrediction", body)
}

func (s *Server) handleEpistemicPromoteClaim(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// The optional human verdict reason rides the body (≤512B, enforced by
	// the Manager). It used to be dropped here, making the reason_hash audit
	// chain and the calibration dataset RPC/TUI-only over HTTP (bughunt M11).
	var body struct {
		Reason string `json:"reason"`
	}
	if !s.readOptionalStrictJSON(w, r, &body, "http.api") { // empty/absent body is valid: reason stays ""
		return
	}
	s.epistemicRPC(w, r, "memory.promoteClaim", map[string]string{"id": id, "reason": body.Reason})
}

func (s *Server) handleEpistemicRejectClaim(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Same reason forwarding as promote (bughunt M11).
	var body struct {
		Reason string `json:"reason"`
	}
	if !s.readOptionalStrictJSON(w, r, &body, "http.api") {
		return
	}
	s.epistemicRPC(w, r, "memory.rejectClaim", map[string]string{"id": id, "reason": body.Reason})
}

func (s *Server) handleEpistemicRecordReview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body recordReviewBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	body.DecisionID = id
	s.epistemicRPC(w, r, "memory.recordReview", body)
}

func (s *Server) handleEpistemicMarkResolved(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body markResolvedBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	body.PredictionID = id
	s.epistemicRPC(w, r, "memory.markResolved", body)
}

func (s *Server) handleEpistemicMarkSuperseded(w http.ResponseWriter, r *http.Request) {
	var body markSupersededBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	s.epistemicRPC(w, r, "memory.markSuperseded", body)
}

func (s *Server) handleEpistemicFindCanonical(w http.ResponseWriter, r *http.Request) {
	topic := r.URL.Query().Get("topic")
	s.epistemicRPC(w, r, "memory.findCanonical", map[string]string{"topic": topic})
}

func (s *Server) handleEpistemicReviewQueue(w http.ResponseWriter, r *http.Request) {
	s.epistemicRPC(w, r, "memory.reviewQueue", nil)
}

func (s *Server) handleEpistemicListAutoClaims(w http.ResponseWriter, r *http.Request) {
	s.epistemicRPC(w, r, "memory.listAutoClaims", nil)
}

func (s *Server) handleEpistemicPurgeAutoClaims(w http.ResponseWriter, r *http.Request) {
	var body purgeAutoClaimsBody
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	s.epistemicRPC(w, r, "memory.purgeAutoClaims", body)
}

// MARK: - Notifications (DND) HTTP endpoints

// handleNotificationsGetDND handles GET /api/v1/notifications/dnd.
func (s *Server) handleNotificationsGetDND(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "notifications not available")
		return
	}
	result, err := s.rpcCall(r.Context(), "notifications.get_dnd", json.RawMessage("{}"))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleNotificationsSetDND handles POST /api/v1/notifications/dnd.
func (s *Server) handleNotificationsSetDND(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "notifications not available")
		return
	}
	raw, err := json.Marshal(map[string]bool{"enabled": body.Enabled})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "notifications.set_dnd", raw)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// MARK: - Reasoning HTTP endpoints

// handleReasoningListTiers handles GET /api/v1/reasoning/tiers.
func (s *Server) handleReasoningListTiers(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reasoning not available")
		return
	}
	result, err := s.rpcCall(r.Context(), "reasoning.list_tiers", json.RawMessage("{}"))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleReasoningGetBudgets handles GET /api/v1/reasoning/budgets.
func (s *Server) handleReasoningGetBudgets(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reasoning not available")
		return
	}
	result, err := s.rpcCall(r.Context(), "reasoning.get_budgets", json.RawMessage("{}"))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleReasoningSetBudgets handles POST /api/v1/reasoning/budgets.
func (s *Server) handleReasoningSetBudgets(w http.ResponseWriter, r *http.Request) {
	var body map[string]int
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reasoning not available")
		return
	}
	raw, err := json.Marshal(body)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "reasoning.set_budgets", raw)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleReasoningListAgents handles GET /api/v1/reasoning/agents.
func (s *Server) handleReasoningListAgents(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reasoning not available")
		return
	}
	// Call reasoning.list_agents RPC to get all agents' reasoning config.
	result, err := s.rpcCall(r.Context(), "reasoning.list_agents", json.RawMessage("{}"))
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleSessionsDesignated handles GET /api/v1/sessions/designated.
func (s *Server) handleSessionsDesignated(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}
	count, sessions, err := s.services.Session.GetDesignated(r.Context())
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"designated_count": count,
		"sessions":         sessions,
	})
}

// handleSessionDesignatedAcknowledge handles PUT /api/v1/sessions/designated/{id}.
// Acknowledges a designated session, clearing its designation status.
func (s *Server) handleSessionDesignatedAcknowledge(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	// Extract session ID from URL path
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	// Acknowledge the session designation
	if err := s.services.Session.AcknowledgeDesignation(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.logger.Debug("session designation acknowledged", "session_id", id)
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionDesignationGet handles GET /api/v1/sessions/{id}/designation.
func (s *Server) handleSessionDesignationGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	_, designation, err := s.services.Session.GetDesignation(r.Context(), id)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"session_id":  id,
		"designation": designation,
	})
}

// handleSessionAcknowledge handles POST /api/v1/sessions/{id}/acknowledge.
// Acknowledges a designated session, clearing its designation status.
func (s *Server) handleSessionAcknowledge(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Session == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	// Ownership filter (G-01): same viewer guard as GET/PATCH.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	if err := s.services.Session.AcknowledgeDesignation(r.Context(), id); err != nil {
		s.handleServiceError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// sessionFilterOptions contains optional filters for session listing.
type sessionFilterOptions struct {
	Designation *string
	Limit       int
	// OriginAny is the origin allow-list from ?origin=a,b (session-
	// origin-views C2). nil/empty = ALL rows (legacy behavior).
	OriginAny []string
	// OriginError carries the validation failure for unknown origin
	// values (bughunt 2026-12-08 D F1); the handler renders it as a 400.
	OriginError error
	// EndReason is the optional exact end_reason filter from ?end_reason=
	// (C-G1); empty = unfiltered.
	EndReason string
	// EndReasonError carries the validation failure for an unknown
	// end_reason value; the handler renders it as a 400.
	EndReasonError error
	// IncludeArchives opts the listing into the archive-resident session
	// union (C-H3). Invalid boolean text sets IncludeArchivesError for 400.
	IncludeArchives      *bool
	IncludeArchivesError error
}

// parseSessionListQuery parses query parameters for session list filtering.
func parseSessionListQuery(r *http.Request) sessionFilterOptions {
	opts := sessionFilterOptions{}

	// Optional designation filter
	if d := r.URL.Query().Get("designation"); d != "" {
		opts.Designation = &d
	}

	// Optional origin allow-list: ?origin=tui,cli (absent = ALL). Blank
	// entries are dropped; an all-blank value behaves as absent. Unknown
	// origin values are REJECTED via opts.OriginError (bughunt 2026-12-08
	// D F1): a typo filtering to zero rows is not a valid query. The
	// handler turns OriginError into a 400 naming the valid values.
	if o := r.URL.Query().Get("origin"); o != "" {
		opts.OriginAny = session.SplitOriginQuery(o)
		if err := session.ValidateOrigins(opts.OriginAny); err != nil {
			opts.OriginError = err
		}
	}

	// Optional end_reason filter: ?end_reason=archive (exact C-G1 enum
	// match). Unknown values are REJECTED via opts.EndReasonError (400,
	// same posture as ?origin=), never silently listed as zero rows.
	if er := r.URL.Query().Get("end_reason"); er != "" {
		if err := session.ValidateEndReason(er); err != nil {
			opts.EndReasonError = err
		} else {
			opts.EndReason = er
		}
	}

	if ia := r.URL.Query().Get("include_archives"); ia != "" {
		v, err := strconv.ParseBool(ia)
		if err != nil {
			opts.IncludeArchivesError = fmt.Errorf("invalid include_archives %q: want true or false", ia)
		} else {
			opts.IncludeArchives = &v
		}
	}

	opts.Limit = 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 && v <= 1000 {
			opts.Limit = v
		}
	}

	return opts
}

// handleGetMemoryConfig was retired to the main-config read path; see
// main_config_handlers.go for the deprecated /api/v1/config/memory alias.

// handleGetOrchestratorConfig handles GET /api/v1/config/orchestrator.
// Returns the orchestrator block of meept.json5 as structured JSON. Thresholds
// default to zero values when the file or block is absent; downstream consumers
// layer legacy defaults on top (see config.DefaultConfig).
func (s *Server) handleGetOrchestratorConfig(w http.ResponseWriter, _ *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	oc, err := s.configService.LoadOrchestratorConfig()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, oc)
}

// handlePutOrchestratorConfig handles PUT /api/v1/config/orchestrator.
// Body: the JSON-serialized OrchestratorConfig. The orchestrator key in
// meept.json5 is replaced atomically; other top-level keys are preserved.
// Returns the persisted OrchestratorConfig.
func (s *Server) handlePutOrchestratorConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	var oc configCli.OrchestratorConfig
	if !s.readJSON(w, r, &oc) {
		return
	}

	if err := s.configService.SaveOrchestratorConfig(oc); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, oc)
}

// handleSkillsStats handles GET /api/v1/skills/stats?name=<skill-name>.
// Dispatches through rpcCall to skills.stats.
func (s *Server) handleSkillsStats(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}
	name := r.URL.Query().Get("name")
	params, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "skills.stats", params)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleSkillsArchive handles POST /api/v1/skills/{slug}/archive.
// Dispatches through rpcCall to skills.archive.
func (s *Server) handleSkillsArchive(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}
	slug := r.PathValue("slug")
	if slug == "" {
		s.writeError(w, http.StatusBadRequest, "skill slug is required")
		return
	}
	params, err := json.Marshal(map[string]string{"name": slug})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "skills.archive", params)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleSkillsRestore handles POST /api/v1/skills/{slug}/restore.
// Dispatches through rpcCall to skills.restore.
func (s *Server) handleSkillsRestore(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}
	slug := r.PathValue("slug")
	if slug == "" {
		s.writeError(w, http.StatusBadRequest, "skill slug is required")
		return
	}
	params, err := json.Marshal(map[string]string{"name": slug})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "skills.restore", params)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleSkillsHistory handles GET /api/v1/skills/{slug}/history.
// Dispatches through rpcCall to skills.history. Returns the version history
// (bundle entries with version, timestamp, action, content SHA) for the skill.
func (s *Server) handleSkillsHistory(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}
	slug := r.PathValue("slug")
	if slug == "" {
		s.writeError(w, http.StatusBadRequest, "skill slug is required")
		return
	}
	params, err := json.Marshal(map[string]string{"name": slug})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}
	result, err := s.rpcCall(r.Context(), "skills.history", params)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// handleSkillsEvolve handles POST /api/v1/skills/evolve.
// Dispatches through rpcCall to skills.evolve. Triggers one full
// refine+promote+prune cycle synchronously and returns the EvolutionReport.
func (s *Server) handleSkillsEvolve(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "skills service not available")
		return
	}
	result, err := s.rpcCall(r.Context(), "skills.evolve", nil)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

// ===== Reflection Endpoints =====

// handleReflectionList handles GET /api/v1/reflection/proposals.
// Returns all pending reflection proposals.
func (s *Server) handleReflectionList(w http.ResponseWriter, _ *http.Request) {
	if s.services == nil || s.services.Reflection == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reflection service not available")
		return
	}
	pending, err := s.services.Reflection.ListPending()
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"proposals": pending})
}

// handleReflectionApply handles POST /api/v1/reflection/proposals/{id}/apply.
// Marks a proposal as applied.
func (s *Server) handleReflectionApply(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Reflection == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reflection service not available")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "missing proposal id")
		return
	}
	if err := s.services.Reflection.Apply(id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{KeyStatus: "applied", "id": id})
}

// handleReflectionSkip handles POST /api/v1/reflection/proposals/{id}/skip.
// Marks a proposal as skipped.
func (s *Server) handleReflectionSkip(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Reflection == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reflection service not available")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "missing proposal id")
		return
	}
	if err := s.services.Reflection.Skip(id); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{KeyStatus: "skipped", "id": id})
}

// handleReflectionRemember handles POST /api/v1/reflection/remember.
// Creates a manual proposal and appends it to the queue.
func (s *Server) handleReflectionRemember(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Reflection == nil {
		s.writeError(w, http.StatusServiceUnavailable, "reflection service not available")
		return
	}
	var body struct {
		Target        string `json:"target"`
		Change        string `json:"change"`
		Justification string `json:"justification"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if body.Target == "" || body.Change == "" {
		s.writeError(w, http.StatusBadRequest, "target and change are required")
		return
	}
	if err := s.services.Reflection.Remember(body.Target, body.Change, body.Justification); err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]any{KeyStatus: KeyQueued, "target": body.Target})
}

// --- Prompt template handlers ---

// handlePromptsList handles GET /api/v1/prompts.
// Returns all discoverable templates with their tier and source path.
func (s *Server) handlePromptsList(w http.ResponseWriter, _ *http.Request) {
	if s.services == nil || s.services.Prompt == nil {
		s.writeError(w, http.StatusServiceUnavailable, "prompt service not available")
		return
	}
	entries, err := s.services.Prompt.List()
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"prompts": entries})
}

// handlePromptsGet handles GET /api/v1/prompts/{path}.
// Returns the content and metadata for one template. The {path} wildcard
// captures slash-separated names (Go 1.22 ServeMux {path} matches a single
// segment; we use r.PathValue and fall back to URL decoding).
func (s *Server) handlePromptsGet(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Prompt == nil {
		s.writeError(w, http.StatusServiceUnavailable, "prompt service not available")
		return
	}
	name := r.PathValue("path")
	if name == "" {
		// Fall back to URL decoding the remainder for clients that send
		// encoded slashes.
		name = strings.TrimPrefix(r.URL.EscapedPath(), "/api/v1/prompts/")
		dec, err := url.QueryUnescape(name)
		if err == nil {
			name = dec
		}
	}
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "missing template name")
		return
	}
	detail, err := s.services.Prompt.Get(name)
	if err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, detail)
}

// handlePromptsPut handles PUT /api/v1/prompts/{path}.
// Writes content to the user-local override path after validation.
func (s *Server) handlePromptsPut(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Prompt == nil {
		s.writeError(w, http.StatusServiceUnavailable, "prompt service not available")
		return
	}
	name := r.PathValue("path")
	if name == "" {
		name = strings.TrimPrefix(r.URL.EscapedPath(), "/api/v1/prompts/")
		dec, err := url.QueryUnescape(name)
		if err == nil {
			name = dec
		}
	}
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "missing template name")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if !s.readStrictJSON(w, r, &body, "http.api") {
		return
	}
	if err := s.services.Prompt.Put(name, body.Content); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		KeyStatus: "saved",
		"path":    s.services.Prompt.UserOverridePath(name),
	})
}

// handlePromptsDelete handles DELETE /api/v1/prompts/{path}.
// Removes the user-local override (bundled templates are never deleted).
func (s *Server) handlePromptsDelete(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Prompt == nil {
		s.writeError(w, http.StatusServiceUnavailable, "prompt service not available")
		return
	}
	name := r.PathValue("path")
	if name == "" {
		name = strings.TrimPrefix(r.URL.EscapedPath(), "/api/v1/prompts/")
		dec, err := url.QueryUnescape(name)
		if err == nil {
			name = dec
		}
	}
	if name == "" {
		s.writeError(w, http.StatusBadRequest, "missing template name")
		return
	}
	if err := s.services.Prompt.Delete(name); err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{KeyStatus: "deleted"})
}

// handlePromptsValidate handles POST /api/v1/prompts/validate.
// Body: {"name": "<optional>"} — without name, validates all templates.
func (s *Server) handlePromptsValidate(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Prompt == nil {
		s.writeError(w, http.StatusServiceUnavailable, "prompt service not available")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !s.readOptionalStrictJSON(w, r, &body, "http.api") { // body is optional; empty body = validate all
		return
	}

	if body.Name != "" {
		if err := s.services.Prompt.ValidateOne(body.Name); err != nil {
			s.writeJSON(w, http.StatusOK, map[string]any{
				"name":  body.Name,
				"valid": false,
				"error": err.Error(),
			})
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"name":  body.Name,
			"valid": true,
		})
		return
	}
	errs := s.services.Prompt.ValidateAll()
	results := make([]map[string]string, 0, len(errs))
	for _, e := range errs {
		msg := e.Err.Error()
		if msg == "" {
			msg = e.Msg
		}
		results = append(results, map[string]string{
			"name":  e.Name,
			"error": msg,
		})
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"valid":   len(errs) == 0,
		"errors":  results,
		"checked": len(errs),
	})
}
