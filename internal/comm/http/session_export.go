package http

// Session export HTTP surface (session-fidelity C-G5, leaf 07/05):
// GET /api/v1/sessions/{id}/export returns the meept-session-v1 JSON
// document as a downloadable attachment (application/json, filename
// session-<id>.json). It bridges the session.export RPC (same lane as
// session_trace.go) so the HTTP body is byte-identical to the RPC {json}.
// Unknown sessions answer 404.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// exportFilename sanitizes a session id for the Content-Disposition
// filename so a crafted path segment cannot inject header syntax.
func exportFilename(sessionID string) string {
	var b strings.Builder
	b.Grow(len(sessionID))
	for _, r := range sessionID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// exportDocumentFromRPC extracts the {json: "<doc>"} RPC payload into raw
// bytes. Both in-process typed results and socket-decoded generic maps are
// accepted; a bus-handler error envelope ({error: "..."}) is surfaced as a
// plain error so the caller can map not-found to 404.
func exportDocumentFromRPC(result any) ([]byte, error) {
	switch m := result.(type) {
	case map[string]any:
		if msg, ok := m["error"].(string); ok && msg != "" {
			return nil, errors.New(msg)
		}
		if doc, ok := m["json"].(string); ok {
			return []byte(doc), nil
		}
	case map[string]string:
		if msg, ok := m["error"]; ok && msg != "" {
			return nil, errors.New(msg)
		}
		if doc, ok := m["json"]; ok {
			return []byte(doc), nil
		}
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode session export result: %w", err)
	}
	var decoded struct {
		Error string `json:"error"`
		JSON  string `json:"json"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("decode session export result: %w", err)
	}
	if decoded.Error != "" {
		return nil, errors.New(decoded.Error)
	}
	if decoded.JSON == "" {
		return nil, errors.New("session export result missing json document")
	}
	return []byte(decoded.JSON), nil
}

// writeSessionExportRPCError maps an export RPC error to an HTTP status:
// not-found is 404, a missing session_id is 400, anything else is 500.
func (s *Server) writeSessionExportRPCError(w http.ResponseWriter, msg string) {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "not found"):
		s.writeError(w, http.StatusNotFound, msg)
	case strings.Contains(lower, "session_id is required"):
		s.writeError(w, http.StatusBadRequest, msg)
	default:
		s.writeError(w, http.StatusInternalServerError, msg)
	}
}

// handleSessionExport handles GET /api/v1/sessions/{id}/export.
func (s *Server) handleSessionExport(w http.ResponseWriter, r *http.Request) {
	if s.rpcCall == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session export service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	// Ownership filter (C-03): refuse another owner's session BEFORE the RPC,
	// so the export document (messages included) never crosses a tenant
	// boundary. Same 404 shape the route already gives a missing session.
	if !s.sessionReadableByViewer(r.Context(), id) {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	params, err := json.Marshal(map[string]any{"session_id": id})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to encode request")
		return
	}

	result, err := s.rpcCall(r.Context(), "session.export", params)
	if err != nil {
		s.writeSessionExportRPCError(w, err.Error())
		return
	}

	doc, err := exportDocumentFromRPC(result)
	if err != nil {
		s.writeSessionExportRPCError(w, err.Error())
		return
	}
	if !json.Valid(doc) {
		s.writeError(w, http.StatusInternalServerError, "session export returned invalid JSON")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"session-%s.json\"", exportFilename(id)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(doc); err != nil {
		s.logger.Warn("session export write failed", "session_id", id, "error", err)
	}
}
